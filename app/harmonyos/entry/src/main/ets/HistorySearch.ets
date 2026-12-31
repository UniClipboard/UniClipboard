import { KeyboardAvoidMode } from '@kit.ArkUI';
import { accessibility } from '@kit.AccessibilityKit';
import { util } from '@kit.ArkTS';
import { Device, Item, Part, SearchHit, SearchQuery, SearchSource } from './Engine';
import { runtime } from './Provider';
import { HistoryFeed } from './Cards';
import { webDomain } from './RecordContent';
import { bg, blue, card, dockSurface, Glyph, ink, subtle } from './Components';
import { PULL_TO_DISMISS_DISTANCE } from './shared/pullToDismiss';

interface Choice { key: string; label: string; icon?: Resource; tint?: ResourceColor }
const kinds: Choice[] = [
  { key: 'text', label: '文本', icon: $r('app.media.ic_type'), tint: blue },
  { key: 'url', label: '链接', icon: $r('app.media.ic_link'), tint: '#1BA6D9' },
  { key: 'image', label: '图片', icon: $r('app.media.ic_image'), tint: '#21BD5A' },
  { key: 'file', label: '文件', icon: $r('app.media.ic_file'), tint: '#FF9500' },
  { key: 'group', label: '归档', icon: $r('app.media.ic_layers'), tint: '#AC4EE1' }
];
const dates: Choice[] = [
  { key: 'today', label: '今天' }, { key: 'yesterday', label: '昨天' }, { key: 'week', label: '近 7 天' }
];
const sources: Choice[] = [
  { key: 'local', label: '本机', icon: $r('app.media.ic_smartphone') },
  { key: 'remote', label: '其他设备', icon: $r('app.media.ic_laptop') }
];

function midnight(now: number, days: number): number {
  const day = new Date(now);
  day.setDate(day.getDate() + days);
  return day.setHours(0, 0, 0, 0);
}

function types(kind: string): string[] {
  switch (kind) {
    case 'text':
    case 'url': return ['text', 'richtext'];
    case 'image': return ['image'];
    case 'file': return ['files'];
    case 'group': return ['files', 'directory', 'directory_reference'];
    default: return [];
  }
}

// Engine owns the search index. Only display distinctions absent from its
// type system are resolved on the returned page, without reading payloads.
function matchesDisplay(hit: SearchHit, kind: string): boolean {
  if (kind === 'url') return !!webDomain(hit.preview.text);
  if (kind !== 'group' && kind !== 'file') return true;
  const group = hit.item.kind.startsWith('directory') ||
    hit.item.parts.filter((part: Part) => part.kind === 'file').length > 1;
  return kind === 'group' ? group : !group;
}

@Component
export struct HistorySearch {
  @StorageProp('historyLayout') layout: string = 'grid';
  @StorageProp('foreground') @Watch('onVisibility') foreground: boolean = true;
  @Consume('historySelecting') selecting: boolean;
  @Consume('historyChecked') checked: string[];
  @Prop @Watch('revisionChanged') revision: string;
  @Prop peers: Device[];
  @Prop @Watch('onCovered') covered: boolean = false;
  @Require results?: HistoryFeed;
  @Require scroller?: ListScroller;
  @BuilderParam rows: () => void;
  @BuilderParam selectionHeader: () => void;
  onExit: () => void = () => {};
  @State private keyword: string = '';
  @State private kind: string = '';
  @State private day: string = '';
  @State private source: string = '';
  @State private tag: string = '';
  @State private tags: Choice[] = [];
  @State private total: number = 0;
  @State private more: boolean = false;
  @State private loading: boolean = false;
  @State private error: string = '';
  @State private compact: boolean = false;
  @State private pulling: boolean = false;
  @State private pull: number = 0;
  @State private narrow: boolean = false;
  private controller = new TextInputController();
  private focusedOnce: boolean = false;
  private bar = new Scroller();
  @State private tagError: boolean = false;
  private keyboardMode: KeyboardAvoidMode = KeyboardAvoidMode.OFFSET;
  private next: string = '';
  private request?: SearchQuery;
  private epoch: number = 0;
  private tagEpoch: number = 0;
  private timer: number = -1;
  private closed: boolean = false;
  private reduced: boolean = false;

  aboutToAppear(): void {
    this.reduced = accessibility.isAnimationReduceEnabledSync();
    this.keyboardMode = this.getUIContext().getKeyboardAvoidMode();
    this.getUIContext().setKeyboardAvoidMode(KeyboardAvoidMode.RESIZE);
    this.refreshTags();
  }

  aboutToDisappear(): void {
    this.retire();
    this.getUIContext().setKeyboardAvoidMode(this.keyboardMode);
  }

  private retire(): void {
    this.closed = true;
    this.epoch++;
    this.tagEpoch++;
    clearTimeout(this.timer);
  }

  private exit(): void {
    if (this.closed || this.selecting || this.covered) return;
    this.controller.stopEditing();
    this.retire();
    this.onExit();
  }

  private onCovered(): void {
    if (this.covered && !this.selecting) this.controller.stopEditing();
  }

  private onVisibility(): void {
    if (this.foreground) this.revisionChanged();
    else {
      clearTimeout(this.timer);
      this.epoch++;
      this.tagEpoch++;
    }
  }

  private revisionChanged(): void {
    if (this.closed || !this.foreground) return;
    this.refreshTags();
    if (this.active()) this.start(false, true);
  }

  private async refreshTags(): Promise<void> {
    const version = ++this.tagEpoch;
    try {
      const names = await runtime.historyTags();
      if (version !== this.tagEpoch) return;
      this.tagError = false;
      this.tags = names.map((name: string): Choice => { return { key: name, label: name }; });
    } catch {
      // A catalogue failure must not discard the current result or selection.
      if (version === this.tagEpoch) this.tagError = true;
    }
  }

  private filters(): boolean { return !!(this.kind || this.day || this.source || this.tag); }
  private active(): boolean { return !!this.keyword.trim() || this.filters(); }

  private plan(): SearchQuery {
    const terms = this.keyword.trim().split(/\s+/).filter((t: string) => t.length > 0);
    if (terms.length > 16) throw new Error('invalid_argument');
    const encoder = new util.TextEncoder();
    let size = 0;
    for (const term of terms) {
      const length = encoder.encodeInto(term).length;
      size += length;
      if (length > 4096 || size > 8192 || term.includes('\0')) throw new Error('invalid_argument');
    }
    const origins: SearchSource[] = [];
    if (this.source === 'local') origins.push({ kind: 'local' }, { kind: 'migration' });
    // The API accepts at most 64 sources, including external. Never truncate
    // a longer device list. In that case filter returned origins per page.
    if (this.source === 'remote' && this.peers.length <= 63) {
      this.peers.forEach((peer: Device) => origins.push({ kind: 'device', device_id: peer.id }));
      origins.push({ kind: 'external' });
    }
    const query: SearchQuery = {
      text_terms: terms, types: types(this.kind), tags: this.tag ? [this.tag] : [], sources: origins
    };
    if (this.day) {
      const now = Date.now();
      query.created_from_ms = midnight(now, this.day === 'week' ? -6 : this.day === 'yesterday' ? -1 : 0);
      query.created_before_ms = midnight(now, this.day === 'yesterday' ? 0 : 1);
    }
    return query;
  }

  private start(typing: boolean, refresh: boolean = false): void {
    clearTimeout(this.timer);
    const epoch = ++this.epoch;
    this.next = '';
    this.more = false;
    this.error = '';
    if (!refresh) {
      this.results!.update([], false);
      this.total = 0;
    }
    this.loading = this.active();
    if (!this.loading) return;
    this.timer = setTimeout(() => {
      if (this.closed || this.epoch !== epoch) return;
      this.load(false);
    }, typing ? 140 : 0);
  }

  private async load(append: boolean): Promise<void> {
    if (this.closed || !this.foreground || (append && (!this.next || this.loading))) return;
    this.loading = true;
    this.error = '';
    const epoch = this.epoch;
    try {
      if (!append) this.request = this.plan();
      const query = this.request!;
      let cursor = append ? this.next : '';
      const items: Item[] = [];
      const snippets = new Map<string, string>();
      const retain = append ? 0 : this.total;
      // Keep looking through sparse URL or archive pages. Bound automatic
      // work per interaction even when there are no displayable matches.
      let pages = 0;
      do {
        const page = await runtime.search(query, cursor);
        if (epoch !== this.epoch) return;
        for (const hit of page.hits ?? []) {
          if (this.source === 'remote' && !['remote_device', 'external'].includes(hit.item.origin.kind)) continue;
          if (!matchesDisplay(hit, this.kind)) continue;
          items.push(hit.item);
          if (hit.item.kind === 'text' && hit.preview.text) snippets.set(hit.item.id, hit.preview.text);
        }
        if (page.next_cursor && page.next_cursor === cursor) throw new Error('conflict');
        cursor = page.next_cursor ?? '';
        pages++;
      } while (cursor && (!items.length || items.length < retain) && pages < 4);
      this.results!.update(items, append, snippets);
      this.total = this.results!.totalCount();
      this.next = cursor;
      this.more = !!cursor;
      if (this.selecting) this.checked = this.checked.filter((id: string) => !!this.results!.find(id));
    } catch (e) {
      if (epoch !== this.epoch) return;
      this.error = (e as Error).message === 'invalid_argument' ? '请缩短关键词，最多可输入 16 个搜索词' : '暂时无法搜索，请重试';
    } finally {
      if (epoch === this.epoch) this.loading = false;
    }
  }

  private value(field: string): string {
    if (field === 'kind') return this.kind;
    if (field === 'date') return this.day;
    if (field === 'source') return this.source;
    return this.tag;
  }

  private pick(field: string, value: string): void {
    if (this.closed) return;
    this.controller.stopEditing();
    if (field === 'kind') this.kind = value;
    else if (field === 'date') this.day = value;
    else if (field === 'source') this.source = value;
    else this.tag = value;
    this.start(false);
  }

  private clearFilters(): void {
    this.bar.scrollEdge(Edge.Start);
    this.kind = '';
    this.day = '';
    this.source = '';
    this.tag = '';
    this.start(false);
  }

  private choices(field: string): Choice[] {
    if (field === 'kind') return kinds;
    if (field === 'date') return dates;
    if (field === 'source') return sources;
    return this.tags;
  }

  private dense(): boolean {
    return this.narrow && [this.kind, this.day, this.source, this.tag].filter((field: string) => !!field).length > 1;
  }

  private title(field: string, label: string): string {
    const value = this.value(field);
    if (!value) return label;
    return this.choices(field).find((c: Choice) => c.key === value)?.label ?? value;
  }

  @Builder
  private heading(label: string) {
    Text(label).width('100%').fontSize(13).fontColor(subtle).fontWeight(FontWeight.Medium)
      .padding({ top: this.compact ? 9 : 21, bottom: this.compact ? 5 : 10, left: 4 })
  }

  @Builder
  private suggestionLine(field: string, choices: Choice[]) {
    Flex({ wrap: FlexWrap.Wrap }) {
      ForEach(choices, (choice: Choice) => {
        Button({ type: ButtonType.Capsule }) {
          Row({ space: 6 }) {
            if (choice.icon) { Glyph(choice.icon, 16, ink) }
            Text(choice.label).fontSize(15).fontWeight(FontWeight.Medium).fontColor(ink).maxLines(1)
          }
        }.height(38).padding({ left: 13, right: 13 }).margin({ right: 8, bottom: 5 }).backgroundColor(card)
          .id('shortcut-' + choice.key).accessibilityText(choice.label).onClick(() => this.pick(field, choice.key))
      }, (choice: Choice) => choice.key)
    }.width('100%')
  }

  @Builder
  private suggestions() {
    Scroll() {
      Column() {
        Text('建议').fontSize(22).fontWeight(FontWeight.Bold).fontColor(ink).margin({ left: 4 }).id('search-suggestions')
        this.heading('类型')
        Row({ space: 8 }) {
          ForEach(kinds.slice(0, 3), (choice: Choice) => { this.kindTile(choice) }, (choice: Choice) => choice.key)
        }.width('100%')
        Row({ space: 8 }) {
          ForEach(kinds.slice(3), (choice: Choice) => { this.kindTile(choice) }, (choice: Choice) => choice.key)
          Blank().layoutWeight(1)
        }.width('100%').margin({ top: 8 })
        this.heading('时间')
        this.suggestionLine('date', dates)
        this.heading('来源')
        this.suggestionLine('source', sources)
      }.width('100%').padding({ left: 16, right: 16, top: this.compact ? 8 : 13, bottom: this.compact ? 5 : 16 }).alignItems(HorizontalAlign.Start)
    }.height('100%').width('100%').align(Alignment.Top).scrollBar(BarState.Off)
      .onScrollStart(() => this.controller.stopEditing())
      .edgeEffect(EdgeEffect.Spring, { alwaysEnabled: true })
  }

  @Builder
  private kindTile(choice: Choice) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: 5 }) {
        Glyph(choice.icon!, 22, choice.tint!)
        Text(choice.label).fontSize(13).fontWeight(FontWeight.Medium).fontColor(ink).maxLines(1)
      }
    }.backgroundColor(card).borderRadius(16).height(this.compact ? 54 : 64).layoutWeight(1).padding(0)
      .id('shortcut-' + choice.key).accessibilityText(choice.label).onClick(() => this.pick('kind', choice.key))
  }

  @Builder
  private filterMenu(field: string, all: string) {
    Menu() {
      MenuItem({ content: all }).selected(!this.value(field)).selectIcon(true).id('option-' + field + '-all')
        .onClick(() => this.pick(field, ''))
      ForEach(this.choices(field), (choice: Choice, index: number) => {
        MenuItem({ content: choice.label }).selected(this.value(field) === choice.key).selectIcon(true)
          .id('option-' + field + '-' + (field === 'tag' ? index.toString() : choice.key))
          .onClick(() => this.pick(field, choice.key))
      }, (choice: Choice) => choice.key)
    }.width(232)
  }

  @Builder
  private pill(field: string, label: string, all: string) {
    Row({ space: this.dense() ? 3 : 5 }) {
      if (this.value(field)) {
        if (field === 'kind') {
          ForEach(kinds.filter((choice: Choice) => choice.key === this.kind), (choice: Choice) => {
            Glyph(choice.icon!, 12, bg)
          }, (choice: Choice) => choice.key)
        }
        else if (field === 'date') { Glyph($r('app.media.ic_clock'), 12, bg) }
        else if (field === 'tag') { Glyph($r('app.media.ic_tags'), 12, bg) }
        else if (this.source === 'local') { Glyph($r('app.media.ic_smartphone'), 12, bg) }
        else { Glyph($r('app.media.ic_laptop'), 12, bg) }
      }
      Text(this.title(field, label)).fontColor(this.value(field) ? bg : ink).fontSize(this.dense() ? 13 : 14)
        .fontWeight(FontWeight.Medium).maxLines(1).constraintSize({ maxWidth: 126 })
        .textOverflow({ overflow: TextOverflow.Ellipsis })
      if (this.value(field)) { Glyph($r('app.media.ic_chevron_down'), 12, bg) }
      else { Glyph($r('app.media.ic_chevron_down'), 12, subtle) }
    }.height(36).padding({ left: this.dense() ? 7 : 11, right: this.dense() ? 6 : 9 }).borderRadius(20)
      .backgroundColor(this.value(field) ? ink : dockSurface).id('filter-' + field)
      .clickEffect({ level: ClickEffectLevel.LIGHT }).accessibilityRole(AccessibilityRoleType.BUTTON)
      .accessibilityText(label + '，' + this.title(field, '全部')).accessibilitySelected(!!this.value(field))
      .bindMenu(this.filterMenu(field, all), { placement: Placement.BottomLeft,
        hapticFeedbackMode: HapticFeedbackMode.ENABLED, onWillAppear: () => this.controller.stopEditing() })
  }

  @Builder
  private filterBar() {
    Scroll(this.bar) {
      Row({ space: this.dense() ? 6 : 8 }) {
        this.pill('kind', '类型', '全部类型')
        this.pill('date', '时间', '不限时间')
        this.pill('source', '来源', '全部来源')
        if (this.tags.length || this.tag) { this.pill('tag', '标签', '全部标签') }
        if (this.tagError) {
          Button('重试加载标签').fontSize(13).height(36).fontColor(blue).backgroundColor(card)
            .onClick(() => this.refreshTags())
        }
      }.padding({ left: this.dense() ? 12 : 16, right: this.dense() ? 12 : 16 })
        .onAreaChange((_old: Area, area: Area) => {
          if (this.tag && Number(area.width) > Number(_old.width)) this.bar.scrollEdge(Edge.End);
        })
    }.height(50).width('100%').scrollable(ScrollDirection.Horizontal).align(Alignment.Start)
      .scrollBar(BarState.Off).id('search-filters')
    Row({ space: 8 }) {
      Text(this.error ? '搜索未完成' : this.loading && !this.total ? '搜索中…' :
        this.total + (this.more ? '+' : '') + ' 项结果')
        .fontColor(subtle).fontSize(13).fontWeight(FontWeight.Medium).id('result-count').layoutWeight(1)
      if (this.filters()) {
        Button('清除').height(36).padding({ left: 8, right: 8 }).fontSize(13).fontColor(ink).backgroundColor(Color.Transparent)
          .id('filter-clear').accessibilityText('清除筛选').onClick(() => this.clearFilters())
      }
    }.width('100%').height(38).padding({ left: 20, right: 12 })
  }

  @Builder
  private empty() {
    Scroll() {
      Column({ space: 10 }) {
        Stack() { Glyph($r('app.media.ic_search'), 24, subtle) }
          .width(60).height(60).borderRadius(30).backgroundColor(card)
        Text(this.error || (this.more ? '当前页没有匹配内容' : '没有找到匹配内容'))
          .fontSize(18).fontWeight(FontWeight.Medium).fontColor(ink).textAlign(TextAlign.Center).id('search-empty')
        if (this.error || this.more) {
          Button(this.error ? '重试' : '继续查找').fontColor(blue).backgroundColor(card).id('search-retry')
            .onClick(() => this.load(this.more))
        } else {
          Text(this.filters() ? '尝试其他关键词或筛选条件' : '尝试其他关键词')
            .fontSize(14).fontColor(subtle).textAlign(TextAlign.Center)
          if (this.filters()) {
            Button(this.keyword.trim() ? '清除筛选，保留关键词' : '清除筛选').fontSize(14).fontColor(ink)
              .backgroundColor(card).height(40).margin({ top: 6 }).id('empty-clear').onClick(() => this.clearFilters())
          }
        }
      }.width('100%').padding(20)
    }.height('100%').width('100%').edgeEffect(EdgeEffect.Spring, { alwaysEnabled: true })
  }

  @Builder
  private matches() {
    if (this.total > 0) {
      List({ scroller: this.scroller, space: this.layout === 'grid' ? 12 : 0 }) {
        this.rows()
        if (this.loading || this.more || this.error) {
          ListItem() {
            Button(this.loading ? '搜索中…' : this.error ? '重试' : '加载更多').height(44)
              .enabled(!this.loading).backgroundColor(card).fontColor(blue).onClick(() => this.load(this.more))
          }
        }
      }.width('100%').height('100%').padding({ left: 16, right: 16 }).scrollBar(BarState.Off)
        .contentStartOffset(6).contentEndOffset(this.selecting ? 98 : 16).id('search-results')
        .lanes(this.layout === 'grid' ? 2 : 1, 12).edgeEffect(EdgeEffect.Spring, { alwaysEnabled: true })
        .onScrollStart(() => this.controller.stopEditing())
        .onReachEnd(() => { if (this.more && !this.error) this.load(true); })
    } else if (!this.loading) { this.empty() }
    else { LoadingProgress().width(36).height(36).color(subtle) }
  }

  @Builder
  private dock() {
    Row({ space: 14 }) {
      Row({ space: 5 }) {
        Glyph($r('app.media.ic_search'), 23, ink)
        TextInput({ text: this.keyword, placeholder: '搜索', controller: this.controller })
          .layoutWeight(1).height(50).backgroundColor(Color.Transparent).borderRadius(0)
          .padding({ left: 6, right: 2 }).fontColor(ink).fontSize(19).placeholderColor(subtle)
          .enterKeyType(EnterKeyType.Search).id('history-search-input').defaultFocus(!this.focusedOnce)
          .onChange((value: string) => { this.keyword = value; this.start(true); })
          .onSubmit(() => this.controller.stopEditing())
          .onAppear(() => {
            if (this.focusedOnce || this.closed) return;
            this.focusedOnce = true;
            this.getUIContext().getFocusController().requestFocus('history-search-input');
          })
        if (this.keyword.length) {
          Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_x'), 16, subtle) }
            .height(38).width(38).backgroundColor(Color.Transparent).id('history-search-clear')
            .accessibilityText('清除关键词').onClick(() => { this.keyword = ''; this.start(false); })
        }
      }.height(56).borderRadius(28).layoutWeight(1).backgroundColor(dockSurface)
        .padding({ left: 18, right: 9 }).shadow({ radius: 18, color: '#0D151B23', offsetY: 4 })
      Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_x'), 24, ink) }
        .width(56).height(56).backgroundColor(dockSurface).shadow({ radius: 18, color: '#0D151B23', offsetY: 4 })
        .accessibilityText('取消搜索').id('history-search-close').onClick(() => this.exit())
    }.width('100%').padding({ left: 19, right: 16, bottom: 12, top: 9 }).id('history-search-dock')
      .translate({ y: this.reduced ? 0 : this.pull * 24 }).opacity(1 - this.pull * 0.5)
  }

  @Builder
  private pullIndicator() { Row().width('100%').height(1) }

  build() {
    Column() {
      if (this.selecting) { this.selectionHeader() }
      else if (this.active()) { this.filterBar() }
      Refresh({ refreshing: $$this.pulling, builder: this.pullIndicator() }) {
        if (this.active()) { this.matches() } else { this.suggestions() }
      }.layoutWeight(1).width('100%').refreshOffset(PULL_TO_DISMISS_DISTANCE)
        .pullToRefresh(!this.selecting && !this.covered)
        .onOffsetChange((offset: number) => { this.pull = Math.min(1, Math.max(0, offset / PULL_TO_DISMISS_DISTANCE)); })
        .onRefreshing(() => this.exit())
      if (!this.selecting) { this.dock() }
    }.width('100%').height('100%').constraintSize({ maxWidth: 830 }).backgroundColor(bg).id('history-search')
      .onAreaChange((_old: Area, area: Area) => {
        this.compact = Number(area.height) < 560;
        this.narrow = Number(area.width) < 414;
      })
      .enabled(!this.covered).accessibilityLevel(this.covered ? 'no-hide-descendants' : 'auto')
      .transition(TransitionEffect.asymmetric(TransitionEffect.OPACITY.animation({ duration: 160 }),
        TransitionEffect.OPACITY.combine(TransitionEffect.translate({ y: this.reduced ? 0 : 44 }))
          .animation({ duration: this.reduced ? 160 : 240, curve: Curve.EaseOut })))
  }
}
