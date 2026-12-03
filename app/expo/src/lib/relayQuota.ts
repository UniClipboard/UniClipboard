import type { CloudRelayUsageSnapshot, CloudStatusSnapshot } from '@/engine/types';

export type RelayQuotaLevel = 'ok' | 'warn' | 'err';

export interface RelayQuotaMetrics {
  pct: number;
  pctLabel: string;
  usedBytes: number;
  quotaBytes: number;
  remainingBytes: number;
  level: RelayQuotaLevel;
}

export function formatRelayBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const idx = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / Math.pow(1024, idx);
  const formatted =
    val >= 100 || Number.isInteger(val) ? String(Math.round(val)) : String(parseFloat(val.toFixed(2)));
  return `${formatted} ${units[idx]}`;
}

export function computeRelayQuotaMetrics(usage: CloudRelayUsageSnapshot): RelayQuotaMetrics {
  const quotaBytes = Math.max(0, usage.quota_bytes || 0);
  const usedBytes = Math.max(0, usage.used_bytes || 0);
  const remainingBytes = Math.max(
    0,
    usage.remaining_bytes !== undefined ? usage.remaining_bytes : quotaBytes - usedBytes,
  );
  const pct = quotaBytes > 0 ? Math.min(100, (usedBytes / quotaBytes) * 100) : 0;
  const level: RelayQuotaLevel =
    quotaBytes > 0 && (pct >= 100 || remainingBytes === 0)
      ? 'err'
      : quotaBytes > 0 && pct >= 80
        ? 'warn'
        : 'ok';
  const pctLabel =
    pct > 0 && pct < 1
      ? '<1%'
      : `${Number.isInteger(pct) ? pct : parseFloat(pct.toFixed(1))}%`;
  return { pct, pctLabel, usedBytes, quotaBytes, remainingBytes, level };
}

export function formatRelayResetTime(periodEnd?: string, language?: string): string {
  const raw = periodEnd?.trim();
  if (!raw) return '—';
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return raw;
  const hh = String(date.getHours()).padStart(2, '0');
  const mm = String(date.getMinutes()).padStart(2, '0');
  if (!language || language.toLowerCase().startsWith('zh')) {
    return `${date.getMonth() + 1} 月 ${date.getDate()} 日 ${hh}:${mm}`;
  }
  try {
    return new Intl.DateTimeFormat(language, {
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    }).format(date);
  } catch {
    return `${date.getMonth() + 1}/${date.getDate()} ${hh}:${mm}`;
  }
}

export function cloudUsageManageUrl(status: CloudStatusSnapshot | null): string {
  const base = status?.cloud_url?.trim().replace(/\/+$/, '') || 'https://cloud.uniclipboard.app';
  return `${base}/account/usage`;
}
