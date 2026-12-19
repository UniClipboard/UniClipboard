import { useEffect, useLayoutEffect } from 'react';
import type { MainTabParamList } from '@/navigation/AppNavigator.types';
import { useIosFloatingBar } from './iosFloatingBarContext';

/**
 * iOS 标签页内的 SwiftUI NavigationStack 推入二级页面时隐藏底部悬浮导航栏，回到根页再显示。
 * 悬浮导航栏只属于各标签的根页，二级页面全屏展示自己的内容。
 */
export function useHideTabBarOnSubPage(
  path: readonly string[],
  tab: keyof MainTabParamList
) {
  const floatingBar = useIosFloatingBar();
  const onSubPage = path.length > 0;

  useLayoutEffect(() => {
    floatingBar?.setSubPageHidden(tab, onSubPage);
  }, [floatingBar, tab, onSubPage]);

  useEffect(() => () => floatingBar?.setSubPageHidden(tab, false), [floatingBar, tab]);
}
