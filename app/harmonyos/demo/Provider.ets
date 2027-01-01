import { common } from '@kit.AbilityKit';
import { util } from '@kit.ArkTS';
import { Attachment, Binding, CacheUsage, Candidate, Cloud, Device, Discovery, Folder, FolderEntry, History, Item, Navigation,
  PairCode, Part, Paste, Peer, Preferences, Preview, QRCode, Receipt, SearchHit, SearchPage, SearchQuery, SearchSource, Settings, Snapshot, Submission,
  UnicEngineRuntime, ReportSession, Operation, pending, reviewScope } from './Engine';

export interface Scene { id: string; description: string; category: string }
interface FixtureItem extends Item {
  created_offset_ms: number;
  text?: string;
  files?: Part[];
  folderEntries?: FolderEntry[];
  imageAsset?: string;
  imageUri?: string;
}
// The draft owns its snapshot. Discarding the attachment releases it without
// retaining an entry in the history list or a second URI registry.
interface DemoAttachment extends Attachment { content: FixtureItem }
interface Share { history_id: string }
interface Identity { id: string; name: string }
interface DemoPeer extends Peer { device: Device }
interface DemoNearby { label: string; peers: DemoPeer[] }
interface Seed {
  nearby: DemoNearby;
  self?: Identity;
  stage: string;
  ui?: Navigation;
  settings: Preferences;
  history: FixtureItem[];
  devices: Device[];
  cloud?: Cloud;
  candidates: Candidate[];
  operations: Operation[];
  received: Receipt[];
  capabilities?: SnapshotCapabilities;
  incoming_shares?: Share[];
}
interface SnapshotCapabilities { effective: HostAccess }
interface HostAccess { observe: string; apply: string }

function read<T>(context: common.UIAbilityContext, path: string): T {
  const bytes = context.resourceManager.getRawFileContentSync(path + '.json');
  return JSON.parse(util.TextDecoder.create('utf-8').decodeToString(bytes)) as T;
}

export function catalog(context: common.UIAbilityContext): Scene[] { return read<Scene[]>(context, 'catalog'); }

export let runtime: UnicEngineRuntime;

export function initialize(context: common.UIAbilityContext, id: string): boolean {
  if (!catalog(context).some((s: Scene) => s.id === id)) return false;
  runtime = new DemoRuntime(read<Seed>(context, id));
  return true;
}

// All side effects stay in this instance. A fresh scene never inherits the
// previous scene's history, clipboard, account, grants or approvals.
class DemoRuntime implements UnicEngineRuntime {
  readonly navigation: Navigation;
  readonly pasteGrantRequired = false;
  private state: Snapshot;
  private items: FixtureItem[];
  private dirty: boolean = true;
  private board: Paste = { text: '' };
  private serial: number = 0;

  private nearbySeed: DemoNearby;
  private discovery?: Discovery;

  constructor(seed: Seed) {
    this.nearbySeed = seed.nearby;
    const now = Date.now();
    this.navigation = seed.ui ?? {};
    this.navigation.onboarding = seed.stage === 'onboarding';
    this.navigation.incoming_history_id = seed.incoming_shares?.[0]?.history_id;
    this.items = seed.history.map((h: FixtureItem) => {
      h.last_seen_at_ms = now + h.created_offset_ms;
      h.total_bytes = h.total_bytes ?? h.text?.length ?? 0;
      h.parts = h.parts ?? [];
      if (h.kind === 'file') h.kind = 'files';
      return h;
    });
    this.board.text = this.items.find((h: FixtureItem) => !!h.text)?.text ?? '';
    this.state = {
      self: seed.self, lifecycle: 'running', runtime: 'active', history_revision: '1', devices: seed.devices,
      candidates: seed.candidates, cloud: seed.cloud, capabilities: seed.capabilities,
      operations: seed.operations, received: seed.received,
      settings: { revision: '1', value: seed.settings }, pairing_code: { active: false, expires_at_ms: 0 }
    };
  }

  private change(): void {
    this.state.history_revision = String(Number(this.state.history_revision) + 1);
    this.dirty = true;
  }
  private get(id: string): FixtureItem {
    const found = this.items.find((h: FixtureItem) => h.id === id);
    if (!found) throw new Error('not_found');
    return found;
  }
  private peer(d: Device): Device {
    const item = this.state.devices?.find((p: Device) => p.id === d.id);
    if (!item || item.fingerprint !== d.fingerprint || item.revision !== d.revision) throw new Error('conflict');
    const live = item.bindings ?? [];
    const reviewed = d.bindings ?? [];
    if (item.lan_request_id !== d.lan_request_id || item.trust !== d.trust ||
      live.length !== reviewed.length || !live.every((b: Binding) => reviewed.some((seen: Binding) =>
        b.id === seen.id && b.revision === seen.revision && b.state === seen.state &&
        b.instance_id === seen.instance_id))) throw new Error('conflict');
    return item;
  }
  async start(): Promise<void> { this.state.runtime = 'active'; }
  async suspend(): Promise<void> { this.state.runtime = 'suspended'; }
  async close(): Promise<void> { this.state.lifecycle = 'closed'; }
  async snapshot(force: boolean): Promise<Snapshot | null> {
    if (!force && !this.dirty) return null;
    if (!force) this.dirty = false;
    return JSON.parse(JSON.stringify(this.state)) as Snapshot;
  }
  async history(cursor: string): Promise<History> {
    const matches = this.items.slice().sort((a: FixtureItem, b: FixtureItem) =>
      Number(!!b.tags?.includes('pinned')) - Number(!!a.tags?.includes('pinned')));
    const offset = Number(cursor || '0');
    return { items: matches.slice(offset, offset + 20), next_cursor: matches.length > offset + 20 ? String(offset + 20) : '' };
  }
  async historyTags(): Promise<string[]> {
    const tags = new Set<string>();
    this.items.forEach((item: FixtureItem) => item.tags?.forEach((tag: string) => {
      if (tag !== 'favorite') tags.add(tag);
    }));
    return Array.from(tags).sort();
  }
  async search(query: SearchQuery, cursor: string): Promise<SearchPage> {
    const offset = Number(cursor || '0');
    const terms = query.text_terms.map((term: string) => term.toLowerCase());
    const hits: SearchHit[] = [];
    for (const item of this.items) {
      if (query.created_from_ms && item.last_seen_at_ms < query.created_from_ms) continue;
      if (query.created_before_ms && item.last_seen_at_ms >= query.created_before_ms) continue;
      if (query.types.length && !query.types.includes(item.kind)) continue;
      if (!query.tags.every((tag: string) => item.tags?.includes(tag))) continue;
      if (query.sources.length && !query.sources.some((source: SearchSource) => {
        if (source.kind === 'local') return ['local_system', 'explicit', 'action'].includes(item.origin.kind);
        if (source.kind === 'device') return item.origin.kind === 'remote_device' && item.origin.device_id === source.device_id;
        return source.kind === item.origin.kind;
      })) continue;
      const docs = item.text ? [item.text] : (item.files ?? []).map((part: Part) => part.name ?? '');
      if (!terms.every((term: string) => docs.some((doc: string) => doc.toLowerCase().includes(term)))) continue;
      const body = docs.find((doc: string) => !!terms.length && doc.toLowerCase().includes(terms[0])) ?? docs[0] ?? '';
      const start = terms.length ? Math.max(0, body.toLowerCase().indexOf(terms[0]) - 24) : 0;
      hits.push({ item: item, preview: { text: body.slice(start, start + 512) } });
    }
    return { hits: hits.slice(offset, offset + 50), history_revision: this.state.history_revision,
      next_cursor: hits.length > offset + 50 ? String(offset + 50) : '' };
  }
  async preview(id: string, full: boolean): Promise<Preview> {
    const text = this.get(id).text ?? '';
    return { text: full ? text : text.slice(0, 280), truncated: !full && text.length > 280 };
  }
  async image(id: string): Promise<ResourceStr> {
    const item = this.get(id);
    if (item.imageAsset === 'app_icon') return $r('app.media.unic_mark');
    if (!item.imageUri?.startsWith('data:image/')) throw new Error('unsupported');
    return item.imageUri;
  }
  async files(id: string): Promise<Part[]> { return this.get(id).files ?? []; }
  async folder(id: string): Promise<Folder> {
    const entries = this.get(id).folderEntries ?? [];
    return { entries: entries.slice(0, 200), truncated: entries.length > 200 };
  }
  async updateTags(item: Item, tags: string[]): Promise<Item> {
    const original = this.get(item.id);
    if (original.revision !== item.revision) throw new Error('conflict');
    original.tags = tags.slice();
    original.revision = String(Number(item.revision) + 1);
    this.change();
    return original;
  }
  async openWeb(url: string): Promise<string> { return '演示模式，不打开外部链接'; }
  async share(text: string, media: string[], active: () => boolean): Promise<string> {
    if (!active()) return '';
    return '演示模式，不调用系统分享';
  }
  async openReports(): Promise<ReportSession | null> { return null; }
  async shareDiagnostics(active: () => boolean): Promise<string> {
    return active() ? '演示模式，不生成诊断包或调用系统分享' : '';
  }
  async copyDraft(text: string, active: () => boolean, granted: boolean): Promise<boolean> {
    if (!active()) return false;
    this.board = { text: text };
    return true;
  }
  async rename(peer: Device, name: string): Promise<void> {
    const current = this.peer(peer);
    current.name = name;
    current.revision++;
    this.change();
  }
  async cacheUsage(): Promise<CacheUsage> {
    return { stored_bytes: this.items.reduce((n: number, item: FixtureItem) =>
      n + (item.kind === 'text' ? 0 : item.total_bytes), 0), reserved_bytes: 0 };
  }
  async clearPreviews(): Promise<void> {}
  async savePhoto(id: string, active: () => boolean): Promise<string> { return '演示模式，不写入相册'; }
  async remove(item: Item): Promise<void> {
    this.items = this.items.filter((h: FixtureItem) => h.id !== item.id);
    this.change();
  }
  async submit(text: string, file: Attachment | null, targets: string[]): Promise<Submission> {
    const item: FixtureItem = { id: 'local-' + (++this.serial), kind: file ? 'files' : 'text', text: text,
      revision: '1', origin: { kind: 'explicit' }, parts: [], total_bytes: text.length, last_seen_at_ms: Date.now(),
      created_offset_ms: 0, sync_state: targets.length ? 'sent' : 'not_requested' };
    if (file) {
      const source = (file as DemoAttachment).content;
      item.kind = source.kind;
      item.text = source.text;
      item.files = source.files;
      item.imageAsset = source.imageAsset;
      item.imageUri = source.imageUri;
      item.parts = source.parts;
      item.total_bytes = source.total_bytes;
    }
    this.items.unshift(item);
    this.change();
    return { history_id: item.id, sync_disposition: targets.length ? 'queued' : 'not_requested' };
  }
  async resend(id: string, devices: string[]): Promise<Submission> {
    if (!devices.length) throw new Error('invalid_argument');
    const item = this.get(id);
    item.sync_state = 'sent';
    item.revision = String(Number(item.revision) + 1);
    this.change();
    return { history_id: id, sync_disposition: 'queued' };
  }
  async paste(): Promise<Paste> { return this.board; }
  async authorize(): Promise<void> {
    if (this.state.capabilities) this.state.capabilities.effective.observe = 'available';
    this.dirty = true;
  }
  private attachment(item: FixtureItem): DemoAttachment {
    return { uri: item.id, name: item.files?.[0]?.name ?? item.id, asImage: item.kind === 'image',
      content: JSON.parse(JSON.stringify(item)) as FixtureItem };
  }
  async copy(id: string, receipt: string, valid: () => boolean, granted: boolean): Promise<boolean> {
    if (!valid()) return false;
    const received = receipt ? this.state.received?.find((r: Receipt) => r.receipt_id === receipt) : undefined;
    const item = this.get(received?.history_id ?? id);
    if (received) {
      received.apply_state = 'applied';
      this.dirty = true;
    }
    this.board = { text: item.text ?? '' };
    if (item.kind === 'image') this.board.image = this.attachment(item);
    return true;
  }
  async choose(source: string): Promise<Attachment | null> {
    const photo = source !== 'file';
    const file = this.items.find((i: FixtureItem) => i.kind === (photo ? 'image' : 'files'));
    if (!file) return null;
    return this.attachment(file);
  }
  async discard(file: Attachment): Promise<void> {}
  async exportPart(item: Item, part?: Part): Promise<boolean> { throw new Error('unsupported'); }
  async settings(value: Settings): Promise<Settings> {
    if (value.revision !== this.state.settings.revision) throw new Error('conflict');
    this.state.settings = { value: value.value, revision: String(Number(value.revision) + 1) };
    this.change();
    return this.state.settings;
  }
  async inviteCode(): Promise<PairCode> {
    const expires = Date.now() + 300000;
    this.state.pairing_code = { active: true, expires_at_ms: expires };
    this.change();
    return { code: '123-456', expires_at_ms: expires };
  }
  async inviteQR(): Promise<QRCode> { throw new Error('unsupported'); }
  async cancelCode(): Promise<void> { this.state.pairing_code.active = false; this.change(); }
  async scan(): Promise<string> { throw new Error('unsupported'); }
  async join(value: string): Promise<string> { throw new Error('unsupported'); }
  async approve(device: Device, local: boolean): Promise<void> {
    const item = this.peer(device);
    if (item.lan_request_id || !pending(item).length) throw new Error('conflict');
    const scope = reviewScope(item, local);
    item.trust = 'trusted';
    pending(item).forEach((b: Binding) => {
      b.state = 'authorized';
      b.sync_enabled = scope !== 'lan';
      b.revision++;
    });
    if (scope && !item.bindings?.some((b: Binding) => b.instance_id === 'engine:lan')) {
      item.bindings?.push({ id: 'lan-' + item.id, instance_id: 'engine:lan', revision: 1,
        state: 'authorized', connection: 'connecting', sync_enabled: true });
    }
    item.revision++;
    this.change();
  }
  async unpair(peer: Device): Promise<void> {
    this.peer(peer);
    this.state.devices = this.state.devices?.filter((d: Device) => d.id !== peer.id);
    this.change();
  }
  async sync(link: Binding, enabled: boolean): Promise<void> {
    this.state.devices?.forEach((d: Device) => {
      const binding = d.bindings?.find((b: Binding) => b.id === link.id && b.revision === link.revision);
      if (binding) { binding.sync_enabled = enabled; binding.revision++; }
    });
    this.change();
  }
  async nearby(action: string, token: string, handle?: string): Promise<Discovery> {
    if (action === 'open') {
      if (this.discovery) throw new Error('conflict');
      const peers = this.nearbySeed.peers.map((peer: DemoPeer): Peer => {
        return { label: peer.label, handle: peer.handle };
      });
      this.discovery = { window: 'nearby-' + (++this.serial), label: this.nearbySeed.label,
        status: peers.length ? 'ready' : 'scanning', peers: peers, expires_at_ms: Date.now() + 120000 };
      return this.discovery;
    }
    const current = this.discovery;
    if (!current || token !== current.window) throw new Error('conflict');
    if (action === 'close' || Date.now() >= current.expires_at_ms) {
      this.discovery = undefined;
      if (current.peer_id) {
        this.state.devices = this.state.devices?.filter((d: Device) => d.lan_request_id !== token);
        this.change();
      }
      current.status = action === 'close' ? 'closed' : 'expired';
    } else if (action === 'select') {
      const peer = this.nearbySeed.peers.find((row: DemoPeer) => row.handle === handle);
      if (current.status !== 'ready' || !peer) throw new Error('conflict');
      const device = JSON.parse(JSON.stringify(peer.device)) as Device;
      device.id = 'peer-' + token;
      device.lan_request_id = token;
      this.state.devices = [device].concat(this.state.devices ?? []);
      current.peer_id = device.id;
      current.status = 'review';
      current.peers = [];
      this.change();
    }
    return current;
  }
  async decide(d: Device, allow: boolean, both: boolean): Promise<void> {
    const peer = this.peer(d);
    if (!peer.lan_request_id) throw new Error('conflict');
    if (allow) {
      if (peer.lan_request_sent) throw new Error('conflict');
      peer.bindings = peer.bindings?.filter((b: Binding) => b.state === 'authorized' ||
        b.instance_id === 'engine:lan' || (both && b.instance_id === 'builtin.tailcat'));
      peer.lan_request_sent = true;
    } else if (peer.trust !== 'trusted') return this.unpair(d);
    else {
      peer.lan_request_id = '';
      peer.lan_request_sent = false;
      peer.bindings = peer.bindings?.filter((link: Binding) => link.state === 'authorized' || link.instance_id !== 'engine:lan');
    }
    peer.revision++;
    this.change();
  }
}
