import { Attachment, Binding, Device, deviceName, Draft, explain, Item, Operation,
  reviewScope, Part, peerInfo, peerStatus, pending, Receipt, Preferences, Settings, Transfer, Snapshot } from '../Engine';
import { floatingBarMinimized } from '../shared/floatingBarScroll';
import { runtime } from '../Provider';
import { activeTransfers, retryable, HistoryCard, HistoryFeed, HistoryRow, HistoryPreviews, TransferList, KindIcon, titleOf } from '../Cards';
import { card, line, fade, softEdge, dockSurface, Arrow, Avatar, bg, blue, bytes, Dismiss, DividerRow, Glyph, green, ink, peerColor,
  PageBackground, Primary, red, soft, subtle, Tile } from '../Components';
import { DevicesPage, FingerprintReview, PeerPanel } from '../Devices';
import { applyAppearance, Introduction, PreferencesPage } from '../Preferences';
import { SupportReports } from '../SupportReports';
import { HistorySearch } from '../HistorySearch';
import { RecordView } from '../RecordView';
import { HistoryDock, tabs } from '../HistoryDock';
import { Nearby } from '../Nearby';

// Select the approval height once per presentation, before the local vote.
const fingerprintHeight = 560;
const trustedHeight = 352;
const sections: Record<string, string> = {
  'storage': '存储与缓存', 'account': '云账号', 'clipboard': '剪贴板访问权限', 'privacy': '隐私',
  'sync': '同步', 'network': '高级网络', 'actions': '快捷操作', 'share': '系统分享',
  'diagnostics': '诊断信息', 'desktop': '在电脑使用', 'history': '历史记录', 'about': '关于', 'name': '本机名称'
};

PersistentStorage.persistProp('historyLayout', 'grid');
PersistentStorage.persistProp('quickActions', '{}');
PersistentStorage.persistProp('appTheme', 0);

@Entry
@Component
struct Index {
  @StorageProp('foreground') @Watch('handleVisibility') foreground: boolean = false;
  @StorageLink('incoming') incoming: Draft = { text: '', uri: '' };
  @StorageLink('shareError') shareError: boolean = false;
  @StorageLink('nearbyOpen') nearby: boolean = false;
  @State tab: number = 0;
  @State section: string = '';
  private sections: string[] = [];
  @State closing: boolean = false;
  @State viewport: number = 640;
  @State wide: boolean = false;
  @State sourcePanel: string = '';
  @State onboarding: boolean = false;
  @State introStep: number = 0;
  @State transfers: Transfer[] = [];
  @State sheet: string = '';
  @State snapshot: Snapshot | null = null;
  @StorageLink('historyLayout') layout: string = 'grid';
  @Provide('historySelecting') selecting: boolean = false;
  @Provide('historyChecked') checked: string[] = [];
  @State minimized: boolean = false;
  @State quickOpen: boolean = false;
  private scroller: ListScroller = new ListScroller();
  private lastY: number = 0;
  private otherOffsets: number[] = [0, 0];
  private firstVisible: number = 0;
  private history: HistoryFeed = new HistoryFeed();
  @State historyCount: number = 0;
  @State error: string = '';
  @State busy: boolean = false;
  private results: HistoryFeed = new HistoryFeed();
  private resultScroller: ListScroller = new ListScroller();
  @State searching: boolean = false;
  @State cursor: string = '';
  @State draft: string = '';
  @State excerpt: string = '';
  @State attachment: Attachment | null = null;
  @State code: string = '';
  @State localCode: string = '';
  @State qr: string = '';
  @State expires: number = 0;
  @State nickname: string = '';
  @State granted: boolean = false;
  @State operation: string = '';
  @State pairMethod: string = '';
  @State nearbyTitle: string = '';
  @State selected: Item | null = null;
  @State selectedText: string = '';
  @State selectedImage: ResourceStr = '';
  @State selectedParts: Part[] = [];
  @State peer: Device | null = null;
  @State reviewHeight: number = fingerprintHeight;
  // A code approval is already committed locally. Keep its reviewed identity
  // visible until the authorized connection appears or the user closes it.
  @State waitingForPeer: boolean = false;
  @State reviewSerial: number = 0;
  @State multiple: boolean = false;
  @State selection: string[] = [];
  @State viewing: Item | null = null;
  @State previewing: boolean = false;
  @State grantOnOpen: boolean = false;
  @State recordBack: number = 0;
  private ignored: string[] = [];
  private timer: number = -1;
  private query: number = 0;
  private generation: number = 0;
  private loaded: string = '';
  private previews: HistoryPreviews = new HistoryPreviews();
  @State loadingMore: boolean = false;
  @State pulling: boolean = false;
  private readingHistory: boolean = false;
  @State retryFor: Operation | null = null;
  @State retryPeer: Device | null = null;
  @State detailLoading: boolean = false;
  @State detailFailed: boolean = false;
  private visible: boolean = false;
  private refreshing: boolean = false;
  private disposed: boolean = false;
  private detailVersion: number = 0;
  private draftVersion: number = 0;
  private syncAfterPaste: boolean = false;
  private session = runtime;

  aboutToAppear(): void {
    const theme = AppStorage.get<number>('appTheme') ?? 0;
    if (theme !== 0) applyAppearance(this.getUIContext(), theme);
  }

  onPageShow(): void {
    this.visible = true;
    this.handleVisibility();
  }
  onPageHide(): void {
    this.visible = false;
    this.handleVisibility();
  }
  aboutToDisappear(): void {
    this.disposed = true;
    this.previews.clear();
    this.visible = false;
    this.generation++;
    this.cancelHistoryRead();
    clearInterval(this.timer);
    this.clearFile();
  }
  private handleVisibility(): void {
    if (!this.visible && this.sheet === 'reports') this.dismiss();
    clearInterval(this.timer);
    this.generation++;
    this.cancelHistoryRead();
    this.retireInvitation();
    if (!this.foreground) {
      this.previews.clear();
      this.quickOpen = false;
    }
    this.granted = !this.session.pasteGrantRequired;
    this.nearby = false;
    // Only an explicit dismissal or a fresh snapshot can end this review.
    if (!this.foreground && this.sheet !== 'compose' && this.sheet !== 'review') this.dismiss();
    if (this.active(this.generation)) this.connect();
  }
  private active(version: number): boolean {
    return !this.disposed && this.visible && this.foreground && this.generation === version;
  }
  private async connect(): Promise<void> {
    const version = this.generation;
    try {
      await this.session.start();
      if (!this.active(version)) return;
      const first = !this.snapshot;
      const nav = this.session.navigation;
      if (first) {
        this.onboarding = nav.onboarding ?? false;
        this.tab = nav.tab === 'Devices' ? 1 : nav.tab === 'Preferences' ? 2 : 0;
        this.section = nav.settings_section ?? '';
        this.ignored = nav.dismissed_approval_device_ids ?? [];
      }
      await this.refresh(true);
      if (!this.active(version)) return;
      if (first && nav.incoming_history_id) {
        const item = this.history.find(nav.incoming_history_id);
        if (item) {
          if (this.active(version)) this.sendRecord(item);
        }
      }
      if (this.active(version)) this.timer = setInterval(() => { this.refresh(false); }, 1000);
    } catch (e) {
      if (this.active(version)) this.error = explain(e as Error);
    }
  }
  private async refresh(force: boolean): Promise<void> {
    if (this.refreshing && !force) return;
    const version = this.generation;
    this.refreshing = true;
    try {
      if (this.expires && this.expires <= Date.now()) this.retireInvitation();
      // Retry an invalidated feed after its error is dismissed, even when
      // no Engine event was published. Do not spin on a persistent error.
      const state = await this.session.snapshot(force || (!this.loaded && !this.error));
      if (!state || !this.active(version)) return;
      this.snapshot = state;
      this.transfers = activeTransfers(state.operations ?? []);
      if (!state.pairing_code.active) this.localCode = '';
      if (!this.nickname) this.nickname = state.settings.value.device_name;
      if (!this.closing && (this.sheet === 'review' || this.sheet === 'peer')) {
        const previous = this.peer;
        const current = state.devices?.find((d: Device) => d.id === previous?.id);
        // A LAN vote may revise the peer or remove an unselected proposal.
        // Keep this presentation only for the same authenticated request.
        const sameVote = current?.lan_request_sent && !!current.lan_request_id &&
          current.lan_request_id === previous?.lan_request_id;
        const unchanged = this.peerKey(current ?? null) === this.peerKey(previous) &&
          current?.lan_request_sent === previous?.lan_request_sent && current?.trust === previous?.trust;
        // The decision may have committed while the page was in the background.
        // Use the live grants and keep the fingerprint and scope the user reviewed.
        if (this.sheet === 'review' && previous && !previous.lan_request_id &&
          current && this.stillWaiting(previous, current)) {
          this.waitingForPeer = true;
        } else if (this.waitingForPeer) {
          this.dismiss();
        } else if (current && previous && current.fingerprint === previous.fingerprint &&
          (this.sheet === 'peer' || sameVote || unchanged)) {
          // Retain the height, but retire callbacks captured by an older confirmation.
          if (!unchanged) this.detailVersion++;
          this.peer = current;
        } else this.dismiss();
      }
      this.presentPending();
      if (this.loaded !== state.history_revision || !this.loaded) {
        await this.loadHistory(false);
      }
    } catch (e) {
      if (this.active(version)) this.error = explain(e as Error);
    } finally { this.refreshing = false; }
  }

  private presentPending(): void {
    if (this.busy || this.closing || this.quickOpen || this.searching || this.viewing || (this.sheet && this.sheet !== 'pair') || this.onboarding || this.nearby ||
      !this.active(this.generation)) return;
    const next = this.peers().find((d: Device) => (d.lan_request_id || pending(d).length > 0) &&
      !this.ignored.includes(d.id) && !this.ignored.includes(this.peerKey(d)));
    if (next) this.showPeer(next, true);
  }

  private stillWaiting(reviewed: Device, current: Device): boolean {
    if (current.fingerprint !== reviewed.fingerprint || current.trust !== 'trusted' ||
      current.lan_request_id || pending(current).length) return false;
    // Ignore unrelated, pre-existing links when approving an additional path.
    const selected = pending(reviewed);
    const paths = (current.bindings ?? []).filter((p: Binding) => p.state === 'authorized');
    if (!selected.length || !selected.every((b: Binding) => paths.some((p: Binding) => p.id === b.id))) return false;
    return !paths.some((p: Binding) => p.connection === 'connected' &&
      (selected.some((b: Binding) => b.id === p.id) ||
        (reviewed.trust === 'pending' && p.instance_id === 'engine:lan')));
  }

  private peerKey(d: Device | null): string {
    if (!d) return '';
    return [d.id, d.revision, d.lan_request_id ?? '', ...(d.bindings ?? []).map((b: Binding) => b.id + b.revision)].join('/');
  }

  private cancelHistoryRead(): void {
    this.query++;
    this.readingHistory = false;
    this.loadingMore = false;
  }

  private async loadHistory(append: boolean): Promise<void> {
    if (append && (!this.cursor || this.readingHistory || this.loaded !== this.snapshot?.history_revision)) return;
    this.readingHistory = true;
    const query = ++this.query;
    const revision = this.snapshot?.history_revision ?? '';
    const retain = append ? 0 : this.historyCount;
    this.loadingMore = append;
    try {
      const records: Item[] = [];
      let cursor = append ? this.cursor : '';
      do {
        const page = await this.session.history(cursor);
        if (query !== this.query) return;
        records.push(...(page.items ?? []));
        const next = page.next_cursor ?? '';
        if (!next || next === cursor || !page.items?.length) { cursor = ''; break; }
        cursor = next;
      } while (records.length < retain);
      this.history.update(records, append);
      this.historyCount = this.history.totalCount();
      if (this.selecting && !this.searching) this.checked = this.checked.filter((id: string) => !!this.history.find(id));
      this.cursor = cursor;
      this.loaded = revision;
    } catch (e) {
      if (query === this.query) {
        if (!append) this.loaded = '';
        this.error = explain(e as Error);
      }
    } finally {
      if (query === this.query) {
        this.readingHistory = false;
        this.loadingMore = false;
      }
    }
  }

  private async run(action: () => Promise<string>): Promise<void> {
    if (this.busy) return;
    this.error = '';
    this.busy = true;
    const version = this.generation;
    try {
      const text = await action();
      if (this.active(version) && text) this.getUIContext().getPromptAction().showToast({ message: text });
    } catch (e) {
      if (this.active(version)) this.error = explain(e as Error);
    } finally {
      this.busy = false;
      if (this.active(version)) {
        this.presentPending();
        this.refresh(false);
      }
    }
  }

  private confirm(title: string, note: string, button: string, action: () => Promise<string>): void {
    const version = this.generation;
    const detail = this.detailVersion;
    this.getUIContext().showAlertDialog({
      title: title, message: note,
      primaryButton: { value: '取消', action: () => {} },
      secondaryButton: { value: button, action: () => {
        if (this.active(version) && detail === this.detailVersion) this.run(action);
      } }
    });
  }

  private retireInvitation(): void {
    if (this.localCode || this.qr) this.session.cancelCode().catch(() => {});
    this.localCode = '';
    this.qr = '';
    this.expires = 0;
  }
  private openSend(): void {
    this.sourcePanel = this.sheet;
    this.sheet = 'send';
  }

  private backInSheet(): boolean {
    if (this.sheet === 'pair' && this.pairMethod) {
      this.retireInvitation();
      this.operation = '';
      this.error = '';
      this.pairMethod = '';
      this.nearby = true;
      return true;
    }
    if (this.sheet === 'retry') {
      this.clearSelection();
      this.sheet = 'transfers';
      this.detailVersion++;
      return true;
    }
    if (this.sheet !== 'send' || !this.sourcePanel) return false;
    this.sheet = this.sourcePanel;
    this.sourcePanel = '';
    this.selection = [];
    this.multiple = false;
    this.error = '';
    return true;
  }

  private dismiss(): void {
    if (!this.sheet || this.closing) return;
    this.closing = true;
    this.detailVersion++;
    if (this.sheet === 'review' && this.peer) this.ignored.push(this.peerKey(this.peer));
    if (this.localCode || this.qr) this.session.cancelCode().catch(() => {});
  }

  // Retain the exiting content until ArkUI has finished the drag or transition.
  private sheetClosed(): void {
    if (!this.closing || this.disposed) return;
    this.localCode = '';
    this.qr = '';
    this.expires = 0;
    this.syncAfterPaste = false;
    this.excerpt = '';
    this.sourcePanel = '';
    const wasNearby = this.nearby;
    this.nearby = false;
    this.pairMethod = '';
    this.operation = '';
    this.sheet = '';
    this.waitingForPeer = false;
    this.peer = null;
    this.clearSelection();
    this.multiple = false;
    this.selection = [];
    this.code = '';
    this.error = '';
    this.closing = false;
    // Do not redisplay a nearby request from the snapshot preceding window closure.
    if (wasNearby) this.refresh(true);
    else this.presentPending();
  }
  private clearSelection(): void {
    this.retryFor = null;
    this.retryPeer = null;
    this.selected = null;
    this.detailFailed = false;
    this.detailLoading = false;
    this.selectedText = '';
    this.selectedImage = '';
    this.selectedParts = [];
  }
  private clearFile(): void {
    this.draftVersion++;
    if (this.attachment) this.session.discard(this.attachment);
    this.attachment = null;
  }
  private async save(ids: string[]): Promise<string> {
    if (this.selected && !ids.length) throw new Error('invalid_argument');
    const version = this.generation;
    const draftVersion = this.draftVersion;
    const selected = this.selected;
    const excerpt = this.excerpt;
    const result = selected ? await this.session.resend(selected.id, ids) :
      await this.session.submit(excerpt || this.draft, excerpt ? null : this.attachment, ids);
    if (!this.disposed && !selected && !excerpt && result.history_id && draftVersion === this.draftVersion) {
      if (!this.attachment) this.draft = '';
      this.clearFile();
    }
    if (!this.active(version)) return '';
    this.dismiss();
    if (result.sync_disposition === 'queued') return '';
    if (ids.length) return result.history_id ? '记录已保留，未能发送' : '未能发送';
    return result.history_id ? '已保存到本机' : '未能保存';
  }
  private copy(id: string, receipt: string = ''): void {
    const version = this.generation;
    this.run(async () => {
      const verified = await this.session.copy(id, receipt, () => this.active(version), this.granted);
      return verified ? '已复制' : '已写入剪贴板，未回读';
    });
  }
  private paste(): void {
    const version = this.generation;
    this.run(async () => {
      await this.session.authorize();
      if (!this.active(version)) return '';
      this.granted = true;
      const item = await this.session.paste();
      if (!this.active(version)) {
        if (item.image) await this.session.discard(item.image);
        return '';
      }
      if (item.image) {
        this.clearFile();
        this.attachment = item.image;
      } else this.draft += item.text;
      if (this.syncAfterPaste && (this.attachment || this.draft)) {
        this.syncAfterPaste = false;
        this.openSend();
      }
      return '';
    });
  }
  private async pick(source: string): Promise<string> {
    const version = this.draftVersion;
    const value = await this.session.choose(source);
    if (!value || this.disposed || this.sheet !== 'compose' || version !== this.draftVersion) return '';
    this.clearFile();
    this.attachment = value;
    return '';
  }
  private showRecord(item: Item, preview: boolean, grant: boolean = false): void {
    if (this.viewing || this.closing || this.sheet || this.busy || this.quickOpen) return;
    this.previewing = preview;
    this.grantOnOpen = grant;
    this.viewing = item;
  }

  private closeRecord(next: string, item: Item): void {
    if (this.viewing?.id !== item.id) return;
    this.viewing = null;
    if (next === 'select' && this.activeFeed().find(item.id)) {
      this.selecting = true;
      this.checked = [item.id];
    } else if (next === 'send') this.sendRecord(item);
    this.presentPending();
  }

  private sendRecord(item: Item): void {
    if (this.closing || this.busy || this.sheet) return;
    this.selected = item;
    this.sheet = 'send';
    this.readDetail(item);
  }

  private async readDetail(item: Item): Promise<void> {
    const version = ++this.detailVersion;
    this.detailFailed = false;
    this.detailLoading = true;
    try {
      const data = await this.previews.read(item, this.sheet === 'retry');
      if (this.disposed || version !== this.detailVersion || this.selected?.id !== item.id) return;
      this.selectedText = data.text;
      this.selectedImage = data.thumbnail;
      this.selectedParts = data.files;
    } catch {
      if (version === this.detailVersion && !this.disposed) this.detailFailed = true;
    } finally {
      if (version === this.detailVersion && !this.disposed) this.detailLoading = false;
    }
  }

  private showPeer(d: Device, review: boolean): void {
    this.retireInvitation();
    this.detailVersion++;
    this.peer = d;
    if (review) {
      // Replace the gesture target on a new request, but retain it during a vote.
      this.reviewSerial++;
      this.reviewHeight = d.trust === 'trusted' && d.lan_request_id ? trustedHeight : fingerprintHeight;
    }
    this.sheet = review ? 'review' : 'peer';
  }
  private currentReview(serial: number, reviewed: Device): boolean {
    const current = this.peer;
    return serial === this.reviewSerial && this.active(this.generation) &&
      !this.closing && this.sheet === 'review' && !!current && !this.busy && !this.waitingForPeer &&
      reviewed.trust === current.trust && reviewed.lan_request_sent === current.lan_request_sent &&
      reviewed.fingerprint === current.fingerprint && this.peerKey(reviewed) === this.peerKey(current);
  }
  private accept(serial: number, reviewed: Device, local: boolean): void {
    if (!this.currentReview(serial, reviewed) || reviewed.lan_request_sent || !reviewed.fingerprint) return;
    const detail = this.detailVersion;
    const version = this.generation;
    this.run(async () => {
      if (reviewed.lan_request_id) {
        await this.session.decide(reviewed, true, reviewScope(reviewed, local) === 'both');
      } else {
        await this.session.approve(reviewed, local);
      }
      if (detail !== this.detailVersion || !this.active(version)) return '';
      await this.refresh(true);
      return '';
    });
  }
  private reject(serial: number, reviewed: Device): void {
    if (!this.currentReview(serial, reviewed) || (!reviewed.lan_request_id && reviewed.trust !== 'pending')) return;
    const detail = this.detailVersion;
    const version = this.generation;
    this.run(async () => {
      if (reviewed.lan_request_id) await this.session.decide(reviewed, false, false);
      else await this.session.unpair(reviewed);
      if (detail !== this.detailVersion || !this.active(version)) return '';
      this.dismiss();
      if (!reviewed.lan_request_id) return '已拒绝该配对请求';
      return reviewed.lan_request_sent ? '已取消授权请求' : '已拒绝授权请求';
    });
  }
  private async changeSettings(modify?: (value: Preferences) => void): Promise<string> {
    if (!this.snapshot) return '';
    const version = this.generation;
    const settings: Settings = JSON.parse(JSON.stringify(this.snapshot.settings)) as Settings;
    if (!modify) {
      if (!this.nickname.trim()) throw new Error('invalid_argument');
      settings.value.device_name = this.nickname.trim();
    } else modify(settings.value);
    try {
      const saved = await this.session.settings(settings);
      if (!modify && this.active(version)) {
        this.nickname = saved.value.device_name;
        this.dismiss();
      }
      return '设置已保存';
    } finally {
      if (this.active(version)) await this.refresh(true);
    }
  }
  private async join(scan: boolean): Promise<string> {
    const version = this.generation;
    const value = scan ? await this.session.scan() : this.code.trim();
    if (value === null || !this.active(version) || this.tab !== 1) return '';
    const joined = await this.session.join(value);
    if (this.active(version)) { this.operation = joined; this.code = ''; this.sheet = 'pair'; }
    return '';
  }
  private async invite(qr: boolean): Promise<string> {
    const version = this.generation;
    if (qr) {
      const value = await this.session.inviteQR();
      this.qr = 'data:image/png;base64,' + value.qr_png;
      this.expires = value.expires_at_ms;
    } else {
      const value = await this.session.inviteCode();
      this.localCode = value.code;
      this.expires = value.expires_at_ms;
    }
    if (!this.active(version) || this.closing || this.sheet !== 'pair') this.retireInvitation();
    return '';
  }
  private peers(): Device[] { return this.snapshot?.devices ?? []; }
  private trusted(): Device[] { return this.peers().filter((d: Device) => d.trust === 'trusted'); }
  private eligible(d: Device): boolean {
    return !!this.snapshot?.settings.value.sync.enabled && d.trust === 'trusted' &&
      (d.bindings ?? []).some((b: Binding) => b.state === 'authorized' && b.sync_enabled);
  }
  private destinations(): Device[] {
    return this.trusted().filter((d: Device) => this.eligible(d));
  }
  private canSend(ids: string[]): boolean {
    return ids.length > 0 && ids.every((id: string) =>
      this.peers().some((d: Device) => d.id === id && this.eligible(d)));
  }
  private sendTo(ids: string[]): void {
    if (!this.canSend(ids)) {
      this.error = '设备状态已变化，请重新选择';
      return;
    }
    this.run(() => this.save(ids));
  }
  private receipts(): Receipt[] {
    return (this.snapshot?.received ?? []).filter((r: Receipt) =>
      !r.history_id && r.content.parts.some((p: Part) => p.mime === 'text/plain'));
  }
  private add(): void {
    if (this.busy || this.closing) return;
    this.nearby = this.tab === 1;
    this.sheet = this.tab === 1 ? 'pair' : 'compose';
  }
  private switchTab(tab: number): void {
    if (this.busy) return;
    this.dismiss();
    this.nearby = false;
    this.sections = [];
    this.section = '';
    this.quickOpen = false;
    this.minimized = false;
    if (tab !== 0) {
      this.viewing = null;
      this.exitSelection();
    }
    this.tab = tab;
    if (this.searching) this.closeSearch();
  }
  private activeFeed(): HistoryFeed {
    return this.searching ? this.results : this.history;
  }

  private openSearch(): void {
    if (this.busy || this.closing || this.sheet || this.viewing || this.searching) return;
    this.searching = true;
  }

  private closeSearch(): void {
    this.searching = false;
    this.results = new HistoryFeed();
    this.presentPending();
  }

  private clearPreviews(): void {
    this.run(async () => {
      await this.session.clearPreviews();
      // Preview files have no effect on record ordering or cursor validity.
      this.previews.clear();
      return '已清除预览缓存';
    });
  }

  private move(section: string): void {
    if (section === 'home' || section === 'devices') {
      this.switchTab(section === 'home' ? 0 : 1);
      return;
    }
    if (section === 'reports') {
      if (!this.busy && !this.sheet && !this.closing) this.sheet = 'reports';
      return;
    }
    if (section === 'name') {
      this.nickname = this.snapshot?.settings.value.device_name ?? '';
      this.sheet = 'name';
      return;
    }
    // The root keeps its scroll position. Keep its collapsed dock as well
    // so returning from a nested route does not cover the next row.
    this.sections.push(this.section);
    this.getUIContext().animateTo({ duration: 200, curve: Curve.EaseOut }, () => { this.section = section; });
  }
  private shareDiagnostics(): void {
    const version = this.generation;
    const active = (): boolean => this.active(version) && this.tab === 2 && this.section === 'diagnostics' && !this.sheet;
    if (active()) this.run(() => this.session.shareDiagnostics(active));
  }

  private backSection(): void {
    if (this.busy && this.section === 'diagnostics') return;
    const parent = this.sections.pop() ?? '';
    this.getUIContext().animateTo({ duration: 180, curve: Curve.EaseOut }, () => { this.section = parent; });
  }
  onBackPress(): boolean {
    if (this.busy || this.closing) return true;
    if (this.quickOpen) this.quickOpen = false;
    else if (this.sheet) { if (!this.backInSheet()) this.dismiss(); }
    else if (this.viewing) this.recordBack++;
    else if (this.onboarding) {
      if (this.introStep > 0) this.introStep--;
      else this.onboarding = false;
    }
    else if (this.selecting) this.exitSelection();
    else if (this.section) this.backSection();
    else if (this.searching) this.closeSearch();
    else if (this.tab !== 0) this.switchTab(0);
    else return false;
    return true;
  }

  private exitSelection(): void {
    this.checked = [];
    this.selecting = false;
  }

  private activate(item: Item, menu: boolean): void {
    if (!this.selecting) {
      this.showRecord(item, menu);
      return;
    }
    if (this.busy || menu) return;
    this.checked = this.checked.includes(item.id) ?
      this.checked.filter((id: string) => id !== item.id) : this.checked.concat(item.id);
  }

  private otherScroll(tab: number, y: number): void {
    if (this.tab !== tab || this.section || this.sheet) return;
    const current = Math.max(0, y);
    const next = floatingBarMinimized(current, this.otherOffsets[tab - 1]);
    this.otherOffsets[tab - 1] = current;
    if (next !== undefined && this.minimized !== next) this.minimized = next;
  }

  private scrollHistory(): void {
    if (this.tab !== 0 || this.searching || this.selecting) return;
    const y = Math.max(0, this.scroller.currentOffset().yOffset);
    const next = floatingBarMinimized(y, this.lastY);
    this.lastY = y;
    if (next === undefined || this.minimized === next) return;
    this.minimized = next;
  }

  private changeLayout(layout: string): void {
    if (this.layout === layout) return;
    const index = this.firstVisible;
    this.layout = layout;
    this.minimized = false;
    if (index > 0 && this.historyCount) this.scroller.scrollToIndex(index, false, ScrollAlign.START);
  }

  @Builder
  private layoutOption(key: string, name: string, icon: Resource) {
    MenuItem({ content: name, startIcon: icon })
      .selected(this.layout === key).selectIcon(true).id('layout-' + key)
      .onClick(() => this.changeLayout(key))
  }

  @Builder
  private historyMenu() {
    Menu() {
      MenuItem({ content: '选择', startIcon: $r('app.media.ic_circle_check') }).id('history-select')
        .onClick(() => { this.minimized = false; this.selecting = true; })
      if (this.transfers.length || this.snapshot?.operations?.some((op: Operation) =>
        op.targets?.some((t: Transfer) => t.state === 'failed' || t.state === 'interrupted'))) {
        MenuItem({ content: '传输结果', startIcon: $r('app.media.ic_arrow_up_down') }).id('history-transfers')
          .onClick(() => { this.sheet = 'transfers'; })
      }
      MenuItemGroup({ header: '显示方式' }) {
        this.layoutOption('list', '列表', $r('app.media.ic_list'))
        this.layoutOption('compact', '紧凑列表', $r('app.media.ic_list_collapse'))
        this.layoutOption('grid', '网格', $r('app.media.ic_layout_grid'))
      }
    }.width(242)
  }

  @Builder
  private tool(icon: Resource, label: string, click: () => void) {
    Stack() { Glyph(icon, 21, ink) }.width(44).height(44).borderRadius(22).clickEffect({ level: ClickEffectLevel.LIGHT }).accessibilityRole(AccessibilityRoleType.BUTTON).onClick(click)
      .accessibilityText(label).id('tool-' + label)
  }

  @Builder
  private header() {
    if (this.section) {
      Row() {
        this.tool($r('app.media.ic_chevron_left'), '返回', () => this.backSection())
        Blank()
      }.width('100%').padding({ left: 5 })
    }
    Row() {
      if (this.selecting) {
        Button(this.checked.length === this.activeFeed().totalCount() && this.checked.length ? '取消全选' : '全选')
          .height(44).fontColor(ink).fontSize(16).backgroundColor(dockSurface).id('history-all')
          .enabled(!this.busy && this.activeFeed().totalCount() > 0)
          .onClick(() => { this.checked = this.checked.length === this.activeFeed().totalCount() ? [] :
            this.activeFeed().items().map((item: Item) => item.id); })
        Text('已选择 ' + this.checked.length + ' 项').fontColor(ink).fontWeight(FontWeight.Medium).fontSize(17)
          .textAlign(TextAlign.Center).layoutWeight(1).maxLines(1).minFontSize(12).maxFontSize(17).id('history-count')
        Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_check'), 22, bg) }
          .height(44).width(44).backgroundColor(ink).id('history-done').accessibilityText('完成').enabled(!this.busy)
          .onClick(() => this.exitSelection())
      } else {
        Text(this.section ? sections[this.section] : tabs[this.tab]).fontSize(this.section ? 28 : 22)
          .fontColor(ink).fontWeight(FontWeight.Bold).layoutWeight(1).maxLines(1)
          .minFontSize(19).maxFontSize(this.section ? 28 : 22).id('page-title')
        if (this.busy) { LoadingProgress().width(22).height(22).color(subtle).margin({ right: 10 }) }
        if (this.tab === 0) {
          Row({ space: 10 }) {
            Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_search'), 22, ink) }
              .width(44).height(44).backgroundColor(dockSurface).backdropBlur(22).accessibilityText('搜索').id('tool-搜索')
              .onClick(() => this.openSearch())
            Stack() {
              Glyph($r('app.media.ic_ellipsis'), 23, ink)
              if (this.transfers.length) { Circle().width(5).height(5).fill(blue).offset({ x: 10, y: -10 }) }
            }.height(44).width(44).borderRadius(22).backgroundColor(dockSurface).backdropBlur(22)
              .clickEffect({ level: ClickEffectLevel.LIGHT }).accessibilityRole(AccessibilityRoleType.BUTTON)
              .accessibilityText('更多').id('tool-更多')
              .bindMenu(this.historyMenu(), { placement: Placement.BottomRight, hapticFeedbackMode: HapticFeedbackMode.ENABLED })
          }
        } else if (this.tab === 1) {
          Stack() { this.tool($r('app.media.ic_rotate_cw'), '刷新', () => { this.refresh(true); }) }
            .backgroundColor(dockSurface).borderRadius(24)
        }
      }
    }.height(56).width('100%').padding({ left: this.tab === 0 ? 16 : 18, right: 16 })
  }

  private quickAction(key: string): void {
    if (this.closing || this.sheet || this.busy) return;
    if (key === 'add') { this.add(); return; }
    this.sheet = 'compose';
    // Preserve unfinished work. The system paste control grants access only
    // after the user taps it in the composer.
    if (this.draft || this.attachment) return;
    if (key === 'sync') {
      this.syncAfterPaste = true;
      if (!this.session.pasteGrantRequired) this.paste();
    } else if (key !== 'clipboard') {
      this.run(() => this.pick(key));
    }
  }

  private deleteChecked(): void {
    const items = this.activeFeed().items().filter((item: Item) => this.checked.includes(item.id));
    if (!items.length) return;
    this.confirm('删除 ' + items.length + ' 条记录？', '此操作将删除所选的本机历史记录。', '删除', async () => {
      const generation = this.generation;
      for (const item of items) {
        if (!this.active(generation) || !this.selecting) return '';
        await this.session.remove(item);
        if (!this.active(generation)) return '';
        this.checked = this.checked.filter((id: string) => id !== item.id);
      }
      this.previews.clear();
      this.exitSelection();
      return '已删除';
    });
  }

  private shareChecked(): void {
    const items = this.activeFeed().items().filter((item: Item) => this.checked.includes(item.id));
    if (!items.length || items.some((item: Item) => item.kind.startsWith('directory'))) return;
    const generation = this.generation;
    const active = (): boolean => this.active(generation) && this.selecting &&
      items.length === this.checked.length && items.every((item: Item) => this.checked.includes(item.id) &&
        this.activeFeed().find(item.id)?.revision === item.revision);
    this.run(async () => {
      const parts: string[] = [];
      const media: string[] = [];
      let length = 0;
      for (const item of items) {
        if (item.kind !== 'text') {
          media.push(item.id);
          continue;
        }
        const value = await this.session.preview(item.id, true);
        if (!active()) return '';
        length += value.text.length;
        if (value.truncated || length > 524288) throw new Error('limit_exceeded');
        parts.push(value.text);
      }
      return this.session.share(parts.join('\n\n'), media, active);
    });
  }

  private availableAction(action: string): boolean {
    if (this.busy || !this.checked.length) return false;
    if (action === 'delete') return true;
    if (action === 'share') return this.checked.every((id: string) => {
      const item = this.activeFeed().find(id);
      return !!item && (item.kind === 'text' || item.kind === 'image' || item.kind === 'files');
    });
    if (this.checked.length !== 1) return false;
    return action === 'send' || ['text', 'image'].includes(this.activeFeed().find(this.checked[0])?.kind ?? '');
  }

  @Builder
  private selectionButton(action: string, icon: Resource, label: string, run: () => void) {
    Button({ type: ButtonType.Circle }) { Glyph(icon, 22, action === 'delete' ? red : ink) }
      .width(48).height(48).backgroundColor(dockSurface).backdropBlur(20)
      .shadow({ radius: 12, color: '#15000000', offsetY: 4 })
      .accessibilityText(label).id('selected-' + label).enabled(this.availableAction(action)).onClick(run)
  }

  @Builder
  private selectionBar() {
    Row({ space: 20 }) {
      this.selectionButton('copy', $r('app.media.ic_copy'), '复制', () => {
        const item = this.activeFeed().find(this.checked[0]);
        if (!item) return;
        if (item.kind === 'image' && !this.granted) { this.showRecord(item, false, true); }
        else { this.copy(item.id); }
        this.exitSelection();
      })
      this.selectionButton('share', $r('app.media.ic_share'), '分享', () => this.shareChecked())
      this.selectionButton('send', $r('app.media.ic_send'), '发送到', () => {
        const item = this.activeFeed().find(this.checked[0]);
        if (item) this.sendRecord(item);
      })
      this.selectionButton('delete', $r('app.media.ic_trash_2'), '删除', () => this.deleteChecked())
    }.width('100%').justifyContent(FlexAlign.Center).padding({ top: 20, bottom: 14 })
      .linearGradient({ angle: 180, colors: [[softEdge, 0], [fade, 0.58], [bg, 1]] })
  }

  @Builder
  private quickCopy(item: Item) {
    Button('复制').height(48).fontColor(bg).backgroundColor(blue).enabled(!this.busy)
      .onClick(() => this.copy(item.id))
  }

  @Builder
  private trailingActions(row: HistoryRow) {
    Column() {
      Row() {
        Button('更多', { type: ButtonType.Normal }).width(74).height('100%').backgroundColor('#707078')
          .fontColor(Color.White).id('row-more').onClick(() => {
            (this.searching ? this.resultScroller : this.scroller).closeAllSwipeActions();
            this.showRecord(row.item, true);
          })
        Button('删除', { type: ButtonType.Normal }).width(74).height('100%').fontColor(Color.White)
          .backgroundColor('#DF2E39').onClick(() => this.deleteItem(row.item))
      }.height(this.layout === 'compact' ? 46 : 74).borderRadius({ topRight: row.first ? 20 : 0, bottomRight: row.last ? 20 : 0 })
        .clip(true).enabled(!this.busy)
    }.padding({ top: row.headerHeight() })
  }

  private deleteItem(item: Item): void {
    this.confirm('删除这条记录？', '此操作将删除本机历史记录。', '删除', async () => {
      await this.session.remove(item);
      this.previews.clear();
      if (this.selected?.id === item.id) this.dismiss();
      return '已删除';
    });
  }

  @Builder
  private historyRows(feed: HistoryFeed, inSearch: boolean) {
    LazyForEach(feed, (row: HistoryRow) => {
      ListItem() {
        HistoryCard({ row: row, inSearch: inSearch, peers: this.peers(), previews: this.previews,
          pendingCopy: (this.snapshot?.received ?? []).find((r: Receipt) => r.history_id === row.item.id &&
            r.apply_state === 'available' && !r.auto_apply)?.receipt_id ?? '',
          onOpen: (item: Item, menu: boolean) => this.activate(item, menu),
          onCopy: (item: Item, receipt: string) => this.copy(item.id, receipt) })
      }.swipeAction(this.layout === 'grid' || this.selecting ? undefined : { start: row.item.kind === 'text' ? () => this.quickCopy(row.item) : undefined,
        end: () => this.trailingActions(row),
        onOffsetChange: (offset: number) => { if (row.first) row.headerOffset = offset; } })
    }, (row: HistoryRow) => row.item.id)
  }

  @LocalBuilder
  private selectionHeader() {
    this.header()
  }

  @LocalBuilder
  private searchRows() {
    this.historyRows(this.results, true)
  }

  @Builder
  private home() {
    if (!this.historyCount && !this.receipts().length) {
      Column({ space: 12 }) {
        Glyph($r('app.media.ic_clipboard_list'), 56, '#A3A3AC')
        Text('还没有记录').fontSize(21).fontWeight(FontWeight.Bold).fontColor(ink).id('empty')
        Text('点按下方的加号保存内容，或在设备间同步剪贴板。')
          .fontSize(15).fontColor(subtle).lineHeight(22).textAlign(TextAlign.Center).width('76%')
      }.width('100%').layoutWeight(1).justifyContent(FlexAlign.Center).padding({ bottom: 116 })
    } else {
      List({ scroller: this.scroller, space: this.layout === 'grid' ? 12 : 0 }) {
        ForEach(this.receipts(), (r: Receipt) => {
          ListItem() {
            Row() {
              Text('收到的临时文本').layoutWeight(1).fontSize(15).fontColor(ink)
              Button('复制').backgroundColor(ink).fontColor(bg).onClick(() => this.copy('', r.receipt_id))
            }.padding(14).width('100%').backgroundColor(card).borderRadius(20)
          }
        }, (r: Receipt) => r.receipt_id)
        this.historyRows(this.history, false)
        if (this.cursor && (this.loadingMore || this.error)) {
          ListItem() {
            Button(this.loadingMore ? '加载中…' : '加载更多').enabled(!this.loadingMore)
              .backgroundColor(card).fontColor(blue).onClick(() => {
                this.error = '';
                this.loadHistory(!!this.loaded && this.loaded === this.snapshot?.history_revision);
              })
          }
        }
      }.layoutWeight(1).width('100%').padding({ left: 16, right: 16 }).scrollBar(BarState.Off)
        .lanes(this.layout === 'grid' ? 2 : 1, 12).contentStartOffset(64)
        .contentEndOffset(this.selecting || !this.transfers.length ? 98 : 164)
        .onScrollIndex((first: number) => { this.firstVisible = first; })
        .onReachEnd(() => { if (this.cursor && !this.error && this.tab === 0) this.loadHistory(true); })
        .onDidScroll((_offset: number, state: ScrollState) => {
          if (state !== ScrollState.Idle) this.scrollHistory();
        }).id('history-collection')
    }
  }

  @Builder
  private compose() {
    Column({ space: 12 }) {
      if (this.attachment) {
        Row({ space: 10 }) {
          Tile($r('app.media.ic_file'), '#FF9500', 38, false)
          Text(this.attachment.name).layoutWeight(1).fontSize(15).fontColor(ink).maxLines(2)
          Button('移除').backgroundColor(soft).fontColor(red).onClick(() => this.clearFile())
        }.padding(14).backgroundColor(card).width('100%').borderRadius(17)
      } else {
        TextArea({ text: this.draft, placeholder: '输入文字，或从剪贴板粘贴' })
          .id('draft').height(138).fontSize(16).fontColor(ink).placeholderColor(subtle).padding(16)
          .backgroundColor(card).borderRadius(18).enabled(!this.busy)
          .onChange((text: string) => { this.draftVersion++; this.draft = text; })
      }
      Row({ space: 7 }) {
        if (this.session.pasteGrantRequired) {
          PasteButton({ text: PasteDescription.PASTE, buttonType: ButtonType.Capsule })
            .id('paste').height(42).width(70).fontColor(blue).backgroundColor(card).fontSize(15)
            .enabled(!this.busy && !this.attachment)
            .onClick((_event: ClickEvent, result: PasteButtonOnClickResult) => {
              if (result === PasteButtonOnClickResult.SUCCESS) this.paste();
              else this.error = '未获得粘贴授权';
            })
        } else {
          Button('粘贴').id('paste-local').height(42).fontColor(blue).backgroundColor(card).onClick(() => this.paste())
        }
        Button('从图库导入图片').fontSize(14).maxFontScale(1.3).height(44).layoutWeight(1).fontColor(blue).backgroundColor(card)
          .enabled(!this.busy).onClick(() => this.run(() => this.pick('photo')))
        Button('文件').fontSize(15).maxFontScale(1.3).height(44).fontColor(blue).backgroundColor(card)
          .enabled(!this.busy).onClick(() => this.run(() => this.pick('file')))
      }.width('100%')
      Primary('发送到', () => this.openSend(), !this.busy && !!(this.attachment || this.draft))
      Button('保存').id('save').fontSize(16).height(44).width('100%').fontColor(blue).backgroundColor(Color.Transparent)
        .enabled(!this.busy && !!(this.attachment || this.draft)).onClick(() => this.run(() => this.save([])))
    }.width('100%')
  }

  private canRetry(operation: Operation, peer: Device): boolean {
    const current = this.peers().find((d: Device) => d.id === peer.id);
    const operations = this.snapshot?.operations ?? [];
    return !!current && current.fingerprint === peer.fingerprint && this.eligible(current) &&
      operations.some((op: Operation) => op.id === operation.id && op.history_id === operation.history_id &&
        !!op.targets?.some((t: Transfer) => t.peer_id === peer.id && (t.state === 'failed' || t.state === 'interrupted'))) &&
      retryable(operations, operation, peer.id);
  }

  private reviewRetry(op: Operation, peerId: string): void {
    const item = this.history.find(op.history_id ?? '');
    const peer = this.peers().find((d: Device) => d.id === peerId);
    if (!item || !peer) {
      this.error = '无法核对原记录或设备，请从历史记录重新选择';
      return;
    }
    this.error = '';
    this.retryFor = op;
    this.retryPeer = peer;
    this.selected = item;
    this.sheet = 'retry';
    this.readDetail(item);
  }

  @Builder
  private retryDetail(item: Item) {
    Column({ space: 12 }) {
      if (this.detailLoading) {
        LoadingProgress().height(42).width(42).color(blue)
      } else if (this.detailFailed) {
        Text('无法加载预览').fontColor(subtle)
        Button('重试').onClick(() => this.readDetail(item))
      } else if (item.kind === 'image') {
        Image(this.selectedImage).height(160).width('100%').objectFit(ImageFit.Contain)
          .backgroundColor(card).borderRadius(18)
      } else if (item.kind === 'text') {
        Scroll() {
          Text(this.selectedText).fontSize(17).lineHeight(25).fontColor(ink).width('100%')
        }.align(Alignment.Top).width('100%').height(160).backgroundColor(card).padding(16).borderRadius(18)
      }
      if (this.retryFor && this.retryPeer) {
        if (item.kind !== 'text' && item.kind !== 'image') {
          ForEach(this.selectedParts, (file: Part) => { Text(file.name).fontSize(15).fontColor(ink) })
        }
        Text('仅发送给 ' + deviceName(this.retryPeer)).fontSize(15).fontColor(ink)
        if (!this.canRetry(this.retryFor, this.retryPeer)) {
          Text('设备或传输状态已变化，请检查后重试').fontSize(14).fontColor(subtle)
        }
        Primary('重新发送', () => {
          if (this.retryPeer && this.retryFor && this.canRetry(this.retryFor, this.retryPeer)) {
            this.sendTo([this.retryPeer.id]);
          }
        }, !this.busy && !this.detailFailed && !this.detailLoading && this.canRetry(this.retryFor, this.retryPeer))
      }
    }
  }

  @Builder
  private pairAction(key: string, icon: Resource, color: ResourceColor, title: string, hint: string, action: () => void) {
    Row({ space: 12 }) {
      Tile(icon, color, 32, true)
      Column({ space: 3 }) {
        Text(title).fontSize(16).fontColor(ink).fontWeight(FontWeight.Medium)
        Text(hint).fontSize(13).fontColor(subtle).lineHeight(18)
      }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      Arrow()
    }.id('pair-' + key).padding({ left: 15, right: 13, top: 13, bottom: 13 })
      .width('100%').enabled(!this.busy && !this.closing).clickEffect({ level: ClickEffectLevel.LIGHT })
      .accessibilityRole(AccessibilityRoleType.BUTTON).onClick(action)
  }

  private selectMethod(method: string): void {
    if (this.sheet !== 'pair' || this.closing || this.busy) return;
    this.nearby = false;
    this.error = '';
    if (method === 'scan') this.run(() => this.join(true));
    else this.pairMethod = method;
  }

  @Builder
  private methods() {
    Text('配对方式').fontSize(14).fontColor(subtle).fontWeight(FontWeight.Medium)
      .width('100%').padding({ left: 14, top: 4, bottom: 8 })
    Column() {
      this.pairAction('scan', $r('app.media.ic_scan_line'), '#007AFF', '扫描配对二维码',
        '扫描另一台设备显示的二维码', () => this.selectMethod('scan'))
      DividerRow(59)
      this.pairAction('enter', $r('app.media.ic_hash'), '#5856D6', '输入配对码',
        '输入 6 位数字或粘贴一次性票据', () => this.selectMethod('enter'))
      DividerRow(59)
      this.pairAction('show', $r('app.media.ic_qr_code'), '#28B65B', '显示本机配对码',
        '生成配对码或离线二维码', () => this.selectMethod('show'))
    }.width('100%').backgroundColor(card).borderRadius(22).id('pair-methods')
  }

  @Builder
  private pair() {
    Column() {
      if (this.pairMethod === 'enter') {
        Text('输入另一台设备上显示的 6 位配对码，或粘贴完整票据。')
          .fontSize(15).lineHeight(22).fontColor(subtle).margin({ bottom: 14 }).width('100%')
        TextInput({ text: this.code, placeholder: '配对码或一次性票据' }).id('pair-input').fontColor(ink)
          .width('100%').height(52).fontSize(17).backgroundColor(card).borderRadius(16)
          .onChange((value: string) => { this.code = value; })
        Row().height(16)
        Button('配对').id('join').width('100%').height(50).backgroundColor(ink).fontColor(bg)
          .enabled(!this.busy && this.code.trim().length >= 6).onClick(() => this.run(() => this.join(false)))
      } else if (this.pairMethod === 'show') {
        if (this.localCode || this.qr) {
          Column({ space: 14 }) {
            if (this.localCode) {
              Text(this.localCode).id('pair-code').fontSize(36).fontWeight(FontWeight.Bold).fontColor(ink)
            } else {
              Image(this.qr).height(178).width(178)
            }
            Text('仅向要配对的设备展示，请在两端核对指纹。').fontColor(subtle).fontSize(14)
          }.padding(20).width('100%').backgroundColor(card).borderRadius(22)
          Button('关闭邀请').height(46).width('100%').margin({ top: 16 }).fontColor(blue).backgroundColor(card)
            .enabled(!this.busy).onClick(() => this.run(async () => {
              await this.session.cancelCode();
              this.localCode = '';
              this.qr = '';
              this.expires = 0;
              return '';
            }))
        } else {
          Column() {
            this.pairAction('generate', $r('app.media.ic_hash'), '#5856D6', '生成配对码',
              '在另一台设备上输入 6 位数字', () => this.run(() => this.invite(false)))
            DividerRow(59)
            this.pairAction('qr', $r('app.media.ic_qr_code'), '#28B65B', '显示本机二维码',
              '使用另一台设备扫码配对', () => this.run(() => this.invite(true)))
          }.width('100%').backgroundColor(card).borderRadius(22)
        }
      } else {
        this.methods()
        Text('附近设备').fontSize(14).fontWeight(FontWeight.Medium).fontColor(subtle)
          .width('100%').height(44).padding({ left: 14 }).margin({ top: 10 })
        Row({ space: 12 }) {
          Tile($r('app.media.ic_radio'), subtle, 32, false)
          Text('已停止搜索').fontSize(16).fontColor(ink).layoutWeight(1)
          Button('重新搜索').id('pair-resume').height(44).fontSize(14).fontColor(blue).backgroundColor(soft)
            .enabled(!this.busy && !this.closing).onClick(() => { this.error = ''; this.nearby = true; })
        }.width('100%').padding(14).backgroundColor(card).borderRadius(22)
      }
      ForEach((this.snapshot?.operations ?? []).filter((op: Operation) => op.id === this.operation), (op: Operation) => {
        Text(op.phase === 'failed' ? '配对未完成，请检查配对码和网络' :
          op.pairing?.awaiting_remote_approval ? '请在另一台设备上批准' : '正在连接…').fontSize(14).fontColor(subtle)
        if (op.pairing?.fingerprint) { Text(op.pairing.fingerprint).fontColor(ink).fontFamily('monospace') }
      }, (op: Operation) => JSON.stringify(op))
    }.width('100%')
  }

  @Builder
  private destination(d: Device) {
    Stack({ alignContent: Alignment.TopStart }) {
      Column({ space: 7 }) {
        Stack() { Avatar(d, 46) }.width(65).height(65).borderRadius(34).border({ width: 2, color: soft })
        Text(deviceName(d)).fontSize(15).fontColor(ink).fontWeight(FontWeight.Medium).maxLines(1)
          .maxFontSize(15).minFontSize(12).textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(this.eligible(d) ? peerStatus(d, this.snapshot?.settings.value.sync) : '同步已暂停').fontSize(13).fontColor(subtle)
      }.width('100%').constraintSize({ minHeight: 145 }).padding(10).justifyContent(FlexAlign.Center).backgroundColor(card)
        .borderRadius(21).border({ width: this.selection.includes(d.id) ? 2 : 0, color: blue })
      if (this.multiple && this.eligible(d)) {
        Stack() {
          if (this.selection.includes(d.id)) { Glyph($r('app.media.ic_check'), 16, bg) }
        }.width(22).height(22).borderRadius(11).border({ width: 1, color: this.selection.includes(d.id) ? blue : subtle })
          .backgroundColor(this.selection.includes(d.id) ? blue : card).margin(9)
      } else {
        Circle().height(7).width(7).fill(this.eligible(d) ? peerColor(peerStatus(d, this.snapshot?.settings.value.sync)) : subtle).margin({ left: 14, top: 14 })
      }
    }.id(this.eligible(d) ? 'send-target' : 'send-disabled').width('100%')
      .clickEffect({ level: ClickEffectLevel.LIGHT }).enabled(this.eligible(d) && !this.busy).accessibilityGroup(true)
      .accessibilityRole(this.multiple ? AccessibilityRoleType.CHECKBOX : AccessibilityRoleType.BUTTON)
      .accessibilityText(deviceName(d) + '，' + (this.eligible(d) ? peerStatus(d, this.snapshot?.settings.value.sync) : '同步已暂停'))
      .accessibilityChecked(this.selection.includes(d.id)).accessibilitySelected(this.selection.includes(d.id))
      .onClick(() => {
        if (!this.multiple) this.sendTo([d.id]);
        else this.selection = this.selection.includes(d.id) ? this.selection.filter((v: string) => v !== d.id) :
          this.selection.concat([d.id]);
      })
  }

  @Builder
  private recipients(peers: Device[], available: Device[]) {
    Row({ space: 8 }) {
      Text(!this.snapshot?.settings.value.sync.enabled ? '设备同步已暂停' :
        '发送到设备 (' + available.length + '/' + peers.length + ' 可用)')
        .fontSize(14).fontColor(ink).layoutWeight(1)
      if (!this.multiple && available.length > 1) {
        Button('一键群发').id('broadcast').fontSize(14).height(44).fontColor(blue).backgroundColor(card)
          .enabled(!this.busy).onClick(() => this.sendTo(available.map((d: Device) => d.id)))
      }
    }.width('100%').constraintSize({ minHeight: 44 }).padding({ left: 5 })
    Scroll() {
      Flex({ wrap: FlexWrap.Wrap }) {
        ForEach(peers, (d: Device) => {
          Column() { this.destination(d) }.width(this.wide ? '33.33%' : '50%').padding(5)
        }, (d: Device) => d.id + ':' + d.revision + ':' + deviceName(d) + ':' + peerStatus(d, this.snapshot?.settings.value.sync) + ':' + this.eligible(d))
      }.width('100%')
    }.align(Alignment.Top).layoutWeight(1).width('100%')
    if (!this.snapshot?.settings.value.sync.enabled) {
      Primary('前往设置开启同步', () => this.switchTab(2), !this.busy)
    } else if (!available.length) {
      Text('还没有可发送的设备').fontSize(15).fontColor(subtle)
      Primary('管理设备', () => this.switchTab(1), !this.busy)
    } else if (this.multiple) {
      if (this.selection.length && !this.canSend(this.selection)) {
        Text('所选设备已不可用，请取消多选后重新选择').fontSize(14).fontColor(red)
      }
      Button(this.selection.length ? '发送给已选的 ' + this.selection.length + ' 台设备' : '请选择设备')
        .id('send-selected').height(50).width('100%').fontSize(16).backgroundColor(ink).fontColor(bg)
        .enabled(!this.busy && this.canSend(this.selection)).onClick(() => this.sendTo(this.selection.slice()))
    } else {
      Text('轻触设备直接发送').fontColor(subtle).fontSize(14).height(50).textAlign(TextAlign.Center).width('100%')
    }
  }

  @Builder
  private send() {
    Column({ space: 13 }) {
      Row({ space: 12 }) {
        KindIcon(this.excerpt ? 'text' : this.selected?.kind ?? (this.attachment ? 'files' : 'text'), this.excerpt || this.selectedText || this.draft)
        Column({ space: 4 }) {
          Text(this.excerpt ? this.excerpt : this.selected ? titleOf(this.selected, this.selectedText, this.selectedParts) :
            this.attachment?.name ?? this.draft).fontSize(15).fontColor(ink).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(this.selected ? bytes(this.selected.total_bytes) : '待发送的内容').fontSize(13).fontColor(subtle)
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      }.padding(13).width('100%').backgroundColor(card).borderRadius(18)
      this.recipients(this.trusted(), this.destinations())
    }.width('100%').layoutWeight(1)
  }

  private renamePeer(name: string): void {
    const peer = this.peer;
    if (!peer || this.sheet !== 'peer' || this.closing) return;
    this.run(async () => {
      const version = this.generation;
      await this.session.rename(peer, name);
      if (this.active(version)) await this.refresh(true);
      return '设备名称已保存';
    });
  }

  private changeBinding(link: Binding, value: boolean): void {
    if (this.sheet !== 'peer' || this.closing || !this.peer?.bindings?.some((b: Binding) =>
      b.id === link.id && b.revision === link.revision && b.state === 'authorized')) return;
    this.run(async () => {
      const version = this.generation;
      try { await this.session.sync(link, value); }
      finally { if (this.active(version)) await this.refresh(true); }
      return '';
    });
  }

  private confirmUnpair(): void {
    const peer = this.peer;
    if (!peer || this.sheet !== 'peer' || this.closing) return;
    this.confirm('取消配对？', deviceName(peer) + '\n将停止与此设备的所有同步。', '确认', async () => {
      await this.session.unpair(peer);
      this.dismiss();
      return '已移除';
    });
  }

  private panelTitle(): string {
    if (this.sheet === 'pair' && this.nearby && this.nearbyTitle) return this.nearbyTitle;
    if (this.sheet === 'pair' && this.pairMethod) return this.pairMethod === 'enter' ? '输入配对码' : '显示本机配对码';
    if (this.sheet === 'review') {
      if (this.waitingForPeer || this.peer?.lan_request_sent) return '等待对方确认';
      if (this.peer?.trust === 'trusted') return '已信任设备';
      return '核对配对指纹';
    }
    const names: Record<string, string> = { 'retry': '重试传输', 'send': '发送到', 'compose': '添加内容',
      'peer': '设备详情', 'pair': '添加设备', 'name': '本机名称', 'reports': '诊断报告', 'transfers': '传输任务' };
    return names[this.sheet] ?? '';
  }

  @Builder
  private panelContent() {
    if (this.sheet === 'compose') { this.compose() }
    else if (this.sheet === 'reports') {
      SupportReports({ active: !this.closing && this.visible, granted: this.granted })
    } else if (this.sheet === 'name') {
      Column({ space: 14 }) {
        TextInput({ text: this.nickname }).fontColor(ink).onChange((value: string) => { this.nickname = value; })
          .maxLength(60).backgroundColor(card).height(54)
        Primary('保存', () => this.run(() => this.changeSettings()), !this.busy && !!this.nickname.trim())
      }
    } else if (this.sheet === 'peer' && this.peer) {
      PeerPanel({ peer: this.peer, status: peerStatus(this.peer, this.snapshot?.settings.value.sync),
        busy: this.busy, rename: (value: string) => this.renamePeer(value),
        sync: (link: Binding, value: boolean) => this.changeBinding(link, value), unpair: () => this.confirmUnpair() })
    } else if (this.sheet === 'retry' && this.selected) {
      this.retryDetail(this.selected)
    } else if (this.sheet === 'transfers') {
      TransferList({ operations: this.snapshot?.operations ?? [], peers: this.peers(), busy: this.busy,
        retry: (op: Operation, peer: string) => this.reviewRetry(op, peer) })
    }
  }

  @Builder
  private sheetView() {
    Column({ space: 10 }) {
      Row().width(36).height(5).backgroundColor(line).borderRadius(4).id('sheet-handle')
      Stack() {
        Row() {
          if (this.sheet === 'pair' && this.pairMethod) {
            Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_chevron_left'), 21, ink) }
              .id('pair-back').width(44).height(44).backgroundColor(card).accessibilityText('返回')
              .enabled(!this.busy).onClick(() => this.backInSheet())
          } else if (this.sheet === 'send' && (this.multiple || this.destinations().length > 1)) {
            Button(this.multiple ? '取消' : '多选').id('selection-mode').enabled(!this.busy).fontColor(ink).backgroundColor(card).height(40).responseRegion({ x: 0, y: -2, width: '100%', height: 44 })
              .fontSize(14).onClick(() => { this.multiple = !this.multiple; this.selection = []; })
          }
          Blank()
          Dismiss(() => { if (!this.busy) this.dismiss(); })
        }.width('100%')
        Text(this.panelTitle()).fontWeight(FontWeight.Bold).fontSize(17).fontColor(ink).id('sheet-title')
          .width('60%').textAlign(TextAlign.Center).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          .hitTestBehavior(HitTestMode.None)
      }.height(44).width('100%')
      if (this.error) { Text(this.error).fontColor(red).fontSize(14) }
      if (this.sheet === 'review' && this.peer) {
        ForEach([this.reviewSerial], (serial: number) => {
          if (this.peer) {
            FingerprintReview({ peer: this.peer, busy: this.busy, detailed: this.reviewHeight === fingerprintHeight,
              waiting: this.waitingForPeer || !!this.peer.lan_request_sent,
              allow: (d: Device, local: boolean) => this.accept(serial, d, local),
              reject: (d: Device) => this.reject(serial, d),
              close: () => { if (serial === this.reviewSerial) this.dismiss(); } })
          }
        }, (serial: number) => serial.toString())
      } else if (this.sheet === 'pair' && this.nearby) {
        Nearby({ title: $nearbyTitle, closing: this.closing, methods: () => { this.methods() },
          onStop: () => { this.nearby = false; }, onClose: () => this.dismiss() })
      } else if (this.sheet === 'pair') {
        Scroll() { this.pair() }.width('100%').layoutWeight(1).align(Alignment.Top).scrollBar(BarState.Auto)
      } else if (this.sheet === 'send') { this.send() }
      else {
        Scroll() { this.panelContent() }.width('100%').constraintSize({ maxHeight: Math.max(160, this.viewport - 126) }).scrollBar(BarState.Off)
      }
    }.backgroundColor(bg).width('100%').padding({ left: 16, right: 16, top: 7, bottom: 32 })
      .id('sheet-surface').height(this.sheet === 'review' ? Math.min(this.reviewHeight, this.viewport) :
        this.sheet === 'pair' ? Math.min(this.pairMethod ? trustedHeight : fingerprintHeight, this.viewport) :
          this.sheet === 'send' ? this.viewport * 0.92 : undefined).enabled(!this.closing)
  }

  @Builder
  private tabPages() {
    Tabs({ index: this.tab }) {
      TabContent() {
        Stack({ alignContent: Alignment.Top }) {
          Refresh({ refreshing: $$this.pulling }) {
            Column() { this.home() }.height('100%').width('100%')
          }.width('100%').height('100%').pullToRefresh(!this.searching && !this.selecting && !this.quickOpen)
            .onRefreshing(() => {
              this.loaded = '';
              this.refresh(true).finally(() => { if (!this.disposed) this.pulling = false; })
            })
          if (!this.searching && this.tab === 0) {
            Row().width('100%').height(82).hitTestBehavior(HitTestMode.None)
              .linearGradient({ angle: 180, colors: [[bg, 0], [fade, 0.57], [softEdge, 1]] })
            this.header()
          }
        }.height('100%').width('100%')
      }
      TabContent() {
        if (this.snapshot) {
          DevicesPage({ state: this.snapshot, move: (y: number) => this.otherScroll(1, y),
            refresh: () => this.refresh(true), copy: (id: string) => {
              const version = this.generation;
              this.run(async () => (await this.session.copyDraft(id, () => this.active(version), this.granted))
                ? '已复制设备 ID' : '已写入剪贴板，未回读');
            }, add: () => this.add(), scan: () => this.run(() => this.join(true)),
            select: (d: Device) => this.showPeer(d, false), review: (d: Device) => this.showPeer(d, true) })
        }
      }
      TabContent() {
        if (this.snapshot) {
          PreferencesPage({ state: this.snapshot, section: this.section, busy: this.busy, granted: this.granted,
            page: (value: string) => this.move(value), change: (modify: (s: Preferences) => void) => this.run(() => this.changeSettings(modify)),
            move: (y: number) => this.otherScroll(2, y), back: () => this.backSection(), clear: () => this.clearPreviews(),
            shareDiagnostics: () => this.shareDiagnostics(),
            compose: () => { this.switchTab(0); this.add(); } })
        }
      }
    }.barHeight(0).scrollable(false).animationDuration(180).width('100%').layoutWeight(1)
  }

  @Builder
  private main() {
    Column() {
      if (this.tab !== 0 || !this.snapshot) { this.header() }
      if (this.incoming.text || this.incoming.uri) {
        Row() {
          Text(this.incoming.uri ? '收到分享的文件' : '收到分享的文字').fontColor(ink).layoutWeight(1)
          Button('忽略').fontColor(blue).backgroundColor(card)
            .onClick(() => { this.incoming = { text: '', uri: '' }; })
          Button(this.draft || this.attachment ? '替换草稿' : '打开').backgroundColor(ink).fontColor(bg).enabled(!this.busy)
            .onClick(() => {
              this.clearFile();
              this.draft = this.incoming.text;
              if (this.incoming.uri) this.attachment = { uri: this.incoming.uri, name: this.incoming.name ?? '分享文件' };
              this.incoming = { text: '', uri: '' };
              this.switchTab(0);
              this.sheet = 'compose';
            })
        }.width('100%').padding(12)
      }
      if (!this.sheet && (this.error || this.shareError)) {
        Row() {
          Text(this.error || '无法读取分享内容').fontSize(14).fontColor(red).layoutWeight(1)
          Dismiss(() => { this.error = ''; this.shareError = false; })
        }.width('100%').padding(12)
      }
      if (!this.snapshot) {
        Column() {
          if (this.error) { Button('重试').onClick(() => { this.error = ''; this.handleVisibility(); }) }
          else { LoadingProgress().color(blue).height(36).width(36) }
        }.width('100%').layoutWeight(1).justifyContent(FlexAlign.Center)
      } else { this.tabPages() }
    }.height('100%').width('100%').constraintSize({ maxWidth: 830 })
      .enabled(!this.viewing && !this.searching).accessibilityLevel(this.viewing || this.searching ? 'no-hide-descendants' : 'auto')
  }

  build() {
    Stack({ alignContent: Alignment.Bottom }) {
      if (!this.onboarding) {
        PageBackground(false)
        this.main()
        if (this.quickOpen) {
          Row().width('100%').height('100%').backgroundColor('#39000000')
            .expandSafeArea([SafeAreaType.SYSTEM, SafeAreaType.CUTOUT], [SafeAreaEdge.TOP, SafeAreaEdge.BOTTOM])
            .onClick(() => { this.quickOpen = false; }).id('quick-scrim')
            .transition(TransitionEffect.OPACITY.animation({ duration: 160 }))
        }
        if (this.searching && this.snapshot) {
          HistorySearch({
            results: this.results, scroller: this.resultScroller, revision: this.snapshot.history_revision,
            covered: !!this.viewing || !!this.sheet,
            rows: this.searchRows, selectionHeader: this.selectionHeader,
            onExit: () => this.closeSearch()
          })
        }
        if (this.viewing) {
          RecordView({ item: this.viewing, preview: this.previewing, peers: this.peers(), backRequest: this.recordBack,
            askForImage: this.grantOnOpen, granted: $granted, previews: this.previews,
            onClose: (next: string, item: Item) => this.closeRecord(next, item),
            onSend: (item: Item) => this.sendRecord(item),
            onSendText: (value: string) => {
              if (!value || this.sheet || this.closing || this.busy || !this.viewing) return;
              this.excerpt = value;
              this.sheet = 'send';
            },
            onChanged: () => { this.loaded = ''; this.refresh(true); } })
        } else if (this.selecting) { this.selectionBar() }
        else if (!this.section && !this.searching && this.snapshot) {
          HistoryDock({ tab: this.tab, pending: this.peers().some((p: Device) => pending(p).length > 0),
            transfers: this.transfers, minimized: $minimized, quickOpen: $quickOpen,
            onTab: (index: number) => this.switchTab(index), onQuick: (key: string) => this.quickAction(key),
            onProgress: () => { this.sheet = 'transfers'; } })
        }
      } else {
        PageBackground(true)
        Introduction({ step: this.introStep, done: () => { this.onboarding = false; this.introStep = 0; } })
      }
    }.height('100%').width('100%').backgroundColor(bg)
      .onAreaChange((_old: Area, area: Area) => {
        if (Number(area.height) > 0) this.viewport = Number(area.height);
        this.wide = Number(area.width) >= 600;
      })
      .bindSheet(!!this.sheet && !this.closing, this.sheetView(), {
        height: SheetSize.FIT_CONTENT, width: this.wide ? 560 : '100%', preferType: SheetType.BOTTOM, showClose: false,
        dragBar: false, backgroundColor: bg, maskColor: '#37000000',
        onWillDismiss: (event: DismissSheetAction) => {
          if (this.busy || this.closing) return;
          if (event.reason === DismissReason.PRESS_BACK && this.backInSheet()) return;
          this.dismiss();
          event.dismiss();
        },
        onDisappear: () => this.sheetClosed()
      })
  }
}
