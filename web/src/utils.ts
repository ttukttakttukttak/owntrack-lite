export interface TimezoneOption {
  id: string;
  label: string;
  offsetMin: number; // fixed offset minutes for crisp input conversion
}

export const TIMEZONE_OPTIONS: TimezoneOption[] = [
  { id: 'Asia/Seoul', label: '한국 KST (UTC+9)', offsetMin: 540 },
  { id: 'UTC', label: 'UTC (UTC+0)', offsetMin: 0 },
  { id: 'Asia/Tokyo', label: '일본 JST (UTC+9)', offsetMin: 540 },
  { id: 'Asia/Shanghai', label: '중국 CST (UTC+8)', offsetMin: 480 },
  { id: 'Europe/London', label: '영국 GMT (UTC+0)', offsetMin: 0 },
  { id: 'America/New_York', label: '미국 동부 EST (UTC-5)', offsetMin: -300 },
  { id: 'America/Los_Angeles', label: '미국 서부 PST (UTC-8)', offsetMin: -480 },
];

export function getTzOffsetMin(tzId: string): number {
  return TIMEZONE_OPTIONS.find((t) => t.id === tzId)?.offsetMin ?? 540;
}

export function formatDateInputInTz(tst: number, tzId: string): string {
  const offsetMs = getTzOffsetMin(tzId) * 60 * 1000;
  const d = new Date(tst * 1000 + offsetMs);
  const y = d.getUTCFullYear();
  const m = String(d.getUTCMonth() + 1).padStart(2, '0');
  const day = String(d.getUTCDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

export function formatDateInput(d: Date): string {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

export function shiftDateStr(dateStr: string, deltaDays: number): string {
  const [y, m, d] = dateStr.split('-').map(Number);
  const dt = new Date(Date.UTC(y, m - 1, d + deltaDays));
  return `${dt.getUTCFullYear()}-${String(dt.getUTCMonth() + 1).padStart(2, '0')}-${String(dt.getUTCDate()).padStart(2, '0')}`;
}

export function dateTimeToUnix(
  dateStr: string,
  timeStr: string,
  tzId: string,
  endOfMinute = false
): number {
  const [y, m, d] = dateStr.split('-').map(Number);
  const [hh, mm] = (timeStr || '00:00').split(':').map(Number);
  const sec = endOfMinute ? 59 : 0;
  const utcMs = Date.UTC(y, m - 1, d, hh || 0, mm || 0, sec);
  const offsetMs = getTzOffsetMin(tzId) * 60 * 1000;
  return Math.floor((utcMs - offsetMs) / 1000);
}

const WEEKDAYS = ['일', '월', '화', '수', '목', '금', '토'];

export function formatDayHeader(tst: number, tzId: string): string {
  const offsetMs = getTzOffsetMin(tzId) * 60 * 1000;
  const d = new Date(tst * 1000 + offsetMs);
  const y = d.getUTCFullYear();
  const m = String(d.getUTCMonth() + 1).padStart(2, '0');
  const day = String(d.getUTCDate()).padStart(2, '0');
  const wd = WEEKDAYS[d.getUTCDay()];
  return `${y}-${m}-${day} (${wd})`;
}

export function formatTime(tst: number, tzId = 'Asia/Seoul'): string {
  if (!tst) return '-';
  const offsetMs = getTzOffsetMin(tzId) * 60 * 1000;
  const d = new Date(tst * 1000 + offsetMs);
  return `${String(d.getUTCHours()).padStart(2, '0')}:${String(d.getUTCMinutes()).padStart(2, '0')}:${String(d.getUTCSeconds()).padStart(2, '0')}`;
}

export function formatDateTime(tst: number, tzId = 'Asia/Seoul'): string {
  if (!tst) return '-';
  const offsetMs = getTzOffsetMin(tzId) * 60 * 1000;
  const d = new Date(tst * 1000 + offsetMs);
  const y = d.getUTCFullYear();
  const m = String(d.getUTCMonth() + 1).padStart(2, '0');
  const day = String(d.getUTCDate()).padStart(2, '0');
  const hh = String(d.getUTCHours()).padStart(2, '0');
  const mm = String(d.getUTCMinutes()).padStart(2, '0');
  const ss = String(d.getUTCSeconds()).padStart(2, '0');
  return `${y}-${m}-${day} ${hh}:${mm}:${ss}`;
}

export function formatUTC(tst: number): string {
  if (!tst) return '-';
  return new Date(tst * 1000).toISOString().replace('T', ' ').slice(0, 19) + ' UTC';
}

export function formatDuration(sec: number): string {
  const s = Math.max(0, Math.round(sec));
  if (s < 60) return `${s}초`;
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  const parts: string[] = [];
  if (d > 0) parts.push(`${d}일`);
  if (h > 0) parts.push(`${h}시간`);
  if (m > 0 || parts.length === 0) parts.push(`${m}분`);
  return parts.join(' ');
}

export function formatDistance(meters: number): string {
  if (meters < 1000) return `${Math.round(meters)} m`;
  return `${(meters / 1000).toFixed(2)} km`;
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function formatRelativeAgo(tst: number, nowSec: number): string {
  const diff = Math.max(0, nowSec - tst);
  if (diff < 15) return '방금 전';
  if (diff < 60) return `${diff}초 전`;
  if (diff < 3600) return `${Math.floor(diff / 60)}분 전`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}시간 전`;
  return `${Math.floor(diff / 86400)}일 전`;
}

export function battStatusLabel(bs?: number): string {
  switch (bs) {
    case 2:
      return '충전 중';
    case 3:
      return '완충';
    case 1:
      return '미충전';
    default:
      return '';
  }
}

export function isChargingStatus(bs?: number): boolean {
  return bs === 2 || bs === 3;
}

export function formatBatteryText(batt?: number, bs?: number): string {
  if (batt === undefined) {
    return bs === 2 ? '충전 중' : bs === 3 ? '완충' : '-';
  }
  if (bs === 2) return `${batt}% ⚡충전 중`;
  if (bs === 3) return `${batt}% ⚡완충`;
  return `${batt}%`;
}

export function connLabel(conn?: string): string {
  switch (conn) {
    case 'w':
    case '1':
      return 'Wi-Fi';
    case 'm':
    case '0':
      return '모바일';
    case 'o':
    case '2':
      return '오프라인';
    default:
      return conn || '-';
  }
}
