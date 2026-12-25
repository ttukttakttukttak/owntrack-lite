package api

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"owntrack-lite/internal/config"
	"owntrack-lite/internal/db"
)

func TestHashAndVerifyAuthPassword(t *testing.T) {
	// Default: Argon2id
	hash, err := HashAuthPassword("my-secret-pass")
	if err != nil {
		t.Fatalf("HashAuthPassword failed: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected argon2id hash prefix: %q", hash)
	}
	if AuthPasswordScheme(hash) != "argon2id" {
		t.Fatalf("expected scheme argon2id, got %q", AuthPasswordScheme(hash))
	}
	if err := ValidateAuthPasswordHash(hash); err != nil {
		t.Fatalf("ValidateAuthPasswordHash rejected valid argon2id hash: %v", err)
	}
	if !VerifyAuthPassword(hash, "my-secret-pass") {
		t.Fatalf("VerifyAuthPassword rejected valid argon2id password")
	}
	if VerifyAuthPassword(hash, "wrong-pass") {
		t.Fatalf("VerifyAuthPassword accepted wrong argon2id password")
	}
	if VerifyAuthPassword(hash, "") {
		t.Fatalf("VerifyAuthPassword accepted empty password")
	}

	// No-leading-$ variant and colon variant
	noLead := strings.TrimPrefix(hash, "$")
	if err := ValidateAuthPasswordHash(noLead); err != nil || !VerifyAuthPassword(noLead, "my-secret-pass") {
		t.Fatalf("expected no-leading-$ argon2id variant to verify: err=%v", err)
	}
	colonArgon := strings.TrimPrefix(strings.ReplaceAll(hash, "$", ":"), ":")
	if err := ValidateAuthPasswordHash(colonArgon); err != nil || !VerifyAuthPassword(colonArgon, "my-secret-pass") {
		t.Fatalf("expected colon argon2id variant to verify: err=%v", err)
	}

	// Legacy PBKDF2 support
	pbHash, err := HashAuthPasswordPBKDF2("my-secret-pass")
	if err != nil {
		t.Fatalf("HashAuthPasswordPBKDF2 failed: %v", err)
	}
	if !strings.HasPrefix(pbHash, "pbkdf2$210000$") {
		t.Fatalf("unexpected pbkdf2 prefix: %q", pbHash)
	}
	if err := ValidateAuthPasswordHash(pbHash); err != nil || !VerifyAuthPassword(pbHash, "my-secret-pass") {
		t.Fatalf("expected pbkdf2 hash to verify: err=%v", err)
	}
	shaPrefix := strings.Replace(pbHash, "pbkdf2$", "pbkdf2_sha256$", 1)
	if err := ValidateAuthPasswordHash(shaPrefix); err != nil || !VerifyAuthPassword(shaPrefix, "my-secret-pass") {
		t.Fatalf("expected pbkdf2_sha256 variant to verify: err=%v", err)
	}
	colonPB := strings.ReplaceAll(pbHash, "$", ":")
	if err := ValidateAuthPasswordHash(colonPB); err != nil || !VerifyAuthPassword(colonPB, "my-secret-pass") {
		t.Fatalf("expected colon pbkdf2 variant to verify: err=%v", err)
	}

	// Backward compatibility with plaintext AUTH_PASS
	if !VerifyAuthPassword("plain-pass", "plain-pass") {
		t.Fatalf("plaintext AUTH_PASS should verify")
	}
	if VerifyAuthPassword("plain-pass", "other") {
		t.Fatalf("plaintext AUTH_PASS should reject wrong password")
	}

	// Malformed or truncated hashes must fail validation and never fall back to plaintext
	badHashes := []string{
		"$argon2id",
		"argon2id",
		"$argon2id$v=19$m=9999999,t=2,p=1$aaaaaaaaaaaaaaaaaaaaaa$bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"$argon2id$v=18$m=19456,t=2,p=1$aaaaaaaaaaaaaaaaaaaaaa$bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"pbkdf2",
		"pbkdf2_sha256",
		"pbkdf2$210000$",
		"pbkdf2$500$0011223344556677$" + strings.Repeat("aa", 32),
		"pbkdf2$210000$zz$yy",
	}
	for _, bad := range badHashes {
		if !IsHashedAuthPassword(bad) {
			t.Errorf("IsHashedAuthPassword(%q) = false, want true", bad)
		}
		if err := ValidateAuthPasswordHash(bad); err == nil {
			t.Errorf("ValidateAuthPasswordHash(%q) = nil, want error", bad)
		}
		if VerifyAuthPassword(bad, bad) {
			t.Errorf("VerifyAuthPassword(%q, same) = true, must fail closed", bad)
		}
	}

	// Share password: new Argon2id + legacy pbkdf2_sha256$100000$... compatibility
	shareHash, err := db.HashSharePassword("share-pass")
	if err != nil {
		t.Fatalf("HashSharePassword failed: %v", err)
	}
	if !strings.HasPrefix(shareHash, "$argon2id$") {
		t.Fatalf("expected share password to use argon2id, got %q", shareHash)
	}
	if !db.VerifySharePassword(shareHash, "share-pass") || db.VerifySharePassword(shareHash, "bad") {
		t.Fatalf("argon2id share password verification failed")
	}

	salt := []byte("0123456789abcdef")
	legacyDK, err := pbkdf2.Key(sha256.New, "legacy-pass", salt, 100000, 32)
	if err != nil {
		t.Fatalf("legacy pbkdf2 derive: %v", err)
	}
	legacyShare := fmt.Sprintf("pbkdf2_sha256$100000$%s$%s", hex.EncodeToString(salt), hex.EncodeToString(legacyDK))
	if !db.VerifySharePassword(legacyShare, "legacy-pass") || db.VerifySharePassword(legacyShare, "bad") {
		t.Fatalf("legacy pbkdf2_sha256 share password verification failed")
	}
}

func TestAuthLoginAndBasicWithHashedPassword(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	hashed, err := HashAuthPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	srv := &Server{
		Cfg: config.Config{
			BasicAuthUser: "admin",
			BasicAuthPass: hashed,
			SessionSecret: "test-session-secret",
		},
		Store: store,
	}
	handler := srv.Handler()

	// Wrong password login -> 401
	reqBad := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
	wBad := httptest.NewRecorder()
	handler.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong login password, got %d", wBad.Code)
	}

	// Valid password login -> 200 + session cookie
	reqOK := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"correct-horse-battery-staple"}`))
	wOK := httptest.NewRecorder()
	handler.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid login, got %d: %s", wOK.Code, wOK.Body.String())
	}
	cookies := wOK.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie on login")
	}

	// Session cookie grants access to /api/stats
	reqStats := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	reqStats.AddCookie(cookies[0])
	wStats := httptest.NewRecorder()
	handler.ServeHTTP(wStats, reqStats)
	if wStats.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/stats with session cookie, got %d", wStats.Code)
	}

	// Basic Auth valid -> 200, wrong -> 401
	reqBasicOK := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	reqBasicOK.SetBasicAuth("admin", "correct-horse-battery-staple")
	wBasicOK := httptest.NewRecorder()
	handler.ServeHTTP(wBasicOK, reqBasicOK)
	if wBasicOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid Basic Auth with hashed password, got %d", wBasicOK.Code)
	}

	reqBasicBad := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	reqBasicBad.SetBasicAuth("admin", "wrong")
	wBasicBad := httptest.NewRecorder()
	handler.ServeHTTP(wBasicBad, reqBasicBad)
	if wBasicBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong Basic Auth password, got %d", wBasicBad.Code)
	}
}
