package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type CountryStat struct {
	Name   string `json:"name"`
	Days   int    `json:"days"`
	Points int64  `json:"points"`
}

type CityStat struct {
	City    string `json:"city"`
	Country string `json:"country"`
	Days    int    `json:"days"`
	Points  int64  `json:"points"`
}

type MonthStat struct {
	YM         string        `json:"ym"`
	Year       int           `json:"year"`
	Month      int           `json:"month"`
	PointCount int64         `json:"point_count"`
	ActiveDays int           `json:"active_days"`
	DistanceM  float64       `json:"distance_m"`
	Countries  []CountryStat `json:"countries"`
	Cities     []CityStat    `json:"cities"`
	UpdatedAt  int64         `json:"updated_at"`
}

type YearStat struct {
	Year       int           `json:"year"`
	PointCount int64         `json:"point_count"`
	ActiveDays int           `json:"active_days"`
	DistanceM  float64       `json:"distance_m"`
	Countries  []CountryStat `json:"countries"`
	Cities     []CityStat    `json:"cities"`
	Months     []MonthStat   `json:"months"`
}

type TravelStatsResponse struct {
	Total     YearStat   `json:"total"`
	Years     []YearStat `json:"years"`
	UpdatedAt int64      `json:"updated_at"`
}

func normalizeCityName(city string) string {
	c := strings.TrimSpace(city)
	for _, suf := range []string{"-si", "-gun", "-eup", "-myeon"} {
		if strings.HasSuffix(c, suf) && len(c) > len(suf)+1 {
			c = strings.TrimSuffix(c, suf)
			break
		}
	}
	return c
}

func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371000.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	rLat1 := lat1 * math.Pi / 180.0
	rLat2 := lat2 * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rLat1)*math.Cos(rLat2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return r * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// RebuildMonthlyStats computes monthly distance, active days, visited countries and cities
// across all points in a single fast sequential scan and caches them in monthly_stats.
func (s *Store) RebuildMonthlyStats(ctx context.Context, tzOffsetSec int64) error {
	type geoVal struct {
		country string
		city    string
	}
	geoMap := make(map[string]geoVal, 90000)
	grows, err := s.DB.QueryContext(ctx, `SELECT grid_key, country, city FROM geocode_cache WHERE country <> '' OR city <> ''`)
	if err == nil {
		for grows.Next() {
			var k, country, city string
			if grows.Scan(&k, &country, &city) == nil {
				geoMap[k] = geoVal{
					country: strings.TrimSpace(country),
					city:    normalizeCityName(city),
				}
			}
		}
		grows.Close()
	}

	type cityKey struct {
		city    string
		country string
	}
	type monthAcc struct {
		year         int
		month        int
		points       int64
		days         map[int]struct{}
		distanceM    float64
		countryDays  map[string]map[int]struct{}
		countryPts   map[string]int64
		cityDays     map[cityKey]map[int]struct{}
		cityPts      map[cityKey]int64
		hasPrev      bool
		prevLat      float64
		prevLon      float64
		prevTst      int64
	}

	accMap := map[string]*monthAcc{}
	getAcc := func(year, month int) *monthAcc {
		ym := fmt.Sprintf("%04d-%02d", year, month)
		a, ok := accMap[ym]
		if !ok {
			a = &monthAcc{
				year:        year,
				month:       month,
				days:        map[int]struct{}{},
				countryDays: map[string]map[int]struct{}{},
				countryPts:  map[string]int64{},
				cityDays:    map[cityKey]map[int]struct{}{},
				cityPts:     map[cityKey]int64{},
			}
			accMap[ym] = a
		}
		return a
	}

	rows, err := s.DB.QueryContext(ctx, `SELECT tst, lat, lon, acc FROM points ORDER BY tst ASC`)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var tst int64
		var lat, lon float64
		var acc sql.NullFloat64
		if err := rows.Scan(&tst, &lat, &lon, &acc); err != nil {
			return err
		}
		if tst <= 0 {
			continue
		}

		localTime := time.Unix(tst+tzOffsetSec, 0).UTC()
		year, month, day := localTime.Year(), int(localTime.Month()), localTime.Day()
		a := getAcc(year, month)
		a.points++
		a.days[day] = struct{}{}

		// Distance calculation: filter noisy GPS (>150m), ignore stationary indoor jitter (<15m),
		// and guard against impossible instant teleports (>350 m/s = ~1260 km/h).
		goodAcc := !acc.Valid || acc.Float64 <= 150
		if goodAcc {
			if a.hasPrev {
				d := haversineM(a.prevLat, a.prevLon, lat, lon)
				dt := float64(tst - a.prevTst)
				if d >= 15 {
					validJump := false
					if dt > 0 && d/dt <= 350 && d <= 15000000 {
						validJump = true
					} else if dt <= 0 && d <= 200 {
						validJump = true
					}
					if validJump {
						a.distanceM += d
						a.prevLat, a.prevLon, a.prevTst = lat, lon, tst
					} else if dt > 300 {
						// Reset anchor after large telemetry glitch gap
						a.prevLat, a.prevLon, a.prevTst = lat, lon, tst
					}
				} else if dt > 60 {
					a.prevTst = tst
				}
			} else {
				a.hasPrev = true
				a.prevLat, a.prevLon, a.prevTst = lat, lon, tst
			}
		}

		if gv, ok := geoMap[GridKey(lat, lon)]; ok {
			if gv.country != "" {
				a.countryPts[gv.country]++
				if a.countryDays[gv.country] == nil {
					a.countryDays[gv.country] = map[int]struct{}{}
				}
				a.countryDays[gv.country][day] = struct{}{}
			}
			if gv.city != "" {
				ck := cityKey{city: gv.city, country: gv.country}
				a.cityPts[ck]++
				if a.cityDays[ck] == nil {
					a.cityDays[ck] = map[int]struct{}{}
				}
				a.cityDays[ck][day] = struct{}{}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	now := time.Now().Unix()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM monthly_stats`); err != nil {
		_ = tx.Rollback()
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO monthly_stats(ym, year, month, point_count, active_days, distance_m, countries_json, cities_json, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()

	for ym, a := range accMap {
		countries := make([]CountryStat, 0, len(a.countryPts))
		for name, pts := range a.countryPts {
			countries = append(countries, CountryStat{
				Name:   name,
				Days:   len(a.countryDays[name]),
				Points: pts,
			})
		}
		sort.Slice(countries, func(i, j int) bool {
			if countries[i].Days != countries[j].Days {
				return countries[i].Days > countries[j].Days
			}
			return countries[i].Points > countries[j].Points
		})

		cities := make([]CityStat, 0, len(a.cityPts))
		for ck, pts := range a.cityPts {
			cities = append(cities, CityStat{
				City:    ck.city,
				Country: ck.country,
				Days:    len(a.cityDays[ck]),
				Points:  pts,
			})
		}
		sort.Slice(cities, func(i, j int) bool {
			if cities[i].Days != cities[j].Days {
				return cities[i].Days > cities[j].Days
			}
			return cities[i].Points > cities[j].Points
		})

		cJSON, _ := json.Marshal(countries)
		ciJSON, _ := json.Marshal(cities)
		if _, err := stmt.ExecContext(ctx, ym, a.year, a.month, a.points, len(a.days), a.distanceM, string(cJSON), string(ciJSON), now); err != nil {
			_ = tx.Rollback()
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) GetTravelStats(ctx context.Context, tzOffsetSec int64, forceRebuild bool) (*TravelStatsResponse, error) {
	if forceRebuild {
		if err := s.RebuildMonthlyStats(ctx, tzOffsetSec); err != nil {
			return nil, err
		}
	} else {
		var cnt int
		_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM monthly_stats`).Scan(&cnt)
		if cnt == 0 {
			var pts int64
			_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM points`).Scan(&pts)
			if pts > 0 {
				if err := s.RebuildMonthlyStats(ctx, tzOffsetSec); err != nil {
					return nil, err
				}
			}
		}
	}

	rows, err := s.DB.QueryContext(ctx, `
		SELECT ym, year, month, point_count, active_days, distance_m, countries_json, cities_json, updated_at
		FROM monthly_stats
		ORDER BY year DESC, month DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var months []MonthStat
	var maxUpdated int64
	for rows.Next() {
		var m MonthStat
		var cRaw, ciRaw string
		if err := rows.Scan(&m.YM, &m.Year, &m.Month, &m.PointCount, &m.ActiveDays, &m.DistanceM, &cRaw, &ciRaw, &m.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(cRaw), &m.Countries)
		_ = json.Unmarshal([]byte(ciRaw), &m.Cities)
		if m.Countries == nil {
			m.Countries = []CountryStat{}
		}
		if m.Cities == nil {
			m.Cities = []CityStat{}
		}
		if m.UpdatedAt > maxUpdated {
			maxUpdated = m.UpdatedAt
		}
		months = append(months, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Roll up into yearly stats and overall total
	yearOrder := []int{}
	yearMonths := map[int][]MonthStat{}
	for _, m := range months {
		if _, ok := yearMonths[m.Year]; !ok {
			yearOrder = append(yearOrder, m.Year)
		}
		yearMonths[m.Year] = append(yearMonths[m.Year], m)
	}

	rollup := func(year int, ms []MonthStat) YearStat {
		ys := YearStat{
			Year:   year,
			Months: ms,
		}
		cMap := map[string]*CountryStat{}
		ciMap := map[string]*CityStat{}
		for _, m := range ms {
			ys.PointCount += m.PointCount
			ys.ActiveDays += m.ActiveDays
			ys.DistanceM += m.DistanceM
			for _, c := range m.Countries {
				if e, ok := cMap[c.Name]; ok {
					e.Days += c.Days
					e.Points += c.Points
				} else {
					cp := c
					cMap[c.Name] = &cp
				}
			}
			for _, ci := range m.Cities {
				k := ci.Country + "|" + ci.City
				if e, ok := ciMap[k]; ok {
					e.Days += ci.Days
					e.Points += ci.Points
				} else {
					cp := ci
					ciMap[k] = &cp
				}
			}
		}
		for _, v := range cMap {
			ys.Countries = append(ys.Countries, *v)
		}
		sort.Slice(ys.Countries, func(i, j int) bool {
			if ys.Countries[i].Days != ys.Countries[j].Days {
				return ys.Countries[i].Days > ys.Countries[j].Days
			}
			return ys.Countries[i].Points > ys.Countries[j].Points
		})
		for _, v := range ciMap {
			ys.Cities = append(ys.Cities, *v)
		}
		sort.Slice(ys.Cities, func(i, j int) bool {
			if ys.Cities[i].Days != ys.Cities[j].Days {
				return ys.Cities[i].Days > ys.Cities[j].Days
			}
			return ys.Cities[i].Points > ys.Cities[j].Points
		})
		if ys.Countries == nil {
			ys.Countries = []CountryStat{}
		}
		if ys.Cities == nil {
			ys.Cities = []CityStat{}
		}
		return ys
	}

	years := make([]YearStat, 0, len(yearOrder))
	for _, y := range yearOrder {
		years = append(years, rollup(y, yearMonths[y]))
	}

	total := rollup(0, months)
	total.Months = nil

	return &TravelStatsResponse{
		Total:     total,
		Years:     years,
		UpdatedAt: maxUpdated,
	}, nil
}
