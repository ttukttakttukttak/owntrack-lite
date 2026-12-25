import type { TimelineResponse } from './types';

export interface ReportLaunchParams {
  timeline: TimelineResponse;
  from: number;
  to: number;
  tzId: string;
  deviceId: number;
  wifiId: number;
  deviceLabel: string;
  maxAcc: number;
  collapse: boolean;
}

export async function sha256Hex(text: string): Promise<string> {
  if (typeof crypto !== 'undefined' && crypto.subtle) {
    const data = new TextEncoder().encode(text);
    const buf = await crypto.subtle.digest('SHA-256', data);
    return Array.from(new Uint8Array(buf))
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('');
  }
  return '(HTTPS/localhost 환경에서 SHA-256 자동 계산)';
}

export function reportCacheKey(from: number, to: number, deviceId: number, wifiId: number, maxAcc: number, collapse: boolean): string {
  return `owntrack_report_${from}_${to}_${deviceId}_${wifiId}_${maxAcc}_${collapse ? 1 : 0}`;
}

export function openEvidenceReport(params: ReportLaunchParams) {
  const { timeline, from, to, tzId, deviceId, wifiId, deviceLabel, maxAcc, collapse } = params;

  const sp = new URLSearchParams();
  sp.set('from', String(from));
  sp.set('to', String(to));
  sp.set('tz', tzId);
  if (deviceId > 0) sp.set('device_id', String(deviceId));
  if (wifiId > 0) sp.set('wifi_id', String(wifiId));
  sp.set('max_acc', String(maxAcc));
  sp.set('collapse', collapse ? 'true' : 'false');
  sp.set('device', deviceLabel);

  // Cache current timeline in sessionStorage for instant rendering; ReportPage falls back to API on reload.
  try {
    const key = reportCacheKey(from, to, deviceId, wifiId, maxAcc, collapse);
    sessionStorage.setItem(key, JSON.stringify({ timeline, deviceLabel }));
  } catch {
    // Ignore quota errors (e.g. huge timelines); ReportPage will fetch directly from /api/timeline.
  }

  const url = `/report?${sp.toString()}`;
  const win = window.open(url, '_blank');
  if (!win) {
    window.location.href = url;
  }
}
