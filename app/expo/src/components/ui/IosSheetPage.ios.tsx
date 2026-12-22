import React, { createContext, useContext } from 'react';
import { Form, Section, Spacer, Toolbar, VStack } from '@expo/ui/swift-ui';
import {
  accessibilityHidden,
  background,
  frame,
  listRowBackground,
  listRowInsets,
  listRowSeparator,
  listSectionMargins,
  listStyle,
  navigationTitle,
  scrollContentBackground,
  scrollDismissesKeyboard,
  tint,
  useScrollGeometryChange,
  type ModifierConfig,
} from '@expo/ui/swift-ui/modifiers';
import { useSafeAreaInsets } from 'react-native-safe-area-context';

import type { MainTabParamList } from '@/navigation/AppNavigator.types';
import {
  iosFloatingBarClearance,
  useIosFloatingBar,
} from '@/navigation/ios/iosFloatingBarContext';
import { iosAccentColor, iosColors } from '@/theme/iosDesignTokens';
import { SheetHeader, type SheetHeaderProps } from './SheetHeader';

export interface IosSheetPageProps extends SheetHeaderProps {
  children: React.ReactNode;
  spacing?: number;
  modifiers?: ModifierConfig[];
  tabRoot?: boolean;
  /** 根标签页标识：用于在 SwiftUI Form 滚动时联动收起/展开底部悬浮导航栏并预留底部滚动留白。 */
  scrollTab?: keyof MainTabParamList;
}

export interface IosSheetFormProps {
  children: React.ReactNode;
  modifiers?: ModifierConfig[];
}

/**
 * Chrome context for SwiftUI pages on iOS:
 * - sheet: presented inside a bottom sheet with a compact `SheetHeader`
 * - navigation: pushed inside a SwiftUI `NavigationStack`, using the native navigation bar
 */
export interface IosPageChrome {
  kind: 'sheet' | 'navigation';
}

const IosPageChromeContext = createContext<IosPageChrome>({ kind: 'sheet' });
const IosTabRootScrollContext = createContext<keyof MainTabParamList | null>(null);

export function IosPageChromeProvider({
  value,
  children,
}: {
  value: IosPageChrome;
  children: React.ReactNode;
}) {
  return <IosPageChromeContext.Provider value={value}>{children}</IosPageChromeContext.Provider>;
}

export function useIosPageChrome(): IosPageChrome {
  return useContext(IosPageChromeContext);
}

const sheetPageBackgroundColor = iosColors?.systemGroupedBackground ?? '#F2F2F7';
const sheetPageBaseModifiers = [
  frame({ maxWidth: Infinity, maxHeight: Infinity, alignment: 'top' }),
  background(sheetPageBackgroundColor),
  ...(iosAccentColor ? [tint(iosAccentColor)] : []),
];
const sheetFormBaseModifiers = [
  listStyle('insetGrouped'),
  scrollContentBackground('hidden'),
  scrollDismissesKeyboard('interactively'),
  background(sheetPageBackgroundColor),
];

export function IosSheetPage({
  title,
  left,
  right,
  leftSlots,
  rightSlots,
  compactSides,
  children,
  spacing = 0,
  modifiers = [],
  tabRoot = false,
  scrollTab,
}: IosSheetPageProps) {
  const chrome = useIosPageChrome();
  if (tabRoot) {
    // 根标签页顶部由外层统一的 IosTabHeader 悬浮渲染（与首页全出血顶栏及顶部渐进遮罩完全一致），
    // 此处仅提供滚动上下文并把整张页面交由 IosSheetForm 全出血滚过顶栏背后。
    return (
      <IosTabRootScrollContext.Provider value={scrollTab ?? null}>
        <VStack spacing={spacing} modifiers={[...sheetPageBaseModifiers, ...modifiers]}>
          {children}
        </VStack>
      </IosTabRootScrollContext.Provider>
    );
  }
  if (chrome.kind === 'navigation') {
    const trailing = rightSlots ? rightSlots.filter(Boolean) : right ? [right] : [];
    const page = (
      <VStack
        spacing={spacing}
        modifiers={[
          ...sheetPageBaseModifiers,
          ...modifiers,
          ...(trailing.length ? [] : [navigationTitle(title)]),
        ]}
      >
        {children}
      </VStack>
    );
    if (!trailing.length) return page;
    return (
      <Toolbar modifiers={[navigationTitle(title)]}>
        {page}
        <Toolbar.Content>{trailing}</Toolbar.Content>
      </Toolbar>
    );
  }
  return (
    <VStack spacing={spacing} modifiers={[...sheetPageBaseModifiers, ...modifiers]}>
      <SheetHeader
        title={title}
        left={left}
        right={right}
        leftSlots={leftSlots}
        rightSlots={rightSlots}
        compactSides={compactSides}
      />
      {children}
    </VStack>
  );
}

export function IosSheetForm({ children, modifiers = [] }: IosSheetFormProps) {
  const scrollTab = useContext(IosTabRootScrollContext);
  const floatingBar = useIosFloatingBar();
  const insets = useSafeAreaInsets();
  const scrollGeometryModifier = useScrollGeometryChange(
    scrollTab && floatingBar
      ? (geometry) => {
          floatingBar.reportScrollOffset(scrollTab, geometry.contentOffsetY);
        }
      : undefined
  );
  const bottomClearance = Math.max(64, iosFloatingBarClearance(insets.bottom) - insets.bottom);

  return (
    <Form
      modifiers={[
        ...sheetFormBaseModifiers,
        ...(scrollGeometryModifier ? [scrollGeometryModifier] : []),
        ...modifiers,
      ]}
    >
      {scrollTab ? (
        <Section modifiers={[listSectionMargins({ edges: 'vertical', length: 0 })]}>
          <Spacer
            modifiers={[
              frame({ height: 4 }),
              listRowInsets({ top: 0, leading: 0, bottom: 0, trailing: 0 }),
              listRowBackground('transparent'),
              listRowSeparator('hidden'),
              accessibilityHidden(true),
            ]}
          />
        </Section>
      ) : null}
      {children}
      {scrollTab ? (
        <Section>
          <Spacer
            modifiers={[
              frame({ height: bottomClearance }),
              listRowBackground('transparent'),
              listRowSeparator('hidden'),
              accessibilityHidden(true),
            ]}
          />
        </Section>
      ) : null}
    </Form>
  );
}
