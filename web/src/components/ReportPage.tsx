import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Archive, CheckCircle2, Download, Lock, Play, Printer, ShieldAlert, ShieldCheck, Square } from 'lucide-react';
import { api } from '../api';
import { reportCacheKey } from '../report';
import type { BackfillStatus, EvidenceSummary, TimelineItem, TimelineResponse } from '../types';
import { connLabel, formatDateTime, formatDistance, formatDuration, formatUTC } from '../utils';

export const ReportPage: React.FC = () => {
  const query = useMemo(() => {
    const sp = new URLSearchParams(window.location.search);
    const now = Math.floor(Date.now() / 1000);
    return {
      from: Number(sp.get('from')) || now - 86400,
      to: Number(sp.get('to')) || now,
      tzId: sp.get('tz') || 'Asia/Seoul',
      deviceId: Number(sp.get('device_id')) || 0,
      wifiId: Number(sp.get('wifi_id')) || 0,
      maxAcc: sp.has('max_acc') ? Number(sp.get('max_acc')) : 150,
      collapse: sp.get('collapse') !== 'false',
      deviceLabel: sp.get('device') || '전체 기기',
    };
  }, []);

  const [timeline, setTimeline] = useState<TimelineResponse | null>(null);
  const [evidence, setEvidence] = useState<EvidenceSummary | null>(null);
  const [backfill, setBackfill] = useState<BackfillStatus | null>(null);
  const [sealingDay, setSealingDay] = useState<string>('');
  const [sealError, setSealError] = useState<string>('');
  const [loading, setLoading] = useState<boolean>(true);
  const [error, setError] = useState<string>('');
  const [generatedAt] = useState<number>(() => Math.floor(Date.now() / 1000));

  useEffect(() => {
    document.documentElement.classList.add('report-mode');
    document.body.classList.add('report-mode');
    document.title = `위치·Wi-Fi 이동 증빙 리포트 (${formatDateTime(query.from, query.tzId)} ~ ${formatDateTime(query.to, query.tzId)})`;
    return () => {
      document.documentElement.classList.remove('report-mode');
      document.body.classList.remove('report-mode');
    };
  }, [query.from, query.to, query.tzId]);

  const loadEvidenceSummary = useCallback(async () => {
    try {
      const [ev, bf] = await Promise.all([
        api.getEvidenceSummary({
          from: query.from,
          to: query.to,
          deviceId: query.deviceId,
          wifiId: query.wifiId,
          tz: query.tzId,
        }),
        api.getBackfillStatus().catch(() => null),
      ]);
      setEvidence(ev);
      if (bf) setBackfill(bf);
    } catch {
      // non-fatal; summary will show loading/error
    }
  }, [query]);

  // Poll backfill progress while running
  useEffect(() => {
    if (!backfill?.running) return;
    const id = window.setInterval(async () => {
      try {
        const st = await api.getBackfillStatus();
        setBackfill(st);
        if (!st.running) {
          void loadEvidenceSummary();
        }
      } catch {
        // ignore transient poll error
      }
    }, 3000);
    return () => window.clearInterval(id);
  }, [backfill?.running, loadEvidenceSummary]);

  useEffect(() => {
    let cancelled = false;
    const load = async () => {
      setLoading(true);
      setError('');
      try {
        void loadEvidenceSummary();

        // Try instant handoff from opener tab first
        const cacheKey = reportCacheKey(
          query.from,
          query.to,
          query.deviceId,
          query.wifiId,
          query.maxAcc,
          query.collapse
        );
        const cachedRaw = sessionStorage.getItem(cacheKey);
        if (cachedRaw) {
          try {
            const parsed = JSON.parse(cachedRaw) as { timeline?: TimelineResponse };
            if (parsed.timeline) {
              if (!cancelled) {
                setTimeline(parsed.timeline);
                setLoading(false);
              }
              return;
            }
          } catch {
            // fall through to API fetch
          }
        }

        const data = await api.getTimeline({
          from: query.from,
          to: query.to,
          deviceId: query.deviceId,
          wifiId: query.wifiId,
          maxAcc: query.maxAcc,
          collapse: query.collapse,
          raw: false,
        });
        if (!cancelled) {
          setTimeline(data);
        }
      } catch (e) {
        if (!cancelled) {
          setError(e instanceof Error ? e.message : '리포트 데이터를 불러오지 못했습니다.');
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    };
    void load();
    return () => {
      cancelled = true;
    };
  }, [query, loadEvidenceSummary]);

  const handleSealDay = async (day: string) => {
    setSealingDay(day);
    setSealError('');
    try {
      await api.sealDayProof(day, query.tzId);
      await loadEvidenceSummary();
    } catch (e) {
      setSealError(e instanceof Error ? e.message : `${day} 봉인 실패`);
    } finally {
      setSealingDay('');
    }
  };

  const handleStartBackfill = async () => {
    setSealError('');
    try {
      const st = await api.startBackfill(query.tzId);
      setBackfill(st);
    } catch (e) {
      setSealError(e instanceof Error ? e.message : '과거 전체 일일 봉인 시작 실패');
    }
  };

  const handleStopBackfill = async () => {
    try {
      const st = await api.stopBackfill();
      setBackfill(st);
      await loadEvidenceSummary();
    } catch (e) {
      setSealError(e instanceof Error ? e.message : '봉인 중지 실패');
    }
  };

  if (loading) {
    return (
      <div className="report-page">
        <p style={{ color: '#475569' }}>증빙 리포트를 준비하는 중입니다...</p>
      </div>
    );
  }

  if (error || !timeline) {
    return (
      <div className="report-page">
        <h1>증빙 리포트를 열 수 없습니다</h1>
        <p style={{ color: '#b91c1c' }}>{error || '데이터가 없습니다. 로그인 상태를 확인해 주세요.'}</p>
        <button className="report-print-btn" onClick={() => (window.location.href = '/')}>
          메인 화면으로 이동
        </button>
      </div>
    );
  }

  const stays = timeline.items.filter((i) => i.kind === 'stay');
  const maxRows = 2000;
  const displayItems: TimelineItem[] =
    timeline.items.length > maxRows ? timeline.items.slice(0, maxRows) : timeline.items;

  const bundleUrl = api.buildEvidenceBundleUrl({
    from: query.from,
    to: query.to,
    deviceId: query.deviceId,
    wifiId: query.wifiId,
    tz: query.tzId,
  });
  const csvUrl = api.buildExportUrl({
    from: query.from,
    to: query.to,
    format: 'csv',
    deviceId: query.deviceId,
    wifiId: query.wifiId,
    tz: query.tzId,
  });
  const jsonUrl = api.buildExportUrl({
    from: query.from,
    to: query.to,
    format: 'json',
    deviceId: query.deviceId,
    wifiId: query.wifiId,
    tz: query.tzId,
  });

  const sectionOffset = evidence && evidence.daily_proofs.length > 0 ? 1 : 0;

  return (
    <div className="report-page">
      <div className="report-toolbar">
        <button
          type="button"
          className="report-print-btn"
          onClick={() => window.print()}
        >
          <Printer size={14} />
          인쇄 / PDF로 저장
        </button>
        <a
          className="report-print-btn"
          style={{ background: '#0f766e', borderColor: '#0f766e', textDecoration: 'none' }}
          href={bundleUrl}
          download
          title="원본 CSV + JSON + SHA256SUMS.txt + RFC 3161 공인 타임스탬프(.tsr) + 검증 안내서"
        >
          <Archive size={14} />
          증빙 패키지 (.zip) 다운로드
        </a>
        <a className="btn mini" href={csvUrl} download>
          <Download size={12} />
          원본 CSV
        </a>
        <a className="btn mini" href={jsonUrl} download>
          <Download size={12} />
          원본 JSON
        </a>
        <span className="report-muted">
          PDF와 함께 &quot;증빙 패키지 (.zip)&quot;를 제출하면 제3자가 파일 해시와 공인 타임스탬프(.tsr)를 직접 검증할 수 있습니다.
        </span>
      </div>

      <h1>위치 · Wi-Fi 이동 기록 증빙 리포트 (OwnTrack Lite)</h1>

      <div className="report-meta">
        <div>
          <strong>조회 기간 ({query.tzId}):</strong>
          <br />
          <span className="report-mono">
            {formatDateTime(query.from, query.tzId)} ~ {formatDateTime(query.to, query.tzId)}
          </span>
        </div>
        <div>
          <strong>조회 기간 (UTC):</strong>
          <br />
          <span className="report-mono">
            {formatUTC(query.from)} ~ {formatUTC(query.to)}
          </span>
        </div>
        <div>
          <strong>대상 기기:</strong> {query.deviceLabel}
        </div>
        <div>
          <strong>출력 시각:</strong>{' '}
          <span className="report-mono">
            {formatDateTime(generatedAt, query.tzId)} ({query.tzId})
          </span>
        </div>
        <div>
          <strong>통계:</strong> 원본 {timeline.raw_count.toLocaleString()}건 · 정확도 필터(
          {query.maxAcc > 0 ? `±${query.maxAcc}m` : '끔'}) 제외{' '}
          {timeline.filtered_noise.toLocaleString()}건 · 이동거리{' '}
          {formatDistance(timeline.total_distance_m)}
        </div>
        <div>
          <strong>표시 옵션:</strong> 장소 한 점 합치기 {query.collapse ? 'ON' : 'OFF'} · 체류 구간{' '}
          {stays.length}건 · 감지 Wi-Fi {timeline.wifi_summary.length}개
        </div>

        <div style={{ gridColumn: '1 / -1', borderTop: '1px solid #e2e8f0', paddingTop: 6 }}>
          <div>
            <strong>원본 CSV 파일 SHA-256:</strong>{' '}
            <span className="report-mono report-hash">
              {evidence ? evidence.raw_csv_sha256 : '계산 중...'}
            </span>
          </div>
          <div style={{ marginTop: 4 }}>
            <strong>원본 JSON 파일 SHA-256:</strong>{' '}
            <span className="report-mono report-hash">
              {evidence ? evidence.raw_json_sha256 : '계산 중...'}
            </span>
          </div>
          <div className="report-muted" style={{ marginTop: 4 }}>
            ※ 위 두 해시값은 함께 내려받는 <strong>raw_points.csv</strong> / <strong>raw_points.json</strong> 파일 자체의 SHA-256과 100% 일치합니다.
            Windows에서는 <code>certutil -hashfile 파일명 SHA256</code>, macOS/Linux에서는 <code>sha256sum -c SHA256SUMS.txt</code>로 즉시 대조할 수 있습니다.
          </div>
        </div>
      </div>

      {/* Daily RFC 3161 TSA Proof Verification Section */}
      {evidence && evidence.daily_proofs.length > 0 && (
        <>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
            <h2 style={{ margin: '18px 0 8px' }}>
              1. 일일 제3자 공인 타임스탬프 (RFC 3161 TSA) 봉인 및 무결성 대조
            </h2>
            <div className="no-print" style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
              {backfill && (
                <span className="report-muted" style={{ fontSize: 11 }}>
                  전체 누적 봉인: <strong>{backfill.total_sealed.toLocaleString()}일</strong>
                </span>
              )}
              {backfill?.running ? (
                <button
                  type="button"
                  className="btn mini danger"
                  onClick={() => void handleStopBackfill()}
                >
                  <Square size={10} />
                  일괄 봉인 중지 ({backfill.done_days}/{backfill.total_days || '?'}일)
                </button>
              ) : (
                <button
                  type="button"
                  className="btn mini"
                  onClick={() => void handleStartBackfill()}
                  title="과거 기록이 있는 미봉인 날짜 전체를 오래된 순으로 2.5초 간격 백그라운드 일일 봉인합니다 (중단해도 이어서 진행)"
                >
                  <Play size={10} />
                  과거 전체 일일 봉인 시작
                </button>
              )}
            </div>
          </div>

          {backfill?.running && (
            <div
              className="no-print"
              style={{
                background: '#f0f9ff',
                border: '1px solid #bae6fd',
                borderRadius: 6,
                padding: '7px 10px',
                marginBottom: 8,
                fontSize: 11,
                color: '#0369a1',
              }}
            >
              백그라운드 일일 TSA 봉인 진행 중:{' '}
              <strong>
                {backfill.done_days.toLocaleString()} / {backfill.total_days.toLocaleString()}일
              </strong>
              {backfill.current_day ? ` · 현재 처리 날짜: ${backfill.current_day}` : ''}
              {backfill.failed_days > 0 ? ` · 실패 ${backfill.failed_days}건` : ''}
              <span style={{ color: '#64748b', marginLeft: 8 }}>
                (창을 닫아도 서버 백그라운드에서 계속 진행됩니다)
              </span>
            </div>
          )}
          {backfill?.last_error && !backfill.running && (
            <p className="no-print" style={{ color: '#b45309', fontSize: 11, margin: '4px 0' }}>
              최근 백필 참고: {backfill.last_error}
            </p>
          )}
          {sealError && (
            <p style={{ color: '#b91c1c', fontSize: 11, margin: '4px 0' }}>{sealError}</p>
          )}
          <table className="report-table">
            <thead>
              <tr>
                <th>날짜 ({query.tzId})</th>
                <th>상태 / 실시간 DB 대조</th>
                <th>기록 수</th>
                <th>봉인 시각 ({query.tzId})</th>
                <th>공인 TSA 기관</th>
                <th>일일 Manifest SHA-256 (해시 체인)</th>
              </tr>
            </thead>
            <tbody>
              {evidence.daily_proofs.map((dp) => (
                <tr key={dp.day}>
                  <td className="report-mono"><strong>{dp.day}</strong></td>
                  <td>
                    {dp.status === 'verified' ? (
                      <span style={{ color: '#0f766e', fontWeight: 700, display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                        <ShieldCheck size={13} />
                        무결성 일치 (TSA 봉인 완료)
                      </span>
                    ) : dp.status === 'tampered' ? (
                      <span style={{ color: '#b91c1c', fontWeight: 700, display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                        <ShieldAlert size={13} />
                        봉인 해시 불일치 (수정 감지)
                      </span>
                    ) : (
                      <span style={{ color: '#64748b', display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                        <span>미봉인</span>
                        {dp.can_seal && (
                          <button
                            type="button"
                            className="btn mini no-print"
                            disabled={sealingDay === dp.day}
                            onClick={() => void handleSealDay(dp.day)}
                            title="이 날짜의 원본 기록 해시를 무료 공인 RFC 3161 TSA에 지금 봉인합니다"
                          >
                            <Lock size={11} />
                            {sealingDay === dp.day ? '봉인 중...' : '지금 TSA 봉인'}
                          </button>
                        )}
                      </span>
                    )}
                  </td>
                  <td>
                    {dp.sealed
                      ? `${dp.point_count.toLocaleString()}건`
                      : '-'}
                  </td>
                  <td className="report-mono">
                    {dp.sealed_at ? formatDateTime(dp.sealed_at, query.tzId) : '-'}
                  </td>
                  <td className="report-mono">{dp.tsa_url || '-'}</td>
                  <td className="report-mono" style={{ wordBreak: 'break-all' }}>
                    {dp.manifest_sha256 ? (
                      <>
                        {dp.manifest_sha256}
                        {dp.prev_manifest_sha256 && (
                          <div className="report-muted">
                            <CheckCircle2 size={10} style={{ verticalAlign: '-1px', marginRight: 3 }} />
                            이전 체인: {dp.prev_manifest_sha256.slice(0, 16)}…
                          </div>
                        )}
                      </>
                    ) : (
                      '-'
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <p className="report-muted" style={{ marginTop: 4 }}>
            ※ 자동 봉인({evidence.auto_tsa_enabled ? '활성화' : '비활성화'})은 매일 자정 이후 전일 완료 기록의 SHA-256 해시만 외부 공인 TSA로 전송(위치 데이터 비전송)해 전자서명 영수증(.tsr)을 DB에 보관합니다. 봉인된 날짜의 .tsr 영수증은 증빙 패키지(.zip)의 <code>daily_seals/</code> 폴더에 자동 포함됩니다.
          </p>
        </>
      )}

      {stays.length > 0 && (
        <>
          <h2>
            {sectionOffset + 1}. 장소 체류 및 Wi-Fi 연결 증빙 요약 ({stays.length}건)
          </h2>
          <table className="report-table">
            <thead>
              <tr>
                <th>#</th>
                <th>장소명</th>
                <th>체류 시각 ({query.tzId})</th>
                <th>체류 시간</th>
                <th>기록 수</th>
                <th>대표 좌표</th>
                <th>연결 Wi-Fi (SSID / BSSID)</th>
                <th>외부 IP</th>
              </tr>
            </thead>
            <tbody>
              {stays.map((s, i) => {
                const ssids = s.ssids?.length ? s.ssids.join(', ') : s.ssid;
                const bssids = s.bssids?.length ? s.bssids.join(', ') : s.bssid;
                const ips = s.client_ips?.length ? s.client_ips.join(', ') : s.client_ip || '-';
                return (
                  <tr key={`${s.start_tst}-${i}`}>
                    <td>{i + 1}</td>
                    <td>
                      <strong>{s.place_name || '체류 장소'}</strong>
                      {s.address && (
                        <>
                          <br />
                          <span className="report-muted">{s.address}</span>
                        </>
                      )}
                    </td>
                    <td className="report-mono">
                      {formatDateTime(s.start_tst, query.tzId)}
                      <br />~ {formatDateTime(s.end_tst, query.tzId)}
                    </td>
                    <td>{formatDuration(s.duration_sec)}</td>
                    <td>{s.point_count.toLocaleString()}건</td>
                    <td className="report-mono">
                      {s.lat.toFixed(6)}, {s.lon.toFixed(6)}
                    </td>
                    <td className="report-mono">
                      {ssids || '-'}
                      {bssids && (
                        <>
                          <br />
                          <span className="report-muted">{bssids}</span>
                        </>
                      )}
                    </td>
                    <td className="report-mono">{ips}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </>
      )}

      <h2>
        {sectionOffset + (stays.length > 0 ? 2 : 1)}. 시간순 위치·Wi-Fi 상세 기록 (
        {displayItems.length.toLocaleString()} / {timeline.items.length.toLocaleString()}건)
      </h2>
      {timeline.items.length > maxRows && (
        <p className="report-muted">
          * 인쇄 성능을 위해 상위 {maxRows.toLocaleString()}건만 표시했습니다. 전체 원본 레코드는 증빙 패키지(.zip) 또는 CSV/JSON 내보내기를 사용하세요.
        </p>
      )}
      <table className="report-table">
        <thead>
          <tr>
            <th>시각 ({query.tzId})</th>
            <th>구분 / 장소</th>
            <th>위도, 경도</th>
            <th>고도</th>
            <th>정확도</th>
            <th>Wi-Fi (SSID / BSSID)</th>
            <th>외부 IP</th>
            <th>배터리 / 연결</th>
            <th>출처</th>
          </tr>
        </thead>
        <tbody>
          {displayItems.map((it, idx) => {
            const timeCell =
              it.kind === 'stay'
                ? `${formatDateTime(it.start_tst, query.tzId)} ~ ${formatDateTime(it.end_tst, query.tzId)} (${formatDuration(it.duration_sec)})`
                : formatDateTime(it.start_tst, query.tzId);
            const kindLabel =
              it.kind === 'stay'
                ? `[체류] ${it.place_name || ''} (${it.point_count}pt)`
                : it.place_name
                  ? `[이동] ${it.place_name}`
                  : '이동';
            const wifiCell =
              it.ssid || it.bssid
                ? `${it.ssid || '(숨김)'}${it.bssid ? ` [${it.bssid}]` : ''}`
                : '-';
            const ipCell = it.client_ips?.length ? it.client_ips.join(', ') : it.client_ip || '-';
            return (
              <tr key={`${it.kind}-${it.start_tst}-${idx}`}>
                <td className="report-mono">{timeCell}</td>
                <td>{kindLabel}</td>
                <td className="report-mono">
                  {it.lat.toFixed(6)}, {it.lon.toFixed(6)}
                  {it.address && (
                    <>
                      <br />
                      <span className="report-muted">{it.address}</span>
                    </>
                  )}
                </td>
                <td>{it.alt !== undefined ? `${Math.round(it.alt)}m` : '-'}</td>
                <td>{it.acc !== undefined ? `±${Math.round(it.acc)}m` : '-'}</td>
                <td className="report-mono">{wifiCell}</td>
                <td className="report-mono">{ipCell}</td>
                <td>
                  {it.batt !== undefined ? `${it.batt}%` : '-'} / {connLabel(it.conn)}
                </td>
                <td className="report-mono">{it.source || '-'}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};
