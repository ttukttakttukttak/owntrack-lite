import type {
  BackfillStatus,
  DayProofStatus,
  DaySummary,
  Device,
  EvidenceSummary,
  GeocodeBackfillStatus,
  OwnerLiveResponse,
  Place,
  Share,
  ShareLiveResponse,
  SharePublicMeta,
  ShareUpsertPayload,
  Stats,
  TimelineResponse,
  TravelStatsResponse,
  WifiHistory,
  WifiNetwork,
} from './types';

async function req<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, init);
  if (!res.ok) {
    const txt = await res.text();
    throw new Error(txt || `HTTP ${res.status}`);
  }
  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

export interface AuthStatus {
  auth_enabled: boolean;
  authenticated: boolean;
  user: string;
  auth_mode: 'session' | 'authentik' | 'basic' | 'token' | 'none';
}

export const api = {
  getAuthMe: () => req<AuthStatus>('/api/auth/me'),
  login: (username: string, password: string) =>
    req<{ ok: boolean; user: string }>('/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password }),
    }),
  logout: () =>
    req<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  getStats: () => req<Stats>('/api/stats'),
  getTravelStats: (tzOffsetSec: number, rebuild = false) =>
    req<TravelStatsResponse>(
      `/api/stats/travel?tz_offset=${tzOffsetSec}${rebuild ? '&rebuild=true' : ''}`,
      rebuild ? { method: 'POST' } : undefined
    ),
  getDevices: () => req<Device[]>('/api/devices'),
  getLive: (deviceId = 0) =>
    req<OwnerLiveResponse>(`/api/live${deviceId > 0 ? `?device_id=${deviceId}` : ''}`),
  getPlaces: () => req<Place[]>('/api/places'),
  createPlace: (p: Omit<Place, 'id' | 'created_at'>) =>
    req<Place>('/api/places', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(p),
    }),
  updatePlace: (id: number, p: Omit<Place, 'id' | 'created_at'>) =>
    req<Place>(`/api/places/${id}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(p),
    }),
  deletePlace: (id: number) =>
    req<void>(`/api/places/${id}`, { method: 'DELETE' }),
  getWifis: (q = '', limit = 200) =>
    req<WifiNetwork[]>(
      `/api/wifis?q=${encodeURIComponent(q)}&limit=${limit}`
    ),
  getWifiHistory: (wifiId: number, limit = 150) =>
    req<WifiHistory>(`/api/wifis/${wifiId}/history?limit=${limit}`),
  getDays: (from: number, to: number, deviceId = 0) => {
    const tzOffset = -new Date().getTimezoneOffset() * 60;
    return req<DaySummary[]>(
      `/api/days?from=${from}&to=${to}&tz_offset=${tzOffset}&device_id=${deviceId}`
    );
  },
  getTimeline: (params: {
    from: number;
    to: number;
    deviceId?: number;
    wifiId?: number;
    maxAcc?: number;
    collapse?: boolean;
    autoStay?: boolean;
    smooth?: boolean;
    raw?: boolean;
  }) => {
    const sp = new URLSearchParams();
    sp.set('from', String(params.from));
    sp.set('to', String(params.to));
    if (params.deviceId) sp.set('device_id', String(params.deviceId));
    if (params.wifiId) sp.set('wifi_id', String(params.wifiId));
    if (params.maxAcc !== undefined) sp.set('max_acc', String(params.maxAcc));
    sp.set('collapse', params.collapse === false ? 'false' : 'true');
    sp.set('auto_stay', params.autoStay === false ? 'false' : 'true');
    sp.set('smooth', params.smooth === false ? 'false' : 'true');
    if (params.raw) sp.set('raw', 'true');
    return req<TimelineResponse>(`/api/timeline?${sp.toString()}`);
  },
  reverseGeocode: (lat: number, lon: number) =>
    req<{ label: string; city?: string; country?: string; error?: string }>(
      `/api/geocode?lat=${lat}&lon=${lon}`
    ),
  getGeocodeBackfillStatus: () =>
    req<GeocodeBackfillStatus>('/api/geocode/backfill'),
  startGeocodeBackfill: () =>
    req<GeocodeBackfillStatus>('/api/geocode/backfill', { method: 'POST' }),
  stopGeocodeBackfill: () =>
    req<GeocodeBackfillStatus>('/api/geocode/backfill/stop', { method: 'POST' }),
  buildExportUrl: (params: {
    from: number;
    to: number;
    format: 'csv' | 'json';
    deviceId?: number;
    wifiId?: number;
    tz: string;
  }) => {
    const sp = new URLSearchParams();
    sp.set('from', String(params.from));
    sp.set('to', String(params.to));
    sp.set('format', params.format);
    sp.set('tz', params.tz);
    if (params.deviceId) sp.set('device_id', String(params.deviceId));
    if (params.wifiId) sp.set('wifi_id', String(params.wifiId));
    return `/api/export?${sp.toString()}`;
  },
  getEvidenceSummary: (params: {
    from: number;
    to: number;
    deviceId?: number;
    wifiId?: number;
    tz: string;
  }) => {
    const sp = new URLSearchParams();
    sp.set('from', String(params.from));
    sp.set('to', String(params.to));
    sp.set('tz', params.tz);
    if (params.deviceId) sp.set('device_id', String(params.deviceId));
    if (params.wifiId) sp.set('wifi_id', String(params.wifiId));
    return req<EvidenceSummary>(`/api/evidence/summary?${sp.toString()}`);
  },
  buildEvidenceBundleUrl: (params: {
    from: number;
    to: number;
    deviceId?: number;
    wifiId?: number;
    tz: string;
  }) => {
    const sp = new URLSearchParams();
    sp.set('from', String(params.from));
    sp.set('to', String(params.to));
    sp.set('tz', params.tz);
    if (params.deviceId) sp.set('device_id', String(params.deviceId));
    if (params.wifiId) sp.set('wifi_id', String(params.wifiId));
    return `/api/evidence/bundle?${sp.toString()}`;
  },
  sealDayProof: (day: string, tz: string) =>
    req<DayProofStatus>(
      `/api/proofs/seal?day=${encodeURIComponent(day)}&tz=${encodeURIComponent(tz)}`,
      { method: 'POST' }
    ),
  getBackfillStatus: () => req<BackfillStatus>('/api/proofs/backfill'),
  startBackfill: (tz: string) =>
    req<BackfillStatus>(`/api/proofs/backfill?tz=${encodeURIComponent(tz)}`, {
      method: 'POST',
    }),
  stopBackfill: () =>
    req<BackfillStatus>('/api/proofs/backfill/stop', { method: 'POST' }),

  // Owner Share Management APIs
  getShares: () => req<Share[]>('/api/shares', { cache: 'no-store' }),
  createShare: (payload: ShareUpsertPayload) =>
    req<Share>('/api/shares', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  updateShare: (id: number, payload: ShareUpsertPayload) =>
    req<Share>(`/api/shares/${id}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  deleteShare: (id: number) =>
    req<void>(`/api/shares/${id}`, { method: 'DELETE' }),

  // Public Share Viewer APIs (/sharing/:slug)
  getPublicShare: (slug: string, visit = false) =>
    req<SharePublicMeta>(
      `/api/sharing/${encodeURIComponent(slug)}${visit ? '?visit=1' : ''}`
    ),
  unlockPublicShare: (slug: string, password: string) =>
    req<{ ok: boolean }>(`/api/sharing/${encodeURIComponent(slug)}/unlock`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password }),
    }),
  getPublicShareLive: (
    slug: string,
    params:
      | boolean
      | {
          trail?: boolean;
          maxAcc?: number;
          collapse?: boolean;
          autoStay?: boolean;
          smooth?: boolean;
          raw?: boolean;
        } = false
  ) => {
    const opts = typeof params === 'boolean' ? { trail: params } : params;
    const sp = new URLSearchParams();
    if (opts.trail) sp.set('trail', 'true');
    if (opts.maxAcc !== undefined) sp.set('max_acc', String(opts.maxAcc));
    if (opts.collapse !== undefined) sp.set('collapse', opts.collapse ? 'true' : 'false');
    if (opts.autoStay !== undefined) sp.set('auto_stay', opts.autoStay ? 'true' : 'false');
    if (opts.smooth !== undefined) sp.set('smooth', opts.smooth ? 'true' : 'false');
    if (opts.raw) sp.set('raw', 'true');
    const qs = sp.toString();
    return req<ShareLiveResponse>(
      `/api/sharing/${encodeURIComponent(slug)}/live${qs ? `?${qs}` : ''}`
    );
  },
  getPublicShareTimeline: (
    slug: string,
    params: {
      from?: number;
      to?: number;
      maxAcc?: number;
      collapse?: boolean;
      autoStay?: boolean;
      smooth?: boolean;
      raw?: boolean;
    } = {}
  ) => {
    const sp = new URLSearchParams();
    if (params.from !== undefined) sp.set('from', String(params.from));
    if (params.to !== undefined) sp.set('to', String(params.to));
    if (params.maxAcc !== undefined) sp.set('max_acc', String(params.maxAcc));
    if (params.collapse !== undefined) sp.set('collapse', params.collapse ? 'true' : 'false');
    if (params.autoStay !== undefined) sp.set('auto_stay', params.autoStay ? 'true' : 'false');
    if (params.smooth !== undefined) sp.set('smooth', params.smooth ? 'true' : 'false');
    if (params.raw) sp.set('raw', 'true');
    const qs = sp.toString();
    return req<TimelineResponse>(
      `/api/sharing/${encodeURIComponent(slug)}/timeline${qs ? `?${qs}` : ''}`
    );
  },
  getPublicSharePlaces: (slug: string) =>
    req<Place[]>(`/api/sharing/${encodeURIComponent(slug)}/places`),
  getPublicShareDays: (slug: string, params: { from?: number; to?: number } = {}) => {
    const tzOffset = -new Date().getTimezoneOffset() * 60;
    const sp = new URLSearchParams();
    sp.set('tz_offset', String(tzOffset));
    if (params.from !== undefined) sp.set('from', String(params.from));
    if (params.to !== undefined) sp.set('to', String(params.to));
    return req<DaySummary[]>(
      `/api/sharing/${encodeURIComponent(slug)}/days?${sp.toString()}`
    );
  },
};
