import { Binding, Device, deviceName, Discovery, offersScope, Peer } from './Engine';
import { FingerprintReview } from './Devices';
import { runtime } from './Provider';
import { card, blue, DividerRow, Explanation, Glyph, green, ink, red, soft, subtle, Tile } from './Components';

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
  @BuilderParam methods: () => void;
  @Link title: string;
  @Prop @Watch('visibilityChanged') closing: boolean = false;
  onStop: () => void = () => {};
  onClose: () => void = () => {};
  @StorageProp('foreground') @Watch('visibilityChanged') foreground: boolean = false;
  @StorageProp('nearbyOpen') @Watch('visibilityChanged') nearbyOpen: boolean = false;
  @State @Watch('updateTitle') private status: string = 'scanning';
  @State private label: string = '';
  @State private options: Choice[] = [];
  @State private review: Device | null = null;
  @State @Watch('updateTitle') private voted: boolean = false;
  @State private working: boolean = false;
  @State private notice: string = '';
  private session = runtime;
  private token: string = '';
  private deadline: number = 0;
  private timer: number = -1;
  private disposed: boolean = false;
  private queue: Promise<void> = Promise.resolve();

  private updateTitle(): void {
    if (this.disposed) return;
    this.title = this.status === 'review' ? (this.voted ? '等待对方确认' : '核对配对指纹') :
      this.status === 'connected' ? '已连接' : '';
  }

  aboutToAppear(): void {
    this.updateTitle();
    if (this.foreground && this.nearbyOpen && !this.closing) this.start();
  }

  private visibilityChanged(): void {
    if (!this.foreground || !this.nearbyOpen || this.closing) this.retire();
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
    if (this.status === 'review') this.onClose();
    else this.onStop();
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

  private decide(token: string, peer: Device, allow: boolean, local: boolean = false): void {
    const both = allow && !local && offersScope(peer);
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
      case 'ready': return this.working ? '正在连接所选设备…' : '选择另一台设备上显示的标识。';
      case 'scanning': return '正在搜索附近设备…';
      case 'connecting': return '正在建立连接…';
      case 'duplicate': return '发现重复标识，暂时无法选择。请重新搜索。';
      case 'review': return '正在获取核对请求…';
      case 'expired': return '搜索已过期。请重新搜索。';
      case 'closed': return '搜索已关闭。';
      case 'denied': return '附近设备不可用。请检查局域网连接，或使用配对码或二维码。';
      default: return this.notice || '附近设备连接失败。请重新搜索。';
    }
  }

  @Builder
  private heading() {
    Row({ space: 8 }) {
      Text('附近设备').fontSize(14).fontWeight(FontWeight.Medium).fontColor(subtle)
        .layoutWeight(1).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
      if (this.label) {
        Row({ space: 6 }) {
          Text('本机').fontSize(12).fontColor(subtle)
          Text(this.label).fontSize(15).fontWeight(FontWeight.Bold).fontColor(ink)
            .letterSpacing(1).id('nearby-label')
        }.padding({ left: 11, right: 10, top: 5, bottom: 5 }).backgroundColor(card).borderRadius(24)
          .accessibilityGroup(true).accessibilityText('本机临时标识 ' + this.label)
      }
    }.width('100%').height(44).padding({ left: 14, right: 6 }).margin({ top: 10 })
  }

  @Builder
  private candidates() {
    Column() {
      ForEach(this.options, (peer: Choice, index: number) => {
        if (index) { DividerRow(59) }
        Row({ space: 12 }) {
          Tile($r('app.media.ic_monitor_smartphone'), blue, 32, false)
          Text(peer.label).fontWeight(FontWeight.Medium).fontSize(20).letterSpacing(2).fontColor(ink).layoutWeight(1)
          Button('连接').fontSize(14).height(36).fontColor(blue).backgroundColor(soft)
            .accessibilityText('连接设备 ' + peer.label).enabled(!this.working)
            .responseRegion({ x: 0, y: -4, width: '100%', height: 44 })
            .id('nearby-connect-' + index).onClick(() => this.select(peer))
        }.width('100%').padding({ left: 15, right: 12, top: 11, bottom: 11 })
      }, (peer: Choice) => peer.window + '/' + peer.handle + '/' + peer.label)
    }.width('100%').backgroundColor(card).borderRadius(22)
    Row() {
      Text(this.message()).fontColor(subtle).fontSize(13).layoutWeight(1)
      this.stopButton()
    }.padding({ left: 14, right: 4 }).width('100%')
  }

  @Builder
  private stopButton() {
    Button('停止').fontColor(blue).backgroundColor(Color.Transparent).fontSize(14)
      .height(44).padding({ left: 10, right: 10 }).id('nearby-close').accessibilityText('停止搜索附近设备')
      .enabled(!this.working).onClick(() => this.dismiss())
  }

  @Builder
  private discovery() {
    this.heading()
    if (this.status === 'ready') {
      this.candidates()
    } else if (this.status === 'scanning') {
      Row({ space: 12 }) {
        Stack() { LoadingProgress().width(24).height(24).color(blue) }.width(32)
        Column({ space: 4 }) {
          Text(this.message()).fontSize(16).fontColor(ink).fontWeight(FontWeight.Medium)
          Text('在另一台设备上也打开“添加设备”').fontSize(13).lineHeight(18).fontColor(subtle)
        }.layoutWeight(1).alignItems(HorizontalAlign.Start)
        this.stopButton()
      }.padding({ left: 15, right: 5, top: 14, bottom: 14 }).width('100%').backgroundColor(card).borderRadius(22)
      Explanation('两台设备需连接同一局域网。对方可点选本机临时标识发起连接。')
    } else {
      Row({ space: 10 }) {
        Tile($r('app.media.ic_radio'), subtle, 32, false)
        Text(this.message()).fontSize(14).lineHeight(20)
          .fontColor(this.status === 'failed' ? red : subtle).layoutWeight(1)
        Button('重新搜索').id('nearby-retry').height(44).fontSize(14).padding({ left: 10, right: 10 })
          .fontColor(blue).backgroundColor(soft).enabled(!this.working).onClick(() => this.start())
      }.width('100%').padding(14).backgroundColor(card).borderRadius(22)
    }
    if (this.notice && this.status !== 'failed') {
      Text(this.notice).id('nearby-notice').fontSize(14).fontColor(red).padding(10)
    }
  }

  @Builder
  private identity(token: string, peer: Device) {
    FingerprintReview({ peer: peer, busy: this.working, detailed: true,
      waiting: this.voted || !!peer.lan_request_sent, closeWhileWaiting: true,
      allow: (shown: Device, local: boolean) => this.decide(token, shown, true, local),
      reject: (shown: Device) => this.decide(token, shown, false),
      close: () => this.dismiss() })
  }

  build() {
    Column() {
      if (this.status === 'review' && this.review) {
        this.identity(this.token, this.review)
      } else if (['connecting', 'review', 'connected'].includes(this.status)) {
        Column({ space: 16 }) {
          if (this.status === 'connected') { Glyph($r('app.media.ic_check'), 32, green) }
          else { LoadingProgress().width(30).height(30).color(blue) }
          Text(this.message()).id('nearby-progress').fontSize(17).fontColor(ink).fontWeight(FontWeight.Medium)
          if (this.review) {
            Text(deviceName(this.review)).fontColor(subtle).fontSize(16)
          }
        }.width('100%').layoutWeight(1).justifyContent(FlexAlign.Center)
      } else {
        Scroll() {
          Column() {
            this.methods()
            Column() { this.discovery() }.id('nearby-status').width('100%')
            if (this.review) {
              Text(deviceName(this.review)).fontColor(ink).fontSize(16)
              Text(this.review.fingerprint).fontFamily('monospace').fontColor(subtle).wordBreak(WordBreak.BREAK_ALL)
            }
          }.width('100%')
        }.width('100%').layoutWeight(1).align(Alignment.Top).scrollBar(BarState.Auto)
      }
    }.width('100%').layoutWeight(1).id('nearby')
  }
}
