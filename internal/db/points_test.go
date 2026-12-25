package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestClientIPAndWifiHistory(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	devID, err := store.UpsertDevice(ctx, "ph", "owntracks/user/Phone", 1000)
	if err != nil {
		t.Fatalf("upsert device: %v", err)
	}
	wifiID, err := store.UpsertWifi(ctx, "Cafe_5G", "aa:bb:cc:dd:ee:ff", 1000)
	if err != nil || wifiID == nil {
		t.Fatalf("upsert wifi: %v", err)
	}

	// Session 1: 1000..1300 (2 points), Session 2: 5000..5600 (2 points, >30min gap)
	pts := []*Point{
		{DeviceID: devID, Tst: 1000, Lat: 37.5001, Lon: 127.0001, WifiID: wifiID, ClientIP: "203.0.113.10", Source: "owntracks"},
		{DeviceID: devID, Tst: 1300, Lat: 37.5002, Lon: 127.0002, WifiID: wifiID, ClientIP: "203.0.113.10", Source: "owntracks"},
		{DeviceID: devID, Tst: 5000, Lat: 37.5101, Lon: 127.0101, WifiID: wifiID, ClientIP: "198.51.100.20", Source: "owntracks"},
		{DeviceID: devID, Tst: 5600, Lat: 37.5105, Lon: 127.0105, WifiID: wifiID, ClientIP: "198.51.100.20", Source: "owntracks"},
	}
	for _, p := range pts {
		if _, err := store.InsertPoint(ctx, p); err != nil {
			t.Fatalf("insert point: %v", err)
		}
	}

	queried, err := store.QueryPoints(ctx, 0, 10000, 0, 0, 100)
	if err != nil {
		t.Fatalf("query points: %v", err)
	}
	if len(queried) != 4 {
		t.Fatalf("expected 4 points, got %d", len(queried))
	}
	if queried[0].ClientIP != "203.0.113.10" || queried[3].ClientIP != "198.51.100.20" {
		t.Fatalf("unexpected client IPs: %q, %q", queried[0].ClientIP, queried[3].ClientIP)
	}
	if queried[0].DeviceName != "Phone" {
		t.Fatalf("expected device_name Phone, got %q", queried[0].DeviceName)
	}

	hist, err := store.GetWifiHistory(ctx, *wifiID, 50)
	if err != nil {
		t.Fatalf("get wifi history: %v", err)
	}
	if hist.LatestLat == nil || *hist.LatestLat != 37.5105 || hist.LatestTst != 5600 {
		t.Fatalf("expected latest location (37.5105 @ 5600), got %+v", hist)
	}
	if len(hist.Sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(hist.Sessions))
	}
	// Newest session first
	if hist.Sessions[0].StartTst != 5000 || hist.Sessions[0].EndTst != 5600 || hist.Sessions[0].DurationSec != 600 || hist.Sessions[0].PointCount != 2 {
		t.Fatalf("unexpected newest session: %+v", hist.Sessions[0])
	}
	if hist.Sessions[1].StartTst != 1000 || hist.Sessions[1].EndTst != 1300 || hist.Sessions[1].DurationSec != 300 {
		t.Fatalf("unexpected older session: %+v", hist.Sessions[1])
	}
}
