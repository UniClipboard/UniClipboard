import React from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import Animated, { FadeInDown, FadeOutDown } from 'react-native-reanimated';
import * as Haptics from 'expo-haptics';
import { ArrowDown, ArrowUp, Check, X } from 'lucide-react-native';
import { GlassContainer } from '@/components/ui';
import {
  hexToRgba,
  iosAccent,
  iosColors,
  iosOnAccent,
} from '@/theme/iosDesignTokens';
import type { Theme } from '@/theme';

const PILL_ENTERING = FadeInDown.springify().damping(28).stiffness(360);
const PILL_EXITING = FadeOutDown.duration(160);

export type TransferFeedbackKind =
  | 'auto_copied'
  | 'manual_copy'
  | 'auto_sent'
  | 'saved_local'
  | 'copied_done';

export interface TransferFeedbackModel {
  kind: TransferFeedbackKind;
  title: string;
  subtitle?: string;
  actionLabel?: string;
  actionBusy?: boolean;
  onActionPress?: () => void;
  onDismiss?: () => void;
}

export interface HomeTransferFeedbackPillProps {
  feedback: TransferFeedbackModel;
  theme: Theme;
}

/**
 * 统一的 iOS 底部收发反馈胶囊（Liquid Glass）：
 * - 纯提示态（auto_copied / auto_sent / copied_done）：紧凑居中胶囊，无按钮，自动淡出；
 * - 动作态（manual_copy / saved_local）：全宽 54pt 胶囊，附带「复制」或可选「发送」按钮与关闭钮。
 */
export function HomeTransferFeedbackPill({
  feedback,
  theme,
}: HomeTransferFeedbackPillProps) {
  const isDark = theme.isDark;
  const green = isDark ? '#30D158' : '#34C759';
  const greenText = isDark ? '#30D158' : '#1F8A3C';
  const blue = isDark ? '#0A84FF' : '#007AFF';
  const accentInk = isDark ? iosAccent.dark : iosAccent.light;
  const onAccentInk = isDark ? iosOnAccent.dark : iosOnAccent.light;
  const glassTintBg = isDark ? 'rgba(38, 38, 42, 0.76)' : 'rgba(255, 255, 255, 0.84)';
  const glassBorder = isDark ? 'rgba(255, 255, 255, 0.14)' : 'rgba(0, 0, 0, 0.06)';
  const subtleBtnBg = isDark ? 'rgba(118, 118, 128, 0.28)' : 'rgba(116, 116, 128, 0.12)';

  const isPureInfo =
    feedback.kind === 'auto_copied' ||
    feedback.kind === 'auto_sent' ||
    feedback.kind === 'copied_done';

  const handleAction = () => {
    if (feedback.actionBusy || !feedback.onActionPress) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    feedback.onActionPress();
  };

  const handleDismiss = () => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    feedback.onDismiss?.();
  };

  if (isPureInfo) {
    const isSend = feedback.kind === 'auto_sent';
    const iconColor = isSend ? blue : greenText;
    const iconBg = hexToRgba(isSend ? blue : green, 0.16);
    const Icon = isSend ? ArrowUp : Check;

    return (
      <Animated.View
        testID="home-transfer-feedback-pill"
        entering={PILL_ENTERING}
        exiting={PILL_EXITING}
        style={styles.compactWrap}
      >
        <View
          style={[
            styles.compactShadow,
            { backgroundColor: glassTintBg, borderColor: glassBorder },
          ]}
        >
          <GlassContainer shape="capsule" style={styles.compactPill}>
            <View style={[styles.compactIcon, { backgroundColor: iconBg }]}>
              <Icon size={13} strokeWidth={2.7} color={iconColor} />
            </View>
            <Text
              numberOfLines={1}
              style={[styles.compactTitle, { color: iosColors?.label ?? theme.colors.textPrimary }]}
            >
              {feedback.title}
            </Text>
          </GlassContainer>
        </View>
      </Animated.View>
    );
  }

  const isManualCopy = feedback.kind === 'manual_copy';
  const actionTestID = isManualCopy ? 'home-transfer-feedback-copy' : 'home-transfer-feedback-send';
  const badgeBg = isManualCopy ? hexToRgba(green, 0.16) : accentInk;
  const badgeFg = isManualCopy ? greenText : onAccentInk;

  return (
    <Animated.View
      testID="home-transfer-feedback-pill"
      entering={PILL_ENTERING}
      exiting={PILL_EXITING}
      style={styles.fullWrap}
    >
      <View
        style={[
          styles.fullShadow,
          { backgroundColor: glassTintBg, borderColor: glassBorder },
        ]}
      >
        <GlassContainer shape="capsule" interactive style={styles.fullPill}>
          <View style={[styles.fullBadge, { backgroundColor: badgeBg }]}>
            {isManualCopy ? (
              <ArrowDown size={16} strokeWidth={2.5} color={badgeFg} />
            ) : (
              <Check size={16} strokeWidth={2.6} color={badgeFg} />
            )}
          </View>

          <View style={styles.textWrap}>
            <Text
              numberOfLines={1}
              style={[styles.fullTitle, { color: iosColors?.label ?? theme.colors.textPrimary }]}
            >
              {feedback.title}
            </Text>
            {feedback.subtitle ? (
              <Text
                numberOfLines={1}
                style={[
                  styles.fullSub,
                  { color: iosColors?.secondaryLabel ?? theme.colors.textSecondary },
                ]}
              >
                {feedback.subtitle}
              </Text>
            ) : null}
          </View>

          {feedback.actionLabel && feedback.onActionPress ? (
            <Pressable
              testID={actionTestID}
              accessibilityRole="button"
              accessibilityLabel={feedback.actionLabel}
              disabled={feedback.actionBusy}
              onPress={handleAction}
              style={({ pressed }) => [
                styles.ctaBtn,
                {
                  backgroundColor: isManualCopy ? accentInk : subtleBtnBg,
                  opacity: feedback.actionBusy ? 0.5 : pressed ? 0.75 : 1,
                },
              ]}
            >
              <Text
                style={[
                  styles.ctaText,
                  { color: isManualCopy ? onAccentInk : (iosColors?.label ?? theme.colors.textPrimary) },
                ]}
              >
                {feedback.actionLabel}
              </Text>
            </Pressable>
          ) : null}

          {feedback.onDismiss ? (
            <Pressable
              testID="home-transfer-feedback-dismiss"
              accessibilityRole="button"
              hitSlop={6}
              onPress={handleDismiss}
              style={({ pressed }) => [styles.closeBtn, pressed && styles.pressed]}
            >
              <X size={15} strokeWidth={2.3} color={theme.colors.textSecondary as string} />
            </Pressable>
          ) : null}
        </GlassContainer>
      </View>
    </Animated.View>
  );
}

const styles = StyleSheet.create({
  compactWrap: {
    flex: 1,
    alignItems: 'center',
  },
  compactShadow: {
    maxWidth: '100%',
    borderRadius: 9999,
    borderWidth: StyleSheet.hairlineWidth,
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 8 },
    shadowOpacity: 0.12,
    shadowRadius: 18,
  },
  compactPill: {
    flexDirection: 'row',
    alignItems: 'center',
    height: 44,
    paddingLeft: 10,
    paddingRight: 16,
    gap: 8,
  },
  compactIcon: {
    width: 24,
    height: 24,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  compactTitle: {
    fontSize: 13,
    fontWeight: '600',
    flexShrink: 1,
  },
  fullWrap: {
    flex: 1,
    minWidth: 0,
  },
  fullShadow: {
    width: '100%',
    borderRadius: 9999,
    borderWidth: StyleSheet.hairlineWidth,
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 8 },
    shadowOpacity: 0.12,
    shadowRadius: 18,
  },
  fullPill: {
    flexDirection: 'row',
    alignItems: 'center',
    width: '100%',
    height: 54,
    paddingLeft: 9,
    paddingRight: 8,
    gap: 10,
  },
  fullBadge: {
    width: 34,
    height: 34,
    borderRadius: 17,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  textWrap: {
    flex: 1,
    minWidth: 0,
    justifyContent: 'center',
  },
  fullTitle: {
    fontSize: 13,
    fontWeight: '600',
    lineHeight: 17,
  },
  fullSub: {
    fontSize: 12,
    fontWeight: '500',
    lineHeight: 15,
    marginTop: 1,
  },
  ctaBtn: {
    height: 32,
    paddingHorizontal: 13,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  ctaText: {
    fontSize: 13,
    fontWeight: '600',
  },
  closeBtn: {
    width: 30,
    height: 30,
    borderRadius: 15,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  pressed: {
    opacity: 0.65,
  },
});
