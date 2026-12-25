package proof

import (
	"context"
	"crypto/sha256"
	"encoding/asn1"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"owntrack-lite/internal/db"
)

func TestBuildAndValidateTSR(t *testing.T) {
	digest := sha256.Sum256([]byte("test-evidence-payload"))
	tsq, err := BuildTSQ(digest)
	if err != nil {
		t.Fatalf("BuildTSQ failed: %v", err)
	}
	if len(tsq) < 40 {
		t.Fatalf("TSQ unexpectedly short: %d", len(tsq))
	}

	// Build a minimal valid DER TimeStampResp (status=0 + token containing digest)
	type fakeResp struct {
		Status pkiStatusInfo
		Token  []byte
	}
	validTSR, err := asn1.Marshal(fakeResp{
		Status: pkiStatusInfo{Status: 0},
		Token:  append([]byte("mock-cms-signed-token:"), digest[:]...),
	})
	if err != nil {
		t.Fatalf("marshal mock TSR: %v", err)
	}
	if err := ValidateTSR(validTSR, digest); err != nil {
		t.Fatalf("ValidateTSR rejected valid TSR: %v", err)
	}

	otherDigest := sha256.Sum256([]byte("tampered"))
	if err := ValidateTSR(validTSR, otherDigest); err == nil {
		t.Fatalf("ValidateTSR should reject mismatched digest")
	}
}

func TestSealAndVerifyDayWithMockTSA(t *testing.T) {
	// Mock RFC 3161 TSA server that signs the exact requested digest
	tsaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/timestamp-query" {
			http.Error(w, "bad content-type", http.StatusUnsupportedMediaType)
			return
		}
		var req timeStampReq
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		if _, err := asn1.Unmarshal(body, &req); err != nil {
			http.Error(w, "bad tsq", http.StatusBadRequest)
			return
		}
		type fakeResp struct {
			Status pkiStatusInfo
			Token  []byte
		}
		tsr, _ := asn1.Marshal(fakeResp{
			Status: pkiStatusInfo{Status: 0},
			Token:  append([]byte("mock-tsa-token:"), req.MessageImprint.HashedMessage...),
		})
		w.Header().Set("Content-Type", "application/timestamp-reply")
		_, _ = w.Write(tsr)
	}))
	defer tsaSrv.Close()

	store, err := db.Open(filepath.Join(t.TempDir(), "proof.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	devID, _ := store.UpsertDevice(ctx, "ph", "owntracks/u/ph", 1000)

	day := "2026-11-25"
	fromTst, _, _, err := DayBounds(day, "Asia/Seoul")
	if err != nil {
		t.Fatalf("DayBounds: %v", err)
	}

	_, err = store.InsertPoint(ctx, &db.Point{
		DeviceID:   devID,
		Tst:        fromTst + 3600,
		Lat:        37.5665,
		Lon:        126.9780,
		ClientIP:   "203.0.113.5",
		ReceivedAt: time.Now().Unix(),
		Source:     "owntracks",
	})
	if err != nil {
		t.Fatalf("insert point: %v", err)
	}

	sealed, err := SealDay(ctx, store, day, "Asia/Seoul", tsaSrv.URL)
	if err != nil {
		t.Fatalf("SealDay: %v", err)
	}

	// Verify intact DB passes
	st := VerifyDayProof(ctx, store, sealed)
	if !st.Verified || st.Status != "verified" {
		t.Fatalf("expected verified, got %+v", st)
	}

	// Tamper with DB coordinate -> must be detected!
	if _, err := store.DB.Exec(`UPDATE points SET lat = lat + 0.001`); err != nil {
		t.Fatalf("tamper update: %v", err)
	}
	tampered := VerifyDayProof(ctx, store, sealed)
	if tampered.Verified || tampered.Status != "tampered" {
		t.Fatalf("expected tampered detection after DB edit, got %+v", tampered)
	}
}

func TestParseAutoSealTime(t *testing.T) {
	cases := []struct {
		in       string
		wantH    int
		wantM    int
		wantNorm string
	}{
		{"00:05", 0, 5, "00:05"},
		{"00:00", 0, 0, "00:00"},
		{"23:59", 23, 59, "23:59"},
		{" 03:15 ", 3, 15, "03:15"},
		{"", 0, 5, "00:05"},
		{"24:00", 0, 5, "00:05"},
		{"12:60", 0, 5, "00:05"},
		{"abc", 0, 5, "00:05"},
	}
	for _, tc := range cases {
		h, m, norm := ParseAutoSealTime(tc.in)
		if h != tc.wantH || m != tc.wantM || norm != tc.wantNorm {
			t.Errorf("ParseAutoSealTime(%q) = (%d, %d, %q), want (%d, %d, %q)",
				tc.in, h, m, norm, tc.wantH, tc.wantM, tc.wantNorm)
		}
	}
}

func TestNextAutoSealTime(t *testing.T) {
	loc, _ := LoadLocation("Asia/Seoul")
	cases := []struct {
		name        string
		now         time.Time
		hour, min   int
		sealedToday bool
		want        time.Time
	}{
		{
			name:        "before target not sealed",
			now:         time.Date(2026, 12, 25, 0, 2, 0, 0, loc),
			hour:        0,
			min:         5,
			sealedToday: false,
			want:        time.Date(2026, 12, 25, 0, 5, 0, 0, loc),
		},
		{
			name:        "exact target sealed",
			now:         time.Date(2026, 12, 25, 0, 5, 0, 0, loc),
			hour:        0,
			min:         5,
			sealedToday: true,
			want:        time.Date(2026, 12, 26, 0, 5, 0, 0, loc),
		},
		{
			name:        "evening sealed",
			now:         time.Date(2026, 12, 25, 19, 10, 0, 0, loc),
			hour:        0,
			min:         5,
			sealedToday: true,
			want:        time.Date(2026, 12, 26, 0, 5, 0, 0, loc),
		},
		{
			name:        "before target already sealed",
			now:         time.Date(2026, 12, 25, 0, 2, 0, 0, loc),
			hour:        0,
			min:         5,
			sealedToday: true,
			want:        time.Date(2026, 12, 26, 0, 5, 0, 0, loc),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NextAutoSealTime(tc.now, loc, tc.hour, tc.min, tc.sealedToday)
			if !got.Equal(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
