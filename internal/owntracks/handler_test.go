package owntracks

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"owntrack-lite/internal/config"
	"owntrack-lite/internal/db"
)

func TestExtractExternalIP(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		trustProxy bool
		want       string
	}{
		{
			name:       "LAN proxy with Cloudflare header",
			remoteAddr: "172.17.0.1:54321",
			headers:    map[string]string{"CF-Connecting-IP": "203.0.113.42", "X-Forwarded-For": "192.168.1.5, 203.0.113.42"},
			want:       "203.0.113.42",
		},
		{
			name:       "LAN proxy with X-Forwarded-For chain skipping internal IPs",
			remoteAddr: "192.168.1.1:12345",
			headers:    map[string]string{"X-Forwarded-For": "10.0.0.5, 198.51.100.7, 172.16.0.2"},
			want:       "198.51.100.7",
		},
		{
			name:       "Spoofed left-most X-Forwarded-For ignored in favor of rightmost public IP",
			remoteAddr: "172.17.0.1:12345",
			headers:    map[string]string{"X-Forwarded-For": "198.51.100.1, 203.0.113.77, 172.16.0.2"},
			want:       "203.0.113.77",
		},
		{
			name:       "Internal LAN only returns empty string",
			remoteAddr: "192.168.1.20:55555",
			headers:    map[string]string{"X-Forwarded-For": "192.168.1.99"},
			want:       "",
		},
		{
			name:       "CGNAT address excluded",
			remoteAddr: "127.0.0.1:9000",
			headers:    map[string]string{"X-Real-IP": "100.64.10.2"},
			want:       "",
		},
		{
			name:       "Direct public client ignores spoofed XFF when not behind proxy",
			remoteAddr: "198.51.100.99:44321",
			headers:    map[string]string{"X-Forwarded-For": "203.0.113.1"},
			trustProxy: false,
			want:       "198.51.100.99",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/pub", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			got := ExtractExternalIP(req, tc.trustProxy)
			if got != tc.want {
				t.Fatalf("ExtractExternalIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNormalizeLogIngest(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "error"},
		{"error", "error"},
		{"ERROR", "error"},
		{"off", "error"},
		{"none", "error"},
		{"false", "error"},
		{"0", "error"},
		{"unknown", "error"},
		{"info", "info"},
		{" summary ", "info"},
		{"basic", "info"},
		{"debug", "debug"},
		{"verbose", "debug"},
		{"full", "debug"},
		{"true", "debug"},
		{"1", "debug"},
	}
	for _, tc := range cases {
		if got := config.NormalizeLogIngest(tc.in); got != tc.want {
			t.Errorf("NormalizeLogIngest(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIngestLogLevels(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	payload := `{"_type":"location","tid":"p9","tst":1798190000,"lat":37.5563,"lon":126.9237,"acc":12,"alt":25,"batt":88,"conn":"w","SSID":"Home-5G","BSSID":"aa:bb:cc:dd:ee:ff"}`

	cases := []struct {
		name     string
		level    string
		checkLog func(t *testing.T, out string)
	}{
		{
			name:  "error suppresses normal ingest logs",
			level: "error",
			checkLog: func(t *testing.T, out string) {
				if out != "" {
					t.Fatalf("expected no log output at error level, got: %q", out)
				}
			},
		},
		{
			name:  "info logs compact line without coordinates or wifi",
			level: "info",
			checkLog: func(t *testing.T, out string) {
				if !strings.Contains(out, "[ingest] saved") || !strings.Contains(out, "dev=") || !strings.Contains(out, "tst=") {
					t.Fatalf("expected compact saved log at info level, got: %q", out)
				}
				if strings.Contains(out, "lat=") || strings.Contains(out, "wifi=") || strings.Contains(out, "Home-5G") {
					t.Fatalf("info log leaked sensitive fields: %q", out)
				}
			},
		},
		{
			name:  "debug logs full telemetry line",
			level: "debug",
			checkLog: func(t *testing.T, out string) {
				for _, want := range []string{"[ingest] saved", "lat=37.556300", "lon=126.923700", `wifi="Home-5G"`} {
					if !strings.Contains(out, want) {
						t.Fatalf("debug log missing %q: %q", want, out)
					}
				}
			},
		},
	}

	defer log.SetOutput(os.Stderr)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			log.SetOutput(&buf)

			h := &Handler{Store: store, LogLevel: tc.level}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/owntracks/points", strings.NewReader(payload))
			req.Header.Set("X-Limit-U", "demo")
			req.Header.Set("X-Limit-D", "Pixel-9")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
			}
			tc.checkLog(t, buf.String())
		})
	}
}

func TestIngestValidationAndBatchLimit(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "validate.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	h := &Handler{Store: store, LogLevel: "error"}

	// Out-of-range coordinates must be ignored without storing.
	reqBadCoord := httptest.NewRequest(http.MethodPost, "/api/v1/owntracks/points",
		strings.NewReader(`{"_type":"location","tid":"p9","tst":1798190000,"lat":999,"lon":127}`))
	wBadCoord := httptest.NewRecorder()
	h.ServeHTTP(wBadCoord, reqBadCoord)
	if wBadCoord.Code != http.StatusOK {
		t.Fatalf("expected 200 OK ignoring invalid coord, got %d", wBadCoord.Code)
	}
	st, err := store.GetStats(reqBadCoord.Context())
	if err != nil {
		t.Fatalf("get stats: %v", err)
	}
	if st.TotalPoints != 0 {
		t.Fatalf("expected 0 stored points for invalid coord, got %d", st.TotalPoints)
	}

	// Batch exceeding maxPayloadsPerRequest must return 400 Bad Request.
	var batch strings.Builder
	batch.WriteByte('[')
	for i := 0; i < maxPayloadsPerRequest+1; i++ {
		if i > 0 {
			batch.WriteByte(',')
		}
		batch.WriteString(`{"_type":"location","tst":1798190000,"lat":37.5,"lon":127.0}`)
	}
	batch.WriteByte(']')
	reqBigBatch := httptest.NewRequest(http.MethodPost, "/api/v1/owntracks/points", strings.NewReader(batch.String()))
	wBigBatch := httptest.NewRecorder()
	h.ServeHTTP(wBigBatch, reqBigBatch)
	if wBigBatch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for oversized batch, got %d", wBigBatch.Code)
	}
}
