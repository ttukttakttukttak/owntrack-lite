import React, { useState } from 'react';
import { Move, X } from 'lucide-react';
import type { MatchMode, Place } from '../types';

export interface PlaceDraft {
  id?: number;
  name: string;
  lat: number;
  lon: number;
  radius_m: number;
  ssid: string;
  bssid: string;
  match_mode: MatchMode;
  color: string;
  priority: number;
}

// Colorblind-safe distinct palette (Blue, Orange, Purple, Sky, Magenta, Slate, Vermilion)
const PRESET_COLORS = [
  '#0072B2',
  '#E69F00',
  '#7c3aed',
  '#0284c7',
  '#CC79A7',
  '#334155',
  '#D55E00',
];

interface Props {
  draft: PlaceDraft;
  onChange: (next: PlaceDraft) => void;
  onClose: () => void;
  onSave: (draft: PlaceDraft) => Promise<void>;
}

export const PlaceModal: React.FC<Props> = ({ draft, onChange, onClose, onSave }) => {
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState('');

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!draft.name.trim()) {
      setErr('장소 이름을 입력하세요.');
      return;
    }
    setSaving(true);
    setErr('');
    try {
      await onSave(draft);
      onClose();
    } catch (e) {
      setErr(e instanceof Error ? e.message : '저장 실패');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="place-editor-panel">
      <h3>
        <span>{draft.id ? '장소 규칙 수정' : '새 장소 규칙 (한 점 고정)'}</span>
        <button className="btn icon-only" onClick={onClose} type="button" title="닫기">
          <X size={14} />
        </button>
      </h3>

      <div className="place-editor-hint">
        <Move size={11} style={{ verticalAlign: '-1px', marginRight: 4 }} />
        <strong>마우스 조절:</strong> 지도에서 <strong>중심 핀 드래그</strong>(또는 지도 클릭)로 위치를, 원 테두리의 <strong>↔ 반경 핸들 드래그</strong>로 범위를 조절할 수 있습니다.
      </div>

      <form onSubmit={handleSubmit}>
        <div className="form-grid">
          <div className="field full">
            <label>장소 이름 (예: 자취방, 본가, 회사)</label>
            <input
              className="input"
              value={draft.name}
              onChange={(e) => onChange({ ...draft, name: e.target.value })}
              placeholder="자취방"
              autoFocus
            />
          </div>

          <div className="field">
            <label>대표 위도 (Lat)</label>
            <input
              className="input mono"
              type="number"
              step="any"
              value={draft.lat}
              onChange={(e) => {
                const v = Number(e.target.value);
                if (!Number.isNaN(v)) onChange({ ...draft, lat: v });
              }}
            />
          </div>

          <div className="field">
            <label>대표 경도 (Lon)</label>
            <input
              className="input mono"
              type="number"
              step="any"
              value={draft.lon}
              onChange={(e) => {
                const v = Number(e.target.value);
                if (!Number.isNaN(v)) onChange({ ...draft, lon: v });
              }}
            />
          </div>

          <div className="field full">
            <label>
              판정 반경: <strong>{Math.round(draft.radius_m)}m</strong>
            </label>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <input
                type="range"
                min={20}
                max={2000}
                step={10}
                value={Math.min(2000, Math.max(20, draft.radius_m))}
                onChange={(e) => onChange({ ...draft, radius_m: Number(e.target.value) })}
                style={{ flex: 1, accentColor: 'var(--accent)' }}
              />
              <input
                className="input mono"
                type="number"
                min={10}
                max={50000}
                step={10}
                style={{ width: 82 }}
                value={Math.round(draft.radius_m)}
                onChange={(e) => {
                  const v = Number(e.target.value);
                  if (!Number.isNaN(v)) onChange({ ...draft, radius_m: v });
                }}
              />
            </div>
          </div>

          <div className="field">
            <label>우선순위 (높을수록 우선)</label>
            <input
              className="input"
              type="number"
              value={draft.priority}
              onChange={(e) => onChange({ ...draft, priority: Number(e.target.value) })}
            />
          </div>

          <div className="field">
            <label>매칭 방식</label>
            <select
              className="select"
              value={draft.match_mode}
              onChange={(e) =>
                onChange({ ...draft, match_mode: e.target.value as MatchMode })
              }
            >
              <option value="wifi_and_radius">반경 + Wi-Fi (추천)</option>
              <option value="bssid_only">BSSID 전용</option>
              <option value="radius_only">반경 전용</option>
            </select>
          </div>

          {draft.match_mode !== 'radius_only' && (
            <>
              <div className="field">
                <label>Wi-Fi SSID</label>
                <input
                  className="input"
                  value={draft.ssid}
                  onChange={(e) => onChange({ ...draft, ssid: e.target.value })}
                  placeholder="예: KT_GiGA_5G"
                />
              </div>
              <div className="field">
                <label>Wi-Fi BSSID (선택)</label>
                <input
                  className="input mono"
                  value={draft.bssid}
                  onChange={(e) => onChange({ ...draft, bssid: e.target.value })}
                  placeholder="MAC 주소"
                />
              </div>
            </>
          )}

          <div className="field full">
            <label>핀 색상</label>
            <div style={{ display: 'flex', gap: 8, marginTop: 2 }}>
              {PRESET_COLORS.map((c) => (
                <button
                  key={c}
                  type="button"
                  onClick={() => onChange({ ...draft, color: c })}
                  style={{
                    width: 24,
                    height: 24,
                    borderRadius: '50%',
                    background: c,
                    border:
                      draft.color === c
                        ? '3px solid #facc15'
                        : '2px solid var(--border)',
                    boxShadow: draft.color === c ? '0 0 0 2px #0f172a' : 'none',
                    cursor: 'pointer',
                  }}
                />
              ))}
            </div>
          </div>
        </div>

        {err && (
          <div style={{ color: 'var(--danger-text)', marginTop: 8, fontSize: 12 }}>{err}</div>
        )}

        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose}>
            취소
          </button>
          <button className="btn primary" type="submit" disabled={saving}>
            {saving ? '저장 중...' : '저장'}
          </button>
        </div>
      </form>
    </div>
  );
};

export function placeToDraft(p: Place): PlaceDraft {
  return {
    id: p.id,
    name: p.name,
    lat: p.lat,
    lon: p.lon,
    radius_m: p.radius_m,
    ssid: p.ssid,
    bssid: p.bssid,
    match_mode: p.match_mode,
    color: p.color,
    priority: p.priority,
  };
}
