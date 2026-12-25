package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"owntrack-lite/internal/config"
	"owntrack-lite/internal/db"
	"owntrack-lite/internal/engine"
)

func setupShareTestServer(t *testing.T) (*Server, http.Handler, *db.Store) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	srv := &Server{
		Cfg: config.Config{
			BasicAuthUser: "admin",
			BasicAuthPass: "secret-admin-pass",
			DefaultMaxAcc: 150,
			TimeZone:      "Asia/Seoul",
		},
		Store: store,
	}
	return srv, srv.Handler(), store
}

func seedSharePoints(t *testing.T, store *db.Store, now int64) {
	t.Helper()
	ctx := context.Background()
	devID, err := store.UpsertDevice(ctx, "ph", "owntracks/me/Phone", now)
	if err != nil {
		t.Fatalf("upsert device: %v", err)
	}
	wifiID, err := store.UpsertWifi(ctx, "HomeSecretWiFi", "aa:bb:cc:dd:ee:ff", now)
	if err != nil {
		t.Fatalf("upsert wifi: %v", err)
	}
	pl := &db.Place{
		Name:      "우리집",
		Lat:       37.5665,
		Lon:       126.9780,
		RadiusM:   250,
		SSID:      "HomeSecretWiFi",
		MatchMode: "radius_only",
		Color:     "#0072B2",
		Priority:  10,
	}
	if err := store.CreatePlace(ctx, pl); err != nil {
		t.Fatalf("create place: %v", err)
	}

	batt := 85
	acc := 12.0
	pts := []db.Point{
		// Past day point (3 days ago)
		{DeviceID: devID, Tst: now - 3*86400, Lat: 35.1796, Lon: 129.0756, Acc: &acc, Batt: &batt, Conn: "m", ClientIP: "1.2.3.4", Source: "owntracks"},
		// History window point (1 day ago)
		{DeviceID: devID, Tst: now - 86400, Lat: 37.5665, Lon: 126.9780, Acc: &acc, Batt: &batt, Conn: "w", WifiID: wifiID, ClientIP: "5.6.7.8", Source: "owntracks"},
		// Recent live point (2 minutes ago)
		{DeviceID: devID, Tst: now - 120, Lat: 37.5700, Lon: 126.9820, Acc: &acc, Batt: &batt, Conn: "w", WifiID: wifiID, ClientIP: "9.9.9.9", Source: "owntracks"},
	}
	for i := range pts {
		if _, err := store.InsertPoint(ctx, &pts[i]); err != nil {
			t.Fatalf("insert point %d: %v", i, err)
		}
	}
}

func TestShareOwnerAuthAndPublicLiveSanitization(t *testing.T) {
	_, h, store := setupShareTestServer(t)
	now := time.Now().Unix()
	seedSharePoints(t, store, now)

	// Unauthenticated owner API should fail with 401
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/shares", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/shares, got %d", rec.Code)
	}

	// Authenticated create public live share (no password)
	body := `{"slug":"qwdjskfhej","name":"실시간 위치","mode":"live","live_trail_hours":6,"show_places":true}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/shares", bytes.NewBufferString(body))
	req.SetBasicAuth("admin", "secret-admin-pass")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create share, got %d: %s", rec.Code, rec.Body.String())
	}
	var created db.Share
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode share: %v", err)
	}
	if created.Slug != "qwdjskfhej" || created.HasPassword {
		t.Fatalf("unexpected share: %+v", created)
	}

	// Public viewer accesses meta without owner auth
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/qwdjskfhej?visit=1", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 public meta, got %d: %s", rec.Code, rec.Body.String())
	}

	// Owner /api/live requires auth and returns latest point including owner Wi-Fi
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/live", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/live, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/live", nil)
	req.SetBasicAuth("admin", "secret-admin-pass")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated /api/live, got %d: %s", rec.Code, rec.Body.String())
	}
	var ownerLive OwnerLiveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ownerLive); err != nil {
		t.Fatalf("decode owner live: %v", err)
	}
	if ownerLive.Latest == nil || ownerLive.Latest.SSID != "HomeSecretWiFi" {
		t.Fatalf("expected owner live point with SSID, got %+v", ownerLive.Latest)
	}

	// Default auto-generated slug should be 20 chars
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/shares", bytes.NewBufferString(`{"name":"자동슬러그","mode":"live","show_places":true,"allow_advanced_layers":true,"live_trail_hours":6}`))
	req.SetBasicAuth("admin", "secret-admin-pass")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 auto slug share, got %d", rec.Code)
	}
	var autoSh db.Share
	_ = json.Unmarshal(rec.Body.Bytes(), &autoSh)
	if len(autoSh.Slug) != 20 || !autoSh.AllowAdvancedLayers {
		t.Fatalf("expected 20-char auto slug with allow_advanced_layers=true, got %+v", autoSh)
	}

	// Sanitized places endpoint returns radii without SSID/BSSID when allow_advanced_layers+show_places are enabled
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/"+autoSh.Slug+"/places", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 share places, got %d", rec.Code)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("HomeSecretWiFi")) {
		t.Fatalf("place SSID leaked in /api/sharing/:slug/places: %s", rec.Body.String())
	}
	var sharePls []db.Place
	_ = json.Unmarshal(rec.Body.Bytes(), &sharePls)
	if len(sharePls) != 1 || sharePls[0].Name != "우리집" || sharePls[0].MatchMode != "radius_only" {
		t.Fatalf("unexpected sanitized share places: %+v", sharePls)
	}

	// Advanced raw=true on timeline still strips Wi-Fi/IP from raw_points
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/"+autoSh.Slug+"/timeline?collapse=false&raw=true", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 advanced share timeline, got %d", rec.Code)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("HomeSecretWiFi")) || bytes.Contains(rec.Body.Bytes(), []byte("9.9.9.9")) {
		t.Fatalf("sensitive wifi/ip leaked in advanced raw share timeline: %s", rec.Body.String())
	}

	// Re-fetch public meta for the assertion below
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/qwdjskfhej", nil)
	h.ServeHTTP(rec, req)
	var meta SharePublicMeta
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta.RequiresPassword || !meta.Unlocked || meta.Mode != "live" {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	// Public viewer accesses live + trail, and sensitive Wi-Fi/IP must be stripped
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/qwdjskfhej/live?trail=true", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 public live, got %d: %s", rec.Code, rec.Body.String())
	}
	rawJSON := rec.Body.String()
	if bytes.Contains([]byte(rawJSON), []byte("HomeSecretWiFi")) ||
		bytes.Contains([]byte(rawJSON), []byte("aa:bb:cc:dd:ee:ff")) ||
		bytes.Contains([]byte(rawJSON), []byte("9.9.9.9")) {
		t.Fatalf("sensitive wifi/ip leaked in public live response: %s", rawJSON)
	}
	var live ShareLiveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &live); err != nil {
		t.Fatalf("decode live: %v", err)
	}
	if live.Latest == nil || live.Latest.Lat != 37.5700 {
		t.Fatalf("unexpected latest point: %+v", live.Latest)
	}
	if live.Trail == nil || len(live.Trail.Items) != 1 {
		t.Fatalf("expected 1 trail item within 6h, got %+v", live.Trail)
	}
}

func TestSharePasswordGateAndRotation(t *testing.T) {
	_, h, store := setupShareTestServer(t)
	now := time.Now().Unix()
	seedSharePoints(t, store, now)

	// Create password-protected history share
	fromTst := now - 2*86400
	toTst := now - 3600
	payload, _ := json.Marshal(map[string]any{
		"slug":        "secretTrip01",
		"name":        "여행 기록",
		"mode":        "history",
		"from_tst":    fromTst,
		"to_tst":      toTst,
		"password":    "pass1234",
		"show_places": false,
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/shares", bytes.NewReader(payload))
	req.SetBasicAuth("admin", "secret-admin-pass")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create share failed: %d %s", rec.Code, rec.Body.String())
	}
	var sh db.Share
	_ = json.Unmarshal(rec.Body.Bytes(), &sh)
	if !sh.HasPassword {
		t.Fatalf("expected has_password=true")
	}

	// Meta before unlock: requires_password=true, unlocked=false, bounds hidden
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/secretTrip01", nil)
	h.ServeHTTP(rec, req)
	var meta SharePublicMeta
	_ = json.Unmarshal(rec.Body.Bytes(), &meta)
	if !meta.RequiresPassword || meta.Unlocked || meta.FromTst != 0 {
		t.Fatalf("expected locked meta without bounds, got %+v", meta)
	}

	// Timeline before unlock -> 401
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/secretTrip01/timeline", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 before unlock, got %d", rec.Code)
	}

	// Wrong password -> 401
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/sharing/secretTrip01/unlock", bytes.NewBufferString(`{"password":"wrong"}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", rec.Code)
	}

	// Correct password -> 200 + cookie
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/sharing/secretTrip01/unlock", bytes.NewBufferString(`{"password":"pass1234"}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on right password, got %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected unlock cookie to be set")
	}
	unlockCookie := cookies[0]

	// Timeline with cookie requesting wider range -> strictly clamped to [fromTst, toTst], and place name hidden
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/secretTrip01/timeline?from=1&to="+strconv.FormatInt(now+3600, 10), nil)
	req.AddCookie(unlockCookie)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 timeline with cookie, got %d", rec.Code)
	}
	var tl engine.TimelineResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &tl)
	if len(tl.Items) != 1 {
		t.Fatalf("expected exactly 1 clamped history point, got %d", len(tl.Items))
	}
	if tl.Items[0].PlaceName != "" || tl.Items[0].SSID != "" || tl.Items[0].ClientIP != "" {
		t.Fatalf("expected place/ssid/ip stripped, got %+v", tl.Items[0])
	}

	// History-only share should reject /live with 403
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/secretTrip01/live", nil)
	req.AddCookie(unlockCookie)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for /live on history share, got %d", rec.Code)
	}

	// Owner rotates password -> old cookie must be immediately rejected!
	updatePayload, _ := json.Marshal(map[string]any{
		"slug":        "secretTrip01",
		"name":        "여행 기록",
		"mode":        "history",
		"from_tst":    fromTst,
		"to_tst":      toTst,
		"password":    "newpass5678",
		"show_places": false,
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/shares/"+strconv.FormatInt(sh.ID, 10), bytes.NewReader(updatePayload))
	req.SetBasicAuth("admin", "secret-admin-pass")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update share failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/secretTrip01/timeline", nil)
	req.AddCookie(unlockCookie)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected old cookie to be invalidated after password change, got %d", rec.Code)
	}

	// Owner disables share -> 404
	disablePayload, _ := json.Marshal(map[string]any{
		"slug":     "secretTrip01",
		"name":     "여행 기록",
		"mode":     "history",
		"from_tst": fromTst,
		"to_tst":   toTst,
		"enabled":  false,
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/shares/"+strconv.FormatInt(sh.ID, 10), bytes.NewReader(disablePayload))
	req.SetBasicAuth("admin", "secret-admin-pass")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable share failed: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/sharing/secretTrip01", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for disabled share, got %d", rec.Code)
	}
}
