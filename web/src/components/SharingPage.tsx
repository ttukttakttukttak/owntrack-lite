import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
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
  ExternalLink,
  Eye,
  EyeOff,
  History,
  Layers,
  Lock,
  MapPin,
  Moon,
  Mountain,
  Navigation,
  Pause,
  Play,
  Radio,
  RefreshCw,
  RotateCcw,
  Route,
  Sparkles,
  Sun,
  X,
} from 'lucide-react';
import { api } from '../api';
import {
  MapView,
  MAP_TILE_OPTIONS,
  isValidMapTileKey,
  type LiveMapMarker,
  type MapTileKey,
  type SelectedMapTarget,
} from './MapView';
import { itemKeyOf } from './PointsTableView';
import type {
  DaySummary,
  Place,
  ShareLivePoint,
  SharePublicMeta,
  TimelineItem,
  TimelineResponse,
} from '../types';
import {
  battStatusLabel,
  connLabel,
  dateTimeToUnix,
  formatBatteryText,
  formatDateInput,
  formatDateInputInTz,
  formatDateTime,
  formatDayHeader,
  formatDistance,
  formatDuration,
  formatTime,
  isChargingStatus,
  shiftDateStr,
} from '../utils';

interface Props {
  slug: string;
}

type ThemeMode = 'light' | 'dark';
type ShareViewTab = 'live' | 'history';

interface ProbeMatch {
  item: TimelineItem;
  lat: number;
  lon: number;
  insideStay: boolean;
  deltaSec: number;
  trail: [number, number][];
}

function findInterpolatedProbe(items: TimelineItem[], targetTst: number): ProbeMatch | null {
  if (items.length === 0) return null;
  const trail: [number, number][] = [];
  let prev: TimelineItem | null = null;
  let next: TimelineItem | null = null;

  for (const it of items) {
    if (it.kind === 'stay' && targetTst >= it.start_tst && targetTst <= it.end_tst) {
      trail.push([it.lat, it.lon]);
      return { item: it, lat: it.lat, lon: it.lon, insideStay: true, deltaSec: 0, trail };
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
      return {
        item: dPrev <= dNext ? prev : next,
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
    if (isValidMapTileKey(saved)) return saved;
  } catch {
    // ignore
  }
  return 'osm';
}

function formatRelativeAgo(tst: number, nowSec: number): string {
  const diff = Math.max(0, nowSec - tst);
  if (diff < 15) return '방금 전';
  if (diff < 60) return `${diff}초 전`;
  if (diff < 3600) return `${Math.floor(diff / 60)}분 전`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}시간 전`;
  return `${Math.floor(diff / 86400)}일 전`;
}

export const SharingPage: React.FC<Props> = ({ slug }) => {
  const timeZone = 'Asia/Seoul';
  const [theme, setTheme] = useState<ThemeMode>(getInitialTheme);
  const [tileKey, setTileKey] = useState<MapTileKey>(getInitialTileKey);
  const [layersOpen, setLayersOpen] = useState(false);
  const [datePopoverOpen, setDatePopoverOpen] = useState(false);

  const [meta, setMeta] = useState<SharePublicMeta | null>(null);
  const [notFoundErr, setNotFoundErr] = useState('');
  const [loadingMeta, setLoadingMeta] = useState(true);

  // Password gate
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [unlockBusy, setUnlockBusy] = useState(false);
  const [unlockErr, setUnlockErr] = useState('');

  // Viewer mode & data
  const [viewTab, setViewTab] = useState<ShareViewTab>('live');
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [livePoint, setLivePoint] = useState<ShareLivePoint | null>(null);
  const [timeline, setTimeline] = useState<TimelineResponse | null>(null);
  const [fitKey, setFitKey] = useState('');
  const [activeDays, setActiveDays] = useState<DaySummary[]>([]);
  const [dataLoading, setDataLoading] = useState(false);
  const [dataErr, setDataErr] = useState('');
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));
  const [copiedCoords, setCopiedCoords] = useState(false);

  // History date range
  const [startDate, setStartDate] = useState(() => formatDateInput(new Date()));
  const [endDate, setEndDate] = useState(() => formatDateInput(new Date()));
  const [didInitHistoryDates, setDidInitHistoryDates] = useState(false);

  // Map layers & selection
  const [showRoute, setShowRoute] = useState(true);
  const [showPoints, setShowPoints] = useState(true);
  const [showPlaces, setShowPlaces] = useState(true);
  const [collapse, setCollapse] = useState(true);
  const [autoStay, setAutoStay] = useState(true);
  const [smoothSpikes, setSmoothSpikes] = useState(true);
  const [showRadii, setShowRadii] = useState(true);
  const [showRaw, setShowRaw] = useState(false);
  const [maxAcc, setMaxAcc] = useState(150);
  const [sharePlaces, setSharePlaces] = useState<Place[]>([]);
  const [selectedItemKey, setSelectedItemKey] = useState<string | null>(null);
  const [selectedTarget, setSelectedTarget] = useState<SelectedMapTarget | null>(null);
  const [focusTarget, setFocusTarget] = useState<{
    lat: number;
    lon: number;
    zoom?: number;
    ts: number;
  } | null>(null);
  const [desktopSidebarCollapsed, setDesktopSidebarCollapsed] = useState(false);
  const [mobileSidebarCollapsed, setMobileSidebarCollapsed] = useState(true);

  // Playback
  const [probeOpen, setProbeOpen] = useState(false);
  const [probeTst, setProbeTst] = useState(0);
  const [isPlaying, setIsPlaying] = useState(false);
  const [playSpeed, setPlaySpeed] = useState(600);
  const [followCamera, setFollowCamera] = useState(true);
  const didInitialLiveFitRef = useRef(false);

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

  // Tick every 10s so "N초 전" stays fresh
  useEffect(() => {
    const id = window.setInterval(() => setNowSec(Math.floor(Date.now() / 1000)), 10000);
    return () => window.clearInterval(id);
  }, []);

  // Load initial share metadata
  useEffect(() => {
    setLoadingMeta(true);
    setNotFoundErr('');
    api
      .getPublicShare(slug, true)
      .then((m) => {
        setMeta(m);
        document.title = `${m.name} · OwnTrack Lite`;
        if (m.mode === 'history') {
          setViewTab('history');
        } else {
          setViewTab('live');
        }
      })
      .catch((e) => {
        let msg = e instanceof Error ? e.message : '공유 링크를 찾을 수 없습니다.';
        try {
          const parsed = JSON.parse(msg);
          if (parsed?.error) msg = parsed.error;
        } catch {
          // plain text error
        }
        setNotFoundErr(msg);
      })
      .finally(() => setLoadingMeta(false));
  }, [slug]);

  const handleUnlock = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!password) {
      setUnlockErr('비밀번호를 입력하세요.');
      return;
    }
    setUnlockBusy(true);
    setUnlockErr('');
    try {
      await api.unlockPublicShare(slug, password);
      const refreshed = await api.getPublicShare(slug, false);
      setMeta(refreshed);
      setPassword('');
    } catch (err) {
      let msg = err instanceof Error ? err.message : '비밀번호가 올바르지 않습니다.';
      try {
        const parsed = JSON.parse(msg);
        if (parsed?.error) msg = parsed.error;
      } catch {
        // plain text
      }
      setUnlockErr(msg);
    } finally {
      setUnlockBusy(false);
    }
  };

  // Allowed history bounds
  const minAllowedDate = useMemo(() => {
    if (!meta || !meta.from_tst || meta.from_tst <= 0) return '';
    return formatDateInputInTz(meta.from_tst, timeZone);
  }, [meta]);

  const maxAllowedDate = useMemo(() => {
    if (!meta) return formatDateInput(new Date());
    if (meta.mode === 'history' && meta.to_tst && meta.to_tst > 0) {
      return formatDateInputInTz(meta.to_tst, timeZone);
    }
    return formatDateInput(new Date());
  }, [meta]);

  // Load active days & initialize history date window once unlocked
  useEffect(() => {
    if (!meta?.unlocked || meta.mode === 'live') return;
    let cancelled = false;
    api
      .getPublicShareDays(slug)
      .then((days) => {
        if (cancelled) return;
        setActiveDays(days);
        if (!didInitHistoryDates) {
          if (meta.mode === 'history' && meta.from_tst && meta.to_tst) {
            const spanDays = (meta.to_tst - meta.from_tst) / 86400;
            if (spanDays <= 7) {
              setStartDate(formatDateInputInTz(meta.from_tst, timeZone));
              setEndDate(formatDateInputInTz(meta.to_tst, timeZone));
            } else if (days.length > 0) {
              setStartDate(days[0].date);
              setEndDate(days[0].date);
            } else {
              setStartDate(formatDateInputInTz(meta.to_tst, timeZone));
              setEndDate(formatDateInputInTz(meta.to_tst, timeZone));
            }
          } else if (days.length > 0) {
            setStartDate(days[0].date);
            setEndDate(days[0].date);
          }
          setDidInitHistoryDates(true);
        }
      })
      .catch(() => {
        if (!cancelled && !didInitHistoryDates) {
          if (meta.from_tst && meta.to_tst) {
            setStartDate(formatDateInputInTz(meta.from_tst, timeZone));
            setEndDate(formatDateInputInTz(meta.to_tst, timeZone));
          }
          setDidInitHistoryDates(true);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [meta, slug, didInitHistoryDates]);

  // Load sanitized places (radii only) when owner enabled allow_advanced_layers + show_places
  useEffect(() => {
    if (!meta?.unlocked || !meta.allow_advanced_layers || !meta.show_places) {
      setSharePlaces([]);
      return;
    }
    api
      .getPublicSharePlaces(slug)
      .then(setSharePlaces)
      .catch(() => setSharePlaces([]));
  }, [meta, slug]);

  // Live polling fetcher
  const loadLive = useCallback(
    async (silent = false) => {
      if (!meta?.unlocked || meta.mode === 'history') return;
      if (!silent) setDataLoading(true);
      setDataErr('');
      try {
        const wantTrail = (meta.live_trail_hours ?? 0) > 0;
        const res = await api.getPublicShareLive(
          slug,
          meta.allow_advanced_layers
            ? {
                trail: wantTrail,
                maxAcc,
                collapse,
                autoStay,
                smooth: smoothSpikes,
                raw: showRaw,
              }
            : wantTrail
        );
        setLivePoint(res.latest);
        setNowSec(res.server_time || Math.floor(Date.now() / 1000));
        if (wantTrail && res.trail) {
          setTimeline(res.trail);
        } else {
          setTimeline({
            raw_count: 0,
            filtered_noise: 0,
            collapsed_count: 0,
            total_distance_m: 0,
            items: [],
            route: [],
            wifi_summary: [],
          });
        }
        if (!didInitialLiveFitRef.current) {
          didInitialLiveFitRef.current = true;
          setFitKey(`live:${slug}`);
          if (res.latest && (!res.trail || res.trail.route.length === 0)) {
            setFocusTarget({
              lat: res.latest.lat,
              lon: res.latest.lon,
              zoom: 16,
              ts: Date.now(),
            });
          }
        }
      } catch (e) {
        if (!silent) {
          setDataErr(e instanceof Error ? e.message : '실시간 위치를 불러오지 못했습니다.');
        }
      } finally {
        if (!silent) setDataLoading(false);
      }
    },
    [meta, slug, maxAcc, collapse, autoStay, smoothSpikes, showRaw]
  );

  useEffect(() => {
    if (!meta?.unlocked || viewTab !== 'live' || meta.mode === 'history') return;
    void loadLive(false);
    if (!autoRefresh) return;
    const id = window.setInterval(() => {
      void loadLive(true);
    }, 15000);
    return () => window.clearInterval(id);
  }, [meta, viewTab, autoRefresh, loadLive]);

  // History timeline fetcher
  const loadHistory = useCallback(async () => {
    if (!meta?.unlocked || viewTab !== 'history' || !didInitHistoryDates) return;
    setDataLoading(true);
    setDataErr('');
    try {
      const from = dateTimeToUnix(startDate, '00:00', timeZone, false);
      const to = dateTimeToUnix(endDate, '23:59', timeZone, true);
      const res = await api.getPublicShareTimeline(
        slug,
        meta.allow_advanced_layers
          ? {
              from,
              to,
              maxAcc,
              collapse,
              autoStay,
              smooth: smoothSpikes,
              raw: showRaw,
            }
          : { from, to }
      );
      setTimeline(res);
      setFitKey(`hist:${slug}:${from}:${to}`);
    } catch (e) {
      setDataErr(e instanceof Error ? e.message : '이동 기록을 불러오지 못했습니다.');
    } finally {
      setDataLoading(false);
    }
  }, [
    meta,
    viewTab,
    didInitHistoryDates,
    startDate,
    endDate,
    slug,
    maxAcc,
    collapse,
    autoStay,
    smoothSpikes,
    showRaw,
  ]);

  useEffect(() => {
    if (viewTab === 'history') {
      void loadHistory();
    }
  }, [viewTab, loadHistory]);

  // Playback animation loop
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
        const next = cur + dtSec * playSpeed;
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
  }, [isPlaying, playSpeed, timeline]);

  const probeMatch = useMemo(() => {
    if (!probeOpen || !timeline || probeTst <= 0) return null;
    return findInterpolatedProbe(timeline.items, probeTst);
  }, [probeOpen, timeline, probeTst]);

  const probeMarker = useMemo(() => {
    if (!probeMatch) return null;
    const it = probeMatch.item;
    const timeLabel = formatTime(Math.round(probeTst), timeZone);
    return {
      lat: probeMatch.lat,
      lon: probeMatch.lon,
      label: probeMatch.insideStay ? `${it.place_name || '체류 중'} · ${timeLabel}` : timeLabel,
      sub: connLabel(it.conn),
      isPlaying,
      followCamera: isPlaying && followCamera,
      trail: probeMatch.trail,
    };
  }, [probeMatch, probeTst, isPlaying, followCamera]);

  const liveMarker: LiveMapMarker | null = useMemo(() => {
    if (viewTab !== 'live' || !livePoint) return null;
    return {
      lat: livePoint.lat,
      lon: livePoint.lon,
      label: livePoint.place_name || 'LIVE 현재 위치',
      sub: formatRelativeAgo(livePoint.tst, nowSec),
      acc: livePoint.acc,
    };
  }, [viewTab, livePoint, nowSec]);

  const visibleItems = useMemo(() => {
    if (!timeline) return [];
    return timeline.items
      .map((item, idx) => ({ item, key: itemKeyOf(item, idx) }))
      .reverse()
      .slice(0, 500);
  }, [timeline]);

  const clampDate = (d: string) => {
    let out = d;
    if (minAllowedDate && out < minAllowedDate) out = minAllowedDate;
    if (maxAllowedDate && out > maxAllowedDate) out = maxAllowedDate;
    return out;
  };

  const shiftDays = (delta: number) => {
    const nextStart = clampDate(shiftDateStr(startDate, delta));
    const nextEnd = clampDate(shiftDateStr(endDate, delta));
    setStartDate(nextStart);
    setEndDate(nextEnd < nextStart ? nextStart : nextEnd);
  };

  const copyLiveCoords = async () => {
    if (!livePoint) return;
    const txt = `${livePoint.lat.toFixed(6)}, ${livePoint.lon.toFixed(6)}`;
    try {
      await navigator.clipboard.writeText(txt);
    } catch {
      // ignore
    }
    setCopiedCoords(true);
    window.setTimeout(() => setCopiedCoords(false), 1800);
  };

  const handleSelectItem = useCallback((item: TimelineItem, key: string) => {
    setSelectedItemKey(key);
    setSelectedTarget({
      lat: item.lat,
      lon: item.lon,
      label:
        item.kind === 'stay'
          ? item.place_name || '체류 장소'
          : formatTime(item.start_tst, timeZone),
      sub:
        item.kind === 'stay'
          ? `${formatTime(item.start_tst, timeZone)}~${formatTime(item.end_tst, timeZone)}`
          : connLabel(item.conn),
    });
    setFocusTarget({
      lat: item.lat,
      lon: item.lon,
      zoom: item.kind === 'stay' ? 16 : 17,
      ts: Date.now(),
    });
  }, []);

  // 1. Loading
  if (loadingMeta) {
    return (
      <div className="login-page">
        <div style={{ color: 'var(--muted)' }}>공유 위치 정보를 불러오는 중...</div>
      </div>
    );
  }

  // 2. Not Found / Expired / Disabled
  if (notFoundErr || !meta) {
    return (
      <div className="login-page">
        <div className="login-card" style={{ textAlign: 'center' }}>
          <div className="login-icon" style={{ margin: '0 auto 12px' }}>
            <Navigation size={20} />
          </div>
          <h2 style={{ margin: '0 0 6px', fontSize: 16 }}>공유 링크를 열 수 없습니다</h2>
          <p style={{ margin: 0, fontSize: 12.5, color: 'var(--muted)', lineHeight: 1.5 }}>
            {notFoundErr || '공유 링크가 존재하지 않거나 만료되었습니다.'}
          </p>
        </div>
      </div>
    );
  }

  // 3. Password Gate
  if (meta.requires_password && !meta.unlocked) {
    return (
      <div className="login-page">
        <form className="login-card" onSubmit={handleUnlock}>
          <div className="login-header">
            <div className="login-icon">
              <Lock size={19} />
            </div>
            <div style={{ minWidth: 0 }}>
              <h2 style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {meta.name}
              </h2>
              <p>
                {meta.mode === 'live'
                  ? '실시간 위치 공유 · 비밀번호 필요'
                  : meta.mode === 'history'
                    ? '과거 이동 기록 공유 · 비밀번호 필요'
                    : '실시간 + 과거 위치 공유 · 비밀번호 필요'}
              </p>
            </div>
          </div>

          <div className="field" style={{ marginBottom: 14 }}>
            <label>공유 비밀번호</label>
            <div style={{ display: 'flex', gap: 6 }}>
              <input
                className="input"
                style={{ flex: 1 }}
                type={showPassword ? 'text' : 'password'}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="비밀번호를 입력하세요"
                autoFocus
              />
              <button
                type="button"
                className="btn icon-only"
                onClick={() => setShowPassword((v) => !v)}
                title={showPassword ? '숨기기' : '보기'}
              >
                {showPassword ? <EyeOff size={14} /> : <Eye size={14} />}
              </button>
            </div>
          </div>

          {unlockErr && <div className="login-error">{unlockErr}</div>}

          <button className="btn primary login-submit" type="submit" disabled={unlockBusy}>
            <Lock size={14} />
            {unlockBusy ? '확인 중...' : '위치 보기'}
          </button>
        </form>
      </div>
    );
  }

  // 4. Unlocked Shared Map View
  const dateDisplayLabel = startDate === endDate ? startDate : `${startDate} ~ ${endDate}`;

  return (
    <div className="app-shell">
      {/* Shared Viewer Header */}
      <header className="nav-header">
        <div className="nav-left" style={{ minWidth: 0 }}>
          <div className="brand-btn" style={{ cursor: 'default' }}>
            <Navigation size={16} />
            <span style={{ maxWidth: 200, overflow: 'hidden', textOverflow: 'ellipsis' }}>
              {meta.name}
            </span>
          </div>
          {viewTab === 'live' && meta.mode !== 'history' && (
            <span className="ot-link-live-pill">
              <span className="ot-link-live-dot" />
              LIVE
            </span>
          )}
          {meta.mode === 'history' && (
            <span className="chip hide-xs">
              <History size={11} />
              과거 기록
            </span>
          )}
        </div>

        <nav className="nav-center">
          {meta.mode === 'live_and_history' && (
            <>
              <button
                className={`nav-link ${viewTab === 'live' ? 'active' : ''}`}
                onClick={() => {
                  setViewTab('live');
                  setProbeOpen(false);
                  setIsPlaying(false);
                  setDatePopoverOpen(false);
                }}
              >
                <Radio size={14} />
                <span>실시간</span>
              </button>
              <button
                className={`nav-link ${viewTab === 'history' ? 'active' : ''}`}
                onClick={() => {
                  setViewTab('history');
                  setProbeOpen(false);
                  setIsPlaying(false);
                }}
              >
                <History size={14} />
                <span>과거 기록</span>
              </button>
            </>
          )}
        </nav>

        <div className="nav-right">
          {viewTab === 'live' && meta.mode !== 'history' && (
            <>
              <button
                className={`btn mini ${autoRefresh ? 'active' : ''}`}
                onClick={() => setAutoRefresh((v) => !v)}
                title="15초마다 자동 새로고침"
              >
                <RefreshCw size={12} className={dataLoading ? 'spin' : ''} />
                <span className="hide-xs">{autoRefresh ? '자동 갱신' : '수동'}</span>
              </button>
              <button
                className="btn mini"
                onClick={() => void loadLive(false)}
                title="지금 새로고침"
              >
                <Crosshair size={12} />
                <span className="hide-sm">새로고침</span>
              </button>
            </>
          )}
          <button
            className="btn mini icon-only"
            onClick={() => setTheme((t) => (t === 'light' ? 'dark' : 'light'))}
            title={theme === 'light' ? '다크 모드로 전환' : '라이트 모드로 전환'}
          >
            {theme === 'light' ? <Moon size={14} /> : <Sun size={14} />}
          </button>
        </div>
      </header>

      {dataErr && <div className="banner-error">{dataErr}</div>}

      <div className="workspace">
        <div className="main-stage">
          <MapView
            readOnly
            timeline={timeline}
            fitKey={fitKey}
            places={sharePlaces}
            timeZone={timeZone}
            tileKey={tileKey}
            showRoute={showRoute}
            showPoints={showPoints}
            showPlaces={showPlaces}
            showRadii={Boolean(meta.allow_advanced_layers && meta.show_places && showRadii)}
            showRaw={Boolean(meta.allow_advanced_layers && showRaw)}
            probeMarker={probeMarker}
            liveMarker={liveMarker}
            selectedTarget={selectedTarget}
            focusTarget={focusTarget}
            onSelectTimelineItem={handleSelectItem}
            onClearSelection={() => {
              setSelectedItemKey(null);
              setSelectedTarget(null);
            }}
          >
            {/* Left Floating Tool Rail */}
            <div className="map-tool-rail">
              {viewTab === 'history' && (
                <button
                  className={`rail-btn ${datePopoverOpen ? 'active' : ''}`}
                  onClick={() => {
                    setDatePopoverOpen((v) => !v);
                    setLayersOpen(false);
                  }}
                  title="날짜 선택"
                >
                  <Calendar size={16} />
                </button>
              )}
              <button
                className={`rail-btn ${layersOpen ? 'active' : ''}`}
                onClick={() => {
                  setLayersOpen((v) => !v);
                  setDatePopoverOpen(false);
                }}
                title="지도 스타일 · 레이어"
              >
                <Layers size={16} />
              </button>
              <button
                className={`rail-btn ${probeOpen ? 'active' : ''}`}
                disabled={!timeline || timeline.items.length === 0}
                onClick={() => {
                  if (!timeline || timeline.items.length === 0) return;
                  if (probeOpen) {
                    setIsPlaying(false);
                    setProbeOpen(false);
                  } else {
                    setProbeTst(timeline.items[0].start_tst);
                    setProbeOpen(true);
                    setIsPlaying(true);
                  }
                }}
                title="경로 재생"
              >
                {probeOpen ? <Pause size={16} /> : <Play size={16} />}
              </button>
              {viewTab === 'live' && livePoint && (
                <button
                  className="rail-btn"
                  onClick={() =>
                    setFocusTarget({
                      lat: livePoint.lat,
                      lon: livePoint.lon,
                      zoom: 16,
                      ts: Date.now(),
                    })
                  }
                  title="현재 위치로 이동"
                >
                  <Crosshair size={16} />
                </button>
              )}
            </div>

            {/* Top-Left History Date Pill */}
            {viewTab === 'history' && (
              <div className="map-top-left-bar">
                <div className="map-date-pill">
                  <button
                    className="date-step-btn"
                    onClick={() => shiftDays(-1)}
                    disabled={Boolean(minAllowedDate && startDate <= minAllowedDate)}
                    title="하루 이전"
                  >
                    <ChevronLeft size={14} />
                  </button>
                  <button
                    className={`date-label-btn ${datePopoverOpen ? 'open' : ''}`}
                    onClick={() => {
                      setDatePopoverOpen((v) => !v);
                      setLayersOpen(false);
                    }}
                  >
                    <Calendar size={13} color="var(--accent)" />
                    <span>{dateDisplayLabel}</span>
                    <ChevronDown size={12} />
                  </button>
                  <button
                    className="date-step-btn"
                    onClick={() => shiftDays(1)}
                    disabled={Boolean(maxAllowedDate && endDate >= maxAllowedDate)}
                    title="하루 다음"
                  >
                    <ChevronRight size={14} />
                  </button>
                </div>
                {timeline && (
                  <span className="chip" style={{ background: 'var(--overlay-bg)' }}>
                    <strong>{formatDistance(timeline.total_distance_m)}</strong>
                  </span>
                )}
              </div>
            )}

            {/* Date Picker Popover (clamped to allowed range) */}
            {viewTab === 'history' && datePopoverOpen && (
              <div className="map-floating-popover">
                <div className="map-popover-head">
                  <span>기간 선택</span>
                  <button
                    className="btn mini icon-only"
                    onClick={() => setDatePopoverOpen(false)}
                  >
                    <X size={13} />
                  </button>
                </div>
                <div className="map-popover-body">
                  {meta.mode === 'history' && meta.from_tst && meta.to_tst && (
                    <div style={{ fontSize: 11, color: 'var(--muted)' }}>
                      공유 허용 범위: {formatDateInputInTz(meta.from_tst, timeZone)} ~{' '}
                      {formatDateInputInTz(meta.to_tst, timeZone)}
                    </div>
                  )}
                  <div className="popover-date-grid">
                    <input
                      type="date"
                      className="input"
                      min={minAllowedDate || undefined}
                      max={maxAllowedDate || undefined}
                      value={startDate}
                      onChange={(e) => {
                        const v = clampDate(e.target.value);
                        setStartDate(v);
                        if (v > endDate) setEndDate(v);
                      }}
                    />
                    <input
                      type="date"
                      className="input"
                      min={minAllowedDate || undefined}
                      max={maxAllowedDate || undefined}
                      value={endDate}
                      onChange={(e) => {
                        const v = clampDate(e.target.value);
                        setEndDate(v);
                        if (v < startDate) setStartDate(v);
                      }}
                    />
                  </div>
                  {meta.mode === 'history' && meta.from_tst && meta.to_tst && (
                    <button
                      className="btn mini primary"
                      onClick={() => {
                        setStartDate(formatDateInputInTz(meta.from_tst!, timeZone));
                        setEndDate(formatDateInputInTz(meta.to_tst!, timeZone));
                        setDatePopoverOpen(false);
                      }}
                    >
                      전체 공유 기간 보기
                    </button>
                  )}
                  {activeDays.length > 0 && (
                    <div className="popover-section">
                      <div className="popover-label">기록이 있는 날짜 ({activeDays.length}일)</div>
                      <div className="ot-link-days-grid">
                        {activeDays.slice(0, 24).map((d) => (
                          <button
                            key={d.date}
                            className={`btn mini ${startDate === d.date && endDate === d.date ? 'active' : ''}`}
                            onClick={() => {
                              setStartDate(d.date);
                              setEndDate(d.date);
                              setDatePopoverOpen(false);
                            }}
                          >
                            {d.date.slice(5)}
                          </button>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
              </div>
            )}

            {/* Map Style & Layer Popover */}
            {layersOpen && (
              <div className="map-floating-popover">
                <div className="map-popover-head">
                  <span>지도 스타일 · 레이어</span>
                  <button
                    className="btn mini icon-only"
                    onClick={() => setLayersOpen(false)}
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
                      >
                        <MapPin size={16} />
                        <span>장소 표시</span>
                      </button>
                      {meta.allow_advanced_layers && (
                        <>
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
                            title="5분 이상 · 50m 이내 머문 방문지를 자동으로 한 점으로 합쳐 표시"
                          >
                            <Navigation size={15} />
                            <span>자동 방문</span>
                          </button>
                          <button
                            className={`layer-tile ${smoothSpikes ? 'active' : ''}`}
                            onClick={() => setSmoothSpikes((v) => !v)}
                            title="실내 GPS 튐 및 단발성 튀는 점 자동 보정"
                          >
                            <Sparkles size={15} />
                            <span>튀는 점 보정</span>
                          </button>
                          {meta.show_places && (
                            <button
                              className={`layer-tile ${showRadii ? 'active' : ''}`}
                              onClick={() => setShowRadii((v) => !v)}
                            >
                              <Crosshair size={16} />
                              <span>장소 반경</span>
                            </button>
                          )}
                          <button
                            className={`layer-tile ${showRaw ? 'active' : ''}`}
                            onClick={() => setShowRaw((v) => !v)}
                          >
                            <Layers size={16} />
                            <span>원본 겹치기</span>
                          </button>
                        </>
                      )}
                    </div>
                  </div>
                  {meta.allow_advanced_layers && (
                    <div className="popover-section">
                      <div className="popover-label">실외 GPS 정확도 필터</div>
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
                  )}
                  <div className="popover-section">
                    <div className="popover-label">지도 스타일</div>
                    <div className="map-style-grid">
                      {MAP_TILE_OPTIONS.map((opt) => (
                        <button
                          key={opt.key}
                          className={`map-style-card ${tileKey === opt.key ? 'active' : ''}`}
                          onClick={() => setTileKey(opt.key)}
                        >
                          <div className="map-style-title">{opt.label}</div>
                          <div className="map-style-sub">{opt.sub}</div>
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
              </div>
            )}

            {/* Live Status Floating Card */}
            {viewTab === 'live' && meta.mode !== 'history' && (
              <div className="ot-link-live-card">
                {livePoint ? (
                  <>
                    <div className="ot-link-live-card-head">
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                        <span className="ot-link-live-dot" />
                        <strong style={{ fontSize: 13.5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {livePoint.place_name || '현재 위치'}
                        </strong>
                      </div>
                      <span className="chip" style={{ fontSize: 10.5 }}>
                        {formatRelativeAgo(livePoint.tst, nowSec)}
                      </span>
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
                          {isChargingStatus(livePoint.bs)
                            ? ` ${battStatusLabel(livePoint.bs)}`
                            : ''}
                        </span>
                      )}
                      {livePoint.alt !== undefined && (
                        <span>
                          <Mountain size={11} style={{ verticalAlign: '-1px' }} /> {Math.round(livePoint.alt)}m
                        </span>
                      )}
                      {livePoint.vel !== undefined && livePoint.vel > 0 && (
                        <span>{livePoint.vel.toFixed(1)} km/h</span>
                      )}
                    </div>

                    <div className="ot-link-live-actions">
                      <button
                        className="btn mini primary"
                        onClick={() =>
                          setFocusTarget({
                            lat: livePoint.lat,
                            lon: livePoint.lon,
                            zoom: 16,
                            ts: Date.now(),
                          })
                        }
                      >
                        <Crosshair size={11} />
                        위치로
                      </button>
                      <button className="btn mini" onClick={() => void copyLiveCoords()}>
                        {copiedCoords ? <Check size={11} /> : <Copy size={11} />}
                        {copiedCoords ? '복사됨' : '좌표'}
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
                  </>
                ) : (
                  <div style={{ fontSize: 12, color: 'var(--muted)' }}>
                    {dataLoading ? '위치 데이터를 불러오는 중...' : '기록된 위치 데이터가 아직 없습니다.'}
                  </div>
                )}
              </div>
            )}

            {/* Playback Card */}
            {probeOpen && timeline && timeline.items.length > 0 && (
              <div className="map-playback-card">
                <div className="playback-top-row">
                  <div className="playback-meta-left">
                    <button
                      className="btn mini primary"
                      onClick={() => {
                        const first = timeline.items[0].start_tst;
                        const last = timeline.items[timeline.items.length - 1].end_tst;
                        if (isPlaying) {
                          setIsPlaying(false);
                        } else {
                          if (probeTst < first || probeTst >= last - 5) setProbeTst(first);
                          setIsPlaying(true);
                        }
                      }}
                    >
                      {isPlaying ? <Pause size={12} /> : <Play size={12} />}
                      {isPlaying ? '정지' : '재생'}
                    </button>
                    <button
                      className="btn mini"
                      onClick={() => {
                        setIsPlaying(false);
                        setProbeTst(timeline.items[0].start_tst);
                      }}
                    >
                      <RotateCcw size={11} />
                    </button>
                    <span className="scrubber-time mono">
                      {formatDateTime(Math.round(probeTst), timeZone)}
                    </span>
                  </div>
                  <div className="playback-meta-right">
                    <select
                      className="select"
                      value={playSpeed}
                      onChange={(e) => setPlaySpeed(Number(e.target.value))}
                      style={{ padding: '2px 6px', fontSize: 11 }}
                    >
                      <option value={60}>1분/초</option>
                      <option value={300}>5분/초</option>
                      <option value={600}>10분/초</option>
                      <option value={1800}>30분/초</option>
                      <option value={3600}>1시간/초</option>
                    </select>
                    <button
                      className="btn mini icon-only"
                      onClick={() => {
                        setIsPlaying(false);
                        setProbeOpen(false);
                      }}
                    >
                      <X size={12} />
                    </button>
                  </div>
                </div>
                <div className="playback-slider-row">
                  <input
                    className="scrubber-slider"
                    type="range"
                    min={timeline.items[0].start_tst}
                    max={Math.max(
                      timeline.items[0].start_tst + 1,
                      timeline.items[timeline.items.length - 1].end_tst
                    )}
                    value={Math.round(probeTst)}
                    onChange={(e) => {
                      setIsPlaying(false);
                      setProbeTst(Number(e.target.value));
                    }}
                  />
                </div>
                <div className="playback-bottom-row">
                  <label className="playback-check">
                    <input
                      type="checkbox"
                      checked={followCamera}
                      onChange={(e) => setFollowCamera(e.target.checked)}
                    />
                    카메라 추적
                  </label>
                  {probeMatch?.item.address && (
                    <span className="playback-addr">{probeMatch.item.address}</span>
                  )}
                </div>
              </div>
            )}
          </MapView>

          <button
            className="sidebar-desktop-toggle hide-sm"
            onClick={() => setDesktopSidebarCollapsed((v) => !v)}
            title={desktopSidebarCollapsed ? '타임라인 열기' : '타임라인 접기'}
          >
            {desktopSidebarCollapsed ? <ChevronLeft size={14} /> : <ChevronRight size={14} />}
          </button>
        </div>

        {/* Right Timeline Sidebar */}
        <aside
          className={`sidebar ${desktopSidebarCollapsed ? 'desktop-collapsed' : ''} ${
            mobileSidebarCollapsed ? 'mobile-collapsed' : ''
          }`}
        >
          <div
            className="sidebar-mobile-bar"
            onClick={() => setMobileSidebarCollapsed((v) => !v)}
          >
            <div style={{ width: '100%' }}>
              <div className="sidebar-mobile-handle" />
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <strong style={{ fontSize: 12 }}>
                  {viewTab === 'live' ? '최근 이동 경로' : '이동 타임라인'} ({visibleItems.length})
                </strong>
                {mobileSidebarCollapsed ? <ChevronUp size={15} /> : <ChevronDown size={15} />}
              </div>
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderBottom: '1px solid var(--border)',
              background: 'var(--panel-alt)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
            }}
          >
            <strong style={{ fontSize: 12.5 }}>
              {viewTab === 'live'
                ? meta.live_trail_hours
                  ? `최근 ${meta.live_trail_hours}시간 기록`
                  : '실시간 위치'
                : `이동 기록 · ${dateDisplayLabel}`}
            </strong>
            {timeline && timeline.total_distance_m > 0 && (
              <span className="chip">{formatDistance(timeline.total_distance_m)}</span>
            )}
          </div>

          <div className="sidebar-body">
            {visibleItems.length === 0 ? (
              <div className="empty-box" style={{ fontSize: 12 }}>
                {viewTab === 'live' && !meta.live_trail_hours
                  ? '현재 위치만 공유하도록 설정된 링크입니다.'
                  : '표시할 이동 기록이 없습니다.'}
              </div>
            ) : (
              visibleItems.map(({ item, key }, idx) => {
                const dayHdr = formatDayHeader(item.start_tst, timeZone);
                const prevDayHdr =
                  idx > 0 ? formatDayHeader(visibleItems[idx - 1].item.start_tst, timeZone) : '';
                const showDayDivider = idx === 0 || dayHdr !== prevDayHdr;

                return (
                  <React.Fragment key={key}>
                    {showDayDivider && <div className="day-divider">{dayHdr}</div>}
                    <div
                      className={`card ${selectedItemKey === key ? 'selected' : ''}`}
                      onClick={() => handleSelectItem(item, key)}
                    >
                      <div className="card-head">
                        <div className="card-title">
                          <span
                            className="dot"
                            style={{
                              background:
                                item.kind === 'stay'
                                  ? item.place_color || '#0284c7'
                                  : '#334155',
                            }}
                          />
                          <span>
                            {item.kind === 'stay'
                              ? item.place_name || '방문 장소'
                              : formatTime(item.start_tst, timeZone)}
                          </span>
                        </div>
                        {item.kind === 'stay' && (
                          <span className="chip place">{formatDuration(item.duration_sec)}</span>
                        )}
                      </div>
                      {item.address && <div className="addr-line">{item.address}</div>}
                      <div className="meta-row">
                        <span className="mono">
                          {item.kind === 'stay'
                            ? `${formatTime(item.start_tst, timeZone)} ~ ${formatTime(item.end_tst, timeZone)}`
                            : `${item.lat.toFixed(5)}, ${item.lon.toFixed(5)}`}
                        </span>
                        {item.batt !== undefined && (
                          <span>배터리 {formatBatteryText(item.batt, item.bs)}</span>
                        )}
                      </div>
                    </div>
                  </React.Fragment>
                );
              })
            )}
          </div>
        </aside>
      </div>
    </div>
  );
};
