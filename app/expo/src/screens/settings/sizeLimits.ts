export const MIB = 1024 * 1024;
const GIB = 1024 * MIB;

export const STORAGE_LIMIT_OPTIONS = [GIB, 2 * GIB, 4 * GIB, 8 * GIB];
export const CROSS_NETWORK_FILE_LIMIT_OPTIONS = [0, 10 * MIB, 25 * MIB, 50 * MIB, 100 * MIB];
export const DEFAULT_RELAY_MAX_MIB = 25;
export const HARD_RELAY_MAX_MIB = 100;

export function relayLimitMiB(bytes?: number): number {
  if (!bytes || bytes <= 0) return DEFAULT_RELAY_MAX_MIB;
  return Math.min(HARD_RELAY_MAX_MIB, Math.max(1, Math.round(bytes / MIB)));
}

export function withCurrentBytes(presets: number[], current: number): number[] {
  return presets.includes(current) ? presets : [...presets, current].sort((a, b) => a - b);
}

export function formatStorageBytes(bytes: number): string {
  if (bytes === 0) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / 1024 ** index;
  return `${Number(value.toFixed(1))} ${units[index]}`;
}
