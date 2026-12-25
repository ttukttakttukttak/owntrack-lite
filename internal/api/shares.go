package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"owntrack-lite/internal/db"
	"owntrack-lite/internal/engine"
)

const shareCookiePrefix = "owntrack_share_"
const shareUnlockTTL = 24 * time.Hour

type shareUpsertRequest struct {
	Slug                string `json:"slug"`
	Name                string `json:"name"`
	Mode                string `json:"mode"`
	DeviceID            int64  `json:"device_id"`
	FromTst             int64  `json:"from_tst"`
	ToTst               int64  `json:"to_tst"`
	LiveTrailHours      int    `json:"live_trail_hours"`
	Password            string `json:"password"`
	ClearPassword       bool   `json:"clear_password"`
	ShowPlaces          *bool  `json:"show_places"`
	AllowAdvancedLayers *bool  `json:"allow_advanced_layers"`
	ExpiresAt           int64  `json:"expires_at"`
	Enabled             *bool  `json:"enabled"`
}

type SharePublicMeta struct {
	Slug                string `json:"slug"`
	Name                string `json:"name"`
	Mode                string `json:"mode"`
	RequiresPassword    bool   `json:"requires_password"`
	Unlocked            bool   `json:"unlocked"`
	ExpiresAt           int64  `json:"expires_at"`
	FromTst             int64  `json:"from_tst,omitempty"`
	ToTst               int64  `json:"to_tst,omitempty"`
	LiveTrailHours      int    `json:"live_trail_hours,omitempty"`
	ShowPlaces          bool   `json:"show_places,omitempty"`
	AllowAdvancedLayers bool   `json:"allow_advanced_layers,omitempty"`
	ServerTime          int64  `json:"server_time"`
}

type ShareLivePoint struct {
	Tst        int64    `json:"tst"`
	Lat        float64  `json:"lat"`
	Lon        float64  `json:"lon"`
	Acc        *float64 `json:"acc,omitempty"`
	Alt        *float64 `json:"alt,omitempty"`
	Vel        *float64 `json:"vel,omitempty"`
	Batt       *int     `json:"batt,omitempty"`
	BS         *int     `json:"bs,omitempty"`
	Conn       string   `json:"conn,omitempty"`
	DeviceName string   `json:"device_name,omitempty"`
	PlaceName  string   `json:"place_name,omitempty"`
	PlaceColor string   `json:"place_color,omitempty"`
	Address    string   `json:"address,omitempty"`
}

type ShareLiveResponse struct {
	Latest     *ShareLivePoint          `json:"latest"`
	Trail      *engine.TimelineResponse `json:"trail,omitempty"`
	ServerTime int64                    `json:"server_time"`
}

type OwnerLivePoint struct {
	ShareLivePoint
	DeviceID int64  `json:"device_id"`
	SSID     string `json:"ssid,omitempty"`
	BSSID    string `json:"bssid,omitempty"`
	ClientIP string `json:"client_ip,omitempty"`
}

type OwnerLiveResponse struct {
	Latest     *OwnerLivePoint `json:"latest"`
	ServerTime int64           `json:"server_time"`
}

func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	deviceID := queryInt64(r, "device_id", 0)
	pt, err := s.Store.GetLatestPoint(r.Context(), deviceID)
	if err != nil {
		internalError(w, "owner live point", err)
		return
	}
	now := time.Now().Unix()
	resp := OwnerLiveResponse{ServerTime: now}
	if pt != nil {
		lp := &OwnerLivePoint{
			ShareLivePoint: ShareLivePoint{
				Tst:        pt.Tst,
				Lat:        pt.Lat,
				Lon:        pt.Lon,
				Acc:        pt.Acc,
				Alt:        pt.Alt,
				Vel:        pt.Vel,
				Batt:       pt.Batt,
				BS:         pt.BS,
				Conn:       pt.Conn,
				DeviceName: pt.DeviceName,
			},
			DeviceID: pt.DeviceID,
			SSID:     pt.SSID,
			BSSID:    pt.BSSID,
			ClientIP: pt.ClientIP,
		}
		if places, err := s.Store.ListPlaces(r.Context()); err == nil {
			if pl := engine.MatchPlace(*pt, places); pl != nil {
				lp.PlaceName = pl.Name
				lp.PlaceColor = pl.Color
			}
		}
		lp.Address = s.resolveLiveAddress(r.Context(), pt.Lat, pt.Lon)
		resp.Latest = lp
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) resolveLiveAddress(ctx context.Context, lat, lon float64) string {
	k := db.GridKey(lat, lon)
	addrMap := s.Store.LookupAddressesDetailed(ctx, []string{k})
	addr := ""
	if cur, ok := addrMap[k]; ok && cur.Label != "" {
		addr = cur.Label
	}
	if addr == "" || !db.IsCleanKoreanAddress(addr) {
		if s.Cfg.PhotonURL != "" {
			budgetCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
			if got, err := s.Store.ReverseGeocodeLocalPhoton(budgetCtx, s.Cfg.PhotonURL, lat, lon); err == nil && got != nil && got.Label != "" {
				addr = got.Label
			}
			cancel()
		}
		if addr == "" || !db.IsCleanKoreanAddress(addr) {
			s.enqueueKoreanGeocode(k, lat, lon)
		}
	}
	return addr
}

func (s *Server) signShareCookie(slug, pwVer string, exp int64) string {
	s.ensureAuthInit()
	payload := slug + "." + pwVer + "." + strconv.FormatInt(exp, 10)
	mac := hmac.New(sha256.New, s.sessionKey)
	_, _ = mac.Write([]byte("share|" + payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

func (s *Server) verifyShareCookie(r *http.Request, sh *db.Share) bool {
	if !sh.HasPassword {
		return true
	}
	s.ensureAuthInit()
	c, err := r.Cookie(shareCookiePrefix + sh.Slug)
	if err != nil || c.Value == "" {
		return false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 4 {
		return false
	}
	slug, pwVer, expStr, sig := parts[0], parts[1], parts[2], parts[3]
	if slug != sh.Slug {
		return false
	}
	expectedVer := db.SharePasswordVersion(sh.PasswordHash)
	if subtle.ConstantTimeCompare([]byte(pwVer), []byte(expectedVer)) != 1 {
		return false
	}
	payload := slug + "." + pwVer + "." + expStr
	mac := hmac.New(sha256.New, s.sessionKey)
	_, _ = mac.Write([]byte("share|" + payload))
	expectedSig := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(sig), []byte(expectedSig)) != 1 {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return true
}

// =========================================================================
// Owner Share Management APIs (Protected by wrapUIAuth)
// =========================================================================

func (s *Server) handleShares(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		shares, err := s.Store.ListShares(r.Context())
		if err != nil {
			internalError(w, "list shares", err)
			return
		}
		writeJSON(w, http.StatusOK, shares)

	case http.MethodPost:
		var req shareUpsertRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		pwHash := ""
		if req.Password != "" {
			if len(req.Password) > 128 {
				http.Error(w, "비밀번호는 128자 이하여야 합니다", http.StatusBadRequest)
				return
			}
			var err error
			pwHash, err = db.HashSharePassword(req.Password)
			if err != nil {
				internalError(w, "hash share password", err)
				return
			}
		}
		showPlaces := true
		if req.ShowPlaces != nil {
			showPlaces = *req.ShowPlaces
		}
		allowAdv := false
		if req.AllowAdvancedLayers != nil {
			allowAdv = *req.AllowAdvancedLayers
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		sh := &db.Share{
			Slug:                strings.TrimSpace(req.Slug),
			Name:                req.Name,
			Mode:                req.Mode,
			DeviceID:            req.DeviceID,
			FromTst:             req.FromTst,
			ToTst:               req.ToTst,
			LiveTrailHours:      req.LiveTrailHours,
			PasswordHash:        pwHash,
			ShowPlaces:          showPlaces,
			AllowAdvancedLayers: allowAdv,
			ExpiresAt:           req.ExpiresAt,
			Enabled:             enabled,
		}
		if err := s.Store.CreateShare(r.Context(), sh); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusCreated, sh)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleShareByID(w http.ResponseWriter, r *http.Request) {
	idStr := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/shares/"), "/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "invalid share id", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodPut:
		existing, err := s.Store.GetShareByID(r.Context(), id)
		if err == sql.ErrNoRows {
			http.Error(w, "공유 링크를 찾을 수 없습니다", http.StatusNotFound)
			return
		}
		if err != nil {
			internalError(w, "get share", err)
			return
		}

		var req shareUpsertRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		pwHash := existing.PasswordHash
		if req.ClearPassword {
			pwHash = ""
		} else if req.Password != "" {
			if len(req.Password) > 128 {
				http.Error(w, "비밀번호는 128자 이하여야 합니다", http.StatusBadRequest)
				return
			}
			pwHash, err = db.HashSharePassword(req.Password)
			if err != nil {
				internalError(w, "hash share password", err)
				return
			}
		}

		slug := strings.TrimSpace(req.Slug)
		if slug == "" {
			slug = existing.Slug
		}
		showPlaces := existing.ShowPlaces
		if req.ShowPlaces != nil {
			showPlaces = *req.ShowPlaces
		}
		allowAdv := existing.AllowAdvancedLayers
		if req.AllowAdvancedLayers != nil {
			allowAdv = *req.AllowAdvancedLayers
		}
		enabled := existing.Enabled
		if req.Enabled != nil {
			enabled = *req.Enabled
		}

		updated := &db.Share{
			ID:                  existing.ID,
			Slug:                slug,
			Name:                req.Name,
			Mode:                req.Mode,
			DeviceID:            req.DeviceID,
			FromTst:             req.FromTst,
			ToTst:               req.ToTst,
			LiveTrailHours:      req.LiveTrailHours,
			PasswordHash:        pwHash,
			ShowPlaces:          showPlaces,
			AllowAdvancedLayers: allowAdv,
			ExpiresAt:           req.ExpiresAt,
			Enabled:             enabled,
			ViewCount:           existing.ViewCount,
			LastViewedAt:        existing.LastViewedAt,
			CreatedAt:           existing.CreatedAt,
		}
		if err := s.Store.UpdateShare(r.Context(), updated); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, updated)

	case http.MethodDelete:
		err := s.Store.DeleteShare(r.Context(), id)
		if err == sql.ErrNoRows {
			http.Error(w, "공유 링크를 찾을 수 없습니다", http.StatusNotFound)
			return
		}
		if err != nil {
			internalError(w, "delete share", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// =========================================================================
// Public Sharing Viewer APIs (Unauthenticated, optionally password-gated)
// =========================================================================

func (s *Server) handlePublicSharing(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/sharing/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "공유 링크를 찾을 수 없습니다."})
		return
	}

	parts := strings.Split(rest, "/")
	slug := parts[0]
	action := ""
	if len(parts) == 2 {
		action = parts[1]
	} else if len(parts) > 2 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}

	if err := db.ValidateShareSlug(slug); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "공유 링크를 찾을 수 없습니다."})
		return
	}

	sh, err := s.Store.GetShareBySlug(r.Context(), slug)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "공유 링크를 찾을 수 없거나 만료되었습니다."})
		return
	}
	if err != nil {
		internalError(w, "get share by slug", err)
		return
	}

	now := time.Now().Unix()
	if !sh.IsActive(now) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "비활성화되었거나 만료된 공유 링크입니다."})
		return
	}

	switch action {
	case "":
		s.handlePublicShareMeta(w, r, sh, now)
	case "unlock":
		s.handlePublicShareUnlock(w, r, sh, now)
	case "live":
		s.handlePublicShareLive(w, r, sh, now)
	case "timeline":
		s.handlePublicShareTimeline(w, r, sh, now)
	case "days":
		s.handlePublicShareDays(w, r, sh, now)
	case "places":
		s.handlePublicSharePlaces(w, r, sh)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
	}
}

func (s *Server) handlePublicShareMeta(w http.ResponseWriter, r *http.Request, sh *db.Share, now int64) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	unlocked := s.verifyShareCookie(r, sh)

	// Record view once per initial page visit when unlocked (no password, or returning with cookie).
	if unlocked && r.URL.Query().Get("visit") == "1" {
		_ = s.Store.TouchShareView(r.Context(), sh.ID)
	}

	meta := SharePublicMeta{
		Slug:             sh.Slug,
		Name:             sh.Name,
		Mode:             sh.Mode,
		RequiresPassword: sh.HasPassword,
		Unlocked:         unlocked,
		ExpiresAt:        sh.ExpiresAt,
		ServerTime:       now,
	}
	if unlocked {
		meta.FromTst = sh.FromTst
		meta.ToTst = sh.ToTst
		meta.LiveTrailHours = sh.LiveTrailHours
		meta.ShowPlaces = sh.ShowPlaces
		meta.AllowAdvancedLayers = sh.AllowAdvancedLayers
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) handlePublicShareUnlock(w http.ResponseWriter, r *http.Request, sh *db.Share, now int64) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !checkSameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-origin request blocked"})
		return
	}
	s.ensureAuthInit()

	if !sh.HasPassword {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	limitKey := s.clientIP(r) + "|" + sh.Slug
	if !s.shareLimiter.allow(limitKey) {
		http.Error(w, "비밀번호 입력 시도가 너무 많습니다. 5분 후 다시 시도하세요.", http.StatusTooManyRequests)
		return
	}

	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	if !db.VerifySharePassword(sh.PasswordHash, body.Password) {
		s.shareLimiter.recordFailure(limitKey)
		log.Printf("[share] unlock failed slug=%q ip=%s", sh.Slug, s.clientIP(r))
		http.Error(w, "비밀번호가 올바르지 않습니다.", http.StatusUnauthorized)
		return
	}

	s.shareLimiter.reset(limitKey)
	_ = s.Store.TouchShareView(r.Context(), sh.ID)

	ttl := shareUnlockTTL
	exp := now + int64(ttl.Seconds())
	if sh.ExpiresAt > 0 && sh.ExpiresAt < exp {
		exp = sh.ExpiresAt
		ttl = time.Duration(max(exp-now, 60)) * time.Second
	}
	token := s.signShareCookie(sh.Slug, db.SharePasswordVersion(sh.PasswordHash), exp)
	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")

	http.SetCookie(w, &http.Cookie{
		Name:     shareCookiePrefix + sh.Slug,
		Value:    token,
		Path:     "/api/sharing/" + sh.Slug,
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePublicShareLive(w http.ResponseWriter, r *http.Request, sh *db.Share, now int64) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.verifyShareCookie(r, sh) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "비밀번호 확인이 필요합니다."})
		return
	}
	if sh.Mode != db.ShareModeLive && sh.Mode != db.ShareModeLiveAndHistory {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "실시간 위치 공유가 허용되지 않은 링크입니다."})
		return
	}

	pt, err := s.Store.GetLatestPoint(r.Context(), sh.DeviceID)
	if err != nil {
		internalError(w, "share live point", err)
		return
	}

	resp := ShareLiveResponse{
		ServerTime: now,
	}

	if pt != nil {
		lp := &ShareLivePoint{
			Tst:        pt.Tst,
			Lat:        pt.Lat,
			Lon:        pt.Lon,
			Acc:        pt.Acc,
			Alt:        pt.Alt,
			Vel:        pt.Vel,
			Batt:       pt.Batt,
			BS:         pt.BS,
			Conn:       pt.Conn,
			DeviceName: pt.DeviceName,
		}
		if sh.ShowPlaces {
			places, err := s.Store.ListPlaces(r.Context())
			if err == nil {
				if pl := engine.MatchPlace(*pt, places); pl != nil {
					lp.PlaceName = pl.Name
					lp.PlaceColor = pl.Color
				}
			}
		}
		lp.Address = s.resolveLiveAddress(r.Context(), pt.Lat, pt.Lon)
		resp.Latest = lp
	}

	if r.URL.Query().Get("trail") == "true" && sh.LiveTrailHours > 0 {
		trailTo := now
		if pt != nil && pt.Tst > trailTo {
			trailTo = pt.Tst
		}
		trailFrom := now - int64(sh.LiveTrailHours)*3600
		if sh.Mode == db.ShareModeLiveAndHistory && sh.FromTst > 0 && trailFrom < sh.FromTst {
			trailFrom = sh.FromTst
		}
		opts := s.shareTimelineOptions(r, sh)
		tl, err := s.buildSanitizedShareTimeline(r.Context(), sh, trailFrom, trailTo, opts)
		if err != nil {
			internalError(w, "share live trail", err)
			return
		}
		resp.Trail = tl
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePublicShareTimeline(w http.ResponseWriter, r *http.Request, sh *db.Share, now int64) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.verifyShareCookie(r, sh) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "비밀번호 확인이 필요합니다."})
		return
	}

	minBound, maxBound, allowed := shareTimeBounds(sh, now)
	if !allowed {
		writeJSON(w, http.StatusOK, emptyShareTimeline())
		return
	}

	from := queryInt64(r, "from", minBound)
	to := queryInt64(r, "to", maxBound)
	if minBound > 0 && from < minBound {
		from = minBound
	}
	if maxBound > 0 && to > maxBound {
		to = maxBound
	}
	if from > to {
		writeJSON(w, http.StatusOK, emptyShareTimeline())
		return
	}

	opts := s.shareTimelineOptions(r, sh)
	tl, err := s.buildSanitizedShareTimeline(r.Context(), sh, from, to, opts)
	if err != nil {
		internalError(w, "share timeline", err)
		return
	}
	writeJSON(w, http.StatusOK, tl)
}

func (s *Server) handlePublicSharePlaces(w http.ResponseWriter, r *http.Request, sh *db.Share) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.verifyShareCookie(r, sh) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "비밀번호 확인이 필요합니다."})
		return
	}
	if !sh.AllowAdvancedLayers || !sh.ShowPlaces {
		writeJSON(w, http.StatusOK, []db.Place{})
		return
	}
	places, err := s.Store.ListPlaces(r.Context())
	if err != nil {
		internalError(w, "share places", err)
		return
	}
	sanitized := make([]db.Place, 0, len(places))
	for _, pl := range places {
		sanitized = append(sanitized, db.Place{
			ID:        pl.ID,
			Name:      pl.Name,
			Lat:       pl.Lat,
			Lon:       pl.Lon,
			RadiusM:   pl.RadiusM,
			MatchMode: "radius_only",
			Color:     pl.Color,
			Priority:  pl.Priority,
		})
	}
	writeJSON(w, http.StatusOK, sanitized)
}

func (s *Server) shareTimelineOptions(r *http.Request, sh *db.Share) engine.TimelineOptions {
	if !sh.AllowAdvancedLayers {
		return engine.TimelineOptions{
			MaxAccMeters:   s.Cfg.DefaultMaxAcc,
			CollapsePlaces: sh.ShowPlaces,
			AutoStay:       true,
			SmoothSpikes:   true,
			IncludeRawPts:  false,
		}
	}
	q := r.URL.Query()
	return engine.TimelineOptions{
		MaxAccMeters:   queryFloat(r, "max_acc", s.Cfg.DefaultMaxAcc),
		CollapsePlaces: q.Get("collapse") != "false",
		AutoStay:       q.Get("auto_stay") != "false",
		SmoothSpikes:   q.Get("smooth") != "false",
		IncludeRawPts:  q.Get("raw") == "true",
	}
}

func (s *Server) handlePublicShareDays(w http.ResponseWriter, r *http.Request, sh *db.Share, now int64) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.verifyShareCookie(r, sh) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "비밀번호 확인이 필요합니다."})
		return
	}
	if sh.Mode == db.ShareModeLive {
		writeJSON(w, http.StatusOK, []db.DaySummary{})
		return
	}

	minBound, maxBound, allowed := shareTimeBounds(sh, now)
	if !allowed {
		writeJSON(w, http.StatusOK, []db.DaySummary{})
		return
	}

	from := queryInt64(r, "from", minBound)
	to := queryInt64(r, "to", maxBound)
	if minBound > 0 && from < minBound {
		from = minBound
	}
	if maxBound > 0 && to > maxBound {
		to = maxBound
	}
	if from > to {
		writeJSON(w, http.StatusOK, []db.DaySummary{})
		return
	}

	tzOffset := queryInt64(r, "tz_offset", 9*3600)
	if tzOffset < -43200 || tzOffset > 50400 {
		tzOffset = 9 * 3600
	}

	days, err := s.Store.ListActiveDays(r.Context(), from, to, tzOffset, sh.DeviceID)
	if err != nil {
		internalError(w, "share days", err)
		return
	}
	writeJSON(w, http.StatusOK, days)
}

func shareTimeBounds(sh *db.Share, now int64) (minBound int64, maxBound int64, allowed bool) {
	switch sh.Mode {
	case db.ShareModeLive:
		if sh.LiveTrailHours <= 0 {
			return 0, 0, false
		}
		return now - int64(sh.LiveTrailHours)*3600, now, true
	case db.ShareModeHistory:
		if sh.FromTst <= 0 || sh.ToTst <= 0 || sh.FromTst > sh.ToTst {
			return 0, 0, false
		}
		return sh.FromTst, sh.ToTst, true
	case db.ShareModeLiveAndHistory:
		return sh.FromTst, now, true
	default:
		return 0, 0, false
	}
}

func emptyShareTimeline() *engine.TimelineResponse {
	return &engine.TimelineResponse{
		Items:       []engine.TimelineItem{},
		Route:       []engine.RouteCoord{},
		WifiSummary: []engine.WifiHit{},
	}
}

func (s *Server) buildSanitizedShareTimeline(ctx context.Context, sh *db.Share, from, to int64, opts engine.TimelineOptions) (*engine.TimelineResponse, error) {
	const maxSharePts = 200000
	pts, err := s.Store.QueryPoints(ctx, from, to, sh.DeviceID, 0, maxSharePts+1)
	if err != nil {
		return nil, err
	}
	truncated := false
	if len(pts) > maxSharePts {
		truncated = true
		pts = pts[:maxSharePts]
	}

	var places []db.Place
	if sh.ShowPlaces {
		places, err = s.Store.ListPlaces(ctx)
		if err != nil {
			return nil, err
		}
	}

	res := engine.BuildTimeline(pts, places, opts)
	res.Truncated = truncated

	s.enrichTimelineAddresses(ctx, &res)
	sanitizeShareTimeline(&res, sh.ShowPlaces, opts.IncludeRawPts)
	return &res, nil
}

// sanitizeShareTimeline strips sensitive fields (Wi-Fi SSID/BSSID, client IPs)
// so shared links never leak network or private device identifiers.
func sanitizeShareTimeline(res *engine.TimelineResponse, showPlaces bool, keepRaw bool) {
	if !keepRaw {
		res.RawPoints = nil
	} else {
		for i := range res.RawPoints {
			rp := &res.RawPoints[i]
			rp.WifiID = nil
			rp.SSID = ""
			rp.BSSID = ""
			rp.ClientIP = ""
			rp.Source = ""
			rp.SourceID = nil
		}
	}
	res.WifiSummary = []engine.WifiHit{}

	for i := range res.Items {
		it := &res.Items[i]
		it.PointID = 0
		it.SSID = ""
		it.BSSID = ""
		it.SSIDs = nil
		it.BSSIDs = nil
		it.ClientIP = ""
		it.ClientIPs = nil
		it.Source = ""
		if !showPlaces && !it.IsAutoStay {
			it.PlaceID = nil
			it.PlaceName = ""
			it.PlaceColor = ""
		}
	}
	for i := range res.Route {
		res.Route[i].SSID = ""
		if !showPlaces {
			res.Route[i].PlaceID = nil
			res.Route[i].IsPlace = false
		}
	}
}
