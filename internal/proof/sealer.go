package proof

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"owntrack-lite/internal/db"
)

// DailyManifest is the deterministic JSON document timestamped directly by the RFC 3161 TSA.
type DailyManifest struct {
	Day                string `json:"day"`
	TZ                 string `json:"tz"`
	FromTst            int64  `json:"from_tst"`
	ToTst              int64  `json:"to_tst"`
	PointCount         int64  `json:"point_count"`
	PointsSHA256       string `json:"points_sha256"`
	PrevManifestSHA256 string `json:"prev_manifest_sha256,omitempty"`
}

// DayProofStatus is returned to the UI/report with real-time DB integrity verification.
type DayProofStatus struct {
	Day                string `json:"day"`
	Sealed             bool   `json:"sealed"`
	Verified           bool   `json:"verified"`
	Status             string `json:"status"` // "verified" | "tampered" | "unsealed" | "no_tsr"
	PointCount         int64  `json:"point_count"`
	LivePointCount     int64  `json:"live_point_count"`
	PointsSHA256       string `json:"points_sha256,omitempty"`
	ManifestSHA256     string `json:"manifest_sha256,omitempty"`
	PrevManifestSHA256 string `json:"prev_manifest_sha256,omitempty"`
	TSAURL             string `json:"tsa_url,omitempty"`
	SealedAt           int64  `json:"sealed_at,omitempty"`
	TSRBytes           int    `json:"tsr_bytes,omitempty"`
	CanSeal            bool   `json:"can_seal"`
}

// CanonicalPoint is an immutable projection of db.Point (excluding mutable geocode cache labels)
// so reverse-geocode cache refreshes never invalidate historical seals.
type CanonicalPoint struct {
	ID         int64    `json:"id"`
	DeviceID   int64    `json:"device_id"`
	DeviceName string   `json:"device_name,omitempty"`
	TID        string   `json:"tid,omitempty"`
	Tst        int64    `json:"tst"`
	Lat        float64  `json:"lat"`
	Lon        float64  `json:"lon"`
	Acc        *float64 `json:"acc,omitempty"`
	Alt        *float64 `json:"alt,omitempty"`
	Vel        *float64 `json:"vel,omitempty"`
	Cog        *float64 `json:"cog,omitempty"`
	Batt       *int     `json:"batt,omitempty"`
	BS         *int     `json:"bs,omitempty"`
	Conn       string   `json:"conn,omitempty"`
	Trig       string   `json:"trig,omitempty"`
	SSID       string   `json:"ssid,omitempty"`
	BSSID      string   `json:"bssid,omitempty"`
	ClientIP   string   `json:"client_ip,omitempty"`
	ReceivedAt int64    `json:"received_at,omitempty"`
	Source     string   `json:"source,omitempty"`
}

func CanonicalPointsJSON(pts []db.Point) ([]byte, string, error) {
	canon := make([]CanonicalPoint, len(pts))
	for i, p := range pts {
		canon[i] = CanonicalPoint{
			ID:         p.ID,
			DeviceID:   p.DeviceID,
			DeviceName: p.DeviceName,
			TID:        p.TID,
			Tst:        p.Tst,
			Lat:        p.Lat,
			Lon:        p.Lon,
			Acc:        p.Acc,
			Alt:        p.Alt,
			Vel:        p.Vel,
			Cog:        p.Cog,
			Batt:       p.Batt,
			BS:         p.BS,
			Conn:       p.Conn,
			Trig:       p.Trig,
			SSID:       p.SSID,
			BSSID:      p.BSSID,
			ClientIP:   p.ClientIP,
			ReceivedAt: p.ReceivedAt,
			Source:     p.Source,
		}
	}
	raw, err := json.Marshal(canon)
	if err != nil {
		return nil, "", err
	}
	raw = append(raw, '\n')
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), nil
}

func LoadLocation(tzName string) (*time.Location, string) {
	if tzName == "" {
		tzName = "Asia/Seoul"
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return time.FixedZone("KST", 9*3600), "Asia/Seoul"
	}
	return loc, tzName
}

func DayBounds(dayStr, tzName string) (fromTst, toTst int64, normTZ string, err error) {
	loc, tz := LoadLocation(tzName)
	t, err := time.ParseInLocation("2006-01-02", dayStr, loc)
	if err != nil {
		return 0, 0, tz, fmt.Errorf("invalid day format (expected YYYY-MM-DD): %w", err)
	}
	start := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1).Add(-time.Second)
	return start.Unix(), end.Unix(), tz, nil
}

// SealDay computes the canonical SHA-256 of all raw points on dayStr, links it to the previous sealed day's
// manifest hash, requests a free RFC 3161 TSA timestamp, and stores the seal in daily_proofs.
func SealDay(ctx context.Context, store *db.Store, dayStr, tzName, customTSAURL string) (*db.DailyProof, error) {
	fromTst, toTst, normTZ, err := DayBounds(dayStr, tzName)
	if err != nil {
		return nil, err
	}

	pts, err := store.QueryPoints(ctx, fromTst, toTst, 0, 0, 500000)
	if err != nil {
		return nil, fmt.Errorf("query day points: %w", err)
	}
	if len(pts) == 0 {
		return nil, fmt.Errorf("no points recorded on %s", dayStr)
	}

	_, pointsHash, err := CanonicalPointsJSON(pts)
	if err != nil {
		return nil, err
	}

	prevHash, err := store.GetPrevManifestHash(ctx, dayStr)
	if err != nil {
		return nil, fmt.Errorf("get prev manifest hash: %w", err)
	}

	manifest := DailyManifest{
		Day:                dayStr,
		TZ:                 normTZ,
		FromTst:            fromTst,
		ToTst:              toTst,
		PointCount:         int64(len(pts)),
		PointsSHA256:       pointsHash,
		PrevManifestSHA256: prevHash,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	manifestBytes = append(manifestBytes, '\n')
	manifestSum := sha256.Sum256(manifestBytes)
	manifestHash := hex.EncodeToString(manifestSum[:])

	tsr, usedURL, err := RequestTimestampDigest(ctx, manifestSum, customTSAURL)
	if err != nil {
		return nil, fmt.Errorf("rfc3161 tsa seal failed: %w", err)
	}

	p := &db.DailyProof{
		Day:                dayStr,
		TZ:                 normTZ,
		FromTst:            fromTst,
		ToTst:              toTst,
		PointCount:         int64(len(pts)),
		PointsSHA256:       pointsHash,
		PrevManifestSHA256: prevHash,
		ManifestJSON:       string(manifestBytes),
		ManifestSHA256:     manifestHash,
		TSAURL:             usedURL,
		TSRBlob:            tsr,
		SealedAt:           time.Now().Unix(),
	}
	if err := store.SaveDailyProof(ctx, p); err != nil {
		return nil, fmt.Errorf("save daily proof: %w", err)
	}
	return p, nil
}

// VerifyDayProof re-hashes live SQLite points for the sealed day and checks both the points hash and the TSR blob.
func VerifyDayProof(ctx context.Context, store *db.Store, p *db.DailyProof) DayProofStatus {
	st := DayProofStatus{
		Day:                p.Day,
		Sealed:             true,
		PointCount:         p.PointCount,
		PointsSHA256:       p.PointsSHA256,
		ManifestSHA256:     p.ManifestSHA256,
		PrevManifestSHA256: p.PrevManifestSHA256,
		TSAURL:             p.TSAURL,
		SealedAt:           p.SealedAt,
		TSRBytes:           len(p.TSRBlob),
	}

	pts, err := store.QueryPoints(ctx, p.FromTst, p.ToTst, 0, 0, 500000)
	if err != nil {
		st.Status = "tampered"
		return st
	}
	st.LivePointCount = int64(len(pts))
	_, livePointsHash, err := CanonicalPointsJSON(pts)
	if err != nil {
		st.Status = "tampered"
		return st
	}

	manifestDigestBytes, err := hex.DecodeString(p.ManifestSHA256)
	if err != nil || len(manifestDigestBytes) != 32 {
		st.Status = "tampered"
		return st
	}
	var manifestDigest [32]byte
	copy(manifestDigest[:], manifestDigestBytes)

	if len(p.TSRBlob) == 0 {
		st.Status = "no_tsr"
		return st
	}
	if ValidateTSR(p.TSRBlob, manifestDigest) != nil {
		st.Status = "tampered"
		return st
	}
	if livePointsHash != p.PointsSHA256 || int64(len(pts)) != p.PointCount {
		st.Status = "tampered"
		return st
	}

	st.Verified = true
	st.Status = "verified"
	return st
}

// ParseAutoSealTime parses an HH:MM string (24-hour clock).
// Defaults to 00:05 when empty or invalid.
func ParseAutoSealTime(hhmm string) (hour, min int, normalized string) {
	s := strings.TrimSpace(hhmm)
	if s == "" {
		return 0, 5, "00:05"
	}
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		log.Printf("[proof] invalid AUTO_TSA_TIME=%q, falling back to 00:05", hhmm)
		return 0, 5, "00:05"
	}
	h, errH := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, errM := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		log.Printf("[proof] invalid AUTO_TSA_TIME=%q, falling back to 00:05", hhmm)
		return 0, 5, "00:05"
	}
	return h, m, fmt.Sprintf("%02d:%02d", h, m)
}

// NextAutoSealTime returns the next wall-clock occurrence of hour:min in loc.
// If sealedToday is false and now is before today's target time, it returns today's target;
// otherwise it returns tomorrow's target.
func NextAutoSealTime(now time.Time, loc *time.Location, hour, min int, sealedToday bool) time.Time {
	nowLocal := now.In(loc)
	todayTarget := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), hour, min, 0, 0, loc)
	if !sealedToday && nowLocal.Before(todayTarget) {
		return todayTarget
	}
	return time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()+1, hour, min, 0, 0, loc)
}

// StartAutoSealer runs a lightweight background goroutine that automatically seals yesterday's
// completed day with a free RFC 3161 TSA timestamp at the configured wall-clock time (default 00:05).
func StartAutoSealer(ctx context.Context, store *db.Store, tzName, customTSAURL, sealTimeHHMM string) {
	loc, normTZ := LoadLocation(tzName)
	hour, min, normTime := ParseAutoSealTime(sealTimeHHMM)

	trySealYesterday := func() (done bool, retryableErr bool) {
		yesterday := time.Now().In(loc).AddDate(0, 0, -1).Format("2006-01-02")
		existing, err := store.GetDailyProof(ctx, yesterday)
		if err != nil {
			log.Printf("[proof] auto-seal check %s failed (will retry in 15m): %v", yesterday, err)
			return false, true
		}
		if existing != nil {
			return true, false
		}
		fromTst, toTst, _, err := DayBounds(yesterday, normTZ)
		if err != nil {
			return true, false
		}
		pts, err := store.QueryPoints(ctx, fromTst, toTst, 0, 0, 1)
		if err != nil {
			log.Printf("[proof] auto-seal query %s failed (will retry in 15m): %v", yesterday, err)
			return false, true
		}
		if len(pts) == 0 {
			return true, false
		}
		sealCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		p, err := SealDay(sealCtx, store, yesterday, normTZ, customTSAURL)
		if err != nil {
			log.Printf("[proof] auto-seal %s failed (will retry in 15m): %v", yesterday, err)
			return false, true
		}
		log.Printf("[proof] auto-sealed %s via %s (%d pts, sha256=%s)", p.Day, p.TSAURL, p.PointCount, p.ManifestSHA256[:12])
		return true, false
	}

	go func() {
		select {
		case <-time.After(10 * time.Second):
		case <-ctx.Done():
			return
		}

		nowLocal := time.Now().In(loc)
		todayTarget := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), hour, min, 0, 0, loc)
		doneForDay := false
		retryAfterFail := false
		if !nowLocal.Before(todayTarget) {
			doneForDay, retryAfterFail = trySealYesterday()
		}

		for {
			now := time.Now()
			tomorrowOrToday := NextAutoSealTime(now, loc, hour, min, doneForDay)
			var nextRun time.Time
			if retryAfterFail {
				retryAt := now.In(loc).Add(15 * time.Minute)
				if retryAt.Before(tomorrowOrToday) {
					nextRun = retryAt
				} else {
					nextRun = tomorrowOrToday
				}
			} else {
				nextRun = tomorrowOrToday
				log.Printf("[proof] auto-sealer scheduled daily at %s (%s), next run at %s",
					normTime, normTZ, nextRun.Format("2006-01-02 15:04:05 MST"))
			}

			d := time.Until(nextRun)
			if d < time.Second {
				d = time.Second
			}
			timer := time.NewTimer(d)
			select {
			case <-timer.C:
				doneForDay, retryAfterFail = trySealYesterday()
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}
	}()
}
