package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	ListenAddr     string
	DBPath         string
	APIToken       string
	BasicAuthUser  string
	BasicAuthPass  string
	SessionSecret  string
	TrustProxyAuth bool
	PhotonURL      string
	NominatimURL   string
	TimeZone       string
	DefaultMaxAcc  float64
	StaticDevDir   string
	CORSOrigin     string
	TSAURL         string
	AutoTSATime    string
	DisableAutoTSA bool
	LogIngest      string
}

// NormalizeLogIngest normalizes the LOG_INGEST environment variable to "error", "info", or "debug".
func NormalizeLogIngest(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "debug", "verbose", "full", "true", "1":
		return "debug"
	case "info", "summary", "basic":
		return "info"
	default:
		return "error"
	}
}

func Load() Config {
	return Config{
		ListenAddr:     envOr("LISTEN_ADDR", ":8080"),
		DBPath:         envOr("DB_PATH", "./data/owntrack.db"),
		APIToken:       os.Getenv("API_TOKEN"),
		BasicAuthUser:  os.Getenv("AUTH_USER"),
		BasicAuthPass:  os.Getenv("AUTH_PASS"),
		SessionSecret:  os.Getenv("SESSION_SECRET"),
		TrustProxyAuth: os.Getenv("TRUST_PROXY_AUTH") == "true",
		PhotonURL:      os.Getenv("PHOTON_URL"),
		NominatimURL:   envOr("NOMINATIM_URL", "https://nominatim.openstreetmap.org"),
		TimeZone:       envOr("TZ", "Asia/Seoul"),
		DefaultMaxAcc:  envFloat("DEFAULT_MAX_ACC", 150),
		StaticDevDir:   os.Getenv("STATIC_DEV_DIR"),
		CORSOrigin:     os.Getenv("CORS_ORIGIN"),
		TSAURL:         os.Getenv("TSA_URL"),
		AutoTSATime:    envOr("AUTO_TSA_TIME", "00:05"),
		DisableAutoTSA: os.Getenv("DISABLE_AUTO_TSA") == "true",
		LogIngest:      NormalizeLogIngest(envOr("LOG_INGEST", "error")),
	}
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func envFloat(k string, fallback float64) float64 {
	if v := os.Getenv(k); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return fallback
}
