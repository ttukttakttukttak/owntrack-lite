import React, { useCallback, useEffect, useState } from 'react';
import {
  Check,
  Clock,
  Copy,
  Edit3,
  ExternalLink,
  Eye,
  EyeOff,
  Globe,
  History,
  Link2,
  Lock,
  Plus,
  Radio,
  RefreshCw,
  Share2,
  ShieldCheck,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { Device, Share, ShareMode, ShareUpsertPayload } from '../types';
import {
  dateTimeToUnix,
  formatDateInput,
  formatDateInputInTz,
  formatDateTime,
  shiftDateStr,
} from '../utils';

interface Props {
  open: boolean;
  onClose: () => void;
  devices: Device[];
  timeZone: string;
  currentStartDate: string;
  currentEndDate: string;
  currentStartTime: string;
  currentEndTime: string;
}

type ExpiryPreset = 'keep' | 'none' | '1h' | '6h' | '24h' | '7d' | '30d' | 'custom';

function randomSlug(len = 20): string {
  const chars = 'abcdefghijklmnopqrstuvwxyz0123456789';
  const arr = new Uint8Array(len);
  crypto.getRandomValues(arr);
  let out = '';
  for (let i = 0; i < len; i++) {
    out += chars[arr[i] % chars.length];
  }
  return out;
}

function shareModeLabel(mode: ShareMode): string {
  switch (mode) {
    case 'live':
      return '실시간 위치';
    case 'history':
      return '과거 데이터';
    case 'live_and_history':
      return '실시간 + 과거';
  }
}

function shareStatusOf(sh: Share, nowSec: number): 'active' | 'paused' | 'expired' {
  if (!sh.enabled) return 'paused';
  if (sh.expires_at > 0 && nowSec > sh.expires_at) return 'expired';
  return 'active';
}

export const ShareManagerModal: React.FC<Props> = ({
  open,
  onClose,
  devices,
  timeZone,
  currentStartDate,
  currentEndDate,
  currentStartTime,
  currentEndTime,
}) => {
  const [shares, setShares] = useState<Share[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [copiedSlug, setCopiedSlug] = useState<string | null>(null);
  const [justCreated, setJustCreated] = useState<Share | null>(null);

  // Form state (null = list view, object = create/edit view)
  const [editingId, setEditingId] = useState<number | null>(null);
  const [formOpen, setFormOpen] = useState(false);

  const [name, setName] = useState('');
  const [slug, setSlug] = useState('');
  const [mode, setMode] = useState<ShareMode>('live');
  const [deviceId, setDeviceId] = useState<number>(0);
  const [liveTrailHours, setLiveTrailHours] = useState<number>(6);

  const [fromDate, setFromDate] = useState(currentStartDate);
  const [fromTime, setFromTime] = useState(currentStartTime);
  const [toDate, setToDate] = useState(currentEndDate);
  const [toTime, setToTime] = useState(currentEndTime);
  const [limitHistoryStart, setLimitHistoryStart] = useState(false);

  const [usePassword, setUsePassword] = useState(false);
  const [existingHasPassword, setExistingHasPassword] = useState(false);
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);

  const [showPlaces, setShowPlaces] = useState(true);
  const [allowAdvancedLayers, setAllowAdvancedLayers] = useState(false);
  const [enabled, setEnabled] = useState(true);
  const [expiryPreset, setExpiryPreset] = useState<ExpiryPreset>('none');
  const [existingExpiresAt, setExistingExpiresAt] = useState<number>(0);
  const [customExpiryDate, setCustomExpiryDate] = useState(
    shiftDateStr(formatDateInput(new Date()), 7)
  );
  const [customExpiryTime, setCustomExpiryTime] = useState('23:59');

  const [saving, setSaving] = useState(false);
  const [formErr, setFormErr] = useState('');

  const loadShares = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const list = await api.getShares();
      setShares(list);
    } catch (e) {
      setError(e instanceof Error ? e.message : '공유 목록 조회 실패');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    setFormOpen(false);
    setJustCreated(null);
    void loadShares();
  }, [open, loadShares]);

  if (!open) return null;

  const shareUrlOf = (s: string) => `${window.location.origin}/sharing/${s}`;

  const copyShareUrl = async (s: string) => {
    const url = shareUrlOf(s);
    try {
      await navigator.clipboard.writeText(url);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = url;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    }
    setCopiedSlug(s);
    window.setTimeout(() => {
      setCopiedSlug((cur) => (cur === s ? null : cur));
    }, 2000);
  };

  const openCreateForm = (presetMode: ShareMode = 'live') => {
    setEditingId(null);
    setFormErr('');
    setName(
      presetMode === 'live'
        ? '실시간 위치 공유'
        : presetMode === 'history'
          ? `${currentStartDate}${currentStartDate !== currentEndDate ? ` ~ ${currentEndDate}` : ''} 이동 기록`
          : '실시간 + 과거 위치 공유'
    );
    setSlug(randomSlug(20));
    setMode(presetMode);
    setDeviceId(0);
    setLiveTrailHours(6);
    setFromDate(currentStartDate);
    setFromTime(currentStartTime);
    setToDate(currentEndDate);
    setToTime(currentEndTime);
    setLimitHistoryStart(false);
    setUsePassword(false);
    setExistingHasPassword(false);
    setPassword('');
    setShowPassword(false);
    setShowPlaces(true);
    setAllowAdvancedLayers(false);
    setEnabled(true);
    setExpiryPreset('none');
    setExistingExpiresAt(0);
    setCustomExpiryDate(shiftDateStr(formatDateInput(new Date()), 7));
    setCustomExpiryTime('23:59');
    setFormOpen(true);
  };

  const openEditForm = (sh: Share) => {
    setEditingId(sh.id);
    setFormErr('');
    setName(sh.name);
    setSlug(sh.slug);
    setMode(sh.mode);
    setDeviceId(sh.device_id);
    setLiveTrailHours(sh.live_trail_hours);

    if (sh.from_tst > 0) {
      setFromDate(formatDateInputInTz(sh.from_tst, timeZone));
      setFromTime(formatDateTime(sh.from_tst, timeZone).slice(11, 16));
      setLimitHistoryStart(true);
    } else {
      setFromDate(currentStartDate);
      setFromTime('00:00');
      setLimitHistoryStart(false);
    }
    if (sh.to_tst > 0) {
      setToDate(formatDateInputInTz(sh.to_tst, timeZone));
      setToTime(formatDateTime(sh.to_tst, timeZone).slice(11, 16));
    } else {
      setToDate(currentEndDate);
      setToTime('23:59');
    }

    setUsePassword(sh.has_password);
    setExistingHasPassword(sh.has_password);
    setPassword('');
    setShowPassword(false);
    setShowPlaces(sh.show_places);
    setAllowAdvancedLayers(Boolean(sh.allow_advanced_layers));
    setEnabled(sh.enabled);
    setExistingExpiresAt(sh.expires_at);
    if (sh.expires_at > 0) {
      setExpiryPreset('keep');
      setCustomExpiryDate(formatDateInputInTz(sh.expires_at, timeZone));
      setCustomExpiryTime(formatDateTime(sh.expires_at, timeZone).slice(11, 16));
    } else {
      setExpiryPreset('none');
    }
    setFormOpen(true);
  };

  const computeExpiresAt = (): number => {
    const now = Math.floor(Date.now() / 1000);
    switch (expiryPreset) {
      case 'keep':
        return existingExpiresAt;
      case 'none':
        return 0;
      case '1h':
        return now + 3600;
      case '6h':
        return now + 6 * 3600;
      case '24h':
        return now + 24 * 3600;
      case '7d':
        return now + 7 * 86400;
      case '30d':
        return now + 30 * 86400;
      case 'custom':
        return dateTimeToUnix(customExpiryDate, customExpiryTime, timeZone, true);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormErr('');
    const trimmedName = name.trim();
    if (!trimmedName) {
      setFormErr('공유 이름을 입력하세요.');
      return;
    }
    if (usePassword && !existingHasPassword && !password) {
      setFormErr('비밀번호 보호를 선택했습니다. 비밀번호를 입력하세요.');
      return;
    }

    let fromTst = 0;
    let toTst = 0;
    if (mode === 'history') {
      fromTst = dateTimeToUnix(fromDate, fromTime, timeZone, false);
      toTst = dateTimeToUnix(toDate, toTime, timeZone, true);
      if (fromTst > toTst) {
        setFormErr('시작 시간이 종료 시간보다 늦을 수 없습니다.');
        return;
      }
    } else if (mode === 'live_and_history' && limitHistoryStart) {
      fromTst = dateTimeToUnix(fromDate, fromTime, timeZone, false);
    }

    const payload: ShareUpsertPayload = {
      slug: slug.trim() || undefined,
      name: trimmedName,
      mode,
      device_id: deviceId,
      from_tst: fromTst,
      to_tst: toTst,
      live_trail_hours: mode === 'history' ? 0 : liveTrailHours,
      show_places: showPlaces,
      allow_advanced_layers: allowAdvancedLayers,
      expires_at: computeExpiresAt(),
      enabled,
    };

    if (!usePassword) {
      if (existingHasPassword) {
        payload.clear_password = true;
      }
    } else if (password) {
      payload.password = password;
    }

    setSaving(true);
    try {
      let saved: Share;
      if (editingId) {
        saved = await api.updateShare(editingId, payload);
      } else {
        saved = await api.createShare(payload);
        setJustCreated(saved);
      }
      await loadShares();
      setFormOpen(false);
    } catch (err) {
      setFormErr(err instanceof Error ? err.message : '저장에 실패했습니다.');
    } finally {
      setSaving(false);
    }
  };

  const handleToggleEnabled = async (sh: Share) => {
    try {
      await api.updateShare(sh.id, {
        slug: sh.slug,
        name: sh.name,
        mode: sh.mode,
        device_id: sh.device_id,
        from_tst: sh.from_tst,
        to_tst: sh.to_tst,
        live_trail_hours: sh.live_trail_hours,
        show_places: sh.show_places,
        allow_advanced_layers: Boolean(sh.allow_advanced_layers),
        expires_at: sh.expires_at,
        enabled: !sh.enabled,
      });
      await loadShares();
    } catch (e) {
      setError(e instanceof Error ? e.message : '상태 변경 실패');
    }
  };

  const handleDelete = async (sh: Share) => {
    if (!confirm(`"${sh.name}" 공유 링크(/sharing/${sh.slug})를 삭제할까요?\n삭제 즉시 해당 링크는 열람할 수 없게 됩니다.`)) {
      return;
    }
    try {
      await api.deleteShare(sh.id);
      if (justCreated?.id === sh.id) setJustCreated(null);
      await loadShares();
    } catch (e) {
      setError(e instanceof Error ? e.message : '삭제 실패');
    }
  };

  const nowSec = Math.floor(Date.now() / 1000);

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="ot-link-modal" onClick={(e) => e.stopPropagation()}>
        <div className="stats-header">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0, flex: 1 }}>
            <Share2 size={17} color="var(--accent)" style={{ flexShrink: 0 }} />
            <div style={{ minWidth: 0 }}>
              <div style={{ fontWeight: 800, fontSize: 15 }}>위치 공유 링크 관리</div>
              <div className="hide-xs" style={{ fontSize: 11, color: 'var(--muted)' }}>
                실시간 위치 또는 지정한 과거 기간을 고유 URL(/sharing/...)로 공유합니다
              </div>
            </div>
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
            {!formOpen && (
              <button
                className="btn mini primary"
                onClick={() => openCreateForm('live')}
              >
                <Plus size={12} />새 공유 링크
              </button>
            )}
            <button className="btn icon-only" onClick={onClose} title="닫기">
              <X size={15} />
            </button>
          </div>
        </div>

        <div className="stats-body">
          {error && <div className="login-error" style={{ marginBottom: 0 }}>{error}</div>}

          {justCreated && !formOpen && (
            <div className="ot-link-created-banner">
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <div style={{ fontWeight: 700, fontSize: 12.5, display: 'flex', alignItems: 'center', gap: 6 }}>
                  <Check size={14} />
                  공유 링크가 생성되었습니다: {justCreated.name}
                </div>
                <button
                  className="btn mini icon-only"
                  onClick={() => setJustCreated(null)}
                  title="닫기"
                >
                  <X size={12} />
                </button>
              </div>
              <div className="ot-link-url-row" style={{ marginTop: 6 }}>
                <code className="ot-link-url-code">{shareUrlOf(justCreated.slug)}</code>
                <button
                  className="btn mini primary"
                  onClick={() => void copyShareUrl(justCreated.slug)}
                >
                  {copiedSlug === justCreated.slug ? <Check size={11} /> : <Copy size={11} />}
                  {copiedSlug === justCreated.slug ? '복사됨' : 'URL 복사'}
                </button>
                <a
                  className="btn mini"
                  href={`/sharing/${justCreated.slug}`}
                  target="_blank"
                  rel="noreferrer"
                >
                  <ExternalLink size={11} />
                  열어보기
                </a>
              </div>
            </div>
          )}

          {formOpen ? (
            <form className="ot-link-form" onSubmit={handleSubmit}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <strong style={{ fontSize: 14 }}>
                  {editingId ? '공유 링크 설정 수정' : '새 공유 링크 만들기'}
                </strong>
                <button
                  type="button"
                  className="btn mini"
                  onClick={() => setFormOpen(false)}
                >
                  목록으로
                </button>
              </div>

              <div className="field">
                <label>공유 이름</label>
                <input
                  className="input"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="예: 실시간 위치, 제주도 여행 기록"
                  autoFocus
                />
              </div>

              <div className="field">
                <label>공유 범위 (실시간 / 과거 데이터)</label>
                <div className="ot-link-mode-grid">
                  <button
                    type="button"
                    className={`ot-link-mode-card ${mode === 'live' ? 'active' : ''}`}
                    onClick={() => setMode('live')}
                  >
                    <Radio size={15} />
                    <div className="ot-link-mode-title">실시간 위치</div>
                    <div className="ot-link-mode-sub">현재 위치 + 최근 이동 경로</div>
                  </button>
                  <button
                    type="button"
                    className={`ot-link-mode-card ${mode === 'history' ? 'active' : ''}`}
                    onClick={() => setMode('history')}
                  >
                    <History size={15} />
                    <div className="ot-link-mode-title">과거 데이터</div>
                    <div className="ot-link-mode-sub">지정한 기간의 이동 기록</div>
                  </button>
                  <button
                    type="button"
                    className={`ot-link-mode-card ${mode === 'live_and_history' ? 'active' : ''}`}
                    onClick={() => setMode('live_and_history')}
                  >
                    <Clock size={15} />
                    <div className="ot-link-mode-title">실시간 + 과거</div>
                    <div className="ot-link-mode-sub">현재 위치와 과거 기록 모두</div>
                  </button>
                </div>
              </div>

              {(mode === 'live' || mode === 'live_and_history') && (
                <div className="field">
                  <label>실시간 화면에 함께 보여줄 최근 이동 경로</label>
                  <select
                    className="select"
                    value={liveTrailHours}
                    onChange={(e) => setLiveTrailHours(Number(e.target.value))}
                  >
                    <option value={0}>현재 위치만 표시 (경로 숨김)</option>
                    <option value={1}>최근 1시간 경로</option>
                    <option value={3}>최근 3시간 경로</option>
                    <option value={6}>최근 6시간 경로 (추천)</option>
                    <option value={12}>최근 12시간 경로</option>
                    <option value={24}>최근 24시간 경로</option>
                  </select>
                </div>
              )}

              {mode === 'history' && (
                <div className="ot-link-subbox">
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 6 }}>
                    <label style={{ fontWeight: 700, fontSize: 12 }}>공유할 과거 기간 설정</label>
                    <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
                      <button
                        type="button"
                        className="btn mini"
                        onClick={() => {
                          setFromDate(currentStartDate);
                          setFromTime(currentStartTime);
                          setToDate(currentEndDate);
                          setToTime(currentEndTime);
                        }}
                      >
                        현재 지도 기간
                      </button>
                      <button
                        type="button"
                        className="btn mini"
                        onClick={() => {
                          const today = formatDateInput(new Date());
                          setFromDate(today);
                          setFromTime('00:00');
                          setToDate(today);
                          setToTime('23:59');
                        }}
                      >
                        오늘
                      </button>
                      <button
                        type="button"
                        className="btn mini"
                        onClick={() => {
                          const today = formatDateInput(new Date());
                          setFromDate(shiftDateStr(today, -6));
                          setFromTime('00:00');
                          setToDate(today);
                          setToTime('23:59');
                        }}
                      >
                        최근 7일
                      </button>
                    </div>
                  </div>
                  <div className="popover-date-grid" style={{ marginTop: 6 }}>
                    <input
                      type="date"
                      className="input"
                      value={fromDate}
                      onChange={(e) => {
                        setFromDate(e.target.value);
                        if (e.target.value > toDate) setToDate(e.target.value);
                      }}
                    />
                    <input
                      type="time"
                      className="input"
                      value={fromTime}
                      onChange={(e) => setFromTime(e.target.value)}
                    />
                    <input
                      type="date"
                      className="input"
                      value={toDate}
                      onChange={(e) => {
                        setToDate(e.target.value);
                        if (e.target.value < fromDate) setFromDate(e.target.value);
                      }}
                    />
                    <input
                      type="time"
                      className="input"
                      value={toTime}
                      onChange={(e) => setToTime(e.target.value)}
                    />
                  </div>
                </div>
              )}

              {mode === 'live_and_history' && (
                <div className="ot-link-subbox">
                  <label className="playback-check" style={{ fontSize: 12, fontWeight: 600 }}>
                    <input
                      type="checkbox"
                      checked={limitHistoryStart}
                      onChange={(e) => setLimitHistoryStart(e.target.checked)}
                    />
                    특정 날짜 이후의 과거 기록만 열람 허용
                  </label>
                  {limitHistoryStart && (
                    <div className="popover-date-grid" style={{ marginTop: 6 }}>
                      <input
                        type="date"
                        className="input"
                        value={fromDate}
                        onChange={(e) => setFromDate(e.target.value)}
                      />
                      <input
                        type="time"
                        className="input"
                        value={fromTime}
                        onChange={(e) => setFromTime(e.target.value)}
                      />
                    </div>
                  )}
                </div>
              )}

              {/* Password Access Control */}
              <div className="field">
                <label>열람 보안 설정</label>
                <div className="ot-link-access-row">
                  <button
                    type="button"
                    className={`ot-link-access-btn ${!usePassword ? 'active' : ''}`}
                    onClick={() => setUsePassword(false)}
                  >
                    <Globe size={14} />
                    <span>URL로 바로 보기 (비밀번호 없음)</span>
                  </button>
                  <button
                    type="button"
                    className={`ot-link-access-btn ${usePassword ? 'active' : ''}`}
                    onClick={() => setUsePassword(true)}
                  >
                    <Lock size={14} />
                    <span>비밀번호 입력 후 보기</span>
                  </button>
                </div>

                {usePassword && (
                  <div style={{ marginTop: 8 }}>
                    <div style={{ display: 'flex', gap: 6 }}>
                      <input
                        className="input"
                        style={{ flex: 1 }}
                        type={showPassword ? 'text' : 'password'}
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                        placeholder={
                          existingHasPassword
                            ? '새 비밀번호 입력 (비워두면 기존 비밀번호 유지)'
                            : '공유 링크 열람 비밀번호 입력'
                        }
                        autoComplete="new-password"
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
                    {existingHasPassword && (
                      <div style={{ fontSize: 11, color: 'var(--muted)', marginTop: 4 }}>
                        비밀번호를 변경하면 기존에 열람 중이던 세션은 즉시 다시 인증해야 합니다.
                      </div>
                    )}
                  </div>
                )}
              </div>

              {/* URL Slug & Expiration */}
              <div className="ot-link-two-col">
                <div className="field">
                  <label>공유 URL 경로</label>
                  <div className="ot-link-slug-input-wrap">
                    <span className="ot-link-slug-prefix">/sharing/</span>
                    <input
                      className="input mono"
                      style={{ flex: 1, minWidth: 0 }}
                      value={slug}
                      onChange={(e) => setSlug(e.target.value)}
                      placeholder="자동 생성 (20자리)"
                    />
                    <button
                      type="button"
                      className="btn icon-only"
                      onClick={() => setSlug(randomSlug(20))}
                      title="랜덤 경로 재생성"
                    >
                      <RefreshCw size={13} />
                    </button>
                  </div>
                </div>

                <div className="field">
                  <label>링크 유효 기간</label>
                  <select
                    className="select"
                    value={expiryPreset}
                    onChange={(e) => setExpiryPreset(e.target.value as ExpiryPreset)}
                  >
                    {existingExpiresAt > 0 && (
                      <option value="keep">
                        기존 유지 ({formatDateTime(existingExpiresAt, timeZone).slice(0, 16)})
                      </option>
                    )}
                    <option value="none">만료 없음 (직접 끌 때까지)</option>
                    <option value="1h">1시간 후 만료</option>
                    <option value="6h">6시간 후 만료</option>
                    <option value="24h">24시간 후 만료</option>
                    <option value="7d">7일 후 만료</option>
                    <option value="30d">30일 후 만료</option>
                    <option value="custom">만료 일시 직접 지정</option>
                  </select>
                </div>
              </div>

              {expiryPreset === 'custom' && (
                <div className="popover-date-grid">
                  <input
                    type="date"
                    className="input"
                    value={customExpiryDate}
                    onChange={(e) => setCustomExpiryDate(e.target.value)}
                  />
                  <input
                    type="time"
                    className="input"
                    value={customExpiryTime}
                    onChange={(e) => setCustomExpiryTime(e.target.value)}
                  />
                </div>
              )}

              {devices.length > 1 && (
                <div className="field">
                  <label>공유할 기기</label>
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
                </div>
              )}

              <div className="ot-link-privacy-box">
                <label className="playback-check" style={{ fontSize: 12, fontWeight: 600 }}>
                  <input
                    type="checkbox"
                    checked={showPlaces}
                    onChange={(e) => setShowPlaces(e.target.checked)}
                  />
                  등록한 장소 이름 표시 (예: 집, 회사 등 · 해제 시 일반 주소만 표시)
                </label>
                <label className="playback-check" style={{ fontSize: 12, fontWeight: 600, marginTop: 5 }}>
                  <input
                    type="checkbox"
                    checked={allowAdvancedLayers}
                    onChange={(e) => setAllowAdvancedLayers(e.target.checked)}
                  />
                  고급 지도 옵션 허용 (한 점 합치기 해제 · 자동 방문 · 튀는 점 보정 · 장소 반경 · 원본 겹치기 · 정확도 필터)
                </label>
                {editingId !== null && (
                  <label className="playback-check" style={{ fontSize: 12, fontWeight: 600, marginTop: 4 }}>
                    <input
                      type="checkbox"
                      checked={enabled}
                      onChange={(e) => setEnabled(e.target.checked)}
                    />
                    공유 링크 활성화
                  </label>
                )}
                <div style={{ fontSize: 11, color: 'var(--muted)', marginTop: 4, display: 'flex', alignItems: 'center', gap: 5 }}>
                  <ShieldCheck size={12} color="var(--accent)" />
                  Wi-Fi 이름(SSID)·MAC(BSSID) 및 외부 IP 주소는 공유 페이지에 절대 노출되지 않습니다.
                </div>
              </div>

              {formErr && <div className="login-error" style={{ marginBottom: 0 }}>{formErr}</div>}

              <div className="modal-actions">
                <button type="button" className="btn" onClick={() => setFormOpen(false)}>
                  취소
                </button>
                <button type="submit" className="btn primary" disabled={saving}>
                  {saving ? '저장 중...' : editingId ? '설정 저장' : '공유 링크 생성'}
                </button>
              </div>
            </form>
          ) : (
            <>
              {loading && shares.length === 0 ? (
                <div className="empty-box">공유 링크를 불러오는 중...</div>
              ) : shares.length === 0 ? (
                <div className="empty-box">
                  <Link2 size={24} style={{ opacity: 0.5, marginBottom: 6 }} />
                  <div style={{ fontWeight: 700, color: 'var(--text)', marginBottom: 4 }}>
                    생성된 위치 공유 링크가 없습니다
                  </div>
                  <div style={{ fontSize: 12, marginBottom: 12 }}>
                    실시간 위치나 특정 여행/과거 기간을 고유 URL로 공유하고 비밀번호를 걸 수 있습니다.
                  </div>
                  <div style={{ display: 'flex', gap: 8, justifyContent: 'center', flexWrap: 'wrap' }}>
                    <button
                      className="btn primary"
                      onClick={() => openCreateForm('live')}
                    >
                      <Radio size={13} />
                      실시간 위치 공유 만들기
                    </button>
                    <button
                      className="btn"
                      onClick={() => openCreateForm('history')}
                    >
                      <History size={13} />
                      현재 기간 과거 공유 만들기
                    </button>
                  </div>
                </div>
              ) : (
                <div className="ot-link-list">
                  {shares.map((sh) => {
                    const status = shareStatusOf(sh, nowSec);
                    const url = shareUrlOf(sh.slug);
                    return (
                      <div key={sh.id} className={`ot-link-card ${status !== 'active' ? 'inactive' : ''}`}>
                        <div className="ot-link-card-top">
                          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                            <strong style={{ fontSize: 13.5 }}>{sh.name}</strong>
                            <span className={`ot-link-badge mode-${sh.mode}`}>
                              {sh.mode === 'live' && <Radio size={10} />}
                              {sh.mode === 'history' && <History size={10} />}
                              {sh.mode === 'live_and_history' && <Clock size={10} />}
                              {shareModeLabel(sh.mode)}
                            </span>
                            <span className={`ot-link-badge ${sh.has_password ? 'locked' : 'public'}`}>
                              {sh.has_password ? <Lock size={10} /> : <Globe size={10} />}
                              {sh.has_password ? '비밀번호 보호' : '바로 보기'}
                            </span>
                            {status === 'paused' && (
                              <span className="ot-link-badge paused">일시정지</span>
                            )}
                            {status === 'expired' && (
                              <span className="ot-link-badge expired">만료됨</span>
                            )}
                          </div>
                          <div style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
                            <button
                              className="btn mini"
                              onClick={() => void handleToggleEnabled(sh)}
                              title={sh.enabled ? '공유 일시정지' : '공유 다시 활성화'}
                            >
                              {sh.enabled ? '중지' : '재개'}
                            </button>
                            <button
                              className="btn mini"
                              onClick={() => openEditForm(sh)}
                              title="설정 수정"
                            >
                              <Edit3 size={11} />
                            </button>
                            <button
                              className="btn mini danger"
                              onClick={() => void handleDelete(sh)}
                              title="삭제"
                            >
                              <Trash2 size={11} />
                            </button>
                          </div>
                        </div>

                        <div className="ot-link-url-row">
                          <code className="ot-link-url-code">{url}</code>
                          <button
                            className="btn mini primary"
                            onClick={() => void copyShareUrl(sh.slug)}
                          >
                            {copiedSlug === sh.slug ? <Check size={11} /> : <Copy size={11} />}
                            {copiedSlug === sh.slug ? '복사됨' : '복사'}
                          </button>
                          <a
                            className="btn mini"
                            href={`/sharing/${sh.slug}`}
                            target="_blank"
                            rel="noreferrer"
                            title="새 탭에서 열기"
                          >
                            <ExternalLink size={11} />
                          </a>
                        </div>

                        <div className="ot-link-card-meta">
                          <span>
                            {sh.mode === 'live'
                              ? sh.live_trail_hours > 0
                                ? `실시간 + 최근 ${sh.live_trail_hours}시간 경로`
                                : '실시간 현재 위치만'
                              : sh.mode === 'history'
                                ? `${formatDateTime(sh.from_tst, timeZone).slice(0, 16)} ~ ${formatDateTime(sh.to_tst, timeZone).slice(0, 16)}`
                                : sh.from_tst > 0
                                  ? `${formatDateInputInTz(sh.from_tst, timeZone)} 이후 ~ 실시간`
                                  : '전체 과거 기록 ~ 실시간'}
                          </span>
                          <span>·</span>
                          <span>
                            {sh.expires_at > 0
                              ? `만료: ${formatDateTime(sh.expires_at, timeZone).slice(0, 16)}`
                              : '만료 없음'}
                          </span>
                          <span>·</span>
                          <span>조회 {sh.view_count.toLocaleString()}회</span>
                          {sh.last_viewed_at > 0 && (
                            <>
                              <span>·</span>
                              <span>최근 열람 {formatDateTime(sh.last_viewed_at, timeZone).slice(5, 16)}</span>
                            </>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
};
