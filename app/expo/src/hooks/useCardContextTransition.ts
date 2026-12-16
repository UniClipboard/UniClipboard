import { useCallback, useEffect, useMemo, useRef } from 'react';
import { PanResponder, useWindowDimensions } from 'react-native';
import {
  Easing,
  interpolate,
  useAnimatedStyle,
  useReducedMotion,
  useSharedValue,
  withSpring,
  withTiming,
} from 'react-native-reanimated';
import { scheduleOnRN } from 'react-native-worklets';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import type { CardAnchorRect } from '@/components/CardContextOverlay.types';
import { overlayMotion } from '@/theme/motion';

const DISMISS_DRAG_DISTANCE = 72;
const DISMISS_DRAG_VELOCITY = 0.8;
const COMPACT_SCREEN_HEIGHT = 700;

/**
 * 卡片长按空间浮层（方案四：顶栏 + 居中预览 + 底部动作底座）的进出场动画与下拉关闭手势，
 * iOS / Android 两个渲染层共用。
 *
 * 三区解耦布局天然受屏幕安全区约束，永远不会因操作菜单过长而从屏幕底部溢出。
 */
export function useCardContextTransition(_anchor: CardAnchorRect | null, onDismiss: () => void) {
  const { width: screenW, height: screenH } = useWindowDimensions();
  const insets = useSafeAreaInsets();
  const reducedMotion = useReducedMotion();

  const progress = useSharedValue(0);
  const dragY = useSharedValue(0);
  const closingRef = useRef(false);

  useEffect(() => {
    progress.value = reducedMotion
      ? withTiming(1, { duration: overlayMotion.reducedMotionDuration })
      : withSpring(1, overlayMotion.enterSpring);
  }, [reducedMotion, progress]);

  /** 播放退场动画，结束后触发 onDismiss；after 用于"选中动作后再执行"的时序 */
  const close = useCallback(
    (after?: () => void) => {
      if (closingRef.current) return;
      closingRef.current = true;
      const finish = () => {
        onDismiss();
        // 把选中动作推迟到浮层的原生 <Modal> 真正卸载/dismiss 之后再执行。
        // 若在同一 tick 里紧接着 present 系统面板(如分享 sheet),会在
        // iOS 16.x 上构成 present-while-dismissing 而冻结整个界面。浮层是
        // animationType="none",卸载几乎瞬时,隔两帧即可让 dismiss 完成。
        if (after) {
          requestAnimationFrame(() => requestAnimationFrame(after));
        }
      };
      progress.value = withTiming(
        0,
        { duration: overlayMotion.exitDuration, easing: Easing.in(Easing.quad) },
        () => {
          scheduleOnRN(finish);
        }
      );
    },
    [onDismiss, progress]
  );

  const dragPanResponder = useMemo(
    () =>
      PanResponder.create({
        onStartShouldSetPanResponder: () => true,
        onMoveShouldSetPanResponder: (_, g) => Math.abs(g.dy) > 4 && Math.abs(g.dy) > Math.abs(g.dx),
        onPanResponderMove: (_, g) => {
          dragY.value = g.dy > 0 ? g.dy : g.dy * 0.22;
        },
        onPanResponderRelease: (_, g) => {
          if (g.dy >= DISMISS_DRAG_DISTANCE || g.vy >= DISMISS_DRAG_VELOCITY) {
            close();
          } else {
            dragY.value = withSpring(0, overlayMotion.enterSpring);
          }
        },
        onPanResponderTerminate: () => {
          dragY.value = withSpring(0, overlayMotion.enterSpring);
        },
      }),
    [close, dragY]
  );

  const scrimStyle = useAnimatedStyle(() => {
    const dragFade = interpolate(dragY.value, [0, 240], [1, 0.25], 'clamp');
    return { opacity: progress.value * dragFade };
  }, []);

  const topRailStyle = useAnimatedStyle(() => {
    const p = progress.value;
    if (reducedMotion) return { opacity: p };
    return {
      opacity: interpolate(p, [0, 0.4, 1], [0, 1, 1]),
      transform: [{ translateY: interpolate(p, [0, 1], [-12, 0]) }],
    };
  }, [reducedMotion]);

  const heroStyle = useAnimatedStyle(() => {
    const p = progress.value;
    const dy = dragY.value;
    if (reducedMotion) {
      return {
        opacity: p,
        transform: [{ translateY: dy }],
      };
    }
    const baseScale = interpolate(p, [0, 1], [0.9, 1]);
    const dragScale = interpolate(dy, [0, 360], [1, 0.88], 'clamp');
    return {
      opacity: interpolate(p, [0, 0.35, 1], [0, 1, 1]),
      transform: [
        { translateY: dy + interpolate(p, [0, 1], [12, 0]) },
        { scale: baseScale * dragScale },
      ],
    };
  }, [reducedMotion]);

  const dockStyle = useAnimatedStyle(() => {
    const p = progress.value;
    if (reducedMotion) return { opacity: p };
    return {
      opacity: interpolate(p, [0, 0.35, 1], [0, 1, 1]),
      transform: [{ translateY: interpolate(p, [0, 1], [26, 0]) }],
    };
  }, [reducedMotion]);

  const isCompactScreen = screenH <= COMPACT_SCREEN_HEIGHT;
  const paddingTop = Math.max(insets.top + 8, isCompactScreen ? 24 : 52);
  const paddingBottom = Math.max(insets.bottom + 10, isCompactScreen ? 12 : 20);
  const horizontalPadding = isCompactScreen ? 12 : 16;
  const maxContentWidth = Math.min(screenW - horizontalPadding * 2, 440);
  const expandedPanelMaxHeight = isCompactScreen ? 188 : 244;
  const maxImageHeight = Math.max(160, Math.round(screenH * (isCompactScreen ? 0.38 : 0.48)));

  return {
    paddingTop,
    paddingBottom,
    horizontalPadding,
    maxContentWidth,
    expandedPanelMaxHeight,
    maxImageHeight,
    isCompactScreen,
    scrimStyle,
    topRailStyle,
    heroStyle,
    dockStyle,
    dragPanHandlers: dragPanResponder.panHandlers,
    close,
  };
}
