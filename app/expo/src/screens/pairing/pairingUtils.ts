import { TAILCAT_INSTANCE, type ApprovalScope, type DeviceKind, type DeviceOS, type EngineDevice } from '@/engine/types';

export type DeviceStatusKind = 'connected' | 'paused' | 'connecting' | 'offline' | 'noBinding';

export function deviceCategory(device: EngineDevice | null | undefined): DeviceKind {
  if (!device || device.trust !== 'trusted' || !device.device_info) return 'unknown';
  switch (device.device_info.kind) {
    case 'computer':
    case 'phone':
    case 'tablet':
      return device.device_info.kind;
    default:
      return 'unknown';
  }
}

export function deviceOS(device: EngineDevice | null | undefined): DeviceOS {
  if (!device || device.trust !== 'trusted' || !device.device_info) return 'unknown';
  switch (device.device_info.os) {
    case 'windows':
    case 'macos':
    case 'linux':
    case 'ios':
    case 'android':
      return device.device_info.os;
    default:
      return 'unknown';
  }
}

export function formatDeviceInfoLabel(
  device: EngineDevice | null | undefined,
  pair: (key: string) => string,
): string {
  if (!device || device.trust !== 'trusted') return '';
  const kind = deviceCategory(device);
  const os = deviceOS(device);
  return `${pair(`deviceKind.${kind}`)} · ${pair(`deviceOS.${os}`)}`;
}

export function syncCompatibilityLabel(
  device: EngineDevice | null | undefined,
  pair: (key: string, values?: Record<string, string>) => string,
  showUnknown = false,
): string {
  const compatibility = device?.sync_compatibility;
  if (!compatibility || compatibility.status === 'match') return '';
  if (compatibility.status === 'unknown') {
    return showUnknown ? pair('syncCompatibility.unknown') : '';
  }
  const reminder = pair(`syncCompatibility.${compatibility.status}`);
  if (!compatibility.peer_version_cached || !compatibility.peer_version_observed_ms) {
    return reminder;
  }
  const time = new Date(compatibility.peer_version_observed_ms).toLocaleString();
  return `${reminder} · ${pair('syncCompatibility.lastConfirmed', { time })}`;
}

export function deviceDisplayName(device: EngineDevice | null | undefined): string {
  if (!device) return '';
  return device.name || device.reported_name || device.id.slice(0, 8);
}

/**
 * True when this device requires explicit user fingerprint approval:
 * either the device itself is pending trust, or a trusted device has a new pending binding.
 */
export function needsDeviceApproval(device: EngineDevice): boolean {
  if (device.lan_request_id) return true;
  if (device.trust === 'pending') return true;
  return Boolean(device.bindings?.some((b) => b.state === 'pending'));
}

/**
 * Stable snapshot key representing the exact pending approval state of a device.
 * Changes whenever the device revision or any pending binding revision changes,
 * so dismissing a stale prompt still allows a new pairing attempt to surface automatically.
 */
export function deviceApprovalKey(device: EngineDevice): string {
  const pendingBindings = (device.bindings ?? [])
    .filter((b) => b.state === 'pending')
    .map((b) => `${b.id}@${b.revision}`)
    .sort()
    .join(',');
  return `${device.id}@${device.revision}:${pendingBindings}` + (device.lan_request_id ? `:${device.lan_request_id}` : '');
}

export function hasCrossNetworkRequest(device: EngineDevice | null) {
  return Boolean(device?.bindings?.some((b) => b.instance_id === TAILCAT_INSTANCE && b.state === 'pending'));
}

export interface ApprovalScopeOption {
  scope: ApprovalScope;
  label: string;
  hint: string;
}

export function approvalDefaultScope(device: EngineDevice | null): ApprovalScope | undefined {
  if (!device || device.lan_request_sent || !device.lan_request_id) return undefined;
  return hasCrossNetworkRequest(device) ? 'both' : 'lan';
}

export function approvalScopeOptions(device: EngineDevice | null): readonly ApprovalScopeOption[] | null {
  if (!device || device.lan_request_sent || !device.lan_request_id || !hasCrossNetworkRequest(device)) {
    return null;
  }
  return [
    { scope: 'both', label: 'scopeBoth', hint: 'scopeBothHint' },
    { scope: 'lan', label: 'scopeLanOnly', hint: 'scopeLanOnlyHint' },
    { scope: 'tailcat', label: 'scopeCrossOnly', hint: 'scopeCrossOnlyHint' },
  ];
}

export function approvalScopeSummary(scope: ApprovalScope): { label: string; hint: string } {
  switch (scope) {
    case 'lan':
      return { label: 'scopeLanOnly', hint: 'scopeLanOnlyHint' };
    case 'tailcat':
      return { label: 'scopeCrossOnly', hint: 'scopeCrossOnlyHint' };
    default:
      return { label: 'scopeBoth', hint: 'scopeBothHint' };
  }
}

export function approvalPrimaryAction(device: EngineDevice | null, selectedScope?: ApprovalScope) {
  if (!device || device.lan_request_sent) return null;
  if (!device.lan_request_id) return { scope: undefined, label: 'approve' };
  if (!hasCrossNetworkRequest(device)) return { scope: 'lan' as const, label: 'allowLan' };
  const scope: ApprovalScope = selectedScope ?? 'both';
  const label =
    scope === 'lan' ? 'allowLanOnly' : scope === 'tailcat' ? 'allowTailcat' : 'confirmAndConnect';
  return { scope, label };
}

export function approvalTitle(device: EngineDevice | null) {
  if (device?.lan_request_sent) return 'waitingRemoteTitle';
  return device?.lan_request_id && device.trust === 'trusted' ? 'trustedDevice' : 'approveSheetTitle';
}

export function approvalDescription(device: EngineDevice, pair: (key: string) => string) {
  if (!device.lan_request_id) return pair('incomingSubtitle');
  if (!device.lan_request_sent && hasCrossNetworkRequest(device) && device.trust !== 'trusted') {
    return pair('incomingSubtitle');
  }
  if (!device.lan_request_sent && hasCrossNetworkRequest(device)) return pair('bothRequest');
  const message = pair(device.lan_request_sent ? 'lanWaiting' : 'lanRequest');
  if (device.trust !== 'trusted') return message;
  const authorized = device.bindings?.some(
    b => b.instance_id === TAILCAT_INSTANCE && b.state === 'authorized',
  );
  return authorized ? message + '\n' + pair('tailcatKept') : message;
}

export function isDeviceConnected(device: EngineDevice | null | undefined): boolean {
  if (!device) return false;
  return Boolean(device.bindings?.some((b) => b.connection === 'connected'));
}

export function deviceStatusKind(device: EngineDevice): DeviceStatusKind {
  const binding = device.bindings?.find((b) => b.state === 'authorized') ?? device.bindings?.[0];
  if (!binding) return 'noBinding';
  if (binding.connection === 'connected') {
    return binding.sync_enabled ? 'connected' : 'paused';
  }
  if (binding.connection === 'connecting') return 'connecting';
  return 'offline';
}

export function sortTrustedDevices(devices: readonly EngineDevice[]): EngineDevice[] {
  return [...devices].sort((left, right) => {
    const rank = (d: EngineDevice) => {
      const kind = deviceStatusKind(d);
      if (kind === 'connected') return 0;
      if (kind === 'connecting') return 1;
      if (kind === 'paused') return 2;
      return 3;
    };
    const diff = rank(left) - rank(right);
    if (diff !== 0) return diff;
    return deviceDisplayName(left).localeCompare(deviceDisplayName(right));
  });
}

export function formatFingerprintLines(value: string): string {
  const groups = value.trim().split(/\s+/).filter(Boolean);
  if (groups.length === 8) {
    return `${groups.slice(0, 4).join(' ')}\n${groups.slice(4).join(' ')}`;
  }
  return value;
}

export function formatFingerprintShort(value: string): string {
  const groups = value.trim().split(/\s+/).filter(Boolean);
  if (groups.length >= 4) {
    return `${groups.slice(0, 2).join(' ')} ··· ${groups.slice(-2).join(' ')}`;
  }
  return value;
}

export function formatPairingCodeDisplay(code: string): string {
  const clean = code.replace(/\D/g, '');
  if (clean.length === 6) {
    return `${clean.slice(0, 3)} ${clean.slice(3)}`;
  }
  return code;
}

export function formatCountdown(expiresAtMs: number, nowMs = Date.now()): string {
  const remainMs = Math.max(0, expiresAtMs - nowMs);
  const totalSec = Math.ceil(remainMs / 1000);
  const mins = Math.floor(totalSec / 60);
  const secs = totalSec % 60;
  return `${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
}

export interface NearbyPairingPeer {
  handle: string;
  instance: string;
  label: string;
}

export type NearbyPairingStatus = 'ready' | 'scanning' | 'duplicate' | 'denied' | 'expired';

export function hasDuplicateNearbyLabels(peers: readonly NearbyPairingPeer[]): boolean {
  const seen = new Map<string, string>();
  for (const peer of peers) {
    const prev = seen.get(peer.label);
    if (prev && prev !== peer.instance) {
      return true;
    }
    seen.set(peer.label, peer.instance);
  }
  return false;
}

export function generateTempNumericLabel(): string {
  return String(1000 + Math.floor(Math.random() * 9000));
}

export type PairingInputClassification =
  | { kind: 'code'; normalized: string }
  | { kind: 'ticket'; normalized: string }
  | { kind: 'temp_label'; normalized: string }
  | { kind: 'invalid'; normalized: string };

export function classifyPairingInput(rawInput: string): PairingInputClassification {
  const raw = rawInput.trim();
  const compact = raw.replace(/[\s-]+/g, '');
  if (/^\d{6}$/.test(compact)) {
    return { kind: 'code', normalized: `${compact.slice(0, 3)}-${compact.slice(3)}` };
  }
  if (/^\d{4}$/.test(compact)) {
    return { kind: 'temp_label', normalized: compact };
  }
  if (raw.startsWith('unic-pair:') && raw.length > 'unic-pair:'.length) {
    return { kind: 'ticket', normalized: raw };
  }
  return { kind: 'invalid', normalized: raw };
}
