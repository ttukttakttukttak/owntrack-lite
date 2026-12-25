package db

import (
	"context"
	"database/sql"
	"strings"
)

type Device struct {
	ID       int64  `json:"id"`
	TID      string `json:"tid"`
	Topic    string `json:"topic"`
	Name     string `json:"name"`
	LastSeen int64  `json:"last_seen"`
}

type WifiNetwork struct {
	ID         int64   `json:"id"`
	SSID       string  `json:"ssid"`
	BSSID      string  `json:"bssid"`
	FirstSeen  int64   `json:"first_seen"`
	LastSeen   int64   `json:"last_seen"`
	PointCount int64   `json:"point_count"`
	SampleLat  *float64 `json:"sample_lat,omitempty"`
	SampleLon  *float64 `json:"sample_lon,omitempty"`
}

type Point struct {
	ID         int64    `json:"id"`
	DeviceID   int64    `json:"device_id"`
	DeviceName string   `json:"device_name,omitempty"`
	TID        string   `json:"tid,omitempty"`
	Tst        int64    `json:"tst"`
	Lat      float64  `json:"lat"`
	Lon      float64  `json:"lon"`
	Acc      *float64 `json:"acc,omitempty"`
	Alt      *float64 `json:"alt,omitempty"`
	Vel      *float64 `json:"vel,omitempty"`
	Cog      *float64 `json:"cog,omitempty"`
	Batt     *int     `json:"batt,omitempty"`
	BS       *int     `json:"bs,omitempty"`
	Conn     string   `json:"conn,omitempty"`
	Trig     string   `json:"trig,omitempty"`
	WifiID   *int64   `json:"wifi_id,omitempty"`
	SSID       string   `json:"ssid,omitempty"`
	BSSID      string   `json:"bssid,omitempty"`
	ClientIP   string   `json:"client_ip,omitempty"`
	ReceivedAt int64    `json:"received_at,omitempty"`
	Address    string   `json:"address,omitempty"`
	Source     string   `json:"source,omitempty"`
	SourceID   *int64   `json:"source_id,omitempty"`
}

type WifiSession struct {
	StartTst    int64   `json:"start_tst"`
	EndTst      int64   `json:"end_tst"`
	DurationSec int64   `json:"duration_sec"`
	PointCount  int     `json:"point_count"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	Address     string  `json:"address,omitempty"`
	ClientIP    string  `json:"client_ip,omitempty"`
}

type WifiHistory struct {
	Wifi          WifiNetwork   `json:"wifi"`
	LatestLat     *float64      `json:"latest_lat,omitempty"`
	LatestLon     *float64      `json:"latest_lon,omitempty"`
	LatestTst     int64         `json:"latest_tst,omitempty"`
	LatestAddress string        `json:"latest_address,omitempty"`
	Sessions      []WifiSession `json:"sessions"`
	Truncated     bool          `json:"truncated,omitempty"`
}

type Stats struct {
	TotalPoints  int64  `json:"total_points"`
	WifiPoints   int64  `json:"wifi_points"`
	UniqueWifis  int64  `json:"unique_wifis"`
	DeviceCount  int64  `json:"device_count"`
	PlaceCount   int64  `json:"place_count"`
	FirstTst     int64  `json:"first_tst"`
	LastTst      int64  `json:"last_tst"`
	DBSizeBytes  int64  `json:"db_size_bytes"`
}

func NormalizeBSSID(bssid string) string {
	b := strings.ToLower(strings.TrimSpace(bssid))
	if b == "" || b == "00:00:00:00:00:00" || b == "02:00:00:00:00:00" {
		return ""
	}
	return b
}

func NormalizeSSID(ssid string) string {
	s := strings.TrimSpace(ssid)
	if s == "<unknown ssid>" || s == "unknown" {
		return ""
	}
	return s
}

// DeviceDisplayName derives a human-readable device name (e.g. "Phone" from topic "owntracks/user/Phone").
func DeviceDisplayName(name, topic, tid string) string {
	name = strings.TrimSpace(name)
	topic = strings.TrimSpace(topic)
	tid = strings.TrimSpace(tid)
	if name != "" && name != tid && name != "default" {
		return name
	}
	if topic != "" {
		parts := strings.Split(strings.Trim(topic, "/"), "/")
		if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
			return last
		}
	}
	if name != "" {
		return name
	}
	return tid
}

func (s *Store) UpsertDevice(ctx context.Context, tid, topic string, tst int64) (int64, error) {
	tid = strings.TrimSpace(tid)
	topic = strings.TrimSpace(topic)
	if tid == "" {
		tid = "default"
	}
	devName := DeviceDisplayName("", topic, tid)
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO devices(tid, topic, name, last_seen)
		VALUES(?, ?, ?, ?)
		ON CONFLICT(tid, topic) DO UPDATE SET
			name = CASE WHEN devices.name = '' OR devices.name = devices.tid OR devices.name = 'default' THEN excluded.name ELSE devices.name END,
			last_seen = CASE WHEN excluded.last_seen > devices.last_seen THEN excluded.last_seen ELSE devices.last_seen END
	`, tid, topic, devName, tst)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.DB.QueryRowContext(ctx, `SELECT id FROM devices WHERE tid = ? AND topic = ?`, tid, topic).Scan(&id)
	return id, err
}

func (s *Store) UpsertWifi(ctx context.Context, ssid, bssid string, tst int64) (*int64, error) {
	ssid = NormalizeSSID(ssid)
	bssid = NormalizeBSSID(bssid)
	if ssid == "" && bssid == "" {
		return nil, nil
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO wifi_networks(ssid, bssid, first_seen, last_seen, point_count)
		VALUES(?, ?, ?, ?, 1)
		ON CONFLICT(ssid, bssid) DO UPDATE SET
			first_seen = CASE WHEN excluded.first_seen > 0 AND (wifi_networks.first_seen = 0 OR excluded.first_seen < wifi_networks.first_seen) THEN excluded.first_seen ELSE wifi_networks.first_seen END,
			last_seen = CASE WHEN excluded.last_seen > wifi_networks.last_seen THEN excluded.last_seen ELSE wifi_networks.last_seen END,
			point_count = wifi_networks.point_count + 1
	`, ssid, bssid, tst, tst)
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.DB.QueryRowContext(ctx, `SELECT id FROM wifi_networks WHERE ssid = ? AND bssid = ?`, ssid, bssid).Scan(&id)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func (s *Store) InsertPoint(ctx context.Context, p *Point) (int64, error) {
	// Light deduplication for repeated OwnTracks retries (same device + timestamp + exact coords)
	var existingID int64
	err := s.DB.QueryRowContext(ctx, `
		SELECT id FROM points
		WHERE tst = ? AND device_id = ? AND abs(lat - ?) < 1e-7 AND abs(lon - ?) < 1e-7
		LIMIT 1
	`, p.Tst, p.DeviceID, p.Lat, p.Lon).Scan(&existingID)
	if err == nil {
		return existingID, nil
	}

	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO points(device_id, tst, lat, lon, acc, alt, vel, cog, batt, bs, conn, trig, wifi_id, client_ip, received_at, source, source_id)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, p.DeviceID, p.Tst, p.Lat, p.Lon, p.Acc, p.Alt, p.Vel, p.Cog, p.Batt, p.BS, p.Conn, p.Trig, p.WifiID, p.ClientIP, p.ReceivedAt, p.Source, p.SourceID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) QueryPoints(ctx context.Context, fromTst, toTst int64, deviceID int64, wifiID int64, limit int) ([]Point, error) {
	if limit <= 0 || limit > 500005 {
		limit = 200000
	}

	var args []any
	var conds []string
	conds = append(conds, "p.tst >= ?", "p.tst <= ?")
	args = append(args, fromTst, toTst)

	if deviceID > 0 {
		conds = append(conds, "p.device_id = ?")
		args = append(args, deviceID)
	}
	if wifiID > 0 {
		conds = append(conds, "p.wifi_id = ?")
		args = append(args, wifiID)
	}
	args = append(args, limit)

	q := `
		SELECT
			p.id, p.device_id, COALESCE(d.tid, ''), COALESCE(d.name, ''), COALESCE(d.topic, ''), p.tst, p.lat, p.lon,
			p.acc, p.alt, p.vel, p.cog, p.batt, p.bs, p.conn, p.trig,
			p.wifi_id, COALESCE(w.ssid, ''), COALESCE(w.bssid, ''), COALESCE(p.client_ip, ''), COALESCE(p.received_at, 0), p.source
		FROM points p
		LEFT JOIN devices d ON d.id = p.device_id
		LEFT JOIN wifi_networks w ON w.id = p.wifi_id
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY p.tst ASC, p.id ASC
		LIMIT ?
	`

	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	pts := make([]Point, 0, 1024)
	for rows.Next() {
		var p Point
		var devName, devTopic string
		if err := rows.Scan(
			&p.ID, &p.DeviceID, &p.TID, &devName, &devTopic, &p.Tst, &p.Lat, &p.Lon,
			&p.Acc, &p.Alt, &p.Vel, &p.Cog, &p.Batt, &p.BS, &p.Conn, &p.Trig,
			&p.WifiID, &p.SSID, &p.BSSID, &p.ClientIP, &p.ReceivedAt, &p.Source,
		); err != nil {
			return nil, err
		}
		p.DeviceName = DeviceDisplayName(devName, devTopic, p.TID)
		pts = append(pts, p)
	}
	return pts, rows.Err()
}

func (s *Store) GetLatestPoint(ctx context.Context, deviceID int64) (*Point, error) {
	var args []any
	q := `
		SELECT
			p.id, p.device_id, COALESCE(d.tid, ''), COALESCE(d.name, ''), COALESCE(d.topic, ''), p.tst, p.lat, p.lon,
			p.acc, p.alt, p.vel, p.cog, p.batt, p.bs, p.conn, p.trig,
			p.wifi_id, COALESCE(w.ssid, ''), COALESCE(w.bssid, ''), COALESCE(p.client_ip, ''), COALESCE(p.received_at, 0), p.source
		FROM points p
		LEFT JOIN devices d ON d.id = p.device_id
		LEFT JOIN wifi_networks w ON w.id = p.wifi_id`
	if deviceID > 0 {
		q += ` WHERE p.device_id = ?`
		args = append(args, deviceID)
	}
	q += ` ORDER BY p.tst DESC, p.id DESC LIMIT 1`

	var p Point
	var devName, devTopic string
	err := s.DB.QueryRowContext(ctx, q, args...).Scan(
		&p.ID, &p.DeviceID, &p.TID, &devName, &devTopic, &p.Tst, &p.Lat, &p.Lon,
		&p.Acc, &p.Alt, &p.Vel, &p.Cog, &p.Batt, &p.BS, &p.Conn, &p.Trig,
		&p.WifiID, &p.SSID, &p.BSSID, &p.ClientIP, &p.ReceivedAt, &p.Source,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.DeviceName = DeviceDisplayName(devName, devTopic, p.TID)
	return &p, nil
}

func (s *Store) ListDevices(ctx context.Context) ([]Device, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, tid, topic, name, last_seen FROM devices ORDER BY last_seen DESC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.TID, &d.Topic, &d.Name, &d.LastSeen); err != nil {
			return nil, err
		}
		d.Name = DeviceDisplayName(d.Name, d.Topic, d.TID)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ListWifis(ctx context.Context, search string, limit int) ([]WifiNetwork, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var rows *sql.Rows
	var err error
	if search != "" {
		like := "%" + search + "%"
		rows, err = s.DB.QueryContext(ctx, `
			SELECT w.id, w.ssid, w.bssid, w.first_seen, w.last_seen, w.point_count,
				(SELECT p.lat FROM points p WHERE p.wifi_id = w.id ORDER BY p.tst DESC LIMIT 1),
				(SELECT p.lon FROM points p WHERE p.wifi_id = w.id ORDER BY p.tst DESC LIMIT 1)
			FROM wifi_networks w
			WHERE w.ssid LIKE ? OR w.bssid LIKE ?
			ORDER BY w.point_count DESC, w.last_seen DESC
			LIMIT ?
		`, like, like, limit)
	} else {
		rows, err = s.DB.QueryContext(ctx, `
			SELECT w.id, w.ssid, w.bssid, w.first_seen, w.last_seen, w.point_count,
				(SELECT p.lat FROM points p WHERE p.wifi_id = w.id ORDER BY p.tst DESC LIMIT 1),
				(SELECT p.lon FROM points p WHERE p.wifi_id = w.id ORDER BY p.tst DESC LIMIT 1)
			FROM wifi_networks w
			ORDER BY w.point_count DESC, w.last_seen DESC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []WifiNetwork{}
	for rows.Next() {
		var w WifiNetwork
		if err := rows.Scan(&w.ID, &w.SSID, &w.BSSID, &w.FirstSeen, &w.LastSeen, &w.PointCount, &w.SampleLat, &w.SampleLon); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetWifiHistory returns the latest recorded location and grouped connection sessions (newest first) for a Wi-Fi network.
func (s *Store) GetWifiHistory(ctx context.Context, wifiID int64, maxSessions int) (*WifiHistory, error) {
	if maxSessions <= 0 || maxSessions > 500 {
		maxSessions = 150
	}

	var w WifiNetwork
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, ssid, bssid, first_seen, last_seen, point_count
		FROM wifi_networks
		WHERE id = ?
	`, wifiID).Scan(&w.ID, &w.SSID, &w.BSSID, &w.FirstSeen, &w.LastSeen, &w.PointCount)
	if err != nil {
		return nil, err
	}

	const maxScanRows = 60000
	rows, err := s.DB.QueryContext(ctx, `
		SELECT tst, lat, lon, COALESCE(client_ip, '')
		FROM points
		WHERE wifi_id = ?
		ORDER BY tst DESC, id DESC
		LIMIT ?
	`, wifiID, maxScanRows+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	hist := &WifiHistory{
		Wifi:     w,
		Sessions: []WifiSession{},
	}

	const sessionGapSec = 30 * 60 // 30 minutes separates distinct connection sessions
	var cur *WifiSession
	scanned := 0

	for rows.Next() {
		scanned++
		if scanned > maxScanRows {
			hist.Truncated = true
			break
		}
		var tst int64
		var lat, lon float64
		var ip string
		if err := rows.Scan(&tst, &lat, &lon, &ip); err != nil {
			return nil, err
		}
		if hist.LatestLat == nil {
			lt, ln := lat, lon
			hist.LatestLat = &lt
			hist.LatestLon = &ln
			hist.LatestTst = tst
			hist.Wifi.SampleLat = &lt
			hist.Wifi.SampleLon = &ln
		}

		// Rows arrive newest-first (tst descending).
		if cur == nil {
			cur = &WifiSession{
				StartTst:   tst,
				EndTst:     tst,
				PointCount: 1,
				Lat:        lat,
				Lon:        lon,
				ClientIP:   ip,
			}
			continue
		}

		if cur.StartTst-tst <= sessionGapSec {
			cur.StartTst = tst
			cur.PointCount++
			if cur.ClientIP == "" && ip != "" {
				cur.ClientIP = ip
			}
		} else {
			cur.DurationSec = cur.EndTst - cur.StartTst
			hist.Sessions = append(hist.Sessions, *cur)
			if len(hist.Sessions) >= maxSessions {
				cur = nil
				hist.Truncated = true
				break
			}
			cur = &WifiSession{
				StartTst:   tst,
				EndTst:     tst,
				PointCount: 1,
				Lat:        lat,
				Lon:        lon,
				ClientIP:   ip,
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if cur != nil && len(hist.Sessions) < maxSessions {
		cur.DurationSec = cur.EndTst - cur.StartTst
		hist.Sessions = append(hist.Sessions, *cur)
	}

	// Enrich latest location + sessions with cached reverse-geocoded addresses.
	keySet := map[string]struct{}{}
	keys := make([]string, 0, len(hist.Sessions)+1)
	if hist.LatestLat != nil && hist.LatestLon != nil {
		k := GridKey(*hist.LatestLat, *hist.LatestLon)
		keySet[k] = struct{}{}
		keys = append(keys, k)
	}
	for i := range hist.Sessions {
		k := GridKey(hist.Sessions[i].Lat, hist.Sessions[i].Lon)
		if _, ok := keySet[k]; !ok {
			keySet[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	if len(keys) > 0 {
		addrMap := s.LookupAddresses(ctx, keys)
		if hist.LatestLat != nil && hist.LatestLon != nil {
			hist.LatestAddress = addrMap[GridKey(*hist.LatestLat, *hist.LatestLon)]
		}
		for i := range hist.Sessions {
			hist.Sessions[i].Address = addrMap[GridKey(hist.Sessions[i].Lat, hist.Sessions[i].Lon)]
		}
	}

	return hist, nil
}

func (s *Store) GetStats(ctx context.Context) (*Stats, error) {
	st := &Stats{}
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM points`).Scan(&st.TotalPoints)
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(point_count), 0), COUNT(*) FROM wifi_networks`).Scan(&st.WifiPoints, &st.UniqueWifis)
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices`).Scan(&st.DeviceCount)
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM places`).Scan(&st.PlaceCount)
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MIN(tst), 0), COALESCE(MAX(tst), 0) FROM points`).Scan(&st.FirstTst, &st.LastTst)
	var pageCount, pageSize int64
	_ = s.DB.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pageCount)
	_ = s.DB.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize)
	st.DBSizeBytes = pageCount * pageSize
	return st, nil
}

// AvailableDates returns YYYY-MM-DD counts for calendar navigation (grouped in SQLite using tzOffsetSec).
type DaySummary struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

func (s *Store) ListActiveDays(ctx context.Context, fromTst, toTst int64, tzOffsetSec int64, deviceID int64) ([]DaySummary, error) {
	var args []any
	q := `
		SELECT strftime('%Y-%m-%d', tst + ?, 'unixepoch') AS d, COUNT(*)
		FROM points
		WHERE tst >= ? AND tst <= ?`
	args = append(args, tzOffsetSec, fromTst, toTst)
	if deviceID > 0 {
		q += ` AND device_id = ?`
		args = append(args, deviceID)
	}
	q += ` GROUP BY d ORDER BY d DESC`

	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DaySummary{}
	for rows.Next() {
		var d DaySummary
		if err := rows.Scan(&d.Date, &d.Count); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
