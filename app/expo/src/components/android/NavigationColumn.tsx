import { Box, LazyColumn, type LazyColumnProps } from '@expo/ui/jetpack-compose';
import { createModifierWithEventListener, fillMaxSize } from '@expo/ui/jetpack-compose/modifiers';
import { useFloatingNavigationScroll } from './floatingNavigationScroll';

export function NavigationColumn(props: Omit<LazyColumnProps, 'modifiers'>) {
  const report = useFloatingNavigationScroll();
  const list = <LazyColumn {...props} modifiers={[fillMaxSize()]} />;
  if (!report) return list;

  // Expo UI 57 registers modifier events on Box, but not on LazyColumn.
  const scroll = createModifierWithEventListener('unicNavigationScroll', ({ y }) => report(y));
  return <Box modifiers={[fillMaxSize(), scroll]}>{list}</Box>;
}
