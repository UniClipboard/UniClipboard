import { createContext, useContext } from 'react';
import type { SharedValue } from 'react-native-reanimated';
import type { HomeAddActions } from '@/components/HomeTopBar.types';
import type { MainTabParamList } from '@/navigation/AppNavigator.types';

/** 展开态底部悬浮导航胶囊与右侧「+」圆钮高度（pt），对齐参考录屏实测 62pt。 */
export const IOS_FLOATING_BAR_EXPANDED_HEIGHT = 62;
/** 下滑收起态左右圆形玻璃钮直径（pt），对齐参考录屏实测 48pt。 */
export const IOS_FLOATING_BAR_MINIMIZED_SIZE = 48;
/** 展开态左右屏边距（pt）。 */
export const IOS_FLOATING_BAR_EDGE_EXPANDED = 21;
/** 收起态左右屏边距（pt），让左右圆钮向内对称收拢。 */
export const IOS_FLOATING_BAR_EDGE_MINIMIZED = 29;
/** 展开态导航胶囊与右侧「+」圆钮间距（pt）。 */
export const IOS_FLOATING_BAR_GAP = 10;
/** 收起态相对展开态底边上移量（pt），保持上下中心线完全一致：(62 - 48) / 2 = 7。 */
export const IOS_FLOATING_BAR_MINIMIZED_LIFT =
  (IOS_FLOATING_BAR_EXPANDED_HEIGHT - IOS_FLOATING_BAR_MINIMIZED_SIZE) / 2;

/** 展开态悬浮栏距屏幕底边偏移（pt）：iPhone 全面屏（safeBottom=34）落点 21pt。 */
export function iosFloatingBarBottom(safeBottom: number): number {
  return Math.max(14, safeBottom - 13);
}

/** 列表/表单底部安全留白（pt）：让末行内容完整滚出 62pt 悬浮栏上方并留 16pt 呼吸空间。 */
export function iosFloatingBarClearance(safeBottom: number): number {
  return iosFloatingBarBottom(safeBottom) + IOS_FLOATING_BAR_EXPANDED_HEIGHT + 16;
}

/** 位于悬浮栏正上方 12pt 的首页浮窗（剪贴板读取提示 / 传输进度浮窗）展开态底边距（pt）。 */
export function iosFloatingDockBottom(safeBottom: number): number {
  return iosFloatingBarBottom(safeBottom) + IOS_FLOATING_BAR_EXPANDED_HEIGHT + 12;
}

export interface IosFloatingBarContextValue {
  /** UI 线程驱动的收起态信号（false=62pt 展开，true=48pt 圆形收起）。 */
  minimized: SharedValue<boolean>;
  /** UI 线程驱动的「+」胶囊梯队展开信号（true 时导航胶囊与上方浮窗让位）。 */
  fabOpen: SharedValue<boolean>;
  /** 汇报当前活动标签页的纵向滚动偏移（pt），用于自动收起/展开悬浮栏。 */
  reportScrollOffset: (tab: keyof MainTabParamList, y: number) => void;
  /** 重置收起态（如手动点按左下圆钮或切换标签页）。 */
  expandBar: () => void;
  /** 由首页注册全局「+」快速添加动作。 */
  registerAddActions: (actions: HomeAddActions | null) => void;
  /** 二级页推入/退出时隐藏/恢复底部悬浮栏。 */
  setSubPageHidden: (tab: keyof MainTabParamList, hidden: boolean) => void;
}

export const IosFloatingBarContext = createContext<IosFloatingBarContextValue | null>(null);

export function useIosFloatingBar(): IosFloatingBarContextValue | null {
  return useContext(IosFloatingBarContext);
}
