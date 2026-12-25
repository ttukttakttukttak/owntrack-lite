package engine

import (
	"testing"

	"owntrack-lite/internal/db"
)

func ptrF(v float64) *float64 { return &v }
func ptrI(v int) *int         { return &v }

func TestSameSSIDDifferentLocationsCollapseSeparately(t *testing.T) {
	// Same SSID "HomeWiFi_5G" at 자취방 (Seoul) and 본가 (Busan)
	places := []db.Place{
		{
			ID:        1,
			Name:      "자취방",
			Lat:       37.5000,
			Lon:       127.0500,
			RadiusM:   300,
			SSID:      "HomeWiFi_5G",
			MatchMode: "wifi_and_radius",
			Color:     "#2563eb",
		},
		{
			ID:        2,
			Name:      "본가",
			Lat:       35.1500,
			Lon:       129.0500,
			RadiusM:   300,
			SSID:      "HomeWiFi_5G",
			MatchMode: "wifi_and_radius",
			Color:     "#16a34a",
		},
	}

	points := []db.Point{
		// 3 drifting indoor points at 자취방 (even with bad accuracy 400m!)
		{ID: 1, Tst: 1000, Lat: 37.5005, Lon: 127.0504, Acc: ptrF(400), Batt: ptrI(90), SSID: "HomeWiFi_5G", BSSID: "aa:aa:aa:aa:aa:01"},
		{ID: 2, Tst: 1300, Lat: 37.4997, Lon: 127.0496, Acc: ptrF(250), Batt: ptrI(88), SSID: "HomeWiFi_5G", BSSID: "aa:aa:aa:aa:aa:01"},
		{ID: 3, Tst: 1600, Lat: 37.5002, Lon: 127.0501, Acc: ptrF(80), Batt: ptrI(85), SSID: "HomeWiFi_5G", BSSID: "aa:aa:aa:aa:aa:01"},
		// Noisy outdoor GPS point (acc=500m, no place match) -> should be filtered
		{ID: 4, Tst: 2000, Lat: 36.5000, Lon: 128.0000, Acc: ptrF(500), Batt: ptrI(80), Conn: "m"},
		// Good outdoor point on the way
		{ID: 5, Tst: 2200, Lat: 36.3500, Lon: 127.9000, Acc: ptrF(15), Batt: ptrI(78), Conn: "m"},
		// 2 drifting indoor points at 본가 (same SSID, different coords)
		{ID: 6, Tst: 5000, Lat: 35.1503, Lon: 129.0502, Acc: ptrF(300), Batt: ptrI(60), SSID: "HomeWiFi_5G", BSSID: "bb:bb:bb:bb:bb:02"},
		{ID: 7, Tst: 5600, Lat: 35.1498, Lon: 129.0497, Acc: ptrF(120), Batt: ptrI(55), SSID: "HomeWiFi_5G", BSSID: "bb:bb:bb:bb:bb:02"},
	}

	res := BuildTimeline(points, places, TimelineOptions{
		MaxAccMeters:   150,
		CollapsePlaces: true,
	})

	if res.FilteredNoise != 1 {
		t.Fatalf("expected 1 filtered noise point, got %d", res.FilteredNoise)
	}
	if len(res.Items) != 3 {
		t.Fatalf("expected 3 timeline items (자취방 stay, 1 outdoor point, 본가 stay), got %d", len(res.Items))
	}

	if res.Items[0].Kind != "stay" || res.Items[0].PlaceName != "자취방" || res.Items[0].PointCount != 3 || res.Items[0].DurationSec != 600 {
		t.Fatalf("unexpected first item: %+v", res.Items[0])
	}
	if res.Items[0].Lat != 37.5000 || res.Items[0].Lon != 127.0500 {
		t.Fatalf("expected snapped coordinates for 자취방, got (%f, %f)", res.Items[0].Lat, res.Items[0].Lon)
	}
	if res.Items[1].Kind != "point" || res.Items[1].PointID != 5 {
		t.Fatalf("unexpected middle item: %+v", res.Items[1])
	}
	if res.Items[2].Kind != "stay" || res.Items[2].PlaceName != "본가" || res.Items[2].PointCount != 2 || res.Items[2].DurationSec != 600 {
		t.Fatalf("unexpected third item: %+v", res.Items[2])
	}
}

func TestAutoStayDetectionUnregisteredPlace(t *testing.T) {
	// 1 outdoor walking point -> 5 stationary cafe points over 10 minutes within ~18m -> 1 leaving point
	points := []db.Point{
		{ID: 1, Tst: 1000, Lat: 37.5600, Lon: 126.9700, Acc: ptrF(10)},
		{ID: 2, Tst: 1200, Lat: 37.5650, Lon: 126.9750, Acc: ptrF(12), SSID: "Cafe_5G", BSSID: "cc:cc:cc:cc:cc:01"},
		{ID: 3, Tst: 1320, Lat: 37.5651, Lon: 126.9751, Acc: ptrF(15), SSID: "Cafe_5G", BSSID: "cc:cc:cc:cc:cc:01"},
		{ID: 4, Tst: 1440, Lat: 37.5649, Lon: 126.9749, Acc: ptrF(18), SSID: "Cafe_5G", BSSID: "cc:cc:cc:cc:cc:01"},
		{ID: 5, Tst: 1620, Lat: 37.5650, Lon: 126.9751, Acc: ptrF(14), SSID: "Cafe_5G", BSSID: "cc:cc:cc:cc:cc:01"},
		{ID: 6, Tst: 1800, Lat: 37.5651, Lon: 126.9750, Acc: ptrF(10), SSID: "Cafe_5G", BSSID: "cc:cc:cc:cc:cc:01"},
		{ID: 7, Tst: 2000, Lat: 37.5720, Lon: 126.9820, Acc: ptrF(10)},
	}

	res := BuildTimeline(points, nil, TimelineOptions{
		MaxAccMeters:   150,
		CollapsePlaces: true,
		AutoStay:       true,
	})

	if res.AutoStayCount != 1 {
		t.Fatalf("expected 1 auto stay, got %d", res.AutoStayCount)
	}
	if len(res.Items) != 3 {
		t.Fatalf("expected 3 items (walk, auto-stay, walk), got %d", len(res.Items))
	}
	if res.Items[1].Kind != "stay" || !res.Items[1].IsAutoStay || res.Items[1].PointCount != 5 || res.Items[1].DurationSec != 600 {
		t.Fatalf("unexpected auto stay item: %+v", res.Items[1])
	}
}

func TestSmoothSpikesPlaceBounceAndMovementVSpike(t *testing.T) {
	places := []db.Place{
		{
			ID:        1,
			Name:      "집",
			Lat:       37.5665,
			Lon:       126.9780,
			RadiusM:   80,
			MatchMode: "radius_only",
			Color:     "#0072B2",
		},
	}

	points := []db.Point{
		// Inside 집
		{ID: 1, Tst: 1000, Lat: 37.5665, Lon: 126.9780, Acc: ptrF(15)},
		{ID: 2, Tst: 1060, Lat: 37.5666, Lon: 126.9781, Acc: ptrF(15)},
		// 1-point indoor bounce ~130m south with ±100m accuracy -> should be absorbed into 집!
		{ID: 3, Tst: 1080, Lat: 37.5654, Lon: 126.9785, Acc: ptrF(100), Conn: "w"},
		// Back inside 집 20s later
		{ID: 4, Tst: 1100, Lat: 37.5665, Lon: 126.9780, Acc: ptrF(15)},
		// Walk away cleanly along road
		{ID: 5, Tst: 1300, Lat: 37.5684, Lon: 126.9810, Acc: ptrF(12)},
		// Single V-spike jumping ~200m sideways and snapping back 15s later -> should be dropped!
		{ID: 6, Tst: 1315, Lat: 37.5702, Lon: 126.9825, Acc: ptrF(65)},
		{ID: 7, Tst: 1330, Lat: 37.5686, Lon: 126.9812, Acc: ptrF(12)},
	}

	res := BuildTimeline(points, places, TimelineOptions{
		MaxAccMeters:   150,
		CollapsePlaces: true,
		AutoStay:       true,
		SmoothSpikes:   true,
	})

	if res.SmoothedSpikes != 2 {
		t.Fatalf("expected 2 smoothed spikes (1 place bounce + 1 movement V-spike), got %d", res.SmoothedSpikes)
	}
	// Expected: 1 merged 집 stay (4 pts including bridged bounce) + 2 valid walking points (#5, #7)
	if len(res.Items) != 3 {
		t.Fatalf("expected 3 items, got %d: %+v", len(res.Items), res.Items)
	}
	if res.Items[0].Kind != "stay" || res.Items[0].PlaceName != "집" || res.Items[0].PointCount != 4 {
		t.Fatalf("expected single merged 집 stay with 4 pts, got %+v", res.Items[0])
	}
	if res.Items[1].PointID != 5 || res.Items[2].PointID != 7 {
		t.Fatalf("expected walking points #5 and #7 (with #6 spike removed), got %d and %d", res.Items[1].PointID, res.Items[2].PointID)
	}
}

func TestStayDominantWifiAndIP(t *testing.T) {
	places := []db.Place{
		{ID: 1, Name: "집", Lat: 37.5665, Lon: 126.9780, RadiusM: 120, MatchMode: "radius_only", Priority: 10},
	}
	pts := []db.Point{
		{Tst: 1000, Lat: 37.5665, Lon: 126.9780, SSID: "Guest_WiFi", BSSID: "aa:aa:aa:aa:aa:aa", ClientIP: "198.51.100.10"},
		{Tst: 1030, Lat: 37.5665, Lon: 126.9780, SSID: "Home_5G", BSSID: "bb:bb:bb:bb:bb:bb", ClientIP: "203.0.113.10"},
		{Tst: 1060, Lat: 37.5665, Lon: 126.9780, SSID: "Home_5G", BSSID: "bb:bb:bb:bb:bb:bb", ClientIP: "203.0.113.10"},
		{Tst: 1090, Lat: 37.5665, Lon: 126.9780, SSID: "Home_5G", BSSID: "bb:bb:bb:bb:bb:bb", ClientIP: "203.0.113.10"},
	}

	res := BuildTimeline(pts, places, TimelineOptions{CollapsePlaces: true, AutoStay: true})
	if len(res.Items) != 1 || res.Items[0].Kind != "stay" {
		t.Fatalf("expected 1 collapsed stay, got %+v", res.Items)
	}
	st := res.Items[0]
	if st.SSID != "Home_5G" || st.BSSID != "bb:bb:bb:bb:bb:bb" || st.ClientIP != "203.0.113.10" {
		t.Fatalf("expected dominant wifi/ip Home_5G / 203.0.113.10, got ssid=%q bssid=%q ip=%q", st.SSID, st.BSSID, st.ClientIP)
	}
	if len(st.SSIDs) != 2 || st.SSIDs[0] != "Home_5G" || len(st.ClientIPs) != 2 || st.ClientIPs[0] != "203.0.113.10" {
		t.Fatalf("expected frequency-ordered ssids/ips, got ssids=%v ips=%v", st.SSIDs, st.ClientIPs)
	}
}
