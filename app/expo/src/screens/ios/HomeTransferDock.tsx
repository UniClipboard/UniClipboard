import React, { useEffect } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import Animated, {
  Easing,
  FadeInDown,
  FadeOutDown,
  useAnimatedProps,
  useSharedValue,
  withTiming,
} from 'react-native-reanimated';
import Svg, { Circle } from 'react-native-svg';
import * as Haptics from 'expo-haptics';
import {
  AlertCircle,
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Check,
  ChevronRight,
} from 'lucide-react-native';
import { GlassContainer } from '@/components/ui';
import {
  iosAccent,
  iosColors,
  iosOnAccent,
  hexToRgba,
} from '@/theme/iosDesignTokens';
import type { Theme } from '@/theme';

const AnimatedCircle = Animated.createAnimatedComponent(Circle);

const DOCK_ENTERING = FadeInDown.springify().damping(28).stiffness(360);
const DOCK_EXITING = FadeOutDown.duration(160);

const RING_SIZE = 40;
const RING_STROKE = 2.8;
const RING_RADIUS = (RING_SIZE - RING_STROKE) / 2;
const RING_CIRCUMFERENCE = 2 * Math.PI * RING_RADIUS;

export type HomeTransferDockMode =
  | 'sending'
  | 'receiving'
  | 'both'
  | 'received_ready'
  | 'relay_stored'
  | 'failed';

export interface HomeTransferDockProps {
  mode: HomeTransferDockMode;
  progress: number; // 0..1
  title: string;
  subtitle: string;
  bottomOffset?: number;
  inline?: boolean;
  theme: Theme;
  actionLabel?: string;
  actionBusy?: boolean;
  onPress: () => void;
  onActionPress?: () => void;
}

/**
 * iOS 首页底部液态玻璃传输进度浮窗（方案 A 统一 54pt 液态玻璃骨架）。
 * 锚定在 iOS 26 悬浮标签栏正上方 12pt，高度 54pt，单手拇指热区且列表零跳动。
 */
export function HomeTransferDock({
  mode,
  progress,
  title,
  subtitle,
  bottomOffset = 0,
  inline = false,
  theme,
  actionLabel,
  actionBusy = false,
  onPress,
  onActionPress,
}: HomeTransferDockProps) {
  const isDark = theme.isDark;
  const blue = isDark ? '#0A84FF' : '#007AFF';
  const green = isDark ? '#30D158' : '#34C759';
  const red = isDark ? '#FF453A' : '#FF3B30';
  const trackColor = isDark ? 'rgba(235, 235, 245, 0.14)' : 'rgba(120, 120, 128, 0.16)';
  const accentInk = isDark ? iosAccent.dark : iosAccent.light;
  const onAccentInk = isDark ? iosOnAccent.dark : iosOnAccent.light;

  const statusColor =
    mode === 'failed'
      ? red
      : mode === 'receiving' || mode === 'received_ready'
        ? green
        : blue;

  const clamped = Number.isFinite(progress) ? Math.max(0, Math.min(1, progress)) : 0;
  const targetFraction =
    mode === 'failed' || mode === 'received_ready' || mode === 'relay_stored' ? 1 : clamped;

  const animatedProgress = useSharedValue(targetFraction);
  useEffect(() => {
    animatedProgress.value = withTiming(targetFraction, {
      duration: 200,
      easing: Easing.out(Easing.cubic),
    });
  }, [targetFraction, animatedProgress]);

  const animatedStrokeProps = useAnimatedProps(() => ({
    strokeDashoffset: RING_CIRCUMFERENCE * (1 - animatedProgress.value),
  }));

  const DirectionIcon =
    mode === 'received_ready'
      ? Check
      : mode === 'failed'
        ? AlertCircle
        : mode === 'receiving'
          ? ArrowDown
          : mode === 'both'
            ? ArrowUpDown
            : ArrowUp;

  const handleDockPress = () => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    onPress();
  };

  const handleActionPress = () => {
    if (actionBusy || !onActionPress) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    onActionPress();
  };

  const showActionButton = Boolean(actionLabel && onActionPress);
  const actionBg = mode === 'failed' ? red : accentInk;
  const actionFg = mode === 'failed' ? '#FFFFFF' : onAccentInk;

  return (
    <Animated.View
      pointerEvents="box-none"
      entering={DOCK_ENTERING}
      exiting={DOCK_EXITING}
      style={inline ? styles.inlineWrap : [styles.anchor, { bottom: bottomOffset }]}
    >
      <View
        style={[
          styles.shadowWrap,
          {
            backgroundColor: isDark ? 'rgba(38, 38, 42, 0.72)' : 'rgba(255, 255, 255, 0.82)',
            borderColor: isDark ? 'rgba(255, 255, 255, 0.14)' : 'rgba(0, 0, 0, 0.06)',
          },
        ]}
      >
        <GlassContainer shape="capsule" interactive style={styles.pill}>
          <Pressable
            testID="home-transfer-dock"
            accessibilityRole="button"
            accessibilityLabel={`${title}, ${subtitle}`}
            onPress={handleDockPress}
            style={({ pressed }) => [styles.mainArea, pressed && styles.pressed]}
          >
            <View style={styles.ringWrap}>
              <Svg
                width={RING_SIZE}
                height={RING_SIZE}
                viewBox={`0 0 ${RING_SIZE} ${RING_SIZE}`}
                style={styles.ringSvg}
              >
                <Circle
                  cx={RING_SIZE / 2}
                  cy={RING_SIZE / 2}
                  r={RING_RADIUS}
                  fill="none"
                  stroke={trackColor}
                  strokeWidth={RING_STROKE}
                />
                <AnimatedCircle
                  cx={RING_SIZE / 2}
                  cy={RING_SIZE / 2}
                  r={RING_RADIUS}
                  fill="none"
                  stroke={statusColor}
                  strokeWidth={RING_STROKE}
                  strokeLinecap="round"
                  strokeDasharray={`${RING_CIRCUMFERENCE} ${RING_CIRCUMFERENCE}`}
                  animatedProps={animatedStrokeProps}
                  rotation={-90}
                  originX={RING_SIZE / 2}
                  originY={RING_SIZE / 2}
                />
              </Svg>
              <View style={[styles.innerBadge, { backgroundColor: hexToRgba(statusColor, 0.15) }]}>
                <DirectionIcon size={15} strokeWidth={2.5} color={statusColor} />
              </View>
            </View>

            <View style={styles.textWrap}>
              <Text
                numberOfLines={1}
                style={[styles.title, { color: iosColors?.label ?? theme.colors.textPrimary }]}
              >
                {title}
              </Text>
              <Text
                numberOfLines={1}
                style={[
                  styles.subtitle,
                  { color: iosColors?.secondaryLabel ?? theme.colors.textSecondary },
                ]}
              >
                {subtitle}
              </Text>
            </View>
          </Pressable>

          {showActionButton ? (
            <Pressable
              testID={mode === 'failed' ? 'transfer-retry' : 'home-transfer-dock-action'}
              accessibilityRole="button"
              accessibilityLabel={actionLabel}
              disabled={actionBusy}
              onPress={handleActionPress}
              style={({ pressed }) => [
                styles.actionBtn,
                { backgroundColor: actionBg, opacity: actionBusy ? 0.5 : pressed ? 0.78 : 1 },
              ]}
            >
              <Text style={[styles.actionBtnText, { color: actionFg }]}>{actionLabel}</Text>
            </Pressable>
          ) : (
            <>
              <View
                style={[
                  styles.divider,
                  { backgroundColor: iosColors?.separator ?? theme.colors.border },
                ]}
              />
              <Pressable
                testID="home-transfer-dock-chevron"
                accessibilityRole="button"
                accessibilityLabel={title}
                hitSlop={6}
                onPress={handleDockPress}
                style={({ pressed }) => [styles.chevronBtn, pressed && styles.pressed]}
              >
                <ChevronRight
                  size={17}
                  strokeWidth={2.4}
                  color={theme.colors.textSecondary as string}
                />
              </Pressable>
            </>
          )}
        </GlassContainer>
      </View>
    </Animated.View>
  );
}

const styles = StyleSheet.create({
  anchor: {
    position: 'absolute',
    left: 16,
    right: 16,
    alignItems: 'center',
  },
  inlineWrap: {
    flex: 1,
    minWidth: 0,
  },
  shadowWrap: {
    width: '100%',
    borderRadius: 9999,
    borderWidth: StyleSheet.hairlineWidth,
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 8 },
    shadowOpacity: 0.12,
    shadowRadius: 18,
  },
  pill: {
    flexDirection: 'row',
    alignItems: 'center',
    width: '100%',
    height: 54,
    paddingVertical: 6,
    paddingLeft: 7,
    paddingRight: 8,
    gap: 10,
  },
  mainArea: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    minWidth: 0,
    gap: 10,
  },
  ringWrap: {
    width: RING_SIZE,
    height: RING_SIZE,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  ringSvg: {
    position: 'absolute',
    inset: 0,
  },
  innerBadge: {
    width: 28,
    height: 28,
    borderRadius: 14,
    alignItems: 'center',
    justifyContent: 'center',
  },
  textWrap: {
    flex: 1,
    minWidth: 0,
    justifyContent: 'center',
  },
  title: {
    fontSize: 15,
    fontWeight: '600',
    lineHeight: 19,
    letterSpacing: -0.15,
  },
  subtitle: {
    fontSize: 12,
    fontWeight: '500',
    lineHeight: 16,
    marginTop: 1,
    fontVariant: ['tabular-nums'],
  },
  actionBtn: {
    height: 32,
    paddingHorizontal: 12,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  actionBtnText: {
    fontSize: 13,
    fontWeight: '600',
  },
  divider: {
    width: StyleSheet.hairlineWidth,
    height: 22,
    flexShrink: 0,
  },
  chevronBtn: {
    width: 34,
    height: 34,
    borderRadius: 17,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  pressed: {
    opacity: 0.65,
  },
});
