package engine

import (
	"math"
	"sort"
	"strings"

	"owntrack-lite/internal/db"
)

// rankByFrequency returns keys sorted by highest occurrence count first,
// breaking ties by most recently seen (higher lastIdx), then lexicographically.
func rankByFrequency(counts map[string]int, lastIdx map[string]int) []string {
	if len(counts) == 0 {
		return nil
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ci, cj := counts[keys[i]], counts[keys[j]]
		if ci != cj {
			return ci > cj
		}
		li, lj := lastIdx[keys[i]], lastIdx[keys[j]]
		if li != lj {
			return li > lj
		}
		return keys[i] < keys[j]
	})
	return keys
}

type TimelineOptions struct {
	MaxAccMeters      float64 // 0 = no filter
	CollapsePlaces    bool    // collapse consecutive points matched to same place into 1 pin
	AutoStay          bool    // detect unregistered stationary visits (>=AutoStayMinSec within AutoStayRadiusM)
	SmoothSpikes      bool    // bridge brief indoor place GPS bounces & drop impossible movement V-spikes
	AutoStayRadiusM   float64 // default 50m (accounts for indoor building GPS drift)
	AutoStayMinSec    int64   // default 300s (5 minutes)
	AutoStayMinPoints int     // default 3 points
	IncludeRawPts     bool    // also return raw points for table/overlay
}

// TimelineItem is either a collapsed stay ("stay" — registered place OR auto-detected visit)
// or a single raw movement point ("point").
type TimelineItem struct {
	Kind        string   `json:"kind"` // "stay" | "point"
	IsAutoStay  bool     `json:"is_auto_stay,omitempty"`
	StartTst    int64    `json:"start_tst"`
	EndTst      int64    `json:"end_tst"`
	DurationSec int64    `json:"duration_sec"`
	Lat         float64  `json:"lat"`
	Lon         float64  `json:"lon"`
	PointCount  int      `json:"point_count"`
	PointID     int64    `json:"point_id,omitempty"`
	PlaceID     *int64   `json:"place_id,omitempty"`
	PlaceName   string   `json:"place_name,omitempty"`
	PlaceColor  string   `json:"place_color,omitempty"`
	Acc         *float64 `json:"acc,omitempty"`
	Alt         *float64 `json:"alt,omitempty"`
	Vel         *float64 `json:"vel,omitempty"`
	Batt        *int     `json:"batt,omitempty"`
	BS          *int     `json:"bs,omitempty"`
	MinBatt     *int     `json:"min_batt,omitempty"`
	MaxBatt     *int     `json:"max_batt,omitempty"`
	Conn        string   `json:"conn,omitempty"`
	SSID        string   `json:"ssid,omitempty"`
	BSSID       string   `json:"bssid,omitempty"`
	SSIDs       []string `json:"ssids,omitempty"`
	BSSIDs      []string `json:"bssids,omitempty"`
	ClientIP    string   `json:"client_ip,omitempty"`
	ClientIPs   []string `json:"client_ips,omitempty"`
	DeviceName  string   `json:"device_name,omitempty"`
	TID         string   `json:"tid,omitempty"`
	Source      string   `json:"source,omitempty"`
	Address     string   `json:"address,omitempty"`
}

type RouteCoord struct {
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Tst     int64   `json:"tst"`
	IsPlace bool    `json:"is_place,omitempty"`
	PlaceID *int64  `json:"place_id,omitempty"`
	SSID    string  `json:"ssid,omitempty"`
}

type TimelineResponse struct {
	RawCount       int            `json:"raw_count"`
	FilteredNoise  int            `json:"filtered_noise"`
	SmoothedSpikes int            `json:"smoothed_spikes,omitempty"`
	CollapsedCount int            `json:"collapsed_count"`
	AutoStayCount  int            `json:"auto_stay_count,omitempty"`
	Truncated      bool           `json:"truncated,omitempty"`
	TotalDistanceM float64        `json:"total_distance_m"`
	Items          []TimelineItem `json:"items"`
	Route          []RouteCoord   `json:"route"`
	RawPoints      []db.Point     `json:"raw_points,omitempty"`
	WifiSummary    []WifiHit      `json:"wifi_summary"`
}

type WifiHit struct {
	WifiID    *int64  `json:"wifi_id,omitempty"`
	SSID      string  `json:"ssid"`
	BSSID     string  `json:"bssid"`
	Count     int     `json:"count"`
	FirstTst  int64   `json:"first_tst"`
	LastTst   int64   `json:"last_tst"`
	SampleLat float64 `json:"sample_lat"`
	SampleLon float64 `json:"sample_lon"`
	PlaceName string  `json:"place_name,omitempty"`
}

const earthRadiusM = 6371000.0

func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	rLat1 := lat1 * math.Pi / 180.0
	rLat2 := lat2 * math.Pi / 180.0

	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rLat1)*math.Cos(rLat2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusM * c
}

// MatchPlace finds the highest-priority Place Anchor matching a point.
// Places are assumed pre-sorted by priority DESC, radius_m ASC.
func MatchPlace(pt db.Point, places []db.Place) *db.Place {
	ptBSSID := strings.ToLower(pt.BSSID)
	for i := range places {
		pl := &places[i]
		hasSSIDRule := pl.SSID != ""
		hasBSSIDRule := pl.BSSID != ""

		wifiMatches := func() bool {
			if !hasSSIDRule && !hasBSSIDRule {
				return false
			}
			if hasBSSIDRule && ptBSSID != strings.ToLower(pl.BSSID) {
				return false
			}
			if hasSSIDRule && pt.SSID != pl.SSID {
				return false
			}
			return true
		}

		switch pl.MatchMode {
		case "bssid_only":
			if hasBSSIDRule && ptBSSID == strings.ToLower(pl.BSSID) {
				return pl
			}
		case "radius_only":
			if HaversineMeters(pt.Lat, pt.Lon, pl.Lat, pl.Lon) <= pl.RadiusM {
				return pl
			}
		default: // "wifi_and_radius"
			if wifiMatches() && HaversineMeters(pt.Lat, pt.Lon, pl.Lat, pl.Lon) <= pl.RadiusM {
				return pl
			}
		}
	}
	return nil
}

func pointToTimelineItem(pt db.Point, pl *db.Place) TimelineItem {
	var pid *int64
	var pName, pColor string
	if pl != nil {
		idCopy := pl.ID
		pid = &idCopy
		pName = pl.Name
		pColor = pl.Color
	}
	return TimelineItem{
		Kind:       "point",
		StartTst:   pt.Tst,
		EndTst:     pt.Tst,
		Lat:        pt.Lat,
		Lon:        pt.Lon,
		PointCount: 1,
		PointID:    pt.ID,
		PlaceID:    pid,
		PlaceName:  pName,
		PlaceColor: pColor,
		Acc:        pt.Acc,
		Alt:        pt.Alt,
		Vel:        pt.Vel,
		Batt:       pt.Batt,
		BS:         pt.BS,
		Conn:       pt.Conn,
		SSID:       pt.SSID,
		BSSID:      pt.BSSID,
		ClientIP:   pt.ClientIP,
		DeviceName: pt.DeviceName,
		TID:        pt.TID,
		Source:     pt.Source,
	}
}

func buildAutoStayItem(cluster []db.Point, centLat, centLon float64) TimelineItem {
	first := cluster[0]
	last := cluster[len(cluster)-1]

	ssidCounts := map[string]int{}
	ssidLast := map[string]int{}
	bssidCounts := map[string]int{}
	bssidLast := map[string]int{}
	ipCounts := map[string]int{}
	ipLast := map[string]int{}
	var minB, maxB, lastB, lastBS *int
	var lastAlt *float64

	for idx, pt := range cluster {
		if pt.SSID != "" {
			ssidCounts[pt.SSID]++
			ssidLast[pt.SSID] = idx
		}
		if pt.BSSID != "" {
			bssidCounts[pt.BSSID]++
			bssidLast[pt.BSSID] = idx
		}
		if pt.ClientIP != "" {
			ipCounts[pt.ClientIP]++
			ipLast[pt.ClientIP] = idx
		}
		if pt.Alt != nil {
			v := *pt.Alt
			lastAlt = &v
		}
		if pt.Batt != nil {
			b := *pt.Batt
			lastB = &b
			if minB == nil || b < *minB {
				mb := b
				minB = &mb
			}
			if maxB == nil || b > *maxB {
				xb := b
				maxB = &xb
			}
		}
		if pt.BS != nil {
			bsv := *pt.BS
			lastBS = &bsv
		}
	}

	ssids := rankByFrequency(ssidCounts, ssidLast)
	bssids := rankByFrequency(bssidCounts, bssidLast)
	ips := rankByFrequency(ipCounts, ipLast)

	var topSSID, topBSSID, topIP string
	if len(ssids) > 0 {
		topSSID = ssids[0]
	}
	if len(bssids) > 0 {
		topBSSID = bssids[0]
	}
	if len(ips) > 0 {
		topIP = ips[0]
	}

	return TimelineItem{
		Kind:        "stay",
		IsAutoStay:  true,
		StartTst:    first.Tst,
		EndTst:      last.Tst,
		DurationSec: last.Tst - first.Tst,
		Lat:         centLat,
		Lon:         centLon,
		PointCount:  len(cluster),
		PlaceName:   "방문 장소",
		PlaceColor:  "#475569",
		Alt:         lastAlt,
		Batt:        lastB,
		BS:          lastBS,
		MinBatt:     minB,
		MaxBatt:     maxB,
		Conn:        last.Conn,
		SSID:        topSSID,
		BSSID:       topBSSID,
		SSIDs:       ssids,
		BSSIDs:      bssids,
		ClientIP:    topIP,
		ClientIPs:   ips,
		DeviceName:  last.DeviceName,
		TID:         last.TID,
		Source:      last.Source,
	}
}

func BuildTimeline(points []db.Point, places []db.Place, opts TimelineOptions) TimelineResponse {
	if opts.AutoStayRadiusM <= 0 {
		opts.AutoStayRadiusM = 50 // tuned for indoor building GPS drift (~15-45m)
	}
	if opts.AutoStayMinSec <= 0 {
		opts.AutoStayMinSec = 300 // 5 minutes
	}
	if opts.AutoStayMinPoints <= 0 {
		opts.AutoStayMinPoints = 3
	}

	resp := TimelineResponse{
		RawCount: len(points),
		Items:    make([]TimelineItem, 0, min(len(points), 4096)),
		Route:    make([]RouteCoord, 0, min(len(points), 4096)),
	}
	if opts.IncludeRawPts {
		resp.RawPoints = points
	}

	wifiMap := map[string]*WifiHit{}
	wifiOrder := []string{}

	// First pass: match places and apply accuracy noise filter.
	// Points matched to a Place Anchor are preserved even with poor indoor GPS accuracy!
	type annotated struct {
		pt    db.Point
		place *db.Place
	}
	kept := make([]annotated, 0, len(points))

	for _, pt := range points {
		pl := MatchPlace(pt, places)

		if pt.SSID != "" || pt.BSSID != "" {
			k := pt.SSID + "|" + pt.BSSID
			h, ok := wifiMap[k]
			if !ok {
				h = &WifiHit{
					WifiID:    pt.WifiID,
					SSID:      pt.SSID,
					BSSID:     pt.BSSID,
					FirstTst:  pt.Tst,
					LastTst:   pt.Tst,
					SampleLat: pt.Lat,
					SampleLon: pt.Lon,
				}
				if pl != nil {
					h.PlaceName = pl.Name
				}
				wifiMap[k] = h
				wifiOrder = append(wifiOrder, k)
			}
			if h.WifiID == nil && pt.WifiID != nil {
				h.WifiID = pt.WifiID
			}
			h.Count++
			if pt.Tst >= h.LastTst {
				h.LastTst = pt.Tst
				h.SampleLat = pt.Lat
				h.SampleLon = pt.Lon
			}
			if pl != nil && h.PlaceName == "" {
				h.PlaceName = pl.Name
			}
		}

		if pl == nil && opts.MaxAccMeters > 0 && pt.Acc != nil && *pt.Acc > opts.MaxAccMeters {
			resp.FilteredNoise++
			continue
		}
		kept = append(kept, annotated{pt: pt, place: pl})
	}

	resp.WifiSummary = make([]WifiHit, 0, len(wifiOrder))
	for _, k := range wifiOrder {
		resp.WifiSummary = append(resp.WifiSummary, *wifiMap[k])
	}

	// Pass 1.5: Optional GPS Spike Smoothing (never modifies stored DB points; view-layer only).
	if opts.SmoothSpikes && len(kept) >= 3 {
		// 1.5A) Bridge brief indoor GPS bounce excursions out of and back into the same registered Place.
		for i := 1; i < len(kept)-1; {
			if kept[i].place != nil || kept[i-1].place == nil {
				i++
				continue
			}
			pl := kept[i-1].place
			j := i
			for j < len(kept) && kept[j].place == nil {
				j++
			}
			if j < len(kept) && kept[j].place != nil && kept[j].place.ID == pl.ID {
				runLen := j - i
				dt := kept[j].pt.Tst - kept[i-1].pt.Tst
				if runLen <= 10 && dt <= 600 {
					allPlausibleBounce := true
					highAccStreak := 0
					var highAccStart int64
					realOuting := false
					for k := i; k < j; k++ {
						s := kept[k].pt
						dist := HaversineMeters(pl.Lat, pl.Lon, s.Lat, s.Lon)
						maxDist := math.Max(pl.RadiusM*3.0, 260)
						if s.Acc != nil && *s.Acc >= 50 {
							maxDist = math.Max(pl.RadiusM*5.0, 500)
						}
						if dist > maxDist {
							allPlausibleBounce = false
							break
						}
						if s.Acc != nil && *s.Acc <= 18 && dist > pl.RadiusM+40 {
							if highAccStreak == 0 {
								highAccStart = s.Tst
							}
							highAccStreak++
							if highAccStreak >= 3 && s.Tst-highAccStart >= 90 {
								realOuting = true
								break
							}
						} else {
							highAccStreak = 0
						}
					}
					if allPlausibleBounce && !realOuting {
						for k := i; k < j; k++ {
							kept[k].place = pl
						}
						resp.SmoothedSpikes += runLen
					}
				}
			}
			i = j + 1
		}

		// 1.5B) Filter 1- or 2-point movement V-spikes and impossible teleport jumps.
		cleaned := make([]annotated, 0, len(kept))
		cleaned = append(cleaned, kept[0])
		for i := 1; i < len(kept); {
			if kept[i].place != nil || i == len(kept)-1 {
				cleaned = append(cleaned, kept[i])
				i++
				continue
			}
			prev := cleaned[len(cleaned)-1]
			dropped := false
			for spikeLen := 1; spikeLen <= 2 && i+spikeLen < len(kept); spikeLen++ {
				allUnmatched := true
				poorAcc := true
				for k := i; k < i+spikeLen; k++ {
					if kept[k].place != nil {
						allUnmatched = false
						break
					}
					if kept[k].pt.Acc == nil || *kept[k].pt.Acc < 35 {
						poorAcc = false
					}
				}
				if !allUnmatched {
					continue
				}
				next := kept[i+spikeLen]
				span := next.pt.Tst - prev.pt.Tst
				if span <= 0 || span > 150 {
					continue
				}
				first := kept[i].pt
				last := kept[i+spikeLen-1].pt
				dAC := HaversineMeters(prev.pt.Lat, prev.pt.Lon, next.pt.Lat, next.pt.Lon)
				dIn := HaversineMeters(prev.pt.Lat, prev.pt.Lon, first.Lat, first.Lon)
				dOut := HaversineMeters(last.Lat, last.Lon, next.pt.Lat, next.pt.Lon)
				dtIn := first.Tst - prev.pt.Tst
				if dtIn < 1 {
					dtIn = 1
				}
				dtOut := next.pt.Tst - last.Tst
				if dtOut < 1 {
					dtOut = 1
				}

				isTeleport := dIn >= 120 && dOut >= 120 &&
					(dIn/float64(dtIn) > 55) && (dOut/float64(dtOut) > 55)
				isVSpike := dIn >= 35 && dOut >= 35 &&
					dAC <= 0.35*(dIn+dOut) &&
					(poorAcc || span <= 60 || (dAC <= 25 && dIn >= 45))

				if isTeleport || isVSpike {
					resp.SmoothedSpikes += spikeLen
					resp.FilteredNoise += spikeLen
					i += spikeLen
					dropped = true
					break
				}
			}
			if !dropped {
				cleaned = append(cleaned, kept[i])
				i++
			}
		}
		kept = cleaned
	}

	// Second pass: collapse registered Place stays AND detect unregistered stationary visits (AutoStay).
	var activeStay *TimelineItem
	var activeSSIDCounts map[string]int
	var activeSSIDLast map[string]int
	var activeBSSIDCounts map[string]int
	var activeBSSIDLast map[string]int
	var activeIPCounts map[string]int
	var activeIPLast map[string]int
	activeSeq := 0

	// Pending run of unmatched points for AutoStay clustering
	var unmatchedRun []db.Point

	flushUnmatched := func() {
		if len(unmatchedRun) == 0 {
			return
		}
		if !opts.CollapsePlaces || !opts.AutoStay {
			for _, pt := range unmatchedRun {
				resp.Items = append(resp.Items, pointToTimelineItem(pt, nil))
				resp.Route = append(resp.Route, RouteCoord{
					Lat:  pt.Lat,
					Lon:  pt.Lon,
					Tst:  pt.Tst,
					SSID: pt.SSID,
				})
			}
			unmatchedRun = unmatchedRun[:0]
			return
		}

		// Accuracy-weighted centroid clustering with 1-point GPS glitch tolerance
		const maxAutoGapSec = 2 * 3600 // break auto-stay across >2h telemetry blackouts
		i := 0
		n := len(unmatchedRun)
		for i < n {
			p0 := unmatchedRun[i]
			w0 := pointWeight(p0)
			wSum := w0
			latSum := p0.Lat * w0
			lonSum := p0.Lon * w0
			cluster := []db.Point{p0}
			anchorBSSID := strings.ToLower(p0.BSSID)
			j := i + 1

			for j < n {
				pj := unmatchedRun[j]
				prev := cluster[len(cluster)-1]
				if pj.Tst-prev.Tst > maxAutoGapSec {
					break
				}
				cLat := latSum / wSum
				cLon := lonSum / wSum
				dist := HaversineMeters(cLat, cLon, pj.Lat, pj.Lon)

				sameWifi := anchorBSSID != "" && strings.ToLower(pj.BSSID) == anchorBSSID
				inCluster := dist <= opts.AutoStayRadiusM || (sameWifi && dist <= opts.AutoStayRadiusM*2.2)

				if !inCluster && j+1 < n {
					// 1-point indoor GPS bounce lookahead: if the very next point returns within radius quickly, ignore single spike
					pNext := unmatchedRun[j+1]
					if pNext.Tst-prev.Tst <= 90 && HaversineMeters(cLat, cLon, pNext.Lat, pNext.Lon) <= opts.AutoStayRadiusM {
						cluster = append(cluster, pj)
						j++
						continue
					}
				}
				if !inCluster {
					break
				}

				wj := pointWeight(pj)
				wSum += wj
				latSum += pj.Lat * wj
				lonSum += pj.Lon * wj
				if anchorBSSID == "" && pj.BSSID != "" {
					anchorBSSID = strings.ToLower(pj.BSSID)
				}
				cluster = append(cluster, pj)
				j++
			}

			dur := cluster[len(cluster)-1].Tst - cluster[0].Tst
			if len(cluster) >= opts.AutoStayMinPoints && dur >= opts.AutoStayMinSec {
				stay := buildAutoStayItem(cluster, latSum/wSum, lonSum/wSum)
				resp.Items = append(resp.Items, stay)
				resp.Route = append(resp.Route, RouteCoord{
					Lat:     stay.Lat,
					Lon:     stay.Lon,
					Tst:     stay.StartTst,
					IsPlace: true,
					SSID:    stay.SSID,
				})
				resp.CollapsedCount += len(cluster) - 1
				resp.AutoStayCount++
				i = j
			} else {
				// Not a stationary visit: emit the first point as a movement point and advance by 1
				// so a real visit starting right at i+1 is never missed!
				resp.Items = append(resp.Items, pointToTimelineItem(p0, nil))
				resp.Route = append(resp.Route, RouteCoord{
					Lat:  p0.Lat,
					Lon:  p0.Lon,
					Tst:  p0.Tst,
					SSID: p0.SSID,
				})
				i++
			}
		}
		unmatchedRun = unmatchedRun[:0]
	}

	flushStay := func() {
		if activeStay == nil {
			return
		}
		activeStay.DurationSec = activeStay.EndTst - activeStay.StartTst
		if ssids := rankByFrequency(activeSSIDCounts, activeSSIDLast); len(ssids) > 0 {
			activeStay.SSIDs = ssids
			activeStay.SSID = ssids[0]
		}
		if bssids := rankByFrequency(activeBSSIDCounts, activeBSSIDLast); len(bssids) > 0 {
			activeStay.BSSIDs = bssids
			activeStay.BSSID = bssids[0]
		}
		if ips := rankByFrequency(activeIPCounts, activeIPLast); len(ips) > 0 {
			activeStay.ClientIPs = ips
			activeStay.ClientIP = ips[0]
		}
		resp.Items = append(resp.Items, *activeStay)
		resp.Route = append(resp.Route, RouteCoord{
			Lat:     activeStay.Lat,
			Lon:     activeStay.Lon,
			Tst:     activeStay.StartTst,
			IsPlace: true,
			PlaceID: activeStay.PlaceID,
			SSID:    activeStay.SSID,
		})
		activeStay = nil
		activeSSIDCounts = nil
		activeSSIDLast = nil
		activeBSSIDCounts = nil
		activeBSSIDLast = nil
		activeIPCounts = nil
		activeIPLast = nil
	}

	for _, a := range kept {
		pt := a.pt
		pl := a.place

		if opts.CollapsePlaces && pl != nil {
			flushUnmatched()
			if activeStay != nil && activeStay.PlaceID != nil && *activeStay.PlaceID == pl.ID {
				activeStay.EndTst = pt.Tst
				activeStay.PointCount++
				resp.CollapsedCount++
				activeSeq++
				if pt.SSID != "" {
					activeSSIDCounts[pt.SSID]++
					activeSSIDLast[pt.SSID] = activeSeq
				}
				if pt.BSSID != "" {
					activeBSSIDCounts[pt.BSSID]++
					activeBSSIDLast[pt.BSSID] = activeSeq
				}
				if pt.ClientIP != "" {
					activeIPCounts[pt.ClientIP]++
					activeIPLast[pt.ClientIP] = activeSeq
				}
				if pt.Alt != nil {
					altVal := *pt.Alt
					activeStay.Alt = &altVal
				}
				if pt.Batt != nil {
					b := *pt.Batt
					activeStay.Batt = &b
					if activeStay.MinBatt == nil || b < *activeStay.MinBatt {
						mb := b
						activeStay.MinBatt = &mb
					}
					if activeStay.MaxBatt == nil || b > *activeStay.MaxBatt {
						xb := b
						activeStay.MaxBatt = &xb
					}
				}
				if pt.BS != nil {
					bsv := *pt.BS
					activeStay.BS = &bsv
				}
				continue
			}

			flushStay()
			pid := pl.ID
			activeSeq = 1
			activeSSIDCounts = map[string]int{}
			activeSSIDLast = map[string]int{}
			activeBSSIDCounts = map[string]int{}
			activeBSSIDLast = map[string]int{}
			activeIPCounts = map[string]int{}
			activeIPLast = map[string]int{}
			if pt.SSID != "" {
				activeSSIDCounts[pt.SSID] = 1
				activeSSIDLast[pt.SSID] = activeSeq
			}
			if pt.BSSID != "" {
				activeBSSIDCounts[pt.BSSID] = 1
				activeBSSIDLast[pt.BSSID] = activeSeq
			}
			if pt.ClientIP != "" {
				activeIPCounts[pt.ClientIP] = 1
				activeIPLast[pt.ClientIP] = activeSeq
			}
			var minB, maxB, curB *int
			if pt.Batt != nil {
				v1, v2, v3 := *pt.Batt, *pt.Batt, *pt.Batt
				minB, maxB, curB = &v1, &v2, &v3
			}
			activeStay = &TimelineItem{
				Kind:       "stay",
				StartTst:   pt.Tst,
				EndTst:     pt.Tst,
				Lat:        pl.Lat,
				Lon:        pl.Lon,
				PointCount: 1,
				PlaceID:    &pid,
				PlaceName:  pl.Name,
				PlaceColor: pl.Color,
				Alt:        pt.Alt,
				Batt:       curB,
				BS:         pt.BS,
				MinBatt:    minB,
				MaxBatt:    maxB,
				Conn:       pt.Conn,
				SSID:       pt.SSID,
				BSSID:      pt.BSSID,
				ClientIP:   pt.ClientIP,
				DeviceName: pt.DeviceName,
				TID:        pt.TID,
				Source:     pt.Source,
			}
			continue
		}

		flushStay()

		if pl == nil && opts.CollapsePlaces && opts.AutoStay {
			unmatchedRun = append(unmatchedRun, pt)
			continue
		}

		flushUnmatched()
		resp.Items = append(resp.Items, pointToTimelineItem(pt, pl))
		var pid *int64
		if pl != nil {
			idCopy := pl.ID
			pid = &idCopy
		}
		resp.Route = append(resp.Route, RouteCoord{
			Lat:     pt.Lat,
			Lon:     pt.Lon,
			Tst:     pt.Tst,
			IsPlace: pl != nil,
			PlaceID: pid,
			SSID:    pt.SSID,
		})
	}
	flushStay()
	flushUnmatched()

	// Calculate total distance along the clean route.
	for i := 1; i < len(resp.Route); i++ {
		d := HaversineMeters(resp.Route[i-1].Lat, resp.Route[i-1].Lon, resp.Route[i].Lat, resp.Route[i].Lon)
		if d < 500000 { // guard against impossible telemetry glitches
			resp.TotalDistanceM += d
		}
	}

	return resp
}

func pointWeight(pt db.Point) float64 {
	if pt.Acc == nil || *pt.Acc <= 10 {
		return 1.0
	}
	return 10.0 / *pt.Acc
}
