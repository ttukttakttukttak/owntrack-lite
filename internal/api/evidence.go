package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"owntrack-lite/internal/db"
	"owntrack-lite/internal/engine"
	"owntrack-lite/internal/proof"
)

type deterministicJSONBundle struct {
	Timezone      string       `json:"timezone"`
	FromUnix      int64        `json:"from_unix"`
	ToUnix        int64        `json:"to_unix"`
	FromLocal     string       `json:"from_local"`
	ToLocal       string       `json:"to_local"`
	PointCount    int          `json:"point_count"`
	PointsSHA256  string       `json:"points_sha256"`
	PlacesApplied []db.Place   `json:"places_applied"`
	Points        []db.Point   `json:"points"`
}

func (s *Server) lookupPointAddresses(ctx context.Context, pts []db.Point) map[string]string {
	keySet := make(map[string]struct{}, min(len(pts), 4096))
	keys := make([]string, 0, min(len(pts), 4096))
	for _, pt := range pts {
		k := db.GridKey(pt.Lat, pt.Lon)
		if _, ok := keySet[k]; !ok {
			keySet[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	return s.Store.LookupAddresses(ctx, keys)
}

func buildDeterministicJSON(pts []db.Point, places []db.Place, from, to int64, loc *time.Location, tzName string) ([]byte, string, error) {
	_, pointsHash, err := proof.CanonicalPointsJSON(pts)
	if err != nil {
		return nil, "", err
	}
	bundle := deterministicJSONBundle{
		Timezone:      tzName,
		FromUnix:      from,
		ToUnix:        to,
		FromLocal:     time.Unix(from, 0).In(loc).Format(time.RFC3339),
		ToLocal:       time.Unix(to, 0).In(loc).Format(time.RFC3339),
		PointCount:    len(pts),
		PointsSHA256:  pointsHash,
		PlacesApplied: places,
		Points:        pts,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(bundle); err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:]), nil
}

func buildDeterministicCSV(pts []db.Point, places []db.Place, addrMap map[string]string, loc *time.Location, tzName string) ([]byte, string) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel
	cw := csv.NewWriter(&buf)
	_ = cw.Write([]string{
		"point_id", "local_time(" + tzName + ")", "utc_time", "unix_tst", "server_received_utc",
		"device_name", "device_tid", "lat", "lon", "accuracy_m", "altitude_m", "velocity",
		"battery_pct", "connection", "wifi_ssid", "wifi_bssid", "client_ip", "matched_place", "address", "source",
	})

	fmtFloat := func(f *float64) string {
		if f == nil {
			return ""
		}
		return strconv.FormatFloat(*f, 'f', 2, 64)
	}
	fmtInt := func(i *int) string {
		if i == nil {
			return ""
		}
		return strconv.Itoa(*i)
	}

	for _, pt := range pts {
		t := time.Unix(pt.Tst, 0)
		recvUTC := ""
		if pt.ReceivedAt > 0 {
			recvUTC = time.Unix(pt.ReceivedAt, 0).UTC().Format(time.RFC3339)
		}
		placeName := ""
		if pl := engine.MatchPlace(pt, places); pl != nil {
			placeName = pl.Name
		}
		conn := pt.Conn
		switch conn {
		case "w", "1":
			conn = "wifi"
		case "m", "0":
			conn = "mobile"
		case "o", "2":
			conn = "offline"
		}
		_ = cw.Write([]string{
			strconv.FormatInt(pt.ID, 10),
			t.In(loc).Format("2006-01-02 15:04:05"),
			t.UTC().Format(time.RFC3339),
			strconv.FormatInt(pt.Tst, 10),
			recvUTC,
			sanitizeCSVCell(pt.DeviceName),
			sanitizeCSVCell(pt.TID),
			strconv.FormatFloat(pt.Lat, 'f', 6, 64),
			strconv.FormatFloat(pt.Lon, 'f', 6, 64),
			fmtFloat(pt.Acc),
			fmtFloat(pt.Alt),
			fmtFloat(pt.Vel),
			fmtInt(pt.Batt),
			conn,
			sanitizeCSVCell(pt.SSID),
			sanitizeCSVCell(pt.BSSID),
			sanitizeCSVCell(pt.ClientIP),
			sanitizeCSVCell(placeName),
			sanitizeCSVCell(addrMap[db.GridKey(pt.Lat, pt.Lon)]),
			sanitizeCSVCell(pt.Source),
		})
	}
	cw.Flush()
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func (s *Server) listDayStatusesInRange(ctx context.Context, from, to int64, loc *time.Location) []proof.DayProofStatus {
	startDay := time.Unix(from, 0).In(loc)
	endDay := time.Unix(to, 0).In(loc)
	todayStr := time.Now().In(loc).Format("2006-01-02")

	fromDayStr := startDay.Format("2006-01-02")
	toDayStr := endDay.Format("2006-01-02")

	sealedList, _ := s.Store.ListDailyProofsInRange(ctx, fromDayStr, toDayStr)
	sealedMap := make(map[string]db.DailyProof, len(sealedList))
	for _, p := range sealedList {
		sealedMap[p.Day] = p
	}

	cur := time.Date(startDay.Year(), startDay.Month(), startDay.Day(), 0, 0, 0, 0, loc)
	end := time.Date(endDay.Year(), endDay.Month(), endDay.Day(), 0, 0, 0, 0, loc)
	out := make([]proof.DayProofStatus, 0, 8)

	// Cap per-day live verification to 62 days to keep summary snappy
	for i := 0; !cur.After(end) && i < 62; i++ {
		dStr := cur.Format("2006-01-02")
		if p, ok := sealedMap[dStr]; ok {
			st := proof.VerifyDayProof(ctx, s.Store, &p)
			st.CanSeal = false
			out = append(out, st)
		} else {
			out = append(out, proof.DayProofStatus{
				Day:     dStr,
				Sealed:  false,
				Status:  "unsealed",
				CanSeal: dStr < todayStr, // only completed past days should be permanently sealed
			})
		}
		cur = cur.AddDate(0, 0, 1)
	}
	return out
}

func (s *Server) handleEvidenceSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now()
	from := queryInt64(r, "from", now.Add(-24*time.Hour).Unix())
	to := queryInt64(r, "to", now.Unix())
	deviceID := queryInt64(r, "device_id", 0)
	wifiID := queryInt64(r, "wifi_id", 0)
	loc, tzName := proof.LoadLocation(strings.TrimSpace(r.URL.Query().Get("tz")))

	pts, err := s.Store.QueryPoints(r.Context(), from, to, deviceID, wifiID, 500000)
	if err != nil {
		internalError(w, "evidence summary points", err)
		return
	}
	places, err := s.Store.ListPlaces(r.Context())
	if err != nil {
		internalError(w, "evidence summary places", err)
		return
	}

	addrMap := s.lookupPointAddresses(r.Context(), pts)
	_, csvHash := buildDeterministicCSV(pts, places, addrMap, loc, tzName)
	_, jsonHash, err := buildDeterministicJSON(pts, places, from, to, loc, tzName)
	if err != nil {
		internalError(w, "evidence summary json", err)
		return
	}
	_, canonHash, _ := proof.CanonicalPointsJSON(pts)

	days := s.listDayStatusesInRange(r.Context(), from, to, loc)

	writeJSON(w, http.StatusOK, map[string]any{
		"point_count":           len(pts),
		"raw_csv_sha256":        csvHash,
		"raw_json_sha256":       jsonHash,
		"canonical_pts_sha256":  canonHash,
		"daily_proofs":          days,
		"auto_tsa_enabled":      !s.Cfg.DisableAutoTSA,
	})
}

func (s *Server) handleEvidenceBundle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now()
	from := queryInt64(r, "from", now.Add(-24*time.Hour).Unix())
	to := queryInt64(r, "to", now.Unix())
	deviceID := queryInt64(r, "device_id", 0)
	wifiID := queryInt64(r, "wifi_id", 0)
	loc, tzName := proof.LoadLocation(strings.TrimSpace(r.URL.Query().Get("tz")))

	pts, err := s.Store.QueryPoints(r.Context(), from, to, deviceID, wifiID, 500000)
	if err != nil {
		internalError(w, "evidence bundle points", err)
		return
	}
	places, err := s.Store.ListPlaces(r.Context())
	if err != nil {
		internalError(w, "evidence bundle places", err)
		return
	}

	addrMap := s.lookupPointAddresses(r.Context(), pts)
	csvBytes, csvHash := buildDeterministicCSV(pts, places, addrMap, loc, tzName)
	jsonBytes, jsonHash, err := buildDeterministicJSON(pts, places, from, to, loc, tzName)
	if err != nil {
		internalError(w, "evidence bundle json", err)
		return
	}

	// Build timeline for standalone zero-install MAP_VIEWER.html
	tl := engine.BuildTimeline(pts, places, engine.TimelineOptions{
		MaxAccMeters:   s.Cfg.DefaultMaxAcc,
		CollapsePlaces: true,
		AutoStay:       true,
		SmoothSpikes:   true,
	})
	for i := range tl.Items {
		if label, ok := addrMap[db.GridKey(tl.Items[i].Lat, tl.Items[i].Lon)]; ok {
			tl.Items[i].Address = label
			if tl.Items[i].IsAutoStay {
				tl.Items[i].PlaceName = shortAutoPlaceName(label)
			}
		}
	}
	mapHTMLBytes := []byte(buildEvidenceMapHTML(tl, places, from, to, loc, tzName, csvHash, jsonHash))
	mapHTMLSum := sha256.Sum256(mapHTMLBytes)
	mapHTMLHash := hex.EncodeToString(mapHTMLSum[:])

	fromStr := time.Unix(from, 0).In(loc).Format("20060102_1504")
	toStr := time.Unix(to, 0).In(loc).Format("20060102_1504")

	// Collect any previously auto-sealed daily RFC 3161 proofs within the queried date range.
	fromDayStr := time.Unix(from, 0).In(loc).Format("2006-01-02")
	toDayStr := time.Unix(to, 0).In(loc).Format("2006-01-02")
	dailySeals, _ := s.Store.ListDailyProofsInRange(r.Context(), fromDayStr, toDayStr)

	type zipEntry struct {
		name string
		data []byte
		hash string
	}
	entries := []zipEntry{
		{name: "raw_points.csv", data: csvBytes, hash: csvHash},
		{name: "raw_points.json", data: jsonBytes, hash: jsonHash},
		{name: "MAP_VIEWER.html", data: mapHTMLBytes, hash: mapHTMLHash},
	}

	for _, dp := range dailySeals {
		dayPts, err := s.Store.QueryPoints(r.Context(), dp.FromTst, dp.ToTst, 0, 0, 500000)
		if err != nil {
			continue
		}
		canonBytes, canonHash, err := proof.CanonicalPointsJSON(dayPts)
		if err != nil {
			continue
		}
		manifestBytes := []byte(dp.ManifestJSON)
		mSum := sha256.Sum256(manifestBytes)
		entries = append(entries,
			zipEntry{name: fmt.Sprintf("daily_seals/%s_points.json", dp.Day), data: canonBytes, hash: canonHash},
			zipEntry{name: fmt.Sprintf("daily_seals/%s_manifest.json", dp.Day), data: manifestBytes, hash: hex.EncodeToString(mSum[:])},
		)
		if len(dp.TSRBlob) > 0 {
			tSum := sha256.Sum256(dp.TSRBlob)
			entries = append(entries, zipEntry{
				name: fmt.Sprintf("daily_seals/%s.tsr", dp.Day),
				data: dp.TSRBlob,
				hash: hex.EncodeToString(tSum[:]),
			})
		}
	}

	// Build standard SHA256SUMS.txt (verifiable via `sha256sum -c SHA256SUMS.txt` or Windows `certutil -hashfile`)
	var sumsBuf bytes.Buffer
	for _, e := range entries {
		fmt.Fprintf(&sumsBuf, "%s  %s\n", e.hash, e.name)
	}
	sumsBytes := sumsBuf.Bytes()

	// Request a live RFC 3161 TSA timestamp signed directly on SHA256SUMS.txt!
	tsaCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	bundleTSR, bundleTSAURL, tsaErr := proof.RequestTimestamp(tsaCtx, sumsBytes, s.Cfg.TSAURL)
	if tsaErr != nil {
		log.Printf("[evidence] live TSA timestamp skipped: %v", tsaErr)
	}

	generatedAt := time.Now().In(loc)
	verifyGuide := buildVerifyGuide(from, to, generatedAt, loc, tzName, len(pts), csvHash, jsonHash, bundleTSAURL, len(bundleTSR) > 0, dailySeals)
	verifyHTML := buildVerifyHTML(from, to, generatedAt, loc, tzName, len(pts), csvHash, jsonHash, bundleTSAURL, len(bundleTSR) > 0, dailySeals)

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	addFile := func(name string, data []byte) error {
		fh := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: generatedAt,
		}
		fw, err := zw.CreateHeader(fh)
		if err != nil {
			return err
		}
		_, err = fw.Write(data)
		return err
	}

	for _, e := range entries {
		if err := addFile(e.name, e.data); err != nil {
			internalError(w, "zip entry", err)
			return
		}
	}
	_ = addFile("SHA256SUMS.txt", sumsBytes)
	if len(bundleTSR) > 0 {
		_ = addFile("SHA256SUMS.txt.tsr", bundleTSR)
	}
	_ = addFile("VERIFY.txt", []byte(verifyGuide))
	_ = addFile("VERIFY_GUIDE.html", []byte(verifyHTML))
	if err := zw.Close(); err != nil {
		internalError(w, "zip close", err)
		return
	}

	zipSum := sha256.Sum256(zipBuf.Bytes())
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-SHA256", hex.EncodeToString(zipSum[:]))
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="owntrack_evidence_%s_%s.zip"`, fromStr, toStr))
	_, _ = w.Write(zipBuf.Bytes())
}

func buildVerifyGuide(from, to int64, generatedAt time.Time, loc *time.Location, tzName string, pointCount int, csvHash, jsonHash, bundleTSAURL string, hasBundleTSR bool, dailySeals []db.DailyProof) string {
	var b strings.Builder
	b.WriteString("========================================================================\n")
	b.WriteString("OwnTrack Lite 위치·Wi-Fi 디지털 증빙 패키지 검증 안내서 (VERIFY.txt)\n")
	b.WriteString("※ 브라우저로 더 보기 편한 안내서: VERIFY_GUIDE.html 을 더블클릭하세요.\n")
	b.WriteString("※ 별도 설치 없이 이동 경로를 지도로 보기: MAP_VIEWER.html 을 더블클릭하세요.\n")
	b.WriteString("========================================================================\n\n")
	fmt.Fprintf(&b, "조회 기간 (%s): %s ~ %s\n", tzName, time.Unix(from, 0).In(loc).Format("2006-01-02 15:04:05"), time.Unix(to, 0).In(loc).Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "조회 기간 (UTC): %s ~ %s\n", time.Unix(from, 0).UTC().Format("2006-01-02 15:04:05 UTC"), time.Unix(to, 0).UTC().Format("2006-01-02 15:04:05 UTC"))
	fmt.Fprintf(&b, "원본 기록 수: %d건\n", pointCount)
	fmt.Fprintf(&b, "패키지 생성 시각: %s\n\n", generatedAt.Format(time.RFC3339))

	b.WriteString("------------------------------------------------------------------------\n")
	b.WriteString("[1] Windows PowerShell 전체 파일 무결성(SHA-256) 일괄 검증 (추가 설치 불필요)\n")
	b.WriteString("------------------------------------------------------------------------\n")
	b.WriteString("압축을 푼 폴더에서 PowerShell을 열고 아래 명령어를 그대로 복사·실행하세요.\n")
	b.WriteString("모든 파일이 [OK]로 표시되면 패키지 내 파일이 1바이트도 변조되지 않았습니다.\n\n")
	b.WriteString("Get-Content SHA256SUMS.txt | ForEach-Object {\n")
	b.WriteString("  if ($_ -match '^([0-9a-fA-F]{64})\\s+(.+)$') {\n")
	b.WriteString("    $expected = $matches[1].ToLower()\n")
	b.WriteString("    $file = $matches[2].Trim()\n")
	b.WriteString("    $actual = (Get-FileHash $file -Algorithm SHA256).Hash.ToLower()\n")
	b.WriteString("    if ($actual -eq $expected) { Write-Host \"[OK]   $file\" -ForegroundColor Green }\n")
	b.WriteString("    else { Write-Host \"[FAIL] $file\" -ForegroundColor Red }\n")
	b.WriteString("  }\n")
	b.WriteString("}\n\n")
	b.WriteString("* 개별 파일 확인 (Windows CMD / PowerShell 기본 내장 certutil):\n")
	b.WriteString("    certutil -hashfile raw_points.csv SHA256\n")
	b.WriteString("    certutil -hashfile raw_points.json SHA256\n\n")
	fmt.Fprintf(&b, "  - raw_points.csv  기대 해시: %s\n", csvHash)
	fmt.Fprintf(&b, "  - raw_points.json 기대 해시: %s\n\n", jsonHash)
	b.WriteString("* macOS / Linux:\n")
	b.WriteString("    sha256sum -c SHA256SUMS.txt\n\n")

	b.WriteString("------------------------------------------------------------------------\n")
	b.WriteString("[2] 제3자 공인 시점확인 (RFC 3161 TSA 타임스탬프) 검증\n")
	b.WriteString("------------------------------------------------------------------------\n")
	if hasBundleTSR {
		fmt.Fprintf(&b, "패키지 발급 TSA 기관: %s\n", bundleTSAURL)
		b.WriteString("검증 대상: SHA256SUMS.txt (원본 해시 목록) + SHA256SUMS.txt.tsr (공인 서명 영수증)\n\n")
	} else {
		b.WriteString("(패키지 발급 당시 외부 TSA 연결 불가로 SHA256SUMS.txt.tsr 미포함)\n\n")
	}

	b.WriteString("* 방법 A — Windows 기본 내장 certutil로 공인 서명 인증서 확인 (추가 설치 불필요):\n")
	b.WriteString("    certutil -dump SHA256SUMS.txt.tsr | Select-String -Pattern \"DigiCert|Sectigo|FreeTSA|Time|SHA256\" -Context 1,1\n\n")

	b.WriteString("* 방법 B — OpenSSL로 발급 시각·해시 확인 및 암호학적 서명 검증 (Verification: OK):\n")
	b.WriteString("  (Windows에 Git for Windows 또는 OpenSSL이 설치되어 있는 경우)\n\n")
	b.WriteString("    $openssl = if (Get-Command openssl -ErrorAction SilentlyContinue) { \"openssl\" } else { \"C:\\Program Files\\Git\\usr\\bin\\openssl.exe\" }\n")
	b.WriteString("    $ca = \"C:\\Program Files\\Git\\mingw64\\etc\\ssl\\certs\\ca-bundle.crt\"\n")
	b.WriteString("    # (Git이 없는 경우 DigiCert 공식 루트 CA 다운로드: Invoke-WebRequest \"https://cacerts.digicert.com/DigiCertTrustedRootG4.crt.pem\" -OutFile \"DigiCertRoot.pem\"; $ca = \"DigiCertRoot.pem\")\n\n")
	if hasBundleTSR {
		b.WriteString("    # 1) 패키지 타임스탬프 내용(발급 UTC 시각 및 서명된 해시) 확인\n")
		b.WriteString("    & $openssl ts -reply -in SHA256SUMS.txt.tsr -text\n\n")
		b.WriteString("    # 2) 패키지 타임스탬프 전자서명 검증 (결과: Verification: OK)\n")
		b.WriteString("    & $openssl ts -verify -data SHA256SUMS.txt -in SHA256SUMS.txt.tsr -CAfile $ca\n\n")
	}

	if len(dailySeals) > 0 {
		b.WriteString("------------------------------------------------------------------------\n")
		b.WriteString("[3] 일일 사전 봉인 검증 (daily_seals/ — 사후 DB 조작 불가 증명)\n")
		b.WriteString("------------------------------------------------------------------------\n")
		b.WriteString("아래 날짜들은 해당 날짜 종료 이후 외부 공인 TSA에 사전 봉인된 기록입니다.\n")
		b.WriteString("각 날짜의 *_manifest.json에는 *_points.json의 SHA-256과 전일 봉인 해시(해시 체인)가 포함됩니다.\n\n")
		for _, dp := range dailySeals {
			fmt.Fprintf(&b, "  * 날짜: %s (%d건) | 봉인시각: %s | TSA: %s\n",
				dp.Day, dp.PointCount, time.Unix(dp.SealedAt, 0).In(loc).Format(time.RFC3339), dp.TSAURL)
			fmt.Fprintf(&b, "      points.json SHA-256:   %s\n", dp.PointsSHA256)
			fmt.Fprintf(&b, "      manifest.json SHA-256: %s\n", dp.ManifestSHA256)
			if dp.PrevManifestSHA256 != "" {
				fmt.Fprintf(&b, "      prev_manifest_sha256:  %s\n", dp.PrevManifestSHA256)
			}
		}
		b.WriteString("\n  * PowerShell 일일 봉인 서명 검증 명령어:\n")
		for _, dp := range dailySeals {
			fmt.Fprintf(&b, "    & $openssl ts -reply -in daily_seals\\%s.tsr -text\n", dp.Day)
			fmt.Fprintf(&b, "    & $openssl ts -verify -data daily_seals\\%s_manifest.json -in daily_seals\\%s.tsr -CAfile $ca\n", dp.Day, dp.Day)
		}
	}
	return b.String()
}

func buildVerifyHTML(from, to int64, generatedAt time.Time, loc *time.Location, tzName string, pointCount int, csvHash, jsonHash, bundleTSAURL string, hasBundleTSR bool, dailySeals []db.DailyProof) string {
	esc := html.EscapeString
	fromLocal := time.Unix(from, 0).In(loc).Format("2006-01-02 15:04:05")
	toLocal := time.Unix(to, 0).In(loc).Format("2006-01-02 15:04:05")
	fromUTC := time.Unix(from, 0).UTC().Format("2006-01-02 15:04:05 UTC")
	toUTC := time.Unix(to, 0).UTC().Format("2006-01-02 15:04:05 UTC")

	var dailyRows strings.Builder
	var dailyVerifyCmds strings.Builder
	for _, dp := range dailySeals {
		fmt.Fprintf(&dailyRows, `<tr>
          <td class="mono"><strong>%s</strong></td>
          <td>%d건</td>
          <td class="mono">%s</td>
          <td class="mono">%s</td>
          <td class="mono break">%s%s</td>
        </tr>`,
			esc(dp.Day),
			dp.PointCount,
			esc(time.Unix(dp.SealedAt, 0).In(loc).Format("2006-01-02 15:04:05")),
			esc(dp.TSAURL),
			esc(dp.ManifestSHA256),
			func() string {
				if dp.PrevManifestSHA256 == "" {
					return ""
				}
				return fmt.Sprintf(`<div class="muted">이전 체인: %s…</div>`, esc(dp.PrevManifestSHA256[:min(16, len(dp.PrevManifestSHA256))]))
			}(),
		)
		fmt.Fprintf(&dailyVerifyCmds, "&amp; $openssl ts -reply -in daily_seals\\%s.tsr -text\n", esc(dp.Day))
		fmt.Fprintf(&dailyVerifyCmds, "&amp; $openssl ts -verify -data daily_seals\\%s_manifest.json -in daily_seals\\%s.tsr -CAfile $ca\n", esc(dp.Day), esc(dp.Day))
	}

	dailySection := ""
	if len(dailySeals) > 0 {
		dailySection = fmt.Sprintf(`
    <h2>4. 일일 사전 봉인 내역 (daily_seals/ — 사후 DB 조작 불가 증명)</h2>
    <p class="desc">아래 날짜들은 해당 날짜 종료 이후 외부 공인 TSA에 해시 봉인된 기록입니다. 각 날짜의 <code>manifest.json</code>에는 원본 <code>points.json</code>의 SHA-256과 전일 봉인 해시가 체인으로 연결되어 있습니다.</p>
    <table>
      <thead>
        <tr><th>날짜</th><th>기록 수</th><th>봉인 시각 (%s)</th><th>공인 TSA</th><th>Manifest SHA-256 (해시 체인)</th></tr>
      </thead>
      <tbody>%s</tbody>
    </table>
    <pre><code>%s</code></pre>`,
			esc(tzName), dailyRows.String(), dailyVerifyCmds.String())
	}

	bundleVerifyCmd := ""
	if hasBundleTSR {
		bundleVerifyCmd = `# 1) 발급 시각(GMT/UTC) 및 서명된 해시 확인
&amp; $openssl ts -reply -in SHA256SUMS.txt.tsr -text

# 2) DigiCert 등 공인 루트 CA 기준 전자서명 검증 (결과: Verification: OK)
&amp; $openssl ts -verify -data SHA256SUMS.txt -in SHA256SUMS.txt.tsr -CAfile $ca`
	} else {
		bundleVerifyCmd = `# (패키지 생성 시 외부 TSA 연결 불가로 SHA256SUMS.txt.tsr 미포함)`
	}

	return fmt.Sprintf(`<!doctype html>
<html lang="ko">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>OwnTrack Lite 디지털 증빙 패키지 검증 안내서</title>
  <style>
    body { font-family: 'Malgun Gothic', 'Apple SD Gothic Neo', -apple-system, BlinkMacSystemFont, sans-serif; color: #0f172a; background: #f8fafc; margin: 0; padding: 24px; font-size: 13px; line-height: 1.6; }
    .doc { max-width: 980px; margin: 0 auto; background: #ffffff; border: 1px solid #cbd5e1; border-radius: 12px; padding: 28px 32px; box-shadow: 0 4px 18px rgba(15,23,42,0.06); }
    h1 { font-size: 20px; margin: 0 0 6px; padding-bottom: 10px; border-bottom: 2px solid #0f172a; }
    h2 { font-size: 15px; margin: 22px 0 8px; color: #0369a1; }
    .desc { color: #475569; margin: 4px 0 10px; font-size: 12.5px; }
    .meta { display: grid; grid-template-columns: 1fr 1fr; gap: 8px 18px; background: #f8fafc; border: 1px solid #cbd5e1; border-radius: 8px; padding: 12px 14px; margin: 14px 0; }
    .mono { font-family: 'Cascadia Mono', Consolas, ui-monospace, monospace; font-size: 11.5px; }
    .break { word-break: break-all; }
    .muted { color: #64748b; font-size: 11px; }
    .hash-pill { display: inline-block; background: #f1f5f9; border: 1px solid #e2e8f0; border-radius: 5px; padding: 2px 6px; word-break: break-all; }
    table { width: 100%%; border-collapse: collapse; margin: 8px 0 12px; font-size: 12px; }
    th, td { border: 1px solid #cbd5e1; padding: 7px 8px; text-align: left; vertical-align: top; }
    th { background: #f1f5f9; font-weight: 700; }
    pre { background: #0f172a; color: #f1f5f9; padding: 12px 14px; border-radius: 8px; overflow-x: auto; font-family: 'Cascadia Mono', Consolas, monospace; font-size: 11.5px; line-height: 1.55; margin: 8px 0 14px; }
    code { font-family: 'Cascadia Mono', Consolas, monospace; background: #f1f5f9; padding: 1px 4px; border-radius: 4px; font-size: 11.5px; }
    pre code { background: transparent; padding: 0; color: inherit; }
    .callout { background: #f0f9ff; border: 1px solid #bae6fd; color: #0c4a6e; border-radius: 8px; padding: 10px 12px; font-size: 12px; margin: 10px 0; }
    @media print { body { background: #fff; padding: 0; } .doc { border: none; box-shadow: none; padding: 0; } pre { background: #f8fafc; color: #0f172a; border: 1px solid #cbd5e1; white-space: pre-wrap; } }
  </style>
</head>
<body>
  <div class="doc">
    <h1>OwnTrack Lite 디지털 증빙 패키지 검증 안내서</h1>
    <p class="desc">본 문서는 오프라인 Windows PC에서도 바로 열람할 수 있으며, 첨부된 원본 위치·Wi-Fi 기록의 무결성(SHA-256)과 제3자 공인 시점확인(RFC 3161 TSA) 검증 절차를 안내합니다.</p>

    <div class="meta">
      <div><strong>조회 기간 (%s):</strong><br/><span class="mono">%s ~ %s</span></div>
      <div><strong>조회 기간 (UTC):</strong><br/><span class="mono">%s ~ %s</span></div>
      <div><strong>원본 기록 수:</strong> %d건</div>
      <div><strong>패키지 생성 시각:</strong> <span class="mono">%s</span></div>
      <div><strong>패키지 공인 TSA:</strong> <span class="mono">%s</span></div>
      <div><strong>검증 기준 파일:</strong> <span class="mono">SHA256SUMS.txt</span> + <span class="mono">SHA256SUMS.txt.tsr</span></div>
    </div>

    <h2>1. 패키지 구성 파일 및 SHA-256 해시</h2>
    <table>
      <thead><tr><th>파일명</th><th>설명</th><th>SHA-256 해시</th></tr></thead>
      <tbody>
        <tr>
          <td class="mono"><strong>raw_points.csv</strong></td>
          <td>엑셀 호환 원본 전체 기록 (기기명·시각·서버 수신 시각·좌표·고도·정확도·Wi-Fi·외부 IP·주소)</td>
          <td class="mono break">%s</td>
        </tr>
        <tr>
          <td class="mono"><strong>raw_points.json</strong></td>
          <td>원본 전체 기록 및 적용된 장소 규칙 JSON 번들</td>
          <td class="mono break">%s</td>
        </tr>
        <tr>
          <td class="mono"><strong>MAP_VIEWER.html</strong></td>
          <td>별도 프로그램 설치 없이 브라우저로 이동 경로·체류 장소·Wi-Fi·외부 IP를 지도에서 바로 확인하는 단독 뷰어 (온라인 OSM 지도 및 오프라인 격자 모두 지원)</td>
          <td class="muted"><code>SHA256SUMS.txt</code>에 해시 포함됨</td>
        </tr>
        <tr>
          <td class="mono"><strong>SHA256SUMS.txt</strong></td>
          <td>패키지 내 모든 원본·봉인 파일의 표준 SHA-256 체크섬 목록</td>
          <td class="muted"><code>SHA256SUMS.txt.tsr</code>로 공인 타임스탬프 서명됨</td>
        </tr>
        <tr>
          <td class="mono"><strong>SHA256SUMS.txt.tsr</strong></td>
          <td>제3자 공인 TSA(RFC 3161)가 발급한 전자서명 타임스탬프 영수증</td>
          <td class="muted">OpenSSL / certutil로 서명 및 발급 시각 검증</td>
        </tr>
        <tr>
          <td class="mono"><strong>daily_seals/</strong></td>
          <td>날짜 종료 직후 외부 공인 TSA에 사전 봉인된 일일 해시 체인 기록 및 <code>.tsr</code> 영수증</td>
          <td class="muted">사후 DB 조작이 없었음을 증명</td>
        </tr>
      </tbody>
    </table>

    <h2>2. Windows PowerShell 파일 무결성 일괄 검증 (추가 프로그램 설치 불필요)</h2>
    <div class="callout">
      압축을 푼 폴더의 빈 공간에서 <strong>Shift + 우클릭 → PowerShell 창 열기</strong>(또는 터미널 열기) 후 아래 명령어를 그대로 복사해 실행하세요. 모든 파일이 <strong>[OK]</strong>로 표시되면 파일이 1바이트도 변경되지 않았습니다.
    </div>
    <pre><code>Get-Content SHA256SUMS.txt | ForEach-Object {
  if ($_ -match '^([0-9a-fA-F]{64})\s+(.+)$') {
    $expected = $matches[1].ToLower()
    $file = $matches[2].Trim()
    $actual = (Get-FileHash $file -Algorithm SHA256).Hash.ToLower()
    if ($actual -eq $expected) { Write-Host "[OK]   $file" -ForegroundColor Green }
    else { Write-Host "[FAIL] $file" -ForegroundColor Red }
  }
}</code></pre>
    <p class="desc">개별 파일만 빠르게 확인하려면 Windows 기본 명령어 <code>certutil -hashfile raw_points.csv SHA256</code> 또는 <code>certutil -hashfile raw_points.json SHA256</code>을 실행해 위 표의 해시와 대조하세요. (macOS/Linux는 <code>sha256sum -c SHA256SUMS.txt</code>)</p>

    <h2>3. 제3자 공인 타임스탬프 (RFC 3161 TSA) 전자서명 검증</h2>
    <p class="desc"><strong>① 추가 설치 없이 서명 인증서 확인 (Windows 기본 내장 certutil):</strong></p>
    <pre><code>certutil -dump SHA256SUMS.txt.tsr | Select-String -Pattern "DigiCert|Sectigo|FreeTSA|Time|SHA256" -Context 1,1</code></pre>

    <p class="desc"><strong>② OpenSSL로 발급 시각(UTC) 및 암호학적 서명 완전 검증 (<code>Verification: OK</code> 확인):</strong><br/>
    Windows에 Git 또는 OpenSSL이 설치된 경우 PowerShell에서 아래 명령어를 실행합니다. Git이 없다면 DigiCert 공식 루트 인증서를 받아 <code>$ca</code>에 지정할 수 있습니다.</p>
    <pre><code>$openssl = if (Get-Command openssl -ErrorAction SilentlyContinue) { "openssl" } else { "C:\Program Files\Git\usr\bin\openssl.exe" }
$ca = "C:\Program Files\Git\mingw64\etc\ssl\certs\ca-bundle.crt"
# Git이 없는 환경: Invoke-WebRequest "https://cacerts.digicert.com/DigiCertTrustedRootG4.crt.pem" -OutFile "DigiCertRoot.pem"; $ca = "DigiCertRoot.pem"

%s</code></pre>
    %s
  </div>
</body>
</html>`,
		esc(tzName), esc(fromLocal), esc(toLocal),
		esc(fromUTC), esc(toUTC),
		pointCount,
		esc(generatedAt.Format("2006-01-02 15:04:05 -07:00")),
		esc(func() string {
			if hasBundleTSR {
				return bundleTSAURL
			}
			return "미포함"
		}()),
		esc(csvHash),
		esc(jsonHash),
		bundleVerifyCmd,
		dailySection,
	)
}

func (s *Server) handleProofsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	list, err := s.Store.ListRecentDailyProofs(r.Context(), 60)
	if err != nil {
		internalError(w, "list proofs", err)
		return
	}
	out := make([]proof.DayProofStatus, 0, len(list))
	for i := range list {
		out = append(out, proof.VerifyDayProof(r.Context(), s.Store, &list[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleProofSeal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	loc, tzName := proof.LoadLocation(strings.TrimSpace(r.URL.Query().Get("tz")))
	dayStr := strings.TrimSpace(r.URL.Query().Get("day"))
	if dayStr == "" {
		dayStr = time.Now().In(loc).AddDate(0, 0, -1).Format("2006-01-02")
	}
	todayStr := time.Now().In(loc).Format("2006-01-02")
	if dayStr >= todayStr {
		http.Error(w, "오늘 또는 미래 날짜는 아직 기록이 끝나지 않아 봉인할 수 없습니다. 어제 이전 날짜를 선택하세요.", http.StatusBadRequest)
		return
	}

	existing, err := s.Store.GetDailyProof(r.Context(), dayStr)
	if err != nil {
		internalError(w, "check existing proof", err)
		return
	}
	if existing != nil {
		st := proof.VerifyDayProof(r.Context(), s.Store, existing)
		writeJSON(w, http.StatusOK, st)
		return
	}

	p, err := proof.SealDay(r.Context(), s.Store, dayStr, tzName, s.Cfg.TSAURL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	st := proof.VerifyDayProof(r.Context(), s.Store, p)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleProofBackfill(w http.ResponseWriter, r *http.Request) {
	s.ensureAuthInit()
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.backfill.Status(r.Context(), s.Store))
	case http.MethodPost:
		tz := strings.TrimSpace(r.URL.Query().Get("tz"))
		if tz == "" {
			tz = s.Cfg.TimeZone
		}
		st := s.backfill.Start(s.Store, tz, s.Cfg.TSAURL)
		st.TotalSealed, _ = s.Store.CountDailyProofs(r.Context())
		writeJSON(w, http.StatusOK, st)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleProofBackfillStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.ensureAuthInit()
	st := s.backfill.Stop()
	st.TotalSealed, _ = s.Store.CountDailyProofs(r.Context())
	writeJSON(w, http.StatusOK, st)
}
