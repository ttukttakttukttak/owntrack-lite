package db

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	// OWASP recommended lightweight Argon2id parameters (19 MiB RAM, 2 iterations, 1 thread).
	Argon2MemoryKiB         uint32 = 19456
	Argon2Time              uint32 = 2
	Argon2Threads           uint8  = 1
	Argon2KeyLen            uint32 = 32
	Argon2SaltLen                  = 16
	PBKDF2DefaultIterations        = 210000
)

// Limit concurrent Argon2id derivations to prevent memory exhaustion DoS on low-RAM containers.
var argon2Sem = make(chan struct{}, 2)

// HashPasswordArgon2id hashes password into standard PHC format:
// $argon2id$v=19$m=19456,t=2,p=1$<salt_b64>$<hash_b64>
func HashPasswordArgon2id(password string) (string, error) {
	if password == "" {
		return "", fmt.Errorf("password must not be empty")
	}
	salt := make([]byte, Argon2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	argon2Sem <- struct{}{}
	dk := argon2.IDKey([]byte(password), salt, Argon2Time, Argon2MemoryKiB, Argon2Threads, Argon2KeyLen)
	<-argon2Sem

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		Argon2MemoryKiB,
		Argon2Time,
		Argon2Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

// HashPasswordPBKDF2 hashes password using PBKDF2-HMAC-SHA256 (210,000 iterations):
// pbkdf2$210000$<salt_hex>$<hash_hex>
func HashPasswordPBKDF2(password string) (string, error) {
	if password == "" {
		return "", fmt.Errorf("password must not be empty")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, PBKDF2DefaultIterations, 32)
	if err != nil {
		return "", fmt.Errorf("pbkdf2 derive: %w", err)
	}
	return fmt.Sprintf("pbkdf2$%d$%s$%s", PBKDF2DefaultIterations, hex.EncodeToString(salt), hex.EncodeToString(dk)), nil
}

// PasswordHashScheme returns "argon2id", "pbkdf2", or "" (including truncated prefixes
// caused by unquoted `$` expansion in Docker Compose .env files).
func PasswordHashScheme(stored string) string {
	switch {
	case stored == "$argon2id" || stored == "argon2id" ||
		strings.HasPrefix(stored, "$argon2id$") ||
		strings.HasPrefix(stored, "argon2id$") ||
		strings.HasPrefix(stored, "argon2id:"):
		return "argon2id"
	case stored == "pbkdf2" || stored == "pbkdf2_sha256" ||
		strings.HasPrefix(stored, "pbkdf2$") ||
		strings.HasPrefix(stored, "pbkdf2_sha256$") ||
		strings.HasPrefix(stored, "pbkdf2:") ||
		strings.HasPrefix(stored, "pbkdf2_sha256:"):
		return "pbkdf2"
	default:
		return ""
	}
}

// IsPasswordHash reports whether stored is intended to be a hashed password (Argon2id or PBKDF2).
func IsPasswordHash(stored string) bool {
	return PasswordHashScheme(stored) != ""
}

type parsedArgon2 struct {
	version  int
	memory   uint32
	timeCost uint32
	threads  uint8
	salt     []byte
	hash     []byte
}

func parseArgon2Hash(stored string) (parsedArgon2, error) {
	var out parsedArgon2
	trimmed := strings.TrimPrefix(stored, "$")
	trimmed = strings.TrimPrefix(trimmed, ":")

	var sep string
	if strings.Contains(trimmed, "$") {
		sep = "$"
	} else if strings.Contains(trimmed, ":") {
		sep = ":"
	} else {
		return out, fmt.Errorf("missing separator ($ or :) in argon2id hash")
	}

	parts := strings.Split(trimmed, sep)
	if len(parts) != 5 {
		return out, fmt.Errorf("expected 5 argon2id parts separated by %q, got %d", sep, len(parts))
	}
	if parts[0] != "argon2id" {
		return out, fmt.Errorf("unsupported argon2 scheme %q", parts[0])
	}

	if _, err := fmt.Sscanf(parts[1], "v=%d", &out.version); err != nil || out.version != argon2.Version {
		return out, fmt.Errorf("unsupported argon2 version %q (expected v=%d)", parts[1], argon2.Version)
	}

	var m, t, p uint64
	if _, err := fmt.Sscanf(parts[2], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return out, fmt.Errorf("invalid argon2 parameters %q", parts[2])
	}
	if m < 8192 || m > 262144 {
		return out, fmt.Errorf("argon2 memory %d KiB out of safe range (8192..262144)", m)
	}
	if t < 1 || t > 16 {
		return out, fmt.Errorf("argon2 iterations %d out of safe range (1..16)", t)
	}
	if p < 1 || p > 8 {
		return out, fmt.Errorf("argon2 parallelism %d out of safe range (1..8)", p)
	}
	out.memory = uint32(m)
	out.timeCost = uint32(t)
	out.threads = uint8(p)

	salt, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(parts[3], "="))
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return out, fmt.Errorf("invalid argon2 salt base64 (need 8..64 bytes)")
	}
	hash, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(parts[4], "="))
	if err != nil || len(hash) < 16 || len(hash) > 64 {
		return out, fmt.Errorf("invalid argon2 digest base64 (need 16..64 bytes)")
	}
	out.salt = salt
	out.hash = hash
	return out, nil
}

func parsePBKDF2Hash(stored string) (iterations int, salt, expected []byte, err error) {
	var sep string
	if strings.Contains(stored, "$") {
		sep = "$"
	} else if strings.Contains(stored, ":") {
		sep = ":"
	} else {
		return 0, nil, nil, fmt.Errorf("missing separator ($ or :) in pbkdf2 hash")
	}

	parts := strings.Split(stored, sep)
	if len(parts) != 4 {
		return 0, nil, nil, fmt.Errorf("expected 4 pbkdf2 parts separated by %q, got %d", sep, len(parts))
	}
	if parts[0] != "pbkdf2" && parts[0] != "pbkdf2_sha256" {
		return 0, nil, nil, fmt.Errorf("unsupported pbkdf2 scheme %q", parts[0])
	}
	iterations, err = strconv.Atoi(parts[1])
	if err != nil || iterations < 10000 || iterations > 2000000 {
		return 0, nil, nil, fmt.Errorf("invalid iteration count %q (must be 10000..2000000)", parts[1])
	}
	salt, err = hex.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return 0, nil, nil, fmt.Errorf("invalid salt hex (need >= 8 bytes)")
	}
	expected, err = hex.DecodeString(parts[3])
	if err != nil || len(expected) != 32 {
		return 0, nil, nil, fmt.Errorf("invalid digest hex (need 32 bytes)")
	}
	return iterations, salt, expected, nil
}

// ValidatePasswordHash validates an Argon2id or PBKDF2 hash string.
func ValidatePasswordHash(stored string) error {
	switch PasswordHashScheme(stored) {
	case "argon2id":
		_, err := parseArgon2Hash(stored)
		return err
	case "pbkdf2":
		_, _, _, err := parsePBKDF2Hash(stored)
		return err
	default:
		return fmt.Errorf("not a recognized password hash")
	}
}

// VerifyPasswordHash verifies candidate against an Argon2id or PBKDF2 hash string.
// Always returns false for malformed/truncated hashes (fail-closed).
func VerifyPasswordHash(stored, candidate string) bool {
	if stored == "" || candidate == "" {
		return false
	}
	switch PasswordHashScheme(stored) {
	case "argon2id":
		p, err := parseArgon2Hash(stored)
		if err != nil {
			return false
		}
		argon2Sem <- struct{}{}
		dk := argon2.IDKey([]byte(candidate), p.salt, p.timeCost, p.memory, p.threads, uint32(len(p.hash)))
		<-argon2Sem
		return subtle.ConstantTimeCompare(dk, p.hash) == 1
	case "pbkdf2":
		iterations, salt, expected, err := parsePBKDF2Hash(stored)
		if err != nil {
			return false
		}
		dk, err := pbkdf2.Key(sha256.New, candidate, salt, iterations, 32)
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(dk, expected) == 1
	default:
		return false
	}
}
