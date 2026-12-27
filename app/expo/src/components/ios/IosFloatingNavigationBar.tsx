import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Pressable,
  StyleSheet,
  Text,
  View,
  useWindowDimensions,
} from 'react-native';
import type { BottomTabBarProps } from '@react-navigation/bottom-tabs';
import { useTranslation } from 'react-i18next';
import {
  ClipboardList,
  MonitorSmartphone,
  Plus,
  Settings,
  type LucideIcon,
} from 'lucide-react-native';
import * as Haptics from 'expo-haptics';
import { Gesture, GestureDetector } from 'react-native-gesture-handler';
import Animated, {
  Easing,
  interpolate,
  useAnimatedReaction,
  useAnimatedStyle,
  useDerivedValue,
  useReducedMotion,
  useSharedValue,
  withSpring,
  withTiming,
  type SharedValue,
} from 'react-native-reanimated';
import { scheduleOnRN } from 'react-native-worklets';
import { GlassContainer } from '@/components/ui';
import type { HomeAddActions } from '@/components/HomeTopBar.types';
import { useTheme } from '@/hooks/useTheme';
import type { MainTabParamList } from '@/navigation/AppNavigator.types';
import {
  IOS_FLOATING_BAR_EDGE_EXPANDED,
  IOS_FLOATING_BAR_EDGE_MINIMIZED,
  IOS_FLOATING_BAR_EXPANDED_HEIGHT,
  IOS_FLOATING_BAR_GAP,
  IOS_FLOATING_BAR_MINIMIZED_LIFT,
  IOS_FLOATING_BAR_MINIMIZED_SIZE,
  iosFloatingBarBottom,
} from '@/navigation/ios/iosFloatingBarContext';
import { iosColors, iosSystemColor, iosSystemHex } from '@/theme/iosDesignTokens';
import { IosAddActionPills } from './IosAddActionPills';

const TAB_ICONS: Record<keyof MainTabParamList, LucideIcon> = {
  Clipboard: ClipboardList,
  Devices: MonitorSmartphone,
  Preferences: Settings,
};

const PILL_INSET = 4;
const INDICATOR_HEIGHT = IOS_FLOATING_BAR_EXPANDED_HEIGHT - PILL_INSET * 2; // 54pt
const MAX_PILL_WIDTH = 304;
const DRAG_ACTIVATION_DISTANCE = 8;

const MORPH_SPRING = { damping: 24, stiffness: 280, mass: 0.85 };
const INDICATOR_SPRING = { damping: 24, stiffness: 320, mass: 0.82 };
const HIDE_TIMING = { duration: 220, easing: Easing.in(Easing.cubic) };
const SHOW_SPRING = { damping: 22, stiffness: 260, mass: 0.85 };
const FAB_ROTATE_SPRING = { damping: 18, stiffness: 260, mass: 0.72 };

export interface IosFloatingNavigationBarProps extends BottomTabBarProps {
  /** 搜索 / 多选 / 详情页 / 二级页打开时整组隐藏。 */
  hidden: boolean;
  /** UI 线程驱动的下滑收起状态（true=48pt 圆形收起，false=62pt 胶囊展开）。 */
  minimized: SharedValue<boolean>;
  /** UI 线程驱动的「+」胶囊梯队展开信号，同步给首页浮窗让位。 */
  fabOpenSignal: SharedValue<boolean>;
  /** 点击收起态左下圆钮时调用，立即恢复展开态。 */
  onExpandBar: () => void;
  /** 全局「+」按钮动作（来自已挂载的首页控制器）。 */
  addActions: HomeAddActions | null;
  /** 在非剪贴板页触发「+」动作前切回剪贴板页，让用户立刻看到新增内容或进度。 */
  onBeforeGlobalAddAction?: () => void;
}

/**
 * iOS 重新设计的悬浮导航栏（对照参考录屏 + Liquid Glass 胶囊梯队原型）：
 * - 展开态（62pt）：左侧纯图标 Liquid Glass 胶囊（剪贴板 / 设备 / 设置）+ 右侧独立 62pt「+」圆钮；
 * - 下滑收起态（48pt）：左侧收缩为左下 48×48 当前页图标圆钮，右侧「+」同步缩至 48×48，让出中部视野；
 * - 点击收起态左下圆钮：立即弹回完整 3-Tab 胶囊；
 * - 展开态支持按住胶囊横向拖拽切换 Tab（带触感刻度反馈）；
 * - 点击右下「+」：图标旋转 45° 变为 ×，左侧导航胶囊柔和退让，上方交错弹出 Liquid Glass 胶囊梯队。
 */
export function IosFloatingNavigationBar({
  state,
  descriptors,
  navigation,
  insets,
  hidden,
  minimized,
  fabOpenSignal,
  onExpandBar,
  addActions,
  onBeforeGlobalAddAction,
}: IosFloatingNavigationBarProps) {
  const { t } = useTranslation('home');
  const { theme } = useTheme();
  const { width: screenWidth } = useWindowDimensions();
  const reduceMotion = useReducedMotion();

  const [fabOpen, setFabOpen] = useState(false);
  const [hoveredIndex, setHoveredIndex] = useState<number | null>(null);
  const [minimizedAccessible, setMinimizedAccessible] = useState(false);

  const selectedIndex = state.index;
  const tabCount = state.routes.length;

  // 胶囊展开态宽度：左右边距 21pt，右侧留 62pt 圆钮 + 10pt 间距，iPad/宽屏上限 304pt
  const availablePillWidth =
    screenWidth -
    insets.left -
    insets.right -
    IOS_FLOATING_BAR_EDGE_EXPANDED * 2 -
    IOS_FLOATING_BAR_EXPANDED_HEIGHT -
    IOS_FLOATING_BAR_GAP;
  const expandedPillWidth = Math.max(186, Math.min(MAX_PILL_WIDTH, availablePillWidth));
  const slotWidth = (expandedPillWidth - PILL_INSET * 2) / tabCount;
  const baseBottom = iosFloatingBarBottom(insets.bottom);

  // 同步 fabOpen 到 SharedValue，且整栏隐藏或切换 Tab 时自动关闭胶囊梯队
  useEffect(() => {
    fabOpenSignal.value = fabOpen;
  }, [fabOpen, fabOpenSignal]);

  useEffect(() => {
    if (hidden && fabOpen) {
      setFabOpen(false);
    }
  }, [hidden, fabOpen]);

  // 仅在收起态实际切换时同步到 React，用于无障碍焦点与命中目标切换
  const syncMinimizedA11y = useCallback((next: boolean) => {
    setMinimizedAccessible((prev) => (prev === next ? prev : next));
  }, []);

  useAnimatedReaction(
    () => minimized.value && !fabOpenSignal.value,
    (next, prev) => {
      if (next !== prev) {
        scheduleOnRN(syncMinimizedA11y, next);
      }
    },
    [syncMinimizedA11y]
  );

  const minimizeProgress = useDerivedValue(() => {
    const target = minimized.value && !fabOpenSignal.value ? 1 : 0;
    return reduceMotion ? target : withSpring(target, MORPH_SPRING);
  });

  // 整组显示/隐藏动画（搜索、多选、详情、二级页）
  const hiddenShared = useSharedValue(hidden);
  useEffect(() => {
    hiddenShared.value = hidden;
  }, [hidden, hiddenShared]);

  const barVisible = useDerivedValue(() => {
    const target = hiddenShared.value ? 0 : 1;
    if (reduceMotion) return target;
    return target === 0 ? withTiming(0, HIDE_TIMING) : withSpring(1, SHOW_SPRING);
  });

  // 「+」展开时左侧 Tab 胶囊柔和退让
  const fabProgress = useDerivedValue(() => {
    const target = fabOpenSignal.value ? 1 : 0;
    if (reduceMotion) return target;
    return withSpring(target, FAB_ROTATE_SPRING);
  });

  // 指示器位置 + 横向拖拽跟手
  const targetIndexShared = useSharedValue(selectedIndex);
  const indicatorOffset = useSharedValue(selectedIndex * slotWidth);
  const dragging = useSharedValue(0);
  const dragX = useSharedValue(selectedIndex * slotWidth);
  const hoveredShared = useSharedValue(-1);
  const slotWidthShared = useSharedValue(slotWidth);
  const tabCountShared = useSharedValue(tabCount);

  useEffect(() => {
    slotWidthShared.value = slotWidth;
    tabCountShared.value = tabCount;
    targetIndexShared.value = selectedIndex;
    const nextOffset = selectedIndex * slotWidth;
    indicatorOffset.value = reduceMotion ? nextOffset : withSpring(nextOffset, INDICATOR_SPRING);
  }, [selectedIndex, slotWidth, tabCount, reduceMotion, slotWidthShared, tabCountShared, targetIndexShared, indicatorOffset]);

  const items = useMemo(
    () =>
      state.routes.map((route, index) => {
        const name = route.name as keyof MainTabParamList;
        const options = descriptors[route.key].options;
        const label = options.title ?? route.name;
        const badge = options.tabBarBadge;
        const badgeCount = typeof badge === 'number' && badge > 0 ? badge : null;
        // Text badges use a dot and expose the full status to VoiceOver.
        const warning = typeof badge === 'string' ? { text: badge } : undefined;
        const selected = state.index === index;
        const onPress = () => {
          const event = navigation.emit({
            type: 'tabPress',
            target: route.key,
            canPreventDefault: true,
          });
          if (!selected && !event.defaultPrevented) {
            navigation.navigate(route.name, route.params);
          }
        };
        return { key: route.key, name, label, badgeCount, warning, selected, onPress };
      }),
    [state.routes, state.index, descriptors, navigation]
  );

  const itemsRef = useRef(items);
  itemsRef.current = items;

  const triggerSelectionHaptic = useCallback(() => {
    Haptics.selectionAsync().catch(() => {});
  }, []);

  const activateTab = useCallback((index: number) => {
    setHoveredIndex(null);
    const item = itemsRef.current[index];
    if (item) {
      Haptics.selectionAsync().catch(() => {});
      item.onPress();
    }
  }, []);

  const handleExpandTap = useCallback(() => {
    Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    onExpandBar();
  }, [onExpandBar]);

  const toggleFab = useCallback(() => {
    if (!addActions) return;
    Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium).catch(() => {});
    setFabOpen((prev) => !prev);
  }, [addActions]);

  const wrappedAddActions = useMemo<HomeAddActions | null>(() => {
    if (!addActions) return null;
    const wrap = (fn: () => void) => () => {
      onBeforeGlobalAddAction?.();
      fn();
    };
    return {
      onTakePhoto: wrap(addActions.onTakePhoto),
      onPickImage: wrap(addActions.onPickImage),
      onPickFile: wrap(addActions.onPickFile),
      onUploadClipboard: wrap(addActions.onUploadClipboard),
      onSync: wrap(addActions.onSync),
    };
  }, [addActions, onBeforeGlobalAddAction]);

  // 横向滑动胶囊即可拖着玻璃指示器切换 Tab
  const panGesture = useMemo(
    () =>
      Gesture.Pan()
        .activeOffsetX([-DRAG_ACTIVATION_DISTANCE, DRAG_ACTIVATION_DISTANCE])
        .failOffsetY([-20, 20])
        .onStart((event) => {
          if (minimized.value || fabOpenSignal.value) return;
          dragging.value = 1;
          const sw = slotWidthShared.value;
          const count = tabCountShared.value;
          const maxOffset = (count - 1) * sw;
          const clamped = Math.max(0, Math.min(maxOffset, event.x - PILL_INSET - sw / 2));
          dragX.value = clamped;
          const idx = Math.max(0, Math.min(count - 1, Math.floor((event.x - PILL_INSET) / sw)));
          hoveredShared.value = idx;
          scheduleOnRN(setHoveredIndex, idx);
        })
        .onUpdate((event) => {
          if (dragging.value === 0) return;
          const sw = slotWidthShared.value;
          const count = tabCountShared.value;
          const maxOffset = (count - 1) * sw;
          dragX.value = Math.max(0, Math.min(maxOffset, event.x - PILL_INSET - sw / 2));
          const idx = Math.max(0, Math.min(count - 1, Math.floor((event.x - PILL_INSET) / sw)));
          if (idx !== hoveredShared.value) {
            hoveredShared.value = idx;
            scheduleOnRN(setHoveredIndex, idx);
            scheduleOnRN(triggerSelectionHaptic);
          }
        })
        .onFinalize((_event, success) => {
          if (dragging.value === 0) return;
          const idx = success ? hoveredShared.value : -1;
          dragging.value = 0;
          hoveredShared.value = -1;
          const targetIdx = idx >= 0 ? idx : targetIndexShared.value;
          indicatorOffset.value = withSpring(targetIdx * slotWidthShared.value, INDICATOR_SPRING);
          if (idx >= 0) {
            scheduleOnRN(activateTab, idx);
          } else {
            scheduleOnRN(setHoveredIndex, null);
          }
        }),
    [
      activateTab,
      dragging,
      dragX,
      fabOpenSignal,
      hoveredShared,
      indicatorOffset,
      minimized,
      slotWidthShared,
      tabCountShared,
      targetIndexShared,
      triggerSelectionHaptic,
    ]
  );

  // 动态几何：展开 62pt 胶囊 <-> 收起 48pt 圆钮
  const barLayerStyle = useAnimatedStyle(() => ({
    opacity: Math.max(0, Math.min(1, barVisible.value)),
    transform: [{ translateY: (1 - barVisible.value) * (IOS_FLOATING_BAR_EXPANDED_HEIGHT + baseBottom + 24) }],
  }));

  const pillContainerStyle = useAnimatedStyle(() => {
    const m = minimizeProgress.value;
    const f = fabProgress.value;
    const width = interpolate(m, [0, 1], [expandedPillWidth, IOS_FLOATING_BAR_MINIMIZED_SIZE]);
    const height = interpolate(
      m,
      [0, 1],
      [IOS_FLOATING_BAR_EXPANDED_HEIGHT, IOS_FLOATING_BAR_MINIMIZED_SIZE]
    );
    const left =
      insets.left +
      interpolate(m, [0, 1], [IOS_FLOATING_BAR_EDGE_EXPANDED, IOS_FLOATING_BAR_EDGE_MINIMIZED]);
    const bottom = baseBottom + interpolate(m, [0, 1], [0, IOS_FLOATING_BAR_MINIMIZED_LIFT]);

    return {
      width,
      height,
      borderRadius: height / 2,
      left,
      bottom,
      opacity: Math.max(0, 1 - f),
      transform: [{ translateY: f * 14 }, { scale: 1 - f * 0.1 }],
    };
  });

  const indicatorStyle = useAnimatedStyle(() => {
    const m = minimizeProgress.value;
    const x = dragging.value > 0 ? dragX.value : indicatorOffset.value;
    const scale = dragging.value > 0 ? 1.04 : 1;
    return {
      opacity: Math.max(0, 1 - m * 2.2),
      transform: [{ translateX: x }, { scale }],
    };
  });

  const expandedRowStyle = useAnimatedStyle(() => {
    const m = minimizeProgress.value;
    return {
      opacity: Math.max(0, 1 - m * 1.9),
      transform: [{ scale: interpolate(m, [0, 1], [1, 0.82]) }],
    };
  });

  const minimizedIconStyle = useAnimatedStyle(() => {
    const m = minimizeProgress.value;
    return {
      opacity: Math.max(0, (m - 0.32) / 0.68),
      transform: [{ scale: interpolate(m, [0, 1], [0.76, 1]) }],
    };
  });

  // 右侧独立「+」圆钮：展开 62×62 <-> 收起 48×48；展开胶囊梯队时回弹至 62×62 视觉更稳
  const trailingButtonStyle = useAnimatedStyle(() => {
    const m = minimizeProgress.value;
    const size = interpolate(
      m,
      [0, 1],
      [IOS_FLOATING_BAR_EXPANDED_HEIGHT, IOS_FLOATING_BAR_MINIMIZED_SIZE]
    );
    const right =
      insets.right +
      interpolate(m, [0, 1], [IOS_FLOATING_BAR_EDGE_EXPANDED, IOS_FLOATING_BAR_EDGE_MINIMIZED]);
    const bottom = baseBottom + interpolate(m, [0, 1], [0, IOS_FLOATING_BAR_MINIMIZED_LIFT]);

    return {
      width: size,
      height: size,
      borderRadius: size / 2,
      right,
      bottom,
    };
  });

  const fabIconStyle = useAnimatedStyle(() => {
    const m = minimizeProgress.value;
    const f = fabProgress.value;
    const iconScale = interpolate(m, [0, 1], [1, 0.86]);
    return {
      transform: [{ rotate: `${f * 45}deg` }, { scale: iconScale }],
    };
  });

  // 胶囊梯队锚点随右侧「+」钮展开/收起位置实时对齐
  const pillsBottomOffset = useDerivedValue(() => {
    const m = minimizeProgress.value;
    const size = interpolate(
      m,
      [0, 1],
      [IOS_FLOATING_BAR_EXPANDED_HEIGHT, IOS_FLOATING_BAR_MINIMIZED_SIZE]
    );
    const bottom = baseBottom + interpolate(m, [0, 1], [0, IOS_FLOATING_BAR_MINIMIZED_LIFT]);
    return bottom + size + 12;
  });

  const pillsRightInset = useDerivedValue(
    () =>
      insets.right +
      interpolate(
        minimizeProgress.value,
        [0, 1],
        [IOS_FLOATING_BAR_EDGE_EXPANDED, IOS_FLOATING_BAR_EDGE_MINIMIZED]
      )
  );

  // 色彩：对齐参考录屏（深色系统蓝 #6AA9FF + 纯白非选中图标；浅色系统蓝 #007AFF + 深灰非选中图标）
  const activeColor = theme.isDark ? '#6AA9FF' : '#007AFF';
  const inactiveColor = theme.isDark ? '#F4F5F7' : '#1C1C1E';
  const indicatorBg = theme.isDark ? 'rgba(18, 19, 23, 0.56)' : 'rgba(0, 0, 0, 0.075)';
  const indicatorBorder = theme.isDark ? 'rgba(255, 255, 255, 0.09)' : 'rgba(255, 255, 255, 0.65)';
  const edgeHex = theme.isDark
    ? iosSystemHex.groupedBackground.dark
    : iosSystemHex.groupedBackground.light;
  const edgeFadeBg = theme.isDark
    ? `linear-gradient(to bottom, rgba(0,0,0,0) 0%, rgba(0,0,0,0.52) 55%, rgba(0,0,0,0.88) 100%)`
    : `linear-gradient(to bottom, rgba(242,242,247,0) 0%, rgba(242,242,247,0.62) 55%, ${edgeHex} 100%)`;

  const highlightedIndex = hoveredIndex ?? selectedIndex;
  const activeItem = items[selectedIndex] ?? items[0];
  const ActiveIcon = TAB_ICONS[activeItem.name];

  const barBandHeight = baseBottom + IOS_FLOATING_BAR_EXPANDED_HEIGHT + 24;

  return (
    <>
      {/* 底部渐进遮罩缘（模拟 iOS 26 UIScrollEdgeEffect，让滚过玻璃背后的内容层次柔和） */}
      <Animated.View
        pointerEvents="none"
        style={[
          s.bottomEdgeFade,
          { height: baseBottom + IOS_FLOATING_BAR_EXPANDED_HEIGHT + 38 },
          { experimental_backgroundImage: edgeFadeBg },
          barLayerStyle,
        ]}
      />

      {/* 「+」Liquid Glass 胶囊梯队（仅在展开/退场期间挂载全屏遮罩，关闭时不占任何触控层） */}
      {wrappedAddActions ? (
        <IosAddActionPills
          open={fabOpen}
          onClose={() => setFabOpen(false)}
          actions={wrappedAddActions}
          theme={theme}
          bottomOffset={pillsBottomOffset}
          horizontalInset={pillsRightInset}
        />
      ) : null}

      {/* 底部悬浮主层：只覆盖底部悬浮栏带，绝不盖住上方内容触控区 */}
      <Animated.View
        pointerEvents={hidden ? 'none' : 'box-none'}
        style={[s.barLayer, { height: barBandHeight }, barLayerStyle]}
      >
        <GestureDetector gesture={panGesture}>
          <Animated.View
            testID="main-tab-bar"
            accessibilityRole="tablist"
            pointerEvents={fabOpen ? 'none' : 'auto'}
            style={[s.pillOuter, pillContainerStyle]}
          >
            <GlassContainer shape="capsule" interactive style={StyleSheet.absoluteFill}>
              {/* 选中态内嵌玻璃胶囊底板 */}
              <Animated.View
                pointerEvents="none"
                style={[
                  s.indicator,
                  {
                    width: slotWidth,
                    backgroundColor: indicatorBg,
                    borderColor: indicatorBorder,
                  },
                  indicatorStyle,
                ]}
              />

              {/* 展开态：3 个纯图标 Tab */}
              <Animated.View
                pointerEvents={minimizedAccessible ? 'none' : 'auto'}
                accessibilityElementsHidden={minimizedAccessible}
                importantForAccessibility={minimizedAccessible ? 'no-hide-descendants' : 'auto'}
                style={[s.tabRow, expandedRowStyle]}
              >
                {items.map((item, index) => {
                  const Icon = TAB_ICONS[item.name];
                  const isHighlighted = index === highlightedIndex;
                  const { badgeCount, warning } = item;
                  return (
                    <Pressable
                      key={item.key}
                      testID={`main-tab-${item.name}`}
                      onPress={() => activateTab(index)}
                      accessible={!minimizedAccessible}
                      accessibilityRole="tab"
                      accessibilityLabel={item.label}
                      accessibilityValue={warning}
                      accessibilityState={{ selected: item.selected }}
                      style={s.tabButton}
                    >
                      <View style={s.iconWrap}>
                        <Icon
                          size={23}
                          color={isHighlighted ? activeColor : inactiveColor}
                          strokeWidth={isHighlighted ? 2.1 : 1.9}
                        />
                        {warning ? <View pointerEvents="none" style={s.warningDot} /> : null}
                        {badgeCount != null ? (
                          <View style={s.badge}>
                            <Text style={s.badgeText} numberOfLines={1}>
                              {badgeCount > 99 ? '99+' : String(badgeCount)}
                            </Text>
                          </View>
                        ) : null}
                      </View>
                    </Pressable>
                  );
                })}
              </Animated.View>

              {/* 收起态：居中显示当前 Tab 图标，仅在收起态挂载点击热区，避免展开态在读屏树中出现重复按钮 */}
              <Animated.View
                pointerEvents={minimizedAccessible ? 'auto' : 'none'}
                style={[StyleSheet.absoluteFill, s.minimizedWrap, minimizedIconStyle]}
              >
                {minimizedAccessible ? (
                  <Pressable
                    testID="main-tab-expand"
                    onPress={handleExpandTap}
                    accessibilityRole="button"
                    accessibilityLabel={activeItem.label}
                    accessibilityValue={activeItem.warning}
                    style={({ pressed }) => [s.minimizedButton, pressed && s.minimizedPressed]}
                  >
                    <ActiveIcon size={21} color={activeColor} strokeWidth={2.1} />
                    {activeItem.warning ? <View pointerEvents="none" style={s.warningDot} /> : null}
                    {activeItem.badgeCount != null ? (
                      <View
                        style={[
                          s.minimizedBadgeDot,
                          { borderColor: theme.isDark ? '#1C1C1E' : '#FFFFFF' },
                        ]}
                      />
                    ) : null}
                  </Pressable>
                ) : (
                  <View pointerEvents="none" style={s.minimizedButton}>
                    <ActiveIcon size={21} color={activeColor} strokeWidth={2.1} />
                  </View>
                )}
              </Animated.View>
            </GlassContainer>
          </Animated.View>
        </GestureDetector>

        {/* 右侧独立 Liquid Glass「+」圆钮 */}
        {addActions ? (
          <Animated.View style={[s.trailingOuter, trailingButtonStyle]}>
            <Pressable
              testID="home-add-menu"
              onPress={toggleFab}
              accessibilityRole="button"
              accessibilityLabel={fabOpen ? t('a11y.closeMenu') : t('a11y.addContent')}
              accessibilityState={{ expanded: fabOpen }}
              style={({ pressed }) => [StyleSheet.absoluteFill, pressed && s.trailingPressed]}
            >
              <GlassContainer shape="circle" interactive style={s.trailingGlass}>
                <Animated.View style={fabIconStyle}>
                  <Plus size={25} color={inactiveColor} strokeWidth={2.1} />
                </Animated.View>
              </GlassContainer>
            </Pressable>
          </Animated.View>
        ) : null}
      </Animated.View>
    </>
  );
}

const s = StyleSheet.create({
  bottomEdgeFade: {
    position: 'absolute',
    left: 0,
    right: 0,
    bottom: 0,
    zIndex: 30,
  },
  barLayer: {
    position: 'absolute',
    left: 0,
    right: 0,
    bottom: 0,
    zIndex: 50,
  },
  pillOuter: {
    position: 'absolute',
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 12 },
    shadowOpacity: 0.24,
    shadowRadius: 24,
  },
  indicator: {
    position: 'absolute',
    top: PILL_INSET,
    left: PILL_INSET,
    height: INDICATOR_HEIGHT,
    borderRadius: INDICATOR_HEIGHT / 2,
    borderWidth: StyleSheet.hairlineWidth,
  },
  tabRow: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: PILL_INSET,
  },
  tabButton: {
    flex: 1,
    height: INDICATOR_HEIGHT,
    justifyContent: 'center',
    alignItems: 'center',
  },
  iconWrap: {
    width: 32,
    height: 32,
    justifyContent: 'center',
    alignItems: 'center',
  },
  badge: {
    position: 'absolute',
    top: -3,
    right: -8,
    minWidth: 17,
    height: 17,
    paddingHorizontal: 4,
    borderRadius: 9,
    backgroundColor: '#FF3B30',
    justifyContent: 'center',
    alignItems: 'center',
  },
  badgeText: {
    color: '#FFFFFF',
    fontSize: 11,
    fontWeight: '700',
    lineHeight: 13,
  },
  warningDot: {
    position: 'absolute',
    left: '50%',
    bottom: '50%',
    marginLeft: 6,
    marginBottom: 6,
    width: 11,
    height: 11,
    borderRadius: 6,
    borderWidth: 1.5,
    borderColor: iosColors?.secondarySystemGroupedBackground,
    backgroundColor: iosSystemColor('systemYellow'),
  },
  minimizedWrap: {
    justifyContent: 'center',
    alignItems: 'center',
  },
  minimizedButton: {
    width: IOS_FLOATING_BAR_MINIMIZED_SIZE,
    height: IOS_FLOATING_BAR_MINIMIZED_SIZE,
    borderRadius: IOS_FLOATING_BAR_MINIMIZED_SIZE / 2,
    justifyContent: 'center',
    alignItems: 'center',
  },
  minimizedPressed: {
    transform: [{ scale: 1.1 }],
  },
  minimizedBadgeDot: {
    position: 'absolute',
    top: 10,
    right: 10,
    width: 8,
    height: 8,
    borderRadius: 4,
    backgroundColor: '#FF3B30',
    borderWidth: 1.5,
  },
  trailingOuter: {
    position: 'absolute',
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 12 },
    shadowOpacity: 0.24,
    shadowRadius: 24,
  },
  trailingGlass: {
    flex: 1,
    justifyContent: 'center',
    alignItems: 'center',
  },
  trailingPressed: {
    transform: [{ scale: 1.08 }],
  },
});
