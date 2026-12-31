import type { ReactNode } from 'react';
import type { ColorValue } from 'react-native';

export interface AppBottomSheetProps {
  visible: boolean;
  onDismiss: () => void;
  contentReady?: boolean;
  children: ReactNode;
  containerColor?: ColorValue;
  fullScreen?: boolean;
}
