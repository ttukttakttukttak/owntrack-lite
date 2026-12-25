package api

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"owntrack-lite/internal/config"
	"owntrack-lite/internal/db"
	"owntrack-lite/internal/engine"
	"owntrack-lite/internal/owntracks"
	"owntrack-lite/internal/proof"
)

type geoJob struct {
	key string
	lat float64
	lon float64
}

type Server struct {
	Cfg      config.Config
	Store    *db.Store
	StaticFS fs.FS

	authOnce     sync.Once
	sessionKey   []byte
	limiter      *loginLimiter
	shareLimiter *loginLimiter
	backfill     *proof.BackfillManager

	geoOnce         sync.Once
	geoCh           chan geoJob
	geoPending      sync.Map
	geoBackfillOnce sync.Once
	geoBackfill     *db.GeocodeBackfillManager
}

func (s *Server) ensureGeoBackfill() *db.GeocodeBackfillManager {
	s.geoBackfillOnce.Do(func() {
		s.geoBackfill = db.NewGeocodeBackfillManager()
	})
	return s.geoBackfill
}

func (s *Server) enqueueKoreanGeocode(key string, lat, lon float64) {
	s.geoOnce.Do(func() {
		s.geoCh = make(chan geoJob, 256)
		go func() {
			for job := range s.geoCh {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				res, err := s.Store.ReverseGeocode(ctx, s.Cfg.PhotonURL, s.Cfg.NominatimURL, job.lat, job.lon)
				cancel()
				s.geoPending.Delete(job.key)
				if err == nil && res != nil && db.IsCleanKoreanAddress(res.Label) {
					log.Printf("[geocode] upgraded %s -> %s", job.key, res.Label)
				}
			}
		}()
	})
	if _, loaded := s.geoPending.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	select {
	case s.geoCh <- geoJob{key: key, lat: lat, lon: lon}:
	default:
		s.geoPending.Delete(key)
	}
}

func (s *Server) Handler() http.Handler {
	s.ensureAuthInit()
	mux := http.NewServeMux()

	ot := &owntracks.Handler{
		Store:      s.Store,
		TrustProxy: s.Cfg.TrustProxyAuth,
		LogLevel:   s.Cfg.LogIngest,
	}

	// Health & Auth endpoints (unauthenticated)
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	mux.HandleFunc("/api/auth/me", s.handleAuthMe)
	mux.HandleFunc("/api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("/api/auth/logout", s.handleAuthLogout)

	// Public location sharing endpoints (unauthenticated; optionally password-gated per link)
	mux.HandleFunc("/api/sharing/", s.handlePublicSharing)

	// OwnTracks ingestion endpoints (OwnTracks standard + Dawarich drop-in compatible)
	ingestAuth := s.wrapIngestAuth(ot)
	mux.Handle("/api/owntracks", ingestAuth)
	mux.Handle("/pub", ingestAuth)
	mux.Handle("/api/v1/owntracks/points", ingestAuth)

	// Protected App API endpoints
	mux.Handle("/api/stats", s.wrapUIAuth(http.HandlerFunc(s.handleStats)))
	mux.Handle("/api/stats/travel", s.wrapUIAuth(http.HandlerFunc(s.handleTravelStats)))
	mux.Handle("/api/devices", s.wrapUIAuth(http.HandlerFunc(s.handleDevices)))
	mux.Handle("/api/wifis", s.wrapUIAuth(http.HandlerFunc(s.handleWifis)))
	mux.Handle("/api/wifis/", s.wrapUIAuth(http.HandlerFunc(s.handleWifiHistory)))
	mux.Handle("/api/days", s.wrapUIAuth(http.HandlerFunc(s.handleDays)))
	mux.Handle("/api/live", s.wrapUIAuth(http.HandlerFunc(s.handleLive)))
	mux.Handle("/api/timeline", s.wrapUIAuth(http.HandlerFunc(s.handleTimeline)))
	mux.Handle("/api/export", s.wrapUIAuth(http.HandlerFunc(s.handleExport)))
	mux.Handle("/api/evidence/summary", s.wrapUIAuth(http.HandlerFunc(s.handleEvidenceSummary)))
	mux.Handle("/api/evidence/bundle", s.wrapUIAuth(http.HandlerFunc(s.handleEvidenceBundle)))
	mux.Handle("/api/proofs", s.wrapUIAuth(http.HandlerFunc(s.handleProofsList)))
	mux.Handle("/api/proofs/seal", s.wrapUIAuth(http.HandlerFunc(s.handleProofSeal)))
	mux.Handle("/api/proofs/backfill", s.wrapUIAuth(http.HandlerFunc(s.handleProofBackfill)))
	mux.Handle("/api/proofs/backfill/stop", s.wrapUIAuth(http.HandlerFunc(s.handleProofBackfillStop)))
	mux.Handle("/api/geocode", s.wrapUIAuth(http.HandlerFunc(s.handleGeocode)))
	mux.Handle("/api/geocode/backfill", s.wrapUIAuth(http.HandlerFunc(s.handleGeocodeBackfill)))
	mux.Handle("/api/geocode/backfill/stop", s.wrapUIAuth(http.HandlerFunc(s.handleGeocodeBackfillStop)))
	mux.Handle("/api/places", s.wrapUIAuth(http.HandlerFunc(s.handlePlaces)))
	mux.Handle("/api/places/", s.wrapUIAuth(http.HandlerFunc(s.handlePlaceByID)))
	mux.Handle("/api/shares", s.wrapUIAuth(http.HandlerFunc(s.handleShares)))
	mux.Handle("/api/shares/", s.wrapUIAuth(http.HandlerFunc(s.handleShareByID)))

	// Static SPA (serves Login UI cleanly when auth is enabled; all data APIs above require auth)
	mux.Handle("/", s.staticHandler())

	return s.withRequestLog(s.withSecurityHeaders(mux))
}

func (s *Server) checkToken(r *http.Request) bool {
	if s.Cfg.APIToken == "" {
		return true
	}
	if q := r.URL.Query().Get("api_key"); q != "" && subtle.ConstantTimeCompare([]byte(q), []byte(s.Cfg.APIToken)) == 1 {
		return true
	}
	if q := r.URL.Query().Get("token"); q != "" && subtle.ConstantTimeCompare([]byte(q), []byte(s.Cfg.APIToken)) == 1 {
		return true
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok := strings.TrimPrefix(h, "Bearer ")
		if subtle.ConstantTimeCompare([]byte(tok), []byte(s.Cfg.APIToken)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) checkBasic(r *http.Request) bool {
	if s.Cfg.BasicAuthUser == "" || s.Cfg.BasicAuthPass == "" {
		return false
	}
	u, p, ok := r.BasicAuth()
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(u), []byte(s.Cfg.BasicAuthUser)) == 1 &&
		VerifyAuthPassword(s.Cfg.BasicAuthPass, p)
}

func (s *Server) wrapIngestAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Cfg.APIToken == "" && s.Cfg.BasicAuthUser == "" {
			next.ServeHTTP(w, r)
			return
		}
		if (s.Cfg.APIToken != "" && s.checkToken(r)) || s.checkBasic(r) {
			next.ServeHTTP(w, r)
			return
		}
		log.Printf("[auth] ingest unauthorized path=%s ip=%s", r.URL.Path, s.clientIP(r))
		w.Header().Set("WWW-Authenticate", `Basic realm="owntrack-lite"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

func (s *Server) wrapUIAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, mode, ok := s.currentUIUser(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		// Defense-in-depth CSRF check for cookie-authenticated mutations.
		if mode == "session" && (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete) {
			if !checkSameOrigin(r) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-origin request blocked"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st, err := s.Store.GetStats(r.Context())
	if err != nil {
		internalError(w, "stats", err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleTravelStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tzOffset := queryInt64(r, "tz_offset", 9*3600)
	if tzOffset < -43200 || tzOffset > 50400 {
		tzOffset = 9 * 3600
	}
	rebuild := r.Method == http.MethodPost || r.URL.Query().Get("rebuild") == "true"
	res, err := s.Store.GetTravelStats(r.Context(), tzOffset, rebuild)
	if err != nil {
		internalError(w, "travel stats", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	devs, err := s.Store.ListDevices(r.Context())
	if err != nil {
		internalError(w, "devices", err)
		return
	}
	writeJSON(w, http.StatusOK, devs)
}

func (s *Server) handleWifis(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(search) > 128 {
		search = search[:128]
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	wifis, err := s.Store.ListWifis(r.Context(), search, limit)
	if err != nil {
		internalError(w, "wifis", err)
		return
	}
	writeJSON(w, http.StatusOK, wifis)
}

func (s *Server) handleWifiHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/wifis/")
	rest = strings.TrimSuffix(rest, "/history")
	id, err := strconv.ParseInt(strings.Trim(rest, "/"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "invalid wifi id", http.StatusBadRequest)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	hist, err := s.Store.GetWifiHistory(r.Context(), id, limit)
	if err == sql.ErrNoRows {
		http.Error(w, "wifi not found", http.StatusNotFound)
		return
	}
	if err != nil {
		internalError(w, "wifi history", err)
		return
	}
	writeJSON(w, http.StatusOK, hist)
}

func (s *Server) handleDays(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now().Unix()
	from := queryInt64(r, "from", now-90*86400)
	to := queryInt64(r, "to", now+86400)
	tzOffset := queryInt64(r, "tz_offset", 9*3600)
	if tzOffset < -43200 || tzOffset > 50400 {
		tzOffset = 9 * 3600
	}
	deviceID := queryInt64(r, "device_id", 0)

	days, err := s.Store.ListActiveDays(r.Context(), from, to, tzOffset, deviceID)
	if err != nil {
		internalError(w, "days", err)
		return
	}
	writeJSON(w, http.StatusOK, days)
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	started := time.Now()
	now := time.Now()
	from := queryInt64(r, "from", now.Add(-24*time.Hour).Unix())
	to := queryInt64(r, "to", now.Unix())
	deviceID := queryInt64(r, "device_id", 0)
	wifiID := queryInt64(r, "wifi_id", 0)
	maxAcc := queryFloat(r, "max_acc", s.Cfg.DefaultMaxAcc)
	collapse := r.URL.Query().Get("collapse") != "false"
	autoStay := r.URL.Query().Get("auto_stay") != "false"
	smoothSpikes := r.URL.Query().Get("smooth") != "false"
	includeRaw := r.URL.Query().Get("raw") == "true"

	const maxTimelinePts = 500000
	pts, err := s.Store.QueryPoints(r.Context(), from, to, deviceID, wifiID, maxTimelinePts+1)
	if err != nil {
		internalError(w, "timeline points", err)
		return
	}
	truncated := false
	if len(pts) > maxTimelinePts {
		truncated = true
		pts = pts[:maxTimelinePts]
	}
	places, err := s.Store.ListPlaces(r.Context())
	if err != nil {
		internalError(w, "timeline places", err)
		return
	}

	res := engine.BuildTimeline(pts, places, engine.TimelineOptions{
		MaxAccMeters:   maxAcc,
		CollapsePlaces: collapse,
		AutoStay:       autoStay,
		SmoothSpikes:   smoothSpikes,
		IncludeRawPts:  includeRaw,
	})
	if !includeRaw {
		pts = nil // release raw point slice before address enrichment & JSON encoding
	}
	res.Truncated = truncated

	// Enrich timeline items (and optional raw points) with cached reverse-geocoded addresses
	s.enrichTimelineAddresses(r.Context(), &res)

	log.Printf("[timeline] range=%s..%s raw=%d items=%d auto_stays=%d smoothed=%d noise=%d dur=%dms",
		time.Unix(from, 0).Format("2006-01-02"), time.Unix(to, 0).Format("2006-01-02"),
		res.RawCount, len(res.Items), res.AutoStayCount, res.SmoothedSpikes, res.FilteredNoise, time.Since(started).Milliseconds(),
	)

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) enrichTimelineAddresses(ctx context.Context, res *engine.TimelineResponse) {
	if len(res.Items) == 0 && len(res.RawPoints) == 0 {
		return
	}
	keySet := make(map[string]struct{}, min(len(res.Items)+len(res.RawPoints), 4096))
	keys := make([]string, 0, min(len(res.Items)+len(res.RawPoints), 4096))
	addKey := func(lat, lon float64) {
		k := db.GridKey(lat, lon)
		if _, ok := keySet[k]; !ok {
			keySet[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	for i := range res.Items {
		addKey(res.Items[i].Lat, res.Items[i].Lon)
	}
	for i := range res.RawPoints {
		addKey(res.RawPoints[i].Lat, res.RawPoints[i].Lon)
	}
	addrMap := s.Store.LookupAddressesDetailed(ctx, keys)

	// Collect unique coordinates that have missing or legacy non-Hangul addresses (prioritizing stays & newest items).
	type pendingCoord struct {
		key string
		lat float64
		lon float64
	}
	needKo := make([]pendingCoord, 0, 32)
	needSeen := make(map[string]struct{}, 32)
	collectNeed := func(lat, lon float64) {
		k := db.GridKey(lat, lon)
		if _, dup := needSeen[k]; dup {
			return
		}
		if cur, ok := addrMap[k]; ok && (db.IsCleanKoreanAddress(cur.Label) || cur.Lang == "ko") {
			return
		}
		needSeen[k] = struct{}{}
		needKo = append(needKo, pendingCoord{key: k, lat: lat, lon: lon})
	}
	// Priority 1: Stays (most prominent on map & sidebar)
	for i := len(res.Items) - 1; i >= 0 && len(needKo) < 40; i-- {
		if res.Items[i].Kind == "stay" {
			collectNeed(res.Items[i].Lat, res.Items[i].Lon)
		}
	}
	// Priority 2: Most recent items shown at the top of the right sidebar
	for i := len(res.Items) - 1; i >= 0 && len(needKo) < 40; i-- {
		collectNeed(res.Items[i].Lat, res.Items[i].Lon)
	}

	// Fast LAN Photon upgrade within a strict 250ms budget so domestic Korean addresses appear immediately.
	if s.Cfg.PhotonURL != "" && len(needKo) > 0 {
		budgetCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		resolvedCount := 0
		for _, nc := range needKo {
			if resolvedCount >= 15 || budgetCtx.Err() != nil {
				break
			}
			if got, err := s.Store.ReverseGeocodeLocalPhoton(budgetCtx, s.Cfg.PhotonURL, nc.lat, nc.lon); err == nil && got != nil && db.IsCleanKoreanAddress(got.Label) {
				addrMap[nc.key] = db.CachedAddress{Label: got.Label, Lang: "ko"}
				resolvedCount++
			}
		}
		cancel()
	}

	// Enqueue any remaining non-Hangul/mixed items for polite background Nominatim(accept-language=ko) upgrade.
	for _, nc := range needKo {
		if cur, ok := addrMap[nc.key]; ok && (db.IsCleanKoreanAddress(cur.Label) || cur.Lang == "ko") {
			continue
		}
		s.enqueueKoreanGeocode(nc.key, nc.lat, nc.lon)
	}

	for i := range res.Items {
		k := db.GridKey(res.Items[i].Lat, res.Items[i].Lon)
		if cur, ok := addrMap[k]; ok && cur.Label != "" {
			res.Items[i].Address = cur.Label
			if res.Items[i].IsAutoStay {
				res.Items[i].PlaceName = shortAutoPlaceName(cur.Label)
			}
		}
	}
	for i := range res.RawPoints {
		k := db.GridKey(res.RawPoints[i].Lat, res.RawPoints[i].Lon)
		if cur, ok := addrMap[k]; ok && cur.Label != "" {
			res.RawPoints[i].Address = cur.Label
		}
	}
}

func shortAutoPlaceName(addr string) string {
	parts := strings.Fields(strings.TrimSpace(addr))
	if len(parts) == 0 {
		return "방문 장소"
	}
	if len(parts) >= 2 {
		short := parts[len(parts)-2] + " " + parts[len(parts)-1]
		if len([]rune(short)) <= 20 {
			return short
		}
	}
	last := parts[len(parts)-1]
	if len([]rune(last)) > 18 {
		return string([]rune(last)[:18]) + "…"
	}
	return last
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now()
	from := queryInt64(r, "from", now.Add(-24*time.Hour).Unix())
	to := queryInt64(r, "to", now.Unix())
	deviceID := queryInt64(r, "device_id", 0)
	wifiID := queryInt64(r, "wifi_id", 0)
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	tzName := strings.TrimSpace(r.URL.Query().Get("tz"))
	if tzName == "" {
		tzName = s.Cfg.TimeZone
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.FixedZone("KST", 9*3600)
		tzName = "Asia/Seoul"
	}

	pts, err := s.Store.QueryPoints(r.Context(), from, to, deviceID, wifiID, 500000)
	if err != nil {
		internalError(w, "export points", err)
		return
	}
	places, err := s.Store.ListPlaces(r.Context())
	if err != nil {
		internalError(w, "export places", err)
		return
	}

	fromStr := time.Unix(from, 0).In(loc).Format("20060102_1504")
	toStr := time.Unix(to, 0).In(loc).Format("20060102_1504")

	if format == "json" {
		jsonBytes, jsonHash, err := buildDeterministicJSON(pts, places, from, to, loc, tzName)
		if err != nil {
			internalError(w, "export json marshal", err)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-SHA256", jsonHash)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="owntrack_evidence_%s_%s.json"`, fromStr, toStr))
		_, _ = w.Write(jsonBytes)
		return
	}

	expAddrMap := s.lookupPointAddresses(r.Context(), pts)
	csvBytes, csvHash := buildDeterministicCSV(pts, places, expAddrMap, loc, tzName)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-SHA256", csvHash)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="owntrack_evidence_%s_%s.csv"`, fromStr, toStr))
	_, _ = w.Write(csvBytes)
}

func (s *Server) handleGeocode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	lat, err1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, err2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if err1 != nil || err2 != nil || math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		http.Error(w, "invalid lat/lon", http.StatusBadRequest)
		return
	}
	res, err := s.Store.ReverseGeocode(r.Context(), s.Cfg.PhotonURL, s.Cfg.NominatimURL, lat, lon)
	if err != nil {
		log.Printf("[geocode] error: %v", err)
		writeJSON(w, http.StatusOK, map[string]any{"label": ""})
		return
	}
	if res == nil {
		writeJSON(w, http.StatusOK, map[string]any{"label": ""})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGeocodeBackfill(w http.ResponseWriter, r *http.Request) {
	mgr := s.ensureGeoBackfill()
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, mgr.Status(r.Context(), s.Store))
	case http.MethodPost:
		st := mgr.Start(s.Store, s.Cfg.PhotonURL, s.Cfg.NominatimURL)
		writeJSON(w, http.StatusOK, st)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleGeocodeBackfillStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	mgr := s.ensureGeoBackfill()
	writeJSON(w, http.StatusOK, mgr.Stop())
}

func (s *Server) handlePlaces(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		places, err := s.Store.ListPlaces(r.Context())
		if err != nil {
			internalError(w, "list places", err)
			return
		}
		writeJSON(w, http.StatusOK, places)
	case http.MethodPost:
		var p db.Place
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&p); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if err := s.Store.CreatePlace(r.Context(), &p); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusCreated, p)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handlePlaceByID(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/api/places/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPut:
		var p db.Place
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&p); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		p.ID = id
		if err := s.Store.UpdatePlace(r.Context(), &p); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, p)
	case http.MethodDelete:
		if err := s.Store.DeletePlace(r.Context(), id); err != nil {
			internalError(w, "delete place", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) staticHandler() http.Handler {
	if s.Cfg.StaticDevDir != "" {
		return spaFileServer(os.DirFS(s.Cfg.StaticDevDir))
	}
	if s.StaticFS != nil {
		return spaFileServer(s.StaticFS)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "frontend not built", http.StatusNotFound)
	})
}

func spaFileServer(fsys fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(r.URL.Path)), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if f, err := fsys.Open(clean); err == nil {
			f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		fileServer.ServeHTTP(w, r2)
	})
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=()")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: https://tile.openstreetmap.org https://*.tile.openstreetmap.org https://server.arcgisonline.com https://*.google.com https://*.tile.opentopomap.org; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")

		// Only emit CORS headers when CORS_ORIGIN is explicitly configured.
		if s.Cfg.CORSOrigin != "" {
			h.Set("Access-Control-Allow-Origin", s.Cfg.CORSOrigin)
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func internalError(w http.ResponseWriter, op string, err error) {
	log.Printf("[api] %s error: %v", op, err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func queryInt64(r *http.Request, key string, fallback int64) int64 {
	if v := r.URL.Query().Get(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return fallback
}

func queryFloat(r *http.Request, key string, fallback float64) float64 {
	if v := r.URL.Query().Get(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	}
	return fallback
}

// sanitizeCSVCell mitigates CSV formula injection in spreadsheet apps like Excel.
func sanitizeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	default:
		return s
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (s *Server) withRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/api/health" || strings.HasPrefix(path, "/assets/") {
			next.ServeHTTP(w, r)
			return
		}
		started := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)

		// Log all API/ingest endpoints and any non-200/304 responses; mask secrets in query string.
		isIngestPath := path == "/api/v1/owntracks/points" || path == "/api/owntracks" || path == "/pub"
		if isIngestPath && sw.status < 400 && config.NormalizeLogIngest(s.Cfg.LogIngest) != "debug" {
			return
		}
		if strings.HasPrefix(path, "/api/") || path == "/pub" || sw.status >= 400 {
			q := r.URL.Query()
			if q.Has("api_key") {
				q.Set("api_key", "***")
			}
			if q.Has("token") {
				q.Set("token", "***")
			}
			qs := q.Encode()
			target := path
			if qs != "" {
				target += "?" + qs
			}
			log.Printf("[http] %s %s -> %d (%dB, %dms) ip=%s",
				r.Method, target, sw.status, sw.bytes, time.Since(started).Milliseconds(), s.clientIP(r),
			)
		}
	})
}
