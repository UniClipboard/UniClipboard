import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Modal, StyleSheet, View, useWindowDimensions } from 'react-native';
import { Gesture, GestureDetector } from 'react-native-gesture-handler';
import Animated, {
  Easing,
  cancelAnimation,
  interpolate,
  useAnimatedStyle,
  useSharedValue,
  withTiming,
} from 'react-native-reanimated';
import { scheduleOnRN } from 'react-native-worklets';
import { ClipboardDetailPane } from './ClipboardDetailPane';
import { ConnectedMessageToast } from './ConnectedMessageToast';
import {
  ClipboardDetailPage,
  DETAIL_TOOLBAR_HEIGHT,
  detailToolbarBottom,
} from './ios/ClipboardDetailPage';
import type { ClipboardItem } from '@/types/clipboard';
import type { ClipboardDetailModalProps } from './ClipboardDetailModal.types';

/** 推入 / 返回的时长与曲线,近似 UINavigationController 的转场 */
const PUSH_MS = 380;
const POP_MS = 260;
const PUSH_EASING = Easing.bezier(0.2, 0.9, 0.1, 1);
/** 左缘侧滑返回的起始热区宽度 */
const EDGE_WIDTH = 28;

/**
 * iOS 剪贴板详情:
 * - page(默认,手机单击卡片):推入式全屏页,从右侧滑入,左缘侧滑或返回按钮退出;
 * - sheet(iPad 窄屏的选中项):原生 pageSheet 里的详情面板。
 * 退场期间 item 可能已清空(关闭、删除),保留最后一条继续渲染直到滑出。
 */
export function ClipboardDetailModal(props: ClipboardDetailModalProps) {
  if (props.presentation === 'sheet') return <DetailSheet {...props} />;
  return <DetailPushPage {...props} />;
}

function DetailSheet({ visible, onDismiss, c, item, containerColor }: ClipboardDetailModalProps) {
  return (
    <Modal
      visible={visible}
      animationType="slide"
      presentationStyle="pageSheet"
      supportedOrientations={['portrait', 'landscape']}
      onRequestClose={onDismiss}
    >
      <View style={[styles.fill, { backgroundColor: containerColor ?? c.theme.colors.background }]}>
        <ClipboardDetailPane c={c} item={item ?? c.detailItem} onClose={onDismiss} />
        <ConnectedMessageToast />
      </View>
    </Modal>
  );
}

function DetailPushPage({ visible, onDismiss, c, item }: ClipboardDetailModalProps) {
  const { width } = useWindowDimensions();
  const current = item === undefined ? c.detailItem : item;
  const shown = visible ? current : null;
  const isShown = shown != null;

  const [mounted, setMounted] = useState(isShown);
  const [retainedItem, setRetainedItem] = useState<ClipboardItem | null>(shown);
  if (shown && shown !== retainedItem) {
    setRetainedItem(shown);
  }
  const isShownRef = useRef(isShown);
  const exitTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useLayoutEffect(() => {
    isShownRef.current = isShown;
  }, [isShown]);

  const offset = useSharedValue(isShown ? 0 : width);
  const didCommitClose = useSharedValue(false);

  const clearExitTimer = useCallback(() => {
    if (exitTimerRef.current != null) {
      clearTimeout(exitTimerRef.current);
      exitTimerRef.current = null;
    }
  }, []);

  const unmountIfClosed = useCallback(() => {
    clearExitTimer();
    if (isShownRef.current) return;
    setMounted(false);
    setRetainedItem(null);
  }, [clearExitTimer]);

  // 1. 先确保视图挂载,再在挂载后的 effect 中启动入场动画,避免视图未挂上时动画已起跑导致卡在半途
  useEffect(() => {
    if (isShown && !mounted) {
      clearExitTimer();
      cancelAnimation(offset);
      offset.value = width;
      setMounted(true);
    }
  }, [isShown, mounted, width, offset, clearExitTimer]);

  // 2. 已挂载后响应打开/关闭转场;退场无论动画回调是否被中断都保证安全卸载
  useEffect(() => {
    if (!mounted) return;
    clearExitTimer();
    if (isShown) {
      cancelAnimation(offset);
      offset.value = withTiming(0, { duration: PUSH_MS, easing: PUSH_EASING });
      return;
    }
    cancelAnimation(offset);
    offset.value = withTiming(
      width,
      { duration: POP_MS, easing: Easing.out(Easing.quad) },
      () => {
        scheduleOnRN(unmountIfClosed);
      }
    );
    exitTimerRef.current = setTimeout(unmountIfClosed, POP_MS + 140);
    return clearExitTimer;
  }, [mounted, isShown, offset, width, unmountIfClosed, clearExitTimer]);

  useEffect(() => () => clearExitTimer(), [clearExitTimer]);

  const edgeSwipe = Gesture.Pan()
    .hitSlop({ left: 0, width: EDGE_WIDTH })
    .activeOffsetX(8)
    .failOffsetY([-20, 20])
    .onBegin(() => {
      didCommitClose.value = false;
    })
    .onUpdate((event) => {
      offset.value = Math.max(0, event.translationX);
    })
    .onEnd((event) => {
      const shouldClose = event.translationX > width * 0.35 || event.velocityX > 800;
      if (shouldClose) {
        didCommitClose.value = true;
        scheduleOnRN(onDismiss);
      }
    })
    .onFinalize(() => {
      // 无论是未达阈值松手还是被系统手势/通知中途取消,未提交关闭时都必须弹回原位,绝不卡在右缘
      if (!didCommitClose.value && offset.value > 0) {
        offset.value = withTiming(0, { duration: 200, easing: PUSH_EASING });
      }
    });

  const pageStyle = useAnimatedStyle(() => ({
    transform: [{ translateX: offset.value }],
    shadowOpacity: interpolate(offset.value, [0, width], [0.12, 0], 'clamp'),
  }), [width]);
  const dimStyle = useAnimatedStyle(() => ({
    opacity: interpolate(offset.value, [0, width], [0.12, 0], 'clamp'),
  }), [width]);

  const page = shown ?? retainedItem;
  if (!mounted || !page) return null;

  return (
    <View style={StyleSheet.absoluteFill} pointerEvents={isShown ? 'auto' : 'none'}>
      <Animated.View pointerEvents="none" style={[StyleSheet.absoluteFill, styles.dim, dimStyle]} />
      <GestureDetector gesture={edgeSwipe}>
        <Animated.View style={[styles.fill, styles.pageShadow, pageStyle]}>
          <ClipboardDetailPage c={c} item={page} onClose={onDismiss} />
          <ConnectedMessageToast
            bottomOffset={detailToolbarBottom(c.insets.bottom) + DETAIL_TOOLBAR_HEIGHT + 12}
          />
        </Animated.View>
      </GestureDetector>
    </View>
  );
}

const styles = StyleSheet.create({
  fill: { flex: 1 },
  dim: { backgroundColor: '#000' },
  pageShadow: {
    shadowColor: '#000',
    shadowOffset: { width: -4, height: 0 },
    shadowRadius: 12,
  },
});
