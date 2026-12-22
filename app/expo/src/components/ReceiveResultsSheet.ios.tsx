import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
  type ColorValue,
} from 'react-native';
import { RNHostView } from '@expo/ui/swift-ui';
import * as Haptics from 'expo-haptics';
import { AlertCircle, ArrowDown, ArrowUp, Check, Cloud, X } from 'lucide-react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { useTranslation } from 'react-i18next';

import { GlassContainer, IosBottomSheet } from '@/components/ui';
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
import { useTransferProgressStore } from '@/stores/transferProgressStore';
import type { ClipboardItem } from '@/types/clipboard';
import {
  hexToRgba,
  iosColors,
  iosSystemHex,
} from '@/theme/iosDesignTokens';

/**
 * 重新设计的 iOS 极简「传输中」临时面板：
 * - 仅展示进行中（含刚失败待重试）的传输任务；
 * - 无分段 Tab、无设置开关、无最近完成历史、无多余「后台继续」按钮；
 * - 每条任务复用整卡背景进度填充视觉语言；
 * - 全部传输完成后短暂展示完成态并自动收起。
 */
export function ReceiveResultsSheet({
  visible,
  onClose,
}: {
  visible: boolean;
  onClose: () => void;
  onSelectItem?: (item: ClipboardItem) => void;
}) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const isDark = theme.isDark;
  const insets = useSafeAreaInsets();
  const devices = useEngineStore((s) => s.devices);
  const records = useEngineStore((s) => s.records);
  const transfers = useEngineOperationsStore((s) => s.transfers);
  const discardReceive = useEngineOperationsStore((s) => s.discardReceive);
  const dismissTransfer = useEngineOperationsStore((s) => s.dismissTransfer);

  const [busyId, setBusyId] = useState<string | null>(null);
  const hadTasksWhileOpen = useRef(false);

  const deviceNames = useMemo(() => buildDeviceNameMap(devices), [devices]);
  const recordMap = useMemo(() => new Map(records.map((r) => [r.profileHash, r])), [records]);

  const inFlightTransfers = useMemo(
    () => transfers.filter((item) => item.phase === 'active' || item.phase === 'failed'),
    [transfers],
  );

  // 全部任务完成后自动收起临时面板
  useEffect(() => {
    if (!visible) {
      hadTasksWhileOpen.current = false;
      return;
    }
    if (inFlightTransfers.length > 0) {
      hadTasksWhileOpen.current = true;
      return;
    }
    if (hadTasksWhileOpen.current) {
      const timer = setTimeout(() => {
        onClose();
      }, 1100);
      return () => clearTimeout(timer);
    }
  }, [visible, inFlightTransfers.length, onClose]);

  const cardBg: ColorValue =
    iosColors?.secondarySystemGroupedBackground ??
    (isDark
      ? iosSystemHex.secondaryGroupedBackground.dark
      : iosSystemHex.secondaryGroupedBackground.light);
  const labelColor: ColorValue =
    iosColors?.label ?? (isDark ? iosSystemHex.label.dark : iosSystemHex.label.light);
  const secondaryLabel: ColorValue =
    iosColors?.secondaryLabel ??
    (isDark ? iosSystemHex.secondaryLabel.dark : iosSystemHex.secondaryLabel.light);
  const separatorColor: ColorValue =
    iosColors?.separator ?? (isDark ? 'rgba(84, 84, 88, 0.56)' : 'rgba(60, 60, 67, 0.14)');
  const fillTertiary: ColorValue =
    iosColors?.tertiarySystemFill ??
    (isDark ? 'rgba(118, 118, 128, 0.24)' : 'rgba(116, 116, 128, 0.10)');

  const blueColor = isDark ? '#0A84FF' : '#007AFF';
  const greenColor = isDark ? '#30D158' : '#1F8A3C';
  const greenBright = isDark ? '#30D158' : '#34C759';
  const redColor = isDark ? '#FF453A' : '#FF3B30';
  const primaryIconHex = isDark ? '#FFFFFF' : '#000000';

  const deviceNameOf = (peerId?: string) => {
    if (!peerId) return t('history:receiveQueue.remoteDevice');
    return deviceNames.get(peerId) ?? peerId.slice(0, 8);
  };

  const describeTransferTitle = (item: EngineTransferItem): string => {
    if (item.historyId) {
      const rec = recordMap.get(item.historyId);
      if (rec) {
        return rec.dataName || rec.text?.trim().slice(0, 48) || t('history:receiveQueue.clipboardContent');
      }
    }
    if (item.fileCount > 1) {
      return t('history:receiveQueue.filesCount', { count: item.fileCount });
    }
    if (item.contentKind === 'image') return t('history:receiveQueue.imageContent');
    if (item.contentKind === 'file' || item.contentKind === 'files') return t('history:kind.file');
    if (item.contentKind === 'text') return t('history:receiveQueue.textContent');
    return t('history:receiveQueue.clipboardContent');
  };

  const routeBadge = (route: TransferRoute) => {
    if (route === 'relay') {
      return { label: 'Relay', color: blueColor, bg: hexToRgba(blueColor, 0.14) };
    }
    if (route === 'hybrid') {
      return { label: 'Hybrid', color: blueColor, bg: hexToRgba(blueColor, 0.14) };
    }
    if (route === 'p2p' || route === 'lan_direct') {
      return {
        label: route === 'lan_direct' ? t('history:transfer.routeLanDirect') : 'P2P',
        color: greenColor,
        bg: hexToRgba(greenBright, 0.15),
      };
    }
    return null;
  };

  const handleCancelTransfer = async (item: EngineTransferItem) => {
    if (busyId) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    setBusyId(item.id);
    try {
      if (item.phase === 'failed') {
        dismissTransfer(item.id);
      } else if (item.direction === 'receive') {
        await discardReceive(item.id);
      } else {
        await useTransferProgressStore.getState().cancelTransfer();
        dismissTransfer(item.id);
      }
    } catch (err) {
      Alert.alert(
        t('history:transfer.cancel'),
        err instanceof Error ? err.message : t('shell:unavailable'),
      );
    } finally {
      setBusyId(null);
    }
  };

  const handleRetryTransfer = async (item: EngineTransferItem) => {
    if (busyId) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    setBusyId(item.id);
    try {
      if (item.direction === 'send' && item.historyId && item.targets.length > 0) {
        const failedIds = item.targets
          .filter((tg) => tg.state === 'failed' || tg.state === 'interrupted')
          .map((tg) => tg.peerId);
        const targetIds = failedIds.length > 0 ? failedIds : item.targets.map((tg) => tg.peerId);
        dismissTransfer(item.id);
        await useEngineStore.getState().resendHistoryItem(item.historyId, targetIds);
      } else {
        dismissTransfer(item.id);
        await useEngineStore.getState().refreshAll();
      }
    } catch (err) {
      Alert.alert(
        t('history:transfer.retryAction'),
        err instanceof Error ? err.message : t('shell:unavailable'),
      );
    } finally {
      setBusyId(null);
    }
  };

  const bottomPadding = Math.max(24, insets.bottom + 12);

  return (
    <IosBottomSheet standalone visible={visible} onDismiss={onClose} detents={['medium', 'large']}>
      <RNHostView matchContents={false}>
        <View testID="transfer-sheet" style={styles.sheetRoot}>
          {/* Minimalist Header: Title + Live Count + Close */}
          <View style={styles.header}>
            <View style={styles.titleRow}>
              <Text
                testID="transfer-sheet-title"
                style={[styles.headerTitle, { color: labelColor }]}
                numberOfLines={1}
              >
                {t('history:transfer.inFlightTitle')}
              </Text>
              <View style={[styles.countPill, { backgroundColor: fillTertiary }]}>
                <Text style={[styles.countText, { color: secondaryLabel }]}>
                  {inFlightTransfers.length}
                </Text>
              </View>
            </View>
            <Pressable
              testID="transfer-sheet-close"
              accessibilityRole="button"
              accessibilityLabel={t('common:action.close')}
              onPress={onClose}
            >
              <GlassContainer shape="circle" interactive style={styles.closeBtn}>
                <X size={17} color={primaryIconHex} strokeWidth={2.4} />
              </GlassContainer>
            </Pressable>
          </View>

          <ScrollView
            style={styles.scroll}
            contentContainerStyle={[styles.scrollContent, { paddingBottom: bottomPadding }]}
            showsVerticalScrollIndicator={false}
          >
            {inFlightTransfers.length === 0 ? (
              <View style={styles.emptyWrap}>
                <View style={[styles.emptyIcon, { backgroundColor: hexToRgba(greenBright, 0.14) }]}>
                  <Check size={18} color={greenColor} strokeWidth={2.6} />
                </View>
                <Text style={[styles.emptyText, { color: secondaryLabel }]}>
                  {t('history:transfer.emptyInFlight')}
                </Text>
              </View>
            ) : (
              inFlightTransfers.map((item) => {
                const isSend = item.direction === 'send';
                const isFailed = item.phase === 'failed';
                const pct = Math.round(item.progress * 100);
                const accent = isFailed ? redColor : isSend ? blueColor : greenBright;
                const statusColor = isFailed ? redColor : isSend ? blueColor : greenColor;
                const fillBg = hexToRgba(accent, isDark ? 0.16 : 0.10);
                const badge = routeBadge(item.route);
                const bytesText = formatBytesPair(item.bytesTransferred, item.totalBytes);
                const speedText = formatTransferSpeed(item.speedBps);
                const peerLabel = isSend
                  ? item.targets.length > 1
                    ? t('history:transfer.sendingToCount', { count: item.targets.length })
                    : t('history:transfer.sendingTo', { device: deviceNameOf(item.peerId) })
                  : t('history:transfer.fromDevice', { device: deviceNameOf(item.peerId) });
                const metaLine = isFailed
                  ? [peerLabel, item.errorMessage || bytesText || t('history:transfer.failed')]
                      .filter(Boolean)
                      .join(' · ')
                  : [peerLabel, bytesText, speedText].filter(Boolean).join(' · ');
                const isBusy = busyId === item.id;

                return (
                  <View
                    key={item.id}
                    testID={`transfer-sheet-row-${item.id}`}
                    style={[
                      styles.taskRow,
                      { backgroundColor: cardBg, borderColor: separatorColor },
                    ]}
                  >
                    {/* Full-row background progress fill */}
                    <View style={styles.progressBg} pointerEvents="none">
                      <View
                        style={[
                          styles.progressFill,
                          {
                            width: isFailed ? '100%' : `${Math.max(6, pct)}%`,
                            backgroundColor: fillBg,
                          },
                        ]}
                      />
                    </View>

                    <View style={styles.taskInner}>
                      <View style={styles.taskTop}>
                        <View
                          style={[
                            styles.dirBadge,
                            { backgroundColor: hexToRgba(accent, 0.15) },
                          ]}
                        >
                          {isFailed ? (
                            <AlertCircle size={16} color={redColor} strokeWidth={2.4} />
                          ) : isSend ? (
                            <ArrowUp size={16} color={blueColor} strokeWidth={2.5} />
                          ) : (
                            <ArrowDown size={16} color={greenColor} strokeWidth={2.5} />
                          )}
                        </View>

                        <View style={styles.taskInfo}>
                          <View style={styles.taskTitleRow}>
                            <Text style={[styles.taskName, { color: labelColor }]} numberOfLines={1}>
                              {describeTransferTitle(item)}
                            </Text>
                            {badge ? (
                              <View style={[styles.routeTag, { backgroundColor: badge.bg }]}>
                                <Text style={[styles.routeTagText, { color: badge.color }]}>
                                  {badge.label}
                                </Text>
                              </View>
                            ) : null}
                          </View>
                          <Text style={[styles.taskMeta, { color: secondaryLabel }]} numberOfLines={1}>
                            {metaLine}
                          </Text>
                        </View>

                        <View style={styles.taskRight}>
                          {isFailed ? (
                            <Pressable
                              testID="transfer-retry"
                              accessibilityRole="button"
                              accessibilityLabel={t('history:transfer.retryAction')}
                              disabled={isBusy}
                              onPress={() => void handleRetryTransfer(item)}
                              style={[
                                styles.retryBtn,
                                { backgroundColor: redColor, opacity: isBusy ? 0.5 : 1 },
                              ]}
                            >
                              <Text style={styles.retryBtnText}>
                                {t('history:transfer.retryAction')}
                              </Text>
                            </Pressable>
                          ) : (
                            <Text style={[styles.taskPct, { color: statusColor }]}>{pct}%</Text>
                          )}
                          <Pressable
                            testID={`transfer-sheet-cancel-${item.id}`}
                            accessibilityRole="button"
                            accessibilityLabel={t('history:transfer.cancel')}
                            disabled={isBusy}
                            hitSlop={8}
                            onPress={() => void handleCancelTransfer(item)}
                            style={[
                              styles.cancelBtn,
                              { backgroundColor: fillTertiary, opacity: isBusy ? 0.45 : 1 },
                            ]}
                          >
                            <X size={13} color={secondaryLabel as string} strokeWidth={2.4} />
                          </Pressable>
                        </View>
                      </View>

                      {/* Compact inline multi-device chips */}
                      {isSend && item.targets.length > 1 ? (
                        <View style={styles.peerChips}>
                          {item.targets.map((target) => {
                            const isDone = target.state === 'sent';
                            const isRelay = isDone && target.receiptStage === 'relay_stored';
                            const isSending = target.state === 'sending';
                            const isErr = target.state === 'failed' || target.state === 'interrupted';
                            const chipBg = isDone
                              ? hexToRgba(isRelay ? blueColor : greenBright, 0.14)
                              : isSending
                                ? hexToRgba(blueColor, 0.12)
                                : isErr
                                  ? hexToRgba(redColor, 0.14)
                                  : fillTertiary;
                            const chipColor: ColorValue = isDone
                              ? isRelay
                                ? blueColor
                                : greenColor
                              : isSending
                                ? blueColor
                                : isErr
                                  ? redColor
                                  : secondaryLabel;
                            const suffix = isDone
                              ? ''
                              : isSending
                                ? `${Math.round(target.progress * 100)}%`
                                : isErr
                                  ? t('history:transfer.failed')
                                  : t('history:transfer.targetQueued');

                            return (
                              <View key={target.peerId} style={[styles.peerChip, { backgroundColor: chipBg }]}>
                                <Text style={[styles.peerChipText, { color: chipColor }]} numberOfLines={1}>
                                  {deviceNameOf(target.peerId)}
                                  {suffix ? ` ${suffix}` : ''}
                                </Text>
                                {isDone ? (
                                  isRelay ? (
                                    <Cloud size={11} color={blueColor} strokeWidth={2.3} />
                                  ) : (
                                    <Check size={11} color={greenColor} strokeWidth={2.8} />
                                  )
                                ) : null}
                              </View>
                            );
                          })}
                        </View>
                      ) : null}
                    </View>
                  </View>
                );
              })
            )}
          </ScrollView>
        </View>
      </RNHostView>
    </IosBottomSheet>
  );
}

const styles = StyleSheet.create({
  sheetRoot: {
    flex: 1,
    width: '100%',
    backgroundColor: 'transparent',
  },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 18,
    paddingTop: 18,
    paddingBottom: 12,
  },
  titleRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  headerTitle: {
    fontSize: 20,
    fontWeight: '700',
    letterSpacing: -0.3,
  },
  countPill: {
    paddingHorizontal: 8,
    paddingVertical: 2,
    borderRadius: 999,
  },
  countText: {
    fontSize: 12,
    fontWeight: '700',
    fontVariant: ['tabular-nums'],
  },
  closeBtn: {
    width: 44,
    height: 44,
    alignItems: 'center',
    justifyContent: 'center',
  },
  scroll: {
    flex: 1,
  },
  scrollContent: {
    paddingHorizontal: 16,
    paddingTop: 2,
    gap: 10,
  },
  emptyWrap: {
    alignItems: 'center',
    justifyContent: 'center',
    paddingVertical: 28,
    gap: 8,
  },
  emptyIcon: {
    width: 38,
    height: 38,
    borderRadius: 19,
    alignItems: 'center',
    justifyContent: 'center',
  },
  emptyText: {
    fontSize: 15,
    fontWeight: '500',
  },
  taskRow: {
    borderRadius: 16,
    borderCurve: 'continuous' as any,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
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
  taskInner: {
    paddingHorizontal: 14,
    paddingVertical: 13,
    gap: 8,
  },
  taskTop: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
  },
  dirBadge: {
    width: 34,
    height: 34,
    borderRadius: 17,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  taskInfo: {
    flex: 1,
    minWidth: 0,
  },
  taskTitleRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
  },
  taskName: {
    fontSize: 15,
    fontWeight: '600',
    flexShrink: 1,
  },
  routeTag: {
    paddingHorizontal: 6,
    paddingVertical: 2,
    borderRadius: 5,
    flexShrink: 0,
  },
  routeTagText: {
    fontSize: 11,
    fontWeight: '600',
  },
  taskMeta: {
    fontSize: 12,
    marginTop: 2,
    fontVariant: ['tabular-nums'],
  },
  taskRight: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    flexShrink: 0,
  },
  taskPct: {
    fontSize: 15,
    fontWeight: '700',
    fontVariant: ['tabular-nums'],
  },
  retryBtn: {
    height: 26,
    paddingHorizontal: 10,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
  },
  retryBtnText: {
    color: '#FFFFFF',
    fontSize: 12,
    fontWeight: '600',
  },
  cancelBtn: {
    width: 24,
    height: 24,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
  },
  peerChips: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: 6,
    paddingTop: 2,
  },
  peerChip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
    paddingHorizontal: 9,
    paddingVertical: 3,
    borderRadius: 999,
  },
  peerChipText: {
    fontSize: 12,
    fontWeight: '500',
    fontVariant: ['tabular-nums'],
  },
});
