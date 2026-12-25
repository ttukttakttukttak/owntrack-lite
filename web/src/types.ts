export interface Stats {
  total_points: number;
  wifi_points: number;
  unique_wifis: number;
  device_count: number;
  place_count: number;
  first_tst: number;
  last_tst: number;
  db_size_bytes: number;
}

export interface Device {
  id: number;
  tid: string;
  topic: string;
  name: string;
  last_seen: number;
}

export interface WifiNetwork {
  id: number;
  ssid: string;
  bssid: string;
  first_seen: number;
  last_seen: number;
  point_count: number;
  sample_lat?: number;
  sample_lon?: number;
}

export type MatchMode = 'wifi_and_radius' | 'bssid_only' | 'radius_only';

export interface Place {
  id: number;
  name: string;
  lat: number;
  lon: number;
  radius_m: number;
  ssid: string;
  bssid: string;
  match_mode: MatchMode;
  color: string;
  priority: number;
  created_at: number;
}

export interface RawPoint {
  id: number;
  device_id: number;
  tid?: string;
  tst: number;
  lat: number;
  lon: number;
  acc?: number;
  alt?: number;
  vel?: number;
  cog?: number;
  batt?: number;
  bs?: number;
  conn?: string;
  trig?: string;
  wifi_id?: number;
  ssid?: string;
  bssid?: string;
  client_ip?: string;
  address?: string;
  source?: string;
}

export interface TimelineItem {
  kind: 'stay' | 'point';
  is_auto_stay?: boolean;
  start_tst: number;
  end_tst: number;
  duration_sec: number;
  lat: number;
  lon: number;
  point_count: number;
  point_id?: number;
  place_id?: number;
  place_name?: string;
  place_color?: string;
  acc?: number;
  alt?: number;
  vel?: number;
  batt?: number;
  bs?: number;
  min_batt?: number;
  max_batt?: number;
  conn?: string;
  ssid?: string;
  bssid?: string;
  ssids?: string[];
  bssids?: string[];
  client_ip?: string;
  client_ips?: string[];
  tid?: string;
  source?: string;
  address?: string;
}

export interface RouteCoord {
  lat: number;
  lon: number;
  tst: number;
  is_place?: boolean;
  place_id?: number;
  ssid?: string;
}

export interface WifiHit {
  wifi_id?: number;
  ssid: string;
  bssid: string;
  count: number;
  first_tst: number;
  last_tst: number;
  sample_lat: number;
  sample_lon: number;
  place_name?: string;
}

export interface WifiSession {
  start_tst: number;
  end_tst: number;
  duration_sec: number;
  point_count: number;
  lat: number;
  lon: number;
  address?: string;
  client_ip?: string;
}

export interface WifiHistory {
  wifi: WifiNetwork;
  latest_lat?: number;
  latest_lon?: number;
  latest_tst?: number;
  latest_address?: string;
  sessions: WifiSession[];
  truncated?: boolean;
}

export interface TimelineResponse {
  raw_count: number;
  filtered_noise: number;
  smoothed_spikes?: number;
  collapsed_count: number;
  auto_stay_count?: number;
  truncated?: boolean;
  total_distance_m: number;
  items: TimelineItem[];
  route: RouteCoord[];
  raw_points?: RawPoint[];
  wifi_summary: WifiHit[];
}

export interface DaySummary {
  date: string;
  count: number;
}

export interface CountryStat {
  name: string;
  days: number;
  points: number;
}

export interface CityStat {
  city: string;
  country: string;
  days: number;
  points: number;
}

export interface MonthStat {
  ym: string;
  year: number;
  month: number;
  point_count: number;
  active_days: number;
  distance_m: number;
  countries: CountryStat[];
  cities: CityStat[];
  updated_at: number;
}

export interface YearStat {
  year: number;
  point_count: number;
  active_days: number;
  distance_m: number;
  countries: CountryStat[];
  cities: CityStat[];
  months?: MonthStat[];
}

export interface TravelStatsResponse {
  total: YearStat;
  years: YearStat[];
  updated_at: number;
}

export interface DayProofStatus {
  day: string;
  sealed: boolean;
  verified: boolean;
  status: 'verified' | 'tampered' | 'unsealed' | 'no_tsr';
  point_count: number;
  live_point_count: number;
  points_sha256?: string;
  manifest_sha256?: string;
  prev_manifest_sha256?: string;
  tsa_url?: string;
  sealed_at?: number;
  tsr_bytes?: number;
  can_seal: boolean;
}

export interface EvidenceSummary {
  point_count: number;
  raw_csv_sha256: string;
  raw_json_sha256: string;
  canonical_pts_sha256: string;
  daily_proofs: DayProofStatus[];
  auto_tsa_enabled: boolean;
}

export interface BackfillStatus {
  running: boolean;
  total_days: number;
  done_days: number;
  failed_days: number;
  total_sealed: number;
  current_day?: string;
  last_error?: string;
  started_at?: number;
  finished_at?: number;
}

export interface GeocodeBackfillStatus {
  running: boolean;
  total_cache: number;
  clean_korean: number;
  remaining: number;
  done: number;
  failed: number;
  current_key?: string;
  current_label?: string;
  last_error?: string;
  started_at?: number;
  finished_at?: number;
}

export type ShareMode = 'live' | 'history' | 'live_and_history';

export interface Share {
  id: number;
  slug: string;
  name: string;
  mode: ShareMode;
  device_id: number;
  from_tst: number;
  to_tst: number;
  live_trail_hours: number;
  has_password: boolean;
  show_places: boolean;
  allow_advanced_layers: boolean;
  expires_at: number;
  enabled: boolean;
  view_count: number;
  last_viewed_at: number;
  created_at: number;
  updated_at: number;
}

export interface ShareUpsertPayload {
  slug?: string;
  name: string;
  mode: ShareMode;
  device_id: number;
  from_tst: number;
  to_tst: number;
  live_trail_hours: number;
  password?: string;
  clear_password?: boolean;
  show_places: boolean;
  allow_advanced_layers: boolean;
  expires_at: number;
  enabled: boolean;
}

export interface SharePublicMeta {
  slug: string;
  name: string;
  mode: ShareMode;
  requires_password: boolean;
  unlocked: boolean;
  expires_at: number;
  from_tst?: number;
  to_tst?: number;
  live_trail_hours?: number;
  show_places?: boolean;
  allow_advanced_layers?: boolean;
  server_time: number;
}

export interface ShareLivePoint {
  tst: number;
  lat: number;
  lon: number;
  acc?: number;
  alt?: number;
  vel?: number;
  batt?: number;
  bs?: number;
  conn?: string;
  device_name?: string;
  place_name?: string;
  place_color?: string;
  address?: string;
}

export interface ShareLiveResponse {
  latest: ShareLivePoint | null;
  trail?: TimelineResponse;
  server_time: number;
}

export interface OwnerLivePoint extends ShareLivePoint {
  device_id: number;
  ssid?: string;
  bssid?: string;
  client_ip?: string;
}

export interface OwnerLiveResponse {
  latest: OwnerLivePoint | null;
  server_time: number;
}
