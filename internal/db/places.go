package db

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type Place struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	RadiusM   float64 `json:"radius_m"`
	SSID      string  `json:"ssid"`
	BSSID     string  `json:"bssid"`
	MatchMode string  `json:"match_mode"` // wifi_and_radius | bssid_only | radius_only
	Color     string  `json:"color"`
	Priority  int     `json:"priority"`
	CreatedAt int64   `json:"created_at"`
}

func sanitizePlace(p *Place) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 100 {
		return fmt.Errorf("invalid place name")
	}
	if math.IsNaN(p.Lat) || math.IsInf(p.Lat, 0) || p.Lat < -90 || p.Lat > 90 {
		return fmt.Errorf("invalid latitude")
	}
	if math.IsNaN(p.Lon) || math.IsInf(p.Lon, 0) || p.Lon < -180 || p.Lon > 180 {
		return fmt.Errorf("invalid longitude")
	}
	p.SSID = NormalizeSSID(p.SSID)
	p.BSSID = NormalizeBSSID(p.BSSID)
	if p.RadiusM <= 0 {
		p.RadiusM = 250
	} else if p.RadiusM < 10 {
		p.RadiusM = 10
	} else if p.RadiusM > 50000 {
		p.RadiusM = 50000
	}
	switch p.MatchMode {
	case "wifi_and_radius", "bssid_only", "radius_only":
	default:
		if p.SSID != "" || p.BSSID != "" {
			p.MatchMode = "wifi_and_radius"
		} else {
			p.MatchMode = "radius_only"
		}
	}
	if !hexColorRe.MatchString(p.Color) {
		p.Color = "#2563eb"
	}
	return nil
}

func (s *Store) ListPlaces(ctx context.Context) ([]Place, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, name, lat, lon, radius_m, ssid, bssid, match_mode, color, priority, created_at
		FROM places
		ORDER BY priority DESC, radius_m ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Place{}
	for rows.Next() {
		var p Place
		if err := rows.Scan(&p.ID, &p.Name, &p.Lat, &p.Lon, &p.RadiusM, &p.SSID, &p.BSSID, &p.MatchMode, &p.Color, &p.Priority, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CreatePlace(ctx context.Context, p *Place) error {
	if err := sanitizePlace(p); err != nil {
		return err
	}
	p.CreatedAt = time.Now().Unix()
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO places(name, lat, lon, radius_m, ssid, bssid, match_mode, color, priority, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, p.Name, p.Lat, p.Lon, p.RadiusM, p.SSID, p.BSSID, p.MatchMode, p.Color, p.Priority, p.CreatedAt)
	if err != nil {
		return err
	}
	p.ID, err = res.LastInsertId()
	return err
}

func (s *Store) UpdatePlace(ctx context.Context, p *Place) error {
	if err := sanitizePlace(p); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE places
		SET name=?, lat=?, lon=?, radius_m=?, ssid=?, bssid=?, match_mode=?, color=?, priority=?
		WHERE id=?
	`, p.Name, p.Lat, p.Lon, p.RadiusM, p.SSID, p.BSSID, p.MatchMode, p.Color, p.Priority, p.ID)
	return err
}

func (s *Store) DeletePlace(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM places WHERE id=?`, id)
	return err
}
