import { useWindowDimensions } from 'react-native';

// React to width changes, including Android multi-window and rotation.
export type LayoutMode = 'compact' | 'expanded';

export const EXPANDED_MIN_WIDTH = 600;

export function getLayoutMode(width: number): LayoutMode {
  return width >= EXPANDED_MIN_WIDTH ? 'expanded' : 'compact';
}

export function useLayoutMode(): LayoutMode {
  const { width } = useWindowDimensions();
  return getLayoutMode(width);
}
