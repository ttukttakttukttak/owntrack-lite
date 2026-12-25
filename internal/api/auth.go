package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"owntrack-lite/internal/db"
	"owntrack-lite/internal/owntracks"
	"owntrack-lite/internal/proof"
)

const sessionCookieName = "owntrack_session"
const sessionTTL = 7 * 24 * time.Hour

// HashAuthPassword hashes a plaintext AUTH_PASS value using Argon2id (OWASP recommended default).
func HashAuthPassword(password string) (string, error) {
	return db.HashPasswordArgon2id(password)
}

// HashAuthPasswordPBKDF2 hashes a plaintext AUTH_PASS value using PBKDF2-HMAC-SHA256 (210,000 iterations).
func HashAuthPasswordPBKDF2(password string) (string, error) {
	return db.HashPasswordPBKDF2(password)
}

// AuthPasswordScheme returns "argon2id", "pbkdf2", or "".
func AuthPasswordScheme(stored string) string {
	return db.PasswordHashScheme(stored)
}

// IsHashedAuthPassword reports whether stored is intended to be a hashed password (Argon2id or PBKDF2).
func IsHashedAuthPassword(stored string) bool {
	return db.IsPasswordHash(stored)
}

// ValidateAuthPasswordHash validates the format of an Argon2id or PBKDF2 AUTH_PASS hash string.
func ValidateAuthPasswordHash(stored string) error {
	return db.ValidatePasswordHash(stored)
}

// VerifyAuthPassword verifies candidate against stored AUTH_PASS.
// Supports Argon2id, PBKDF2 (using '$' or ':' separators), and plaintext fallback.
// Malformed/truncated hash strings always fail closed (never fall back to plaintext comparison).
func VerifyAuthPassword(stored, candidate string) bool {
	if stored == "" || candidate == "" {
		return false
	}
	if db.IsPasswordHash(stored) {
		return db.VerifyPasswordHash(stored, candidate)
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(stored)) == 1
}

type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{attempts: map[string][]time.Time{}}
}

func (l *loginLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-5 * time.Minute)
	if len(l.attempts) > 1000 {
		for k, times := range l.attempts {
			if len(times) == 0 || !times[len(times)-1].After(cutoff) {
				delete(l.attempts, k)
			}
		}
	}
	arr := l.attempts[ip]
	kept := arr[:0]
	for _, t := range arr {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.attempts, ip)
		return true
	}
	l.attempts[ip] = kept
	return len(kept) < 10
}

func (l *loginLimiter) recordFailure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attempts[ip] = append(l.attempts[ip], time.Now())
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, ip)
}

func (s *Server) ensureAuthInit() {
	s.authOnce.Do(func() {
		s.limiter = newLoginLimiter()
		s.shareLimiter = newLoginLimiter()
		s.backfill = proof.NewBackfillManager()
		if s.Cfg.SessionSecret != "" {
			sum := sha256.Sum256([]byte(s.Cfg.SessionSecret))
			s.sessionKey = sum[:]
			return
		}
		if s.Cfg.BasicAuthPass != "" || s.Cfg.APIToken != "" {
			// Stable per-config key so sessions survive container restarts if SESSION_SECRET isn't explicitly set.
			sum := sha256.Sum256([]byte("owntrack-lite-session|" + s.Cfg.BasicAuthUser + "|" + s.Cfg.BasicAuthPass + "|" + s.Cfg.APIToken))
			s.sessionKey = sum[:]
			return
		}
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		s.sessionKey = b
	})
}

func (s *Server) signSession(user string, exp int64) string {
	s.ensureAuthInit()
	payload := base64.RawURLEncoding.EncodeToString([]byte(user)) + "." + strconv.FormatInt(exp, 10)
	mac := hmac.New(sha256.New, s.sessionKey)
	_, _ = mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

func (s *Server) verifySessionCookie(r *http.Request) (string, bool) {
	s.ensureAuthInit()
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 {
		return "", false
	}
	payload := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, s.sessionKey)
	_, _ = mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(expected)) != 1 {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	rawUser, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	return string(rawUser), true
}

func (s *Server) uiAuthEnabled() bool {
	return s.Cfg.BasicAuthUser != "" && s.Cfg.BasicAuthPass != ""
}

func (s *Server) proxyAuthUser(r *http.Request) string {
	if !s.Cfg.TrustProxyAuth {
		return ""
	}
	for _, h := range []string{"X-authentik-username", "Remote-User", "X-Forwarded-User"} {
		if v := strings.TrimSpace(r.Header.Get(h)); v != "" {
			return v
		}
	}
	return ""
}

func (s *Server) currentUIUser(r *http.Request) (user string, mode string, ok bool) {
	if pu := s.proxyAuthUser(r); pu != "" {
		return pu, "authentik", true
	}
	if !s.uiAuthEnabled() {
		return "", "none", true
	}
	if u, valid := s.verifySessionCookie(r); valid {
		return u, "session", true
	}
	if s.checkBasic(r) {
		return s.Cfg.BasicAuthUser, "basic", true
	}
	if s.Cfg.APIToken != "" && s.checkToken(r) {
		return "token", "token", true
	}
	return "", "session", false
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, mode, ok := s.currentUIUser(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_enabled":  s.uiAuthEnabled(),
		"authenticated": ok,
		"user":          user,
		"auth_mode":     mode,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.ensureAuthInit()
	if !s.uiAuthEnabled() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": ""})
		return
	}

	ip := s.clientIP(r)
	if !s.limiter.allow(ip) {
		http.Error(w, "로그인 시도가 너무 많습니다. 5분 후 다시 시도하세요.", http.StatusTooManyRequests)
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	uOK := subtle.ConstantTimeCompare([]byte(body.Username), []byte(s.Cfg.BasicAuthUser)) == 1
	pOK := VerifyAuthPassword(s.Cfg.BasicAuthPass, body.Password)
	if !uOK || !pOK {
		s.limiter.recordFailure(ip)
		log.Printf("[auth] login failed user=%q ip=%s", body.Username, ip)
		http.Error(w, "아이디 또는 비밀번호가 올바르지 않습니다.", http.StatusUnauthorized)
		return
	}

	s.limiter.reset(ip)
	log.Printf("[auth] login success user=%q ip=%s", s.Cfg.BasicAuthUser, ip)
	exp := time.Now().Add(sessionTTL).Unix()
	token := s.signSession(s.Cfg.BasicAuthUser, exp)

	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"user": s.Cfg.BasicAuthUser,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !checkSameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-origin request blocked"})
		return
	}
	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) clientIP(r *http.Request) string {
	if ext := owntracks.ExtractExternalIP(r, s.Cfg.TrustProxyAuth); ext != "" {
		return ext
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func checkSameOrigin(r *http.Request) bool {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}
