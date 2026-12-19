import React, { useCallback, useEffect, useMemo } from 'react';
import { Pressable, StyleSheet } from 'react-native';
import { useTranslation } from 'react-i18next';
import { Plus } from 'lucide-react-native';
import Animated, {
  useAnimatedStyle,
  useReducedMotion,
  useSharedValue,
  withSpring,
} from 'react-native-reanimated';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import * as Haptics from 'expo-haptics';
import { GlassContainer } from '@/components/ui';
import { IosAddActionPills } from '@/components/ios/IosAddActionPills';
import { FAB_SIZE, type AddActionsFabProps } from './AddActionsFab.types';

const ROTATE_SPRING = { damping: 18, stiffness: 260, mass: 0.72 };

/**
 * iOS 添加操作按钮（iPad 三栏工作台独立使用；iPhone 由 IosFloatingNavigationBar 内置右侧圆钮承担）。
 * 展开样式与 iPhone 保持一致：交错弹出的 Liquid Glass 悬浮胶囊梯队。
 */
export function AddActionsFab({
  open,
  onOpenChange,
  onTakePhoto,
  onPickImage,
  onPickFile,
  onUploadClipboard,
  onSync,
  theme,
  anchor = 'end',
  horizontalInset = 16,
}: AddActionsFabProps) {
  const { t } = useTranslation('home');
  const insets = useSafeAreaInsets();
  const reduceMotion = useReducedMotion();
  const anchorStyle = anchor === 'end' ? { right: horizontalInset } : { left: horizontalInset };
  const progress = useSharedValue(open ? 1 : 0);

  useEffect(() => {
    progress.value = reduceMotion ? (open ? 1 : 0) : withSpring(open ? 1 : 0, ROTATE_SPRING);
  }, [open, progress, reduceMotion]);

  const fabIconStyle = useAnimatedStyle(() => ({
    transform: [{ rotate: `${progress.value * 45}deg` }],
  }));

  const toggleOpen = useCallback(() => {
    Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium).catch(() => {});
    onOpenChange(!open);
  }, [open, onOpenChange]);

  const actions = useMemo(
    () => ({
      onTakePhoto,
      onPickImage,
      onPickFile,
      onUploadClipboard,
      onSync,
    }),
    [onTakePhoto, onPickImage, onPickFile, onUploadClipboard, onSync]
  );

  const fabBottom = Math.max(14, insets.bottom - 4);
  const pillsBottom = fabBottom + FAB_SIZE + 12;
  const iconColor = theme.isDark ? '#F4F5F7' : '#1C1C1E';

  return (
    <>
      <IosAddActionPills
        open={open}
        onClose={() => onOpenChange(false)}
        actions={actions}
        theme={theme}
        bottomOffset={pillsBottom}
        anchor={anchor}
        horizontalInset={horizontalInset}
      />

      <Pressable
        testID="home-add-menu"
        onPress={toggleOpen}
        style={[s.fab, anchorStyle, { bottom: fabBottom }]}
        accessibilityRole="button"
        accessibilityLabel={open ? t('a11y.closeMenu') : t('a11y.addContent')}
        accessibilityState={{ expanded: open }}
      >
        <GlassContainer shape="circle" interactive style={s.glass}>
          <Animated.View style={fabIconStyle}>
            <Plus size={26} color={iconColor} strokeWidth={2.1} />
          </Animated.View>
        </GlassContainer>
      </Pressable>
    </>
  );
}

const s = StyleSheet.create({
  fab: {
    position: 'absolute',
    width: FAB_SIZE,
    height: FAB_SIZE,
    zIndex: 50,
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 10 },
    shadowOpacity: 0.22,
    shadowRadius: 20,
  },
  glass: {
    width: FAB_SIZE,
    height: FAB_SIZE,
    justifyContent: 'center',
    alignItems: 'center',
  },
});
