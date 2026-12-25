import React, { useEffect, useMemo, useState } from 'react';
import { BarChart3, Calendar, Globe, Map as MapIcon, MapPin, RefreshCw, Route } from 'lucide-react';
import { api } from '../api';
import type { MonthStat, TravelStatsResponse, YearStat } from '../types';
import { formatDateTime, formatDistance, getTzOffsetMin } from '../utils';

interface Props {
  timeZone: string;
  initialYear?: number;
  onYearChange?: (year: number) => void;
  onOpenMap: () => void;
  onJumpToMonth: (year: number, month: number) => void;
}

const COUNTRY_FLAGS: Record<string, string> = {
  'South Korea': '🇰🇷',
  Korea: '🇰🇷',
  대한민국: '🇰🇷',
  Japan: '🇯🇵',
  일본: '🇯🇵',
  'United States': '🇺🇸',
  USA: '🇺🇸',
  China: '🇨🇳',
  Taiwan: '🇹🇼',
  Vietnam: '🇻🇳',
  Thailand: '🇹🇭',
  Singapore: '🇸🇬',
  'United Kingdom': '🇬🇧',
  France: '🇫🇷',
  Germany: '🇩🇪',
  Italy: '🇮🇹',
  Spain: '🇪🇸',
  Switzerland: '🇨🇭',
  Australia: '🇦🇺',
  Canada: '🇨🇦',
  Philippines: '🇵🇭',
  Indonesia: '🇮🇩',
  Malaysia: '🇲🇾',
};

const MONTH_COLORS = [
  '#0284c7', '#4f46e5', '#0d9488', '#16a34a', '#ca8a04', '#ea580c',
  '#dc2626', '#d97706', '#9333ea', '#0891b2', '#2563eb', '#64748b',
];

function flagOf(country: string): string {
  return COUNTRY_FLAGS[country] || '🌍';
}

export const InsightsView: React.FC<Props> = ({
  timeZone,
  initialYear = 0,
  onYearChange,
  onOpenMap,
  onJumpToMonth,
}) => {
  const [data, setData] = useState<TravelStatsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [rebuilding, setRebuilding] = useState(false);
  const [error, setError] = useState('');
  const [selectedYear, setSelectedYear] = useState<number>(initialYear);
  const [showAllCities, setShowAllCities] = useState(false);

  const tzOffsetSec = getTzOffsetMin(timeZone) * 60;

  useEffect(() => {
    setSelectedYear(initialYear);
  }, [initialYear]);

  const selectYear = (y: number) => {
    setSelectedYear(y);
    setShowAllCities(false);
    onYearChange?.(y);
  };

  const load = async (rebuild = false) => {
    if (rebuild) setRebuilding(true);
    else setLoading(true);
    setError('');
    try {
      const res = await api.getTravelStats(tzOffsetSec, rebuild);
      setData(res);
    } catch (e) {
      setError(e instanceof Error ? e.message : '통계 로드 실패');
    } finally {
      setLoading(false);
      setRebuilding(false);
    }
  };

  useEffect(() => {
    void load(false);
  }, []);

  const currentStat: YearStat | null = useMemo(() => {
    if (!data) return null;
    if (selectedYear === 0) return data.total;
    return data.years.find((y) => y.year === selectedYear) ?? data.total;
  }, [data, selectedYear]);

  // 12-month grid cards when a specific year is selected
  const monthGrid = useMemo(() => {
    if (!currentStat || selectedYear === 0) return [];
    const ymMap = new Map<number, MonthStat>();
    for (const m of currentStat.months ?? []) {
      ymMap.set(m.month, m);
    }
    const items = Array.from({ length: 12 }, (_, idx) => {
      const month = idx + 1;
      const m = ymMap.get(month);
      return {
        month,
        distanceM: m?.distance_m ?? 0,
        activeDays: m?.active_days ?? 0,
        pointCount: m?.point_count ?? 0,
        countryCount: m?.countries.length ?? 0,
        cityCount: m?.cities.length ?? 0,
        color: MONTH_COLORS[idx],
      };
    });
    const maxD = Math.max(1, ...items.map((x) => x.distanceM));
    return items.map((x) => ({
      ...x,
      pct: x.distanceM > 0 ? Math.max(5, (x.distanceM / maxD) * 100) : 0,
    }));
  }, [currentStat, selectedYear]);

  // Yearly bar chart for All Time
  const yearBars = useMemo(() => {
    if (!data || selectedYear !== 0) return [];
    const ordered = data.years.slice().reverse();
    const maxD = Math.max(1, ...ordered.map((y) => y.distance_m));
    return ordered.map((y) => ({
      key: String(y.year),
      year: y.year,
      label: `${y.year}년`,
      distanceM: y.distance_m,
      pct: Math.max(3, (y.distance_m / maxD) * 100),
      sub: `${y.active_days}일 · ${y.cities.length}도시`,
    }));
  }, [data, selectedYear]);

  const maxCityDays = Math.max(1, ...(currentStat?.cities.map((c) => c.days) ?? [1]));
  const visibleCities = showAllCities
    ? currentStat?.cities ?? []
    : (currentStat?.cities ?? []).slice(0, 20);

  return (
    <div className="insights-page">
      <div className="insights-inner">
        <div className="insights-header">
          <div>
            <h1 className="insights-title">
              <BarChart3 size={20} color="var(--accent)" />
              <span>이동 통계</span>
            </h1>
            <p className="insights-sub">
              연도별 · 월별 이동 거리, 활동 일수, 방문 국가 및 도시 분석
              {data?.updated_at ? ` · 집계: ${formatDateTime(data.updated_at, timeZone)}` : ''}
            </p>
          </div>
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
            <button className="btn" onClick={onOpenMap}>
              <MapIcon size={13} />
              지도로 이동
            </button>
            <button
              className="btn"
              onClick={() => void load(true)}
              disabled={rebuilding || loading}
              title="전체 포인트 기준으로 통계를 새로 집계합니다"
            >
              <RefreshCw size={13} className={rebuilding ? 'spin' : ''} />
              {rebuilding ? '재집계 중...' : '통계 재계산'}
            </button>
          </div>
        </div>

        {error && <div className="banner-error" style={{ borderRadius: 8 }}>{error}</div>}

        {loading ? (
          <div className="empty-box" style={{ marginTop: 16 }}>
            전체 이동 기록 통계를 불러오는 중입니다...
          </div>
        ) : data && currentStat ? (
          <>
            {/* Year Pills */}
            <div className="year-pills">
              <button
                className={`btn ${selectedYear === 0 ? 'primary' : ''}`}
                onClick={() => selectYear(0)}
              >
                전체 누적
              </button>
              {data.years.map((y) => (
                <button
                  key={y.year}
                  className={`btn ${selectedYear === y.year ? 'primary' : ''}`}
                  onClick={() => selectYear(y.year)}
                >
                  {y.year}년
                </button>
              ))}
            </div>

            {/* 4 KPI Cards */}
            <div className="kpi-grid">
              <div className="kpi-card">
                <div className="kpi-label">
                  <Route size={13} color="var(--accent)" /> 총 이동 거리
                </div>
                <div className="kpi-value">{formatDistance(currentStat.distance_m)}</div>
                <div className="kpi-sub">
                  일 평균 {formatDistance(currentStat.distance_m / Math.max(1, currentStat.active_days))}
                </div>
              </div>

              <div className="kpi-card">
                <div className="kpi-label">
                  <Globe size={13} color="var(--accent)" /> 방문 국가
                </div>
                <div className="kpi-value">{currentStat.countries.length}개국</div>
                <div className="kpi-sub">
                  {currentStat.countries.map((c) => `${flagOf(c.name)} ${c.name}`).join(', ') || '-'}
                </div>
              </div>

              <div className="kpi-card">
                <div className="kpi-label">
                  <MapPin size={13} color="#d97706" /> 방문 도시
                </div>
                <div className="kpi-value">{currentStat.cities.length}개</div>
                <div className="kpi-sub">
                  최다 방문:{' '}
                  {currentStat.cities[0]
                    ? `${currentStat.cities[0].city} (${currentStat.cities[0].days}일)`
                    : '-'}
                </div>
              </div>

              <div className="kpi-card">
                <div className="kpi-label">
                  <Calendar size={13} color="#7c3aed" /> 기록 일수
                </div>
                <div className="kpi-value">{currentStat.active_days.toLocaleString()}일</div>
                <div className="kpi-sub">{currentStat.point_count.toLocaleString()} 포인트</div>
              </div>
            </div>

            {/* Monthly Grid (Dawarich-style 6x2 grid) OR Yearly Bar Chart */}
            {selectedYear !== 0 ? (
              <div className="stats-section">
                <div className="stats-section-title">
                  <span>{selectedYear}년 월별 이동 거리 (월 클릭 시 해당 월 지도로 이동)</span>
                </div>
                <div className="insights-month-grid">
                  {monthGrid.map((m) => (
                    <div
                      key={m.month}
                      className={`insights-month-tile ${m.activeDays > 0 ? 'clickable' : 'empty'}`}
                      onClick={() => {
                        if (m.activeDays > 0) onJumpToMonth(selectedYear, m.month);
                      }}
                    >
                      <div className="insights-month-name" style={{ color: m.activeDays > 0 ? m.color : 'var(--muted)' }}>
                        {m.month}월
                      </div>
                      <div className="insights-month-dist">
                        {m.distanceM > 0 ? formatDistance(m.distanceM) : '—'}
                      </div>
                      <div className="insights-month-meta">
                        {m.activeDays > 0
                          ? `${m.countryCount}개국 · ${m.cityCount}도시 · ${m.activeDays}일`
                          : '기록 없음'}
                      </div>
                      <div className="insights-month-bar">
                        <div
                          className="insights-month-bar-fill"
                          style={{
                            width: `${m.pct}%`,
                            background: m.color,
                          }}
                        />
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            ) : (
              <div className="stats-section">
                <div className="stats-section-title">
                  <span>연도별 이동 거리 (막대 클릭 시 해당 연도 월별 상세 보기)</span>
                </div>
                <div className="bar-chart">
                  {yearBars.map((b) => (
                    <div
                      key={b.key}
                      className="bar-col clickable"
                      onClick={() => selectYear(b.year)}
                      title={`${b.label}: ${formatDistance(b.distanceM)} (${b.sub})`}
                    >
                      <div className="bar-val">
                        {b.distanceM >= 1000
                          ? `${Math.round(b.distanceM / 1000).toLocaleString()}km`
                          : `${Math.round(b.distanceM)}m`}
                      </div>
                      <div className="bar-track">
                        <div className="bar-fill" style={{ height: `${b.pct}%` }} />
                      </div>
                      <div className="bar-label">{b.label}</div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* Countries & Cities Breakdown */}
            <div className="stats-two-col">
              <div className="stats-section">
                <div className="stats-section-title">
                  <span>방문 국가 ({currentStat.countries.length})</span>
                </div>
                {currentStat.countries.length === 0 ? (
                  <div style={{ color: 'var(--muted)', fontSize: 12 }}>주소 캐시 데이터 없음</div>
                ) : (
                  <div className="country-list">
                    {currentStat.countries.map((c) => (
                      <div key={c.name} className="country-row">
                        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                          <span style={{ fontSize: 18 }}>{flagOf(c.name)}</span>
                          <strong>{c.name}</strong>
                        </div>
                        <div style={{ display: 'flex', gap: 6 }}>
                          <span className="chip place">{c.days.toLocaleString()}일</span>
                          <span className="chip">{c.points.toLocaleString()}pt</span>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              <div className="stats-section">
                <div className="stats-section-title">
                  <span>방문 도시 ({currentStat.cities.length})</span>
                  {currentStat.cities.length > 20 && (
                    <button
                      className="btn mini"
                      onClick={() => setShowAllCities((v) => !v)}
                    >
                      {showAllCities ? '상위 20개만' : `전체 ${currentStat.cities.length}개 보기`}
                    </button>
                  )}
                </div>
                <div className="city-list">
                  {visibleCities.map((ci) => (
                    <div key={`${ci.country}-${ci.city}`} className="city-row">
                      <div className="city-row-top">
                        <span>
                          {flagOf(ci.country)} <strong>{ci.city}</strong>
                          <span style={{ color: 'var(--muted)', fontSize: 11, marginLeft: 5 }}>
                            {ci.country}
                          </span>
                        </span>
                        <span className="mono" style={{ fontSize: 11, color: 'var(--accent-text)' }}>
                          {ci.days}일 · {ci.points.toLocaleString()}pt
                        </span>
                      </div>
                      <div className="city-bar-bg">
                        <div
                          className="city-bar-fg"
                          style={{ width: `${Math.max(3, (ci.days / maxCityDays) * 100)}%` }}
                        />
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          </>
        ) : null}
      </div>
    </div>
  );
};
