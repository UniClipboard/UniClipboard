import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import { useTranslation } from 'react-i18next';
import {
  Camera,
  Clipboard,
  FileText,
  Image as ImageIcon,
  RefreshCw,
  type LucideIcon,
} from 'lucide-react-native';
import Animated, {
  Easing,
  useAnimatedStyle,
  useReducedMotion,
  useSharedValue,
  withDelay,
  withSpring,
  withTiming,
  type SharedValue,
} from 'react-native-reanimated';
import { scheduleOnRN } from 'react-native-worklets';
import * as Haptics from 'expo-haptics';
import { GlassContainer } from '@/components/ui';
import type { HomeAddActions } from '@/components/HomeTopBar.types';
import { hexToRgba, iosColors, iosKindTints } from '@/theme/iosDesignTokens';
import type { Theme } from '@/theme';

const PILL_SPRING = { damping: 20, stiffness: 300, mass: 0.72 };
const PILL_CLOSE_TIMING = { duration: 150, easing: Easing.in(Easing.quad) };
const STAGGER_MS = 32;

export interface IosAddActionPillsProps {
  open: boolean;
  onClose: () => void;
  actions: HomeAddActions;
  theme: Theme;
  /** 胶囊梯队底边距屏幕底部的距离（支持 SharedValue 跟随展开/收起态平滑过渡）。 */
  bottomOffset: number | SharedValue<number>;
  /** 水平锚定方向：默认贴右（end）；iPad 左侧筛选栏可贴左（start）。 */
  anchor?: 'start' | 'end';
  /** 距锚定侧边缘的水平偏移（支持 SharedValue 跟随展开/收起态平滑过渡）。 */
  horizontalInset: number | SharedValue<number>;
}

interface PillRowSpec {
  key: string;
  testID: string;
  icon: LucideIcon;
  iconColor: string;
  iconBg: string;
  label: string;
  secondary?: boolean;
  onPress: () => void;
}

/**
 * iOS Liquid Glass 悬浮胶囊梯队（Glass Pills Stack）：
 * 每项为独立圆角玻璃胶囊，从「+」圆钮上方按底→顶交错弹簧弹出；
 * 最靠近大拇指底部为高频「上传剪贴板」，顶部次级分组为「立即同步」。
 */
export function IosAddActionPills({
  open,
  onClose,
  actions,
  theme,
  bottomOffset,
  anchor = 'end',
  horizontalInset,
}: IosAddActionPillsProps) {
  const { t } = useTranslation('home');
  const reduceMotion = useReducedMotion();
  const [mounted, setMounted] = useState(open);
  const scrimProgress = useSharedValue(open ? 1 : 0);

  const unmount = useCallback(() => setMounted(false), []);

  useEffect(() => {
    if (open) {
      setMounted(true);
      scrimProgress.value = reduceMotion
        ? 1
        : withTiming(1, { duration: 200, easing: Easing.out(Easing.quad) });
    } else if (mounted) {
      scrimProgress.value = reduceMotion
        ? 0
        : withTiming(0, PILL_CLOSE_TIMING, (finished) => {
            if (finished) scheduleOnRN(unmount);
          });
      if (reduceMotion) unmount();
    }
  }, [open, mounted, reduceMotion, scrimProgress, unmount]);

  const runAction = useCallback(
    (fn: () => void) => {
      Haptics.selectionAsync().catch(() => {});
      onClose();
      // 等胶囊梯队收起再拉起原生相机/相册/文件选择器，避免转场冲突
      setTimeout(fn, 180);
    },
    [onClose]
  );

  const rows = useMemo<PillRowSpec[]>(() => {
    const isDark = theme.isDark;
    const blue = isDark ? '#6AA9FF' : iosKindTints.text;
    const green = isDark ? '#3ED565' : iosKindTints.image;
    const cyan = isDark ? '#4BC3F7' : iosKindTints.url;
    const orange = isDark ? '#FFAA33' : iosKindTints.file;
    const neutral = isDark ? '#F4F5F7' : '#1C1C1E';

    // 自上而下排列：顶部次级「立即同步」，越靠近底部大拇指越高频
    return [
      {
        key: 'sync',
        testID: 'home-add-action-sync',
        icon: RefreshCw,
        iconColor: neutral,
        iconBg: isDark ? 'rgba(255, 255, 255, 0.14)' : 'rgba(120, 120, 128, 0.14)',
        label: t('fab.syncNow'),
        secondary: true,
        onPress: actions.onSync,
      },
      {
        key: 'photo',
        testID: 'home-add-action-camera',
        icon: Camera,
        iconColor: cyan,
        iconBg: hexToRgba(cyan, isDark ? 0.22 : 0.14),
        label: t('fab.takePhoto'),
        onPress: actions.onTakePhoto,
      },
      {
        key: 'image',
        testID: 'home-add-action-image',
        icon: ImageIcon,
        iconColor: green,
        iconBg: hexToRgba(green, isDark ? 0.22 : 0.14),
        label: t('fab.pickImage'),
        onPress: actions.onPickImage,
      },
      {
        key: 'file',
        testID: 'home-add-action-file',
        icon: FileText,
        iconColor: orange,
        iconBg: hexToRgba(orange, isDark ? 0.22 : 0.14),
        label: t('fab.pickFile'),
        onPress: actions.onPickFile,
      },
      {
        key: 'clipboard',
        testID: 'home-add-action-clipboard',
        icon: Clipboard,
        iconColor: blue,
        iconBg: hexToRgba(blue, isDark ? 0.24 : 0.15),
        label: t('fab.uploadClipboard'),
        onPress: actions.onUploadClipboard,
      },
    ];
  }, [actions, t, theme.isDark]);

  const scrimStyle = useAnimatedStyle(() => ({
    opacity: scrimProgress.value * (theme.isDark ? 0.44 : 0.24),
  }));

  const stackPositionStyle = useAnimatedStyle(() => {
    const bottom = typeof bottomOffset === 'number' ? bottomOffset : bottomOffset.value;
    const inset = typeof horizontalInset === 'number' ? horizontalInset : horizontalInset.value;
    return anchor === 'end'
      ? { bottom, right: inset }
      : { bottom, left: inset };
  });

  if (!mounted) return null;

  return (
    <>
      <Animated.View
        pointerEvents="none"
        style={[StyleSheet.absoluteFill, s.scrim, scrimStyle]}
      />
      <Pressable
        testID="home-add-scrim"
        style={[StyleSheet.absoluteFill, s.scrimTouch]}
        onPress={onClose}
        accessibilityRole="button"
        accessibilityLabel={t('a11y.closeMenu')}
      />
      <Animated.View
        pointerEvents="box-none"
        style={[
          s.stack,
          anchor === 'end' ? s.alignEnd : s.alignStart,
          stackPositionStyle,
        ]}
      >
        {rows.map((row, index) => (
          <GlassActionPillItem
            key={row.key}
            row={row}
            open={open}
            reduceMotion={reduceMotion}
            // 底部项（最靠近 + 钮）最先弹出，向上交错展开
            orderFromBottom={rows.length - 1 - index}
            anchor={anchor}
            isDark={theme.isDark}
            onPress={() => runAction(row.onPress)}
          />
        ))}
      </Animated.View>
    </>
  );
}

function GlassActionPillItem({
  row,
  open,
  reduceMotion,
  orderFromBottom,
  anchor,
  isDark,
  onPress,
}: {
  row: PillRowSpec;
  open: boolean;
  reduceMotion: boolean;
  orderFromBottom: number;
  anchor: 'start' | 'end';
  isDark: boolean;
  onPress: () => void;
}) {
  const progress = useSharedValue(0);

  useEffect(() => {
    if (reduceMotion) {
      progress.value = open ? 1 : 0;
      return;
    }
    if (open) {
      progress.value = withDelay(orderFromBottom * STAGGER_MS, withSpring(1, PILL_SPRING));
    } else {
      progress.value = withTiming(0, PILL_CLOSE_TIMING);
    }
  }, [open, orderFromBottom, progress, reduceMotion]);

  const animStyle = useAnimatedStyle(() => ({
    opacity: Math.max(0, Math.min(1, progress.value)),
    transform: [
      { translateY: (1 - progress.value) * 20 },
      { scale: 0.8 + progress.value * 0.2 },
    ],
  }));

  const Icon = row.icon;
  const labelColor = row.secondary
    ? (isDark ? 'rgba(244, 245, 247, 0.82)' : 'rgba(28, 28, 30, 0.82)')
    : (iosColors?.label ?? (isDark ? '#F4F5F7' : '#111216'));
  // 给每颗胶囊叠一层受控半透明玻璃衬底与高光描边：避免 iOS 26 GlassView 在父级 opacity/scale 动画合成时
  // 丢失 backdrop 导致在彩色图片缩略图上方文字对比度不足，同时保留原生 GlassContainer 的交互光晕与折射
  const pillSurfaceBg = isDark ? 'rgba(34, 36, 42, 0.86)' : 'rgba(255, 255, 255, 0.90)';
  const pillBorderColor = isDark ? 'rgba(255, 255, 255, 0.16)' : 'rgba(0, 0, 0, 0.08)';

  return (
    <Animated.View
      style={[
        row.secondary ? s.secondaryWrap : undefined,
        { transformOrigin: anchor === 'end' ? 'bottom right' : 'bottom left' },
        animStyle,
      ]}
    >
      <Pressable
        testID={row.testID}
        onPress={onPress}
        accessibilityRole="button"
        accessibilityLabel={row.label}
        style={({ pressed }) => [s.pillShadow, pressed && s.pressed]}
      >
        <View
          style={[
            s.pillSurface,
            { backgroundColor: pillSurfaceBg, borderColor: pillBorderColor },
          ]}
        >
          <GlassContainer
            shape="capsule"
            interactive
            style={[s.pill, row.secondary && s.pillSecondary]}
          >
            <View style={[s.iconBadge, { backgroundColor: row.iconBg }]}>
              <Icon size={row.secondary ? 15 : 16} color={row.iconColor} strokeWidth={2.1} />
            </View>
            <Text numberOfLines={1} style={[s.label, { color: labelColor }]}>
              {row.label}
            </Text>
          </GlassContainer>
        </View>
      </Pressable>
    </Animated.View>
  );
}

const s = StyleSheet.create({
  scrim: {
    backgroundColor: '#000000',
    zIndex: 40,
  },
  scrimTouch: {
    zIndex: 41,
  },
  stack: {
    position: 'absolute',
    gap: 9,
    zIndex: 46,
  },
  alignEnd: {
    alignItems: 'flex-end',
  },
  alignStart: {
    alignItems: 'flex-start',
  },
  secondaryWrap: {
    marginBottom: 5,
  },
  pillShadow: {
    borderRadius: 999,
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 10 },
    shadowOpacity: 0.28,
    shadowRadius: 20,
  },
  pillSurface: {
    borderRadius: 999,
    borderWidth: 0.75,
    overflow: 'hidden',
  },
  pressed: {
    transform: [{ scale: 0.95 }],
  },
  pill: {
    height: 48,
    paddingLeft: 10,
    paddingRight: 18,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 11,
  },
  pillSecondary: {
    height: 44,
  },
  iconBadge: {
    width: 30,
    height: 30,
    borderRadius: 15,
    justifyContent: 'center',
    alignItems: 'center',
  },
  label: {
    fontSize: 15,
    fontWeight: '600',
    letterSpacing: -0.15,
  },
});
