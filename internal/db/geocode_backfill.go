package db

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
)

type GeocodeBackfillStatus struct {
	Running      bool   `json:"running"`
	TotalCache   int    `json:"total_cache"`
	CleanKorean  int    `json:"clean_korean"`
	Remaining    int    `json:"remaining"`
	Done         int    `json:"done"`
	Failed       int    `json:"failed"`
	CurrentKey   string `json:"current_key,omitempty"`
	CurrentLabel string `json:"current_label,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	StartedAt    int64  `json:"started_at,omitempty"`
	FinishedAt   int64  `json:"finished_at,omitempty"`
}

// GeocodeBackfillManager coordinates a resumable background job that re-geocodes
// all non-Korean or mixed-English entries in geocode_cache into clean Korean addresses.
type GeocodeBackfillManager struct {
	mu     sync.Mutex
	status GeocodeBackfillStatus
	cancel context.CancelFunc
}

func NewGeocodeBackfillManager() *GeocodeBackfillManager {
	return &GeocodeBackfillManager{}
}

func (s *Store) CountGeocodeKoreanStats(ctx context.Context) (total, cleanKo, remaining int, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT label, lang FROM geocode_cache`)
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var label, lang string
		if rows.Scan(&label, &lang) == nil {
			total++
			if lang == "ko" || IsCleanKoreanAddress(label) {
				cleanKo++
			} else {
				remaining++
			}
		}
	}
	return total, cleanKo, remaining, rows.Err()
}

type geocodeTarget struct {
	key string
	lat float64
	lon float64
}

func parseGridKey(k string) (float64, float64, bool) {
	parts := strings.SplitN(k, ",", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return lat, lon, true
}

func (s *Store) listGeocodeTargetsNeedingKorean(ctx context.Context) ([]geocodeTarget, error) {
	// Order newest/most recently updated first so recent days & active locations convert first!
	rows, err := s.DB.QueryContext(ctx, `SELECT grid_key, label FROM geocode_cache WHERE lang != 'ko' ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var alreadyClean []string
	targets := make([]geocodeTarget, 0, 1024)
	for rows.Next() {
		var key, label string
		if rows.Scan(&key, &label) != nil {
			continue
		}
		if IsCleanKoreanAddress(label) {
			alreadyClean = append(alreadyClean, key)
			continue
		}
		if lat, lon, ok := parseGridKey(key); ok {
			targets = append(targets, geocodeTarget{key: key, lat: lat, lon: lon})
		}
	}
	rows.Close()

	// Mark already-clean Korean rows as lang='ko' in batches so future runs skip them instantly.
	if len(alreadyClean) > 0 {
		const chunk = 400
		for i := 0; i < len(alreadyClean); i += chunk {
			end := i + chunk
			if end > len(alreadyClean) {
				end = len(alreadyClean)
			}
			ph := strings.Repeat("?,", end-i)
			ph = ph[:len(ph)-1]
			args := make([]any, end-i)
			for j, k := range alreadyClean[i:end] {
				args[j] = k
			}
			_, _ = s.DB.ExecContext(ctx, `UPDATE geocode_cache SET lang='ko' WHERE grid_key IN (`+ph+`)`, args...)
		}
	}
	return targets, nil
}

func (m *GeocodeBackfillManager) Status(ctx context.Context, store *Store) GeocodeBackfillStatus {
	m.mu.Lock()
	st := m.status
	m.mu.Unlock()
	if store != nil {
		if total, clean, rem, err := store.CountGeocodeKoreanStats(ctx); err == nil {
			st.TotalCache = total
			st.CleanKorean = clean
			st.Remaining = rem
		}
	}
	return st
}

func (m *GeocodeBackfillManager) Stop() GeocodeBackfillStatus {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	st := m.status
	m.mu.Unlock()
	return st
}

func (m *GeocodeBackfillManager) Start(store *Store, photonURL, nominatimURL string) GeocodeBackfillStatus {
	m.mu.Lock()
	if m.status.Running {
		st := m.status
		m.mu.Unlock()
		return st
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.status = GeocodeBackfillStatus{
		Running:   true,
		StartedAt: time.Now().Unix(),
	}
	st := m.status
	m.mu.Unlock()

	go m.run(ctx, store, photonURL, nominatimURL)
	return st
}

func (m *GeocodeBackfillManager) run(ctx context.Context, store *Store, photonURL, nominatimURL string) {
	defer func() {
		m.mu.Lock()
		m.status.Running = false
		m.status.CurrentKey = ""
		m.status.FinishedAt = time.Now().Unix()
		m.cancel = nil
		m.mu.Unlock()
	}()

	targets, err := store.listGeocodeTargetsNeedingKorean(ctx)
	if err != nil {
		m.mu.Lock()
		m.status.LastError = err.Error()
		m.mu.Unlock()
		log.Printf("[geocode-backfill] list targets error: %v", err)
		return
	}

	m.mu.Lock()
	m.status.Remaining = len(targets)
	m.mu.Unlock()

	if len(targets) == 0 {
		log.Printf("[geocode-backfill] all cached addresses are already Korean")
		return
	}

	log.Printf("[geocode-backfill] starting Korean re-geocoding for %d cached grid cells (nominatim=%s)", len(targets), nominatimURL)
	consecutiveFails := 0

	for idx, t := range targets {
		if ctx.Err() != nil {
			log.Printf("[geocode-backfill] paused by request (%d/%d done)", idx, len(targets))
			return
		}
		m.mu.Lock()
		m.status.CurrentKey = t.key
		m.mu.Unlock()

		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		res, rErr := store.ReverseGeocode(reqCtx, photonURL, nominatimURL, t.lat, t.lon)
		cancel()

		if rErr != nil || res == nil || res.Label == "" {
			consecutiveFails++
			m.mu.Lock()
			m.status.Failed++
			if rErr != nil {
				m.status.LastError = rErr.Error()
			}
			m.mu.Unlock()
			if consecutiveFails >= 8 {
				log.Printf("[geocode-backfill] stopping after %d consecutive errors (last=%v)", consecutiveFails, rErr)
				return
			}
			continue
		}

		consecutiveFails = 0
		m.mu.Lock()
		m.status.Done++
		if m.status.Remaining > 0 {
			m.status.Remaining--
		}
		m.status.CurrentLabel = res.Label
		m.status.LastError = ""
		m.mu.Unlock()

		if (idx+1)%25 == 0 || idx == len(targets)-1 {
			log.Printf("[geocode-backfill] progress %d/%d | latest=%s -> %s", idx+1, len(targets), t.key, res.Label)
		}
	}
	log.Printf("[geocode-backfill] completed %d addresses", len(targets))
}
