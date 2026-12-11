import React, { useEffect, useMemo } from 'react';
import { Pressable, StyleSheet, Text, View, type ColorValue } from 'react-native';
import Animated, {
  Easing,
  useAnimatedStyle,
  useSharedValue,
  withTiming,
} from 'react-native-reanimated';
import * as Haptics from 'expo-haptics';
import { X } from 'lucide-react-native';
import { useTranslation } from 'react-i18next';
import { buildDeviceNameMap } from '@/engine/mapper';
import { useEngineStore } from '@/engine/store';
import { useTheme } from '@/hooks/useTheme';
import {
  formatBytesPair,
  formatTransferSpeed,
  useEngineOperationsStore,
  type EngineTransferItem,
  type TransferRoute,
} from '@/stores/engineOperationsStore';
import {
  hexToRgba,
  iosCardShadow,
  iosColors,
  iosDimensions,
  iosSystemHex,
} from '@/theme/iosDesignTokens';
import { HistorySyncStatus, type ClipboardItem } from '@/types/clipboard';

export const RECEIVING_PLACEHOLDER_PREFIX = '__unic_receiving__:';

export function makeReceivingPlaceholderItem(transfer: EngineTransferItem): ClipboardItem {
  return {
    profileHash: `${RECEIVING_PLACEHOLDER_PREFIX}${transfer.id}`,
    text: '',
    type: 'Text',
    hasData: false,
    timestamp: transfer.createdAtMs,
    deviceName: '',
    size: transfer.totalBytes,
    starred: false,
    syncStatus: HistorySyncStatus.LocalOnly,
    version: 0,
    lastModified: transfer.updatedAtMs,
    lastAccessed: transfer.updatedAtMs,
    isDeleted: false,
    pinned: false,
    isLocalFileReady: false,
  };
}

export function extractReceivingTransferId(profileHash: string): string | null {
  if (!profileHash.startsWith(RECEIVING_PLACEHOLDER_PREFIX)) return null;
  return profileHash.slice(RECEIVING_PLACEHOLDER_PREFIX.length);
}

function routeLabel(route: TransferRoute, lanLabel: string): string {
  if (route === 'lan_direct') return lanLabel;
  if (route === 'relay') return 'Relay';
  if (route === 'hybrid') return 'Hybrid';
  if (route === 'p2p') return 'P2P';
  return '';
}

function describeIncomingTitle(
  item: EngineTransferItem,
  t: (key: string, opts?: Record<string, unknown>) => string,
): string {
  if (item.fileCount > 1) return t('history:receiveQueue.filesCount', { count: item.fileCount });
  if (item.contentKind === 'image') return t('history:receiveQueue.imageContent');
  if (item.contentKind === 'file' || item.contentKind === 'files') return t('history:kind.file');
  if (item.contentKind === 'text') return t('history:receiveQueue.textContent');
  return t('history:receiveQueue.clipboardContent');
}

export interface ReceivingPlaceholderCardProps {
  transfer: EngineTransferItem;
  surfaceColor?: ColorValue;
  onPress?: () => void;
  onRetry?: (transfer: EngineTransferItem) => void;
}

/**
 * iOS 网格就地接收占位卡片：
 * 网格卡片宽高固定，整张卡片的背景即为柔和推进的进度填充，完成后原地替换为真实历史卡片且零高度跳动。
 */
export function ReceivingPlaceholderCard({
  transfer,
  surfaceColor,
  onPress,
  onRetry,
}: ReceivingPlaceholderCardProps) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const isDark = theme.isDark;
  const devices = useEngineStore((s) => s.devices);
  const discardReceive = useEngineOperationsStore((s) => s.discardReceive);
  const dismissTransfer = useEngineOperationsStore((s) => s.dismissTransfer);

  const deviceNames = useMemo(() => buildDeviceNameMap(devices), [devices]);
  const senderName = transfer.peerId
    ? deviceNames.get(transfer.peerId) ?? transfer.peerId.slice(0, 8)
    : t('history:receiveQueue.remoteDevice');

  const isFailed = transfer.phase === 'failed';
  const clamped = Number.isFinite(transfer.progress)
    ? Math.max(0, Math.min(1, transfer.progress))
    : 0;
  const pct = Math.round(clamped * 100);

  const progressSv = useSharedValue(isFailed ? 1 : Math.max(0.06, clamped));
  useEffect(() => {
    progressSv.value = withTiming(isFailed ? 1 : Math.max(0.06, clamped), {
      duration: 220,
      easing: Easing.out(Easing.cubic),
    });
  }, [clamped, isFailed, progressSv]);

  const fillStyle = useAnimatedStyle(() => ({
    width: `${Math.round(progressSv.value * 100)}%`,
  }));

  const green = isDark ? '#30D158' : '#34C759';
  const greenText = isDark ? '#30D158' : '#1F8A3C';
  const red = isDark ? '#FF453A' : '#FF3B30';
  const cardBg: ColorValue =
    surfaceColor ??
    iosColors?.secondarySystemGroupedBackground ??
    (isDark
      ? iosSystemHex.secondaryGroupedBackground.dark
      : iosSystemHex.secondaryGroupedBackground.light);
  const labelColor: ColorValue =
    iosColors?.label ?? (isDark ? iosSystemHex.label.dark : iosSystemHex.label.light);
  const secondaryLabel: ColorValue =
    iosColors?.secondaryLabel ??
    (isDark ? iosSystemHex.secondaryLabel.dark : iosSystemHex.secondaryLabel.light);
  const fillTertiary: ColorValue =
    iosColors?.tertiarySystemFill ??
    (isDark ? 'rgba(118, 118, 128, 0.24)' : 'rgba(116, 116, 128, 0.10)');

  const fillBg = isFailed
    ? hexToRgba(red, isDark ? 0.18 : 0.10)
    : hexToRgba(green, isDark ? 0.16 : 0.11);
  const borderColor = isFailed ? hexToRgba(red, 0.36) : hexToRgba(green, 0.24);

  const title = describeIncomingTitle(transfer, t);
  const bytesText = formatBytesPair(transfer.bytesTransferred, transfer.totalBytes);
  const speedText = formatTransferSpeed(transfer.speedBps);
  const route = routeLabel(transfer.route, t('history:transfer.routeLanDirect'));
  const metricLine = isFailed
    ? transfer.errorMessage || bytesText || t('history:transfer.failed')
    : [bytesText, speedText].filter(Boolean).join(' · ') || `${pct}%`;

  const handleCancel = () => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    if (isFailed) {
      dismissTransfer(transfer.id);
    } else {
      void discardReceive(transfer.id).catch(() => {});
    }
  };

  const handleRetry = () => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    if (onRetry) {
      onRetry(transfer);
    } else {
      onPress?.();
    }
  };

  return (
    <Pressable
      testID="history-receiving-placeholder"
      accessibilityRole="button"
      accessibilityLabel={`${title}, ${senderName}, ${pct}%`}
      onPress={onPress}
      style={({ pressed }) => [
        styles.gridCard,
        !surfaceColor && iosCardShadow,
        { backgroundColor: cardBg, borderColor },
        pressed && styles.pressed,
      ]}
    >
      <View style={styles.progressBg} pointerEvents="none">
        <Animated.View
          testID="history-receiving-placeholder-progress"
          style={[styles.progressFill, fillStyle, { backgroundColor: fillBg }]}
        />
      </View>

      <View style={styles.gridInner}>
        <View style={styles.gridHeader}>
          <Text
            style={[styles.gridKind, { color: isFailed ? red : greenText }]}
            numberOfLines={1}
          >
            {isFailed
              ? `⚠ ${t('history:transfer.failed')}`
              : `↓ ${t('history:transfer.receivingCardLabel')}`}
          </Text>
          <Pressable
            testID="history-receiving-placeholder-cancel"
            accessibilityRole="button"
            accessibilityLabel={t('history:transfer.cancel')}
            hitSlop={8}
            onPress={handleCancel}
            style={[styles.cancelBtn, { backgroundColor: fillTertiary }]}
          >
            <X size={12} color={secondaryLabel as string} strokeWidth={2.4} />
          </Pressable>
        </View>

        <View style={styles.gridCenter}>
          <Text
            style={[
              styles.gridPct,
              isFailed && styles.gridPctFailed,
              { color: isFailed ? red : greenText },
            ]}
            numberOfLines={1}
          >
            {isFailed ? t('history:transfer.failed') : `${pct}%`}
          </Text>
          <Text style={[styles.gridTitle, { color: labelColor }]} numberOfLines={1}>
            {title}
          </Text>
          <Text style={[styles.gridMeta, { color: secondaryLabel }]} numberOfLines={1}>
            {metricLine}
          </Text>
        </View>

        <View style={styles.gridFooter}>
          <Text style={[styles.gridSender, { color: secondaryLabel }]} numberOfLines={1}>
            {t('history:transfer.fromDevice', { device: senderName })}
          </Text>
          {isFailed ? (
            <Pressable
              testID="transfer-retry"
              accessibilityRole="button"
              accessibilityLabel={t('history:transfer.retryAction')}
              onPress={handleRetry}
              style={[styles.retryPill, { backgroundColor: red }]}
            >
              <Text style={styles.retryPillText}>{t('history:transfer.retryAction')}</Text>
            </Pressable>
          ) : route ? (
            <Text style={[styles.gridRoute, { color: secondaryLabel }]} numberOfLines={1}>
              {route}
            </Text>
          ) : null}
        </View>
      </View>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  progressBg: {
    position: 'absolute',
    top: 0,
    right: 0,
    bottom: 0,
    left: 0,
  },
  progressFill: {
    position: 'absolute',
    top: 0,
    bottom: 0,
    left: 0,
  },
  gridCard: {
    flex: 1,
    borderRadius: iosDimensions.cardCornerRadius,
    borderCurve: 'continuous' as any,
    borderWidth: 1,
    overflow: 'hidden',
  },
  gridInner: {
    flex: 1,
    padding: 12,
    justifyContent: 'space-between',
  },
  gridHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 6,
  },
  gridKind: {
    fontSize: 12,
    fontWeight: '600',
    flexShrink: 1,
  },
  gridCenter: {
    justifyContent: 'center',
    gap: 3,
  },
  gridPct: {
    fontSize: 28,
    fontWeight: '700',
    letterSpacing: -0.7,
    fontVariant: ['tabular-nums'],
    lineHeight: 32,
  },
  gridPctFailed: {
    fontSize: 17,
    lineHeight: 22,
  },
  gridTitle: {
    fontSize: 13,
    fontWeight: '600',
    lineHeight: 17,
  },
  gridMeta: {
    fontSize: 11,
    fontWeight: '500',
    fontVariant: ['tabular-nums'],
    lineHeight: 15,
  },
  gridFooter: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 6,
  },
  gridSender: {
    fontSize: 11,
    flex: 1,
  },
  gridRoute: {
    fontSize: 11,
    fontWeight: '500',
    flexShrink: 0,
  },
  cancelBtn: {
    width: 24,
    height: 24,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  retryPill: {
    height: 24,
    paddingHorizontal: 10,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
  },
  retryPillText: {
    color: '#FFFFFF',
    fontSize: 12,
    fontWeight: '600',
  },
  pressed: {
    opacity: 0.78,
  },
});
