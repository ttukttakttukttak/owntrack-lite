import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Archive,
  BarChart3,
  Battery,
  BatteryCharging,
  Calendar,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Circle,
  Clock,
  Copy,
  Crosshair,
  Database,
  Download,
  Edit3,
  ExternalLink,
  FileText,
  Globe,
  Layers,
  LogOut,
  Map as MapIcon,
  MapPin,
  Moon,
  Mountain,
  Navigation,
  Network,
  Pause,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Route,
  Search,
  Share2,
  Sparkles,
  Sun,
  Table2,
  Trash2,
  User,
  Wifi,
  X,
} from 'lucide-react';
import { api, type AuthStatus } from './api';
import { InsightsView } from './components/InsightsView';
import { LoginView } from './components/LoginView';
import {
  MapView,
  MAP_TILE_OPTIONS,
  isValidMapTileKey,
  type LiveMapMarker,
  type MapTileKey,
  type SelectedMapTarget,
} from './components/MapView';
import { PlaceModal, placeToDraft, type PlaceDraft } from './components/PlaceModal';
import { PointsTableView, itemKeyOf } from './components/PointsTableView';
import { ShareManagerModal } from './components/ShareManagerModal';
import { openEvidenceReport } from './report';
import type {
  Device,
  GeocodeBackfillStatus,
  OwnerLivePoint,
  Place,
  RawPoint,
  Stats,
  TimelineItem,
  TimelineResponse,
  WifiHistory,
  WifiNetwork,
} from './types';
import {
  TIMEZONE_OPTIONS,
  battStatusLabel,
  connLabel,
  dateTimeToUnix,
  formatBytes,
  formatDateInput,
  formatDateInputInTz,
  formatDateTime,
  formatDayHeader,
  formatDistance,
  formatDuration,
  formatRelativeAgo,
  formatTime,
  isChargingStatus,
  shiftDateStr,
} from './utils';

type PageKey = 'map' | 'points' | 'insights';
type TabKey = 'timeline' | 'places' | 'wifi';
type ThemeMode = 'light' | 'dark';
type MapPanel = 'none' | 'date' | 'layers';

interface ProbeMatch {
  item: TimelineItem;
  lat: number;
  lon: number;
  insideStay: boolean;
  deltaSec: number;
  trail: [number, number][];
}

const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
const TIME_RE = /^\d{2}:\d{2}$/;

function parseInitialRoute() {
  const path = window.location.pathname;
  const sp = new URLSearchParams(window.location.search);

  let page: PageKey = 'map';
  if (path === '/insights' || path.startsWith('/insights/')) page = 'insights';
  else if (path === '/points' || path.startsWith('/points/')) page = 'points';

  const today = formatDateInput(new Date());
  const qDate = sp.get('date');
  const qFrom = sp.get('from');
  const qTo = sp.get('to');
  const hasExplicitDate = Boolean(
    (qDate && DATE_RE.test(qDate)) || (qFrom && DATE_RE.test(qFrom))
  );

  let startDate = today;
  let endDate = today;
  if (qDate && DATE_RE.test(qDate)) {
    startDate = qDate;
    endDate = qDate;
  } else if (qFrom && DATE_RE.test(qFrom)) {
    startDate = qFrom;
    endDate = qTo && DATE_RE.test(qTo) ? qTo : qFrom;
  }

  const qStartTime = sp.get('start_time');
  const qEndTime = sp.get('end_time');
  const startTime = qStartTime && TIME_RE.test(qStartTime) ? qStartTime : '00:00';
  const endTime = qEndTime && TIME_RE.test(qEndTime) ? qEndTime : '23:59';

  const qTz = sp.get('tz');
  const timeZone =
    qTz && TIMEZONE_OPTIONS.some((t) => t.id === qTz) ? qTz : 'Asia/Seoul';

  const deviceId = Number(sp.get('device')) || 0;
  const wifiFilterId = Number(sp.get('wifi')) || 0;
  const insightsYear = Number(sp.get('year')) || 0;

  return {
    page,
    hasExplicitDate,
    startDate,
    endDate,
    startTime,
    endTime,
    timeZone,
    deviceId,
    wifiFilterId,
    insightsYear,
  };
}

function buildAppUrl(params: {
  page: PageKey;
  startDate: string;
  endDate: string;
  startTime: string;
  endTime: string;
  timeZone: string;
  deviceId: number;
  wifiFilterId: number;
  insightsYear: number;
}): string {
  const sp = new URLSearchParams();
  if (params.page === 'insights') {
    if (params.insightsYear > 0) sp.set('year', String(params.insightsYear));
    const qs = sp.toString();
    return qs ? `/insights?${qs}` : '/insights';
  }

  const basePath = params.page === 'points' ? '/points' : '/map';
  if (params.startDate === params.endDate) {
    sp.set('date', params.startDate);
  } else {
    sp.set('from', params.startDate);
    sp.set('to', params.endDate);
  }
  if (params.startTime !== '00:00') sp.set('start_time', params.startTime);
  if (params.endTime !== '23:59') sp.set('end_time', params.endTime);
  if (params.timeZone !== 'Asia/Seoul') sp.set('tz', params.timeZone);
  if (params.deviceId > 0) sp.set('device', String(params.deviceId));
  if (params.wifiFilterId > 0) sp.set('wifi', String(params.wifiFilterId));
  return `${basePath}?${sp.toString()}`;
}

function findInterpolatedProbe(items: TimelineItem[], targetTst: number): ProbeMatch | null {
  if (items.length === 0) return null;

  const trail: [number, number][] = [];
  let prev: TimelineItem | null = null;
  let next: TimelineItem | null = null;

  for (const it of items) {
    if (it.kind === 'stay' && targetTst >= it.start_tst && targetTst <= it.end_tst) {
      trail.push([it.lat, it.lon]);
      return {
        item: it,
        lat: it.lat,
        lon: it.lon,
        insideStay: true,
        deltaSec: 0,
        trail,
      };
    }
    if (it.end_tst <= targetTst) {
      trail.push([it.lat, it.lon]);
      prev = it;
    } else if (!next) {
      next = it;
      break;
    }
  }

  if (prev && next) {
    const gap = next.start_tst - prev.end_tst;
    if (gap > 0 && gap <= 1800) {
      const ratio = Math.min(1, Math.max(0, (targetTst - prev.end_tst) / gap));
      const lat = prev.lat + (next.lat - prev.lat) * ratio;
      const lon = prev.lon + (next.lon - prev.lon) * ratio;
      trail.push([lat, lon]);
      const dPrev = targetTst - prev.end_tst;
      const dNext = next.start_tst - targetTst;
      const closest = dPrev <= dNext ? prev : next;
      return {
        item: closest,
        lat,
        lon,
        insideStay: false,
        deltaSec: Math.min(dPrev, dNext),
        trail,
      };
    }
    const dPrev = targetTst - prev.end_tst;
    const dNext = next.start_tst - targetTst;
    const closest = dPrev <= dNext ? prev : next;
    return {
      item: closest,
      lat: closest.lat,
      lon: closest.lon,
      insideStay: false,
      deltaSec: Math.min(dPrev, dNext),
      trail,
    };
  }

  const single = prev || next!;
  return {
    item: single,
    lat: single.lat,
    lon: single.lon,
    insideStay: false,
    deltaSec: Math.min(Math.abs(targetTst - single.start_tst), Math.abs(targetTst - single.end_tst)),
    trail,
  };
}

function getInitialTheme(): ThemeMode {
  try {
    const saved = localStorage.getItem('owntrack_theme');
    if (saved === 'dark' || saved === 'light') return saved;
  } catch {
    // ignore
  }
  return 'light';
}

function getInitialTileKey(): MapTileKey {
  try {
    const saved = localStorage.getItem('owntrack_map_tile');
    if (saved === 'dark' || saved === 'carto_dark' || saved === 'esri_dark') return 'dark_ko';
    if (saved === 'carto_voyager' || saved === 'esri_light') return 'minimal_light';
    if (isValidMapTileKey(saved)) return saved;
  } catch {
    // ignore
  }
  return 'osm';
}

export const App: React.FC = () => {
  const init = useMemo(() => parseInitialRoute(), []);

  const [theme, setTheme] = useState<ThemeMode>(getInitialTheme);
  const [tileKey, setTileKey] = useState<MapTileKey>(getInitialTileKey);
  const [auth, setAuth] = useState<AuthStatus | null>(null);

  const [page, setPage] = useState<PageKey>(init.page);
  const [insightsYear, setInsightsYear] = useState<number>(init.insightsYear);
  const [timeZone, setTimeZone] = useState<string>(init.timeZone);
  const [startDate, setStartDate] = useState<string>(init.startDate);
  const [startTime, setStartTime] = useState<string>(init.startTime);
  const [endDate, setEndDate] = useState<string>(init.endDate);
  const [endTime, setEndTime] = useState<string>(init.endTime);

  const [deviceId, setDeviceId] = useState<number>(init.deviceId);
  const [wifiFilterId, setWifiFilterId] = useState<number>(init.wifiFilterId);
  const [maxAcc, setMaxAcc] = useState<number>(150);
  const [collapse, setCollapse] = useState<boolean>(true);
  const [autoStay, setAutoStay] = useState<boolean>(true);
  const [smoothSpikes, setSmoothSpikes] = useState<boolean>(true);
  const [showRoute, setShowRoute] = useState<boolean>(true);
  const [showPoints, setShowPoints] = useState<boolean>(true);
  const [showPlaces, setShowPlaces] = useState<boolean>(true);
  const [showRaw, setShowRaw] = useState<boolean>(false);
  const [showRadii, setShowRadii] = useState<boolean>(true);

  // Live latest-point auto-refresh & floating LIVE card
  const [livePoint, setLivePoint] = useState<OwnerLivePoint | null>(null);
  const [liveNowSec, setLiveNowSec] = useState<number>(() => Math.floor(Date.now() / 1000));
  const [liveAutoRefresh, setLiveAutoRefresh] = useState<boolean>(true);
  const [liveCardOpen, setLiveCardOpen] = useState<boolean>(true);
  const [copiedLiveCoords, setCopiedLiveCoords] = useState<boolean>(false);
  const lastLiveTstRef = useRef<number>(0);

  // Floating map panels & export menu
  const [mapPanel, setMapPanel] = useState<MapPanel>('none');
  const [exportMenuOpen, setExportMenuOpen] = useState<boolean>(false);
  const [shareModalOpen, setShareModalOpen] = useState<boolean>(false);
  const exportMenuRef = useRef<HTMLDivElement | null>(null);
  const [geoBackfill, setGeoBackfill] = useState<GeocodeBackfillStatus | null>(null);
  const [geoBackfillBusy, setGeoBackfillBusy] = useState<boolean>(false);

  // Bottom floating playback bar
  const [probeOpen, setProbeOpen] = useState<boolean>(false);
  const [probeTst, setProbeTst] = useState<number>(0);
  const [isPlaying, setIsPlaying] = useState<boolean>(false);
  const [playSpeed, setPlaySpeed] = useState<number>(600);
  const [followCamera, setFollowCamera] = useState<boolean>(true);
  const [skipStays, setSkipStays] = useState<boolean>(true);

  // Collapsible sidebars
  const [mobileSidebarCollapsed, setMobileSidebarCollapsed] = useState<boolean>(true);
  const [desktopSidebarCollapsed, setDesktopSidebarCollapsed] = useState<boolean>(false);

  const [tab, setTab] = useState<TabKey>('timeline');
  const [stats, setStats] = useState<Stats | null>(null);
  const [devices, setDevices] = useState<Device[]>([]);
  const [places, setPlaces] = useState<Place[]>([]);
  const [timeline, setTimeline] = useState<TimelineResponse | null>(null);
  const [timelineFitKey, setTimelineFitKey] = useState<string>('');
  const [timelineLoadSeq, setTimelineLoadSeq] = useState<number>(0);
  const koCheckedKeysRef = useRef<Set<string>>(new Set());
  const timelineRef = useRef<TimelineResponse | null>(null);
  timelineRef.current = timeline;
  const [allWifis, setAllWifis] = useState<WifiNetwork[]>([]);
  const [wifiQuery, setWifiQuery] = useState<string>('');
  const [expandedWifiCardKey, setExpandedWifiCardKey] = useState<string | null>(null);
  const [selectedWifiHistory, setSelectedWifiHistory] = useState<WifiHistory | null>(null);
  const [wifiHistoryLoading, setWifiHistoryLoading] = useState<boolean>(false);
  const [loading, setLoading] = useState<boolean>(false);
  const [error, setError] = useState<string>('');
  const [onlyWifiTimeline, setOnlyWifiTimeline] = useState<boolean>(false);

  const [selectedItemKey, setSelectedItemKey] = useState<string | null>(null);
  const [selectedTarget, setSelectedTarget] = useState<SelectedMapTarget | null>(null);
  const [focusTarget, setFocusTarget] = useState<{
    lat: number;
    lon: number;
    zoom?: number;
    ts: number;
  } | null>(null);
  const [modalDraft, setModalDraft] = useState<PlaceDraft | null>(null);
  const [didInitDate, setDidInitDate] = useState<boolean>(init.hasExplicitDate);

  // Close export dropdown on outside click
  useEffect(() => {
    if (!exportMenuOpen) return;
    const onDocClick = (e: MouseEvent) => {
      if (exportMenuRef.current && !exportMenuRef.current.contains(e.target as Node)) {
        setExportMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    return () => document.removeEventListener('mousedown', onDocClick);
  }, [exportMenuOpen]);

  // Apply light/dark UI theme only (keep user's selected map tile unchanged)
  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
    try {
      localStorage.setItem('owntrack_theme', theme);
    } catch {
      // ignore
    }
  }, [theme]);

  useEffect(() => {
    try {
      localStorage.setItem('owntrack_map_tile', tileKey);
    } catch {
      // ignore
    }
  }, [tileKey]);

  const toggleTheme = () => setTheme((t) => (t === 'light' ? 'dark' : 'light'));

  // Sync clean URL (/map?date=2026-11-27, /points?date=..., /insights?year=...)
  useEffect(() => {
    if (!didInitDate && page !== 'insights') return;
    const nextUrl = buildAppUrl({
      page,
      startDate,
      endDate,
      startTime,
      endTime,
      timeZone,
      deviceId,
      wifiFilterId,
      insightsYear,
    });
    const curUrl = window.location.pathname + window.location.search;
    if (curUrl !== nextUrl) {
      window.history.replaceState(null, '', nextUrl);
    }
  }, [
    didInitDate,
    page,
    startDate,
    endDate,
    startTime,
    endTime,
    timeZone,
    deviceId,
    wifiFilterId,
    insightsYear,
  ]);

  // Browser Back / Forward navigation support
  useEffect(() => {
    const onPopState = () => {
      const parsed = parseInitialRoute();
      setPage(parsed.page);
      setInsightsYear(parsed.insightsYear);
      if (parsed.hasExplicitDate) {
        setStartDate(parsed.startDate);
        setEndDate(parsed.endDate);
        setStartTime(parsed.startTime);
        setEndTime(parsed.endTime);
      }
      setTimeZone(parsed.timeZone);
      setDeviceId(parsed.deviceId);
      setWifiFilterId(parsed.wifiFilterId);
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, []);

  const navigatePage = (nextPage: PageKey, extra?: { year?: number }) => {
    const nextYear = extra?.year !== undefined ? extra.year : insightsYear;
    if (extra?.year !== undefined) setInsightsYear(extra.year);
    setPage(nextPage);
    setMapPanel('none');
    setExportMenuOpen(false);
    const nextUrl = buildAppUrl({
      page: nextPage,
      startDate,
      endDate,
      startTime,
      endTime,
      timeZone,
      deviceId,
      wifiFilterId,
      insightsYear: nextYear,
    });
    if (window.location.pathname + window.location.search !== nextUrl) {
      window.history.pushState(null, '', nextUrl);
    }
  };

  const { fromUnix, toUnix } = useMemo(() => {
    const f = dateTimeToUnix(startDate, startTime, timeZone, false);
    const t = dateTimeToUnix(endDate, endTime, timeZone, true);
    return f <= t ? { fromUnix: f, toUnix: t } : { fromUnix: t, toUnix: f };
  }, [startDate, startTime, endDate, endTime, timeZone]);

  useEffect(() => {
    api
      .getAuthMe()
      .then(setAuth)
      .catch(() =>
        setAuth({ auth_enabled: false, authenticated: true, user: '', auth_mode: 'none' })
      );
  }, []);

  const loadMeta = useCallback(async () => {
    if (!auth?.authenticated) return;
    try {
      const [st, devs, pls] = await Promise.all([
        api.getStats(),
        api.getDevices(),
        api.getPlaces(),
      ]);
      setStats(st);
      setDevices(devs);
      setPlaces(pls);
      if (!didInitDate && st.last_tst > 0) {
        const latestDay = formatDateInputInTz(st.last_tst, timeZone);
        setStartDate(latestDay);
        setEndDate(latestDay);
        setStartTime('00:00');
        setEndTime('23:59');
        setDidInitDate(true);
      } else if (!didInitDate) {
        setDidInitDate(true);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : '초기 데이터 로드 실패');
    }
  }, [auth?.authenticated, didInitDate, timeZone]);

  useEffect(() => {
    void loadMeta();
  }, [loadMeta]);

  // Poll geocode Korean batch backfill status when export menu is open or while running
  useEffect(() => {
    if (!auth?.authenticated) return;
    if (!exportMenuOpen && !geoBackfill?.running) return;
    let cancelled = false;
    const fetchStatus = () => {
      api
        .getGeocodeBackfillStatus()
        .then((st) => {
          if (!cancelled) setGeoBackfill(st);
        })
        .catch(() => {});
    };
    fetchStatus();
    const id = window.setInterval(fetchStatus, geoBackfill?.running ? 2500 : 8000);
    return () => {
      cancelled = true;
      window.clearInterval(id);
    };
  }, [auth?.authenticated, exportMenuOpen, geoBackfill?.running]);

  const loadTimeline = useCallback(async (opts?: { silent?: boolean }) => {
    if (!auth?.authenticated) return;
    if (!opts?.silent) {
      setLoading(true);
      setError('');
    }
    try {
      const data = await api.getTimeline({
        from: fromUnix,
        to: toUnix,
        deviceId,
        wifiId: wifiFilterId,
        maxAcc,
        collapse,
        autoStay,
        smooth: smoothSpikes,
        raw: showRaw || page === 'points',
      });
      setTimeline(data);
      if (!opts?.silent) {
        setTimelineFitKey(`${fromUnix}:${toUnix}:${deviceId}:${wifiFilterId}`);
      }
      setTimelineLoadSeq((n) => n + 1);
    } catch (e) {
      if (!opts?.silent) {
        setError(e instanceof Error ? e.message : '타임라인 조회 실패');
      }
    } finally {
      if (!opts?.silent) {
        setLoading(false);
      }
    }
  }, [auth?.authenticated, fromUnix, toUnix, deviceId, wifiFilterId, maxAcc, collapse, autoStay, smoothSpikes, showRaw, page]);

  useEffect(() => {
    if (!didInitDate) return;
    void loadTimeline();
  }, [didInitDate, loadTimeline]);

  // Keep relative "N초 전" timestamp ticking smoothly
  useEffect(() => {
    const id = window.setInterval(() => setLiveNowSec(Math.floor(Date.now() / 1000)), 10000);
    return () => window.clearInterval(id);
  }, []);

  // Automatically poll latest live point every 15s (and refresh timeline silently when a new point arrives)
  const fetchLive = useCallback(async () => {
    if (!auth?.authenticated) return null;
    try {
      const res = await api.getLive(deviceId);
      setLiveNowSec(res.server_time || Math.floor(Date.now() / 1000));
      setLivePoint(res.latest);
      if (res.latest) {
        const prevTst = lastLiveTstRef.current;
        lastLiveTstRef.current = res.latest.tst;
        if (prevTst > 0 && res.latest.tst > prevTst) {
          setStats((prev) =>
            prev ? { ...prev, last_tst: Math.max(prev.last_tst, res.latest!.tst) } : prev
          );
          if (res.latest.tst >= fromUnix && res.latest.tst <= toUnix) {
            void loadTimeline({ silent: true });
          }
        }
      }
      return res.latest;
    } catch {
      return null;
    }
  }, [auth?.authenticated, deviceId, fromUnix, toUnix, loadTimeline]);

  useEffect(() => {
    if (!auth?.authenticated) return;
    lastLiveTstRef.current = 0;
    void fetchLive();
    if (!liveAutoRefresh) return;

    const id = window.setInterval(() => {
      if (!document.hidden) {
        void fetchLive();
      }
    }, 15000);
    const onVis = () => {
      if (!document.hidden) {
        void fetchLive();
      }
    };
    document.addEventListener('visibilitychange', onVis);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', onVis);
    };
  }, [auth?.authenticated, liveAutoRefresh, fetchLive]);

  const handleGoToCurrentLocation = useCallback(async () => {
    setMapPanel('none');
    setLiveCardOpen(true);
    if (livePoint) {
      setFocusTarget({
        lat: livePoint.lat,
        lon: livePoint.lon,
        zoom: 16,
        ts: Date.now(),
      });
    }
    const fresh = await fetchLive();
    if (fresh) {
      setFocusTarget({
        lat: fresh.lat,
        lon: fresh.lon,
        zoom: 16,
        ts: Date.now(),
      });
    }
  }, [livePoint, fetchLive]);

  const copyLiveCoords = async () => {
    if (!livePoint) return;
    const txt = `${livePoint.lat.toFixed(6)}, ${livePoint.lon.toFixed(6)}`;
    try {
      await navigator.clipboard.writeText(txt);
    } catch {
      // ignore
    }
    setCopiedLiveCoords(true);
    window.setTimeout(() => setCopiedLiveCoords(false), 1800);
  };

  const mainLiveMarker: LiveMapMarker | null = useMemo(() => {
    if (!livePoint) return null;
    return {
      lat: livePoint.lat,
      lon: livePoint.lon,
      label: livePoint.place_name || 'LIVE 현재 위치',
      sub: formatRelativeAgo(livePoint.tst, liveNowSec),
      acc: livePoint.acc,
    };
  }, [livePoint, liveNowSec]);

  // Live-upgrade visible non-Hangul (English/missing) addresses in the sidebar & auto-stays to Korean
  useEffect(() => {
    const tl = timelineRef.current;
    if (!tl || tl.items.length === 0) return;

    const isCleanKoreanAddr = (s?: string) => {
      const t = (s || '').trim();
      if (!t || !/[가-힣]/.test(t)) return false;
      if (/^[A-Za-z]/.test(t)) return false;
      if (/(?:^|\s)[a-z]+-(?:do|si|gu|gun|dong|eup|myeon|ri|ro|gil|chome)\b/i.test(t)) return false;
      return true;
    };
    const gridKeyOf = (lat: number, lon: number) => `${lat.toFixed(4)},${lon.toFixed(4)}`;

    const candidates: Array<{ key: string; lat: number; lon: number }> = [];
    const seen = new Set<string>();
    const addCandidate = (it: TimelineItem) => {
      const k = gridKeyOf(it.lat, it.lon);
      if (seen.has(k) || koCheckedKeysRef.current.has(k)) return;
      if (isCleanKoreanAddr(it.address)) return;
      if (!it.address && it.kind !== 'stay') return;
      seen.add(k);
      candidates.push({ key: k, lat: it.lat, lon: it.lon });
    };

    // Priority 1: Stays (newest first)
    for (let i = tl.items.length - 1; i >= 0 && candidates.length < 15; i--) {
      if (tl.items[i].kind === 'stay') addCandidate(tl.items[i]);
    }
    // Priority 2: Top visible sidebar items (newest first)
    for (let i = tl.items.length - 1; i >= Math.max(0, tl.items.length - 60) && candidates.length < 15; i--) {
      addCandidate(tl.items[i]);
    }
    if (candidates.length === 0) return;

    let cancelled = false;
    const shortAutoName = (addr: string) => {
      const parts = addr.trim().split(/\s+/).filter(Boolean);
      if (parts.length === 0) return '방문 장소';
      if (parts.length >= 2) {
        const s = `${parts[parts.length - 2]} ${parts[parts.length - 1]}`;
        if (s.length <= 20) return s;
      }
      const last = parts[parts.length - 1];
      return last.length > 18 ? `${last.slice(0, 18)}…` : last;
    };

    (async () => {
      for (const c of candidates) {
        if (cancelled) break;
        koCheckedKeysRef.current.add(c.key);
        try {
          const g = await api.reverseGeocode(c.lat, c.lon);
          if (cancelled || !g.label) continue;
          setTimeline((prev) => {
            if (!prev) return prev;
            let changed = false;
            const nextItems = prev.items.map((it) => {
              if (gridKeyOf(it.lat, it.lon) !== c.key) return it;
              if (it.address === g.label) return it;
              changed = true;
              return {
                ...it,
                address: g.label,
                place_name: it.is_auto_stay ? shortAutoName(g.label) : it.place_name,
              };
            });
            return changed ? { ...prev, items: nextItems } : prev;
          });
        } catch {
          // ignore transient geocode errors
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [timelineLoadSeq]);

  // Keep probeTst clamped within queried range; stop playback on range change
  useEffect(() => {
    setIsPlaying(false);
    if (!probeOpen) return;
    if (probeTst < fromUnix || probeTst > toUnix) {
      const start = timeline?.items.length ? timeline.items[0].start_tst : fromUnix;
      setProbeTst(start);
    }
  }, [probeOpen, fromUnix, toUnix]);

  // Smooth 60fps playback animation loop
  useEffect(() => {
    if (!isPlaying || !timeline || timeline.items.length === 0) return;

    const minTst = timeline.items[0].start_tst;
    const maxTst = timeline.items[timeline.items.length - 1].end_tst;
    if (maxTst <= minTst) {
      setIsPlaying(false);
      return;
    }

    let rafId = 0;
    let lastNow = performance.now();

    const step = (now: number) => {
      const dtSec = Math.min((now - lastNow) / 1000, 0.1);
      lastNow = now;

      setProbeTst((cur) => {
        let speed = playSpeed;
        if (skipStays) {
          const activeStay = timeline.items.find(
            (it) =>
              it.kind === 'stay' &&
              cur >= it.start_tst &&
              cur < it.end_tst &&
              it.duration_sec > 300
          );
          if (activeStay) {
            speed = Math.max(playSpeed * 8, activeStay.duration_sec / 1.5);
          }
        }
        const next = cur + dtSec * speed;
        if (next >= maxTst) {
          setIsPlaying(false);
          return maxTst;
        }
        return next;
      });

      rafId = requestAnimationFrame(step);
    };

    rafId = requestAnimationFrame(step);
    return () => cancelAnimationFrame(rafId);
  }, [isPlaying, playSpeed, skipStays, timeline]);

  useEffect(() => {
    if (tab !== 'wifi') return;
    const t = setTimeout(() => {
      api
        .getWifis(wifiQuery, 200)
        .then(setAllWifis)
        .catch(() => {});
    }, 150);
    return () => clearTimeout(t);
  }, [tab, wifiQuery]);

  const shiftRangeDays = (deltaDays: number) => {
    setStartDate((d) => shiftDateStr(d, deltaDays));
    setEndDate((d) => shiftDateStr(d, deltaDays));
  };

  const applyDaySpan = (days: number) => {
    const baseEnd = endDate;
    setStartDate(shiftDateStr(baseEnd, -(days - 1)));
    setStartTime('00:00');
    setEndTime('23:59');
  };

  const applyTimePreset = (sTime: string, eTime: string) => {
    setStartTime(sTime);
    setEndTime(eTime);
  };

  const jumpToLatest = () => {
    const day =
      stats && stats.last_tst > 0
        ? formatDateInputInTz(stats.last_tst, timeZone)
        : formatDateInput(new Date());
    setStartDate(day);
    setEndDate(day);
    setStartTime('00:00');
    setEndTime('23:59');
  };

  const jumpToSingleDay = (tst: number) => {
    const day = formatDateInputInTz(tst, timeZone);
    setStartDate(day);
    setEndDate(day);
    setStartTime('00:00');
    setEndTime('23:59');
  };

  const openNewPlaceModal = (preset?: {
    lat: number;
    lon: number;
    ssid: string;
    bssid: string;
    name?: string;
  }) => {
    setMapPanel('none');
    setMobileSidebarCollapsed(true);
    setPage('map');
    setModalDraft({
      name: preset?.name || '',
      lat: preset?.lat ?? 37.5665,
      lon: preset?.lon ?? 126.978,
      radius_m: 250,
      ssid: preset?.ssid || '',
      bssid: preset?.bssid || '',
      match_mode: preset?.ssid || preset?.bssid ? 'wifi_and_radius' : 'radius_only',
      color: '#0072B2',
      priority: 10,
    });
  };

  const handleSavePlace = async (draft: PlaceDraft) => {
    const payload = {
      name: draft.name,
      lat: draft.lat,
      lon: draft.lon,
      radius_m: draft.radius_m,
      ssid: draft.ssid,
      bssid: draft.bssid,
      match_mode: draft.match_mode,
      color: draft.color,
      priority: draft.priority,
    };
    if (draft.id) {
      await api.updatePlace(draft.id, payload);
    } else {
      await api.createPlace(payload);
    }
    const pls = await api.getPlaces();
    setPlaces(pls);
    await loadTimeline();
  };

  const handleDeletePlace = async (id: number, name: string) => {
    if (!confirm(`"${name}" 장소 규칙을 삭제할까요? (원본 위치 데이터는 유지됩니다)`)) return;
    await api.deletePlace(id);
    const pls = await api.getPlaces();
    setPlaces(pls);
    await loadTimeline();
  };

  const handleSelectTimelineItem = useCallback(
    (item: TimelineItem, key: string, shouldFly = true) => {
      setSelectedItemKey(key);
      const label =
        item.kind === 'stay'
          ? `선택 · ${item.place_name || '체류 장소'}`
          : `선택 · ${formatTime(item.start_tst, timeZone)}`;
      const sub =
        item.kind === 'stay'
          ? `${formatTime(item.start_tst, timeZone)}~${formatTime(item.end_tst, timeZone)}`
          : item.ssid
            ? `Wi-Fi: ${item.ssid}`
            : item.place_name || connLabel(item.conn);
      setSelectedTarget({
        lat: item.lat,
        lon: item.lon,
        label,
        sub,
      });
      if (shouldFly) {
        setFocusTarget({
          lat: item.lat,
          lon: item.lon,
          zoom: item.kind === 'stay' ? 16 : 17,
          ts: Date.now(),
        });
      }
    },
    [timeZone]
  );

  const handleSelectRawPoint = useCallback(
    (pt: RawPoint, key: string) => {
      setSelectedItemKey(key);
      setSelectedTarget({
        lat: pt.lat,
        lon: pt.lon,
        label: `선택 · ${formatTime(pt.tst, timeZone)}`,
        sub: pt.ssid
          ? `Wi-Fi: ${pt.ssid}`
          : pt.alt !== undefined
            ? `고도 ${Math.round(pt.alt)}m · ${connLabel(pt.conn)}`
            : connLabel(pt.conn),
      });
      setFocusTarget({
        lat: pt.lat,
        lon: pt.lon,
        zoom: 17,
        ts: Date.now(),
      });
    },
    [timeZone]
  );

  const handleSelectWifi = async (
    cardKey: string,
    wifiId: number,
    fallbackLat?: number,
    fallbackLon?: number,
    fallbackSsid?: string
  ) => {
    if (expandedWifiCardKey === cardKey) {
      setExpandedWifiCardKey(null);
      setSelectedWifiHistory(null);
      setSelectedItemKey(null);
      setSelectedTarget(null);
      return;
    }

    setExpandedWifiCardKey(cardKey);
    setSelectedWifiHistory(null);
    setWifiHistoryLoading(true);
    setSelectedItemKey(cardKey);
    if (fallbackLat !== undefined && fallbackLon !== undefined) {
      setSelectedTarget({
        lat: fallbackLat,
        lon: fallbackLon,
        label: `Wi-Fi · ${fallbackSsid || '(SSID 없음)'}`,
        sub: '최신 위치',
      });
      setFocusTarget({
        lat: fallbackLat,
        lon: fallbackLon,
        zoom: 16,
        ts: Date.now(),
      });
    }
    try {
      const hist = await api.getWifiHistory(wifiId, 150);
      setSelectedWifiHistory(hist);
      if (hist.latest_lat !== undefined && hist.latest_lon !== undefined) {
        setSelectedTarget({
          lat: hist.latest_lat,
          lon: hist.latest_lon,
          label: `Wi-Fi · ${hist.wifi.ssid || '(SSID 없음)'}`,
          sub: hist.latest_tst ? `최신 ${formatDateTime(hist.latest_tst, timeZone)}` : '최신 위치',
        });
        setFocusTarget({
          lat: hist.latest_lat,
          lon: hist.latest_lon,
          zoom: 16,
          ts: Date.now(),
        });
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Wi-Fi 연결 이력 조회 실패');
    } finally {
      setWifiHistoryLoading(false);
    }
  };

  const renderInlineWifiHistory = () => (
    <div className="wifi-inline-detail" onClick={(e) => e.stopPropagation()}>
      {wifiHistoryLoading && !selectedWifiHistory ? (
        <div style={{ fontSize: 11, color: 'var(--muted)' }}>
          연결 이력과 최신 위치를 불러오는 중...
        </div>
      ) : selectedWifiHistory ? (
        <>
          <div style={{ fontSize: 11, color: 'var(--muted)', lineHeight: 1.5 }}>
            최초: <span className="mono">{formatDateTime(selectedWifiHistory.wifi.first_seen, timeZone)}</span>
            <br />
            최근: <span className="mono">{formatDateTime(selectedWifiHistory.wifi.last_seen, timeZone)}</span>
          </div>

          {selectedWifiHistory.latest_lat !== undefined &&
            selectedWifiHistory.latest_lon !== undefined && (
              <div
                style={{
                  fontSize: 11,
                  background: 'var(--panel-alt)',
                  border: '1px solid var(--border)',
                  borderRadius: 7,
                  padding: '6px 8px',
                }}
              >
                <div style={{ fontWeight: 700, marginBottom: 2 }}>최신 기록 위치</div>
                {selectedWifiHistory.latest_address && (
                  <div className="addr-line" style={{ marginBottom: 2 }}>
                    {selectedWifiHistory.latest_address}
                  </div>
                )}
                <div className="mono" style={{ fontSize: 11, color: 'var(--muted)' }}>
                  {selectedWifiHistory.latest_lat.toFixed(6)},{' '}
                  {selectedWifiHistory.latest_lon.toFixed(6)}
                </div>
                <div style={{ display: 'flex', gap: 5, marginTop: 6 }}>
                  <button
                    className="btn mini"
                    onClick={() => {
                      const lat = selectedWifiHistory.latest_lat!;
                      const lon = selectedWifiHistory.latest_lon!;
                      setSelectedTarget({
                        lat,
                        lon,
                        label: `Wi-Fi · ${selectedWifiHistory.wifi.ssid || '(SSID 없음)'}`,
                        sub: '최신 위치',
                      });
                      setFocusTarget({ lat, lon, zoom: 17, ts: Date.now() });
                    }}
                  >
                    <MapPin size={11} />
                    최신 위치로
                  </button>
                  <button
                    className="btn mini primary"
                    onClick={() =>
                      openNewPlaceModal({
                        lat: Number(selectedWifiHistory.latest_lat!.toFixed(6)),
                        lon: Number(selectedWifiHistory.latest_lon!.toFixed(6)),
                        ssid: selectedWifiHistory.wifi.ssid,
                        bssid: selectedWifiHistory.wifi.bssid,
                        name: selectedWifiHistory.wifi.ssid || '',
                      })
                    }
                  >
                    + 장소 등록
                  </button>
                </div>
              </div>
            )}

          <div style={{ fontSize: 11, fontWeight: 700, color: 'var(--accent)' }}>
            연결 날짜 · 시간 기록 ({selectedWifiHistory.sessions.length}회
            {selectedWifiHistory.truncated ? '+' : ''})
          </div>

          <div className="wifi-session-list">
            {selectedWifiHistory.sessions.length === 0 ? (
              <div style={{ fontSize: 11, color: 'var(--muted)' }}>
                연결 세션 기록이 없습니다.
              </div>
            ) : (
              selectedWifiHistory.sessions.map((s, idx) => (
                <div
                  key={`${s.start_tst}-${idx}`}
                  className="wifi-session-row"
                  onClick={() => {
                    setSelectedTarget({
                      lat: s.lat,
                      lon: s.lon,
                      label: `Wi-Fi · ${selectedWifiHistory.wifi.ssid || '(숨김)'}`,
                      sub: formatDateTime(s.end_tst, timeZone),
                    });
                    setFocusTarget({
                      lat: s.lat,
                      lon: s.lon,
                      zoom: 17,
                      ts: Date.now(),
                    });
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      gap: 6,
                    }}
                  >
                    <strong style={{ fontSize: 11 }}>
                      {formatDayHeader(s.end_tst, timeZone)}
                    </strong>
                    <button
                      className="btn mini"
                      onClick={(e) => {
                        e.stopPropagation();
                        jumpToSingleDay(s.end_tst);
                        setTab('timeline');
                      }}
                      title="이 날짜의 전체 이동 기록 보기"
                    >
                      <Calendar size={10} />
                      날짜 이동
                    </button>
                  </div>
                  <div
                    className="mono"
                    style={{ fontSize: 11, color: 'var(--text-secondary)', marginTop: 2 }}
                  >
                    {formatTime(s.start_tst, timeZone)} ~ {formatTime(s.end_tst, timeZone)} (
                    {formatDuration(s.duration_sec)} · {s.point_count}pt)
                  </div>
                  {s.address && (
                    <div className="addr-line" style={{ marginTop: 2, marginBottom: 0 }}>
                      {s.address}
                    </div>
                  )}
                  {s.client_ip && (
                    <div className="mono" style={{ fontSize: 10, color: 'var(--muted)', marginTop: 2 }}>
                      IP: {s.client_ip}
                    </div>
                  )}
                </div>
              ))
            )}
          </div>
        </>
      ) : null}
    </div>
  );

  const probeMatch = useMemo(() => {
    if (!probeOpen || !timeline || probeTst <= 0) return null;
    return findInterpolatedProbe(timeline.items, probeTst);
  }, [probeOpen, timeline, probeTst]);

  const probeMarker = useMemo(() => {
    if (!probeMatch) return null;
    const it = probeMatch.item;
    const timeLabel = formatTime(Math.round(probeTst), timeZone);
    const label = probeMatch.insideStay
      ? `${it.place_name || '체류 중'} · ${timeLabel}`
      : timeLabel;
    const sub = it.ssid
      ? `Wi-Fi: ${it.ssid}`
      : probeMatch.deltaSec > 60
        ? `기록 차이 ±${formatDuration(probeMatch.deltaSec)}`
        : connLabel(it.conn);
    return {
      lat: probeMatch.lat,
      lon: probeMatch.lon,
      label,
      sub,
      isPlaying,
      followCamera: isPlaying && followCamera,
      trail: probeMatch.trail,
    };
  }, [probeMatch, probeTst, timeZone, isPlaying, followCamera]);

  const togglePlaybackBar = () => {
    if (!timeline || timeline.items.length === 0) return;
    if (probeOpen) {
      setIsPlaying(false);
      setProbeOpen(false);
      return;
    }
    const firstTst = timeline.items[0].start_tst;
    setProbeTst(firstTst);
    setProbeOpen(true);
    setIsPlaying(true);
  };

  const togglePlayPause = () => {
    if (!timeline || timeline.items.length === 0) return;
    const firstTst = timeline.items[0].start_tst;
    const lastTst = timeline.items[timeline.items.length - 1].end_tst;
    if (isPlaying) {
      setIsPlaying(false);
      return;
    }
    if (probeTst < firstTst || probeTst >= lastTst - 5) {
      setProbeTst(firstTst);
    }
    setIsPlaying(true);
  };

  const visibleTimelineItems = useMemo(() => {
    if (!timeline) return [];
    const entries = timeline.items
      .map((item, origIdx) => ({ item, key: itemKeyOf(item, origIdx) }))
      .filter(({ item }) => {
        if (!onlyWifiTimeline) return true;
        return item.kind === 'stay' || Boolean(item.ssid || item.bssid);
      });
    return entries.slice().reverse().slice(0, 800);
  }, [timeline, onlyWifiTimeline]);

  const selectedDeviceLabel = useMemo(() => {
    if (deviceId === 0) return '전체 기기';
    const d = devices.find((x) => x.id === deviceId);
    return d ? `${d.name || d.tid} (${d.topic || d.tid})` : `Device #${deviceId}`;
  }, [deviceId, devices]);

  const handleOpenReport = () => {
    if (!timeline) return;
    setExportMenuOpen(false);
    openEvidenceReport({
      timeline,
      from: fromUnix,
      to: toUnix,
      tzId: timeZone,
      deviceId,
      wifiId: wifiFilterId,
      deviceLabel: selectedDeviceLabel,
      maxAcc,
      collapse,
    });
  };

  const csvUrl = api.buildExportUrl({
    from: fromUnix,
    to: toUnix,
    format: 'csv',
    deviceId,
    wifiId: wifiFilterId,
    tz: timeZone,
  });

  const jsonUrl = api.buildExportUrl({
    from: fromUnix,
    to: toUnix,
    format: 'json',
    deviceId,
    wifiId: wifiFilterId,
    tz: timeZone,
  });

  const bundleUrl = api.buildEvidenceBundleUrl({
    from: fromUnix,
    to: toUnix,
    deviceId,
    wifiId: wifiFilterId,
    tz: timeZone,
  });

  const isMultiDay = startDate !== endDate;
  const dateDisplayLabel = isMultiDay
    ? `${startDate} ~ ${endDate}`
    : startTime !== '00:00' || endTime !== '23:59'
      ? `${startDate} (${startTime}~${endTime})`
      : startDate;

  const handleLogoClick = () => {
    const latestDay =
      stats && stats.last_tst > 0
        ? formatDateInputInTz(stats.last_tst, timeZone)
        : formatDateInput(new Date());
    setPage('map');
    setStartDate(latestDay);
    setEndDate(latestDay);
    setStartTime('00:00');
    setEndTime('23:59');
    setDeviceId(0);
    setWifiFilterId(0);
    setMapPanel('none');
    setExportMenuOpen(false);
    setModalDraft(null);
    setIsPlaying(false);
    setProbeOpen(false);
    setSelectedItemKey(null);
    setSelectedTarget(null);
    const nextUrl = buildAppUrl({
      page: 'map',
      startDate: latestDay,
      endDate: latestDay,
      startTime: '00:00',
      endTime: '23:59',
      timeZone,
      deviceId: 0,
      wifiFilterId: 0,
      insightsYear,
    });
    window.history.pushState(null, '', nextUrl);
    void loadMeta();
  };

  const handleLogout = async () => {
    await api.logout();
    setTimeline(null);
    setStats(null);
    setDidInitDate(false);
    setAuth({ auth_enabled: true, authenticated: false, user: '', auth_mode: 'session' });
  };

  if (auth === null) {
    return (
      <div className="login-page">
        <div style={{ color: 'var(--muted)' }}>인증 상태 확인 중...</div>
      </div>
    );
  }

  if (!auth.authenticated) {
    return (
      <LoginView
        onSuccess={(user) =>
          setAuth({ auth_enabled: true, authenticated: true, user, auth_mode: 'session' })
        }
      />
    );
  }

  // Reusable Date & Filter Popover Body (used both in Map overlay and Points page bar)
  const renderDateFilterControls = () => (
    <div className="map-popover-body">
      <div className="popover-section">
        <div className="popover-label">기간 및 시간 범위</div>
        <div className="popover-date-grid">
          <input
            type="date"
            className="input"
            value={startDate}
            onChange={(e) => {
              const v = e.target.value;
              setStartDate(v);
              if (v > endDate) setEndDate(v);
            }}
          />
          <input
            type="time"
            className="input"
            value={startTime}
            onChange={(e) => setStartTime(e.target.value)}
          />
          <input
            type="date"
            className="input"
            value={endDate}
            onChange={(e) => {
              const v = e.target.value;
              setEndDate(v);
              if (v < startDate) setStartDate(v);
            }}
          />
          <input
            type="time"
            className="input"
            value={endTime}
            onChange={(e) => setEndTime(e.target.value)}
          />
        </div>
      </div>

      <div className="popover-section">
        <div className="popover-label">기간 빠른 선택</div>
        <div className="popover-btn-row">
          <button className="btn mini" onClick={() => applyDaySpan(1)}>1일</button>
          <button className="btn mini" onClick={() => applyDaySpan(3)}>3일</button>
          <button className="btn mini" onClick={() => applyDaySpan(7)}>7일</button>
          <button className="btn mini" onClick={() => applyDaySpan(30)}>30일</button>
          <button className="btn mini primary" onClick={jumpToLatest}>최신 기록일</button>
        </div>
      </div>

      <div className="popover-section">
        <div className="popover-label">시간대 빠른 선택</div>
        <div className="popover-btn-row">
          <button className="btn mini" onClick={() => applyTimePreset('00:00', '23:59')}>종일</button>
          <button className="btn mini" onClick={() => applyTimePreset('00:00', '06:00')}>새벽</button>
          <button className="btn mini" onClick={() => applyTimePreset('06:00', '12:00')}>오전</button>
          <button className="btn mini" onClick={() => applyTimePreset('12:00', '18:00')}>오후</button>
          <button className="btn mini" onClick={() => applyTimePreset('18:00', '23:59')}>야간</button>
        </div>
      </div>

      <div className="popover-section">
        <div className="popover-label">시간대(Timezone) · 기기</div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <Globe size={13} color="var(--muted)" />
            <select
              className="select"
              style={{ flex: 1 }}
              value={timeZone}
              onChange={(e) => setTimeZone(e.target.value)}
            >
              {TIMEZONE_OPTIONS.map((tz) => (
                <option key={tz.id} value={tz.id}>
                  {tz.label}
                </option>
              ))}
            </select>
          </div>
          {devices.length > 1 && (
            <select
              className="select"
              value={deviceId}
              onChange={(e) => setDeviceId(Number(e.target.value))}
            >
              <option value={0}>전체 기기</option>
              {devices.map((d) => (
                <option key={d.id} value={d.id}>
                  {d.name || d.tid} ({d.topic || d.tid})
                </option>
              ))}
            </select>
          )}
        </div>
      </div>
    </div>
  );

  return (
    <div className="app-shell">
      {/* Sleek Single-Row Dawarich-Style Top Navigation Bar */}
      <header className="nav-header">
        <div className="nav-left">
          <button
            className="brand-btn"
            onClick={handleLogoClick}
            title="최신 기록일 지도로 돌아가기"
          >
            <Navigation size={16} />
            <span>OwnTrack Lite</span>
          </button>
          <button
            className="btn mini icon-only"
            onClick={toggleTheme}
            title={theme === 'light' ? '다크 모드로 전환' : '화이트 모드로 전환'}
          >
            {theme === 'light' ? <Moon size={14} /> : <Sun size={14} />}
          </button>
        </div>

        <nav className="nav-center" aria-label="주요 메뉴">
          <button
            className={`nav-link ${page === 'map' ? 'active' : ''}`}
            onClick={() => navigatePage('map')}
          >
            <MapIcon size={14} />
            <span>지도</span>
          </button>
          <button
            className={`nav-link ${page === 'points' ? 'active' : ''}`}
            onClick={() => navigatePage('points')}
          >
            <Table2 size={14} />
            <span>
              표<span className="hide-xs"> 목록</span>
            </span>
          </button>
          <button
            className={`nav-link ${page === 'insights' ? 'active' : ''}`}
            onClick={() => navigatePage('insights')}
          >
            <BarChart3 size={14} />
            <span>통계</span>
          </button>

          <button
            className={`nav-link ${shareModalOpen ? 'active' : ''}`}
            onClick={() => {
              setExportMenuOpen(false);
              setShareModalOpen(true);
            }}
          >
            <Share2 size={14} />
            <span>공유</span>
          </button>

          <div className="nav-dropdown" ref={exportMenuRef}>
            <button
              className={`nav-link ${exportMenuOpen ? 'active' : ''}`}
              onClick={() => setExportMenuOpen((v) => !v)}
            >
              <FileText size={14} />
              <span>
                증빙<span className="hide-xs"> · 내보내기</span>
              </span>
              <ChevronDown size={12} />
            </button>
            {exportMenuOpen && (
              <div className="nav-dropdown-menu">
                <button
                  className="dropdown-item"
                  onClick={handleOpenReport}
                  disabled={!timeline}
                >
                  <FileText size={14} color="var(--accent)" />
                  <div>
                    <div className="dropdown-title">증빙 리포트 (PDF / TSA)</div>
                    <div className="dropdown-sub">파일 SHA-256 · 일일 TSA 검증 · 인쇄</div>
                  </div>
                </button>
                <a
                  className="dropdown-item"
                  href={bundleUrl}
                  download
                  onClick={() => setExportMenuOpen(false)}
                >
                  <Archive size={14} color="#0f766e" />
                  <div>
                    <div className="dropdown-title">증빙 패키지 (.zip)</div>
                    <div className="dropdown-sub">CSV + JSON + SHA256SUMS + .tsr 영수증</div>
                  </div>
                </a>
                <div className="dropdown-divider" />
                <a
                  className="dropdown-item"
                  href={csvUrl}
                  download
                  onClick={() => setExportMenuOpen(false)}
                >
                  <Download size={14} />
                  <span>원본 CSV 다운로드</span>
                </a>
                <a
                  className="dropdown-item"
                  href={jsonUrl}
                  download
                  onClick={() => setExportMenuOpen(false)}
                >
                  <Download size={14} />
                  <span>원본 JSON 다운로드</span>
                </a>
                <div className="dropdown-divider" />
                <div style={{ padding: '7px 10px', display: 'flex', flexDirection: 'column', gap: 6 }}>
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
                    <span className="dropdown-title" style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                      <Globe size={13} color="var(--accent)" />
                      주소 전체 한글 재변환
                    </span>
                    {geoBackfill && (
                      <span className="mono" style={{ fontSize: 10.5, color: 'var(--muted)' }}>
                        {geoBackfill.clean_korean.toLocaleString()} / {geoBackfill.total_cache.toLocaleString()}
                      </span>
                    )}
                  </div>
                  <div className="dropdown-sub" style={{ marginTop: 0 }}>
                    {geoBackfill?.running
                      ? `진행 중 (${geoBackfill.done.toLocaleString()}건 변환 · 잔여 ${geoBackfill.remaining.toLocaleString()}건)`
                      : geoBackfill
                        ? geoBackfill.remaining > 0
                          ? `영문/혼합 주소 ${geoBackfill.remaining.toLocaleString()}건 남음 (중단·재개 가능)`
                          : '모든 캐시 주소가 한글로 변환되었습니다'
                        : '상태 확인 중...'}
                  </div>
                  {geoBackfill?.current_label && geoBackfill.running && (
                    <div
                      style={{
                        fontSize: 10.5,
                        color: 'var(--accent-text)',
                        whiteSpace: 'nowrap',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                      }}
                      title={geoBackfill.current_label}
                    >
                      최근: {geoBackfill.current_label}
                    </div>
                  )}
                  <button
                    className={`btn mini ${geoBackfill?.running ? 'danger' : 'primary'}`}
                    style={{ width: '100%', justifyContent: 'center' }}
                    disabled={geoBackfillBusy || (!geoBackfill?.running && geoBackfill?.remaining === 0)}
                    onClick={async () => {
                      setGeoBackfillBusy(true);
                      try {
                        const st = geoBackfill?.running
                          ? await api.stopGeocodeBackfill()
                          : await api.startGeocodeBackfill();
                        setGeoBackfill(st);
                      } catch {
                        // ignore
                      } finally {
                        setGeoBackfillBusy(false);
                      }
                    }}
                  >
                    {geoBackfill?.running ? '일시정지' : '영문 주소 한글 일괄 변환 시작'}
                  </button>
                </div>
              </div>
            )}
          </div>
        </nav>

        <div className="nav-right">
          {timeline && (
            <span className="chip hide-sm">
              <strong>{formatDistance(timeline.total_distance_m)}</strong> ·{' '}
              {timeline.raw_count.toLocaleString()}pt
            </span>
          )}
          {stats && (
            <span
              className="chip hide-md"
              title={`전체 누적 ${stats.total_points.toLocaleString()}건 / Wi-Fi ${stats.unique_wifis.toLocaleString()}개`}
            >
              <Database size={11} />
              <strong>{stats.total_points.toLocaleString()}</strong> ·{' '}
              {formatBytes(stats.db_size_bytes)}
            </span>
          )}
          {auth.user && (
            <span className="chip hide-sm" title={`인증 방식: ${auth.auth_mode}`}>
              <User size={11} />
              {auth.user}
            </span>
          )}
          {auth.auth_mode === 'session' && (
            <button
              className="btn mini danger"
              onClick={() => void handleLogout()}
              title="로그아웃"
            >
              <LogOut size={12} />
              <span className="hide-sm">로그아웃</span>
            </button>
          )}
        </div>
      </header>

      {error && <div className="banner-error">{error}</div>}

      {timeline?.truncated && page !== 'insights' && (
        <div className="banner-warn">
          조회 범위의 원본 포인트가 500,000건을 초과하여 앞부분 500,000건만 표시되었습니다. 기간을 좁혀 조회하세요.
        </div>
      )}

      {/* PAGE 1: /insights — Dedicated Dawarich-Style Full Page */}
      {page === 'insights' && (
        <InsightsView
          timeZone={timeZone}
          initialYear={insightsYear}
          onYearChange={(y) => setInsightsYear(y)}
          onOpenMap={() => navigatePage('map')}
          onJumpToMonth={(year, month) => {
            const lastDay = new Date(year, month, 0).getDate();
            const mm = String(month).padStart(2, '0');
            setStartDate(`${year}-${mm}-01`);
            setEndDate(`${year}-${mm}-${String(lastDay).padStart(2, '0')}`);
            setStartTime('00:00');
            setEndTime('23:59');
            navigatePage('map');
          }}
        />
      )}

      {/* PAGE 2: /points — Full-Page Points Table with Compact Date Bar */}
      {page === 'points' && (
        <div className="points-page-wrap">
          <div className="points-page-datebar">
            <div className="map-date-pill inline">
              <button
                className="date-step-btn"
                onClick={() => shiftRangeDays(-1)}
                title="하루 이전"
              >
                <ChevronLeft size={14} />
              </button>
              <button
                className="date-label-btn"
                onClick={() => setMapPanel((p) => (p === 'date' ? 'none' : 'date'))}
              >
                <Calendar size={13} color="var(--accent)" />
                <span>{dateDisplayLabel}</span>
                <ChevronDown size={12} />
              </button>
              <button
                className="date-step-btn"
                onClick={() => shiftRangeDays(1)}
                title="하루 다음"
              >
                <ChevronRight size={14} />
              </button>
            </div>

            <div className="control-group" style={{ padding: '2px 4px' }}>
              <button className="btn mini" onClick={() => applyDaySpan(1)}>1일</button>
              <button className="btn mini" onClick={() => applyDaySpan(7)}>7일</button>
              <button className="btn mini" onClick={jumpToLatest}>최신</button>
            </div>

            {wifiFilterId > 0 && (
              <button className="btn mini danger" onClick={() => setWifiFilterId(0)}>
                Wi-Fi 필터 해제
              </button>
            )}

            <button
              className="btn mini icon-only"
              onClick={() => void loadTimeline()}
              title="새로고침"
            >
              <RefreshCw size={12} className={loading ? 'spin' : ''} />
            </button>

            {mapPanel === 'date' && (
              <div className="points-date-popover">
                <div className="map-popover-head">
                  <span>날짜 · 시간 필터</span>
                  <button
                    className="btn mini icon-only"
                    onClick={() => setMapPanel('none')}
                  >
                    <X size={12} />
                  </button>
                </div>
                {renderDateFilterControls()}
              </div>
            )}
          </div>

          <PointsTableView
            items={timeline?.items ?? []}
            rawPoints={timeline?.raw_points ?? []}
            timeZone={timeZone}
            selectedKey={selectedItemKey}
            pageMode
            onSelectItem={(item, key) => {
              handleSelectTimelineItem(item, key, true);
              navigatePage('map');
            }}
            onSelectRawPoint={(pt, key) => {
              handleSelectRawPoint(pt, key);
              navigatePage('map');
            }}
          />
        </div>
      )}

      {/* PAGE 3: /map — Full-Screen Map with Dawarich-Style Floating Overlays + Collapsible Sidebar */}
      {page === 'map' && (
        <div className="workspace">
          <div className="main-stage">
            <MapView
              timeline={timeline}
              fitKey={timelineFitKey}
              places={places}
              timeZone={timeZone}
              tileKey={tileKey}
              showRoute={showRoute}
              showPoints={showPoints}
              showPlaces={showPlaces}
              showRadii={showRadii}
              showRaw={showRaw}
              probeMarker={probeMarker}
              liveMarker={mainLiveMarker}
              selectedTarget={selectedTarget}
              focusTarget={focusTarget}
              placeDraft={modalDraft}
              onChangePlaceDraft={setModalDraft}
              onSelectTimelineItem={(item, key) => handleSelectTimelineItem(item, key, false)}
              onClearSelection={() => {
                setSelectedItemKey(null);
                setSelectedTarget(null);
                setMapPanel('none');
              }}
              onCreatePlaceFromPoint={(draft) => openNewPlaceModal(draft)}
            >
              {/* Left Floating Vertical Tool Rail (Dawarich /map/v2 style) */}
              <div
                className="map-tool-rail"
                onClick={(e) => e.stopPropagation()}
                onDoubleClick={(e) => e.stopPropagation()}
              >
                <button
                  className={`rail-btn ${mapPanel === 'date' ? 'active' : ''}`}
                  onClick={() => setMapPanel((p) => (p === 'date' ? 'none' : 'date'))}
                  title="날짜 · 시간 · 기기 선택"
                >
                  <Calendar size={17} />
                </button>
                <button
                  className={`rail-btn ${mapPanel === 'layers' ? 'active' : ''}`}
                  onClick={() => setMapPanel((p) => (p === 'layers' ? 'none' : 'layers'))}
                  title="지도 레이어 · 정확도 · 지도 스타일"
                >
                  <Layers size={17} />
                </button>
                <button
                  className={`rail-btn ${probeOpen ? 'active' : ''}`}
                  onClick={togglePlaybackBar}
                  disabled={!timeline || timeline.items.length === 0}
                  title="경로 재생 · 시간 슬라이더"
                >
                  {isPlaying ? <Pause size={17} /> : <Play size={17} />}
                </button>
                <button
                  className={`rail-btn ${modalDraft ? 'active' : ''}`}
                  onClick={() =>
                    modalDraft ? setModalDraft(null) : openNewPlaceModal()
                  }
                  title="새 장소 규칙 추가 (지도 드래그)"
                >
                  <Plus size={17} />
                </button>
                <div className="rail-divider" />
                <button
                  className={`rail-btn ${liveCardOpen && livePoint ? 'active' : ''}`}
                  onClick={() => void handleGoToCurrentLocation()}
                  title="현재 위치로 이동 (최신 포인트)"
                >
                  <Crosshair size={17} />
                </button>
                <button
                  className="rail-btn"
                  onClick={() => {
                    void loadTimeline();
                    void fetchLive();
                  }}
                  title="데이터 새로고침"
                >
                  <RefreshCw size={16} className={loading ? 'spin' : ''} />
                </button>
              </div>

              {/* Top-Left Floating Date Stepper Pill + LIVE Pill */}
              <div
                className="map-top-left-bar"
                onClick={(e) => e.stopPropagation()}
                onDoubleClick={(e) => e.stopPropagation()}
              >
                <div className="map-date-pill">
                  <button
                    className="date-step-btn"
                    onClick={() => shiftRangeDays(-1)}
                    title="하루 이전"
                  >
                    <ChevronLeft size={15} />
                  </button>
                  <button
                    className={`date-label-btn ${mapPanel === 'date' ? 'open' : ''}`}
                    onClick={() => setMapPanel((p) => (p === 'date' ? 'none' : 'date'))}
                    title="날짜 · 시간 범위 및 프리셋 열기"
                  >
                    <Calendar size={13} color="var(--accent)" />
                    <span>{dateDisplayLabel}</span>
                    <ChevronDown size={13} />
                  </button>
                  <button
                    className="date-step-btn"
                    onClick={() => shiftRangeDays(1)}
                    title="하루 다음"
                  >
                    <ChevronRight size={15} />
                  </button>
                </div>

                {livePoint && (
                  <button
                    className={`ot-link-live-pill live-toggle-btn ${liveCardOpen ? 'open' : ''}`}
                    onClick={() => {
                      setMapPanel('none');
                      setLiveCardOpen((v) => !v);
                    }}
                    title="실시간 현재 위치 카드 열기/접기"
                  >
                    <span className={`ot-link-live-dot ${liveAutoRefresh ? '' : 'paused'}`} />
                    <span>LIVE</span>
                    <span style={{ fontWeight: 600, opacity: 0.9 }}>
                      · {formatRelativeAgo(livePoint.tst, liveNowSec)}
                    </span>
                  </button>
                )}

                {wifiFilterId > 0 && (
                  <button
                    className="btn mini danger"
                    style={{ boxShadow: 'var(--shadow)' }}
                    onClick={() => setWifiFilterId(0)}
                  >
                    <Wifi size={11} />
                    Wi-Fi 필터 해제
                    <X size={11} />
                  </button>
                )}
              </div>

              {/* Floating LIVE Status Card (matching /sharing live UI!) */}
              {livePoint && liveCardOpen && mapPanel === 'none' && !modalDraft && (
                <div
                  className="ot-link-live-card below-datebar"
                  onClick={(e) => e.stopPropagation()}
                  onDoubleClick={(e) => e.stopPropagation()}
                >
                  <div className="ot-link-live-card-head">
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                      <span className={`ot-link-live-dot ${liveAutoRefresh ? '' : 'paused'}`} />
                      <strong
                        style={{
                          fontSize: 13.5,
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap',
                        }}
                      >
                        {livePoint.place_name || '현재 위치'}
                      </strong>
                    </div>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
                      <span className="chip" style={{ fontSize: 10.5 }}>
                        {formatRelativeAgo(livePoint.tst, liveNowSec)}
                      </span>
                      <button
                        className={`btn mini icon-only ${liveAutoRefresh ? 'active' : ''}`}
                        onClick={() => setLiveAutoRefresh((v) => !v)}
                        title={
                          liveAutoRefresh
                            ? '자동 갱신 켜짐 (15초마다 확인 · 클릭하여 중지)'
                            : '자동 갱신 꺼짐 (클릭하여 켜기)'
                        }
                      >
                        <RefreshCw size={11} />
                      </button>
                      <button
                        className="btn mini icon-only"
                        onClick={() => setLiveCardOpen(false)}
                        title="카드 접기"
                      >
                        <X size={11} />
                      </button>
                    </div>
                  </div>

                  {livePoint.address && (
                    <div className="addr-line" style={{ margin: '4px 0 4px' }}>
                      {livePoint.address}
                    </div>
                  )}

                  <div className="meta-row" style={{ marginTop: 2 }}>
                    <span className="mono">{formatDateTime(livePoint.tst, timeZone)}</span>
                    {livePoint.acc !== undefined && <span>±{Math.round(livePoint.acc)}m</span>}
                    {livePoint.batt !== undefined && (
                      <span
                        className={isChargingStatus(livePoint.bs) ? 'chip charging' : undefined}
                        style={
                          isChargingStatus(livePoint.bs)
                            ? { padding: '1px 6px', fontSize: 10.5 }
                            : undefined
                        }
                        title={battStatusLabel(livePoint.bs) || undefined}
                      >
                        {isChargingStatus(livePoint.bs) ? (
                          <BatteryCharging size={11} style={{ verticalAlign: '-1px' }} />
                        ) : (
                          <Battery size={11} style={{ verticalAlign: '-1px' }} />
                        )}{' '}
                        {livePoint.batt}%
                        {isChargingStatus(livePoint.bs) ? ` ${battStatusLabel(livePoint.bs)}` : ''}
                      </span>
                    )}
                    {livePoint.alt !== undefined && (
                      <span>
                        <Mountain size={11} style={{ verticalAlign: '-1px' }} />{' '}
                        {Math.round(livePoint.alt)}m
                      </span>
                    )}
                    {livePoint.vel !== undefined && livePoint.vel > 0 && (
                      <span>{livePoint.vel.toFixed(1)} km/h</span>
                    )}
                    {livePoint.ssid && (
                      <span className="chip wifi" style={{ padding: '1px 6px', fontSize: 10.5 }}>
                        <Wifi size={10} />
                        {livePoint.ssid}
                      </span>
                    )}
                  </div>

                  <div className="ot-link-live-actions">
                    <button
                      className="btn mini primary"
                      onClick={() => void handleGoToCurrentLocation()}
                    >
                      <Crosshair size={11} />
                      위치로
                    </button>
                    <button className="btn mini" onClick={() => void copyLiveCoords()}>
                      {copiedLiveCoords ? <Check size={11} /> : <Copy size={11} />}
                      {copiedLiveCoords ? '복사됨' : '좌표'}
                    </button>
                    <a
                      className="btn mini"
                      href={`https://map.naver.com/p/search/${livePoint.lat.toFixed(6)},${livePoint.lon.toFixed(6)}`}
                      target="_blank"
                      rel="noreferrer"
                    >
                      <ExternalLink size={11} />
                      네이버
                    </a>
                    <a
                      className="btn mini"
                      href={`https://www.google.com/maps?q=${livePoint.lat.toFixed(6)},${livePoint.lon.toFixed(6)}`}
                      target="_blank"
                      rel="noreferrer"
                    >
                      <ExternalLink size={11} />
                      구글맵
                    </a>
                  </div>
                </div>
              )}

              {/* Floating Date & Presets Popover */}
              {mapPanel === 'date' && (
                <div
                  className="map-floating-popover"
                  onClick={(e) => e.stopPropagation()}
                  onDoubleClick={(e) => e.stopPropagation()}
                >
                  <div className="map-popover-head">
                    <span>날짜 · 시간 · 기기</span>
                    <button
                      className="btn mini icon-only"
                      onClick={() => setMapPanel('none')}
                    >
                      <X size={13} />
                    </button>
                  </div>
                  {renderDateFilterControls()}
                </div>
              )}

              {/* Floating Map Layers Popover (Dawarich Map Layers grid style!) */}
              {mapPanel === 'layers' && (
                <div
                  className="map-floating-popover"
                  onClick={(e) => e.stopPropagation()}
                  onDoubleClick={(e) => e.stopPropagation()}
                >
                  <div className="map-popover-head">
                    <span>지도 레이어 및 표시 옵션</span>
                    <button
                      className="btn mini icon-only"
                      onClick={() => setMapPanel('none')}
                    >
                      <X size={13} />
                    </button>
                  </div>

                  <div className="map-popover-body">
                    <div className="popover-section">
                      <div className="popover-label">데이터 레이어</div>
                      <div className="layer-tile-grid">
                        <button
                          className={`layer-tile ${showRoute ? 'active' : ''}`}
                          onClick={() => setShowRoute((v) => !v)}
                        >
                          <Route size={16} />
                          <span>경로 선</span>
                        </button>
                        <button
                          className={`layer-tile ${showPoints ? 'active' : ''}`}
                          onClick={() => setShowPoints((v) => !v)}
                        >
                          <Circle size={15} />
                          <span>이동 포인트</span>
                        </button>
                        <button
                          className={`layer-tile ${showPlaces ? 'active' : ''}`}
                          onClick={() => setShowPlaces((v) => !v)}
                          title="지도 위 체류 장소 핀 표시/숨김"
                        >
                          <MapPin size={16} />
                          <span>장소 표시</span>
                        </button>
                        <button
                          className={`layer-tile ${collapse ? 'active' : ''}`}
                          onClick={() => setCollapse((v) => !v)}
                          title="등록 장소 및 체류 구간을 한 점으로 합치기"
                        >
                          <Clock size={16} />
                          <span>한 점 합치기</span>
                        </button>
                        <button
                          className={`layer-tile ${autoStay && collapse ? 'active' : ''}`}
                          onClick={() => {
                            if (!collapse) setCollapse(true);
                            setAutoStay((v) => !v);
                          }}
                          title="장소 규칙에 없어도 5분 이상 · 50m 이내 머문 방문지를 자동으로 한 점으로 합쳐 표시"
                        >
                          <Navigation size={15} />
                          <span>자동 방문</span>
                        </button>
                        <button
                          className={`layer-tile ${smoothSpikes ? 'active' : ''}`}
                          onClick={() => setSmoothSpikes((v) => !v)}
                          title="실내 GPS 튐(장소 이탈 후 즉시 복귀) 및 이동 중 단발성 튐 점을 자동으로 보정합니다 (원본 DB는 유지)"
                        >
                          <Sparkles size={15} />
                          <span>튀는 점 보정</span>
                        </button>
                        <button
                          className={`layer-tile ${showRadii ? 'active' : ''}`}
                          onClick={() => setShowRadii((v) => !v)}
                        >
                          <Crosshair size={16} />
                          <span>장소 반경</span>
                        </button>
                        <button
                          className={`layer-tile ${showRaw ? 'active' : ''}`}
                          onClick={() => setShowRaw((v) => !v)}
                        >
                          <Layers size={16} />
                          <span>원본 겹치기</span>
                        </button>
                      </div>
                    </div>

                    <div className="popover-section">
                      <div className="popover-label">실외 GPS 정확도 필터 (장소 Wi-Fi는 유지)</div>
                      <select
                        className="select"
                        style={{ width: '100%' }}
                        value={maxAcc}
                        onChange={(e) => setMaxAcc(Number(e.target.value))}
                      >
                        <option value={0}>정확도 필터 끔</option>
                        <option value={50}>±50m 이내</option>
                        <option value={100}>±100m 이내</option>
                        <option value={150}>±150m 이내 (추천)</option>
                        <option value={300}>±300m 이내</option>
                        <option value={500}>±500m 이내</option>
                      </select>
                    </div>

                    <div className="popover-section">
                      <div className="popover-label">배경 지도 스타일</div>
                      <div className="map-style-grid">
                        {MAP_TILE_OPTIONS.map((opt) => (
                          <button
                            key={opt.key}
                            className={`map-style-card ${tileKey === opt.key ? 'active' : ''}`}
                            onClick={() => setTileKey(opt.key)}
                          >
                            <span className="map-style-title">{opt.label}</span>
                            <span className="map-style-sub">{opt.sub}</span>
                          </button>
                        ))}
                      </div>
                    </div>
                  </div>
                </div>
              )}

              {/* Bottom Floating Playback Card (Dawarich style!) */}
              {probeOpen && (
                <div
                  className="map-playback-card"
                  onClick={(e) => e.stopPropagation()}
                  onDoubleClick={(e) => e.stopPropagation()}
                >
                  <div className="playback-top-row">
                    <div className="playback-meta-left">
                      <strong className="mono scrubber-time">
                        {formatDateTime(Math.round(probeTst), timeZone)}
                      </strong>
                      {probeMatch && (
                        <span className={`chip ${probeMatch.insideStay ? 'place' : ''}`}>
                          {probeMatch.insideStay
                            ? `${probeMatch.item.place_name || '체류'} (${formatTime(probeMatch.item.start_tst, timeZone)}~${formatTime(probeMatch.item.end_tst, timeZone)})`
                            : `이동 · ±${formatDuration(probeMatch.deltaSec)}`}
                        </span>
                      )}
                      {probeMatch?.item.ssid && (
                        <span className="chip wifi">
                          <Wifi size={10} />
                          {probeMatch.item.ssid}
                        </span>
                      )}
                      {probeMatch?.item.alt !== undefined && (
                        <span className="chip">
                          <Mountain size={10} />
                          {Math.round(probeMatch.item.alt)}m
                        </span>
                      )}
                      {probeMatch?.item.client_ip && (
                        <span className="chip ip mono">
                          <Network size={10} />
                          {probeMatch.item.client_ip}
                        </span>
                      )}
                    </div>

                    <div className="playback-meta-right">
                      <button
                        className="btn mini primary"
                        onClick={togglePlayPause}
                        disabled={!timeline || timeline.items.length === 0}
                      >
                        {isPlaying ? <Pause size={12} /> : <Play size={12} />}
                        {isPlaying ? '일시정지' : '재생'}
                      </button>
                      <button
                        className="btn mini icon-only"
                        onClick={() => {
                          setIsPlaying(false);
                          if (timeline?.items.length) setProbeTst(timeline.items[0].start_tst);
                        }}
                        title="처음으로"
                      >
                        <RotateCcw size={12} />
                      </button>
                      <select
                        className="select"
                        style={{ padding: '3px 6px', fontSize: 11 }}
                        value={playSpeed}
                        onChange={(e) => setPlaySpeed(Number(e.target.value))}
                        title="재생 속도"
                      >
                        <option value={60}>1분/초</option>
                        <option value={300}>5분/초</option>
                        <option value={600}>10분/초</option>
                        <option value={1800}>30분/초</option>
                        <option value={3600}>1시간/초</option>
                        <option value={10800}>3시간/초</option>
                      </select>
                      <button
                        className="btn mini icon-only"
                        onClick={() => {
                          setIsPlaying(false);
                          setProbeOpen(false);
                        }}
                        title="재생 닫기"
                      >
                        <X size={13} />
                      </button>
                    </div>
                  </div>

                  <div className="playback-slider-row">
                    <button
                      className="btn mini"
                      onClick={() => {
                        setIsPlaying(false);
                        setProbeTst((t) => Math.max(fromUnix, t - 600));
                      }}
                    >
                      -10m
                    </button>
                    <button
                      className="btn mini"
                      onClick={() => {
                        setIsPlaying(false);
                        setProbeTst((t) => Math.max(fromUnix, t - 60));
                      }}
                    >
                      -1m
                    </button>
                    <input
                      type="range"
                      className="scrubber-slider"
                      min={timeline?.items.length ? timeline.items[0].start_tst : fromUnix}
                      max={
                        timeline?.items.length
                          ? Math.max(
                              timeline.items[0].start_tst + 60,
                              timeline.items[timeline.items.length - 1].end_tst
                            )
                          : Math.max(fromUnix + 60, toUnix)
                      }
                      step={15}
                      value={Math.round(probeTst)}
                      onChange={(e) => {
                        setIsPlaying(false);
                        setProbeTst(Number(e.target.value));
                      }}
                    />
                    <button
                      className="btn mini"
                      onClick={() => {
                        setIsPlaying(false);
                        setProbeTst((t) => Math.min(toUnix, t + 60));
                      }}
                    >
                      +1m
                    </button>
                    <button
                      className="btn mini"
                      onClick={() => {
                        setIsPlaying(false);
                        setProbeTst((t) => Math.min(toUnix, t + 600));
                      }}
                    >
                      +10m
                    </button>
                  </div>

                  <div className="playback-bottom-row">
                    <label className="playback-check">
                      <input
                        type="checkbox"
                        checked={followCamera}
                        onChange={(e) => setFollowCamera(e.target.checked)}
                      />
                      지도 추적
                    </label>
                    <label className="playback-check">
                      <input
                        type="checkbox"
                        checked={skipStays}
                        onChange={(e) => setSkipStays(e.target.checked)}
                      />
                      긴 체류 빨리감기
                    </label>
                    {probeMatch?.item.address && (
                      <span className="playback-addr">{probeMatch.item.address}</span>
                    )}
                  </div>
                </div>
              )}
            </MapView>

            {/* Non-blocking Floating Place Rule Editor */}
            {modalDraft && (
              <PlaceModal
                draft={modalDraft}
                onChange={setModalDraft}
                onClose={() => setModalDraft(null)}
                onSave={handleSavePlace}
              />
            )}

            {/* Desktop Sidebar Collapse/Expand Toggle */}
            <button
              className="sidebar-desktop-toggle"
              onClick={() => setDesktopSidebarCollapsed((v) => !v)}
              title={desktopSidebarCollapsed ? '타임라인 패널 열기' : '타임라인 패널 접기'}
            >
              {desktopSidebarCollapsed ? <ChevronLeft size={14} /> : <ChevronRight size={14} />}
            </button>
          </div>

          <aside
            className={`sidebar ${desktopSidebarCollapsed ? 'desktop-collapsed' : ''} ${
              mobileSidebarCollapsed ? 'mobile-collapsed' : ''
            }`}
          >
            {/* Mobile Collapsible Bottom Drawer Header */}
            <div
              className="sidebar-mobile-bar"
              onClick={() => setMobileSidebarCollapsed((v) => !v)}
            >
              <div className="sidebar-mobile-handle" />
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <span style={{ fontWeight: 700, fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  <Clock size={13} color="var(--accent)" />
                  {tab === 'timeline'
                    ? `타임라인 (${timeline?.items.length.toLocaleString() ?? 0})`
                    : tab === 'places'
                      ? `장소 규칙 (${places.length})`
                      : `Wi-Fi (${timeline?.wifi_summary.length ?? 0})`}
                  {timeline && (
                    <span style={{ fontWeight: 500, color: 'var(--muted)' }}>
                      · {formatDistance(timeline.total_distance_m)}
                    </span>
                  )}
                </span>
                <span
                  style={{
                    fontSize: 11,
                    color: 'var(--accent)',
                    fontWeight: 600,
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 3,
                  }}
                >
                  {mobileSidebarCollapsed ? (
                    <>
                      펼치기 <ChevronUp size={14} />
                    </>
                  ) : (
                    <>
                      접기 <ChevronDown size={14} />
                    </>
                  )}
                </span>
              </div>
            </div>

            <div className="tabs">
              <button
                className={`tab-btn ${tab === 'timeline' ? 'active' : ''}`}
                onClick={() => {
                  setTab('timeline');
                  setMobileSidebarCollapsed(false);
                }}
              >
                <Clock size={13} />
                타임라인
              </button>
              <button
                className={`tab-btn ${tab === 'places' ? 'active' : ''}`}
                onClick={() => {
                  setTab('places');
                  setMobileSidebarCollapsed(false);
                }}
              >
                <MapPin size={13} />
                장소 ({places.length})
              </button>
              <button
                className={`tab-btn ${tab === 'wifi' ? 'active' : ''}`}
                onClick={() => {
                  setTab('wifi');
                  setMobileSidebarCollapsed(false);
                }}
              >
                <Wifi size={13} />
                Wi-Fi ({timeline?.wifi_summary.length ?? 0})
              </button>
            </div>

            <div className="sidebar-body">
              {tab === 'timeline' && (
                <>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
                    <span style={{ color: 'var(--muted)', fontSize: 11 }}>
                      최신순 · {timeline?.items.length.toLocaleString() ?? 0}개 항목
                      {isMultiDay ? ' (다중 일자)' : ''}
                    </span>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      {selectedTarget && (
                        <button
                          className="btn mini"
                          onClick={() => {
                            setSelectedItemKey(null);
                            setSelectedTarget(null);
                          }}
                          title="선택 강조 해제"
                        >
                          강조 해제
                        </button>
                      )}
                      <label
                        style={{
                          display: 'flex',
                          alignItems: 'center',
                          gap: 4,
                          fontSize: 11,
                          color: 'var(--muted)',
                          cursor: 'pointer',
                        }}
                      >
                        <input
                          type="checkbox"
                          checked={onlyWifiTimeline}
                          onChange={(e) => setOnlyWifiTimeline(e.target.checked)}
                        />
                        체류/Wi-Fi만
                      </label>
                    </div>
                  </div>

                  {visibleTimelineItems.length === 0 ? (
                    <div className="empty-box">
                      선택한 일시에 표시할 위치 기록이 없습니다.
                      <br />
                      <span style={{ fontSize: 11 }}>
                        지도 좌측 상단 날짜를 눌러 &quot;최신 기록일&quot;로 이동해 보세요.
                      </span>
                    </div>
                  ) : (
                    visibleTimelineItems.map(({ item, key }, idx) => {
                      const dayHeader = formatDayHeader(item.start_tst, timeZone);
                      const prevDayHeader =
                        idx > 0
                          ? formatDayHeader(visibleTimelineItems[idx - 1].item.start_tst, timeZone)
                          : '';
                      const showDivider = idx === 0 || dayHeader !== prevDayHeader;
                      const isSelected = selectedItemKey === key;

                      return (
                        <React.Fragment key={key}>
                          {showDivider && <div className="day-divider">{dayHeader}</div>}
                          <div
                            className={`card ${isSelected ? 'selected' : ''}`}
                            onClick={() => handleSelectTimelineItem(item, key, true)}
                          >
                            <div className="card-head">
                              <div className="card-title">
                                <span
                                  className="dot"
                                  style={{
                                    background:
                                      item.kind === 'stay'
                                        ? item.place_color || '#0072B2'
                                        : item.ssid
                                          ? '#0072B2'
                                          : '#334155',
                                  }}
                                />
                                <span>
                                  {item.kind === 'stay'
                                    ? item.place_name || '체류 장소'
                                    : item.place_name
                                      ? `이동 (${item.place_name})`
                                      : '이동 포인트'}
                                </span>
                              </div>
                              <span className="mono" style={{ color: 'var(--muted)', fontSize: 11 }}>
                                {item.kind === 'stay'
                                  ? `${formatTime(item.start_tst, timeZone)} ~ ${formatTime(item.end_tst, timeZone)}`
                                  : formatTime(item.start_tst, timeZone)}
                              </span>
                            </div>

                            {item.address && <div className="addr-line">{item.address}</div>}

                            <div className="meta-row">
                              {item.kind === 'stay' && (
                                <span className="chip place">
                                  {formatDuration(item.duration_sec)} · {item.point_count}pt
                                </span>
                              )}
                              {item.is_auto_stay && (
                                <span className="chip" title="장소 규칙 미등록 방문지 자동 감지 (5분 이상 · 50m 이내)">
                                  자동 방문
                                </span>
                              )}
                              {(item.ssid || item.bssid) && (
                                <span
                                  className="chip wifi"
                                  title={
                                    item.ssids && item.ssids.length > 1
                                      ? `최다 연결 Wi-Fi (전체: ${item.ssids.join(', ')})`
                                      : item.bssid || ''
                                  }
                                >
                                  <Wifi size={10} />
                                  {item.ssid || item.bssid}
                                  {item.ssids && item.ssids.length > 1 ? ` +${item.ssids.length - 1}` : ''}
                                </span>
                              )}
                              {item.bssid && (
                                <span
                                  className="chip mono"
                                  title={
                                    item.bssids && item.bssids.length > 1
                                      ? `최다 연결 공유기 MAC (전체: ${item.bssids.join(', ')})`
                                      : '연결 공유기 MAC(BSSID)'
                                  }
                                >
                                  {item.bssid}
                                </span>
                              )}
                              {(item.client_ips?.length || item.client_ip) && (
                                <span
                                  className="chip ip mono"
                                  title={
                                    item.client_ips && item.client_ips.length > 1
                                      ? `최다 기록 외부 IP (전체: ${item.client_ips.join(', ')})`
                                      : '기록 시 휴대폰 외부 IP'
                                  }
                                >
                                  <Network size={10} />
                                  {item.client_ip || item.client_ips?.[0]}
                                  {item.client_ips && item.client_ips.length > 1
                                    ? ` +${item.client_ips.length - 1}`
                                    : ''}
                                </span>
                              )}
                              {item.batt !== undefined && (
                                <span
                                  className={`chip ${isChargingStatus(item.bs) ? 'charging' : ''}`}
                                  title={battStatusLabel(item.bs) || undefined}
                                >
                                  {isChargingStatus(item.bs) ? (
                                    <BatteryCharging size={10} />
                                  ) : (
                                    <Battery size={10} />
                                  )}
                                  {item.kind === 'stay' &&
                                  item.min_batt !== undefined &&
                                  item.max_batt !== undefined &&
                                  item.min_batt !== item.max_batt
                                    ? `${item.min_batt}~${item.max_batt}%`
                                    : `${item.batt}%`}
                                  {isChargingStatus(item.bs) ? ` ${battStatusLabel(item.bs)}` : ''}
                                </span>
                              )}
                              {item.alt !== undefined && (
                                <span className="chip" title="고도 (해발 미터)">
                                  <Mountain size={10} />
                                  {Math.round(item.alt)}m
                                </span>
                              )}
                              {item.acc !== undefined && (
                                <span className="chip">±{Math.round(item.acc)}m</span>
                              )}
                              {item.conn && <span className="chip">{connLabel(item.conn)}</span>}
                            </div>
                          </div>
                        </React.Fragment>
                      );
                    })
                  )}
                </>
              )}

              {tab === 'places' && (
                <>
                  <button className="btn primary" onClick={() => openNewPlaceModal()}>
                    <Plus size={14} />새 장소 규칙 추가 (지도 드래그 지원)
                  </button>
                  <div style={{ fontSize: 11, color: 'var(--muted)', lineHeight: 1.5 }}>
                    규칙 추가/수정 시 지도 위에서 <strong>중심 핀과 반경 핸들</strong>을 마우스로 드래그해 위치와 범위를 조절할 수 있습니다.
                  </div>

                  {places.length === 0 ? (
                    <div className="empty-box">
                      등록된 장소 규칙이 없습니다.
                      <br />
                      지도 우클릭이나 좌측 `+` 버튼으로 추가해 보세요.
                    </div>
                  ) : (
                    places.map((pl) => (
                      <div
                        key={pl.id}
                        className="card"
                        onClick={() => {
                          setSelectedTarget({
                            lat: pl.lat,
                            lon: pl.lon,
                            label: `장소 · ${pl.name}`,
                            sub: `반경 ${pl.radius_m}m`,
                          });
                          setFocusTarget({ lat: pl.lat, lon: pl.lon, zoom: 16, ts: Date.now() });
                        }}
                      >
                        <div className="card-head">
                          <div className="card-title">
                            <span className="dot" style={{ background: pl.color }} />
                            <span>{pl.name}</span>
                          </div>
                          <div style={{ display: 'flex', gap: 4 }}>
                            <button
                              className="btn icon-only"
                              onClick={(e) => {
                                e.stopPropagation();
                                setMapPanel('none');
                                setMobileSidebarCollapsed(true);
                                setModalDraft(placeToDraft(pl));
                              }}
                              title="수정 (지도에서 위치/반경 드래그 가능)"
                            >
                              <Edit3 size={12} />
                            </button>
                            <button
                              className="btn icon-only danger"
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleDeletePlace(pl.id, pl.name);
                              }}
                              title="삭제"
                            >
                              <Trash2 size={12} />
                            </button>
                          </div>
                        </div>
                        <div className="meta-row">
                          <span className="chip">반경 {pl.radius_m}m</span>
                          {pl.ssid && (
                            <span className="chip wifi">
                              <Wifi size={10} />
                              {pl.ssid}
                            </span>
                          )}
                          {pl.bssid && <span className="chip mono">{pl.bssid}</span>}
                          <span className="chip">
                            {pl.match_mode === 'wifi_and_radius'
                              ? '반경+Wi-Fi'
                              : pl.match_mode === 'bssid_only'
                                ? 'BSSID 전용'
                                : '반경 전용'}
                          </span>
                        </div>
                        <div className="meta-row mono">
                          {pl.lat.toFixed(5)}, {pl.lon.toFixed(5)}
                        </div>
                      </div>
                    ))
                  )}
                </>
              )}

              {tab === 'wifi' && (
                <>
                  {timeline && timeline.wifi_summary.length > 0 && (
                    <>
                      <div style={{ fontSize: 11, fontWeight: 700, color: 'var(--accent)' }}>
                        선택 기간 감지된 Wi-Fi ({timeline.wifi_summary.length})
                      </div>
                      {timeline.wifi_summary.map((w, idx) => {
                        const cardKey = `day-wifi-${w.wifi_id ?? idx}`;
                        const isExpanded = expandedWifiCardKey === cardKey;
                        return (
                          <div
                            key={cardKey}
                            className={`card ${isExpanded ? 'selected' : ''}`}
                            onClick={() => {
                              if (w.wifi_id) {
                                void handleSelectWifi(cardKey, w.wifi_id, w.sample_lat, w.sample_lon, w.ssid);
                              } else {
                                setSelectedTarget({
                                  lat: w.sample_lat,
                                  lon: w.sample_lon,
                                  label: `Wi-Fi · ${w.ssid || '(SSID 없음)'}`,
                                  sub: formatDateTime(w.last_tst, timeZone),
                                });
                                setFocusTarget({
                                  lat: w.sample_lat,
                                  lon: w.sample_lon,
                                  zoom: 16,
                                  ts: Date.now(),
                                });
                              }
                            }}
                          >
                            <div className="card-head">
                              <div className="card-title">
                                <Wifi size={13} color="var(--accent)" />
                                <span>{w.ssid || '(SSID 없음)'}</span>
                              </div>
                              <button
                                className="btn mini"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  openNewPlaceModal({
                                    lat: Number(w.sample_lat.toFixed(6)),
                                    lon: Number(w.sample_lon.toFixed(6)),
                                    ssid: w.ssid,
                                    bssid: w.bssid,
                                    name: w.ssid || '',
                                  });
                                }}
                              >
                                + 장소 등록
                              </button>
                            </div>
                            <div className="meta-row">
                              <span className="chip">{w.count.toLocaleString()}pt</span>
                              {w.place_name && <span className="chip place">{w.place_name}</span>}
                              {w.bssid && <span className="chip mono">{w.bssid}</span>}
                            </div>
                            {isExpanded && renderInlineWifiHistory()}
                          </div>
                        );
                      })}
                    </>
                  )}

                  <div
                    style={{
                      fontSize: 11,
                      fontWeight: 700,
                      color: 'var(--muted)',
                      marginTop: 6,
                      display: 'flex',
                      alignItems: 'center',
                      gap: 6,
                    }}
                  >
                    <Search size={12} />
                    전체 누적 Wi-Fi 검색 (클릭 시 연결 날짜/시간 · 최신 위치 표시)
                  </div>
                  <input
                    className="input"
                    placeholder="SSID 또는 BSSID 검색..."
                    value={wifiQuery}
                    onChange={(e) => setWifiQuery(e.target.value)}
                  />

                  {allWifis.map((w) => {
                    const cardKey = `all-wifi-${w.id}`;
                    const isExpanded = expandedWifiCardKey === cardKey;
                    return (
                      <div
                        key={w.id}
                        className={`card ${isExpanded ? 'selected' : ''}`}
                        onClick={() => void handleSelectWifi(cardKey, w.id, w.sample_lat, w.sample_lon, w.ssid)}
                      >
                        <div className="card-head">
                          <div className="card-title">
                            <Wifi size={13} color="var(--accent)" />
                            <span>{w.ssid || '(SSID 없음)'}</span>
                          </div>
                          <div style={{ display: 'flex', gap: 4 }}>
                            <button
                              className="btn mini"
                              onClick={(e) => {
                                e.stopPropagation();
                                setWifiFilterId(w.id);
                                setTab('timeline');
                              }}
                              title="현재 기간에서 이 Wi-Fi 포인트만 보기"
                            >
                              필터
                            </button>
                            {w.sample_lat !== undefined && w.sample_lon !== undefined && (
                              <button
                                className="btn mini"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  openNewPlaceModal({
                                    lat: Number(w.sample_lat!.toFixed(6)),
                                    lon: Number(w.sample_lon!.toFixed(6)),
                                    ssid: w.ssid,
                                    bssid: w.bssid,
                                    name: w.ssid || '',
                                  });
                                }}
                              >
                                + 장소
                              </button>
                            )}
                          </div>
                        </div>
                        <div className="meta-row">
                          <span className="chip">{w.point_count.toLocaleString()}pt</span>
                          {w.bssid && <span className="chip mono">{w.bssid}</span>}
                          <span className="chip">최근 {formatDateTime(w.last_seen, timeZone)}</span>
                        </div>
                        {isExpanded && renderInlineWifiHistory()}
                      </div>
                    );
                  })}
                </>
              )}
            </div>
          </aside>
        </div>
      )}

      <ShareManagerModal
        open={shareModalOpen}
        onClose={() => setShareModalOpen(false)}
        devices={devices}
        timeZone={timeZone}
        currentStartDate={startDate}
        currentEndDate={endDate}
        currentStartTime={startTime}
        currentEndTime={endTime}
      />
    </div>
  );
};
