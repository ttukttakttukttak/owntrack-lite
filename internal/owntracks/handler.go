package owntracks

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"owntrack-lite/internal/config"
	"owntrack-lite/internal/db"
)

// Payload mirrors the OwnTracks HTTP JSON specification.
type Payload struct {
	Type  string   `json:"_type"`
	TID   string   `json:"tid"`
	Topic string   `json:"topic"`
	Tst   int64    `json:"tst"`
	Lat   *float64 `json:"lat"`
	Lon   *float64 `json:"lon"`
	Acc   *float64 `json:"acc"`
	Alt   *float64 `json:"alt"`
	Vel   *float64 `json:"vel"`
	COG   *float64 `json:"cog"`
	Batt  *int     `json:"batt"`
	BS    *int     `json:"bs"`
	Conn  string   `json:"conn"`
	Trig  string   `json:"t"`
	SSID  string   `json:"SSID"`
	BSSID string   `json:"BSSID"`
	// Lowercase fallbacks for custom clients
	SSIDLower  string `json:"ssid"`
	BSSIDLower string `json:"bssid"`
}

type Handler struct {
	Store      *db.Store
	TrustProxy bool
	LogLevel   string
}

const maxPayloadsPerRequest = 2000

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func parseAddr(raw string) (netip.Addr, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Addr{}, false
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	s = strings.Trim(s, "[]")
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// IsPublicIP reports whether addr is a globally routable public IP (excludes LAN/loopback/CGNAT/link-local).
func IsPublicIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return false
	}
	if addr.Is4() && cgnatPrefix.Contains(addr) {
		return false
	}
	return true
}

// ExtractExternalIP returns the caller's public/external IP address.
// Forwarding headers are only trusted when the direct peer is a private/local proxy or trustProxy is true.
// Returns "" if only internal/LAN IPs are observed.
func ExtractExternalIP(r *http.Request, trustProxy bool) string {
	remoteAddr, remoteOK := parseAddr(r.RemoteAddr)
	fromLocalProxy := trustProxy || (remoteOK && !IsPublicIP(remoteAddr))

	if fromLocalProxy {
		for _, hdr := range []string{"CF-Connecting-IP", "True-Client-IP"} {
			if a, ok := parseAddr(r.Header.Get(hdr)); ok && IsPublicIP(a) {
				return a.String()
			}
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			// Parse right-to-left so spoofed left-most client values cannot override the proxy-appended IP.
			for i := len(parts) - 1; i >= 0; i-- {
				if a, ok := parseAddr(parts[i]); ok && IsPublicIP(a) {
					return a.String()
				}
			}
		}
		if a, ok := parseAddr(r.Header.Get("X-Real-IP")); ok && IsPublicIP(a) {
			return a.String()
		}
	}

	if remoteOK && IsPublicIP(remoteAddr) {
		return remoteAddr.String()
	}
	return ""
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "failed reading body", http.StatusBadRequest)
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
		return
	}

	var payloads []Payload
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(body, &payloads); err != nil {
			http.Error(w, "invalid json array", http.StatusBadRequest)
			return
		}
	} else {
		var single Payload
		if err := json.Unmarshal(body, &single); err != nil {
			http.Error(w, "invalid json object", http.StatusBadRequest)
			return
		}
		payloads = []Payload{single}
	}

	if len(payloads) > maxPayloadsPerRequest {
		http.Error(w, "too many payloads in single request", http.StatusBadRequest)
		return
	}

	headerUser := strings.TrimSpace(r.Header.Get("X-Limit-U"))
	headerDev := strings.TrimSpace(r.Header.Get("X-Limit-D"))
	defaultTopic := ""
	if headerUser != "" && headerDev != "" {
		defaultTopic = "owntracks/" + headerUser + "/" + headerDev
	} else if headerUser != "" {
		defaultTopic = "owntracks/" + headerUser
	}

	clientIP := ExtractExternalIP(r, h.TrustProxy)
	receivedAt := time.Now().Unix()
	logLevel := config.NormalizeLogIngest(h.LogLevel)

	ctx := r.Context()
	for _, p := range payloads {
		if p.Type != "" && p.Type != "location" {
			if logLevel == "debug" {
				log.Printf("[ingest] ignored _type=%q tid=%q ip=%s", p.Type, p.TID, clientIP)
			}
			continue
		}
		if p.Lat == nil || p.Lon == nil {
			continue
		}
		lat, lon := *p.Lat, *p.Lon
		if math.IsNaN(lat) || math.IsInf(lat, 0) || math.IsNaN(lon) || math.IsInf(lon, 0) ||
			lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			continue
		}
		tst := p.Tst
		if tst <= 0 {
			tst = time.Now().Unix()
		}
		topic := p.Topic
		if topic == "" {
			topic = defaultTopic
		}
		tid := p.TID
		if tid == "" && headerDev != "" {
			tid = headerDev
		}
		devID, err := h.Store.UpsertDevice(ctx, tid, topic, tst)
		if err != nil {
			log.Printf("[ingest] device store error: %v", err)
			http.Error(w, "device store error", http.StatusInternalServerError)
			return
		}

		ssid := p.SSID
		if ssid == "" {
			ssid = p.SSIDLower
		}
		bssid := p.BSSID
		if bssid == "" {
			bssid = p.BSSIDLower
		}
		wifiID, err := h.Store.UpsertWifi(ctx, ssid, bssid, tst)
		if err != nil {
			log.Printf("[ingest] wifi store error: %v", err)
			http.Error(w, "wifi store error", http.StatusInternalServerError)
			return
		}

		pt := &db.Point{
			DeviceID:   devID,
			Tst:        tst,
			Lat:        *p.Lat,
			Lon:        *p.Lon,
			Acc:        p.Acc,
			Alt:        p.Alt,
			Vel:        p.Vel,
			Cog:        p.COG,
			Batt:       p.Batt,
			BS:         p.BS,
			Conn:       p.Conn,
			Trig:       p.Trig,
			WifiID:     wifiID,
			ClientIP:   clientIP,
			ReceivedAt: receivedAt,
			Source:     "owntracks",
		}
		ptID, err := h.Store.InsertPoint(ctx, pt)
		if err != nil {
			log.Printf("[ingest] point insert error: %v", err)
			http.Error(w, "point insert error", http.StatusInternalServerError)
			return
		}

		if logLevel == "debug" {
			devName := db.DeviceDisplayName("", topic, tid)
			accStr, altStr, battStr, wifiStr, ipStr := "-", "-", "-", "-", clientIP
			if p.Acc != nil {
				accStr = fmt.Sprintf("±%.0fm", *p.Acc)
			}
			if p.Alt != nil {
				altStr = fmt.Sprintf("%.0fm", *p.Alt)
			}
			if p.Batt != nil {
				battStr = fmt.Sprintf("%d%%", *p.Batt)
			}
			if ssid != "" || bssid != "" {
				wifiStr = fmt.Sprintf("%q(%s)", ssid, bssid)
			}
			if ipStr == "" {
				ipStr = "local"
			}
			log.Printf("[ingest] saved id=%d dev=%s(%s) tst=%s lat=%.6f lon=%.6f acc=%s alt=%s batt=%s conn=%s wifi=%s ip=%s",
				ptID, devName, tid, time.Unix(tst, 0).Format("2006-01-02 15:04:05"),
				pt.Lat, pt.Lon, accStr, altStr, battStr, pt.Conn, wifiStr, ipStr,
			)
		} else if logLevel == "info" {
			devName := db.DeviceDisplayName("", topic, tid)
			log.Printf("[ingest] saved id=%d dev=%s(%s) tst=%s",
				ptID, devName, tid, time.Unix(tst, 0).Format("2006-01-02 15:04:05"),
			)
		}
	}

	// OwnTracks HTTP mode expects JSON array response (`[]`) on 200 OK.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("[]"))
}
