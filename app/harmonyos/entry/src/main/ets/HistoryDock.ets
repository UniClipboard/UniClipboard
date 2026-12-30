import { curves } from '@kit.ArkUI';
import { Transfer } from './Engine';
import { transferDetail, transferSummary } from './Cards';
import { Arrow, blue, dockSurface, fade, Glyph, ink, red, selectedFill, softEdge, subtle, bg } from './Components';

export const tabs: string[] = ['剪贴板', '设备', '设置'];
const icons: Resource[] = [$r('app.media.ic_clipboard_list'), $r('app.media.ic_monitor_smartphone'), $r('app.media.ic_settings')];

interface QuickAction {
  key: string;
  label: string;
  icon: Resource;
  color: ResourceColor;
  tint: string;
}

const shortcuts: QuickAction[] = [
  { key: 'sync', label: '立即同步', icon: $r('app.media.ic_refresh_cw'), color: ink, tint: '#1F888890' },
  { key: 'camera', label: '拍照', icon: $r('app.media.ic_camera'), color: '#009EC8', tint: '#2031B9FF' },
  { key: 'photo', label: '相册', icon: $r('app.media.ic_image'), color: '#13B958', tint: '#2021CA5B' },
  { key: 'file', label: '选择文件', icon: $r('app.media.ic_file_text'), color: '#FF9500', tint: '#20FF9500' },
  { key: 'clipboard', label: '上传剪贴板', icon: $r('app.media.ic_clipboard'), color: blue, tint: '#20007AFF' }
];

@Component
export struct HistoryDock {
  @Prop tab: number;
  @Prop pending: boolean;
  @Prop transfers: Transfer[];
  @Link minimized: boolean;
  @Link quickOpen: boolean;
  @State private barWidth: number = 246;
  @State private dragX: number = -1;
  onTab: (index: number) => void = () => {};
  onQuick: (key: string) => void = () => {};
  onProgress: () => void = () => {};

  private slot(): number { return (this.barWidth - 8) / tabs.length; }
  private hovered(): number {
    return this.dragX < 0 ? this.tab : Math.round(this.dragX / this.slot());
  }

  private drag(event: GestureEvent): void {
    if (this.minimized || this.quickOpen || !event.fingerList.length) return;
    const x = event.fingerList[0].localX - 4 - this.slot() * 0.5;
    this.dragX = Math.max(0, Math.min(x, this.slot() * (tabs.length - 1)));
  }

  private toggleQuick(): void {
    if (this.tab !== 0) { this.onQuick('add'); return; }
    this.dragX = -1;
    this.quickOpen = !this.quickOpen;
  }

  @Builder
  private progress() {
    Row({ space: 10 }) {
      Stack() {
        Circle().width(34).height(34).fill(Color.Transparent).stroke(blue).strokeWidth(2)
        Glyph($r('app.media.ic_arrow_up_down'), 17, blue)
      }
      Column({ space: 3 }) {
        Text(transferSummary(this.transfers))
          .fontColor(ink).fontSize(14).maxLines(1).minFontSize(12).maxFontSize(14).fontWeight(FontWeight.Medium).id('transfer-progress')
        Text(transferDetail(this.transfers)).fontSize(12).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).fontColor(subtle)
      }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      Arrow()
    }.width('100%').padding({ left: 10, right: 16 }).constraintSize({ minHeight: 54 }).borderRadius(28)
      .backgroundColor(dockSurface).backdropBlur(18).shadow({ radius: 21, color: '#15000000', offsetY: 6 })
      .clickEffect({ level: ClickEffectLevel.LIGHT }).accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.BUTTON)
      .onClick(this.onProgress).translate({ y: this.minimized ? 7 : 0 })
      .animation({ curve: curves.springMotion() })
  }

  @Builder
  private bar() {
    Stack({ alignContent: Alignment.Start }) {
      if (this.minimized) {
        Button({ type: ButtonType.Circle }) { Glyph(icons[this.tab], 23, blue) }
          .backgroundColor(Color.Transparent).width(48).height(48).id('expand-tabs')
          .accessibilityText('展开导航栏').onClick(() => { this.minimized = false; })
      } else {
        Row().width(this.slot()).height(54).borderRadius(27).backgroundColor(selectedFill)
          .translate({ x: 4 + (this.dragX < 0 ? this.tab * this.slot() : this.dragX) })
          .animation(this.dragX < 0 ? { curve: curves.springMotion() } : undefined)
        Row() {
          ForEach(tabs, (label: string, i: number) => {
            Stack() {
              if (this.hovered() === i) { Glyph(icons[i], 23, blue) }
              else { Glyph(icons[i], 23, ink) }
              if (i === 1 && this.pending) {
                Circle().width(8).height(8).fill(red).offset({ x: 14, y: -11 })
              }
            }.layoutWeight(1).height(54).borderRadius(27).clickEffect({ level: ClickEffectLevel.LIGHT })
              .accessibilityRole(AccessibilityRoleType.BUTTON).accessibilitySelected(this.tab === i)
              .accessibilityText(label).id('tab-' + i).onClick(() => this.onTab(i))
          }, (label: string) => label)
        }.width(this.barWidth).padding(4)
          .priorityGesture(PanGesture({ direction: PanDirection.Horizontal, distance: 8 })
            .onActionStart((event: GestureEvent) => this.drag(event))
            .onActionUpdate((event: GestureEvent) => this.drag(event))
            .onActionEnd(() => {
              if (this.dragX >= 0) {
                const tab = this.hovered();
                this.dragX = -1;
                this.onTab(tab);
              }
            }).onActionCancel(() => { this.dragX = -1; }))
      }
    }.width(this.minimized ? 48 : this.barWidth).height(this.minimized ? 48 : 62)
      .borderRadius(32).backgroundColor(dockSurface).backdropBlur(24)
      .shadow({ radius: 24, offsetY: 7, color: '#200B1025' })
      .translate({ x: this.minimized ? 8 : 0 }).opacity(this.quickOpen ? 0 : 1)
      .animation({ curve: curves.springMotion(0.34, 0.9) })
      .enabled(!this.quickOpen).accessibilityLevel(this.quickOpen ? 'no-hide-descendants' : 'auto')
      .id('navigation-capsule')

  }

  @Builder
  private shortcuts() {
    Column({ space: 10 }) {
      ForEach(shortcuts, (action: QuickAction, i: number) => {
        Button({ type: ButtonType.Capsule }) {
          Row({ space: 8 }) {
            Stack() { Glyph(action.icon, i ? 18 : 15, action.color) }
              .width(i ? 32 : 26).height(i ? 32 : 26).borderRadius(16).backgroundColor(action.tint)
            Text(action.label).fontColor(ink).fontSize(i ? 16 : 14).fontWeight(FontWeight.Medium)
          }
        }.height(i ? 50 : 44).padding({ left: 9, right: 18 }).backgroundColor(dockSurface).backdropBlur(18)
          .shadow({ radius: 16, color: '#19000000', offsetY: 4 }).id('quick-' + action.key)
          .onClick(() => { this.quickOpen = false; this.onQuick(action.key); })
          .transition(TransitionEffect.OPACITY.combine(TransitionEffect.translate({ y: 16 }))
            .animation({ duration: 160, delay: (4 - i) * 22, curve: Curve.EaseOut }))
      }, (action: QuickAction) => action.key)
    }.alignItems(HorizontalAlign.End)
  }

  build() {
    Column({ space: 12 }) {
      if (this.quickOpen) { this.shortcuts() }
      else if (this.tab === 0 && this.transfers.length > 0) { this.progress() }
      Row() {
        this.bar()
        Blank()
        Button({ type: ButtonType.Circle }) {
          Stack() { Glyph($r('app.media.ic_plus'), 26, ink) }
            .rotate({ angle: this.quickOpen ? 45 : 0 }).animation({ duration: 180, curve: Curve.EaseOut })
        }.width(this.minimized && !this.quickOpen ? 48 : 62).height(this.minimized && !this.quickOpen ? 48 : 62)
          .translate({ x: this.minimized && !this.quickOpen ? -8 : 0 })
          .backgroundColor(dockSurface).backdropBlur(24).shadow({ radius: 22, offsetY: 6, color: '#200B1025' })
          .animation({ curve: curves.springMotion(0.34, 0.9) }).id('add').onClick(() => this.toggleQuick())
          .accessibilityText(this.quickOpen ? '关闭快捷操作' : this.tab === 1 ? '添加设备' : '添加内容')
      }.width('100%').height(62).padding({ left: 5, right: 5 })
        .onAreaChange((_old: Area, area: Area) => { this.barWidth = Math.max(138, Number(area.width) - 82); })
    }.width('100%').constraintSize({ maxWidth: 418 }).padding({ left: 16, right: 16, bottom: 8 })
      .alignItems(HorizontalAlign.End).hitTestBehavior(this.quickOpen || this.minimized ? HitTestMode.Transparent : HitTestMode.Default)
      .linearGradient({ angle: 180, colors: [[softEdge, 0], [this.quickOpen ? softEdge : fade, 0.7],
        [this.quickOpen ? softEdge : bg, 1]] })
  }
}
