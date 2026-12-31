import { WordPicker } from './WordPicker';
import { Action, browser, edit, photo, plain, save, select, send, share, shortcutsFor, words } from './QuickActions';
import { accessibility } from '@kit.AccessibilityKit';
import { curves } from '@kit.ArkUI';
import { Device, deviceName, explain, Folder, Item, Part } from './Engine';
import { runtime } from './Provider';
import { CardPreview, HistoryPreviews, titleOf, when } from './Cards';
import { bg, blue, bytes, card, dockSurface, Glyph, green, ink, line, red, soft, subtle } from './Components';
import { fileFormat, KindBadge, localMedia, RecordContent, recordKind, stats, webDomain } from './RecordContent';

const pushCurve = curves.cubicBezierCurve(0.2, 0.9, 0.1, 1);
const previewSpring = curves.interpolatingSpring(0, 1, 380, 30);

@Component
export struct RecordView {
  @StorageProp('quickActions') saved: string = '{}';
  @Prop item: Item;
  @Prop preview: boolean;
  @Prop peers: Device[];
  @Prop @Watch('back') backRequest: number;
  @Prop askForImage: boolean = false;
  @Link granted: boolean;
  @Require previews?: HistoryPreviews;
  onClose: (next: string, item: Item) => void = () => {};
  onSend: (item: Item) => void = () => {};
  onSendText: (text: string) => void = () => {};
  @State private picking: boolean = false;
  @State private wordBack: number = 0;
  onChanged: () => void = () => {};
  @StorageProp('foreground') @Watch('foregroundChanged') foreground: boolean = false;
  @State private content: CardPreview = { text: '', files: [], thumbnail: '', truncated: false };
  @State private folder: Folder = { entries: [], truncated: false };
  @State private summary: string = '';
  @State private domain: string = '';
  @State private loading: boolean = true;
  @State private failed: boolean = false;
  @State private busy: boolean = false;
  @State private copied: boolean = false;
  @State private expanded: boolean = false;
  @State private confirming: boolean = false;
  @State private editor: string = '';
  @State private editorOpen: boolean = false;
  @State private input: string = '';
  @State private issue: string = '';
  @State private pageWidth: number = 360;
  @State private pageHeight: number = 700;
  @State private slide: number = 0;
  @State private drag: number = 0;
  @State private leaving: boolean = false;
  private swiping: boolean = false;
  private reduced: boolean = false;
  private epoch: number = 0;
  private disposed: boolean = false;
  private copyTimer: number = -1;
  private deleteTimer: number = -1;

  aboutToAppear(): void {
    this.reduced = accessibility.isAnimationReduceEnabledSync();
    const saved = this.previews?.peek(this.item);
    if (saved) this.present(saved);
    this.read();
  }

  aboutToDisappear(): void {
    this.disposed = true;
    this.epoch++;
    clearTimeout(this.copyTimer);
    clearTimeout(this.deleteTimer);
  }

  private foregroundChanged(): void {
    this.epoch++;
    this.cancelDelete();
    if (this.foreground && !this.leaving && !this.disposed && (!this.picking || this.loading)) this.read();
  }

  private current(epoch: number): boolean {
    return this.foreground && !this.leaving && !this.disposed && this.epoch === epoch;
  }

  private present(content: CardPreview): void {
    this.content = content;
    this.domain = content.truncated ? '' : webDomain(content.text);
    this.summary = this.item.kind === 'text' ? stats(content.text) : '';
  }

  private async read(): Promise<void> {
    const epoch = ++this.epoch;
    this.failed = false;
    this.loading = true;
    try {
      const content = await this.previews!.read(this.item, !this.preview);
      if (!this.current(epoch)) return;
      if (this.directory() && !this.preview) {
        const folder = await runtime.folder(this.item.id);
        if (!this.current(epoch)) return;
        this.folder = folder;
      }
      this.present(content);
    } catch {
      if (this.current(epoch)) { this.failed = true; this.picking = false; }
    } finally {
      if (this.current(epoch)) this.loading = false;
    }
  }

  private source(): string {
    const peer = this.peers.find((p: Device) => p.id === this.item.origin.device_id);
    return peer ? deviceName(peer) : this.item.source_application?.name ??
      (this.item.origin.kind === 'remote_device' ? '其他设备' : '本机');
  }
  private directory(): boolean { return this.item.kind.startsWith('directory'); }
  private canCopy(): boolean { return this.item.kind === 'text' || this.item.kind === 'image'; }
  private tagged(tag: string): boolean { return !!this.item.tags?.includes(tag); }
  private kind(): string { return recordKind(this.item, this.content); }
  private name(): string { return titleOf(this.item, this.content.text, this.content.files); }
  private pinName(): string { return this.tagged('pinned') ? '取消置顶' : '置顶'; }
  private secondary(): Action[] {
    const actions: Action[] = [];
    if (this.domain) actions.push(browser);
    if (this.item.kind === 'text') actions.push(words);
    if (this.item.kind === 'image' && localMedia(this.item)) actions.push(photo);
    if (this.item.kind === 'files' && localMedia(this.item)) actions.push(save);
    return actions;
  }
  private organize(): Action[] {
    const actions: Action[] = [select];
    if (this.item.kind === 'text') actions.push(plain);
    if (this.canCopy()) actions.push(share);
    actions.push({ key: 'pin', name: this.pinName(), icon: $r('app.media.ic_pin') });
    actions.push(edit);
    return actions;
  }

  private toast(message: string): void {
    if (!message || this.disposed || !this.foreground) return;
    this.getUIContext().getPromptAction().showToast({ message: message });
  }

  private async perform(action: () => Promise<string>): Promise<void> {
    if (this.busy || !this.current(this.epoch)) return;
    const epoch = this.epoch;
    this.busy = true;
    this.issue = '';
    try {
      const message = await action();
      if (this.current(epoch)) this.toast(message);
    } catch (e) {
      if (this.current(epoch)) {
        if (this.editor) this.issue = explain(e as Error);
        else this.toast(explain(e as Error));
      }
    } finally {
      if (!this.disposed) this.busy = false;
    }
  }

  private changeTag(tag: string): void {
    const epoch = this.epoch;
    const tags = this.item.tags ?? [];
    const next = this.tagged(tag) ? tags.filter((v: string) => v !== tag) : tags.concat(tag);
    this.perform(async () => {
      const item = await runtime.updateTags(this.item, next);
      if (!this.current(epoch)) return '';
      this.item = item;
      this.input = '';
      this.onChanged();
      return '';
    });
  }

  private addTag(): void {
    const tag = this.input.trim();
    if (!tag || Array.from(tag).length > 64 || ['starred', 'pinned', 'favorite'].includes(tag)) {
      this.issue = '请输入 1 至 64 个字符的非保留标签';
    } else if (this.tagged(tag)) {
      this.issue = '标签已存在';
    } else this.changeTag(tag);
  }

  private copy(authorized: boolean = false): void {
    if (this.item.kind === 'image' && !this.granted && !authorized) {
      this.askForImage = true;
      return;
    }
    const epoch = this.epoch;
    this.perform(async () => {
      if (authorized) {
        await runtime.authorize();
        if (!this.current(epoch)) return '';
        this.granted = true;
        this.askForImage = false;
      }
      const verified = await runtime.copy(this.item.id, '', () => this.current(epoch), this.granted);
      if (!this.current(epoch)) return '';
      if (this.preview) {
        this.close();
        this.toast(verified ? '已复制' : '已写入剪贴板，未回读');
      } else if (verified) {
        this.copied = true;
        clearTimeout(this.copyTimer);
        this.copyTimer = setTimeout(() => { if (!this.disposed) this.copied = false; }, 1200);
      } else return '已写入剪贴板，未回读';
      return '';
    });
  }

  private cancelDelete(): void {
    clearTimeout(this.deleteTimer);
    this.confirming = false;
  }
  private armDelete(): void {
    this.confirming = true;
    clearTimeout(this.deleteTimer);
    this.deleteTimer = setTimeout(() => { if (!this.disposed) this.confirming = false; }, 3000);
  }
  private remove(): void {
    const epoch = this.epoch;
    this.cancelDelete();
    this.perform(async () => {
      await runtime.remove(this.item);
      if (this.current(epoch)) {
        this.onChanged();
        this.close();
      }
      return '';
    });
  }

  private send(): void {
    if (this.preview) this.close('send');
    else this.onSend(this.item);
  }

  private async fullText(epoch: number): Promise<string> {
    const value = this.content.truncated ? await runtime.preview(this.item.id, true) : this.content;
    if (!this.current(epoch)) throw new Error('cancelled');
    if (value.truncated) throw new Error('limit_exceeded');
    return value.text;
  }

  private saveFile(part: Part): void {
    this.perform(async () => {
      const saved = await runtime.exportPart(this.item, part);
      return saved ? '已保存' : '';
    });
  }

  private action(key: string): void {
    if (this.busy || this.leaving) return;
    const epoch = this.epoch;
    switch (key) {
      case 'copy':
      case 'plain': this.copy(); break;
      case 'send': this.send(); break;
      case 'pin': this.changeTag('pinned'); break;
      case 'star': this.changeTag('starred'); break;
      case 'select': this.close('select'); break;
      case 'delete': this.remove(); break;
      case 'tags': this.openEditor('tags'); break;
      case 'words':
        if (this.preview) this.close('words');
        else this.picking = true;
        break;
      case 'browser':
        this.perform(async () => {
          const value = (await this.fullText(epoch)).trim();
          if (!webDomain(value)) throw new Error('invalid_argument');
          return runtime.openWeb(value);
        });
        break;
      case 'photo': this.perform(() => runtime.savePhoto(this.item.id, () => this.current(epoch))); break;
      case 'save':
        if (this.content.files.length === 1) this.saveFile(this.content.files[0]);
        else this.openEditor('files');
        break;
      case 'share':
        this.perform(async () => {
          if (this.item.kind === 'text') return runtime.share(await this.fullText(epoch), [], () => this.current(epoch));
          return runtime.share('', [this.item.id], () => this.current(epoch));
        });
        break;
    }
  }

  private openEditor(name: string): void {
    if (this.editor) return;
    this.issue = '';
    this.input = '';
    this.editor = name;
    this.editorOpen = true;
  }

  private back(): void {
    if (this.picking) { this.wordBack++; return; }
    if (this.busy || this.leaving) return;
    if (this.editor) this.editorOpen = false;
    else if (this.askForImage) this.askForImage = false;
    else if (this.confirming) this.cancelDelete();
    else if (this.expanded) this.expand();
    else this.close();
  }

  private expand(): void {
    this.cancelDelete();
    this.getUIContext().animateTo({ duration: this.reduced ? 0 : 210, curve: Curve.EaseOut },
      () => { this.expanded = !this.expanded; });
  }

  private close(next: string = ''): void {
    if (this.leaving || this.disposed) return;
    clearTimeout(this.copyTimer);
    clearTimeout(this.deleteTimer);
    const duration = this.reduced || this.preview ? 160 : 260;
    this.getUIContext().animateTo({
      duration: duration, curve: this.preview ? Curve.EaseIn : Curve.EaseOut,
      onFinish: () => {
        if (this.disposed) return;
        if (this.foreground && (next === 'detail' || next === 'words')) {
          this.preview = false;
          this.leaving = false;
          this.drag = 0;
          this.expanded = false;
          this.confirming = false;
          this.read();
          this.picking = next === 'words';
        } else this.onClose(this.foreground ? next : '', this.item);
      }
    }, () => {
      this.leaving = true;
      if (!this.preview && !this.reduced) this.slide = this.pageWidth;
    });
  }

  private drop(): void {
    this.getUIContext().animateTo({ duration: this.reduced ? 0 : 200, curve: pushCurve },
      () => { this.slide = 0; });
  }
  private restore(): void {
    this.getUIContext().animateTo({ duration: this.reduced ? 0 : 240, curve: previewSpring },
      () => { this.drag = 0; });
  }

  @Builder
  private icon(key: string, name: string, icon: Resource) {
    Button({ type: ButtonType.Circle }) { Glyph(icon, 20, ink) }
      .width(44).height(44).backgroundColor(Color.Transparent).accessibilityText(name)
      .id('detail-' + key).onClick(() => this.action(key))
  }

  @Builder
  private menu() {
    Menu() {
      ForEach(this.hiddenActions(), (a: Action) => {
        MenuItem({ content: a.name }).id('menu-' + a.key).onClick(() => this.action(a.key))
      }, (a: Action) => a.key)
      if (this.item.kind === 'text') {
        MenuItem({ content: plain.name, startIcon: $r('app.media.ic_copy') }).id('menu-plain').onClick(() => this.action('plain'))
      }
      MenuItem({ content: '选择', startIcon: $r('app.media.ic_circle_check') }).id('menu-select').onClick(() => this.action('select'))
      MenuItem({ content: this.pinName(), startIcon: $r('app.media.ic_pin') }).id('menu-pin').onClick(() => this.action('pin'))
      MenuItem({ content: edit.name, startIcon: $r('app.media.ic_tags') }).id('menu-tags').onClick(() => this.action('tags'))
      if (this.item.kind === 'image' && localMedia(this.item)) {
        MenuItem({ content: photo.name, startIcon: $r('app.media.ic_download') }).onClick(() => this.action('photo'))
        MenuItem({ content: '另存图片', startIcon: $r('app.media.ic_file_down') }).onClick(() => this.perform(async () =>
          (await runtime.exportPart(this.item)) ? '已保存' : ''))
      }
      MenuItemGroup() {
        MenuItem({ content: '删除', startIcon: $r('app.media.ic_trash_2') }).contentFontColor(red).id('menu-delete').onClick(() => this.action('delete'))
      }
    }.width(230)
  }

  @Builder
  private header() {
    Stack() {
      Row() {
        Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_chevron_left'), 24, ink) }
          .width(44).height(44).backgroundColor(dockSurface).accessibilityText('返回').id('detail-back')
          .onClick(() => this.close())
        Blank()
        Row() {
          Button({ type: ButtonType.Circle }) {
            if (this.tagged('starred')) { Image($r('app.media.ic_star_fill')).width(20).height(20) }
            else { Glyph($r('app.media.ic_star'), 20, ink) }
          }.width(42).height(44).backgroundColor(Color.Transparent).id('detail-star')
            .accessibilitySelected(this.tagged('starred')).accessibilityText(this.tagged('starred') ? '取消收藏' : '收藏')
            .onClick(() => this.action('star'))
          Stack() { Glyph($r('app.media.ic_ellipsis'), 20, ink) }
            .width(42).height(44).borderRadius(22).clickEffect({ level: ClickEffectLevel.LIGHT })
            .accessibilityRole(AccessibilityRoleType.BUTTON).accessibilityText('更多').id('detail-more')
            .bindMenu(this.menu(), { placement: Placement.BottomRight, hapticFeedbackMode: HapticFeedbackMode.ENABLED })
        }.backgroundColor(dockSurface).borderRadius(23)
      }.width('100%')
      Text(this.kind()).fontSize(17).fontColor(ink).fontWeight(FontWeight.Medium).id('detail-title')
        .maxLines(1).maxFontScale(1.4).hitTestBehavior(HitTestMode.None)
    }.width('100%').height(48)
    Row({ space: 10 }) {
      Stack() { Glyph($r('app.media.ic_laptop'), 18, ink) }
        .width(38).height(38).borderRadius(11).backgroundColor('#14777780')
      Column({ space: 3 }) {
        Text('来自 ' + this.source()).fontSize(15).fontColor(ink).fontWeight(FontWeight.Medium)
          .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(when(this.item.last_seen_at_ms) + ' · ' + bytes(this.item.total_bytes)).fontSize(12).fontColor(subtle)
          .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
      }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      KindBadge(this.kind())
    }.width('100%').padding({ top: 11, bottom: 14, left: 4, right: 4 })
  }

  @Builder
  private body() {
    if (this.failed) {
      Column({ space: 12 }) {
        Text('无法加载预览').fontSize(16).fontColor(subtle)
        Button('重试').fontColor(blue).backgroundColor(soft).onClick(() => this.read())
      }.width('100%').padding(32)
    } else if (this.loading && !this.content.thumbnail && !this.content.text && !this.content.files.length) {
      Column() { LoadingProgress().width(32).height(32).color(blue) }.width('100%').padding(32)
    } else {
      RecordContent({ item: this.item, content: this.content, folder: this.folder, preview: this.preview,
        limit: this.preview ? this.previewHeight() - 38 : this.pageHeight * 0.64,
        domain: this.domain, summary: this.summary, openLink: () => this.action('browser') })
    }
  }

  @Builder
  private grant() {
    Row({ space: 8 }) {
      Text('临时授权后复制图片并核验结果').fontSize(14).fontColor(ink).layoutWeight(1)
      PasteButton({ text: PasteDescription.PASTE, buttonType: ButtonType.Capsule })
        .id('authorize-image').height(44).enabled(!this.busy)
        .onClick((_event: ClickEvent, result: PasteButtonOnClickResult) => {
          if (result === PasteButtonOnClickResult.SUCCESS) this.copy(true);
          else this.askForImage = false;
        })
    }.padding(10).width('100%').backgroundColor(card).borderRadius(23)
  }

  private detailActions(): Action[] {
    const items = this.secondary().filter((a: Action) => a.key !== 'browser');
    items.push(send);
    if (!this.directory()) items.push(share);
    return items;
  }

  private hiddenActions(): Action[] {
    const shown = shortcutsFor(this.saved, 'detail', this.detailActions());
    return this.detailActions().filter((a: Action) => a.key !== 'photo' &&
      !shown.some((b: Action) => b.key === a.key));
  }

  @Builder
  private actionBar() {
    if (this.askForImage) { this.grant() }
    else {
      Row({ space: 10 }) {
        if (shortcutsFor(this.saved, 'detail', this.detailActions()).length) {
          Row() {
            ForEach(shortcutsFor(this.saved, 'detail', this.detailActions()), (a: Action) => {
              this.icon(a.key, a.name, a.icon)
            }, (a: Action) => a.key)
          }.padding(4).borderRadius(27).backgroundColor(dockSurface).backdropBlur(18)
        }
        if (this.canCopy()) {
          Button({ type: ButtonType.Capsule }) {
            Row({ space: 7 }) {
              if (this.copied) { Glyph($r('app.media.ic_check'), 20, Color.White) }
              else { Glyph($r('app.media.ic_copy'), 20, bg) }
              Text(this.copied ? '已复制' : '复制').fontSize(16).maxFontScale(1.25).fontWeight(FontWeight.Medium)
                .maxLines(1).fontColor(this.copied ? Color.White : bg)
            }
          }.height(52).width(112).padding(0).backgroundColor(this.copied ? '#169949' : ink)
            .shadow({ radius: 12, color: '#26000000', offsetY: 4 }).id('detail-copy')
            .onClick(() => this.copy()).animation({ duration: 150 })
        }
      }.enabled(!this.loading && !this.failed && !this.busy)
    }
  }

  @Builder
  private page() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column() {
        this.header()
        Scroll() { this.body() }.layoutWeight(1).width('100%').align(Alignment.Top)
          .scrollBar(BarState.Off).contentEndOffset(100).id('detail-scroll')
      }.width('100%').height('100%').padding({ left: 16, right: 16, top: 5 })
      Row() { this.actionBar() }.padding({ left: 16, right: 16, bottom: 12 }).justifyContent(FlexAlign.Center)
        .width('100%').constraintSize({ maxWidth: 490 }).hitTestBehavior(HitTestMode.Transparent)
    }.width('100%').height('100%').backgroundColor(bg).id('record-page')
      .translate({ x: this.slide }).opacity(this.reduced && this.leaving ? 0 : 1)
      .parallelGesture(PanGesture({ direction: PanDirection.Horizontal, distance: 8 })
        .onActionStart((event: GestureEvent) => {
          const touch = event.fingerList[0];
          this.swiping = !this.picking && !this.busy && !!touch &&
            touch.localX - event.offsetX <= 28 && event.offsetX > 0 && Math.abs(event.offsetY) < 20;
          if (this.swiping && !this.reduced) this.slide = Math.max(0, event.offsetX);
        })
        .onActionUpdate((event: GestureEvent) => {
          if (this.swiping && !this.leaving && !this.reduced) this.slide = Math.max(0, event.offsetX);
        })
        .onActionEnd((event: GestureEvent) => {
          if (!this.swiping) return;
          this.swiping = false;
          if (event.offsetX > this.pageWidth * 0.35 || event.velocityX > 800) this.close();
          else this.drop();
        }).onActionCancel(() => { this.swiping = false; if (!this.leaving) this.drop(); }))
      .transition(TransitionEffect.asymmetric(this.reduced ? TransitionEffect.OPACITY.animation({ duration: 160 }) :
        TransitionEffect.move(TransitionEdge.END).animation({ duration: 380, curve: pushCurve }), TransitionEffect.IDENTITY))
  }

  private previewHeight(): number {
    return Math.max(112, Math.min(this.pageHeight * 0.56, this.pageHeight - (this.expanded ? 335 : 218)));
  }

  private footer(): string {
    if (this.domain) return this.domain;
    if (this.item.kind === 'text') return this.summary;
    if (this.item.kind === 'image') return (localMedia(this.item) ? '已下载到本机' : '本机不可用') + ' · ' + bytes(this.item.total_bytes);
    return this.kind() === '归档' ? '归档' : fileFormat(this.name());
  }

  @Builder
  private rail() {
    Row({ space: 6 }) {
      Glyph($r('app.media.ic_laptop'), 14, ink)
      Text(this.source()).fontColor(ink).fontWeight(FontWeight.Medium).fontSize(13).maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis }).flexShrink(1)
      Text('· ' + when(this.item.last_seen_at_ms)).fontColor(subtle).fontSize(12).maxLines(1).flexShrink(1)
      if (this.visibleTags().length) {
        Text('#' + this.visibleTags()[0]).fontColor(ink).fontSize(11).fontWeight(FontWeight.Medium)
          .padding({ left: 6, right: 6, top: 2, bottom: 2 }).borderRadius(10).backgroundColor('#25777780')
          .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).constraintSize({ maxWidth: 82 })
          .onClick(() => this.action('tags'))
      }
      Blank()
      Button({ type: ButtonType.Circle }) {
        if (this.tagged('pinned')) { Glyph($r('app.media.ic_pin'), 17, '#C36900') }
        else { Glyph($r('app.media.ic_pin'), 17, ink) }
      }.width(38).height(38).backgroundColor(this.tagged('pinned') ? '#FFF3DC' : Color.Transparent)
        .accessibilityText(this.pinName()).accessibilitySelected(this.tagged('pinned')).id('preview-pin')
        .onClick(() => this.action('pin'))
      Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_x'), 18, ink) }
        .width(38).height(38).backgroundColor(Color.Transparent).accessibilityText('关闭菜单')
        .id('preview-close').onClick(() => this.close())
    }.width('100%').height(44).padding({ left: 10 })
      .translate({ y: this.leaving ? -12 : 0 }).opacity(this.leaving ? 0 : 1)
      .transition(TransitionEffect.OPACITY.combine(TransitionEffect.translate({ y: -12 })).animation({ duration: 160 }))
  }

  @Builder
  private hero() {
    Column() {
      Stack({ alignContent: Alignment.Top }) {
        Scroll() { this.body() }.width('100%').constraintSize({ maxHeight: this.previewHeight() - 38 })
          .scrollBar(BarState.Off).enableScrollInteraction(this.item.kind !== 'image')
        Column() {
          Row().width(38).height(4).borderRadius(2)
            .backgroundColor(this.item.kind === 'image' || this.domain ? '#9FFFFFFF' : '#41777780')
        }.width('100%').height(27).padding({ top: 9 }).id('preview-handle')
          .gesture(PanGesture({ direction: PanDirection.Vertical, distance: 4 })
            .onActionUpdate((event: GestureEvent) => {
              this.drag = event.offsetY > 0 ? event.offsetY : event.offsetY * 0.22;
            }).onActionEnd((event: GestureEvent) => {
              if (event.offsetY >= 72 || event.velocityY >= 800) this.close();
              else this.restore();
            }).onActionCancel(() => this.restore()))
      }.width('100%')
      Row({ space: 6 }) {
        Text(this.footer()).fontSize(12).fontColor(subtle).layoutWeight(1).maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        Button('查看详情').height(36).fontSize(13).fontWeight(FontWeight.Medium)
          .fontColor(blue).backgroundColor(Color.Transparent).padding(0).id('preview-detail')
          .onClick(() => this.close('detail'))
        Glyph($r('app.media.ic_chevron_right'), 14, blue)
      }.width('100%').padding({ left: 14, right: 12 }).height(38)
        .border({ width: { top: 0.5 }, color: line })
    }.width('100%').constraintSize({ maxWidth: this.item.kind === 'image' ? this.previewHeight() - 38 :
      this.item.kind === 'files' || this.directory() ? 320 : 440 })
      .backgroundColor(card).borderRadius(22).clip(true).id('preview-card')
      .shadow({ radius: 28, offsetY: 12, color: '#39000000' })
      .translate({ y: this.drag + (this.leaving ? 12 : 0) })
      .opacity(this.leaving ? 0 : 1).scale({ x: this.heroScale(), y: this.heroScale() })
      .transition(this.reduced ? TransitionEffect.OPACITY :
        TransitionEffect.scale({ x: 0.9, y: 0.9 }).combine(TransitionEffect.translate({ y: 12 }))
          .combine(TransitionEffect.OPACITY).animation({ duration: 300, curve: previewSpring }))
  }

  private heroScale(): number {
    if (this.reduced) return 1;
    return this.leaving ? 0.9 : 1 - Math.min(360, Math.max(0, this.drag)) / 3000;
  }

  @Builder
  private chip(action: Action, wide: boolean) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: 7 }) {
        Glyph(action.icon, 16, ink)
        Text(action.name).fontColor(ink).fontSize(14).maxLines(1).maxFontScale(1.25)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }.justifyContent(FlexAlign.Start)
    }.width(wide ? '100%' : 'auto').height(wide ? 44 : 36).borderRadius(wide ? 13 : 18).backgroundColor(dockSurface)
      .padding({ left: 12, right: 12 }).id('preview-action-' + action.key)
      .onClick(() => this.action(action.key))
  }

  @Builder
  private group(name: string, actions: Action[]) {
    if (actions.length) {
      Text(name).fontColor(subtle).fontSize(12).width('100%').margin({ top: 8, bottom: 6 })
      Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.SpaceBetween }) {
        ForEach(actions, (action: Action) => {
          Row() { this.chip(action, true) }.width('49%').margin({ bottom: 6 })
        }, (action: Action) => action.key + action.name)
      }.width('100%')
    }
  }

  @Builder
  private chips() {
    if (this.expanded) {
      Scroll() {
        Column() {
          this.group('内容与导出', this.item.kind === 'text' ? this.secondary().concat(plain) : this.secondary())
          this.group('整理与分发', this.organize().filter((a: Action) => a.key !== 'plain'))
        }.width('100%')
      }.width('100%').constraintSize({ maxHeight: this.pageHeight > 620 ? 221 : 144 })
        .scrollBar(BarState.Off).id('preview-expanded')
    } else {
      Scroll() {
        Row({ space: 7 }) {
          ForEach(shortcutsFor(this.saved, 'preview', this.secondary().concat(this.organize())), (action: Action) => {
            this.chip(action, false)
          }, (action: Action) => action.key + action.name)
        }
      }.width('100%').scrollable(ScrollDirection.Horizontal).align(Alignment.Start).scrollBar(BarState.Off)
    }
  }

  @Builder
  private dockButton(key: string, label: string, icon: Resource, primary: boolean) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: 6 }) {
        Glyph(icon, 18, primary ? bg : ink)
        Text(label).fontSize(15).fontColor(primary ? bg : ink).maxLines(1).minFontSize(11).maxFontSize(15)
      }
    }.height(46).layoutWeight(1).padding(0).backgroundColor(primary ? ink : card).borderRadius(15)
      .id('preview-' + key).onClick(() => this.action(key))
  }

  @Builder
  private dock() {
    Column({ space: 11 }) {
      if (this.askForImage) {
        this.grant()
      } else if (this.confirming) {
        Row({ space: 8 }) {
          Button('取消').fontSize(15).height(46).fontColor(ink).backgroundColor(card).borderRadius(15)
            .id('delete-cancel').onClick(() => this.cancelDelete())
          Button('确认删除这条记录').fontSize(15).fontWeight(FontWeight.Medium).fontColor(Color.White)
            .backgroundColor('#E9323C').borderRadius(15).height(46).layoutWeight(1).maxFontScale(1.2)
            .id('delete-confirm').onClick(() => this.remove())
        }.width('100%')
      } else {
        Row({ space: 8 }) {
          if (this.canCopy()) { this.dockButton('copy', '复制', $r('app.media.ic_copy'), true) }
          this.dockButton('send', '发送到', $r('app.media.ic_send'), !this.canCopy())
          if (!this.canCopy() && !this.directory()) { this.dockButton('share', '分享', share.icon, false) }
          Button({ type: ButtonType.Normal }) {
            Stack({ alignContent: Alignment.TopEnd }) {
              if (this.expanded) { Glyph($r('app.media.ic_chevron_down'), 21, bg) }
              else {
                Stack() { Glyph($r('app.media.ic_ellipsis'), 20, ink) }.width(44).height(46)
                Text((this.secondary().length + this.organize().length).toString()).width(16).height(16)
                  .textAlign(TextAlign.Center).fontSize(10).fontColor(bg).backgroundColor(ink)
                  .borderRadius(8).margin(3)
              }
            }
          }.padding(0).width(45).height(46).borderRadius(15).backgroundColor(this.expanded ? ink : card)
            .accessibilityText(this.expanded ? '收起操作' : '全部操作').id('preview-expand').onClick(() => this.expand())
          Button({ type: ButtonType.Normal }) { Glyph($r('app.media.ic_trash_2'), 18, '#E9323C') }
            .height(46).width(46).borderRadius(15).backgroundColor($r('app.color.deleteTint'))
            .accessibilityText('删除').id('preview-delete').onClick(() => this.armDelete())
        }.width('100%')
      }
      if (!this.askForImage) { this.chips() }
    }.width('100%').padding({ left: 10, right: 10 }).enabled(!this.busy && !this.failed && !this.loading)
      .opacity(this.leaving ? 0 : 1).translate({ y: this.leaving && !this.reduced ? 26 : 0 })
      .transition(TransitionEffect.OPACITY.combine(TransitionEffect.translate({ y: this.reduced ? 0 : 26 }))
        .animation({ duration: 270, curve: previewSpring }))
  }

  @Builder
  private context() {
    Stack() {
      Row().width('100%').height('100%').backdropBlur(74).backgroundColor($r('app.color.previewMask'))
        .expandSafeArea([SafeAreaType.SYSTEM, SafeAreaType.CUTOUT], [SafeAreaEdge.TOP, SafeAreaEdge.BOTTOM])
        .opacity(this.leaving ? 0 : 1 - Math.min(Math.max(0, this.drag), 240) / 320)
        .transition(TransitionEffect.OPACITY.animation({ duration: 160 }))
        .id('preview-scrim').onClick(() => this.close()).accessibilityText('关闭菜单')
      Column() {
        this.rail()
        Stack() { this.hero() }.layoutWeight(1).width('100%').hitTestBehavior(HitTestMode.Transparent)
        this.dock()
      }.width('100%').constraintSize({ maxWidth: 472 }).height('100%')
        .padding({ left: 16, right: 16, top: 9, bottom: 16 }).hitTestBehavior(HitTestMode.Transparent)
    }.width('100%').height('100%').id('record-preview')
  }

  private visibleTags(): string[] {
    return (this.item.tags ?? []).filter((tag: string) => tag !== 'pinned' && tag !== 'starred');
  }

  @Builder
  private editSheet() {
    Column({ space: 16 }) {
      Row() {
        Text(this.editor === 'tags' ? '编辑标签' : '保存文件').fontSize(17).fontColor(ink).fontWeight(FontWeight.Medium)
          .layoutWeight(1).textAlign(TextAlign.Center)
      }
      Scroll() {
        Column({ space: 10 }) {
          if (this.editor === 'tags') {
            TextInput({ text: this.input, placeholder: '标签名称' }).id('tag-input').fontColor(ink)
              .backgroundColor(card).enabled(!this.busy).onChange((text: string) => { this.input = text; this.issue = ''; })
              .onSubmit(() => this.addTag())
            Button('添加标签').enabled(!this.busy && !!this.input.trim()).backgroundColor(card).fontColor(blue)
              .width('100%').onClick(() => this.addTag()).id('tag-add')
            ForEach(this.visibleTags().filter((tag: string) => tag !== 'favorite'), (tag: string) => {
              Row({ space: 12 }) {
                Text(tag).fontSize(15).fontColor(ink).layoutWeight(1)
                Button('移除').fontSize(14).fontColor(red).backgroundColor(soft)
                  .enabled(!this.busy).onClick(() => this.changeTag(tag))
              }.padding(10).borderRadius(16).backgroundColor(card).width('100%')
            }, (tag: string) => tag)
          } else {
            ForEach(this.content.files, (file: Part) => {
              Button(file.name ?? '文件').fontColor(blue).backgroundColor(card).width('100%')
                .enabled(!this.busy).onClick(() => this.saveFile(file))
            }, (file: Part) => file.id)
          }
        }.width('100%')
      }.layoutWeight(1).width('100%').align(Alignment.Top)
      if (this.issue) { Text(this.issue).fontSize(14).fontColor(red) }
      Button('完成').height(48).width('100%').backgroundColor(ink).fontColor(bg).enabled(!this.busy)
        .onClick(() => { this.editorOpen = false; }).id('editor-done')
    }.height(Math.min(388, this.pageHeight)).width('100%').padding(22).backgroundColor(bg)
  }

  build() {
    Stack() {
      if (this.preview) {
        this.context()
      } else {
        Row().height('100%').width('100%').backgroundColor('#1F000000')
          .opacity(this.leaving ? 0 : 1 - this.slide / this.pageWidth)
        Stack() { this.page() }.width('100%').height('100%').enabled(!this.picking)
          .accessibilityLevel(this.picking ? 'no-hide-descendants' : 'auto')
        if (this.picking && !this.loading && !this.failed) {
          WordPicker({ text: this.content.text, owner: this.source(), granted: this.granted, backRequest: this.wordBack,
            send: (value: string) => this.onSendText(value), close: () => { this.picking = false; } })
        }
      }
    }.width('100%').height('100%').enabled(!this.leaving && !this.busy)
      .onAreaChange((_old: Area, area: Area) => {
        if (Number(area.width) > 0) this.pageWidth = Number(area.width);
        if (Number(area.height) > 0) this.pageHeight = Number(area.height);
      })
      .bindSheet(this.editorOpen, this.editSheet(), {
        height: SheetSize.FIT_CONTENT, dragBar: true, showClose: false, backgroundColor: bg,
        onWillDismiss: (event: DismissSheetAction) => {
          if (!this.busy) { this.editorOpen = false; event.dismiss(); }
        },
        onDisappear: () => { if (!this.disposed && !this.editorOpen) this.editor = ''; }
      })
  }
}
