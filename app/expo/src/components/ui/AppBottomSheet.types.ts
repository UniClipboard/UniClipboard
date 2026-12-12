import type { ReactNode } from 'react';
import type { ColorValue } from 'react-native';

export interface AppBottomSheetProps {
  visible: boolean;
  onDismiss: () => void;
  /** Android 端的退场动画结束后调用。 */
  onDidDismiss?: () => void;
  children: ReactNode;
  containerColor?: ColorValue;
  /** Android 打开全屏弹层。iOS 使用 large 档位。 */
  fullScreen?: boolean;
}
