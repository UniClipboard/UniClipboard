import { ColorMetrics } from '@kit.ArkUI';
import { Device, Binding, deviceName, online } from './Engine';
import { catFeaturesOf } from './shared/fingerprintCat';
import { buildCatPixels } from './shared/catPixels';

export const bg = $r('app.color.bg');
export const ink = $r('app.color.ink');
export const card = $r('app.color.card');
export const subtle = $r('app.color.subtle');
export const blue = $r('app.color.blue');
export const red = $r('app.color.red');
export const green = $r('app.color.green');
export const line = $r('app.color.line');
export const soft = $r('app.color.soft');
export const dockSurface = $r('app.color.dock_surface');
export const softEdge = $r('app.color.soft_edge');
export const fade = $r('app.color.fade');
export const selectedFill = $r('app.color.selected_fill');
export const warning = $r('app.color.warning');
export const coats: string[] = ['纯黑', '橘虎斑', '黑白', '三花', '银虎斑', '奶油白', '玳瑁', '重点色'];

// The window is already edge-to-edge on API 24. Extend only the paint
// layer. Interactive descendants stay within ArkUI's system insets.
@Builder
export function PageBackground(intro: boolean) {
  Row().width('100%').height('100%').backgroundColor(intro ? card : bg)
    .expandSafeArea([SafeAreaType.SYSTEM, SafeAreaType.CUTOUT], [SafeAreaEdge.TOP, SafeAreaEdge.BOTTOM])
    .hitTestBehavior(HitTestMode.None)
}

export function bytes(size: number): string {
  if (size < 1024) return size + ' B';
  if (size < 1048576) return (size / 1024).toFixed(1) + ' KB';
  if (size < 1073741824) return (size / 1048576).toFixed(1) + ' MB';
  return (size / 1073741824).toFixed(1) + ' GB';
}

function tint(color: ResourceColor): ColorFilter {
  const rgb = ColorMetrics.resourceColor(color);
  return new ColorFilter([0, 0, 0, 0, rgb.red / 255, 0, 0, 0, 0, rgb.green / 255,
    0, 0, 0, 0, rgb.blue / 255, 0, 0, 0, 1, 0]);
}

@Builder
export function Glyph(icon: Resource, size: number, color: ResourceColor) {
  Image(icon).width(size).height(size).colorFilter(tint(color)).draggable(false)
}

@Builder
export function Tile(icon: Resource, color: ResourceColor, size: number, solid: boolean) {
  Stack() {
    Row().width(size).height(size).borderRadius(size * 0.27).backgroundColor(color).opacity(solid ? 1 : 0.13)
    Glyph(icon, size * 0.61, solid ? bg : color)
  }.width(size).height(size).borderRadius(size * 0.27)
}

@Builder
export function Arrow() {
  Glyph($r('app.media.ic_chevron_right'), 17, subtle)
}

@Builder
export function DividerRow(left: number) {
  Row() { Divider().color(line).strokeWidth(0.6) }.width('100%').padding({ left: left })
}

@Builder
export function SectionTitle(title: string) {
  Text(title).width('100%').fontSize(14).fontColor(subtle).fontWeight(FontWeight.Medium)
    .padding({ left: 14, right: 12, top: 21, bottom: 8 })
}

@Builder
export function Explanation(label: string) {
  Text(label).fontSize(13).lineHeight(18).fontColor(subtle)
    .width('100%').padding({ left: 14, right: 14, top: 7 })
}

@Builder
export function Primary(label: string, action: () => void, active: boolean) {
  Button(label).fontWeight(FontWeight.Medium).fontSize(17).fontColor(bg).backgroundColor(ink)
    .height(50).width('100%').enabled(active).onClick(action)
}

@Builder
export function Dismiss(action: () => void) {
  Button({ type: ButtonType.Circle }) {
    Stack() { Glyph($r('app.media.ic_x'), 18, subtle) }
      .width(34).height(34).borderRadius(17).backgroundColor(card)
  }.width(44).height(44).backgroundColor(Color.Transparent).accessibilityText('关闭')
    .id('dismiss').onClick(action)
}

export function deviceIcon(peer: Device): Resource {
  if (peer.device_info?.kind === 'phone') return $r('app.media.ic_smartphone');
  if (peer.device_info?.kind === 'tablet') return $r('app.media.ic_tablet');
  return $r('app.media.ic_laptop');
}

export function peerStatus(peer: Device): string {
  const links = (peer.bindings ?? []).filter((b: Binding) => b.state === 'authorized');
  if (peer.trust !== 'trusted') return '待核对';
  if (online(peer)) return '已连接';
  if (links.some((l: Binding) => l.connection === 'connecting')) return '连接中';
  if (links.some((l: Binding) => l.connection === 'connected')) return '已暂停';
  return '离线';
}

export function peerColor(peer: Device): ResourceColor {
  switch (peerStatus(peer)) {
    case '已连接': return green;
    case '连接中': return blue;
    case '已暂停': return '#FF9500';
    case '待核对': return '#FF9500';
    default: return '#C7C7CE';
  }
}

@Component
export struct Cat {
  @Prop fingerprint: string;
  @Prop side: number = 40;
  private context: CanvasRenderingContext2D = new CanvasRenderingContext2D(new RenderingContextSettings(false));
  build() {
    Canvas(this.context).width(this.side).height(this.side * 0.9).onReady(() => {
      const features = catFeaturesOf(this.fingerprint);
      if (!features) return;
      const pixels = buildCatPixels(features);
      const step = this.side / 20;
      for (let i = 0; i < pixels.length; i++) {
        const pixel = pixels[i];
        this.context.fillStyle = pixel.fill;
        this.context.fillRect(pixel.x * step, pixel.y * step, step, step);
      }
    }).accessibilityText('设备指纹图案')
  }
}

@Builder
export function Avatar(peer: Device, size: number) {
  Stack({ alignContent: Alignment.BottomEnd }) {
    if (peer.fingerprint && catFeaturesOf(peer.fingerprint)) {
      Cat({ fingerprint: peer.fingerprint, side: size })
    } else {
      Tile(deviceIcon(peer), '#777881', size, false)
    }
    Stack() { Glyph(deviceIcon(peer), 12, subtle) }.width(16).height(16)
      .backgroundColor(card).borderRadius(8).offset({ x: 3, y: 3 })
  }.width(size).height(size).accessibilityText(deviceName(peer))
}
