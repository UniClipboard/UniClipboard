import { Binding, Device, deviceName, Discovery, offersScope, Peer } from './Engine';
import { runtime } from './Provider';
import { card, bg, blue, ink, red, soft, subtle } from './Components';

// Handles are scoped to a window, even when a later scan reuses the same label.
interface Choice extends Peer { window: string }

function choices(state: Discovery): Choice[] {
  const result: Choice[] = [];
  const labels = new Set<string>();
  const handles = new Set<string>();
  labels.add(state.label);
  for (const peer of state.peers) {
    if (!peer.label || !peer.handle || labels.has(peer.label) || handles.has(peer.handle)) return [];
    labels.add(peer.label);
    handles.add(peer.handle);
    result.push({ window: state.window, label: peer.label, handle: peer.handle });
  }
  return result;
}

// Compare the displayed authorization inputs, independent of binding order.
function sameReview(shown: Device, live: Device): boolean {
  const bindings = live.bindings ?? [];
  return shown.id === live.id && shown.lan_request_id === live.lan_request_id &&
    shown.fingerprint === live.fingerprint && shown.trust === live.trust && shown.revision === live.revision &&
    (shown.bindings ?? []).length === bindings.length && (shown.bindings ?? []).every((b: Binding) =>
      bindings.some((other: Binding) => other.id === b.id && other.revision === b.revision &&
        other.instance_id === b.instance_id && other.state === b.state));
}

@Component
export struct Nearby {
  onClose: () => void = () => {};
  @StorageProp('foreground') @Watch('visibilityChanged') foreground: boolean = false;
  @StorageProp('nearbyOpen') @Watch('visibilityChanged') nearbyOpen: boolean = false;
  @State private status: string = 'scanning';
  @State private label: string = '';
  @State private options: Choice[] = [];
  @State private review: Device | null = null;
  @State private both: boolean = true;
  @State private voted: boolean = false;
  @State private working: boolean = false;
  @State private notice: string = '';
  private session = runtime;
  private token: string = '';
  private deadline: number = 0;
  private timer: number = -1;
  private disposed: boolean = false;
  private queue: Promise<void> = Promise.resolve();

  aboutToAppear(): void {
    if (this.foreground && this.nearbyOpen) this.start();
  }

  private visibilityChanged(): void {
    if (!this.foreground || !this.nearbyOpen) this.retire();
  }

  aboutToDisappear(): void {
    this.retire();
  }

  private retire(): void {
    this.disposed = true;
    clearTimeout(this.timer);
    const token = this.token;
    this.token = '';
    if (token) this.release(token);
  }

  private dismiss(): void {
    if (this.disposed) return;
    this.retire();
    this.onClose();
  }

  private async release(token: string): Promise<void> {
    try {
      await this.session.nearby('close', token);
    } catch {
      // A retired window can already be gone after suspension or replacement.
      if (!this.disposed) this.notice += '无法确认搜索已关闭。';
    }
  }

  // Only a user action reserves the controls. A tap during a read waits for
  // that read (including its snapshot) and checks the original input again.
  private enqueue(job: () => Promise<void>, failure: string, userAction: boolean = true): void {
    if (this.disposed || this.working) return;
    clearTimeout(this.timer);
    if (userAction) this.working = true;
    this.queue = this.queue.then(async () => {
      if (this.disposed) return;
      try {
        await job();
      } catch {
        if (!this.disposed) await this.end('failed', failure);
      } finally {
        if (!this.disposed) {
          if (userAction) this.working = false;
          if (!this.working && this.token) this.schedule();
        }
      }
    });
  }

  private schedule(): void {
    const token = this.token;
    this.timer = setTimeout(() => {
      if (this.token !== token) return;
      this.enqueue(async () => {
        await this.apply(await this.session.nearby('status', token));
      }, '无法更新附近设备。请重新搜索。', false);
    }, 1000);
  }

  private async end(status: string, notice: string = ''): Promise<void> {
    const token = this.token;
    this.token = '';
    this.status = status;
    this.notice = notice;
    this.options = [];
    this.label = '';
    // Keep the reviewed identity visible but inert after an error.
    if (token) await this.release(token);
  }

  private start(): void {
    const status = this.status;
    this.enqueue(async () => {
      if (this.status !== status) return;
      if (this.token) {
        if (this.status !== 'duplicate') return;
        await this.end('closed');
        if (this.disposed) return;
      }
      this.status = 'scanning';
      this.notice = '';
      this.review = null;
      this.voted = false;
      this.both = true;
      const next = await this.session.nearby('open', '');
      if (this.disposed) {
        if (next.window) await this.release(next.window);
        return;
      }
      this.token = next.window;
      this.deadline = next.expires_at_ms;
      await this.apply(next);
    }, '无法开始搜索。请检查设备同步和局域网连接后重试。');
  }

  private async apply(next: Discovery): Promise<void> {
    if (this.disposed) return;
    if (!this.token || next.window !== this.token ||
      (this.review && next.peer_id && this.review.id !== next.peer_id)) throw new Error('conflict');
    if (!['scanning', 'duplicate', 'ready', 'connecting', 'review'].includes(next.status)) {
      await this.end(['connected', 'closed', 'denied', 'expired'].includes(next.status) ? next.status : 'failed');
      return;
    }
    this.deadline = Math.min(this.deadline, next.expires_at_ms);
    if (!(this.deadline > Date.now())) {
      await this.end('expired');
      return;
    }
    this.label = next.label;
    if (next.status === 'ready') this.options = choices(next);
    else if (this.options.length) this.options = [];
    this.status = next.status === 'ready' && !this.options.length ? 'duplicate' : next.status;
    if (this.status !== 'review') {
      if (this.review) await this.end('failed', '核对请求已失效。请重新搜索。');
      return;
    }
    this.notice = '';
    if (!next.peer_id) throw new Error('conflict');
    if (this.voted) return;

    // Proof can precede publication of the LAN request. Pin the first
    // complete review for this window. Never replace it under a pressed button.
    const state = await this.session.snapshot(true);
    if (this.disposed || next.window !== this.token) return;
    const live = state?.devices?.find((d: Device) => d.id === next.peer_id);
    if (this.review && live?.lan_request_sent && this.review.lan_request_id === live.lan_request_id &&
      this.review.fingerprint === live.fingerprint) {
      this.voted = true;
      return;
    }
    if (this.review && (!live || !sameReview(this.review, live))) {
      await this.end('failed', '设备或授权范围已更改。请重新搜索并核对指纹。');
      return;
    }
    if (!live?.lan_request_id || !live.fingerprint) return;
    if (!this.review) this.review = live;
    if (live.lan_request_sent) this.voted = true;
  }

  private select(peer: Choice): void {
    const token = peer.window;
    this.enqueue(async () => {
      if (!token || token !== this.token) return;
      if (this.status !== 'ready' || !this.options.some((p: Choice) =>
        p.handle === peer.handle && p.label === peer.label)) {
        if (this.status === 'ready' || this.status === 'scanning') this.notice = '设备列表已更新，请重新选择。';
        return;
      }
      if (!(this.deadline > Date.now())) {
        await this.end('expired');
        return;
      }
      this.notice = '';
      let next: Discovery;
      try {
        next = await this.session.nearby('select', token, peer.handle);
      } catch (e) {
        if (this.disposed) return;
        if ((e as Error).message !== 'conflict') throw new Error('unavailable');
        // A concurrent incoming proof may already own the window.
        next = await this.session.nearby('status', token);
        if (!this.disposed && (next.status === 'ready' || next.status === 'scanning')) {
          this.notice = '所选设备已变化，请重新选择。';
        }
      }
      await this.apply(next);
    }, '无法连接所选设备。请重新搜索。');
  }

  private decide(token: string, peer: Device, allow: boolean): void {
    const both = allow && this.both && offersScope(peer);
    this.enqueue(async () => {
      if (!token || token !== this.token || this.status !== 'review' || this.voted || !this.review ||
        !peer.lan_request_id || !peer.fingerprint || peer.lan_request_sent || !sameReview(peer, this.review)) return;
      if (!(this.deadline > Date.now())) {
        await this.end('expired');
        return;
      }
      await this.session.decide(peer, allow, both);
      if (this.disposed || token !== this.token) return;
      if (!allow) this.dismiss();
      else this.voted = true;
    }, allow ? '无法确认批准结果。请检查设备状态后重新搜索。' : '无法确认拒绝结果。请检查设备状态后重新搜索。');
  }

  private message(): string {
    switch (this.status) {
      case 'connected': return '已连接';
      case 'ready': return this.working ? '正在连接所选设备…' : '选择另一台设备上显示的标识';
      case 'scanning': return '正在搜索同一局域网内的设备…';
      case 'connecting': return '正在建立连接…';
      case 'duplicate': return '发现重复标识，暂时无法选择。请重新搜索。';
      case 'review':
        if (this.voted) return '等待对方批准';
        if (!this.review) return '正在获取核对请求…';
        return this.working ? '正在提交选择…' : '请在两台设备上核对指纹';
      case 'expired': return '搜索已过期。请重新搜索。';
      case 'closed': return '搜索已关闭。';
      case 'denied': return '附近设备不可用。请检查局域网连接，或使用配对码或二维码。';
      default: return this.notice || '附近设备连接失败。请重新搜索。';
    }
  }

  @Builder
  private decision(token: string, peer: Device) {
    if (offersScope(peer)) {
      Row() {
        Text('同时允许跨网络同步').fontSize(15).fontColor(ink).layoutWeight(1)
        Toggle({ type: ToggleType.Switch, isOn: this.both }).enabled(!this.working)
          .accessibilityText('同时允许跨网络同步')
          .onChange((on: boolean) => { if (!this.working && this.token === token && !this.voted) this.both = on; })
      }.width('100%')
    }
    Button(this.both && offersScope(peer) ? '批准两种连接' : '批准局域网连接')
      .id('nearby-approve').width('100%').fontColor(bg).backgroundColor(blue).enabled(!this.working)
      .onClick(() => this.decide(token, peer, true))
    Button('拒绝').id('nearby-reject').width('100%').backgroundColor(soft).fontColor(blue)
      .enabled(!this.working).onClick(() => this.decide(token, peer, false))
  }

  build() {
    Scroll() {
      Column({ space: 15 }) {
        Row() {
          Text('附近设备').fontSize(20).fontWeight(FontWeight.Bold).fontColor(ink).layoutWeight(1)
          Button('关闭').id('nearby-close').fontColor(blue).backgroundColor(soft).onClick(() => this.dismiss())
        }.width('100%')
        if (this.label) {
          Text('本机标识 · ' + this.label).fontSize(17).fontColor(ink)
        }
        Text(this.message()).id('nearby-status').fontSize(15).fontColor(this.status === 'failed' ? red : subtle)
        if (this.notice && this.status !== 'failed') {
          Text(this.notice).id('nearby-notice').fontSize(15).fontColor(red)
        }
        ForEach(this.options, (peer: Choice) => {
          Button(peer.label).backgroundColor(soft).fontColor(blue).width('100%')
            .enabled(!this.working).onClick(() => this.select(peer))
        }, (peer: Choice) => peer.handle + '/' + peer.label)
        if (this.review) {
          Text(deviceName(this.review)).fontColor(ink).fontSize(18)
          Text(this.review.fingerprint).fontFamily('monospace').fontColor(ink).wordBreak(WordBreak.BREAK_ALL)
          if (this.status === 'review' && !this.voted && !this.review.lan_request_sent) {
            this.decision(this.token, this.review)
          }
        }
        if (['duplicate', 'failed', 'denied', 'expired', 'closed'].includes(this.status)) {
          Button('重新搜索').id('nearby-retry').width('100%').fontColor(blue).backgroundColor(soft)
            .enabled(!this.working).onClick(() => this.start())
        }
      }.alignItems(HorizontalAlign.Start).width('100%').padding(18).backgroundColor(card).borderRadius(18)
    }.align(Alignment.Top).width('100%').layoutWeight(1).padding({ left: 16, right: 16 })
  }
}
