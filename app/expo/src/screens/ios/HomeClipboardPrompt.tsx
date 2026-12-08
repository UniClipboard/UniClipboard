import React from 'react';
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native';
import Animated, { FadeInDown, FadeOutDown } from 'react-native-reanimated';
import * as Haptics from 'expo-haptics';
import { ClipboardPaste, Image as ImageIcon, Layers, X } from 'lucide-react-native';
import { GlassContainer } from '@/components/ui';
import type { ClipboardChangedEvent } from '@/engine/types';
import { iosAccent, iosColors, iosOnAccent } from '@/theme/iosDesignTokens';
import type { Theme } from '@/theme';

const PROMPT_ENTERING = FadeInDown.springify().damping(28).stiffness(360);
const PROMPT_EXITING = FadeOutDown.duration(160);

export interface HomeClipboardPromptProps {
  hint: ClipboardChangedEvent;
  /** 独立定位模式时的底部偏移；传 `inline` 时由外层同轴容器统一锚定。 */
  bottomOffset?: number;
  /** `full`: 统一 54pt 全宽液态玻璃胶囊；`circle`: 共存态 54pt 圆形玻璃读取钮（与底栏搜索圆钮垂直同轴）。 */
  variant?: 'full' | 'circle';
  inline?: boolean;
  reading: boolean;
  label: string;
  subtitle: string;
  readActionLabel: string;
  dismissLabel: string;
  theme: Theme;
  onRead: () => void;
  onDismiss: () => void;
}

/**
 * 方案 A：与 `HomeTransferDock` 统一视觉骨架的液态玻璃剪贴板读取提示。
 * - 单状态（`variant="full"`）：全宽 54pt 液态玻璃胶囊，左侧 36pt 单色圆标 + 双行文案 + 右侧「读取」胶囊钮与关闭钮；
 * - 共存态（`variant="circle"`）：收拢为 54×54 圆形液态玻璃读取钮（置于 62pt 宽槽内，与底栏搜索圆钮严格垂直同轴），
 *   轻点即读，长按可忽略。
 */
export function HomeClipboardPrompt({
  hint,
  bottomOffset = 0,
  variant = 'full',
  inline = false,
  reading,
  label,
  subtitle,
  readActionLabel,
  dismissLabel,
  theme,
  onRead,
  onDismiss,
}: HomeClipboardPromptProps) {
  const isDark = theme.isDark;
  const badgeBg = isDark ? iosAccent.dark : iosAccent.light;
  const badgeFg = isDark ? iosOnAccent.dark : iosOnAccent.light;
  const dotBlue = isDark ? '#0A84FF' : '#007AFF';
  const glassTintBg = isDark ? 'rgba(38, 38, 42, 0.72)' : 'rgba(255, 255, 255, 0.82)';
  const glassBorder = isDark ? 'rgba(255, 255, 255, 0.14)' : 'rgba(0, 0, 0, 0.06)';
  const dotBorder = isDark ? '#1C1C1E' : '#FFFFFF';

  const KindIcon =
    hint.hasImages && !hint.hasStrings
      ? ImageIcon
      : hint.hasImages && hint.hasStrings
        ? Layers
        : ClipboardPaste;

  const handleReadPress = () => {
    if (reading) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    onRead();
  };

  const handleDismissPress = () => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    onDismiss();
  };

  if (variant === 'circle') {
    return (
      <Animated.View
        entering={PROMPT_ENTERING}
        exiting={PROMPT_EXITING}
        style={styles.circleSlot}
      >
        <View
          style={[
            styles.circleShadowWrap,
            { backgroundColor: glassTintBg, borderColor: glassBorder },
          ]}
        >
          <GlassContainer shape="circle" interactive style={styles.circleGlass}>
            <Pressable
              testID="home-read-detected-clipboard"
              accessibilityRole="button"
              accessibilityLabel={label}
              accessibilityHint={subtitle}
              disabled={reading}
              onPress={handleReadPress}
              onLongPress={handleDismissPress}
              delayLongPress={420}
              style={({ pressed }) => [styles.circleBtn, pressed && styles.pressed]}
            >
              <View style={[styles.circleInner, { backgroundColor: badgeBg }]}>
                {reading ? (
                  <ActivityIndicator size="small" color={badgeFg} />
                ) : (
                  <KindIcon size={17} strokeWidth={2.1} color={badgeFg} />
                )}
              </View>
            </Pressable>
          </GlassContainer>
          <View
            pointerEvents="none"
            style={[styles.circleDot, { backgroundColor: dotBlue, borderColor: dotBorder }]}
          />
        </View>
      </Animated.View>
    );
  }

  const content = (
    <View
      style={[
        styles.shadowWrap,
        { backgroundColor: glassTintBg, borderColor: glassBorder },
      ]}
    >
      <GlassContainer shape="capsule" interactive style={styles.pill}>
        <Pressable
          testID="home-read-detected-clipboard"
          accessibilityRole="button"
          accessibilityLabel={label}
          accessibilityHint={subtitle}
          disabled={reading}
          onPress={handleReadPress}
          style={({ pressed }) => [styles.mainButton, pressed && styles.pressed]}
        >
          <View style={styles.ringSlot}>
            <View style={[styles.badge, { backgroundColor: badgeBg }]}>
              {reading ? (
                <ActivityIndicator size="small" color={badgeFg} />
              ) : (
                <KindIcon size={17} strokeWidth={2.1} color={badgeFg} />
              )}
            </View>
          </View>
          <View style={styles.textWrap}>
            <Text
              numberOfLines={1}
              style={[styles.label, { color: iosColors?.label ?? theme.colors.textPrimary }]}
            >
              {label}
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

        <Pressable
          testID="home-read-detected-clipboard-cta"
          accessibilityRole="button"
          accessibilityLabel={readActionLabel}
          disabled={reading}
          onPress={handleReadPress}
          style={({ pressed }) => [
            styles.readCta,
            { backgroundColor: badgeBg, opacity: reading ? 0.5 : pressed ? 0.78 : 1 },
          ]}
        >
          <Text style={[styles.readCtaText, { color: badgeFg }]}>{readActionLabel}</Text>
        </Pressable>

        <View
          style={[
            styles.divider,
            { backgroundColor: iosColors?.separator ?? theme.colors.border },
          ]}
        />

        <Pressable
          testID="home-dismiss-detected-clipboard"
          accessibilityRole="button"
          accessibilityLabel={dismissLabel}
          hitSlop={6}
          onPress={handleDismissPress}
          style={({ pressed }) => [styles.dismissButton, pressed && styles.pressed]}
        >
          <X size={15} strokeWidth={2.3} color={theme.colors.textSecondary as string} />
        </Pressable>
      </GlassContainer>
    </View>
  );

  if (inline) {
    return (
      <Animated.View
        entering={PROMPT_ENTERING}
        exiting={PROMPT_EXITING}
        style={styles.inlineWrap}
      >
        {content}
      </Animated.View>
    );
  }

  return (
    <Animated.View
      pointerEvents="box-none"
      entering={PROMPT_ENTERING}
      exiting={PROMPT_EXITING}
      style={[styles.anchor, { bottom: bottomOffset }]}
    >
      {content}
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
  mainButton: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    minWidth: 0,
    gap: 10,
  },
  ringSlot: {
    width: 40,
    height: 40,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  badge: {
    width: 36,
    height: 36,
    borderRadius: 18,
    alignItems: 'center',
    justifyContent: 'center',
  },
  textWrap: {
    flex: 1,
    minWidth: 0,
    justifyContent: 'center',
  },
  label: {
    fontSize: 13.5,
    fontWeight: '600',
    lineHeight: 17,
    letterSpacing: -0.15,
  },
  subtitle: {
    fontSize: 11.5,
    fontWeight: '500',
    lineHeight: 15,
    marginTop: 1,
  },
  readCta: {
    height: 32,
    paddingHorizontal: 13,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  readCtaText: {
    fontSize: 12.5,
    fontWeight: '600',
  },
  divider: {
    width: StyleSheet.hairlineWidth,
    height: 22,
    flexShrink: 0,
  },
  dismissButton: {
    width: 32,
    height: 32,
    borderRadius: 16,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  // Plan A Coaxial Circle Button (centered inside 62pt slot matching bottom Search button)
  circleSlot: {
    width: 62,
    height: 54,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  circleShadowWrap: {
    width: 54,
    height: 54,
    borderRadius: 27,
    borderWidth: StyleSheet.hairlineWidth,
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 8 },
    shadowOpacity: 0.12,
    shadowRadius: 18,
  },
  circleGlass: {
    width: '100%',
    height: '100%',
    alignItems: 'center',
    justifyContent: 'center',
  },
  circleBtn: {
    width: 54,
    height: 54,
    borderRadius: 27,
    alignItems: 'center',
    justifyContent: 'center',
  },
  circleInner: {
    width: 34,
    height: 34,
    borderRadius: 17,
    alignItems: 'center',
    justifyContent: 'center',
  },
  circleDot: {
    position: 'absolute',
    top: 6,
    right: 6,
    width: 9,
    height: 9,
    borderRadius: 4.5,
    borderWidth: 2,
  },
  pressed: {
    opacity: 0.68,
  },
});
