import type React from 'react';
import type { useTheme } from '@/hooks/useTheme';

export interface SelectModeBottomBarProps {
  disabled: boolean;
  onCopy: () => void;
  onShare: () => void;
  onDelete: () => void;
  theme: ReturnType<typeof useTheme>['theme'];
}

export interface SelectModeBottomBarContainerProps {
  bottomInset: number;
  theme: ReturnType<typeof useTheme>['theme'];
  children: React.ReactNode;
}
