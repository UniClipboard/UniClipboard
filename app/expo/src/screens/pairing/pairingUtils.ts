import type { NearbyPairingPeer } from '@/engine/types';
import { LAN_INSTANCE, TAILCAT_INSTANCE, type DeviceBinding, type ApprovalScope, type DeviceKind, type DeviceOS, type EngineDevice } from '@/engine/types';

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

// Only the user who refused a restore can re-enable automatic invitations.
export function lanRestoreAction(device: EngineDevice) {
  if (device.trust !== 'trusted' || device.lan_request_id) return;
  const paths = device.bindings ?? [];
  if (!paths.some(b => b.instance_id === TAILCAT_INSTANCE && b.state === 'authorized' && b.sync_enabled)) return;
  if (device.lan_rearm_id) return 'rearm';
}

export function bindingName(binding: DeviceBinding, pair: (key: string) => string) {
  if (binding.instance_id === LAN_INSTANCE) return pair('lanPathName');
  if (binding.instance_id === TAILCAT_INSTANCE) return 'Tailcat';
  return binding.instance_id;
}

export function shouldOpenApproval(device: EngineDevice): boolean {
  return !device.lan_request_restore && needsDeviceApproval(device);
}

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
  if (!device || device.lan_request_sent) return undefined;
  if (!device.lan_request_id) {
    const pending = device.bindings?.filter((b) => b.state === 'pending');
    return device.trust === 'pending' && pending?.length === 1 && hasCrossNetworkRequest(device)
      ? 'both' : undefined;
  }
  return hasCrossNetworkRequest(device) ? 'both' : 'lan';
}

export function approvalScopeOptions(device: EngineDevice | null): readonly ApprovalScopeOption[] | null {
  if (approvalDefaultScope(device) !== 'both') {
    return null;
  }
  return [
    { scope: 'both', label: 'scopeBoth', hint: 'scopeBothHint' },
    { scope: 'lan', label: 'scopeLanOnly', hint: 'scopeLanOnlyHint' },
  ];
}

export function approvalScopeSummary(scope: ApprovalScope): { label: string; hint: string } {
  switch (scope) {
    case 'lan':
      return { label: 'scopeLanOnly', hint: 'scopeLanOnlyHint' };
    default:
      return { label: 'scopeBoth', hint: 'scopeBothHint' };
  }
}

export function approvalPrimaryAction(device: EngineDevice | null, selectedScope?: ApprovalScope) {
  if (!device || device.lan_request_sent || (device.lan_request_restore && !device.lan_request_expires_ms)) return null;
  if (!approvalDefaultScope(device)) return { scope: undefined, label: 'approve' };
  if (!hasCrossNetworkRequest(device)) return { scope: 'lan' as const, label: 'allowLan' };
  const scope: ApprovalScope = selectedScope ?? 'both';
  const label =
    scope === 'lan' ? 'allowLanOnly' : 'confirmAndConnect';
  return { scope, label };
}

export function approvalTitle(device: EngineDevice | null) {
  if (device?.lan_request_sent) return 'waitingRemoteTitle';
  return device?.lan_request_id && device.trust === 'trusted' ? 'trustedDevice' : 'approveSheetTitle';
}

export function approvalDescription(device: EngineDevice, pair: (key: string) => string) {
  if (!device.lan_request_id) return pair('incomingSubtitle');
  if (device.lan_request_restore && !device.lan_request_expires_ms) return pair('restoreWaiting');
  if (device.lan_request_automatic && !device.lan_request_sent) {
    return pair('lanRequest') + '\n' + pair(device.lan_request_restore ? 'renewLANHint' : 'autoLanReview');
  }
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

// Use the same priority for choosing a device's status and sorting the list.
const statusRank = { connected: 0, connecting: 1, paused: 2, offline: 3, noBinding: 4 };

export function deviceStatusKind(device: EngineDevice): DeviceStatusKind {
  let status: DeviceStatusKind = 'noBinding';
  for (const binding of device.bindings ?? []) {
    if (binding.state !== 'authorized') continue;
    if (binding.connection === 'connected' && binding.sync_enabled) return 'connected';
    const kind = binding.connection === 'connecting'
      ? 'connecting'
      : binding.connection === 'connected' ? 'paused' : 'offline';
    if (statusRank[kind] < statusRank[status]) status = kind;
  }
  return status;
}

export function trustedDeviceRows(devices: readonly EngineDevice[]) {
  return devices
    .filter((device) => device.trust === 'trusted')
    .map((device) => ({ device, kind: deviceStatusKind(device) }))
    .sort((left, right) =>
      statusRank[left.kind] - statusRank[right.kind] ||
      deviceDisplayName(left.device).localeCompare(deviceDisplayName(right.device)),
    );
}

export function deviceOverview(
  rows: ReturnType<typeof trustedDeviceRows>,
  pendingCount: number,
  pair: (key: string, values?: { count: number }) => string,
) {
  if (pendingCount > 0) {
    return {
      title: pair('overviewPendingTitle'),
      body: pair('overviewPendingBody', { count: pendingCount }),
      healthy: false,
    };
  }
  if (!rows.length) {
    return { title: pair('overviewEmptyTitle'), body: pair('overviewEmptyBody'), healthy: false };
  }

  const counts = { connected: 0, connecting: 0, paused: 0, offline: 0, noBinding: 0 };
  for (const { kind } of rows) counts[kind]++;
  const healthy = counts.connected > 0;
  const title = healthy
    ? 'overviewReadyTitle'
    : counts.offline === rows.length ? 'overviewOfflineTitle' : 'trusted';
  const body = [
    counts.connected && pair('overviewOnline', { count: counts.connected }),
    counts.connecting && pair('overviewConnecting', { count: counts.connecting }),
    counts.paused && pair('overviewPaused', { count: counts.paused }),
    counts.offline && pair('overviewOffline', { count: counts.offline }),
    counts.noBinding && pair('overviewNoBinding', { count: counts.noBinding }),
  ].filter(Boolean).join(' · ');
  return { title: pair(title), body, healthy };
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

export type { NearbyPairingPeer, NearbyPairingStatus } from '@/engine/types';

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
