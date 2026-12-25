package proof

import (
	"context"
	"log"
	"sync"
	"time"

	"owntrack-lite/internal/db"
)

type BackfillStatus struct {
	Running     bool   `json:"running"`
	TotalDays   int    `json:"total_days"`
	DoneDays    int    `json:"done_days"`
	FailedDays  int    `json:"failed_days"`
	TotalSealed int    `json:"total_sealed"`
	CurrentDay  string `json:"current_day,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	StartedAt   int64  `json:"started_at,omitempty"`
	FinishedAt  int64  `json:"finished_at,omitempty"`
}

// BackfillManager coordinates a single gentle, resumable background job that seals
// all unsealed historical days oldest-first with free RFC 3161 TSA timestamps.
type BackfillManager struct {
	mu     sync.Mutex
	status BackfillStatus
	cancel context.CancelFunc
}

func NewBackfillManager() *BackfillManager {
	return &BackfillManager{}
}

func (m *BackfillManager) Status(ctx context.Context, store *db.Store) BackfillStatus {
	m.mu.Lock()
	st := m.status
	m.mu.Unlock()
	if store != nil {
		if cnt, err := store.CountDailyProofs(ctx); err == nil {
			st.TotalSealed = cnt
		}
	}
	return st
}

func (m *BackfillManager) Stop() BackfillStatus {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	st := m.status
	m.mu.Unlock()
	return st
}

func (m *BackfillManager) Start(store *db.Store, tzName, customTSAURL string) BackfillStatus {
	m.mu.Lock()
	if m.status.Running {
		st := m.status
		m.mu.Unlock()
		return st
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.status = BackfillStatus{
		Running:   true,
		StartedAt: time.Now().Unix(),
	}
	st := m.status
	m.mu.Unlock()

	go m.run(ctx, store, tzName, customTSAURL)
	return st
}

func (m *BackfillManager) run(ctx context.Context, store *db.Store, tzName, customTSAURL string) {
	defer func() {
		m.mu.Lock()
		m.status.Running = false
		m.status.CurrentDay = ""
		m.status.FinishedAt = time.Now().Unix()
		m.cancel = nil
		m.mu.Unlock()
	}()

	loc, normTZ := LoadLocation(tzName)
	nowLocal := time.Now().In(loc)
	todayStr := nowLocal.Format("2006-01-02")
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	_, offsetSec := nowLocal.Zone()

	days, err := store.ListUnsealedPastDays(ctx, int64(offsetSec), todayStr, todayStart.Unix())
	if err != nil {
		m.mu.Lock()
		m.status.LastError = err.Error()
		m.mu.Unlock()
		log.Printf("[proof-backfill] list unsealed days error: %v", err)
		return
	}

	m.mu.Lock()
	m.status.TotalDays = len(days)
	m.mu.Unlock()

	if len(days) == 0 {
		log.Printf("[proof-backfill] all past days are already sealed")
		return
	}

	log.Printf("[proof-backfill] starting oldest-first RFC 3161 sealing for %d unsealed days", len(days))
	consecutiveFails := 0

	for idx, day := range days {
		if ctx.Err() != nil {
			log.Printf("[proof-backfill] stopped by request (%d/%d sealed)", idx, len(days))
			return
		}

		m.mu.Lock()
		m.status.CurrentDay = day
		m.mu.Unlock()

		sealCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		p, sealErr := SealDay(sealCtx, store, day, normTZ, customTSAURL)
		cancel()

		if sealErr != nil {
			consecutiveFails++
			m.mu.Lock()
			m.status.FailedDays++
			m.status.LastError = day + ": " + sealErr.Error()
			m.mu.Unlock()
			log.Printf("[proof-backfill] %s failed (%d consecutive): %v", day, consecutiveFails, sealErr)

			if consecutiveFails >= 5 {
				m.mu.Lock()
				m.status.LastError = "TSA 연속 실패 5회로 안전 중단되었습니다. 잠시 후 이어서 다시 시작하세요. (" + sealErr.Error() + ")"
				m.mu.Unlock()
				return
			}
			select {
			case <-time.After(10 * time.Second):
			case <-ctx.Done():
				return
			}
			continue
		}

		consecutiveFails = 0
		m.mu.Lock()
		m.status.DoneDays++
		m.status.LastError = ""
		m.mu.Unlock()
		log.Printf("[proof-backfill] sealed %s (%d/%d) via %s (%d pts)", day, idx+1, len(days), p.TSAURL, p.PointCount)

		// Gentle 2.5s pacing between TSA requests to respect free public TSA rate limits
		if idx+1 < len(days) {
			select {
			case <-time.After(2500 * time.Millisecond):
			case <-ctx.Done():
				return
			}
		}
	}
	log.Printf("[proof-backfill] completed %d days", len(days))
}
