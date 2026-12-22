import React, { type ReactNode } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { RotateCw } from 'lucide-react-native';
import { useTheme } from '@/hooks/useTheme';
import { GlassContainer } from './GlassContainer';

/** iOS 根标签页悬浮顶栏按钮行高度（原生 Liquid Glass 圆钮 44pt） */
export const IOS_TAB_HEADER_ROW_HEIGHT = 44;

/** 状态栏下方到悬浮顶栏的紧凑呼吸间距 */
export const IOS_TAB_HEADER_TOP_GAP = 4;

/** 顶部渐进模糊遮罩超出顶栏底部的柔和过渡高度 */
const TOP_EDGE_FADE_TAIL = 28;

export function iosTabHeaderHeight(topInset: number): number {
  return topInset + IOS_TAB_HEADER_TOP_GAP + IOS_TAB_HEADER_ROW_HEIGHT;
}

/**
 * 顶部渐进遮罩缘（镜像底部悬浮导航栏的 UIScrollEdgeEffect），
 * 让滚动内容从全出血悬浮顶栏背后柔和滑过，同时保证状态栏与无底色标题清晰可读。
 */
export function IosTopEdgeFade({ height, isDark }: { height: number; isDark: boolean }) {
  const topEdgeFadeBg = isDark
    ? 'linear-gradient(to bottom, rgba(0,0,0,0.92) 0%, rgba(0,0,0,0.74) 62%, rgba(0,0,0,0) 100%)'
    : 'linear-gradient(to bottom, rgba(242,242,247,0.94) 0%, rgba(242,242,247,0.76) 62%, rgba(242,242,247,0) 100%)';

  return (
    <View
      pointerEvents="none"
      style={[
        styles.topEdgeFade,
        { height: height + TOP_EDGE_FADE_TAIL },
        { experimental_backgroundImage: topEdgeFadeBg },
      ]}
    />
  );
}

/**
 * iOS 根标签页统一顶栏（剪贴板 / 设备 / 设置三页共用同一组件）：
 * - 左侧：22pt Bold（Apple HIG title2）左对齐标题，严格对齐 16pt 卡片/分组左边距；
 * - 右侧：可选原生 44×44 Liquid Glass 圆形操作按钮组；
 * - 默认叠加顶部渐进遮罩，支持全出血内容从顶栏下方滚过；iPad 展开三栏可关闭 `showEdgeFade`。
 */
export function IosTabHeader({
  title,
  trailing,
  overlay = false,
  showEdgeFade = true,
  topInset,
}: {
  title: string;
  trailing?: ReactNode;
  /** 绝对定位悬浮在页面顶部（用于设备页、设置页直接盖在 SwiftUI NavigationStack 之上） */
  overlay?: boolean;
  /** 是否渲染顶部渐进遮罩（全出血滚动页开启，iPad 静态流式顶栏关闭） */
  showEdgeFade?: boolean;
  /** 外部已有安全区 inset 时可传入，省略则内部读取 */
  topInset?: number;
}) {
  const insets = useSafeAreaInsets();
  const { theme } = useTheme();
  const resolvedTop = topInset ?? insets.top;
  const headerHeight = iosTabHeaderHeight(resolvedTop);

  return (
    <View
      pointerEvents="box-none"
      style={overlay ? styles.overlayWrap : styles.relativeWrap}
    >
      {showEdgeFade ? <IosTopEdgeFade height={headerHeight} isDark={theme.isDark} /> : null}
      <View
        pointerEvents="box-none"
        style={[
          styles.row,
          {
            paddingTop: resolvedTop + IOS_TAB_HEADER_TOP_GAP,
            minHeight: headerHeight,
          },
        ]}
      >
        <Text
          numberOfLines={2}
          accessibilityRole="header"
          style={[styles.title, { color: theme.colors.textPrimary }]}
        >
          {title}
        </Text>
        {trailing}
      </View>
    </View>
  );
}

/**
 * 44×44 原生 Liquid Glass 圆形操作按钮（复用 GlassContainer），
 * 与剪贴板页右上双圆钮及底部悬浮栏「+」圆钮保持完全一致的 iOS 26 液态玻璃质感。
 */
export function IosHeaderGlassButton({
  testID,
  accessibilityLabel,
  onPress,
}: {
  testID?: string;
  accessibilityLabel: string;
  onPress: () => void;
}) {
  const { theme } = useTheme();
  // 与 IosAddActionPills 相同：在 GlassContainer 外补一层与原生 iOS 26 .glass() 采样色一致的轻衬底与描边，
  // 防止 Tab 淡入切换或 SwiftUI Host 合成导致 GlassView 丢失 backdrop 轮廓。
  const surfaceBg = theme.isDark ? 'rgba(255, 255, 255, 0.08)' : 'rgba(255, 255, 255, 0.86)';
  const borderColor = theme.isDark ? 'rgba(255, 255, 255, 0.18)' : 'rgba(0, 0, 0, 0.06)';
  return (
    <View
      style={[
        styles.glassButtonShell,
        { backgroundColor: surfaceBg, borderColor },
        !theme.isDark && styles.glassButtonLightShadow,
      ]}
    >
      <GlassContainer shape="circle" interactive style={styles.glassButton}>
        <Pressable
          testID={testID}
          onPress={onPress}
          accessibilityRole="button"
          accessibilityLabel={accessibilityLabel}
          style={({ pressed }) => [styles.glassButtonTouch, pressed && styles.glassButtonPressed]}
        >
          <RotateCw size={18} color={theme.colors.textPrimary} strokeWidth={2.1} />
        </Pressable>
      </GlassContainer>
    </View>
  );
}

const styles = StyleSheet.create({
  relativeWrap: { position: 'relative' },
  overlayWrap: { position: 'absolute', top: 0, left: 0, right: 0, zIndex: 10 },
  topEdgeFade: { position: 'absolute', top: 0, left: 0, right: 0 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 16,
    gap: 12,
  },
  title: {
    flex: 1,
    minWidth: 0,
    lineHeight: 28,
    fontSize: 22,
    fontWeight: '700',
    letterSpacing: -0.35,
  },
  glassButtonShell: {
    width: IOS_TAB_HEADER_ROW_HEIGHT,
    height: IOS_TAB_HEADER_ROW_HEIGHT,
    borderRadius: IOS_TAB_HEADER_ROW_HEIGHT / 2,
    borderWidth: StyleSheet.hairlineWidth,
  },
  glassButtonLightShadow: {
    shadowColor: '#000000',
    shadowOffset: { width: 0, height: 2 },
    shadowOpacity: 0.07,
    shadowRadius: 8,
  },
  glassButton: {
    width: IOS_TAB_HEADER_ROW_HEIGHT,
    height: IOS_TAB_HEADER_ROW_HEIGHT,
  },
  glassButtonTouch: {
    width: IOS_TAB_HEADER_ROW_HEIGHT,
    height: IOS_TAB_HEADER_ROW_HEIGHT,
    alignItems: 'center',
    justifyContent: 'center',
  },
  glassButtonPressed: {
    opacity: 0.55,
  },
});
