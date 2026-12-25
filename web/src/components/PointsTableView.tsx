import React, { useMemo, useState } from 'react';
import {
  ArrowDownUp,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Layers,
  List,
  MapPin,
  Maximize2,
  Minimize2,
  Search,
  X,
} from 'lucide-react';
import type { RawPoint, TimelineItem } from '../types';
import { connLabel, formatBatteryText, formatDateTime, formatDuration } from '../utils';

interface Props {
  items: TimelineItem[];
  rawPoints: RawPoint[];
  timeZone: string;
  selectedKey: string | null;
  pageMode?: boolean;
  fullscreen?: boolean;
  onToggleFullscreen?: () => void;
  onClose?: () => void;
  onSelectItem: (item: TimelineItem, key: string) => void;
  onSelectRawPoint: (pt: RawPoint, key: string) => void;
}

export function itemKeyOf(item: TimelineItem, origIdx: number): string {
  if (item.point_id) {
    return `pt-${item.point_id}`;
  }
  if (item.kind === 'stay') {
    return `stay-${item.place_id ?? 'auto'}-${item.start_tst}`;
  }
  return `${item.kind}-${item.start_tst}-${origIdx}`;
}

export const PointsTableView: React.FC<Props> = ({
  items,
  rawPoints,
  timeZone,
  selectedKey,
  pageMode = false,
  fullscreen = false,
  onToggleFullscreen,
  onClose,
  onSelectItem,
  onSelectRawPoint,
}) => {
  const [viewMode, setViewMode] = useState<'grouped' | 'all_raw'>('grouped');
  const [query, setQuery] = useState('');
  const [kindFilter, setKindFilter] = useState<'all' | 'stay' | 'point' | 'wifi'>('all');
  const [sortDesc, setSortDesc] = useState(true);
  const [page, setPage] = useState(1);
  const [expandedStays, setExpandedStays] = useState<Record<string, number>>({});
  const pageSize = 100;

  const indexed = useMemo(
    () => items.map((item, idx) => ({ item, key: itemKeyOf(item, idx), seq: idx + 1 })),
    [items]
  );

  // Map raw points belonging to each stay time window using binary search on ascending rawPoints
  const getStayRawPoints = useMemo(() => {
    return (startTst: number, endTst: number): RawPoint[] => {
      if (rawPoints.length === 0) return [];
      // Binary search first index with tst >= startTst
      let lo = 0;
      let hi = rawPoints.length;
      while (lo < hi) {
        const mid = (lo + hi) >>> 1;
        if (rawPoints[mid].tst < startTst) lo = mid + 1;
        else hi = mid;
      }
      const out: RawPoint[] = [];
      for (let i = lo; i < rawPoints.length; i++) {
        if (rawPoints[i].tst > endTst) break;
        out.push(rawPoints[i]);
      }
      return sortDesc ? out.reverse() : out;
    };
  }, [rawPoints, sortDesc]);

  const filteredGrouped = useMemo(() => {
    const q = query.trim().toLowerCase();
    const out = indexed.filter(({ item }) => {
      if (kindFilter === 'stay' && item.kind !== 'stay') return false;
      if (kindFilter === 'point' && item.kind !== 'point') return false;
      if (kindFilter === 'wifi' && !item.ssid && !item.bssid && !(item.ssids?.length)) return false;
      if (!q) return true;
      const hay = [
        item.place_name || '',
        item.address || '',
        item.ssid || '',
        item.bssid || '',
        ...(item.ssids || []),
        item.client_ip || '',
        ...(item.client_ips || []),
        item.tid || '',
        `${item.lat.toFixed(6)},${item.lon.toFixed(6)}`,
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
    return sortDesc ? out.slice().reverse() : out;
  }, [indexed, query, kindFilter, sortDesc]);

  const filteredRaw = useMemo(() => {
    if (viewMode !== 'all_raw') return [];
    const q = query.trim().toLowerCase();
    const out: { pt: RawPoint; key: string; seq: number }[] = [];
    for (let i = 0; i < rawPoints.length; i++) {
      const pt = rawPoints[i];
      if (kindFilter === 'wifi' && !pt.ssid && !pt.bssid) continue;
      if (q) {
        const hay = [
          pt.address || '',
          pt.ssid || '',
          pt.bssid || '',
          pt.client_ip || '',
          pt.tid || '',
          `${pt.lat.toFixed(6)},${pt.lon.toFixed(6)}`,
        ]
          .join(' ')
          .toLowerCase();
        if (!hay.includes(q)) continue;
      }
      out.push({ pt, key: `pt-${pt.id}`, seq: i + 1 });
    }
    return sortDesc ? out.reverse() : out;
  }, [viewMode, rawPoints, query, kindFilter, sortDesc]);

  const activeCount = viewMode === 'all_raw' ? filteredRaw.length : filteredGrouped.length;
  const totalPages = Math.max(1, Math.ceil(activeCount / pageSize));
  const safePage = Math.min(page, totalPages);

  const pageGrouped = useMemo(
    () =>
      viewMode === 'grouped'
        ? filteredGrouped.slice((safePage - 1) * pageSize, safePage * pageSize)
        : [],
    [viewMode, filteredGrouped, safePage]
  );

  const pageRaw = useMemo(
    () =>
      viewMode === 'all_raw'
        ? filteredRaw.slice((safePage - 1) * pageSize, safePage * pageSize)
        : [],
    [viewMode, filteredRaw, safePage]
  );

  const toggleExpandStay = (key: string) => {
    setExpandedStays((prev) => {
      if (prev[key]) {
        const next = { ...prev };
        delete next[key];
        return next;
      }
      return { ...prev, [key]: 100 };
    });
  };

  return (
    <div className={`points-table-panel ${pageMode ? 'page-mode' : fullscreen ? 'fullscreen' : ''}`}>
      <div className="points-table-toolbar">
        <strong style={{ fontSize: 13 }}>
          포인트 표 목록 ({activeCount.toLocaleString()}건)
        </strong>

        {/* Mode toggle: Grouped (expandable zones) vs All Raw Points */}
        <div className="control-group" style={{ padding: '2px 4px' }}>
          <button
            className={`btn mini ${viewMode === 'grouped' ? 'primary' : ''}`}
            onClick={() => {
              setViewMode('grouped');
              setPage(1);
            }}
            title="체류 구역별로 묶어 보고 원하는 구역만 펼쳐서 확인"
          >
            <Layers size={11} />
            구역 펼치기 ({items.length.toLocaleString()})
          </button>
          <button
            className={`btn mini ${viewMode === 'all_raw' ? 'primary' : ''}`}
            onClick={() => {
              setViewMode('all_raw');
              if (kindFilter === 'stay' || kindFilter === 'point') setKindFilter('all');
              setPage(1);
            }}
            title="조회 기간의 모든 원본 포인트를 한 번에 표로 보기"
          >
            <List size={11} />
            전체 원본 ({rawPoints.length.toLocaleString()})
          </button>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 5, flex: 1, minWidth: 160, maxWidth: 280 }}>
          <Search size={13} color="var(--muted)" />
          <input
            className="input"
            style={{ width: '100%' }}
            placeholder="장소, 주소, Wi-Fi, IP, 좌표 검색..."
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setPage(1);
            }}
          />
        </div>

        <select
          className="select"
          value={kindFilter}
          onChange={(e) => {
            setKindFilter(e.target.value as 'all' | 'stay' | 'point' | 'wifi');
            setPage(1);
          }}
        >
          <option value="all">전체 항목</option>
          {viewMode === 'grouped' && (
            <>
              <option value="stay">체류 구역만</option>
              <option value="point">이동 포인트만</option>
            </>
          )}
          <option value="wifi">Wi-Fi 기록만</option>
        </select>

        <button
          className="btn mini"
          onClick={() => setSortDesc((v) => !v)}
          title="시간 정렬 전환"
        >
          <ArrowDownUp size={12} />
          {sortDesc ? '최신순' : '오래된순'}
        </button>

        {!pageMode && (
          <div style={{ marginLeft: 'auto', display: 'flex', gap: 5 }}>
            {onToggleFullscreen && (
              <button
                className="btn mini"
                onClick={onToggleFullscreen}
                title={fullscreen ? '지도와 분할 보기' : '표 전체 화면 보기'}
              >
                {fullscreen ? <Minimize2 size={12} /> : <Maximize2 size={12} />}
                {fullscreen ? '지도와 함께' : '전체 화면'}
              </button>
            )}
            {onClose && (
              <button className="btn mini icon-only" onClick={onClose} title="표 닫기">
                <X size={13} />
              </button>
            )}
          </div>
        )}
      </div>

      <div className="points-table-scroll">
        <table className="points-table">
          <thead>
            <tr>
              <th>#</th>
              <th>시각 ({timeZone})</th>
              <th>구분 / 장소</th>
              <th>위도, 경도</th>
              <th>고도</th>
              <th>정확도</th>
              <th>Wi-Fi (SSID / BSSID)</th>
              <th>외부 IP</th>
              <th>배터리 / 연결</th>
              <th>주소</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {viewMode === 'grouped' ? (
              pageGrouped.length === 0 ? (
                <tr>
                  <td colSpan={11} style={{ textAlign: 'center', padding: 28, color: 'var(--muted)' }}>
                    조건에 맞는 포인트가 없습니다.
                  </td>
                </tr>
              ) : (
                pageGrouped.map(({ item, key, seq }) => {
                  const isSelected = selectedKey === key;
                  const wifiSsid = item.ssids?.length ? item.ssids.join(', ') : item.ssid;
                  const wifiBssid = item.bssids?.length ? item.bssids[0] : item.bssid;
                  const ipText = item.client_ips?.length
                    ? item.client_ips.join(', ')
                    : item.client_ip || '-';
                  const expandedLimit = expandedStays[key] || 0;
                  const isExpanded = item.kind === 'stay' && expandedLimit > 0;
                  const stayPts = isExpanded ? getStayRawPoints(item.start_tst, item.end_tst) : [];
                  const shownStayPts = isExpanded ? stayPts.slice(0, expandedLimit) : [];

                  return (
                    <React.Fragment key={key}>
                      <tr
                        className={isSelected ? 'selected' : ''}
                        onClick={() => onSelectItem(item, key)}
                      >
                        <td className="mono" style={{ color: 'var(--muted)' }}>{seq}</td>
                        <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                          {item.kind === 'stay' ? (
                            <>
                              <div>{formatDateTime(item.start_tst, timeZone)}</div>
                              <div style={{ color: 'var(--muted)', fontSize: 11 }}>
                                ~ {formatDateTime(item.end_tst, timeZone)} ({formatDuration(item.duration_sec)})
                              </div>
                            </>
                          ) : (
                            formatDateTime(item.start_tst, timeZone)
                          )}
                        </td>
                        <td>
                          {item.kind === 'stay' ? (
                            <div style={{ display: 'flex', alignItems: 'center', gap: 5, flexWrap: 'wrap' }}>
                              <button
                                className="btn mini"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  toggleExpandStay(key);
                                }}
                                title={isExpanded ? '구역 포인트 접기' : '이 구역 내부의 개별 포인트 펼치기'}
                              >
                                {isExpanded ? <ChevronDown size={11} /> : <ChevronRight size={11} />}
                                {isExpanded ? '접기' : '펼치기'}
                              </button>
                              <span className="chip place">
                                체류 · {item.place_name || '장소'} ({item.point_count.toLocaleString()}pt)
                              </span>
                            </div>
                          ) : (
                            <span>
                              이동{item.place_name ? ` (${item.place_name})` : ''}
                            </span>
                          )}
                        </td>
                        <td className="mono" style={{ whiteSpace: 'nowrap', fontSize: 11 }}>
                          {item.lat.toFixed(6)}, {item.lon.toFixed(6)}
                        </td>
                        <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                          {item.alt !== undefined ? `${Math.round(item.alt)}m` : '-'}
                        </td>
                        <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                          {item.acc !== undefined ? `±${Math.round(item.acc)}m` : '-'}
                        </td>
                        <td className="mono" style={{ fontSize: 11 }}>
                          {wifiSsid || wifiBssid ? (
                            <>
                              <div>{wifiSsid || '(숨김)'}</div>
                              {wifiBssid && (
                                <div style={{ color: 'var(--muted)', fontSize: 10 }}>{wifiBssid}</div>
                              )}
                            </>
                          ) : (
                            '-'
                          )}
                        </td>
                        <td className="mono" style={{ fontSize: 11, whiteSpace: 'nowrap' }}>
                          {ipText}
                        </td>
                        <td style={{ whiteSpace: 'nowrap' }}>
                          {formatBatteryText(item.batt, item.bs)} / {connLabel(item.conn)}
                        </td>
                        <td style={{ maxWidth: 240, fontSize: 11, color: 'var(--addr-text)' }}>
                          {item.address || '-'}
                        </td>
                        <td>
                          <button
                            className="btn mini"
                            onClick={(e) => {
                              e.stopPropagation();
                              onSelectItem(item, key);
                              if (fullscreen && onToggleFullscreen) onToggleFullscreen();
                            }}
                            title="지도에서 강조 보기"
                          >
                            <MapPin size={11} />
                            지도
                          </button>
                        </td>
                      </tr>

                      {/* Expanded Individual Raw Points inside a Stay Zone */}
                      {isExpanded &&
                        shownStayPts.map((pt, subIdx) => {
                          const rawKey = `pt-${pt.id}`;
                          return (
                            <tr
                              key={`${key}-sub-${pt.id}`}
                              className={`sub-row ${selectedKey === rawKey ? 'selected' : ''}`}
                              onClick={() => onSelectRawPoint(pt, rawKey)}
                            >
                              <td className="mono" style={{ paddingLeft: 18, color: 'var(--muted)' }}>
                                ↳ {subIdx + 1}
                              </td>
                              <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                                {formatDateTime(pt.tst, timeZone)}
                              </td>
                              <td>
                                <span style={{ color: 'var(--muted)' }}>
                                  {item.place_name || '구역'} 내부 원본
                                </span>
                              </td>
                              <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                                {pt.lat.toFixed(6)}, {pt.lon.toFixed(6)}
                              </td>
                              <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                                {pt.alt !== undefined ? `${Math.round(pt.alt)}m` : '-'}
                              </td>
                              <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                                {pt.acc !== undefined ? `±${Math.round(pt.acc)}m` : '-'}
                              </td>
                              <td className="mono">
                                {pt.ssid || pt.bssid ? (
                                  <>
                                    <div>{pt.ssid || '(숨김)'}</div>
                                    {pt.bssid && (
                                      <div style={{ color: 'var(--muted)', fontSize: 10 }}>{pt.bssid}</div>
                                    )}
                                  </>
                                ) : (
                                  '-'
                                )}
                              </td>
                              <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                                {pt.client_ip || '-'}
                              </td>
                              <td style={{ whiteSpace: 'nowrap' }}>
                                {formatBatteryText(pt.batt, pt.bs)} / {connLabel(pt.conn)}
                              </td>
                              <td style={{ maxWidth: 240, color: 'var(--addr-text)' }}>
                                {pt.address || '-'}
                              </td>
                              <td>
                                <button
                                  className="btn mini"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    onSelectRawPoint(pt, rawKey);
                                    if (fullscreen && onToggleFullscreen) onToggleFullscreen();
                                  }}
                                >
                                  <MapPin size={11} />
                                  지도
                                </button>
                              </td>
                            </tr>
                          );
                        })}

                      {isExpanded && stayPts.length > shownStayPts.length && (
                        <tr className="sub-more-row">
                          <td colSpan={11}>
                            <div style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
                              <span style={{ fontSize: 11, color: 'var(--muted)' }}>
                                {shownStayPts.length.toLocaleString()} / {stayPts.length.toLocaleString()}건 표시 중
                              </span>
                              <button
                                className="btn mini"
                                onClick={() =>
                                  setExpandedStays((prev) => ({
                                    ...prev,
                                    [key]: (prev[key] || 100) + 200,
                                  }))
                                }
                              >
                                +200건 더 보기
                              </button>
                              <button
                                className="btn mini"
                                onClick={() =>
                                  setExpandedStays((prev) => ({
                                    ...prev,
                                    [key]: Number.MAX_SAFE_INTEGER,
                                  }))
                                }
                              >
                                구역 전체 보기 ({stayPts.length.toLocaleString()}건)
                              </button>
                            </div>
                          </td>
                        </tr>
                      )}
                    </React.Fragment>
                  );
                })
              )
            ) : pageRaw.length === 0 ? (
              <tr>
                <td colSpan={11} style={{ textAlign: 'center', padding: 28, color: 'var(--muted)' }}>
                  조건에 맞는 원본 포인트가 없습니다.
                </td>
              </tr>
            ) : (
              pageRaw.map(({ pt, key, seq }) => {
                const isSelected = selectedKey === key;
                return (
                  <tr
                    key={key}
                    className={isSelected ? 'selected' : ''}
                    onClick={() => onSelectRawPoint(pt, key)}
                  >
                    <td className="mono" style={{ color: 'var(--muted)' }}>{seq}</td>
                    <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                      {formatDateTime(pt.tst, timeZone)}
                    </td>
                    <td>원본 포인트</td>
                    <td className="mono" style={{ whiteSpace: 'nowrap', fontSize: 11 }}>
                      {pt.lat.toFixed(6)}, {pt.lon.toFixed(6)}
                    </td>
                    <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                      {pt.alt !== undefined ? `${Math.round(pt.alt)}m` : '-'}
                    </td>
                    <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                      {pt.acc !== undefined ? `±${Math.round(pt.acc)}m` : '-'}
                    </td>
                    <td className="mono" style={{ fontSize: 11 }}>
                      {pt.ssid || pt.bssid ? (
                        <>
                          <div>{pt.ssid || '(숨김)'}</div>
                          {pt.bssid && (
                            <div style={{ color: 'var(--muted)', fontSize: 10 }}>{pt.bssid}</div>
                          )}
                        </>
                      ) : (
                        '-'
                      )}
                    </td>
                    <td className="mono" style={{ fontSize: 11, whiteSpace: 'nowrap' }}>
                      {pt.client_ip || '-'}
                    </td>
                    <td style={{ whiteSpace: 'nowrap' }}>
                      {formatBatteryText(pt.batt, pt.bs)} / {connLabel(pt.conn)}
                    </td>
                    <td style={{ maxWidth: 240, fontSize: 11, color: 'var(--addr-text)' }}>
                      {pt.address || '-'}
                    </td>
                    <td>
                      <button
                        className="btn mini"
                        onClick={(e) => {
                          e.stopPropagation();
                          onSelectRawPoint(pt, key);
                          if (fullscreen && onToggleFullscreen) onToggleFullscreen();
                        }}
                        title="지도에서 강조 보기"
                      >
                        <MapPin size={11} />
                        지도
                      </button>
                    </td>
                  </tr>
                );
              })
            )}
          </tbody>
        </table>
      </div>

      <div className="points-table-footer">
        <span>
          체류 구역은 <strong>펼치기</strong>로 내부 포인트를 볼 수 있고, 상단 <strong>전체 원본</strong>으로 모든 포인트를 한 번에 탐색할 수 있습니다.
        </span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <button
            className="btn mini"
            disabled={safePage <= 1}
            onClick={() => setPage((p) => Math.max(1, p - 1))}
          >
            <ChevronLeft size={12} />
            이전
          </button>
          <span className="mono">
            {safePage} / {totalPages}
          </span>
          <button
            className="btn mini"
            disabled={safePage >= totalPages}
            onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
          >
            다음
            <ChevronRight size={12} />
          </button>
        </div>
      </div>
    </div>
  );
};
