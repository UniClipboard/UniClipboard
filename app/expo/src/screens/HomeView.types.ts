import type { SharedValue } from 'react-native-reanimated';

export interface HomeViewProps {
  onOpenSettings: () => void;
  /** 首页进入 / 退出搜索、多选或详情态（据此隐藏底部悬浮导航栏）。 */
  onImmersiveModeChange?: (immersive: boolean) => void;
  /** Android:添加菜单展开态的即时信号,悬浮导航胶囊据此让位于菜单遮罩。 */
  addMenuOpenSignal?: SharedValue<boolean>;
}
