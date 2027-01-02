export interface DeviceInfo { kind: string; os: string }
export interface Candidate { device_id: string; name: string; introducers: Introducer[] }
interface Introducer { name: string }
interface HistorySettings { excluded_tags?: string[]; max_items: number; retention_days: number; auto_cleanup: boolean }
export interface CacheUsage { stored_bytes: number; reserved_bytes: number }
interface DeviceIdentity { id: string; name: string }
interface Storage { max_bytes: number }
interface Source { name: string }
interface Access { observe: string; apply: string }
interface Capabilities { effective: Access }
export interface Cloud { status: Account; usage: Usage }
interface Account { signed_in: boolean; email: string; state: string }
interface Usage { tier: string; quota_bytes: number; used_bytes: number; max_transfer_bytes: number }
export interface Transfer { state: string; progress?: Progress; peer_id: string }
interface Progress { bytes_received?: number; bytes_sent?: number; total_bytes: number }
export interface Draft { text: string; uri: string; name?: string }
export interface Attachment { uri: string; name: string; temporary?: string; asImage?: boolean; offered?: string }
export interface Paste { text: string; image?: Attachment }
export interface Peer { label: string; handle: string }
export interface Discovery {
  window: string;
  status: string;
  label: string;
  expires_at_ms: number;
  peer_id?: string;
  peers: Peer[];
}
export interface Navigation {
  onboarding?: boolean;
  tab?: string;
  settings_section?: string;
  dismissed_approval_device_ids?: string[];
  incoming_history_id?: string;
}
export interface ReportRow {
  report_id: string;
  created_at_ms: number;
  expires_at_ms: number;
  deleting: boolean;
  can_retry: boolean;
}
export interface ReportState { records: ReportRow[]; index: number; problem: string }
export interface ReportPreview { count: number; size: number; partial: boolean; problem: string }
export interface ReportSession {
  prepare(): Promise<ReportPreview>;
  update(action: string, index: number): Promise<ReportState>;
  close(): Promise<void>;
}
export interface UnicEngineRuntime {
  openReports(active: () => boolean): Promise<ReportSession | null>;
  readonly navigation: Navigation;
  readonly pasteGrantRequired: boolean;
  start(): Promise<void>;
  suspend(): Promise<void>;
  close(): Promise<void>;
  snapshot(force: boolean): Promise<Snapshot | null>;
  history(cursor: string): Promise<History>;
  historyTags(): Promise<string[]>;
  search(query: SearchQuery, cursor: string): Promise<SearchPage>;
  preview(id: string, full: boolean): Promise<Preview>;
  image(id: string): Promise<ResourceStr>;
  files(id: string): Promise<Part[]>;
  folder(id: string): Promise<Folder>;
  updateTags(item: Item, tags: string[]): Promise<Item>;
  openWeb(url: string): Promise<string>;
  shareDiagnostics(active: () => boolean): Promise<string>;
  share(text: string, media: string[], active: () => boolean): Promise<string>;
  copyDraft(text: string, active: () => boolean, granted: boolean): Promise<boolean>;
  rename(peer: Device, name: string): Promise<void>;
  cacheUsage(): Promise<CacheUsage>;
  clearPreviews(): Promise<void>;
  savePhoto(id: string, active: () => boolean): Promise<string>;
  remove(item: Item): Promise<void>;
  submit(text: string, file: Attachment | null, targets: string[]): Promise<Submission>;
  resend(id: string, devices: string[]): Promise<Submission>;
  paste(): Promise<Paste>;
  authorize(): Promise<void>;
  copy(id: string, receipt: string, valid: () => boolean, granted: boolean): Promise<boolean>;
  choose(source: string): Promise<Attachment | null>;
  discard(file: Attachment): Promise<void>;
  exportPart(item: Item, part?: Part): Promise<boolean>;
  settings(value: Settings): Promise<Settings>;
  inviteCode(): Promise<PairCode>;
  inviteQR(): Promise<QRCode>;
  cancelCode(): Promise<void>;
  scan(): Promise<string | null>;
  join(value: string): Promise<string>;
  approve(peer: Device, local: boolean): Promise<void>;
  unpair(peer: Device): Promise<void>;
  sync(link: Binding, enabled: boolean): Promise<void>;
  nearby(action: string, token: string, handle?: string): Promise<Discovery>;
  decide(peer: Device, allow: boolean, both: boolean): Promise<void>;
}

export interface Snapshot {
  self?: DeviceIdentity;
  lifecycle: string;
  runtime: string;
  history_revision: string;
  devices?: Device[];
  operations?: Operation[];
  received?: Receipt[];
  settings: Settings;
  pairing_code: PairState;
  candidates?: Candidate[];
  cloud?: Cloud;
  capabilities?: Capabilities;
}

interface PairState { active: boolean; expires_at_ms: number }

export interface Binding {
  id: string;
  revision: number;
  instance_id: string;
  state: string;
  connection: string;
  sync_enabled: boolean;
  relay_route_ready?: boolean;
}

export interface Device {
  id: string;
  name?: string;
  reported_name?: string;
  fingerprint: string;
  device_info?: DeviceInfo;
  sync_compatibility?: Compatibility;
  trust: string;
  revision: number;
  bindings?: Binding[];
  lan_request_id?: string;
  lan_request_sent?: boolean;
}

interface Compatibility {
  status: string;
  peer_version_cached?: boolean;
  peer_version_observed_ms?: number;
}

export function peerInfo(d: Device): string {
  const info = d.device_info;
  const type = info?.kind === 'phone' ? '手机' : info?.kind === 'tablet' ? '平板' :
    info?.kind === 'computer' ? '电脑' : '设备';
  const names: Record<string, string> = {
    'windows': 'Windows', 'macos': 'macOS', 'linux': 'Linux', 'android': 'Android', 'ios': 'iOS'
  };
  const compatibility = d.sync_compatibility;
  let detail = type + ' · ' + (names[info?.os ?? ''] ?? '未知系统');
  if (!compatibility || compatibility.status === 'unknown') return detail + ' · 同步版本未知';
  if (compatibility.status === 'match') return detail;
  detail += compatibility.status === 'update_peer' ? ' · 请更新对方设备' : ' · 请更新本机';
  if (compatibility.peer_version_cached && compatibility.peer_version_observed_ms) {
    detail += ' · 上次确认 ' + new Date(compatibility.peer_version_observed_ms).toLocaleString();
  }
  return detail;
}

export interface Settings {
  revision: string;
  value: Preferences;
}
export interface Preferences {
  device_name: string;
  sync: Sync;
  history?: HistorySettings;
  storage?: Storage;
}
interface LanSettings { enabled: boolean }
interface RelaySettings { enabled: boolean; max_bytes?: number }
interface TransportPolicy { enabled: boolean; lan_direct: boolean; p2p: boolean }
export interface Sync {
  transport_policy?: TransportPolicy;
  introductions?: boolean;
  lan_direct?: LanSettings;
  relay?: RelaySettings;
  enabled: boolean;
  files: boolean;
  automatic?: boolean;
  on_restore?: boolean;
  cross_network_file_max_bytes?: number;
}
export interface Submission {
  history_id?: string;
  operation_id?: string;
  sync_disposition: string;
}
export interface Operation {
  id: string;
  updated_at_ms?: number;
  kind: string;
  phase: string;
  outcome?: string;
  pairing?: PairResult;
  history_id?: string;
  receive?: Transfer;
  targets?: Transfer[];
}
interface PairResult {
  fingerprint: string;
  awaiting_remote_approval: boolean;
}
export interface Item {
  id: string;
  kind: string;
  revision: string;
  last_seen_at_ms: number;
  total_bytes: number;
  sync_state: string;
  origin: Origin;
  source_application?: Source;
  tags?: string[];
  parts: Part[];
}
interface Origin { kind: string; device_id?: string }
export interface FolderEntry { path: string; directory: boolean; size: number }
export interface Folder { entries: FolderEntry[]; truncated: boolean }
export interface Part { kind?: string; available?: boolean; id: string; mime: string; name?: string; size: number }
export interface Receipt { apply_state?: string; auto_apply?: boolean; receipt_id: string; history_id?: string; content: Content; received_at_ms: number }
interface Content { parts: Part[] }
export interface Preview { text: string; truncated: boolean }
export interface Picture { path: string; part: Part }
export interface SearchSource { kind: string; device_id?: string }
export interface SearchQuery {
  text_terms: string[];
  types: string[];
  tags: string[];
  sources: SearchSource[];
  created_from_ms?: number;
  created_before_ms?: number;
}
export interface SearchPreview { text: string }
export interface SearchHit { item: Item; preview: SearchPreview }
export interface SearchPage { hits: SearchHit[]; next_cursor?: string; history_revision: string }
export interface History { history_revision?: string; items: Item[]; next_cursor?: string }
export interface PairCode { code: string; expires_at_ms: number }
export interface QRCode { qr_png: string; expires_at_ms: number }

export function deviceName(device: Device): string {
  return device.name || device.reported_name || '未命名设备';
}

export function pending(device: Device): Binding[] {
  return (device.bindings ?? []).filter((b: Binding) => b.state === 'pending');
}

export function online(device: Device): boolean {
  return (device.bindings ?? []).some((b: Binding) => b.state === 'authorized' && b.connection === 'connected' && b.sync_enabled);
}

export function peerStatus(peer: Device, sync?: Sync): string {
  if (peer.trust !== 'trusted') return '待核对';
  if (!sync) return '状态未知';
  const policy = sync.transport_policy;
  const lan = policy?.enabled ? policy.lan_direct : sync.lan_direct?.enabled;
  const direct = !policy?.enabled || policy.p2p;
  let status = '无连接';
  for (const link of peer.bindings ?? []) {
    if (link.state !== 'authorized') continue;
    if (!sync.enabled || !link.sync_enabled || !(link.instance_id === 'engine:lan' ? lan : direct)) {
      if (status === '无连接') status = '已暂停';
      continue;
    }
    if (link.connection === 'connected') return '在线';
    if (link.connection === 'connecting') status = '连接中';
    else if (status !== '连接中' && link.connection !== 'disconnected') status = '状态未知';
    else if (status === '无连接' || status === '已暂停') status = '离线';
  }
  return status;
}

export function offersScope(device: Device): boolean {
  const selected = pending(device);
  if (device.lan_request_id) return selected.some((b: Binding) => b.instance_id === 'builtin.tailcat');
  return device.trust === 'pending' && selected.length === 1 && selected[0].instance_id === 'builtin.tailcat';
}

export function reviewScope(peer: Device, local: boolean): string {
  if (offersScope(peer)) return local ? 'lan' : 'both';
  return peer.lan_request_id ? 'lan' : '';
}

export function explain(error: Error): string {
  switch (error?.message) {
    case 'unverified': return '已写入剪贴板，系统未允许核验内容';
    case 'conflict': return '内容已更新，请重新确认';
    case 'limit_exceeded': return '内容超过大小限制';
    case 'not_found': return '内容已失效，请刷新';
    case 'permission_denied': return '未获得授权';
    case 'unsupported': return '暂不支持此格式';
    case 'expired': return '配对码已失效';
    case 'invalid':
    case 'invalid_argument': return '请检查输入的内容';
    case 'unavailable': return '服务暂不可用，请检查网络后重试';
    case 'rate_limited': return '操作频繁，请稍后再试';
    case 'cancelled': return '已取消';
    case 'no_clip': return '剪贴板中没有可用的文字或图片';
    case 'in_use': return '正在处理另一项操作';
    default: return '操作未完成，请重试';
  }
}
