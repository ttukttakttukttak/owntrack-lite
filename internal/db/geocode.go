package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

type GeocodeResult struct {
	Label   string `json:"label"`
	City    string `json:"city"`
	Country string `json:"country"`
}

type CachedAddress struct {
	Label string
	Lang  string
}

var (
	nominatimMu   sync.Mutex
	nominatimLast time.Time

	// Matches romanized Korean/Japanese admin terms commonly left in mixed Photon/Dawarich strings
	// e.g. "Gyeonggi-do Seongnam-si Bundang-gu 판교역로 166"
	romanizedAdminRE = regexp.MustCompile(`(?i)(?:^|\s)[a-z]+-(?:do|si|gu|gun|dong|eup|myeon|ri|ro|gil|chome)\b|\b(?:Prefecture|Province|South Korea|Gyeongsang|Jeolla|Chungcheong|Gangwon|Gyeonggi)\b`)
)

func GridKey(lat, lon float64) string {
	// ~11m grid precision
	return fmt.Sprintf("%.4f,%.4f", lat, lon)
}

// HasHangul reports whether s contains at least one Korean Hangul syllable or jamo.
func HasHangul(s string) bool {
	for _, r := range s {
		if (r >= 0xAC00 && r <= 0xD7A3) || (r >= 0x3131 && r <= 0x318E) {
			return true
		}
	}
	return false
}

// IsCleanKoreanAddress reports whether label is already in clean Korean format
// (contains Hangul, does not start with an English/Latin admin prefix, and has no romanized Korean admin suffixes).
func IsCleanKoreanAddress(label string) bool {
	t := strings.TrimSpace(label)
	if t == "" || !HasHangul(t) {
		return false
	}
	first := rune(t[0])
	if (first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z') {
		return false
	}
	if romanizedAdminRE.MatchString(t) {
		return false
	}
	return true
}

// LookupAddresses batch-reads cached addresses for a list of unique GridKeys.
func (s *Store) LookupAddresses(ctx context.Context, keys []string) map[string]string {
	detailed := s.LookupAddressesDetailed(ctx, keys)
	out := make(map[string]string, len(detailed))
	for k, v := range detailed {
		out[k] = v.Label
	}
	return out
}

// LookupAddressesDetailed batch-reads cached address labels and language flags.
func (s *Store) LookupAddressesDetailed(ctx context.Context, keys []string) map[string]CachedAddress {
	out := make(map[string]CachedAddress, len(keys))
	if len(keys) == 0 {
		return out
	}
	const chunkSize = 400
	for start := 0; start < len(keys); start += chunkSize {
		end := start + chunkSize
		if end > len(keys) {
			end = len(keys)
		}
		chunk := keys[start:end]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, len(chunk))
		for i, k := range chunk {
			args[i] = k
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT grid_key, label, lang FROM geocode_cache WHERE grid_key IN (`+placeholders+`)`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var k, label, lang string
			if rows.Scan(&k, &label, &lang) == nil && label != "" {
				out[k] = CachedAddress{Label: label, Lang: lang}
			}
		}
		rows.Close()
	}
	return out
}

func (s *Store) saveGeocodeCache(ctx context.Context, key string, res GeocodeResult, lang string) {
	if strings.TrimSpace(res.Label) == "" {
		return
	}
	_, _ = s.DB.ExecContext(ctx, `
		INSERT INTO geocode_cache(grid_key, label, city, country, lang, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(grid_key) DO UPDATE SET
			label=excluded.label,
			city=CASE WHEN excluded.city != '' THEN excluded.city ELSE geocode_cache.city END,
			country=CASE WHEN excluded.country != '' THEN excluded.country ELSE geocode_cache.country END,
			lang=excluded.lang,
			updated_at=excluded.updated_at
	`, key, res.Label, res.City, res.Country, lang, time.Now().Unix())
}

// ReverseGeocode returns a clean Korean-preferred address for (lat, lon).
// If an existing cache entry is English or mixed English+Korean and was not yet converted via Nominatim Korean (lang != 'ko'),
// it upgrades it automatically via local Photon (only if clean Korean) -> Nominatim (accept-language=ko).
func (s *Store) ReverseGeocode(ctx context.Context, photonURL, nominatimURL string, lat, lon float64) (*GeocodeResult, error) {
	key := GridKey(lat, lon)
	var cached GeocodeResult
	var cachedLang string
	err := s.DB.QueryRowContext(ctx, `SELECT label, city, country, lang FROM geocode_cache WHERE grid_key = ?`, key).
		Scan(&cached.Label, &cached.City, &cached.Country, &cachedLang)
	hasCache := false
	if err == nil {
		hasCache = true
		if cached.Label != "" && (IsCleanKoreanAddress(cached.Label) || cachedLang == "ko") {
			return &cached, nil
		}
	} else if err != sql.ErrNoRows {
		return nil, err
	}

	// 1. Try fast local Photon first — only accept immediately if result is clean Korean (no English admin prefix!)
	var photonRes *GeocodeResult
	if strings.TrimSpace(photonURL) != "" {
		if r, pErr := queryPhoton(ctx, photonURL, lat, lon); pErr == nil && r != nil && r.Label != "" {
			photonRes = r
			if IsCleanKoreanAddress(r.Label) {
				s.saveGeocodeCache(ctx, key, *r, "ko")
				return r, nil
			}
		}
	}

	// 2. Query Nominatim with `accept-language=ko` (politely rate-limited for public nominatim.openstreetmap.org)
	if nomRes, nErr := queryNominatimKorean(ctx, nominatimURL, lat, lon); nErr == nil && nomRes != nil && nomRes.Label != "" {
		s.saveGeocodeCache(ctx, key, *nomRes, "ko")
		return nomRes, nil
	}

	// 3. Offline / Nominatim unavailable fallback
	if photonRes != nil {
		if !hasCache {
			s.saveGeocodeCache(ctx, key, *photonRes, "")
		}
		return photonRes, nil
	}
	if hasCache {
		return &cached, nil
	}
	return nil, nil
}

// ReverseGeocodeLocalPhoton tries only the fast local Photon instance and saves only if clean Korean is returned.
func (s *Store) ReverseGeocodeLocalPhoton(ctx context.Context, photonURL string, lat, lon float64) (*GeocodeResult, error) {
	if strings.TrimSpace(photonURL) == "" {
		return nil, nil
	}
	r, err := queryPhoton(ctx, photonURL, lat, lon)
	if err != nil || r == nil || r.Label == "" {
		return nil, err
	}
	if IsCleanKoreanAddress(r.Label) {
		s.saveGeocodeCache(ctx, GridKey(lat, lon), *r, "ko")
		return r, nil
	}
	return nil, nil
}

func queryPhoton(ctx context.Context, photonURL string, lat, lon float64) (*GeocodeResult, error) {
	base := strings.TrimRight(strings.TrimSpace(photonURL), "/")
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "http://" + base
	}
	client := &http.Client{Timeout: 2 * time.Second}

	urls := []string{
		fmt.Sprintf("%s/reverse?lat=%.6f&lon=%.6f&lang=default", base, lat, lon),
		fmt.Sprintf("%s/reverse?lat=%.6f&lon=%.6f", base, lat, lon),
	}
	for _, u := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusBadRequest {
			resp.Body.Close()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("photon status %d", resp.StatusCode)
		}
		var payload struct {
			Features []struct {
				Properties struct {
					Name     string `json:"name"`
					Street   string `json:"street"`
					District string `json:"district"`
					City     string `json:"city"`
					State    string `json:"state"`
					Country  string `json:"country"`
				} `json:"properties"`
			} `json:"features"`
		}
		decErr := json.NewDecoder(resp.Body).Decode(&payload)
		resp.Body.Close()
		if decErr != nil {
			return nil, decErr
		}
		if len(payload.Features) == 0 {
			return nil, nil
		}
		p := payload.Features[0].Properties
		parts := []string{}
		for _, seg := range []string{p.State, p.City, p.District, p.Street, p.Name} {
			seg = strings.TrimSpace(seg)
			if seg != "" && (len(parts) == 0 || parts[len(parts)-1] != seg) {
				parts = append(parts, seg)
			}
		}
		return &GeocodeResult{
			Label:   strings.Join(parts, " "),
			City:    p.City,
			Country: p.Country,
		}, nil
	}
	return nil, nil
}

func queryNominatimKorean(ctx context.Context, nominatimURL string, lat, lon float64) (*GeocodeResult, error) {
	base := strings.TrimRight(strings.TrimSpace(nominatimURL), "/")
	if base == "" {
		base = "https://nominatim.openstreetmap.org"
	}
	isPublicNominatim := strings.Contains(strings.ToLower(base), "nominatim.openstreetmap.org")

	// Strictly respect public Nominatim's 1 req/sec policy across all goroutines.
	if isPublicNominatim {
		nominatimMu.Lock()
		wait := 1150*time.Millisecond - time.Since(nominatimLast)
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				nominatimMu.Unlock()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		nominatimLast = time.Now()
		nominatimMu.Unlock()
	}

	u := fmt.Sprintf("%s/reverse?format=jsonv2&lat=%.6f&lon=%.6f&accept-language=ko", base, lat, lon)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "owntrack-lite/1.0 (self-hosted personal tracker)")
	req.Header.Set("Accept-Language", "ko-KR,ko;q=0.9")

	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nominatim status %d", resp.StatusCode)
	}

	var payload struct {
		DisplayName string `json:"display_name"`
		Address     struct {
			Country     string `json:"country"`
			CountryCode string `json:"country_code"`
			Province    string `json:"province"`
			State       string `json:"state"`
			City        string `json:"city"`
			County      string `json:"county"`
			Town        string `json:"town"`
			Village     string `json:"village"`
			CityDist    string `json:"city_district"`
			Borough     string `json:"borough"`
			Suburb      string `json:"suburb"`
			Quarter     string `json:"quarter"`
			Road        string `json:"road"`
		} `json:"address"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	cc := strings.ToLower(strings.TrimSpace(payload.Address.CountryCode))
	label := formatNominatimKorean(payload.DisplayName, cc)
	if label == "" {
		parts := []string{}
		if cc != "kr" && payload.Address.Country != "" {
			parts = append(parts, payload.Address.Country)
		}
		for _, seg := range []string{
			firstNonEmpty(payload.Address.Province, payload.Address.State),
			firstNonEmpty(payload.Address.City, payload.Address.County, payload.Address.Town, payload.Address.Village),
			firstNonEmpty(payload.Address.CityDist, payload.Address.Borough, payload.Address.Suburb, payload.Address.Quarter),
			payload.Address.Road,
		} {
			seg = strings.TrimSpace(seg)
			if seg != "" && (len(parts) == 0 || parts[len(parts)-1] != seg) {
				parts = append(parts, seg)
			}
		}
		label = strings.Join(parts, " ")
	}
	if label == "" {
		return nil, nil
	}
	city := firstNonEmpty(payload.Address.City, payload.Address.County, payload.Address.Town, payload.Address.Province, payload.Address.State)
	return &GeocodeResult{
		Label:   label,
		City:    city,
		Country: payload.Address.Country,
	}, nil
}

// formatNominatimKorean reverses Nominatim's comma-separated display_name into natural Korean big-to-small order,
// stripping postal codes and omitting "대한민국" for domestic Korean addresses.
func formatNominatimKorean(displayName, countryCode string) string {
	if strings.TrimSpace(displayName) == "" {
		return ""
	}
	raw := strings.Split(displayName, ",")
	parts := make([]string, 0, len(raw))
	for i := len(raw) - 1; i >= 0; i-- {
		seg := strings.TrimSpace(raw[i])
		if seg == "" || isPostalCodeToken(seg) {
			continue
		}
		if countryCode == "kr" && (seg == "대한민국" || strings.EqualFold(seg, "South Korea")) {
			continue
		}
		if len(parts) > 0 && parts[len(parts)-1] == seg {
			continue
		}
		parts = append(parts, seg)
	}
	if len(parts) > 6 {
		parts = parts[:6]
	}
	return strings.Join(parts, " ")
}

func isPostalCodeToken(s string) bool {
	if len(s) < 4 || len(s) > 10 {
		return false
	}
	digits := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			digits++
		} else if r != '-' && r != ' ' {
			return false
		}
	}
	return digits >= 4
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
