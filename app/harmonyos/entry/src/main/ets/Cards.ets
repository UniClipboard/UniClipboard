import { Device, deviceName, Item, Part, Operation, Transfer } from './Engine';
import { runtime } from './Provider';
import { card, blue, bytes, DividerRow, Glyph, ink, red, soft, subtle, Tile } from './Components';

export function dateGroup(ms: number): string {
  const date = new Date(ms);
  const today = new Date();
  if (today.toDateString() === date.toDateString()) return '今天';
  today.setDate(today.getDate() - 1);
  if (today.toDateString() === date.toDateString()) return '昨天';
  return (date.getMonth() + 1).toString() + '月' + date.getDate() + '日';
}

function when(ms: number): string {
  const minutes = Math.max(0, Math.floor((Date.now() - ms) / 60000));
  if (minutes < 1) return '刚刚';
  if (minutes < 60) return minutes + ' 分钟前';
  if (minutes < 1440) return Math.floor(minutes / 60) + ' 小时前';
  return Math.floor(minutes / 1440) + ' 天前';
}

export function activeTransfers(ops: Operation[]): Transfer[] {
  const jobs: Transfer[] = [];
  ops.forEach((op: Operation) => {
    const active = op.targets?.find((t: Transfer) => t.state === 'sending');
    if (active) {
      let sent = 0;
      let total = 0;
      (op.targets ?? []).forEach((target: Transfer) => {
        const limit = target.progress?.total_bytes ?? 0;
        total += limit;
        sent += Math.min(limit, target.progress?.bytes_sent ?? 0);
      });
      jobs.push({ state: 'sending', peer_id: active.peer_id, progress: { bytes_sent: sent, total_bytes: total } });
    }
  });
  ops.forEach((op: Operation) => {
    if (op.receive?.state === 'receiving') jobs.push(op.receive);
  });
  return jobs;
}

export function percent(t: Transfer): number {
  const p = t.progress;
  if (!p?.total_bytes) return 0;
  return Math.min(100, Math.round((p.bytes_received ?? p.bytes_sent ?? 0) / p.total_bytes * 100));
}

export function transferSummary(jobs: Transfer[]): string {
  const mean = jobs.reduce((sum: number, job: Transfer) => sum + percent(job), 0) / jobs.length;
  return jobs.length + ' 项传输进行中 · ' + Math.round(mean) + '%';
}

export function transferDetail(jobs: Transfer[]): string {
  return jobs.slice(0, 2).map((job: Transfer) => (job.state === 'sending' ? '↑ 发送 ' : '↓ 接收 ') +
    percent(job) + '%').join(' · ');
}

export function titleOf(item: Item, text: string, files: Part[]): string {
  if (item.kind === 'text') return text.split('\n')[0].replace(/^https?:\/\//, '');
  return files[0]?.name ?? (item.kind === 'image' ? '图片' : item.kind === 'directory' ? '文件夹' : '文件');
}

function subline(item: Item, text: string): string {
  if (item.kind === 'text') return text.split('\n').slice(1).join(' ');
  return (item.kind === 'directory' ? '归档 · ' : '') + bytes(item.total_bytes);
}

@Builder
export function KindIcon(kind: string, text: string) {
  if (kind === 'image') {
    Tile($r('app.media.ic_image'), '#21BD5A', 34, false)
  } else if (kind === 'directory') {
    Tile($r('app.media.ic_layers'), '#AF52DE', 34, false)
  } else if (kind !== 'text') {
    Tile($r('app.media.ic_file'), '#FF9500', 34, false)
  } else if (/^https?:\/\//.test(text)) {
    Tile($r('app.media.ic_link'), '#23A8ED', 34, false)
  } else {
    Tile($r('app.media.ic_type'), blue, 34, false)
  }
}

export interface CardPreview {
  text: string;
  thumbnail: ResourceStr;
  files: Part[];
  truncated: boolean;
}

// A single page owns these short previews. Queue only one speculative read
// at the bridge at a time so taps never wait behind a screen of hidden rows.
export class HistoryPreviews {
  private cache: Map<string, CardPreview> = new Map();
  private tail: Promise<void> = Promise.resolve();
  private epoch: number = 0;

  clear(): void {
    this.cache.clear();
    this.epoch++;
  }

  private key(item: Item): string { return item.id + ':' + item.revision; }

  peek(item: Item): CardPreview | undefined {
    return this.cache.get(this.key(item));
  }

  row(item: Item, current: () => boolean): Promise<CardPreview | undefined> {
    const task = this.tail.then(async (): Promise<CardPreview | undefined> => {
      if (!current()) return undefined;
      return this.read(item, false);
    });
    this.tail = task.then(() => {}).catch(() => {});
    return task;
  }

  async read(item: Item, full: boolean): Promise<CardPreview> {
    const key = this.key(item);
    const saved = this.cache.get(key);
    if (saved && !(full && saved.truncated)) return saved;
    const epoch = this.epoch;
    const data: CardPreview = { text: '', thumbnail: '', files: [], truncated: false };
    if (item.kind === 'text') {
      const value = await runtime.preview(item.id, full);
      data.text = value.text;
      data.truncated = value.truncated;
    } else {
      if (item.kind === 'image') data.thumbnail = await runtime.image(item.id);
      data.files = (await runtime.files(item.id)) ?? [];
    }
    if (epoch === this.epoch && !(full && item.kind === 'text')) {
      if (this.cache.size >= 32) this.cache.delete(this.cache.keys().next().value);
      this.cache.set(key, data);
    }
    return data;
  }
}

@Observed
export class HistoryRow {
  item: Item;
  index: number = 0;
  first: boolean = true;
  last: boolean = true;
  constructor(item: Item) { this.item = item; }
}

// Keep one observable row per record. A page append changes only the
// previous group boundary and the appended rows, never existing identities.
export class HistoryFeed implements IDataSource {
  private rows: HistoryRow[] = [];
  private listeners: Set<DataChangeListener> = new Set();
  totalCount(): number { return this.rows.length; }
  getData(index: number): HistoryRow { return this.rows[index]; }
  find(id: string): Item | undefined { return this.rows.find((r: HistoryRow) => r.item.id === id)?.item; }
  registerDataChangeListener(l: DataChangeListener): void { this.listeners.add(l); }
  unregisterDataChangeListener(l: DataChangeListener): void { this.listeners.delete(l); }

  update(items: Item[], append: boolean): void {
    const existing = new Map<string, HistoryRow>();
    this.rows.forEach((r: HistoryRow) => existing.set(r.item.id, r));
    const seen = append ? new Set<string>(existing.keys()) : new Set<string>();
    const next: HistoryRow[] = append ? this.rows : [];
    const start = next.length;
    for (const item of items) {
      if (seen.has(item.id)) continue;
      seen.add(item.id);
      const row = existing.get(item.id) ?? new HistoryRow(item);
      const previous = next[next.length - 1];
      row.item = item;
      row.index = next.length;
      row.first = !previous || dateGroup(previous.item.last_seen_at_ms) !== dateGroup(item.last_seen_at_ms);
      if (previous) previous.last = row.first;
      next.push(row);
    }
    if (next.length) next[next.length - 1].last = true;
    this.rows = next;
    this.listeners.forEach((l: DataChangeListener) => {
      if (!append) l.onDataReloaded();
      else for (let i = start; i < next.length; i++) l.onDataAdd(i);
    });
  }
}

@Component
export struct HistoryCard {
  @ObjectLink @Watch('load') row: HistoryRow;
  @Prop peers: Device[];
  @Require previews?: HistoryPreviews;
  onOpen: (item: Item, menu: boolean) => void = () => {};
  onCopy: (item: Item) => void = () => {};
  @State private text: string = '';
  @State private thumbnail: ResourceStr = '';
  @State private files: Part[] = [];
  @State private failed: boolean = false;
  private generation: number = 0;
  private loadedKey: string = '';

  aboutToAppear(): void { this.load(); }
  aboutToDisappear(): void {
    this.generation++;
    this.loadedKey = '';
  }

  private async load(): Promise<void> {
    const item = this.row.item;
    const key = item.id + ':' + item.revision;
    if (key === this.loadedKey && !this.failed) return;
    this.loadedKey = key;
    const generation = ++this.generation;
    this.failed = false;
    try {
      let data = this.previews!.peek(item);
      if (!data) {
        this.text = '';
        this.thumbnail = '';
        this.files = [];
        data = await this.previews!.row(item, () => generation === this.generation);
      }
      if (!data || generation !== this.generation) return;
      this.text = data.text;
      this.thumbnail = data.thumbnail;
      this.files = data.files;
    } catch {
      if (generation === this.generation) this.failed = true;
    }
  }

  private meta(): string {
    const source = this.peers.find((p: Device) => p.id === this.row.item.origin.device_id);
    const name = source ? deviceName(source) : this.row.item.source_application?.name ?? '本机';
    return name + ' · ' + when(this.row.item.last_seen_at_ms);
  }

  build() {
    Column() {
      if (this.row.first) {
        Text(dateGroup(this.row.item.last_seen_at_ms)).fontSize(14).fontWeight(FontWeight.Medium).fontColor(ink)
          .padding({ left: 14, bottom: 8, top: this.row.index ? 18 : 4 }).width('100%')
      }
      this.card()
    }.width('100%').id('history-row-' + this.row.index)
  }

  @Builder
  private card() {
    Column() {
      Row({ space: 12 }) {
        KindIcon(this.row.item.kind, this.text)
        Column({ space: 3 }) {
          Text(this.failed ? '无法加载预览' : (titleOf(this.row.item, this.text, this.files) || '正在加载…'))
            .fontColor(ink).fontSize(15).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          if (subline(this.row.item, this.text)) {
            Text(subline(this.row.item, this.text)).fontColor(this.row.item.kind === 'text' ? ink : subtle)
              .fontSize(this.row.item.kind === 'text' ? 15 : 12).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          Row({ space: 4 }) {
            if (this.row.item.tags?.includes('pinned')) {
              Glyph($r('app.media.ic_pin'), 12, '#FF9500')
            }
            Text(this.meta()).fontSize(12).fontColor(subtle).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }.layoutWeight(1).alignItems(HorizontalAlign.Start)
        if (this.row.item.kind === 'image' && !this.failed) {
          Image(this.thumbnail).width(46).height(46).objectFit(ImageFit.Cover)
            .borderRadius(10).id('history-image')
        }
        if (this.row.item.sync_state === 'sent' || this.row.item.sync_state === 'failed' || this.row.item.sync_state === 'pending') {
          Text(this.row.item.sync_state === 'sent' ? '已发送' : this.row.item.sync_state === 'pending' ? '发送中' : '未发送')
            .fontSize(11).fontColor(this.row.item.sync_state === 'failed' ? red : subtle)
        }
      }.width('100%').constraintSize({ minHeight: 66 }).padding({ left: 14, right: 14, top: 10, bottom: 10 })
      if (!this.row.last) { DividerRow(60) }
    }.width('100%').backgroundColor(card).borderRadius({
      topLeft: this.row.first ? 22 : 0, topRight: this.row.first ? 22 : 0,
      bottomLeft: this.row.last ? 22 : 0, bottomRight: this.row.last ? 22 : 0
    }).clickEffect({ level: ClickEffectLevel.LIGHT })
      .accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.BUTTON)
      .gesture(GestureGroup(GestureMode.Exclusive,
        LongPressGesture({ duration: 480 }).onAction(() => this.onOpen(this.row.item, true)),
        TapGesture({ count: 2, distanceThreshold: 10 }).onAction(() => {
          if (this.row.item.kind === 'text') this.onCopy(this.row.item);
          else this.onOpen(this.row.item, false);
        }),
        TapGesture({ distanceThreshold: 10 }).onAction(() => this.onOpen(this.row.item, false))
      ))
  }
}

const transferLabels: Record<string, string> = {
  'queued': '等待发送', 'sending': '发送中', 'receiving': '接收中', 'sent': '已发送', 'committed': '已接收',
  'failed': '传输失败', 'discarded': '已丢弃', 'interrupted': '已中断', 'superseded': '已被新任务替代'
};

export function retryable(operations: Operation[], failed: Operation, peer: string): boolean {
  if (!failed.history_id || !peer) return false;
  return !operations.some((op: Operation) => op.id !== failed.id && op.history_id === failed.history_id &&
    (op.updated_at_ms ?? 0) >= (failed.updated_at_ms ?? 0) &&
    !!op.targets?.some((t: Transfer) => t.peer_id === peer));
}

@Component
export struct TransferList {
  @Prop operations: Operation[];
  @Prop busy: boolean;
  retry: (operation: Operation, peer: string) => void = () => {};
  @Prop peers: Device[];

  private peer(id: string): string {
    const device = this.peers.find((d: Device) => d.id === id);
    return device ? deviceName(device) : '其他设备';
  }

  @Builder
  private transfer(job: Transfer, incoming: boolean, operation: Operation) {
    Column({ space: 8 }) {
      Row({ space: 8 }) {
        Text((incoming ? '来自 ' : '发往 ') + this.peer(job.peer_id)).fontSize(15).fontColor(ink)
          .layoutWeight(1).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(transferLabels[job.state] ?? '状态待确认').fontSize(14)
          .fontColor(job.state === 'failed' || job.state === 'interrupted' ? red : subtle)
      }.width('100%')
      if (!incoming && (job.state === 'failed' || job.state === 'interrupted') && retryable(this.operations, operation, job.peer_id)) {
        Button('查看并重试').id('review-retry').height(44).fontColor(blue).backgroundColor(soft)
          .enabled(!this.busy).onClick(() => this.retry(operation, job.peer_id))
      }
      if (job.state === 'sending' || job.state === 'receiving') {
        if (job.progress?.total_bytes) {
          Row({ space: 10 }) {
            Progress({ value: percent(job), total: 100, type: ProgressType.Linear }).layoutWeight(1).color(blue)
            Text(percent(job) + '%').fontSize(13).fontColor(ink)
          }.width('100%')
        } else {
          LoadingProgress().width(20).height(20).color(blue)
        }
      }
    }.width('100%').backgroundColor(card).padding(16).borderRadius(18)
  }

  build() {
    Column({ space: 10 }) {
      if (!this.operations.some((op: Operation) => !!op.receive || !!op.targets?.length)) {
        Text('暂无传输任务').id('transfers-empty').fontSize(16).fontColor(subtle).padding(24)
      }
      ForEach(this.operations, (op: Operation) => {
        if (op.receive) { this.transfer(op.receive, true, op) }
        ForEach(op.targets ?? [], (target: Transfer) => { this.transfer(target, false, op) })
      })
    }.width('100%')
  }
}
