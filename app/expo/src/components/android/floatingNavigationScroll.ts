import { createContext, useCallback, useContext, useRef } from 'react';
import { useFocusEffect, useIsFocused } from '@react-navigation/native';
import { useDerivedValue, withTiming, type SharedValue } from 'react-native-reanimated';
import { floatingBarMinimized } from '@/navigation/floatingBarScroll';

export const FloatingNavigationScroll = createContext<SharedValue<boolean> | null>(null);

export function useFloatingNavigationScroll() {
  const minimized = useContext(FloatingNavigationScroll);
  const focused = useIsFocused();
  const previous = useRef(0);

  useFocusEffect(useCallback(() => {
    if (minimized) minimized.value = false;
  }, [minimized]));

  const report = useCallback((offset: number) => {
    const y = Math.max(0, offset);
    const next = floatingBarMinimized(y, previous.current);
    previous.current = y;
    if (focused && minimized && next !== undefined) minimized.value = next;
  }, [focused, minimized]);

  return minimized ? report : undefined;
}

export const MINI_SIZE = 48;

export function useFloatingNavigationMotion() {
  const minimized = useContext(FloatingNavigationScroll);
  const collapse = useDerivedValue(() => withTiming(minimized?.value ? 1 : 0, { duration: 200 }));
  return { minimized, collapse };
}
