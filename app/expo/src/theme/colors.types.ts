export type Color = string;

export interface ColorScheme {
  // === 文本 / 前景 ===
  /** 主文本 */
  textPrimary: Color;
  /** 次要文本、占位符、次级图标 */
  textSecondary: Color;
  /** 三级文本 */
  textTertiary: Color;
  /** 禁用态文本 */
  textDisabled: Color;

  // === 强调色(品牌 / 交互主色)===
  /** 强调色:M3 primary */
  accent: Color;
  /** 反色表面(snackbar)上的强调色,即 M3 inversePrimary */
  inverseAccent: Color;
  /** 强调色之上的前景 */
  onAccent: Color;
  /** 强调色容器(弱化的强调背景,如次要动作按钮底) */
  accentContainer: Color;
  /** 强调色容器之上的前景 */
  onAccentContainer: Color;

  // === 表面 / 背景(由低到高的层级)===
  /** 页面级底色 */
  background: Color;
  /** 默认表面 */
  surface: Color;
  /** 最低层表面 */
  surfaceLowest: Color;
  /** 低层表面(卡片) */
  surfaceLow: Color;
  /** 中层表面 */
  surfaceMid: Color;
  /** 高层表面(浮层 / pill / sheet) */
  surfaceHigh: Color;
  /** 最高层表面 */
  surfaceHighest: Color;

  // === 线条 ===
  /** 强边框 */
  border: Color;
  /** 细分隔线 */
  separator: Color;

  // === 状态色 ===
  error: Color;
  onError: Color;
  errorContainer: Color;
  onErrorContainer: Color;
  errorContainerBorder: Color;
  success: Color;
  onSuccess: Color;
  successContainer: Color;
  onSuccessContainer: Color;
  successContainerBorder: Color;
  warning: Color;
  onWarning: Color;
  warningContainer: Color;
  onWarningContainer: Color;
  warningContainerBorder: Color;
  info: Color;
  onInfo: Color;
  infoContainer: Color;
  onInfoContainer: Color;
  infoContainerBorder: Color;

  // === 反色表面(snackbar 等)===
  inverseSurface: Color;
  inverseOnSurface: Color;

  // === 遮罩 / 杂项 ===
  /** 轻遮罩层 */
  overlay: Color;
  /** 模态背景遮罩 */
  backdrop: Color;
  messageSuccess: Color;
  messageError: Color;
  white: Color;
  transparent: Color;

  // === Fill 色阶(hover / pressed 状态层)===
  fillPrimary: Color;
  fillSecondary: Color;
  fillTertiary: Color;
  fillQuaternary: Color;
}
