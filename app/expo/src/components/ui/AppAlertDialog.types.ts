import type { ColorValue } from 'react-native';

export interface AppAlertDialogProps {
  visible: boolean;
  /** Android 端需要独立的 Compose Host 时启用。 */
  standalone?: boolean;
  onDismiss: () => void;
  title: string;
  message?: string;
  confirmLabel: string;
  onConfirm: () => void;
  dismissLabel?: string;
  onDismissAction?: () => void;
  containerColor?: ColorValue;
}
