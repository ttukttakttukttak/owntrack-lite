package api

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"time"

	"owntrack-lite/internal/db"
	"owntrack-lite/internal/engine"
)

type mapViewerData struct {
	FromLocal      string                `json:"from_local"`
	ToLocal        string                `json:"to_local"`
	TZ             string                `json:"tz"`
	RawCount       int                   `json:"raw_count"`
	TotalDistanceM float64               `json:"total_distance_m"`
	CSVSHA256      string                `json:"csv_sha256"`
	JSONSHA256     string                `json:"json_sha256"`
	Places         []db.Place            `json:"places"`
	Items          []engine.TimelineItem `json:"items"`
	Route          []engine.RouteCoord   `json:"route"`
}

// buildEvidenceMapHTML creates a self-contained, zero-dependency standalone interactive map HTML file
// that investigators can double-click directly on Windows (file://) without installing anything.
// Uses OSM raster tiles when online and gracefully renders full tracks/pins/grid even completely offline.
func buildEvidenceMapHTML(
	timeline engine.TimelineResponse,
	places []db.Place,
	from, to int64,
	loc *time.Location,
	tzName string,
	csvHash, jsonHash string,
) string {
	// Cap embedded items/route for snappy file size & browser rendering on very large multi-month exports
	items := timeline.Items
	if len(items) > 8000 {
		stride := (len(items) + 7999) / 8000
		sampled := make([]engine.TimelineItem, 0, 8000)
		for i, it := range items {
			if it.Kind == "stay" || i%stride == 0 || i == len(items)-1 {
				sampled = append(sampled, it)
			}
		}
		items = sampled
	}
	route := timeline.Route
	if len(route) > 12000 {
		stride := (len(route) + 11999) / 12000
		sampled := make([]engine.RouteCoord, 0, 12000)
		for i, c := range route {
			if c.IsPlace || i%stride == 0 || i == len(route)-1 {
				sampled = append(sampled, c)
			}
		}
		route = sampled
	}

	payload := mapViewerData{
		FromLocal:      time.Unix(from, 0).In(loc).Format("2006-01-02 15:04:05"),
		ToLocal:        time.Unix(to, 0).In(loc).Format("2006-01-02 15:04:05"),
		TZ:             tzName,
		RawCount:       timeline.RawCount,
		TotalDistanceM: timeline.TotalDistanceM,
		CSVSHA256:      csvHash,
		JSONSHA256:     jsonHash,
		Places:         places,
		Items:          items,
		Route:          route,
	}
	rawJSON, _ := json.Marshal(payload)
	// Prevent premature </script> termination inside inline JSON
	safeJSON := strings.ReplaceAll(string(rawJSON), "</", `<\/`)

	_, tzOffsetSec := time.Unix(from, 0).In(loc).Zone()
	title := fmt.Sprintf("OwnTrack Lite 증거 지도 뷰어 (%s ~ %s)", payload.FromLocal, payload.ToLocal)

	return fmt.Sprintf(`<!doctype html>
<html lang="ko">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>%s</title>
<style>
  * { box-sizing: border-box; }
  html, body { margin: 0; padding: 0; width: 100%%; height: 100%%; font-family: 'Malgun Gothic', 'Apple SD Gothic Neo', -apple-system, sans-serif; font-size: 13px; color: #0f172a; background: #f1f5f9; overflow: hidden; }
  .shell { display: flex; flex-direction: column; width: 100%%; height: 100%%; }
  .hdr { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 8px 14px; background: #fff; border-bottom: 1px solid #cbd5e1; flex-wrap: wrap; }
  .brand { font-weight: 800; font-size: 14px; color: #0284c7; }
  .hdr-meta { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 12px; color: #475569; }
  .chip { display: inline-flex; align-items: center; gap: 4px; padding: 2px 8px; border-radius: 999px; background: #f1f5f9; border: 1px solid #e2e8f0; font-size: 11px; color: #334155; }
  .chip.stay { background: rgba(37,99,235,0.1); border-color: rgba(37,99,235,0.35); color: #1d4ed8; font-weight: 600; }
  .chip.wifi { background: rgba(2,132,199,0.1); border-color: rgba(2,132,199,0.4); color: #0369a1; }
  .chip.ip { background: rgba(124,58,237,0.1); border-color: rgba(124,58,237,0.35); color: #6d28d9; }
  .mono { font-family: 'Cascadia Mono', Consolas, ui-monospace, monospace; }
  .body { flex: 1; display: flex; min-height: 0; position: relative; }
  .map-box { flex: 1; position: relative; min-width: 0; background: #e2e8f0; overflow: hidden; }
  canvas { display: block; width: 100%%; height: 100%%; cursor: grab; }
  canvas:active { cursor: grabbing; }
  .map-ctrls { position: absolute; top: 12px; left: 12px; display: flex; gap: 6px; flex-wrap: wrap; z-index: 10; }
  .btn { padding: 5px 10px; border-radius: 7px; border: 1px solid #cbd5e1; background: rgba(255,255,255,0.95); color: #0f172a; font-size: 12px; font-weight: 600; cursor: pointer; font-family: inherit; box-shadow: 0 2px 8px rgba(15,23,42,0.12); }
  .btn:hover { background: #f1f5f9; }
  .btn.active { background: #0284c7; border-color: #0284c7; color: #fff; }
  .detail-card { position: absolute; bottom: 14px; left: 14px; max-width: 380px; background: rgba(255,255,255,0.96); border: 1.5px solid #0284c7; border-radius: 12px; padding: 11px 13px; box-shadow: 0 8px 24px rgba(15,23,42,0.2); z-index: 10; display: none; }
  .detail-card.show { display: block; }
  .detail-title { font-weight: 800; font-size: 13px; margin-bottom: 4px; display: flex; justify-content: space-between; align-items: center; gap: 8px; }
  .detail-row { font-size: 11.5px; color: #334155; margin-top: 3px; line-height: 1.45; }
  .side { width: 370px; max-width: 45vw; background: #fff; border-left: 1px solid #cbd5e1; display: flex; flex-direction: column; min-height: 0; }
  .side-top { padding: 10px; border-bottom: 1px solid #e2e8f0; display: flex; flex-direction: column; gap: 7px; background: #f8fafc; }
  .inp { width: 100%%; padding: 6px 9px; border-radius: 7px; border: 1px solid #cbd5e1; font-size: 12px; font-family: inherit; outline: none; }
  .inp:focus { border-color: #0284c7; }
  .slider-row { display: flex; align-items: center; gap: 6px; font-size: 11px; color: #475569; }
  .slider-row input { flex: 1; accent-color: #0284c7; }
  .list { flex: 1; overflow-y: auto; padding: 8px; display: flex; flex-direction: column; gap: 6px; }
  .item { background: #fff; border: 1px solid #cbd5e1; border-radius: 9px; padding: 8px 10px; cursor: pointer; }
  .item:hover { background: #f8fafc; }
  .item.sel { border: 2px solid #0f172a; box-shadow: 0 0 0 2px #facc15; background: #fefce8; }
  .item-head { display: flex; justify-content: space-between; gap: 6px; font-weight: 700; font-size: 12px; }
  .item-sub { font-size: 11px; color: #0f766e; margin-top: 2px; }
  .item-chips { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 4px; }
  .attr { position: absolute; right: 8px; bottom: 6px; font-size: 10px; color: #475569; background: rgba(255,255,255,0.82); padding: 2px 6px; border-radius: 4px; pointer-events: none; }
  @media (max-width: 820px) { .body { flex-direction: column; } .side { width: 100%%; max-width: 100%%; height: 42%%; border-left: none; border-top: 1px solid #cbd5e1; } }
</style>
</head>
<body>
<div class="shell">
  <div class="hdr">
    <div class="brand">OwnTrack Lite 증거 지도 뷰어 (단독 실행용)</div>
    <div class="hdr-meta" id="hdrMeta"></div>
  </div>
  <div class="body">
    <div class="map-box" id="mapBox">
      <canvas id="mapCanvas"></canvas>
      <div class="map-ctrls">
        <button class="btn" id="btnZoomIn" title="확대">+</button>
        <button class="btn" id="btnZoomOut" title="축소">-</button>
        <button class="btn" id="btnFit">전체 맞춤</button>
        <button class="btn active" id="btnRoute">경로 선</button>
        <button class="btn active" id="btnPts">포인트</button>
        <button class="btn active" id="btnRadii">장소 반경</button>
        <button class="btn active" id="btnTileStreet">기본 지도</button>
        <button class="btn" id="btnTileSat">위성 지도</button>
        <button class="btn" id="btnTileOff">격자(오프라인)</button>
      </div>
      <div class="detail-card" id="detailCard"></div>
      <div class="attr" id="attrBox">단독 실행 뷰어 · © Google Maps / Esri</div>
    </div>
    <aside class="side">
      <div class="side-top">
        <input class="inp" id="searchBox" placeholder="장소, 주소, Wi-Fi, IP 검색..." />
        <div class="slider-row">
          <span>시점 탐색</span>
          <input type="range" id="timeSlider" min="0" max="0" value="0" />
          <span class="mono" id="sliderTime">-</span>
        </div>
        <div style="display:flex;justify-content:space-between;align-items:center;font-size:11px;color:#64748b;">
          <span id="listCount">0건</span>
          <label style="cursor:pointer;"><input type="checkbox" id="onlyStayWifi" /> 체류/Wi-Fi만</label>
        </div>
      </div>
      <div class="list" id="itemList"></div>
    </aside>
  </div>
</div>

<script id="evidence-data" type="application/json">%s</script>
<script>
(function() {
  const DATA = JSON.parse(document.getElementById('evidence-data').textContent);
  const TZ_OFFSET_SEC = %d;

  function pad(n) { return String(n).padStart(2, '0'); }
  function fmtDT(tst) {
    if (!tst) return '-';
    const d = new Date((tst + TZ_OFFSET_SEC) * 1000);
    return d.getUTCFullYear() + '-' + pad(d.getUTCMonth()+1) + '-' + pad(d.getUTCDate()) + ' ' +
           pad(d.getUTCHours()) + ':' + pad(d.getUTCMinutes()) + ':' + pad(d.getUTCSeconds());
  }
  function fmtT(tst) {
    if (!tst) return '-';
    const d = new Date((tst + TZ_OFFSET_SEC) * 1000);
    return pad(d.getUTCHours()) + ':' + pad(d.getUTCMinutes()) + ':' + pad(d.getUTCSeconds());
  }
  function fmtDur(sec) {
    const s = Math.max(0, Math.round(sec || 0));
    if (s < 60) return s + '초';
    const h = Math.floor(s / 3600), m = Math.floor((s %% 3600) / 60);
    return (h > 0 ? h + '시간 ' : '') + m + '분';
  }
  function fmtDist(m) { return m < 1000 ? Math.round(m) + ' m' : (m / 1000).toFixed(2) + ' km'; }
  function connLbl(c) { return (c==='w'||c==='1')?'Wi-Fi':(c==='m'||c==='0')?'모바일':(c==='o'||c==='2')?'오프라인':(c||'-'); }
  function esc(s) { return String(s||'').replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;'); }

  document.getElementById('hdrMeta').innerHTML =
    '<span class="chip mono">' + esc(DATA.from_local) + ' ~ ' + esc(DATA.to_local) + ' (' + esc(DATA.tz) + ')</span>' +
    '<span class="chip">이동거리 <strong>' + fmtDist(DATA.total_distance_m) + '</strong></span>' +
    '<span class="chip">원본 <strong>' + DATA.raw_count.toLocaleString() + '건</strong></span>' +
    '<span class="chip mono" title="raw_points.csv SHA-256">CSV SHA-256: ' + esc(DATA.csv_sha256.slice(0,12)) + '…</span>';

  // Aggregate stays per place for crisp map badges
  const stayGroups = new Map();
  DATA.items.forEach((it, idx) => {
    if (it.kind !== 'stay') return;
    const k = it.place_id != null ? ('p-' + it.place_id) : (it.place_name + '|' + it.lat.toFixed(5) + '|' + it.lon.toFixed(5));
    const g = stayGroups.get(k);
    if (g) { g.stays.push(it); g.lastIdx = idx; }
    else stayGroups.set(k, { stays: [it], lastIdx: idx });
  });
  const mergedStays = Array.from(stayGroups.values());

  // Lightweight self-contained Web Mercator Map Engine (works online with OSM tiles & offline with grid)
  const canvas = document.getElementById('mapCanvas');
  const ctx = canvas.getContext('2d');
  const mapBox = document.getElementById('mapBox');
  let width = 800, height = 600, dpr = window.devicePixelRatio || 1;
  let centerLat = 37.5665, centerLon = 126.978, zoom = 14;
  let showRoute = true, showPts = true, showRadii = true, tileMode = 'street';
  let selectedIdx = -1;
  const tileCache = new Map();

  function lonToWorldX(lon, z) { return ((lon + 180) / 360) * 256 * Math.pow(2, z); }
  function latToWorldY(lat, z) {
    const rad = Math.max(-85.05, Math.min(85.05, lat)) * Math.PI / 180;
    return (1 - Math.log(Math.tan(rad) + 1 / Math.cos(rad)) / Math.PI) / 2 * 256 * Math.pow(2, z);
  }
  function worldToLatLon(wx, wy, z) {
    const scale = 256 * Math.pow(2, z);
    const lon = (wx / scale) * 360 - 180;
    const n = Math.PI - 2 * Math.PI * (wy / scale);
    const lat = 180 / Math.PI * Math.atan(0.5 * (Math.exp(n) - Math.exp(-n)));
    return [lat, lon];
  }
  function latLonToScreen(lat, lon) {
    const cx = lonToWorldX(centerLon, zoom);
    const cy = latToWorldY(centerLat, zoom);
    return [lonToWorldX(lon, zoom) - cx + width / 2, latToWorldY(lat, zoom) - cy + height / 2];
  }
  function metersToPixels(meters, lat, z) {
    const mpp = 156543.03392 * Math.cos(lat * Math.PI / 180) / Math.pow(2, z);
    return meters / Math.max(0.01, mpp);
  }

  function resize() {
    width = mapBox.clientWidth; height = mapBox.clientHeight;
    canvas.width = Math.max(1, Math.floor(width * dpr));
    canvas.height = Math.max(1, Math.floor(height * dpr));
    draw();
  }
  window.addEventListener('resize', resize);

  function fitBounds() {
    const coords = DATA.route.length ? DATA.route : DATA.items;
    if (!coords.length) return;
    let minLat = 90, maxLat = -90, minLon = 180, maxLon = -180;
    for (const c of coords) {
      if (c.lat < minLat) minLat = c.lat; if (c.lat > maxLat) maxLat = c.lat;
      if (c.lon < minLon) minLon = c.lon; if (c.lon > maxLon) maxLon = c.lon;
    }
    centerLat = (minLat + maxLat) / 2;
    centerLon = (minLon + maxLon) / 2;
    let bestZ = 16;
    for (let z = 17; z >= 3; z--) {
      const dx = Math.abs(lonToWorldX(maxLon, z) - lonToWorldX(minLon, z));
      const dy = Math.abs(latToWorldY(minLat, z) - latToWorldY(maxLat, z));
      if (dx < Math.max(200, width - 120) && dy < Math.max(200, height - 120)) { bestZ = z; break; }
    }
    zoom = bestZ;
    draw();
  }

  function getTile(mode, tz, tx, ty) {
    const k = mode + '/' + tz + '/' + tx + '/' + ty;
    if (tileCache.has(k)) return tileCache.get(k);
    const img = new Image();
    const entry = { img, loaded: false, failed: false };
    img.onload = () => { entry.loaded = true; draw(); };
    img.onerror = () => { entry.failed = true; };
    if (mode === 'sat') {
      img.src = 'https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/' + tz + '/' + ty + '/' + tx;
    } else {
      const sub = (Math.abs(tx + ty) %% 4);
      img.src = 'https://mt' + sub + '.google.com/vt/lyrs=m&hl=ko&scale=2&x=' + tx + '&y=' + ty + '&z=' + tz;
    }
    tileCache.set(k, entry);
    return entry;
  }

  function draw() {
    ctx.save();
    ctx.scale(dpr, dpr);
    ctx.fillStyle = '#e2e8f0';
    ctx.fillRect(0, 0, width, height);

    // Subtle offline fallback grid
    ctx.strokeStyle = 'rgba(148,163,184,0.35)';
    ctx.lineWidth = 1;
    for (let x = 0; x < width; x += 64) { ctx.beginPath(); ctx.moveTo(x,0); ctx.lineTo(x,height); ctx.stroke(); }
    for (let y = 0; y < height; y += 64) { ctx.beginPath(); ctx.moveTo(0,y); ctx.lineTo(width,y); ctx.stroke(); }

    // 1. Referer-free Map Raster Tiles (works directly via file:// without 403 block!)
    if (tileMode !== 'off') {
      const tz = Math.max(1, Math.min(18, Math.round(zoom)));
      const scaleDiff = Math.pow(2, zoom - tz);
      const tileSize = 256 * scaleDiff;
      const cx = lonToWorldX(centerLon, zoom);
      const cy = latToWorldY(centerLat, zoom);
      const left = cx - width / 2, top = cy - height / 2;
      const maxT = Math.pow(2, tz);
      const x0 = Math.floor(left / tileSize), x1 = Math.floor((left + width) / tileSize);
      const y0 = Math.floor(top / tileSize), y1 = Math.floor((top + height) / tileSize);
      for (let tx = x0; tx <= x1; tx++) {
        for (let ty = y0; ty <= y1; ty++) {
          if (ty < 0 || ty >= maxT) continue;
          const wrapX = ((tx %% maxT) + maxT) %% maxT;
          const t = getTile(tileMode, tz, wrapX, ty);
          if (t.loaded) {
            ctx.drawImage(t.img, Math.floor(tx * tileSize - left), Math.floor(ty * tileSize - top), Math.ceil(tileSize) + 1, Math.ceil(tileSize) + 1);
          }
        }
      }
    }

    // 2. Place Radii
    if (showRadii && DATA.places) {
      for (const pl of DATA.places) {
        if (pl.match_mode === 'bssid_only') continue;
        const [px, py] = latLonToScreen(pl.lat, pl.lon);
        const rPx = metersToPixels(pl.radius_m || 250, pl.lat, zoom);
        if (px + rPx < 0 || px - rPx > width || py + rPx < 0 || py - rPx > height) continue;
        ctx.save();
        ctx.beginPath();
        ctx.arc(px, py, rPx, 0, Math.PI * 2);
        ctx.fillStyle = (pl.color || '#0072B2') + '1A';
        ctx.fill();
        ctx.setLineDash([5, 5]);
        ctx.strokeStyle = pl.color || '#0072B2';
        ctx.lineWidth = 1.5;
        ctx.stroke();
        ctx.restore();
      }
    }

    // 3. Route Polyline
    if (showRoute && DATA.route.length > 1) {
      ctx.save();
      ctx.beginPath();
      for (let i = 0; i < DATA.route.length; i++) {
        const [px, py] = latLonToScreen(DATA.route[i].lat, DATA.route[i].lon);
        if (i === 0) ctx.moveTo(px, py); else ctx.lineTo(px, py);
      }
      ctx.strokeStyle = '#0284c7';
      ctx.lineWidth = 3.5;
      ctx.lineJoin = 'round';
      ctx.stroke();
      ctx.restore();
    }

    // 4. Movement Points
    if (showPts) {
      for (let i = 0; i < DATA.items.length; i++) {
        const it = DATA.items[i];
        if (it.kind !== 'point') continue;
        const [px, py] = latLonToScreen(it.lat, it.lon);
        if (px < -10 || px > width + 10 || py < -10 || py > height + 10) continue;
        const hasWifi = Boolean(it.ssid || it.bssid || it.conn === 'w' || it.conn === '1');
        ctx.beginPath();
        ctx.arc(px, py, hasWifi ? 5.5 : 4, 0, Math.PI * 2);
        ctx.fillStyle = hasWifi ? '#0072B2' : '#334155';
        ctx.fill();
        ctx.strokeStyle = '#ffffff';
        ctx.lineWidth = 1.5;
        ctx.stroke();
      }
    }

    // 5. Merged Place Stay Pins
    for (const g of mergedStays) {
      const latest = g.stays[g.stays.length - 1];
      const totalDur = g.stays.reduce((a, s) => a + (s.duration_sec || 0), 0);
      const label = (latest.place_name || '장소') + ' · ' + (g.stays.length > 1 ? ('총 ' + fmtDur(totalDur) + ' (' + g.stays.length + '회)') : fmtDur(totalDur));
      const [px, py] = latLonToScreen(latest.lat, latest.lon);
      if (px < -120 || px > width + 120 || py < -40 || py > height + 40) continue;
      ctx.font = 'bold 12px "Malgun Gothic", sans-serif';
      const tw = ctx.measureText(label).width;
      const bw = tw + 18, bh = 24, bx = px - bw / 2, by = py - bh / 2;
      ctx.fillStyle = latest.place_color || '#0072B2';
      ctx.beginPath();
      ctx.roundRect(bx, by, bw, bh, 12);
      ctx.fill();
      ctx.strokeStyle = '#ffffff';
      ctx.lineWidth = 2;
      ctx.stroke();
      ctx.fillStyle = '#ffffff';
      ctx.textBaseline = 'middle';
      ctx.fillText(label, bx + 9, py);
    }

    // 6. Selected Point High-Contrast Target Beacon
    if (selectedIdx >= 0 && DATA.items[selectedIdx]) {
      const it = DATA.items[selectedIdx];
      const [px, py] = latLonToScreen(it.lat, it.lon);
      ctx.save();
      ctx.beginPath();
      ctx.arc(px, py, 16, 0, Math.PI * 2);
      ctx.fillStyle = 'rgba(250,204,21,0.32)';
      ctx.fill();
      ctx.setLineDash([4, 3]);
      ctx.strokeStyle = '#0f172a';
      ctx.lineWidth = 2.5;
      ctx.stroke();
      ctx.setLineDash([]);
      ctx.translate(px, py);
      ctx.rotate(Math.PI / 4);
      ctx.fillStyle = '#facc15';
      ctx.strokeStyle = '#0f172a';
      ctx.lineWidth = 2.5;
      ctx.fillRect(-6, -6, 12, 12);
      ctx.strokeRect(-6, -6, 12, 12);
      ctx.restore();
    }

    ctx.restore();
  }

  // Pan & Zoom interactions
  let dragging = false, moved = false, dragX = 0, dragY = 0, startWX = 0, startWY = 0;
  canvas.addEventListener('mousedown', (e) => {
    dragging = true; moved = false; dragX = e.clientX; dragY = e.clientY;
    startWX = lonToWorldX(centerLon, zoom); startWY = latToWorldY(centerLat, zoom);
  });
  window.addEventListener('mousemove', (e) => {
    if (!dragging) return;
    const dx = e.clientX - dragX, dy = e.clientY - dragY;
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) moved = true;
    const [lat, lon] = worldToLatLon(startWX - dx, startWY - dy, zoom);
    centerLat = Math.max(-85, Math.min(85, lat)); centerLon = lon;
    draw();
  });
  window.addEventListener('mouseup', () => { dragging = false; });

  canvas.addEventListener('wheel', (e) => {
    e.preventDefault();
    const delta = e.deltaY < 0 ? 0.8 : -0.8;
    zoom = Math.max(2, Math.min(18.5, zoom + delta));
    draw();
  }, { passive: false });

  canvas.addEventListener('click', (e) => {
    if (moved) return;
    const rect = canvas.getBoundingClientRect();
    const mx = e.clientX - rect.left, my = e.clientY - rect.top;
    let best = -1, bestDist = 18;
    for (let i = 0; i < DATA.items.length; i++) {
      const [px, py] = latLonToScreen(DATA.items[i].lat, DATA.items[i].lon);
      const d = Math.hypot(px - mx, py - my);
      if (d < bestDist) { bestDist = d; best = i; }
    }
    if (best >= 0) selectItem(best, false);
  });

  function selectItem(idx, panTo) {
    selectedIdx = idx;
    const it = DATA.items[idx];
    if (!it) return;
    if (panTo) {
      centerLat = it.lat; centerLon = it.lon;
      if (zoom < 15.5) zoom = 16;
    }
    const slider = document.getElementById('timeSlider');
    slider.value = String(idx);
    document.getElementById('sliderTime').textContent = fmtT(it.start_tst);

    const card = document.getElementById('detailCard');
    const title = it.kind === 'stay'
      ? (it.place_name || '체류 장소') + ' (' + it.point_count + 'pt · ' + fmtDur(it.duration_sec) + ')'
      : '이동 포인트' + (it.place_name ? ' · ' + it.place_name : '');
    const timeTxt = it.kind === 'stay' ? (fmtDT(it.start_tst) + ' ~ ' + fmtDT(it.end_tst)) : fmtDT(it.start_tst);
    const ssids = it.ssids && it.ssids.length ? it.ssids.join(', ') : (it.ssid || '');
    const bssids = it.bssids && it.bssids.length ? it.bssids.join(', ') : (it.bssid || '');
    const ips = it.client_ips && it.client_ips.length ? it.client_ips.join(', ') : (it.client_ip || '');

    card.innerHTML =
      '<div class="detail-title"><span>' + esc(title) + '</span><button class="btn" style="padding:2px 7px;font-size:11px;" id="closeDetail">닫기</button></div>' +
      '<div class="detail-row mono">' + esc(timeTxt) + '</div>' +
      '<div class="detail-row mono">' + it.lat.toFixed(6) + ', ' + it.lon.toFixed(6) +
        (it.alt != null ? ' · 고도 ' + Math.round(it.alt) + 'm' : '') +
        (it.acc != null ? ' · 정확도 ±' + Math.round(it.acc) + 'm' : '') + '</div>' +
      (it.address ? '<div class="detail-row" style="color:#0f766e;">' + esc(it.address) + '</div>' : '') +
      (ssids || bssids ? '<div class="detail-row"><span class="chip wifi mono">Wi-Fi: ' + esc(ssids || '(숨김)') + (bssids ? ' [' + esc(bssids) + ']' : '') + '</span></div>' : '') +
      (ips ? '<div class="detail-row"><span class="chip ip mono">외부 IP: ' + esc(ips) + '</span></div>' : '') +
      '<div class="detail-row">' + (it.device_name ? '기기: ' + esc(it.device_name) + ' · ' : '') + (it.batt != null ? '배터리 ' + it.batt + '%% · ' : '') + connLbl(it.conn) + '</div>';
    card.classList.add('show');
    document.getElementById('closeDetail').onclick = () => { card.classList.remove('show'); selectedIdx = -1; renderList(); draw(); };
    renderList();
    draw();
  }

  // Sidebar List & Search
  const searchBox = document.getElementById('searchBox');
  const onlyStayWifi = document.getElementById('onlyStayWifi');
  const itemList = document.getElementById('itemList');
  const slider = document.getElementById('timeSlider');
  slider.max = String(Math.max(0, DATA.items.length - 1));
  slider.addEventListener('input', () => selectItem(Number(slider.value), true));

  function renderList() {
    const q = searchBox.value.trim().toLowerCase();
    const onlySW = onlyStayWifi.checked;
    const rows = [];
    for (let i = DATA.items.length - 1; i >= 0; i--) {
      const it = DATA.items[i];
      if (onlySW && it.kind !== 'stay' && !it.ssid && !it.bssid) continue;
      if (q) {
        const hay = [it.place_name, it.address, it.ssid, it.bssid, it.client_ip, ...(it.ssids||[]), ...(it.client_ips||[])].join(' ').toLowerCase();
        if (!hay.includes(q)) continue;
      }
      rows.push({ it, idx: i });
      if (rows.length >= 600) break;
    }
    document.getElementById('listCount').textContent = rows.length + ' / ' + DATA.items.length + '건 (최신순)';
    itemList.innerHTML = rows.map(({ it, idx }) => {
      const timeStr = it.kind === 'stay' ? (fmtT(it.start_tst) + ' ~ ' + fmtT(it.end_tst)) : fmtT(it.start_tst);
      const title = it.kind === 'stay' ? (it.place_name || '체류 장소') : ('이동' + (it.place_name ? ' (' + it.place_name + ')' : ''));
      const ip = (it.client_ips && it.client_ips[0]) || it.client_ip || '';
      return '<div class="item ' + (idx === selectedIdx ? 'sel' : '') + '" data-idx="' + idx + '">' +
        '<div class="item-head"><span>' + esc(title) + '</span><span class="mono" style="color:#64748b;font-weight:500;">' + esc(timeStr) + '</span></div>' +
        (it.address ? '<div class="item-sub">' + esc(it.address) + '</div>' : '') +
        '<div class="item-chips">' +
          (it.kind === 'stay' ? '<span class="chip stay">' + fmtDur(it.duration_sec) + ' · ' + it.point_count + 'pt</span>' : '') +
          (it.ssid ? '<span class="chip wifi">' + esc(it.ssid) + '</span>' : '') +
          (ip ? '<span class="chip ip mono">' + esc(ip) + '</span>' : '') +
          (it.alt != null ? '<span class="chip">고도 ' + Math.round(it.alt) + 'm</span>' : '') +
          (it.acc != null ? '<span class="chip">±' + Math.round(it.acc) + 'm</span>' : '') +
        '</div></div>';
    }).join('');
    itemList.querySelectorAll('.item').forEach((el) => {
      el.onclick = () => selectItem(Number(el.getAttribute('data-idx')), true);
    });
  }
  searchBox.addEventListener('input', renderList);
  onlyStayWifi.addEventListener('change', renderList);

  // Top Map Buttons
  document.getElementById('btnZoomIn').onclick = () => { zoom = Math.min(18.5, zoom + 1); draw(); };
  document.getElementById('btnZoomOut').onclick = () => { zoom = Math.max(2, zoom - 1); draw(); };
  document.getElementById('btnFit').onclick = fitBounds;
  const bindToggle = (id, get, set) => {
    const el = document.getElementById(id);
    el.onclick = () => { const v = !get(); set(v); el.classList.toggle('active', v); draw(); };
  };
  bindToggle('btnRoute', () => showRoute, (v) => showRoute = v);
  bindToggle('btnPts', () => showPts, (v) => showPts = v);
  bindToggle('btnRadii', () => showRadii, (v) => showRadii = v);
  const setTileMode = (m) => {
    tileMode = m;
    document.getElementById('btnTileStreet').classList.toggle('active', m === 'street');
    document.getElementById('btnTileSat').classList.toggle('active', m === 'sat');
    document.getElementById('btnTileOff').classList.toggle('active', m === 'off');
    draw();
  };
  document.getElementById('btnTileStreet').onclick = () => setTileMode('street');
  document.getElementById('btnTileSat').onclick = () => setTileMode('sat');
  document.getElementById('btnTileOff').onclick = () => setTileMode('off');

  resize();
  fitBounds();
  renderList();
})();
</script>
</body>
</html>`, html.EscapeString(title), safeJSON, tzOffsetSec)
}
