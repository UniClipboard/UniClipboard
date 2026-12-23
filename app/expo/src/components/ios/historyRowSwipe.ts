/**
 * iOS 历史列表行的滑动判定与物理参数（原生 UITableView 贴边圆角分组内嵌质感）：
 * - 右滑（leading）：贴边等比拉出「复制」，越过阈值松手回弹并执行复制；超过阈值后施加橡皮筋阻尼。
 * - 左滑（trailing）：「更多 / 删除」两列贴边按 1:1 比例同步展开，由分组外圆角自然裁切；
 *   松手停在全露位置；越过行宽的 FULL_SWIPE_RATIO 后触发触感并由「删除」弹簧吞并「更多」，松手直接删除。
 */

/** 手指横移超过它才开始识别滑动（点按、竖向滚动不会带出动作） */
export const SWIPE_ACTIVATION = 12;
/** 竖向偏移超过它就让给列表滚动 */
export const SWIPE_VERTICAL_SLOP = 10;

/** 左侧「复制」按钮触发宽度 */
export const LEADING_ACTION_WIDTH = 88;
/** 右侧单个按钮展开宽度（「更多」「删除」各一个） */
export const TRAILING_BUTTON_WIDTH = 74;
export const TRAILING_ACTIONS_WIDTH = TRAILING_BUTTON_WIDTH * 2;

/** 左滑超过行宽的这个比例松手即删除 */
export const FULL_SWIPE_RATIO = 0.55;
/** 超过触发位移后的右滑橡皮筋最大额外行程 */
const LEADING_RUBBER_MAX = 44;
/** 松手速度超过它时按方向判定（pt/s） */
const FLING_VELOCITY = 700;

export type RowSwipeOutcome =
  | { kind: 'close' }
  | { kind: 'copy' }
  | { kind: 'openTrailing' }
  | { kind: 'delete' };

/**
 * 施加平滑橡皮筋阻尼：
 * - 右滑在 LEADING_ACTION_WIDTH 内 1:1 跟手，超出后渐近衰减，避免整行被拖出视野；
 * - 左滑在 72% 行宽内 1:1 跟手，超出后柔和收敛，保留扎实物理手感。
 */
export function applySwipeResistance(rawOffset: number, rowWidth: number): number {
  'worklet';
  if (rawOffset > LEADING_ACTION_WIDTH) {
    const excess = rawOffset - LEADING_ACTION_WIDTH;
    return LEADING_ACTION_WIDTH + (excess * LEADING_RUBBER_MAX) / (excess + LEADING_RUBBER_MAX);
  }
  const leftSoftLimit = rowWidth > 0 ? rowWidth * 0.72 : 280;
  if (rawOffset < -leftSoftLimit) {
    const excess = -rawOffset - leftSoftLimit;
    const cap = rowWidth > 0 ? rowWidth * 0.2 : 76;
    return -(leftSoftLimit + (excess * cap) / (excess + cap));
  }
  return rawOffset;
}

/** 松手时的行位移与速度 → 结果 */
export function resolveRowSwipe(
  offset: number,
  velocityX: number,
  rowWidth: number
): RowSwipeOutcome {
  'worklet';
  if (offset > 0) {
    return offset >= LEADING_ACTION_WIDTH ? { kind: 'copy' } : { kind: 'close' };
  }
  if (rowWidth > 0 && -offset >= rowWidth * FULL_SWIPE_RATIO) return { kind: 'delete' };
  if (velocityX > FLING_VELOCITY) return { kind: 'close' };
  if (-offset >= TRAILING_BUTTON_WIDTH || velocityX < -FLING_VELOCITY) {
    return { kind: 'openTrailing' };
  }
  return { kind: 'close' };
}

/** 右滑是否已越过复制触发阈值 */
export function isCopyArmed(offset: number): boolean {
  'worklet';
  return offset >= LEADING_ACTION_WIDTH;
}

/** 左滑是否已越过全滑删除阈值 */
export function isFullDeleteArmed(offset: number, rowWidth: number): boolean {
  'worklet';
  return rowWidth > 0 && -offset >= rowWidth * FULL_SWIPE_RATIO;
}

/** 滑动中是否已越过会触发动作的阈值（用于一次性触感提示） */
export function isSwipeArmed(offset: number, rowWidth: number): boolean {
  'worklet';
  return isCopyArmed(offset) || isFullDeleteArmed(offset, rowWidth);
}
