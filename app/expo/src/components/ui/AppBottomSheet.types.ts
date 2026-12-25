import type { ReactNode } from 'react';
import type { ColorValue } from 'react-native';

export interface AppBottomSheetProps {
  visible: boolean;
  onDismiss: () => void;
  /** Android 端的退场动画结束后调用。 */
  onDidDismiss?: () => void;
  contentReady?: boolean;
  children: ReactNode;
  containerColor?: ColorValue;
  /** Android 打开全屏弹层。iOS 使用 large 档位。 */
  fullScreen?: boolean;
  /** Android 端固定面板高度占窗口高度的比例（如 0.78），用于含动态内容区时锁死顶部位置，消除垂直跳动。 */
  fixedHeightRatio?: number;
}
