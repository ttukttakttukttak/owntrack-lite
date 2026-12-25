import React, { useEffect, useRef } from 'react';
import L from 'leaflet';
import 'leaflet/dist/leaflet.css';
import type { Place, TimelineItem, TimelineResponse } from '../types';
import type { PlaceDraft } from './PlaceModal';
import { itemKeyOf } from './PointsTableView';
import { api } from '../api';
import { connLabel, formatBatteryText, formatDateTime, formatDuration, formatTime } from '../utils';

interface ProbeMarker {
  lat: number;
  lon: number;
  label: string;
  sub: string;
  isPlaying?: boolean;
  followCamera?: boolean;
  trail?: [number, number][];
}

export interface SelectedMapTarget {
  lat: number;
  lon: number;
  label: string;
  sub?: string;
}

export interface LiveMapMarker {
  lat: number;
  lon: number;
  label: string;
  sub?: string;
  acc?: number;
}

export type MapTileKey =
  | 'osm'
  | 'google_ko'
  | 'google_hybrid'
  | 'google_terrain'
  | 'minimal_light'
  | 'dark_ko'
  | 'satellite'
  | 'topo';

export interface MapTileOption {
  key: MapTileKey;
  label: string;
  sub: string;
  url: string;
  overlayUrl?: string;
  attr: string;
  subdomains?: string | string[];
  maxNativeZoom: number;
  tileClass?: 'map-dark' | 'map-minimal';
}

export const MAP_TILE_OPTIONS: readonly MapTileOption[] = [
  {
    key: 'osm',
    label: '기본 지도',
    sub: 'OSM · 현지어 상세',
    url: 'https://tile.openstreetmap.org/{z}/{x}/{y}.png',
    attr: '&copy; OpenStreetMap contributors',
    maxNativeZoom: 19,
  },
  {
    key: 'google_ko',
    label: '한글 지도',
    sub: 'Google HD · 전세계 한글',
    url: 'https://mt{s}.google.com/vt/lyrs=m&hl=ko&scale=2&x={x}&y={y}&z={z}',
    attr: '&copy; Google Maps',
    subdomains: ['0', '1', '2', '3'],
    maxNativeZoom: 20,
  },
  {
    key: 'google_hybrid',
    label: '위성 + 한글',
    sub: 'Google HD 항공 · 지명',
    url: 'https://mt{s}.google.com/vt/lyrs=y&hl=ko&scale=2&x={x}&y={y}&z={z}',
    attr: '&copy; Google Maps',
    subdomains: ['0', '1', '2', '3'],
    maxNativeZoom: 20,
  },
  {
    key: 'google_terrain',
    label: '지형 + 한글',
    sub: 'Google HD 지형 · 도로',
    url: 'https://mt{s}.google.com/vt/lyrs=p&hl=ko&scale=2&x={x}&y={y}&z={z}',
    attr: '&copy; Google Maps',
    subdomains: ['0', '1', '2', '3'],
    maxNativeZoom: 16,
  },
  {
    key: 'minimal_light',
    label: '미니멀 라이트',
    sub: '한글 그레이 · 경로 강조',
    url: 'https://mt{s}.google.com/vt/lyrs=m&hl=ko&scale=2&x={x}&y={y}&z={z}',
    attr: '&copy; Google Maps',
    subdomains: ['0', '1', '2', '3'],
    maxNativeZoom: 20,
    tileClass: 'map-minimal',
  },
  {
    key: 'dark_ko',
    label: '다크 지도',
    sub: '한글 다크 · 야간 테마',
    url: 'https://mt{s}.google.com/vt/lyrs=m&hl=ko&scale=2&x={x}&y={y}&z={z}',
    attr: '&copy; Google Maps',
    subdomains: ['0', '1', '2', '3'],
    maxNativeZoom: 20,
    tileClass: 'map-dark',
  },
  {
    key: 'satellite',
    label: '순수 위성',
    sub: 'Esri 항공사진',
    url: 'https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}',
    attr: 'Tiles &copy; Esri',
    maxNativeZoom: 18,
  },
  {
    key: 'topo',
    label: '등고선 지형',
    sub: 'OpenTopoMap',
    url: 'https://{s}.tile.opentopomap.org/{z}/{x}/{y}.png',
    attr: '&copy; OpenStreetMap &copy; OpenTopoMap',
    subdomains: 'abc',
    maxNativeZoom: 17,
  },
] as const;

export const TILE_LAYERS: Record<MapTileKey, MapTileOption> = Object.fromEntries(
  MAP_TILE_OPTIONS.map((o) => [o.key, o])
) as Record<MapTileKey, MapTileOption>;

export function isValidMapTileKey(v: string | null): v is MapTileKey {
  return Boolean(v && v in TILE_LAYERS);
}

interface Props {
  timeline: TimelineResponse | null;
  fitKey: string;
  places: Place[];
  timeZone: string;
  tileKey: MapTileKey;
  showRoute: boolean;
  showPoints: boolean;
  showPlaces: boolean;
  showRadii: boolean;
  showRaw: boolean;
  probeMarker: ProbeMarker | null;
  liveMarker?: LiveMapMarker | null;
  selectedTarget: SelectedMapTarget | null;
  focusTarget: { lat: number; lon: number; zoom?: number; ts: number } | null;
  placeDraft?: PlaceDraft | null;
  readOnly?: boolean;
  onChangePlaceDraft?: (next: PlaceDraft) => void;
  onSelectTimelineItem: (item: TimelineItem, key: string) => void;
  onClearSelection: () => void;
  onCreatePlaceFromPoint?: (draft: {
    lat: number;
    lon: number;
    ssid: string;
    bssid: string;
  }) => void;
  children?: React.ReactNode;
}

function createTileLayer(t: MapTileOption): L.Layer {
  const opts: L.TileLayerOptions = {
    attribution: t.attr,
    maxNativeZoom: t.maxNativeZoom,
    maxZoom: 20,
  };
  if (t.subdomains !== undefined) {
    opts.subdomains = t.subdomains;
  }
  const base = L.tileLayer(t.url, opts);
  if (!t.overlayUrl) return base;
  const overlay = L.tileLayer(t.overlayUrl, {
    maxNativeZoom: t.maxNativeZoom,
    maxZoom: 20,
    pane: 'tilePane',
  });
  return L.layerGroup([base, overlay]);
}

// Compute an East-edge coordinate at radiusMeters from (lat, lon) for draggable radius handle
function offsetEastLatLng(lat: number, lon: number, radiusMeters: number): [number, number] {
  const cosLat = Math.max(0.05, Math.cos((lat * Math.PI) / 180));
  const dLon = radiusMeters / (111320 * cosLat);
  return [lat, lon + dLon];
}

function haversineMeters(lat1: number, lon1: number, lat2: number, lon2: number): number {
  const R = 6371000;
  const dLat = ((lat2 - lat1) * Math.PI) / 180;
  const dLon = ((lon2 - lon1) * Math.PI) / 180;
  const rLat1 = (lat1 * Math.PI) / 180;
  const rLat2 = (lat2 * Math.PI) / 180;
  const a =
    Math.sin(dLat / 2) * Math.sin(dLat / 2) +
    Math.cos(rLat1) * Math.cos(rLat2) * Math.sin(dLon / 2) * Math.sin(dLon / 2);
  return R * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
}

export const MapView: React.FC<Props> = ({
  timeline,
  fitKey,
  places,
  timeZone,
  tileKey,
  showRoute,
  showPoints,
  showPlaces,
  showRadii,
  showRaw,
  probeMarker,
  liveMarker = null,
  selectedTarget,
  focusTarget,
  placeDraft = null,
  readOnly = false,
  onChangePlaceDraft,
  onSelectTimelineItem,
  onClearSelection,
  onCreatePlaceFromPoint,
  children,
}) => {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<L.Map | null>(null);
  const tileRef = useRef<L.Layer | null>(null);
  const layerGroupRef = useRef<L.LayerGroup | null>(null);
  const placeLayerRef = useRef<L.LayerGroup | null>(null);
  const selectedLayerRef = useRef<L.LayerGroup | null>(null);
  const liveLayerRef = useRef<L.LayerGroup | null>(null);
  const probeLayerRef = useRef<L.LayerGroup | null>(null);
  const draftLayerRef = useRef<L.LayerGroup | null>(null);

  const probeMarkerRef = useRef<L.Marker | null>(null);
  const probeTrailRef = useRef<L.Polyline | null>(null);
  const lastPanTsRef = useRef<number>(0);

  const draftCircleRef = useRef<L.Circle | null>(null);
  const draftCenterRef = useRef<L.Marker | null>(null);
  const draftHandleRef = useRef<L.Marker | null>(null);
  const draftLatestRef = useRef<PlaceDraft | null>(placeDraft);
  const onChangeDraftRef = useRef(onChangePlaceDraft);
  const onCreatePlaceRef = useRef(onCreatePlaceFromPoint);
  const onSelectItemRef = useRef(onSelectTimelineItem);
  const onClearSelectionRef = useRef(onClearSelection);
  const readOnlyRef = useRef(readOnly);
  const didPanToDraftRef = useRef<boolean>(false);

  draftLatestRef.current = placeDraft;
  onChangeDraftRef.current = onChangePlaceDraft;
  onCreatePlaceRef.current = onCreatePlaceFromPoint;
  onSelectItemRef.current = onSelectTimelineItem;
  onClearSelectionRef.current = onClearSelection;
  readOnlyRef.current = readOnly;

  const didAutoFitRef = useRef(false);
  const lastFittedKeyRef = useRef<string>('');

  // Initialize Leaflet map once (zoomControl placed top-right like Dawarich so top-left is clean for overlays!)
  useEffect(() => {
    if (!containerRef.current || mapRef.current) return;

    const map = L.map(containerRef.current, {
      center: [37.5665, 126.978],
      zoom: 12,
      preferCanvas: true,
      zoomControl: false,
    });
    L.control.zoom({ position: 'topright' }).addTo(map);

    const initTile = TILE_LAYERS[tileKey] ?? TILE_LAYERS.osm;
    tileRef.current = createTileLayer(initTile).addTo(map);

    placeLayerRef.current = L.layerGroup().addTo(map);
    layerGroupRef.current = L.layerGroup().addTo(map);
    selectedLayerRef.current = L.layerGroup().addTo(map);
    liveLayerRef.current = L.layerGroup().addTo(map);
    probeLayerRef.current = L.layerGroup().addTo(map);
    draftLayerRef.current = L.layerGroup().addTo(map);

    map.on('contextmenu', (e: L.LeafletMouseEvent) => {
      if (readOnlyRef.current || !onCreatePlaceRef.current) return;
      onCreatePlaceRef.current({
        lat: Number(e.latlng.lat.toFixed(6)),
        lon: Number(e.latlng.lng.toFixed(6)),
        ssid: '',
        bssid: '',
      });
    });

    // Clicking empty map moves geofence center when editing, otherwise clears point selection
    map.on('click', (e: L.LeafletMouseEvent) => {
      const cur = draftLatestRef.current;
      if (cur && onChangeDraftRef.current) {
        onChangeDraftRef.current({
          ...cur,
          lat: Number(e.latlng.lat.toFixed(6)),
          lon: Number(e.latlng.lng.toFixed(6)),
        });
        return;
      }
      onClearSelectionRef.current();
    });

    // Automatically invalidate Leaflet size when panels/sidebars collapse or expand
    const ro = new ResizeObserver(() => {
      map.invalidateSize({ animate: false });
    });
    ro.observe(containerRef.current);

    mapRef.current = map;
    return () => {
      ro.disconnect();
      map.remove();
      mapRef.current = null;
    };
  }, []);

  // Switch tile layer
  useEffect(() => {
    const map = mapRef.current;
    if (!map) return;
    if (tileRef.current) {
      map.removeLayer(tileRef.current);
    }
    const t = TILE_LAYERS[tileKey] ?? TILE_LAYERS.osm;
    tileRef.current = createTileLayer(t).addTo(map);
  }, [tileKey]);

  // Draw Place Anchor radius circles
  useEffect(() => {
    const group = placeLayerRef.current;
    if (!group) return;
    group.clearLayers();
    if (!showRadii) return;

    for (const pl of places) {
      if (placeDraft?.id && pl.id === placeDraft.id) continue; // hide original while editing
      if (pl.match_mode !== 'bssid_only') {
        L.circle([pl.lat, pl.lon], {
          radius: pl.radius_m,
          color: pl.color,
          weight: 1.5,
          dashArray: '5 5',
          fillColor: pl.color,
          fillOpacity: 0.1,
        })
          .bindTooltip(`${escapeHtml(pl.name)} (반경 ${Math.round(pl.radius_m)}m${pl.ssid ? ` · Wi-Fi: ${escapeHtml(pl.ssid)}` : ''})`)
          .addTo(group);
      }
    }
  }, [places, showRadii, placeDraft?.id]);

  // Interactive Mouse-Draggable Place Geofence Draft (Center Pin + Edge Radius Handle)
  useEffect(() => {
    const map = mapRef.current;
    const group = draftLayerRef.current;
    if (!map || !group) return;

    if (!placeDraft) {
      group.clearLayers();
      draftCircleRef.current = null;
      draftCenterRef.current = null;
      draftHandleRef.current = null;
      didPanToDraftRef.current = false;
      return;
    }

    const color = safeHexColor(placeDraft.color);
    const radius = Math.max(10, Math.min(50000, Number(placeDraft.radius_m) || 250));
    const centerLatLng: [number, number] = [placeDraft.lat, placeDraft.lon];
    const edgeLatLng = offsetEastLatLng(placeDraft.lat, placeDraft.lon, radius);

    if (!draftCircleRef.current) {
      draftCircleRef.current = L.circle(centerLatLng, {
        radius,
        color,
        weight: 2.5,
        fillColor: color,
        fillOpacity: 0.18,
      }).addTo(group);

      const centerIcon = L.divIcon({
        className: 'place-pin-wrapper',
        html: `<div class="geofence-center-handle">✥ 중심 이동</div>`,
        iconSize: [0, 0],
      });
      const centerMarker = L.marker(centerLatLng, {
        icon: centerIcon,
        draggable: true,
        zIndexOffset: 1200,
      }).addTo(group);

      centerMarker.on('drag', () => {
        const pos = centerMarker.getLatLng();
        const cur = draftLatestRef.current;
        if (!cur) return;
        const r = Math.max(10, Math.min(50000, Number(cur.radius_m) || 250));
        draftCircleRef.current?.setLatLng(pos);
        draftHandleRef.current?.setLatLng(offsetEastLatLng(pos.lat, pos.lng, r));
      });

      centerMarker.on('dragend', () => {
        const pos = centerMarker.getLatLng();
        const cur = draftLatestRef.current;
        if (!cur || !onChangeDraftRef.current) return;
        onChangeDraftRef.current({
          ...cur,
          lat: Number(pos.lat.toFixed(6)),
          lon: Number(pos.lng.toFixed(6)),
        });
      });
      draftCenterRef.current = centerMarker;

      const makeHandleIcon = (r: number) =>
        L.divIcon({
          className: 'place-pin-wrapper',
          html: `<div class="geofence-radius-handle">↔ ${Math.round(r)}m</div>`,
          iconSize: [0, 0],
        });

      const handleMarker = L.marker(edgeLatLng, {
        icon: makeHandleIcon(radius),
        draggable: true,
        zIndexOffset: 1250,
      }).addTo(group);

      handleMarker.on('drag', () => {
        const pos = handleMarker.getLatLng();
        const cur = draftLatestRef.current;
        if (!cur) return;
        const dist = haversineMeters(cur.lat, cur.lon, pos.lat, pos.lng);
        const snapped = Math.max(10, Math.min(50000, Math.round(dist / 5) * 5));
        draftCircleRef.current?.setRadius(snapped);
        handleMarker.setIcon(makeHandleIcon(snapped));
      });

      handleMarker.on('dragend', () => {
        const pos = handleMarker.getLatLng();
        const cur = draftLatestRef.current;
        if (!cur || !onChangeDraftRef.current) return;
        const dist = haversineMeters(cur.lat, cur.lon, pos.lat, pos.lng);
        const snapped = Math.max(10, Math.min(50000, Math.round(dist / 5) * 5));
        onChangeDraftRef.current({
          ...cur,
          radius_m: snapped,
        });
      });
      draftHandleRef.current = handleMarker;

      if (!didPanToDraftRef.current) {
        didPanToDraftRef.current = true;
        map.flyTo(centerLatLng, Math.max(map.getZoom(), 15), { duration: 0.4 });
      }
    } else {
      draftCircleRef.current.setLatLng(centerLatLng);
      draftCircleRef.current.setRadius(radius);
      draftCircleRef.current.setStyle({ color, fillColor: color });
      draftCenterRef.current?.setLatLng(centerLatLng);
      draftHandleRef.current?.setLatLng(edgeLatLng);
      draftHandleRef.current?.setIcon(
        L.divIcon({
          className: 'place-pin-wrapper',
          html: `<div class="geofence-radius-handle">↔ ${Math.round(radius)}m</div>`,
          iconSize: [0, 0],
        })
      );
    }
  }, [placeDraft]);

  // Draw timeline route, stays (merged per place with total duration!), and points
  useEffect(() => {
    const map = mapRef.current;
    const group = layerGroupRef.current;
    if (!map || !group) return;
    group.clearLayers();

    if (!timeline) return;

    // 1. Optional raw points underlay
    if (showRaw && timeline.raw_points) {
      for (const rp of timeline.raw_points) {
        L.circleMarker([rp.lat, rp.lon], {
          radius: 3,
          color: '#64748b',
          weight: 1,
          fillColor: rp.ssid ? '#0072B2' : '#64748b',
          fillOpacity: 0.45,
        }).addTo(group);
      }
    }

    // 2. Clean polyline route (high-contrast blue, clearly visible for red-green colorblindness)
    if (showRoute && timeline.route.length > 1) {
      const latlngs: L.LatLngExpression[] = timeline.route.map((c) => [c.lat, c.lon]);
      L.polyline(latlngs, {
        color: '#0284c7',
        weight: 3.5,
        opacity: 0.85,
      }).addTo(group);
    }

    // Helper to build interactive popup DOM node for a single point
    const makePointPopup = (item: TimelineItem) => {
      const div = document.createElement('div');
      div.className = 'popup-box';

      const title = `<strong>이동 포인트</strong>${item.place_name ? ` · ${escapeHtml(item.place_name)}` : ''}`;
      const timeStr = formatDateTime(item.start_tst, timeZone);

      const wifiText =
        !readOnly && (item.ssid || item.bssid)
          ? `<div class="popup-wifi">
              Wi-Fi: <strong>${escapeHtml(item.ssid || '(숨김)')}</strong>
              ${item.bssid ? `<br/><span class="mono" style="font-size:10px;opacity:0.9">${escapeHtml(item.bssid)}</span>` : ''}
            </div>`
          : '';

      const ipText =
        !readOnly && item.client_ip
          ? `<div class="popup-ip">외부 IP: ${escapeHtml(item.client_ip)}</div>`
          : '';

      const metrics: string[] = [];
      if (item.acc !== undefined) metrics.push(`정확도 ±${Math.round(item.acc)}m`);
      if (item.alt !== undefined) metrics.push(`고도 ${Math.round(item.alt)}m`);
      if (item.batt !== undefined) metrics.push(`배터리 ${formatBatteryText(item.batt, item.bs)}`);
      if (item.vel !== undefined && item.vel > 0) metrics.push(`속도 ${item.vel.toFixed(1)}`);
      if (item.conn) metrics.push(connLabel(item.conn));

      const actionsHtml = readOnly
        ? ''
        : `<div class="popup-actions">
            <button class="popup-btn-sec geo-btn">${item.address ? '주소 재조회' : '주소 조회'}</button>
            <button class="popup-btn-pri place-btn">장소 규칙 추가</button>
          </div>`;

      div.innerHTML = `
        <div>${title}</div>
        <div class="popup-sub">${escapeHtml(timeStr)}</div>
        <div class="popup-coords">${item.lat.toFixed(6)}, ${item.lon.toFixed(6)}</div>
        ${metrics.length ? `<div class="popup-sub">${escapeHtml(metrics.join(' · '))}</div>` : ''}
        ${wifiText}
        ${ipText}
        <div class="popup-geo geo-slot">${item.address ? escapeHtml(item.address) : ''}</div>
        ${actionsHtml}
      `;

      if (!readOnly) {
        const geoBtn = div.querySelector('.geo-btn') as HTMLButtonElement | null;
        const geoSlot = div.querySelector('.geo-slot') as HTMLDivElement | null;
        geoBtn?.addEventListener('click', async () => {
          if (!geoSlot) return;
          geoSlot.textContent = '주소 조회 중...';
          try {
            const r = await api.reverseGeocode(item.lat, item.lon);
            geoSlot.textContent = r.label || '주소 정보 없음 (PHOTON_URL 확인)';
          } catch {
            geoSlot.textContent = '주소 조회 실패';
          }
        });

        const placeBtn = div.querySelector('.place-btn') as HTMLButtonElement | null;
        placeBtn?.addEventListener('click', () => {
          onCreatePlaceRef.current?.({
            lat: Number(item.lat.toFixed(6)),
            lon: Number(item.lon.toFixed(6)),
            ssid: item.ssid || '',
            bssid: item.bssid || '',
          });
        });
      }

      return div;
    };

    // Helper to build interactive popup for merged place stays (sums ALL visits at that place!)
    const makeMergedStayPopup = (stays: TimelineItem[]) => {
      const latest = stays[stays.length - 1];
      const totalDur = stays.reduce((acc, s) => acc + s.duration_sec, 0);
      const totalPts = stays.reduce((acc, s) => acc + s.point_count, 0);

      const ssidSet = new Set<string>();
      const bssidSet = new Set<string>();
      const ipSet = new Set<string>();
      if (!readOnly) {
        for (const s of stays) {
          if (s.ssid) ssidSet.add(s.ssid);
          s.ssids?.forEach((x) => ssidSet.add(x));
          if (s.bssid) bssidSet.add(s.bssid);
          s.bssids?.forEach((x) => bssidSet.add(x));
          if (s.client_ip) ipSet.add(s.client_ip);
          s.client_ips?.forEach((x) => ipSet.add(x));
        }
      }

      const wifiText =
        !readOnly && (ssidSet.size > 0 || bssidSet.size > 0)
          ? `<div class="popup-wifi">
              Wi-Fi: <strong>${escapeHtml(Array.from(ssidSet).join(', ') || '(숨김)')}</strong>
              ${bssidSet.size ? `<br/><span class="mono" style="font-size:10px;opacity:0.9">${escapeHtml(Array.from(bssidSet).slice(0, 3).join(', '))}</span>` : ''}
            </div>`
          : '';

      const ipText =
        !readOnly && ipSet.size > 0
          ? `<div class="popup-ip">외부 IP: ${escapeHtml(Array.from(ipSet).join(', '))}</div>`
          : '';

      const visitRows = stays
        .map(
          (s, i) => `<div class="popup-visit-row">
            <span class="mono">${stays.length > 1 ? `${i + 1}회 ` : ''}${escapeHtml(formatTime(s.start_tst, timeZone))}~${escapeHtml(formatTime(s.end_tst, timeZone))}</span>
            <strong>${escapeHtml(formatDuration(s.duration_sec))}</strong>
          </div>`
        )
        .join('');

      const div = document.createElement('div');
      div.className = 'popup-box';
      const autoBadge = latest.is_auto_stay
        ? `<span style="display:inline-block;margin-left:5px;padding:1px 6px;border-radius:999px;font-size:10px;background:rgba(100,116,139,0.16);color:#475569;font-weight:600;">자동 감지</span>`
        : '';
      const altMeta =
        latest.alt !== undefined
          ? ` · 고도 ${Math.round(latest.alt)}m`
          : '';
      const actionsHtml = readOnly
        ? ''
        : `<div class="popup-actions">
            <button class="popup-btn-sec geo-btn">${latest.address ? '주소 재조회' : '주소 조회'}</button>
            <button class="popup-btn-pri place-btn">${latest.is_auto_stay ? '장소 규칙으로 등록' : '새 장소 규칙'}</button>
          </div>`;

      div.innerHTML = `
        <div><strong>${escapeHtml(latest.place_name || '체류 장소')}</strong>${autoBadge}</div>
        <div class="popup-sub">총 체류 <strong>${escapeHtml(formatDuration(totalDur))}</strong> · ${stays.length}회 방문 · ${totalPts.toLocaleString()}개 포인트 합침${altMeta}</div>
        <div class="popup-coords">${latest.lat.toFixed(6)}, ${latest.lon.toFixed(6)}</div>
        <div class="popup-visits">${visitRows}</div>
        ${wifiText}
        ${ipText}
        <div class="popup-geo geo-slot">${latest.address ? escapeHtml(latest.address) : ''}</div>
        ${actionsHtml}
      `;

      if (!readOnly) {
        const geoBtn = div.querySelector('.geo-btn') as HTMLButtonElement | null;
        const geoSlot = div.querySelector('.geo-slot') as HTMLDivElement | null;
        geoBtn?.addEventListener('click', async () => {
          if (!geoSlot) return;
          geoSlot.textContent = '주소 조회 중...';
          try {
            const r = await api.reverseGeocode(latest.lat, latest.lon);
            geoSlot.textContent = r.label || '주소 정보 없음 (PHOTON_URL 확인)';
          } catch {
            geoSlot.textContent = '주소 조회 실패';
          }
        });

        const placeBtn = div.querySelector('.place-btn') as HTMLButtonElement | null;
        placeBtn?.addEventListener('click', () => {
          onCreatePlaceRef.current?.({
            lat: Number(latest.lat.toFixed(6)),
            lon: Number(latest.lon.toFixed(6)),
            ssid: Array.from(ssidSet)[0] || '',
            bssid: Array.from(bssidSet)[0] || '',
          });
        });
      }

      return div;
    };

    // 3. Points (Colorblind-safe Okabe-Ito inspired palette: Blue for Wi-Fi, Dark Slate for Mobile, Violet for Offline)
    if (showPoints) {
      const pointEntries: { item: TimelineItem; origIdx: number }[] = [];
      timeline.items.forEach((item, idx) => {
        if (item.kind === 'point') pointEntries.push({ item, origIdx: idx });
      });
      const maxDots = 3000;
      const stride = pointEntries.length > maxDots ? Math.ceil(pointEntries.length / maxDots) : 1;

      for (let i = 0; i < pointEntries.length; i += stride) {
        const { item, origIdx } = pointEntries[i];
        const hasWifi = Boolean(item.ssid || item.bssid) || item.conn === 'w' || item.conn === '1';
        const isMobile = item.conn === 'm' || item.conn === '0';
        const fillColor = hasWifi ? '#0072B2' : isMobile ? '#334155' : '#7c3aed';
        const marker = L.circleMarker([item.lat, item.lon], {
          radius: hasWifi ? 5.5 : 4,
          color: '#ffffff',
          weight: 1.5,
          fillColor,
          fillOpacity: 0.92,
        });
        marker.bindPopup(() => makePointPopup(item));
        marker.on('click', (e) => {
          L.DomEvent.stopPropagation(e);
          onSelectItemRef.current(item, itemKeyOf(item, origIdx));
        });
        marker.addTo(group);
      }
    }

    // 4. Collapsed Place Stays — MERGE all visits at the same place so total duration & count are shown cleanly!
    if (showPlaces) {
      const stayGroups = new Map<string, { stays: TimelineItem[]; lastOrigIdx: number }>();
      timeline.items.forEach((item, idx) => {
        if (item.kind !== 'stay') return;
        const groupKey =
          item.place_id !== undefined
            ? `place-${item.place_id}`
            : `auto|${item.lat.toFixed(4)}|${item.lon.toFixed(4)}`;
        const entry = stayGroups.get(groupKey);
        if (entry) {
          entry.stays.push(item);
          entry.lastOrigIdx = idx;
        } else {
          stayGroups.set(groupKey, { stays: [item], lastOrigIdx: idx });
        }
      });

      for (const { stays, lastOrigIdx } of stayGroups.values()) {
        const latest = stays[stays.length - 1];
        const totalDurSec = stays.reduce((acc, s) => acc + s.duration_sec, 0);
        const durText =
          stays.length > 1
            ? `총 ${formatDuration(totalDurSec)} (${stays.length}회)`
            : formatDuration(totalDurSec);
        const bg = safeHexColor(latest.place_color);
        const autoCls = latest.is_auto_stay ? ' auto-stay' : '';
        const icon = L.divIcon({
          className: 'place-pin-wrapper',
          html: `<div class="place-pin${autoCls}" style="background:${bg}">
            <span>${escapeHtml(latest.place_name || '방문 장소')}</span>
            <span class="place-pin-sub">${escapeHtml(durText)}</span>
          </div>`,
          iconSize: [0, 0],
        });
        const marker = L.marker([latest.lat, latest.lon], {
          icon,
          zIndexOffset: latest.is_auto_stay ? 420 : 500,
        });
        marker.bindPopup(() => makeMergedStayPopup(stays));
        marker.on('click', (e) => {
          L.DomEvent.stopPropagation(e);
          onSelectItemRef.current(latest, itemKeyOf(latest, lastOrigIdx));
        });
        marker.addTo(group);
      }
    }

    // Fit bounds only when the queried range/filter (fitKey) changes — never on in-place address updates or layer toggles
    if (lastFittedKeyRef.current !== fitKey) {
      if (timeline.route.length > 0) {
        const bounds = L.latLngBounds(timeline.route.map((c) => [c.lat, c.lon] as [number, number]));
        if (bounds.isValid()) {
          map.fitBounds(bounds, { padding: [45, 45], maxZoom: 16 });
          didAutoFitRef.current = true;
          lastFittedKeyRef.current = fitKey;
        }
      } else if (!didAutoFitRef.current && places.length > 0) {
        map.setView([places[0].lat, places[0].lon], 14);
        didAutoFitRef.current = true;
        lastFittedKeyRef.current = fitKey;
      }
    }
  }, [timeline, fitKey, showRoute, showPoints, showPlaces, showRaw, timeZone]);

  // Draw Colorblind-Safe High-Contrast Selected Point Beacon
  useEffect(() => {
    const group = selectedLayerRef.current;
    if (!group) return;
    group.clearLayers();
    if (!selectedTarget) return;

    const icon = L.divIcon({
      className: 'place-pin-wrapper',
      html: `<div class="selected-anchor">
        <div class="selected-pulse"></div>
        <div class="selected-crosshair"></div>
        <div class="selected-core"></div>
        <div class="selected-label">
          <span class="selected-badge-dot"></span>
          <span>${escapeHtml(selectedTarget.label)}</span>
          ${selectedTarget.sub ? `<span class="place-pin-sub" style="color:#fde047;">${escapeHtml(selectedTarget.sub)}</span>` : ''}
        </div>
      </div>`,
      iconSize: [0, 0],
    });
    L.marker([selectedTarget.lat, selectedTarget.lon], {
      icon,
      zIndexOffset: 900,
      interactive: false,
    }).addTo(group);
  }, [selectedTarget]);

  // Draw Pulsing Real-Time Live Location Marker (used in /sharing/:slug live view)
  useEffect(() => {
    const map = mapRef.current;
    const group = liveLayerRef.current;
    if (!map || !group) return;
    group.clearLayers();
    if (!liveMarker) return;

    if (liveMarker.acc && liveMarker.acc > 5 && liveMarker.acc <= 2000) {
      L.circle([liveMarker.lat, liveMarker.lon], {
        radius: liveMarker.acc,
        color: '#0284c7',
        weight: 1.5,
        fillColor: '#38bdf8',
        fillOpacity: 0.14,
        interactive: false,
      }).addTo(group);
    }

    const icon = L.divIcon({
      className: 'place-pin-wrapper',
      html: `<div class="live-anchor">
        <div class="live-pulse"></div>
        <div class="live-core"></div>
        <div class="live-badge">
          <span class="live-badge-dot"></span>
          <span>${escapeHtml(liveMarker.label)}</span>
          ${liveMarker.sub ? `<span class="place-pin-sub" style="opacity:0.9">${escapeHtml(liveMarker.sub)}</span>` : ''}
        </div>
      </div>`,
      iconSize: [0, 0],
    });
    L.marker([liveMarker.lat, liveMarker.lon], {
      icon,
      zIndexOffset: 950,
      interactive: false,
    }).addTo(group);

    if (!didAutoFitRef.current && (!timeline || timeline.route.length === 0)) {
      map.setView([liveMarker.lat, liveMarker.lon], 15);
      didAutoFitRef.current = true;
    }
  }, [liveMarker, timeline]);

  // Draw / smoothly update Playback marker + trail
  useEffect(() => {
    const map = mapRef.current;
    const group = probeLayerRef.current;
    if (!map || !group) return;

    if (!probeMarker) {
      group.clearLayers();
      probeMarkerRef.current = null;
      probeTrailRef.current = null;
      return;
    }

    // 1. Highlighted progress trail (High-contrast bright Amber-Orange)
    const trailCoords = probeMarker.trail && probeMarker.trail.length > 1 ? probeMarker.trail : [];
    if (trailCoords.length > 1) {
      if (!probeTrailRef.current) {
        probeTrailRef.current = L.polyline(trailCoords, {
          color: '#E69F00',
          weight: 5,
          opacity: 0.95,
        }).addTo(group);
      } else {
        probeTrailRef.current.setLatLngs(trailCoords);
      }
    } else if (probeTrailRef.current) {
      group.removeLayer(probeTrailRef.current);
      probeTrailRef.current = null;
    }

    // 2. Smooth moving pulsing circle + floating label
    const html = `<div class="playback-anchor">
      <div class="playback-ring ${probeMarker.isPlaying ? 'playing' : ''}"></div>
      <div class="playback-core"></div>
      <div class="probe-pin">
        <span class="probe-dot"></span>
        <span>${escapeHtml(probeMarker.label)}</span>
        <span class="place-pin-sub">${escapeHtml(probeMarker.sub)}</span>
      </div>
    </div>`;

    if (!probeMarkerRef.current) {
      const icon = L.divIcon({
        className: 'place-pin-wrapper',
        html,
        iconSize: [0, 0],
      });
      probeMarkerRef.current = L.marker([probeMarker.lat, probeMarker.lon], {
        icon,
        zIndexOffset: 1000,
        interactive: false,
      }).addTo(group);
    } else {
      probeMarkerRef.current.setLatLng([probeMarker.lat, probeMarker.lon]);
      probeMarkerRef.current.setIcon(
        L.divIcon({
          className: 'place-pin-wrapper',
          html,
          iconSize: [0, 0],
        })
      );
    }

    // 3. Optional smooth camera follow
    if (probeMarker.followCamera) {
      const now = performance.now();
      const bounds = map.getBounds().pad(-0.2);
      const outOfCenter = !bounds.contains([probeMarker.lat, probeMarker.lon]);
      if (outOfCenter || now - lastPanTsRef.current > 250) {
        map.panTo([probeMarker.lat, probeMarker.lon], {
          animate: true,
          duration: 0.25,
        });
        lastPanTsRef.current = now;
      }
    }
  }, [probeMarker]);

  // Focus pan/zoom when user clicks a sidebar item, table row, or Wi-Fi
  useEffect(() => {
    const map = mapRef.current;
    if (!map || !focusTarget) return;
    map.flyTo([focusTarget.lat, focusTarget.lon], focusTarget.zoom ?? 16, {
      duration: 0.45,
    });
  }, [focusTarget]);

  return (
    <div className={`map-wrap ${TILE_LAYERS[tileKey]?.tileClass ?? ''}`}>
      <div ref={containerRef} style={{ width: '100%', height: '100%' }} />
      {children}
      {!readOnly && (
        <div className="map-hint">
          지도 우클릭으로 새 장소 규칙 추가 · 포인트 클릭 시 Wi-Fi/IP/고도/주소 확인
        </div>
      )}
    </div>
  );
};

function safeHexColor(c?: string): string {
  return c && /^#[0-9a-fA-F]{6}$/.test(c) ? c : '#0072B2';
}

function escapeHtml(s: string): string {
  return s
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}
