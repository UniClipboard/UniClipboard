import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { View, Text, Pressable, ScrollView, StyleSheet, BackHandler } from 'react-native';
import { useTranslation } from 'react-i18next';
import Ionicons from '@expo/vector-icons/Ionicons';
import { FileText, Folder, Image as ImageIcon, MonitorSmartphone } from 'lucide-react-native';
import Animated, {
  Easing,
  interpolateColor,
  useAnimatedStyle,
  useSharedValue,
  withSequence,
  withSpring,
  withTiming,
  type SharedValue,
} from 'react-native-reanimated';
import { scheduleOnRN } from 'react-native-worklets';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import * as Haptics from 'expo-haptics';
import { useEngineStore } from '@/engine/store';
import type { EngineDevice } from '@/engine/types';
import { PixelCatSvg } from '@/screens/pairing/FingerprintCatSvg';
import { catFeaturesOf, localAvatarCatFeatures } from '@/screens/pairing/fingerprintCat';
import { SendDeviceAvatar } from '@/screens/SendDeviceAvatar';
import { useSendSheetStore } from '@/screens/sendSheetStore';
import { useMessageStore } from '@/stores/messageStore';
import {
  summarizeTransferJob,
  useTransferProgressStore,
  type ActiveTransferJob,
  type TransferJobSummary,
} from '@/stores/transferProgressStore';
import { m3Type } from '@/theme/m3Typography';
import type { ColorScheme } from '@/theme/colors';
import { formatFileSize } from '@/utils';
import { MINI_SIZE, useFloatingNavigationMotion } from './android/floatingNavigationScroll';
import { FAB_SIZE, type AddActionsFabProps } from './AddActionsFab.types';

type Item = {
  key: string;
  icon: keyof typeof Ionicons.glyphMap;
  label: string;
  onPress: () => void;
};

// M3 Expressive FAB menu:菜单项为 56dp 高的胶囊按钮,项间距 4dp,与 FAB 间距 8dp
const ITEM_HEIGHT = 56;
const ITEM_GAP = 4;
/** 收起态 FAB 圆角;展开后圆角增至 FAB_SIZE / 2 成为圆形关闭按钮 */
const FAB_CORNER = 16;
/** 传输态 FAB 尺寸与圆角:保持 M3 圆角矩形而非纯圆,居中锚定于原 56dp FAB 中心 */
const TRANSFER_FAB_SIZE = 62;
const TRANSFER_FAB_CORNER = 18;

const FALLBACK_PEER_DEVICE: EngineDevice = {
  id: 'transfer-peer',
  fingerprint: '',
  trust: 'trusted',
  revision: 0,
  updated_ms: 0,
};

/**
 * 首页「添加内容」FAB(Android)——M3 Expressive FAB menu + 传输进度态。
 *
 * - 空闲态:primaryContainer 底的 56dp 圆角方块 FAB(16dp 圆角)。
 * - 菜单展开态:FAB 变为 primary 底的圆形关闭按钮(+ 旋转成 ×),上方按次序弹出胶囊菜单项。
 * - 传输进度态:当上传图片/文件或从 SendSheet 后台交接传输时,FAB 保持圆角矩形(62dp, 18dp 圆角),
 *   中心展示对端设备 PixelCat 头像,外圈同心圆角矩形路径实时绘制进度;点击弹出传输控制浮卡。
 */
export function AddActionsFab({
  open,
  onOpenChange,
  onTakePhoto,
  onPickImage,
  onPickFile,
  onUploadClipboard,
  theme,
  anchor = 'end',
  horizontalInset = 16,
  openSignal,
}: AddActionsFabProps) {
  const { t } = useTranslation(['home', 'share', 'common']);
  const { colors } = theme;
  const insets = useSafeAreaInsets();
  const { minimized, collapse } = useFloatingNavigationMotion();
  const anchorEnd = anchor === 'end';
  const anchorStyle = anchorEnd ? { right: horizontalInset } : { left: horizontalInset };

  const transferJob = useTransferProgressStore((s) => s.job);
  const handoffNonce = useTransferProgressStore((s) => s.handoffNonce);
  const cancelTransfer = useTransferProgressStore((s) => s.cancelTransfer);
  const dismissTransfer = useTransferProgressStore((s) => s.dismissTransfer);
  const devices = useEngineStore((s) => s.devices);
  const sendSheetOpen = useSendSheetStore((s) => s.queue.length > 0);

  const summary = useMemo(
    () => summarizeTransferJob(transferJob, devices),
    [transferJob, devices],
  );

  const notifiedSizeLimitJob = useRef<string | null>(null);
  useEffect(() => {
    if (!transferJob || summary?.phase !== 'remote_discarded' ||
        !summary.peers.some((peer) => peer.errorCode === 'limit_exceeded') ||
        notifiedSizeLimitJob.current === transferJob.id) return;
    notifiedSizeLimitJob.current = transferJob.id;
    useMessageStore.getState().showMessage(t('share:send.targetState.receiver_size_limit'), 'error');
  }, [transferJob, summary, t]);

  // 本地展开态即刻响应点按。
  const [localOpen, setLocalOpen] = useState(open);
  const [popoverOpen, setPopoverOpen] = useState(false);
  const [popoverMounted, setPopoverMounted] = useState(false);
  const [cachedPopover, setCachedPopover] = useState<{
    job: ActiveTransferJob;
    summary: TransferJobSummary;
  } | null>(null);
  useEffect(() => {
    setLocalOpen(open);
  }, [open]);
  const setOpen = useCallback(
    (next: boolean) => {
      setLocalOpen(next);
      // The document picker can background React before effects run. Release the
      // navigation bar and commit the closed state before opening native UI.
      if (openSignal) openSignal.value = next;
      onOpenChange(next);
    },
    [onOpenChange, openSignal],
  );

  // 传输消失时关闭详情浮卡;保留最后一帧数据直到退场动画播完
  useEffect(() => {
    if (transferJob && summary) {
      setCachedPopover({ job: transferJob, summary });
    } else {
      setPopoverOpen(false);
    }
  }, [transferJob, summary]);

  // 成功或中转暂存终态停留 2s 后自动恢复为 + FAB(若未打开浮卡或 SendSheet)
  useEffect(() => {
    if (
      !summary ||
      popoverOpen ||
      sendSheetOpen ||
      (summary.phase !== 'success' && summary.phase !== 'relay_stored')
    ) {
      return;
    }
    const timer = setTimeout(() => {
      dismissTransfer();
    }, 2000);
    return () => clearTimeout(timer);
  }, [summary, popoverOpen, sendSheetOpen, dismissTransfer]);

  const inTransferMode = Boolean(summary) && !localOpen;

  const [mounted, setMounted] = useState(open);
  // Android can restore the last animated menu frame after the picker.
  // Give the idle button its own static colors and plus glyph.
  const idle = !mounted && !inTransferMode;
  const pendingAction = useRef<(() => void) | null>(null);
  const progress = useSharedValue(0);
  const popoverProgress = useSharedValue(0);
  const transferProgress = useSharedValue(inTransferMode ? 1 : 0);
  const handoffHalo = useSharedValue(0);

  const unmount = useCallback(() => setMounted(false), []);
  const unmountPopover = useCallback(() => {
    setPopoverMounted(false);
  }, []);

  useEffect(() => {
    if (popoverOpen && transferJob && summary) {
      setPopoverMounted(true);
      popoverProgress.value = withSpring(1, { damping: 22, stiffness: 260, mass: 0.8 });
    } else if (popoverMounted) {
      popoverProgress.value = withTiming(
        0,
        { duration: 160, easing: Easing.in(Easing.quad) },
        (finished) => {
          if (finished) scheduleOnRN(unmountPopover);
        },
      );
    }
  }, [popoverOpen, transferJob, summary, popoverProgress, unmountPopover]);

  useEffect(() => {
    if (openSignal) openSignal.value = localOpen;
    if (localOpen) {
      setMounted(true);
      progress.value = withSpring(1, { damping: 22, stiffness: 260, mass: 0.8 });
    } else if (mounted) {
      progress.value = withTiming(0, { duration: 150, easing: Easing.in(Easing.quad) }, (f) => {
        if (f) scheduleOnRN(unmount);
      });
    }
    // mounted 不入依赖:开→挂载,关→播完退场再卸载
  }, [localOpen, openSignal, progress, unmount]);

  useEffect(() => {
    transferProgress.value = withSpring(inTransferMode ? 1 : 0, {
      damping: 20,
      stiffness: 240,
      mass: 0.85,
    });
  }, [inTransferMode, transferProgress]);

  useEffect(() => {
    if (handoffNonce === 0) return;
    handoffHalo.value = 0;
    handoffHalo.value = withSequence(
      withTiming(1, { duration: 480, easing: Easing.out(Easing.cubic) }),
      withTiming(0, { duration: 180 }),
    );
  }, [handoffNonce, handoffHalo]);

  useEffect(() => {
    if (!openSignal) return;
    return () => {
      openSignal.value = false;
    };
  }, [openSignal]);

  useEffect(() => {
    if (!localOpen && !popoverOpen) return;
    const h = BackHandler.addEventListener('hardwareBackPress', () => {
      if (popoverOpen) {
        setPopoverOpen(false);
        return true;
      }
      setOpen(false);
      return true;
    });
    return () => h.remove();
  }, [localOpen, popoverOpen, setOpen]);

  const accentContainer = String(colors.accentContainer);
  const accent = String(colors.accent);
  const surfaceLowest = String(colors.surfaceLowest);

  const fabStyle = useAnimatedStyle(() => {
    const tVal = transferProgress.value;
    const mVal = Math.min(1, progress.value);
    const small = collapse.value * (1 - mVal);
    const idleSize = FAB_SIZE + (MINI_SIZE - FAB_SIZE) * small;
    const size = idleSize + (TRANSFER_FAB_SIZE - idleSize) * tVal;
    const baseRadius = FAB_CORNER + (FAB_SIZE / 2 - FAB_CORNER) * mVal;
    const radius = baseRadius + (TRANSFER_FAB_CORNER - baseRadius) * tVal;
    const menuBg = interpolateColor(mVal, [0, 1], [accentContainer, accent]);
    const bg = interpolateColor(tVal, [0, 1], [menuBg, surfaceLowest]);
    return {
      width: size,
      height: size,
      borderRadius: radius + (MINI_SIZE / 2 - radius) * small * (1 - tVal),
      backgroundColor: bg,
    };
  });

  const fabIconStyle = useAnimatedStyle(() => ({
    opacity: 1 - Math.min(1, transferProgress.value * 1.4),
    transform: [
      { rotate: `${progress.value * 45}deg` },
      { scale: 1 - transferProgress.value * 0.5 },
    ],
  }));
  const closedIconStyle = useAnimatedStyle(() => ({
    opacity: 1 - Math.min(1, progress.value),
  }));
  const openIconStyle = useAnimatedStyle(() => ({
    opacity: Math.min(1, progress.value),
  }));
  const transferLayerStyle = useAnimatedStyle(() => ({
    opacity: Math.min(1, transferProgress.value * 1.25),
    transform: [{ scale: 0.6 + transferProgress.value * 0.4 }],
  }));
  const haloStyle = useAnimatedStyle(() => ({
    opacity: handoffHalo.value > 0 ? (1 - handoffHalo.value) * 0.85 : 0,
    transform: [{ scale: 0.9 + handoffHalo.value * 0.35 }],
  }));
  const scrimStyle = useAnimatedStyle(() => ({
    opacity: Math.max(progress.value, popoverProgress.value) * 0.32,
  }));
  const popoverAnimStyle = useAnimatedStyle(() => {
    const p = popoverProgress.value;
    return {
      opacity: Math.min(1, p * 1.15),
      transform: [
        { translateY: (1 - p) * 20 },
        { translateX: (1 - p) * (anchorEnd ? 18 : -18) },
        { scale: 0.9 + p * 0.1 },
      ],
    };
  });

  const handleFabPress = useCallback(() => {
    if (minimized) minimized.value = false;
    Haptics.performAndroidHapticsAsync(Haptics.AndroidHaptics.Virtual_Key).catch(() => {});
    if (localOpen) {
      setOpen(false);
    } else if (summary) {
      setPopoverOpen((prev) => !prev);
    } else {
      setOpen(true);
    }
  }, [localOpen, minimized, setOpen, summary]);

  // A native picker can pause the app mid-animation. Launch after the menu
  // has actually closed so the visible icon and hit targets agree on return.
  useEffect(() => {
    if (mounted && !localOpen) return;
    const action = pendingAction.current;
    pendingAction.current = null;
    if (!localOpen) action?.();
  }, [localOpen, mounted]);

  const runItem = useCallback(
    (fn: () => void) => {
      if (!localOpen || pendingAction.current) return;
      pendingAction.current = fn;
      setOpen(false);
    },
    [localOpen, setOpen],
  );

  const handleCancelTransfer = useCallback(() => {
    setPopoverOpen(false);
    void cancelTransfer().then(() => {
      useMessageStore.getState().showMessage(t('share:send.cancelled'), 'info');
    });
  }, [cancelTransfer, t]);

  const handleOpenSendSheet = useCallback(() => {
    if (!transferJob) return;
    setPopoverOpen(false);
    if (transferJob.item) {
      useSendSheetStore.getState().open({ item: transferJob.item });
    } else if (transferJob.draftText !== undefined) {
      useSendSheetStore.getState().open({ draftText: transferJob.draftText });
    }
  }, [transferJob]);

  const handleOpenAddMenuFromPopover = useCallback(() => {
    setPopoverOpen(false);
    setOpen(true);
  }, [setOpen]);

  // 自下而上的视觉顺序:离 FAB 最近的是最常用的「上传剪贴板」
  const items: Item[] = [
    { key: 'photo', icon: 'camera-outline', label: t('home:fab.takePhoto'), onPress: onTakePhoto },
    { key: 'image', icon: 'image-outline', label: t('home:fab.pickImage'), onPress: onPickImage },
    { key: 'file', icon: 'document-outline', label: t('home:fab.pickFile'), onPress: onPickFile },
    {
      key: 'clip',
      icon: 'clipboard-outline',
      label: t('home:fab.uploadClipboard'),
      onPress: onUploadClipboard,
    },
  ];

  const fabBottom = insets.bottom + 12;
  const menuBottom = fabBottom + FAB_SIZE + 8;
  const popoverBottom = fabBottom + TRANSFER_FAB_SIZE + 10;

  const primaryDevice = summary?.primaryDevice ?? {
    ...FALLBACK_PEER_DEVICE,
    id: summary?.primaryDeviceId ?? FALLBACK_PEER_DEVICE.id,
  };

  const activePopoverData =
    transferJob && summary ? { job: transferJob, summary } : cachedPopover;

  return (
    <>
      {(mounted || popoverMounted) && (
        <>
          <Animated.View
            style={[StyleSheet.absoluteFill, s.scrim, scrimStyle]}
            pointerEvents="none"
          />
          <Pressable
            style={[StyleSheet.absoluteFill, s.scrimTouch]}
            onPress={() => {
              setPopoverOpen(false);
              if (localOpen) setOpen(false);
            }}
            accessibilityRole="button"
            accessibilityLabel={t('home:a11y.closeMenu')}
          />
        </>
      )}

      {mounted && (
        <View
          accessibilityRole="menu"
          style={[
            s.menu,
            anchorStyle,
            { bottom: menuBottom, alignItems: anchorEnd ? 'flex-end' : 'flex-start' },
          ]}
          pointerEvents="box-none"
        >
          {items.map((item, index) => (
            <MenuItem
              key={item.key}
              item={item}
              order={items.length - 1 - index}
              progress={progress}
              colors={colors}
              onPress={() => runItem(item.onPress)}
            />
          ))}
        </View>
      )}

      {popoverMounted && activePopoverData && (
        <Animated.View
          pointerEvents={popoverOpen ? 'auto' : 'none'}
          style={[
            s.popoverWrap,
            { bottom: popoverBottom },
            popoverAnimStyle,
          ]}
        >
          <TransferPopoverCard
            job={activePopoverData.job}
            summary={activePopoverData.summary}
            colors={colors}
            onCancel={handleCancelTransfer}
            onDismiss={() => {
              setPopoverOpen(false);
              dismissTransfer();
            }}
            onOpenSheet={
              activePopoverData.job.item || activePopoverData.job.draftText !== undefined
                ? handleOpenSendSheet
                : undefined
            }
            onAddContent={handleOpenAddMenuFromPopover}
          />
        </Animated.View>
      )}

      <View
        style={[
          s.fabAnchor,
          anchorStyle,
          { bottom: fabBottom },
        ]}
        pointerEvents="box-none"
      >
        <Animated.View
          pointerEvents="none"
          style={[
            s.handoffHalo,
            { borderColor: colors.accent },
            haloStyle,
          ]}
        />

        <Animated.View style={[s.fabWrap, fabStyle]}>
          <Pressable
            testID="home-add-fab"
            onPress={handleFabPress}
            android_ripple={{ color: colors.fillSecondary as string }}
            style={[s.fab, idle && { backgroundColor: colors.accentContainer }]}
            accessibilityRole="button"
            accessibilityState={{ expanded: localOpen || popoverOpen }}
            accessibilityLabel={
              inTransferMode
                ? summary?.phase === 'remote_discarded' && summary.peers.some((peer) => peer.errorCode === 'limit_exceeded')
                  ? t('share:send.targetState.receiver_size_limit')
                  : summary && summary.progress > 0
                    ? t('share:send.fabProgressLabel', {
                        percent: Math.round(summary.progress * 100),
                      })
                    : t(`share:send.targetState.${summary?.phase ?? 'preparing'}`)
                : localOpen
                  ? t('home:a11y.closeMenu')
                  : t('home:a11y.addContent')
            }
          >
            {idle ? (
              <Ionicons name="add" size={24} color={colors.onAccentContainer} />
            ) : (
              <Animated.View style={[s.centerLayer, fabIconStyle]}>
                <Animated.View style={closedIconStyle}>
                  <Ionicons name="add" size={24} color={colors.onAccentContainer} />
                </Animated.View>
                <Animated.View style={[StyleSheet.absoluteFill, s.centerLayer, openIconStyle]}>
                  <Ionicons name="add" size={24} color={colors.onAccent} />
                </Animated.View>
              </Animated.View>
            )}

            {summary ? (
              <Animated.View style={[s.centerLayer, transferLayerStyle]} pointerEvents="none">
                <SendDeviceAvatar
                  device={primaryDevice}
                  phase={summary.phase}
                  progress={summary.progress}
                  ringSize={TRANSFER_FAB_SIZE}
                  strokeWidth={3.8}
                  ringBorderRadius={16.5}
                  innerBorderRadius={12}
                  innerBackgroundColor={colors.surfaceHigh}
                  trackColor={colors.surfaceHighest as string}
                  activeRingColor={colors.accent as string}
                  successRingColor={colors.success as string}
                  relayRingColor={colors.info as string}
                  failedRingColor={colors.error as string}
                  badgeBorderColor={colors.surfaceLowest}
                  badgeIdleBg={colors.accentContainer}
                  badgeIdleFg={colors.onAccentContainer as string}
                />
              </Animated.View>
            ) : null}
          </Pressable>
        </Animated.View>

        {inTransferMode && summary && summary.totalCount > 1 ? (
          <View
            pointerEvents="none"
            testID="home-fab-peer-count"
            style={[
              s.countBadge,
              {
                backgroundColor: colors.accent,
                borderColor: colors.background,
              },
            ]}
          >
            <Text style={[s.countBadgeText, { color: colors.onAccent }]}>
              ×{summary.totalCount}
            </Text>
          </View>
        ) : null}
      </View>
    </>
  );
}

function TransferPopoverCard({
  job,
  summary,
  colors,
  onCancel,
  onDismiss,
  onOpenSheet,
  onAddContent,
}: {
  job: ActiveTransferJob;
  summary: TransferJobSummary;
  colors: ColorScheme;
  onCancel: () => void;
  onDismiss: () => void;
  onOpenSheet?: () => void;
  onAddContent: () => void;
}) {
  const { t } = useTranslation(['share', 'common', 'home']);
  const Icon = job.kind === 'Image' ? ImageIcon : job.kind === 'Group' ? Folder : FileText;
  const pct = Math.round(summary.progress * 100);
  const subtitlePhase =
    summary.phase === 'remote_discarded' && summary.peers.length === 1 && summary.peers[0].errorCode === 'limit_exceeded'
      ? t('share:send.targetState.receiver_size_limit')
      : summary.phase === 'sending' && pct > 0
      ? t('share:send.sendingPercent', { percent: pct })
      : summary.phase === 'failed'
        ? t('share:send.failed')
        : t(`share:send.targetState.${summary.phase}`, { defaultValue: t('share:send.sending') });

  return (
    <View
      testID="home-transfer-popover"
      style={[
        s.popover,
        {
          backgroundColor: colors.surfaceLow,
          borderColor: colors.separator,
        },
      ]}
    >
      <View style={[s.popoverHeader, { borderBottomColor: colors.separator }]}>
        <View style={[s.popoverIconBox, { backgroundColor: colors.accentContainer }]}>
          <Icon size={18} color={colors.onAccentContainer as string} />
        </View>
        <View style={s.popoverMeta}>
          <Text style={[s.popoverTitle, { color: colors.textPrimary }]} numberOfLines={1}>
            {job.title}
          </Text>
          <Text style={[s.popoverSub, { color: colors.textSecondary }]} numberOfLines={1}>
            {job.size ? `${formatFileSize(job.size)} · ` : ''}
            {subtitlePhase}
          </Text>
        </View>
      </View>

      <ScrollView
        style={s.peerScroll}
        contentContainerStyle={s.peerList}
        showsVerticalScrollIndicator={false}
      >
        {summary.peers.map((peer) => {
          const dev = peer.device;
          const displayName = dev?.name || dev?.reported_name || peer.deviceId.slice(0, 8);
          const features = dev?.fingerprint
            ? (catFeaturesOf(dev.fingerprint) ?? localAvatarCatFeatures(peer.deviceId))
            : localAvatarCatFeatures(peer.deviceId);
          const peerPct = Math.round(peer.progress * 100);
          const barColor =
            peer.phase === 'success'
              ? colors.success
              : peer.phase === 'relay_stored'
                ? colors.info
                : peer.phase === 'failed' ||
                    peer.phase === 'unconfirmed' ||
                    peer.phase === 'remote_discarded'
                  ? colors.error
                  : colors.accent;
          const statusLabel = peer.phase === 'remote_discarded' && peer.errorCode === 'limit_exceeded'
            ? t('share:send.targetState.receiver_size_limit')
            : peer.phase === 'sending' && peerPct > 0
              ? `${peerPct}%`
              : t(`share:send.targetState.${peer.phase}`, {
                  defaultValue: t('share:send.sending'),
                });
          return (
            <View
              key={peer.deviceId}
              style={[s.peerRow, { backgroundColor: colors.surfaceLowest }]}
            >
              <View style={[s.peerAvatarBox, { backgroundColor: colors.surfaceHigh }]}>
                {features ? (
                  <PixelCatSvg features={features} size={24} />
                ) : (
                  <MonitorSmartphone size={18} color={colors.textSecondary as string} />
                )}
              </View>
              <View style={s.peerInfo}>
                <View style={s.peerTopRow}>
                  <Text style={[s.peerName, { color: colors.textPrimary }]} numberOfLines={1}>
                    {displayName}
                  </Text>
                  <Text style={[s.peerStatus, { color: barColor }]} numberOfLines={1}>
                    {peer.route === 'lan_direct' ? `${t('history:transfer.routeLanDirect')} · ` : ''}
                    {statusLabel}
                  </Text>
                </View>
                <View style={[s.progressTrack, { backgroundColor: colors.surfaceHighest }]}>
                  <View
                    style={[
                      s.progressFill,
                      {
                        backgroundColor: barColor,
                        width: `${Math.max(4, Math.min(100, peerPct))}%`,
                      },
                    ]}
                  />
                </View>
              </View>
            </View>
          );
        })}
      </ScrollView>

      <View style={s.popoverActions}>
        {summary.hasActive ? (
          <Pressable
            testID="home-transfer-cancel"
            onPress={onCancel}
            android_ripple={{ color: colors.fillTertiary as string }}
            style={[s.actionBtn, { backgroundColor: colors.errorContainer }]}
          >
            <Text style={[s.actionBtnText, { color: colors.onErrorContainer }]}>
              {t('share:send.cancelTransfer')}
            </Text>
          </Pressable>
        ) : (
          <Pressable
            testID="home-transfer-dismiss"
            onPress={onDismiss}
            android_ripple={{ color: colors.fillTertiary as string }}
            style={[s.actionBtn, { backgroundColor: colors.surfaceHigh }]}
          >
            <Text style={[s.actionBtnText, { color: colors.textPrimary }]}>
              {t('common:action.close')}
            </Text>
          </Pressable>
        )}

        {onOpenSheet ? (
          <Pressable
            testID="home-transfer-open-sheet"
            onPress={onOpenSheet}
            android_ripple={{ color: colors.fillTertiary as string }}
            style={[s.actionBtn, s.actionBtnGrow, { backgroundColor: colors.accentContainer }]}
          >
            <Text style={[s.actionBtnText, { color: colors.onAccentContainer }]}>
              {t('share:send.openPanel')}
            </Text>
          </Pressable>
        ) : null}

        <Pressable
          testID="home-transfer-add-more"
          onPress={onAddContent}
          android_ripple={{ color: colors.fillTertiary as string }}
          accessibilityRole="button"
          accessibilityLabel={t('home:a11y.addContent')}
          style={[s.actionIconBtn, { backgroundColor: colors.surfaceHigh }]}
        >
          <Ionicons name="add" size={20} color={colors.textPrimary} />
        </Pressable>
      </View>
    </View>
  );
}

function MenuItem({
  item,
  order,
  progress,
  colors,
  onPress,
}: {
  item: Item;
  order: number;
  progress: SharedValue<number>;
  colors: ColorScheme;
  onPress: () => void;
}) {
  // 逐项错峰:每项占用 progress 的一段区间
  const style = useAnimatedStyle(() => {
    const start = order * 0.12;
    const local = Math.min(1, Math.max(0, (progress.value - start) / (1 - start)));
    return {
      opacity: local,
      transform: [{ translateY: (1 - local) * 16 }, { scale: 0.92 + local * 0.08 }],
    };
  });
  return (
    <Animated.View style={[s.itemWrap, style]}>
      <Pressable
        testID={`home-add-${item.key}`}
        onPress={onPress}
        android_ripple={{ color: colors.fillSecondary as string }}
        accessibilityRole="menuitem"
        accessibilityLabel={item.label}
        style={[s.item, { backgroundColor: colors.accentContainer }]}
      >
        <Ionicons name={item.icon} size={24} color={colors.onAccentContainer} />
        <Text style={[s.itemLabel, { color: colors.onAccentContainer }]} numberOfLines={1}>
          {item.label}
        </Text>
      </Pressable>
    </Animated.View>
  );
}

const s = StyleSheet.create({
  scrim: { backgroundColor: '#000000', zIndex: 15 },
  scrimTouch: { zIndex: 16 },
  menu: {
    position: 'absolute',
    gap: ITEM_GAP,
    zIndex: 21,
  },
  itemWrap: {
    borderRadius: ITEM_HEIGHT / 2,
    overflow: 'hidden',
    elevation: 3,
  },
  item: {
    height: ITEM_HEIGHT,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingLeft: 20,
    paddingRight: 24,
  },
  itemLabel: {
    ...m3Type.titleMedium,
  },
  fabAnchor: {
    position: 'absolute',
    width: FAB_SIZE,
    height: FAB_SIZE,
    alignItems: 'center',
    justifyContent: 'center',
    zIndex: 20,
  },
  handoffHalo: {
    position: 'absolute',
    width: TRANSFER_FAB_SIZE + 10,
    height: TRANSFER_FAB_SIZE + 10,
    borderRadius: TRANSFER_FAB_CORNER + 5,
    borderWidth: 2.5,
  },
  fabWrap: {
    width: FAB_SIZE,
    height: FAB_SIZE,
    borderRadius: FAB_CORNER,
    overflow: 'hidden',
    elevation: 3,
  },
  fab: {
    flex: 1,
    justifyContent: 'center',
    alignItems: 'center',
  },
  centerLayer: {
    position: 'absolute',
    inset: 0,
    justifyContent: 'center',
    alignItems: 'center',
  },
  countBadge: {
    position: 'absolute',
    top: -6,
    right: -6,
    minWidth: 20,
    height: 20,
    paddingHorizontal: 5,
    borderRadius: 10,
    borderWidth: 2,
    alignItems: 'center',
    justifyContent: 'center',
    elevation: 4,
  },
  countBadgeText: {
    fontSize: 10.5,
    fontWeight: '700',
  },
  popoverWrap: {
    position: 'absolute',
    left: 16,
    right: 16,
    zIndex: 22,
  },
  popover: {
    borderRadius: 24,
    padding: 16,
    borderWidth: StyleSheet.hairlineWidth,
    elevation: 6,
    gap: 12,
  },
  popoverHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingBottom: 12,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  popoverIconBox: {
    width: 40,
    height: 40,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
  },
  popoverMeta: {
    flex: 1,
    minWidth: 0,
    gap: 2,
  },
  popoverTitle: {
    fontSize: 14,
    fontWeight: '600',
  },
  popoverSub: {
    fontSize: 12,
  },
  peerScroll: {
    maxHeight: 196,
  },
  peerList: {
    gap: 8,
  },
  peerRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingVertical: 10,
    paddingHorizontal: 12,
    borderRadius: 16,
  },
  peerAvatarBox: {
    width: 34,
    height: 34,
    borderRadius: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  peerInfo: {
    flex: 1,
    minWidth: 0,
    gap: 6,
  },
  peerTopRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 8,
  },
  peerName: {
    flex: 1,
    fontSize: 13,
    fontWeight: '600',
  },
  peerStatus: {
    fontSize: 11.5,
    fontWeight: '600',
  },
  progressTrack: {
    height: 5,
    borderRadius: 3,
    overflow: 'hidden',
  },
  progressFill: {
    height: '100%',
    borderRadius: 3,
  },
  popoverActions: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  actionBtn: {
    height: 38,
    paddingHorizontal: 14,
    borderRadius: 19,
    alignItems: 'center',
    justifyContent: 'center',
    overflow: 'hidden',
  },
  actionBtnGrow: {
    flex: 1,
  },
  actionBtnText: {
    fontSize: 12.5,
    fontWeight: '600',
  },
  actionIconBtn: {
    width: 38,
    height: 38,
    borderRadius: 19,
    alignItems: 'center',
    justifyContent: 'center',
    overflow: 'hidden',
  },
});
