import { KeyboardAvoidMode, curves } from '@kit.ArkUI';
import { accessibility } from '@kit.AccessibilityKit';
import { textProcessing } from '@kit.NaturalLanguageKit';
import { alignSegmentedWords, buildCopyText, CopyJoinMode, getSelectableIndices, getSelectionRuns, isSelectableToken,
  remapSelection, segmentIntlWords, SegToken, selectRange, tokenizeByChar, truncateForPicker } from './shared/wordSelection';
import { runtime } from './Provider';
import { explain } from './Engine';
import { bg, blue, card, Glyph, ink, line, soft, subtle } from './Components';
import { Action, pickerActions, shortcutsFor } from './QuickActions';

interface Box { left: number; right: number; top: number; bottom: number }
interface Block { start: number; tokens: SegToken[] }
interface Join { key: CopyJoinMode; name: string }
const joins: Join[] = [
  { key: 'original', name: '保持原文' }, { key: 'space', name: '空格连接' }, { key: 'newline', name: '逐行' }
];

// The system segmenter owns a process-wide context. Serialize init/use/release
// across rapid close and reopen. Never send the text to an external service.
let pending = Promise.resolve();
function segment(value: string): Promise<SegToken[]> {
  const task = pending.then(async (): Promise<SegToken[]> => {
    if (canIUse('SystemCapability.AI.NaturalLanguage.TextProcessing')) {
      let ready = false;
      try {
        ready = await textProcessing.init();
        if (ready) {
          const words = await textProcessing.getWordSegment(value);
          if (words.length) return alignSegmentedWords(value, words.map((w: textProcessing.WordSegment) => w.word));
        }
      } catch {
        // Some simulator images omit the local model.
      } finally {
        if (ready) await textProcessing.release().catch(() => false);
      }
    }
    return alignSegmentedWords(value, segmentIntlWords(value));
  });
  pending = task.then(() => {}).catch(() => {});
  return task;
}

@Component
export struct WordPicker {
  @Prop text: string;
  @Prop owner: string;
  @Prop granted: boolean;
  @Prop @Watch('back') backRequest: number;
  @StorageProp('foreground') @Watch('visibilityChanged') foreground: boolean = true;
  @StorageProp('quickActions') shortcuts: string = '{}';
  close: () => void = () => {};
  send: (text: string) => void = () => {};
  @State private blocks: Block[] = [];
  @State private characters: boolean = false;
  @State private loading: boolean = true;
  @State private selected: Set<number> = new Set<number>();
  @State private join: CopyJoinMode = 'original';
  @State private result: string = '';
  @State private expanded: boolean = false;
  @State private edited: boolean = false;
  @State private busy: boolean = false;
  @State private slideX: number = 0;
  @State private leaving: boolean = false;
  @State private pageWidth: number = 360;
  @State private pageHeight: number = 720;
  @State private first: number = -1;
  @State private last: number = -1;
  private tokens: SegToken[] = [];
  private wordTokens: SegToken[] = [];
  private indices: number[] = [];
  private source: string = '';
  private truncated: boolean = false;
  private boxes: Map<number, Box> = new Map();
  private anchor: number = -1;
  private end: number = -1;
  private base: Set<number> = new Set<number>();
  private remove: boolean = false;
  private edge: boolean = false;
  private reduced: boolean = false;
  private generation: number = 0;
  private keyboard: KeyboardAvoidMode = KeyboardAvoidMode.OFFSET;
  private editor: TextAreaController = new TextAreaController();
  private scroller: ListScroller = new ListScroller();

  aboutToAppear(): void {
    const bounded = truncateForPicker(this.text);
    this.source = bounded.text;
    this.truncated = bounded.truncated;
    this.reduced = accessibility.isAnimationReduceEnabledSync();
    this.keyboard = this.getUIContext().getKeyboardAvoidMode();
    this.getUIContext().setKeyboardAvoidMode(KeyboardAvoidMode.RESIZE);
    this.load();
  }
  aboutToDisappear(): void {
    this.generation++;
    this.boxes.clear();
    this.getUIContext().setKeyboardAvoidMode(this.keyboard);
  }
  private visibilityChanged(): void {
    if (this.leaving) return;
    if (!this.foreground) { this.generation++; this.busy = false; }
    else if (this.loading && !this.leaving) this.load();
  }
  private async load(): Promise<void> {
    const epoch = ++this.generation;
    try {
      const tokens = await segment(this.source);
      if (epoch !== this.generation || this.leaving) return;
      this.wordTokens = tokens;
    } catch {
      if (epoch !== this.generation || this.leaving) return;
      this.wordTokens = tokenizeByChar(this.source);
    }
    this.loading = false;
    this.switchMode(!getSelectableIndices(this.wordTokens).length);
  }

  private switchMode(chars: boolean): void {
    if (this.loading || (this.tokens.length && chars === this.characters)) return;
    const next = chars ? tokenizeByChar(this.source, { selectablePunctuation: true }) : this.wordTokens;
    const mapped = remapSelection(this.tokens, this.selected, next);
    const draft = this.edited ? this.result : undefined;
    this.characters = chars;
    this.tokens = next;
    this.indices = getSelectableIndices(next);
    this.boxes.clear();
    const parts: Block[] = [];
    for (let i = 0; i < next.length; i += 100) parts.push({ start: i, tokens: next.slice(i, i + 100) });
    this.blocks = parts;
    this.apply(mapped);
    if (draft !== undefined && mapped.size) { this.result = draft; this.edited = true; }
  }

  private apply(next: Set<number>): void {
    this.selected = next;
    const spans = getSelectionRuns(this.tokens, next);
    this.first = spans.length === 1 ? spans[0].firstSelected : -1;
    this.last = spans.length === 1 ? spans[0].lastSelected : -1;
    this.result = buildCopyText(this.source, this.tokens, next, this.join);
    this.edited = false;
    if (!next.size) this.expanded = false;
  }
  private toggle(i: number): void {
    if (!isSelectableToken(this.tokens[i])) return;
    const next = new Set<number>(this.selected);
    if (!next.delete(i)) next.add(i);
    this.apply(next);
  }
  private hit(x: number, y: number): number {
    for (const entry of this.boxes.entries()) {
      const rect = entry[1];
      if (x >= rect.left - 3 && x <= rect.right + 3 && y >= rect.top - 3 && y <= rect.bottom + 3) return entry[0];
    }
    return -1;
  }
  private startRange(event: GestureEvent): void {
    const finger = event.fingerList[0];
    if (!finger) return;
    const x = finger.globalX - event.offsetX;
    const y = finger.globalY - event.offsetY;
    const i = this.hit(x, y);
    if (i < 0) return;
    const box = this.boxes.get(i)!;
    this.anchor = i;
    this.end = -1;
    this.base = new Set<number>(this.selected);
    this.remove = this.base.has(i);
    if ((i === this.first && x <= box.left + 12) || (i === this.last && x >= box.right - 12)) {
      this.anchor = i === this.first ? this.last : this.first;
      this.base.clear();
      this.remove = false;
    }
    this.extend(event);
  }
  private extend(event: GestureEvent): void {
    const finger = event.fingerList[0];
    if (!finger || this.anchor < 0) return;
    const i = this.hit(finger.globalX, finger.globalY);
    if (i < 0 || i === this.end) return;
    this.end = i;
    const next = new Set<number>(this.base);
    selectRange(this.tokens, this.anchor, i).forEach((n: number) => {
      if (this.remove) next.delete(n);
      else next.add(n);
    });
    this.apply(next);
  }
  private endRange(): void { this.anchor = -1; this.end = -1; this.base.clear(); }

  private back(): void {
    if (this.expanded) {
      this.editor.stopEditing();
      this.expanded = false;
    } else this.exit();
  }
  private exit(): void {
    if (this.leaving || this.busy) return;
    this.leaving = true;
    const epoch = ++this.generation;
    this.getUIContext().animateTo({ duration: this.reduced ? 0 : 240, curve: Curve.EaseOut,
      onFinish: () => { if (epoch === this.generation) this.close(); } }, () => { this.slideX = this.pageWidth; });
  }
  private async act(key: string): Promise<void> {
    if (this.busy || !this.result || this.leaving || !this.foreground) return;
    if (key === 'send') { this.editor.stopEditing(); this.send(this.result); return; }
    const epoch = this.generation;
    const current = (): boolean => epoch === this.generation && this.foreground && !this.leaving;
    this.busy = true;
    let feedback = '';
    try {
      if (key === 'copy') {
        const verified = await runtime.copyDraft(this.result, current, this.granted);
        feedback = verified ? '已复制到剪贴板' : '已写入剪贴板，未回读';
      } else if (key === 'search') {
        feedback = await runtime.openWeb('https://www.google.com/search?q=' + encodeURIComponent(this.result));
      } else if (key === 'share') feedback = await runtime.share(this.result, [], current);
    } catch (error) { feedback = explain(error as Error); }
    finally {
      if (current()) {
        this.busy = false;
        if (feedback) {
          try { this.getUIContext().getPromptAction().showToast({ message: feedback }); }
          catch { /* The host window closed before presentation. */ }
        }
      }
    }
  }

  @Builder
  private mode(name: string, chars: boolean) {
    Button(name).fontSize(14).fontColor(ink).height(32).layoutWeight(1).padding(0)
      .backgroundColor(this.characters === chars ? card : Color.Transparent)
      .accessibilitySelected(this.characters === chars).id(chars ? 'picker-characters' : 'picker-words')
      .onClick(() => this.switchMode(chars))
  }

  @Builder
  private header() {
    Stack() {
      Row() {
        Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_chevron_left'), 23, ink) }
          .width(44).height(44).backgroundColor(card).accessibilityText('返回').id('picker-back').onClick(() => this.exit())
        Blank()
        Button(this.indices.length && this.selected.size === this.indices.length ? '取消全选' : '全选')
          .height(44).padding({ left: 13, right: 13 }).fontSize(15).fontColor(ink).backgroundColor(card)
          .maxFontScale(1.25).id('picker-all').enabled(!this.loading && this.blocks.length > 0)
          .onClick(() => this.apply(new Set<number>(this.selected.size === this.indices.length ? [] : this.indices)))
      }.width('100%')
      Text('选择文本').fontSize(17).fontWeight(FontWeight.Medium).fontColor(ink).maxFontScale(1.3)
    }.width('100%')
    Row({ space: 10 }) {
      Row() { this.mode('分词', false); this.mode('逐字', true) }
        .padding(2).width(160).height(36).borderRadius(20).backgroundColor('#1C707078')
      Text('来自 ' + this.owner).fontSize(12).fontColor(subtle).layoutWeight(1)
        .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).textAlign(TextAlign.End)
    }.margin({ top: 12, bottom: 10 }).width('100%')
    if (!this.expanded || this.pageHeight >= 540) {
      Text(this.truncated ? '文本过长，仅显示前 ' + this.source.length + ' 字' : '点按：选词    横滑：连续涂选    长按拖动：选范围')
        .fontColor(subtle).fontSize(12).maxFontScale(1.3).width('100%').margin({ bottom: 12 })
    }
  }

  @Builder
  private token(token: SegToken, i: number) {
    if (token.isWhitespace) {
      if (token.text.includes('\n')) { Row().height(9).width('100%') }
    } else if (!isSelectableToken(token)) {
      Text(token.text).fontSize(16).fontColor(subtle).margin({ top: 7, right: 5 })
    } else {
      Stack({ alignContent: Alignment.BottomEnd }) {
        Text(token.text).fontSize(17).lineHeight(23).maxFontScale(1.4)
          .fontColor(this.selected.has(i) ? bg : ink).padding({ left: 8, right: 8, top: 7, bottom: 7 })
          .backgroundColor(this.selected.has(i) ? ink : '#15777780').borderRadius(9)
        if (i === this.first) {
          Circle().width(9).height(9).fill(blue).position({ x: -2, y: -3 }).accessibilityText('选区起点')
        }
        if (i === this.last) {
          Circle().width(9).height(9).fill(blue).offset({ x: 3, y: 3 })
            .accessibilityText('选区终点')
        }
      }.id('word-' + i).margin({ right: 6, top: 4, bottom: 4 }).constraintSize({ maxWidth: '98%' })
        .accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.BUTTON).accessibilitySelected(this.selected.has(i))
        .accessibilityText(token.text).clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(() => this.toggle(i))
        .onAreaChange((_old: Area, area: Area) => {
          const left = Number(area.globalPosition.x);
          const top = Number(area.globalPosition.y);
          this.boxes.set(i, { left: left, top: top, right: left + Number(area.width), bottom: top + Number(area.height) });
        })
    }
  }

  @Builder
  private tokensView() {
    if (this.loading) { LoadingProgress().width(36).height(36).color(blue).margin(20) }
    else if (!this.indices.length) { Text('没有可选择的文本').fontColor(subtle).padding(20) }
    else {
      List({ scroller: this.scroller }) {
        ForEach(this.blocks, (block: Block) => {
          ListItem() {
            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center }) {
              ForEach(block.tokens, (token: SegToken, index: number) => {
                this.token(token, block.start + index)
              }, (token: SegToken) => String(token.start))
            }.width('100%').padding({ left: 3, top: 3, bottom: 4 })
          }
        }, (block: Block) => this.characters.toString() + '-' + block.start)
      }.width('100%').layoutWeight(1).id('picker-tokens').cachedCount(1)
        .priorityGesture(GestureGroup(GestureMode.Exclusive,
          PanGesture({ direction: PanDirection.Horizontal, distance: 7 })
            .onActionStart((event: GestureEvent) => this.startRange(event))
            .onActionUpdate((event: GestureEvent) => this.extend(event))
            .onActionEnd(() => this.endRange()).onActionCancel(() => this.endRange()),
          GestureGroup(GestureMode.Sequence,
            LongPressGesture({ duration: 250 }).onAction(() => { this.endRange(); }),
            PanGesture({ direction: PanDirection.All, distance: 3 })
              .onActionStart((event: GestureEvent) => this.startRange(event))
              .onActionUpdate((event: GestureEvent) => this.extend(event))
              .onActionEnd(() => this.endRange()).onActionCancel(() => this.endRange()))))
    }
  }

  @Builder
  private outputBar() {
    Row({ space: 9 }) {
      ForEach(shortcutsFor(this.shortcuts, 'picker', pickerActions), (action: Action) => {
        Button({ type: ButtonType.Capsule }) {
          Row({ space: 6 }) {
            Glyph(action.icon, 19, action.key === 'copy' ? bg : ink)
            if (action.key === 'copy') { Text(action.name).fontColor(bg).fontSize(16).maxFontScale(1.3) }
          }
        }.height(44).padding(0).layoutWeight(action.key === 'copy' ? 2.5 : 1)
          .backgroundColor(action.key === 'copy' ? ink : soft).enabled(!this.busy && !!this.result)
          .accessibilityText(action.name).id('picker-' + action.key).onClick(() => this.act(action.key))
      }, (action: Action) => action.key)
    }.width('100%')
  }

  @Builder
  private panel() {
    Column({ space: 10 }) {
      Column({ space: 8 }) {
        Row().width(38).height(5).backgroundColor(line).borderRadius(3)
        Row() {
          Text(this.selected.size ? '已选 ' + this.selected.size + (this.characters ? ' 项' : ' 个词') + ' · ' +
            Array.from(this.result).length + ' 字' : '未选择').fontSize(13).fontColor(subtle)
            .layoutWeight(1).maxLines(1).id('picker-count')
          if (this.selected.size) {
            Text(this.expanded ? '收起' : '编辑').fontColor(blue).fontSize(14)
            Glyph($r('app.media.ic_chevron_down'), 16, blue)
          }
        }.width('100%')
      }.width('100%').id('picker-expand').accessibilityText(this.expanded ? '收起预览' : '展开预览')
        .onClick(() => { if (this.selected.size) this.expand(!this.expanded); })
        .gesture(PanGesture({ direction: PanDirection.Vertical }).onActionEnd((e: GestureEvent) => {
          if (this.selected.size) this.expand(e.offsetY < 0);
        }))
      if (this.expanded) {
        Row({ space: 2 }) {
          ForEach(joins, (mode: Join) => {
            Button(mode.name).height(32).padding(0).fontSize(13).fontColor(ink).layoutWeight(1)
              .backgroundColor(this.join === mode.key ? card : Color.Transparent)
              .id('join-' + mode.key).accessibilitySelected(this.join === mode.key)
              .onClick(() => { if (this.join !== mode.key) { this.join = mode.key; this.apply(this.selected); } })
          }, (mode: Join) => mode.key)
        }.width('100%').backgroundColor(soft).borderRadius(18).padding(2)
        TextArea({ text: this.result, controller: this.editor, placeholder: '编辑选中文字' })
          .height(Math.max(68, Math.min(160, this.pageHeight - 337))).padding(12).backgroundColor(soft)
          .fontSize(16).fontColor(ink).id('picker-editor')
          .onChange((value: string) => { this.edited = true; this.result = value; })
        Row() {
          Button('恢复原文').height(32).fontColor(blue).backgroundColor(Color.Transparent)
            .enabled(this.edited).id('picker-reset').onClick(() => this.apply(this.selected))
          Blank()
          Button('清空选区').height(32).fontColor(blue).backgroundColor(Color.Transparent)
            .onClick(() => this.apply(new Set<number>())).id('picker-clear')
        }.width('100%')
      } else {
        Text(this.result || '点按或滑动选择文字').width('100%').height(54).backgroundColor(soft).borderRadius(13)
          .fontColor(this.result ? ink : subtle).fontSize(15).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
          .padding({ left: 13, right: 13 }).id('picker-output')
          .onClick(() => { if (this.selected.size) this.expand(true); })
      }
      this.outputBar()
    }.width('100%').borderRadius(30).padding({ top: 11, left: 16, right: 16, bottom: 16 })
      .backgroundColor(card).shadow({ radius: 24, color: '#19000000', offsetY: -3 })
  }

  private resetEdge(): void {
    this.edge = false;
    this.getUIContext().animateTo({ duration: this.reduced ? 0 : 180, curve: Curve.EaseOut }, () => { this.slideX = 0; });
  }

  private expand(open: boolean): void {
    if (!open && this.expanded) this.editor.stopEditing();
    this.getUIContext().animateTo({ duration: this.reduced ? 0 : 180, curve: Curve.EaseOut }, () => { this.expanded = open; });
  }

  build() {
    Column() {
      Column() {
        this.header()
        if (this.pageHeight >= 540 || !this.expanded) { this.tokensView() }
      }.width('100%').padding({ left: 15, right: 15, top: 5 }).layoutWeight(1)
      this.panel()
    }.width('100%').height('100%').backgroundColor(bg).id('word-picker')
      .onAreaChange((_old: Area, area: Area) => {
        this.pageWidth = Number(area.width);
        this.pageHeight = Number(area.height);
      })
      .translate({ x: this.slideX }).enabled(!this.leaving)
      .parallelGesture(PanGesture({ direction: PanDirection.Horizontal, distance: 8 })
        .onActionStart((e: GestureEvent) => {
          this.edge = !!e.fingerList.length && e.fingerList[0].localX - e.offsetX < 14 &&
            e.offsetX > 0 && !this.busy && !this.leaving;
        }).onActionUpdate((e: GestureEvent) => {
          if (this.edge && !this.reduced) this.slideX = Math.max(0, e.offsetX);
        }).onActionEnd((e: GestureEvent) => {
          if (!this.edge) return;
          this.edge = false;
          if (e.offsetX > this.pageWidth * 0.35 || e.velocityX > 800) this.exit();
          else this.resetEdge();
        }).onActionCancel(() => { if (this.edge) this.resetEdge(); }))
      .transition(TransitionEffect.asymmetric(this.reduced ? TransitionEffect.OPACITY :
        TransitionEffect.move(TransitionEdge.END).animation({ duration: 380, curve: curves.cubicBezierCurve(0.2,0.9,0.1,1) }),
        TransitionEffect.IDENTITY))
  }
}
