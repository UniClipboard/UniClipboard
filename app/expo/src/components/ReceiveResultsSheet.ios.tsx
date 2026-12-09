import React, { useMemo, useState } from 'react';
import {
  Alert,
  Pressable,
  ScrollView,
  StyleSheet,
  Switch,
  Text,
  View,
  type ColorValue,
} from 'react-native';
import { RNHostView } from '@expo/ui/swift-ui';
import Svg, { Circle } from 'react-native-svg';
import * as Haptics from 'expo-haptics';
import { ArrowDownToLine, Check, Cloud, X } from 'lucide-react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { useTranslation } from 'react-i18next';

import { GlassContainer, IosBottomSheet } from '@/components/ui';
import { buildDeviceNameMap } from '@/engine/mapper';
import { useEngineStore } from '@/engine/store';
import type { EngineDevice, ReceivedContent } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import { PixelCatSvg } from '@/screens/pairing/FingerprintCatSvg';
import { catFeaturesOf, localAvatarCatFeatures } from '@/screens/pairing/fingerprintCat';
import {
  formatBytesPair,
  formatTransferSpeed,
  useEngineOperationsStore,
  type EngineTransferItem,
  type TransferRoute,
} from '@/stores/engineOperationsStore';
import { useTransferProgressStore } from '@/stores/transferProgressStore';
import {
  hexToRgba,
  iosAccent,
  iosColors,
  iosOnAccent,
  iosSystemHex,
} from '@/theme/iosDesignTokens';
import { formatFileSize } from '@/utils';
import { formatRelativeTime } from '@/utils/displayKind';

type TransferTab = 'all' | 'send' | 'recv';

const RING_SIZE = 48;
const RING_STROKE = 3;
const RING_RADIUS = (RING_SIZE - RING_STROKE) / 2;
const RING_CIRC = 2 * Math.PI * RING_RADIUS;

function AvatarProgressRing({
  progress,
  color,
  trackColor,
  device,
  fallbackId,
  fillBg,
}: {
  progress: number;
  color: string;
  trackColor: string;
  device?: EngineDevice;
  fallbackId: string;
  fillBg: ColorValue;
}) {
  const clamped = Number.isFinite(progress) ? Math.max(0, Math.min(1, progress)) : 0;
  const dashOffset = RING_CIRC * (1 - clamped);
  const features = useMemo(() => {
    if (device?.fingerprint) {
      const fp = catFeaturesOf(device.fingerprint);
      if (fp) return fp;
    }
    return localAvatarCatFeatures(device?.id ?? fallbackId);
  }, [device?.fingerprint, device?.id, fallbackId]);

  return (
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
        <Circle
          cx={RING_SIZE / 2}
          cy={RING_SIZE / 2}
          r={RING_RADIUS}
          fill="none"
          stroke={color}
          strokeWidth={RING_STROKE}
          strokeLinecap="round"
          strokeDasharray={`${RING_CIRC} ${RING_CIRC}`}
          strokeDashoffset={dashOffset}
          rotation={-90}
          originX={RING_SIZE / 2}
          originY={RING_SIZE / 2}
        />
      </Svg>
      <View style={[styles.ringInner, { backgroundColor: fillBg }]}>
        {features ? <PixelCatSvg features={features} size={24} /> : null}
      </View>
    </View>
  );
}

/**
 * iOS 统一传输进度中心 Sheet（1:1 复刻交互原型视图 2）。
 * 整合进行中的发送/接收任务、待应用的远端接收队列、接收偏好与最近完成记录。
 */
export function ReceiveResultsSheet({
  visible,
  onClose,
}: {
  visible: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const isDark = theme.isDark;
  const insets = useSafeAreaInsets();
  const received = useEngineStore((s) => s.received);
  const devices = useEngineStore((s) => s.devices);
  const records = useEngineStore((s) => s.records);
  const autoApplyReceived = useEngineStore((s) => s.autoApplyReceived);
  const transfers = useEngineOperationsStore((s) => s.transfers);
  const discardReceive = useEngineOperationsStore((s) => s.discardReceive);
  const dismissTransfer = useEngineOperationsStore((s) => s.dismissTransfer);

  const [tab, setTab] = useState<TransferTab>('all');
  const [busyId, setBusyId] = useState<string | null>(null);

  const deviceNames = useMemo(() => buildDeviceNameMap(devices), [devices]);
  const deviceMap = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices]);
  const recordMap = useMemo(() => new Map(records.map((r) => [r.profileHash, r])), [records]);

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
    (isDark ? 'rgba(118, 118, 128, 0.24)' : 'rgba(116, 116, 128, 0.08)');
  const trackColor = isDark ? 'rgba(235, 235, 245, 0.14)' : 'rgba(120, 120, 128, 0.16)';

  const accentInk = isDark ? iosAccent.dark : iosAccent.light;
  const onAccentInk = isDark ? iosOnAccent.dark : iosOnAccent.light;
  const blueColor = isDark ? '#0A84FF' : '#007AFF';
  const greenColor = isDark ? '#30D158' : '#248A3D';
  const greenBright = isDark ? '#30D158' : '#34C759';
  const purpleColor = isDark ? '#BF5AF2' : '#AF52DE';
  const redColor = isDark ? '#FF453A' : '#FF3B30';
  const primaryIconHex = isDark ? '#FFFFFF' : '#000000';

  const deviceNameOf = (peerId?: string) => {
    if (!peerId) return t('history:receiveQueue.remoteDevice');
    return deviceNames.get(peerId) ?? peerId.slice(0, 8);
  };

  const describeReceivedContent = (entry: ReceivedContent): string => {
    const parts = entry.content?.parts ?? [];
    const fileParts = parts.filter((p) => p.kind === 'file');
    if (fileParts.length > 1) {
      return t('history:receiveQueue.filesCount', { count: fileParts.length });
    }
    if (fileParts.length === 1) {
      return fileParts[0].name || t('history:kind.file');
    }
    if (parts.some((p) => p.mime?.startsWith('image/'))) {
      return t('history:receiveQueue.imageContent');
    }
    if (parts.some((p) => p.mime === 'text/plain' || p.mime === 'text/html')) {
      return t('history:receiveQueue.textContent');
    }
    return t('history:receiveQueue.clipboardContent');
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
      return {
        label: t('history:transfer.routeRelay'),
        color: blueColor,
        bg: hexToRgba(blueColor, 0.15),
      };
    }
    if (route === 'hybrid') {
      return {
        label: t('history:transfer.routeHybrid'),
        color: purpleColor,
        bg: hexToRgba(purpleColor, 0.16),
      };
    }
    if (route === 'p2p' || route === 'lan_direct') {
      return {
        label: route === 'lan_direct' ? t('history:transfer.routeLanDirect') : t('history:transfer.routeP2P'),
        color: greenColor,
        bg: hexToRgba(greenBright, 0.16),
      };
    }
    return null;
  };

  const activeOrFailedTransfers = useMemo(
    () => transfers.filter((item) => item.phase === 'active' || item.phase === 'failed'),
    [transfers],
  );
  const recentCompletedTransfers = useMemo(
    () => transfers.filter((item) => item.phase === 'done' || item.phase === 'relay_stored'),
    [transfers],
  );

  const visibleTransfers = useMemo(() => {
    if (tab === 'send') return activeOrFailedTransfers.filter((i) => i.direction === 'send');
    if (tab === 'recv') return activeOrFailedTransfers.filter((i) => i.direction === 'receive');
    return activeOrFailedTransfers;
  }, [activeOrFailedTransfers, tab]);

  const visibleReceived = tab === 'send' ? [] : received;
  const totalCount = activeOrFailedTransfers.length + received.length;

  const handleApply = async (entry: ReceivedContent) => {
    if (busyId) return;
    setBusyId(entry.receipt_id);
    try {
      await useEngineStore.getState().applyReceivedToClipboard(entry.receipt_id);
    } catch (err) {
      Alert.alert(
        t('common:action.copy'),
        err instanceof Error ? err.message : t('shell:unavailable'),
      );
    } finally {
      setBusyId(null);
    }
  };

  const handleDismissReceived = async (entry: ReceivedContent) => {
    if (busyId) return;
    setBusyId(entry.receipt_id);
    try {
      await useEngineStore.getState().dismissReceived(entry.receipt_id);
    } catch (err) {
      Alert.alert(
        t('common:action.close'),
        err instanceof Error ? err.message : t('shell:unavailable'),
      );
    } finally {
      setBusyId(null);
    }
  };

  const handleCancelTransfer = async (item: EngineTransferItem) => {
    if (busyId) return;
    setBusyId(item.id);
    try {
      if (item.direction === 'receive') {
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

  const bottomPadding = Math.max(24, insets.bottom + 12);

  return (
    <IosBottomSheet standalone visible={visible} onDismiss={onClose} detents={['large', 'medium']}>
      <RNHostView matchContents={false}>
        <View style={styles.sheetRoot}>
          {/* Header */}
          <View style={styles.header}>
            <View style={styles.headerSide} />
            <Text style={[styles.headerTitle, { color: labelColor }]} numberOfLines={1}>
              {t('history:transfer.centerTitle')}
            </Text>
            <View style={[styles.headerSide, styles.headerSideRight]}>
              <Pressable
                testID="receive-results-close"
                accessibilityRole="button"
                accessibilityLabel={t('common:action.close')}
                onPress={onClose}
              >
                <GlassContainer shape="circle" interactive style={styles.closeBtn}>
                  <X size={18} color={primaryIconHex} strokeWidth={2.4} />
                </GlassContainer>
              </Pressable>
            </View>
          </View>

          <ScrollView
            style={styles.scroll}
            contentContainerStyle={[styles.scrollContent, { paddingBottom: bottomPadding }]}
            showsVerticalScrollIndicator={false}
          >
            {/* Segmented Control */}
            <View style={[styles.segmented, { backgroundColor: fillTertiary }]}>
              {(
                [
                  { key: 'all', label: `${t('history:transfer.tabAll')} (${totalCount})` },
                  { key: 'send', label: t('history:transfer.tabSend') },
                  { key: 'recv', label: t('history:transfer.tabReceive') },
                ] as const
              ).map((seg) => {
                const active = tab === seg.key;
                return (
                  <Pressable
                    key={seg.key}
                    testID={`transfer-tab-${seg.key}`}
                    onPress={() => {
                      void Haptics.selectionAsync().catch(() => {});
                      setTab(seg.key);
                    }}
                    style={[
                      styles.segBtn,
                      active && [styles.segBtnActive, { backgroundColor: cardBg }],
                    ]}
                  >
                    <Text
                      style={[
                        styles.segText,
                        { color: active ? labelColor : secondaryLabel },
                      ]}
                      numberOfLines={1}
                    >
                      {seg.label}
                    </Text>
                  </Pressable>
                );
              })}
            </View>

            {/* Active & Pending Section */}
            <View style={styles.sectionHead}>
              <Text style={[styles.sectionLabel, { color: secondaryLabel }]}>
                {t('history:transfer.sectionActive')}
              </Text>
              <Text style={[styles.sectionHint, { color: secondaryLabel }]}>
                {t('history:transfer.sectionActiveHint')}
              </Text>
            </View>

            {visibleTransfers.length === 0 && visibleReceived.length === 0 ? (
              <View style={[styles.emptyCard, { backgroundColor: cardBg }]}>
                <Text style={[styles.emptyText, { color: secondaryLabel }]}>
                  {tab === 'send'
                    ? t('history:transfer.emptySend')
                    : tab === 'recv'
                      ? t('history:transfer.emptyReceive')
                      : t('history:transfer.emptyAll')}
                </Text>
              </View>
            ) : null}

            {/* Active / Failed Engine Operations */}
            {visibleTransfers.map((item) => {
              const isSend = item.direction === 'send';
              const isFailed = item.phase === 'failed';
              const pct = Math.round(item.progress * 100);
              const accentColor = isFailed
                ? redColor
                : isSend
                  ? blueColor
                  : greenBright;
              const statusTextColor = isFailed ? redColor : isSend ? blueColor : greenColor;
              const peerDevice = item.peerId ? deviceMap.get(item.peerId) : undefined;
              const badge = routeBadge(item.route);
              const bytesText = formatBytesPair(item.bytesTransferred, item.totalBytes);
              const speedText = formatTransferSpeed(item.speedBps);
              const etaText =
                item.etaSeconds != null
                  ? t('history:transfer.etaSeconds', { seconds: item.etaSeconds })
                  : '';
              const rightMetric = isFailed
                ? item.errorMessage || t('history:transfer.failed')
                : [speedText, etaText].filter(Boolean).join(' · ') || `${pct}%`;
              const leftMetric =
                !isSend && item.partCount > 1
                  ? [
                      t('history:transfer.filesProgress', {
                        current: Math.min(item.partIndex + 1, item.partCount),
                        total: item.partCount,
                      }),
                      bytesText,
                    ]
                      .filter(Boolean)
                      .join(' · ')
                  : bytesText || (isSend ? `${item.targets.length} target(s)` : `${pct}%`);
              const isBusy = busyId === item.id;

              const dirLine = isSend
                ? item.targets.length > 1
                  ? `↑ ${t('history:transfer.sendingToCount', { count: item.targets.length })}`
                  : `↑ ${t('history:transfer.sendingTo', { device: deviceNameOf(item.peerId) })}`
                : `↓ ${t('history:transfer.fromDevice', { device: deviceNameOf(item.peerId) })}`;

              return (
                <View key={item.id} style={[styles.transferCard, { backgroundColor: cardBg }]}>
                  <View style={styles.tcTop}>
                    <AvatarProgressRing
                      progress={isFailed ? 1 : item.progress}
                      color={accentColor}
                      trackColor={trackColor}
                      device={peerDevice}
                      fallbackId={item.peerId ?? item.id}
                      fillBg={fillTertiary}
                    />
                    <View style={styles.tcInfo}>
                      <Text style={[styles.tcTitle, { color: labelColor }]} numberOfLines={1}>
                        {describeTransferTitle(item)}
                      </Text>
                      <View style={styles.tcMetaRow}>
                        <Text
                          style={[styles.tcMetaText, { color: secondaryLabel }]}
                          numberOfLines={1}
                        >
                          {dirLine}
                        </Text>
                        {badge ? (
                          <View style={[styles.routeTag, { backgroundColor: badge.bg }]}>
                            <Text style={[styles.routeTagText, { color: badge.color }]}>
                              {badge.label}
                            </Text>
                          </View>
                        ) : null}
                      </View>
                    </View>
                    <Text style={[styles.tcPct, { color: statusTextColor }]}>
                      {isFailed ? t('history:transfer.failed') : `${pct}%`}
                    </Text>
                  </View>

                  <View style={styles.tcProgressBlock}>
                    <View style={[styles.barTrack, { backgroundColor: trackColor }]}>
                      <View
                        style={[
                          styles.barFill,
                          {
                            width: `${Math.max(4, pct)}%`,
                            backgroundColor: accentColor,
                          },
                        ]}
                      />
                    </View>
                    <View style={styles.metricsRow}>
                      <Text
                        style={[styles.metricsText, { color: secondaryLabel }]}
                        numberOfLines={1}
                      >
                        {leftMetric}
                      </Text>
                      <Text
                        style={[styles.metricsText, { color: secondaryLabel }]}
                        numberOfLines={1}
                      >
                        {rightMetric}
                      </Text>
                    </View>
                  </View>

                  {/* Multi-target breakdown for multi-device sends */}
                  {isSend && item.targets.length > 1 ? (
                    <View style={[styles.targetsWrap, { borderTopColor: separatorColor }]}>
                      {item.targets.map((target) => {
                        const tDev = deviceMap.get(target.peerId);
                        const tFeat = tDev?.fingerprint
                          ? catFeaturesOf(tDev.fingerprint)
                          : localAvatarCatFeatures(target.peerId);
                        const tBadge = routeBadge(target.route);
                        let stateLabel = t('history:transfer.targetQueued');
                        let stateColor: ColorValue = secondaryLabel;
                        let stateIcon: 'check' | 'cloud' | null = null;
                        if (target.state === 'sent' && target.receiptStage === 'relay_stored') {
                          stateLabel = t('history:transfer.targetRelayStored');
                          stateColor = blueColor;
                          stateIcon = 'cloud';
                        } else if (target.state === 'sent') {
                          stateLabel = t('history:transfer.targetSent');
                          stateColor = greenColor;
                          stateIcon = 'check';
                        } else if (target.state === 'sending') {
                          stateLabel = t('history:transfer.targetSending', {
                            percent: Math.round(target.progress * 100),
                          });
                          stateColor = blueColor;
                        } else if (target.state === 'failed' || target.state === 'interrupted') {
                          stateLabel = t('history:transfer.targetFailed');
                          stateColor = redColor;
                        }
                        return (
                          <View key={target.peerId} style={styles.targetRow}>
                            <View style={styles.targetLeft}>
                              {tFeat ? <PixelCatSvg features={tFeat} size={18} /> : null}
                              <Text
                                style={[styles.targetName, { color: labelColor }]}
                                numberOfLines={1}
                              >
                                {deviceNameOf(target.peerId)}
                              </Text>
                              {tBadge ? (
                                <View style={[styles.routeTag, { backgroundColor: tBadge.bg }]}>
                                  <Text style={[styles.routeTagText, { color: tBadge.color }]}>
                                    {tBadge.label}
                                  </Text>
                                </View>
                              ) : null}
                            </View>
                            <View style={styles.targetStateWrap}>
                              <Text style={[styles.targetStateText, { color: stateColor }]}>
                                {stateLabel}
                              </Text>
                              {stateIcon === 'check' ? (
                                <Check size={13} strokeWidth={2.6} color={greenColor} />
                              ) : stateIcon === 'cloud' ? (
                                <Cloud size={13} strokeWidth={2.3} color={blueColor} />
                              ) : null}
                            </View>
                          </View>
                        );
                      })}
                    </View>
                  ) : null}

                  <View style={styles.actionsRow}>
                    {isFailed ? (
                      <Pressable
                        onPress={() => dismissTransfer(item.id)}
                        style={[styles.secondaryBtn, { backgroundColor: fillTertiary }]}
                      >
                        <Text style={[styles.secondaryBtnText, { color: labelColor }]}>
                          {t('history:transfer.remove')}
                        </Text>
                      </Pressable>
                    ) : (
                      <>
                        <Pressable
                          onPress={onClose}
                          style={[styles.secondaryBtn, { backgroundColor: fillTertiary }]}
                        >
                          <Text style={[styles.secondaryBtnText, { color: labelColor }]}>
                            {isSend
                              ? t('history:transfer.continueBackground')
                              : t('history:transfer.receiveBackground')}
                          </Text>
                        </Pressable>
                        <Pressable
                          disabled={isBusy}
                          onPress={() => void handleCancelTransfer(item)}
                          style={[
                            styles.dangerBtn,
                            {
                              backgroundColor: hexToRgba(redColor, 0.14),
                              opacity: isBusy ? 0.45 : 1,
                            },
                          ]}
                        >
                          <Text style={[styles.dangerBtnText, { color: redColor }]}>
                            {t('history:transfer.cancel')}
                          </Text>
                        </Pressable>
                      </>
                    )}
                  </View>
                </View>
              );
            })}

            {/* Pending Received Queue Items (awaiting manual copy) */}
            {visibleReceived.map((entry) => {
              const sender = entry.peer_id
                ? deviceNameOf(entry.peer_id)
                : entry.channel_id || t('history:receiveQueue.remoteDevice');
              const senderDevice = entry.peer_id ? deviceMap.get(entry.peer_id) : undefined;
              const isBusy = busyId === entry.receipt_id;
              const sizeStr = entry.content?.total_size
                ? formatFileSize(entry.content.total_size)
                : '';

              return (
                <View key={entry.receipt_id} style={[styles.transferCard, { backgroundColor: cardBg }]}>
                  <View style={styles.tcTop}>
                    <AvatarProgressRing
                      progress={1}
                      color={greenBright}
                      trackColor={trackColor}
                      device={senderDevice}
                      fallbackId={entry.peer_id ?? entry.receipt_id}
                      fillBg={fillTertiary}
                    />
                    <View style={styles.tcInfo}>
                      <Text style={[styles.tcTitle, { color: labelColor }]} numberOfLines={1}>
                        {describeReceivedContent(entry)}
                      </Text>
                      <Text style={[styles.tcMetaText, { color: secondaryLabel }]} numberOfLines={1}>
                        ↓ {t('history:receiveQueue.fromSender', {
                          sender,
                          time: formatRelativeTime(entry.received_at_ms),
                        })}
                        {sizeStr ? ` · ${sizeStr}` : ''}
                      </Text>
                    </View>
                    <Text style={[styles.tcPct, { color: greenColor }]}>
                      {t('history:transfer.completed')}
                    </Text>
                  </View>

                  <View style={styles.actionsRow}>
                    <Pressable
                      testID={`receive-apply-${entry.receipt_id}`}
                      disabled={isBusy}
                      onPress={() => void handleApply(entry)}
                      style={[
                        styles.primaryBtn,
                        { backgroundColor: accentInk, opacity: isBusy ? 0.45 : 1 },
                      ]}
                    >
                      <Text style={[styles.primaryBtnText, { color: onAccentInk }]}>
                        {t('history:receiveQueue.copyToClipboard')}
                      </Text>
                    </Pressable>
                    <Pressable
                      testID={`receive-dismiss-${entry.receipt_id}`}
                      disabled={isBusy}
                      onPress={() => void handleDismissReceived(entry)}
                      style={[
                        styles.secondaryBtn,
                        { backgroundColor: fillTertiary, opacity: isBusy ? 0.45 : 1 },
                      ]}
                    >
                      <Text style={[styles.secondaryBtnText, { color: labelColor }]}>
                        {t('history:receiveQueue.dismiss')}
                      </Text>
                    </Pressable>
                  </View>
                </View>
              );
            })}

            {/* Receive Preferences */}
            <View style={[styles.sectionHead, { marginTop: 4 }]}>
              <Text style={[styles.sectionLabel, { color: secondaryLabel }]}>
                {t('history:transfer.sectionPrefs')}
              </Text>
            </View>
            <View style={[styles.toggleRow, { backgroundColor: cardBg }]}>
              <View style={styles.toggleLeft}>
                <View style={[styles.toggleIconBox, { backgroundColor: greenBright }]}>
                  <ArrowDownToLine size={15} color="#FFFFFF" strokeWidth={2.4} />
                </View>
                <Text style={[styles.toggleLabel, { color: labelColor }]} numberOfLines={1}>
                  {t('history:transfer.autoApplyLabel')}
                </Text>
              </View>
              <Switch
                value={autoApplyReceived}
                onValueChange={(enabled) => {
                  void useEngineStore
                    .getState()
                    .setAutoApplyReceived(enabled)
                    .catch((error) => {
                      Alert.alert(
                        t('settingsStorage:setFailed'),
                        error instanceof Error ? error.message : undefined,
                      );
                    });
                }}
              />
            </View>

            {/* Recently Completed */}
            {recentCompletedTransfers.length > 0 ? (
              <>
                <View style={[styles.sectionHead, { marginTop: 4 }]}>
                  <Text style={[styles.sectionLabel, { color: secondaryLabel }]}>
                    {t('history:transfer.sectionRecent')}
                  </Text>
                </View>
                {recentCompletedTransfers.slice(0, 5).map((item) => {
                  const isSend = item.direction === 'send';
                  const peer = deviceNameOf(item.peerId);
                  const badge = routeBadge(item.route);
                  const sizeStr = item.totalBytes > 0 ? formatFileSize(item.totalBytes) : '';
                  return (
                    <View
                      key={item.id}
                      style={[styles.recentCard, { backgroundColor: cardBg }]}
                    >
                      <View style={styles.recentTop}>
                        <Text style={[styles.recentTitle, { color: labelColor }]} numberOfLines={1}>
                          {isSend ? '↑' : '↓'} {describeTransferTitle(item)} · {peer}
                        </Text>
                        <Text
                          style={[
                            styles.recentStatus,
                            { color: item.phase === 'relay_stored' ? blueColor : greenColor },
                          ]}
                        >
                          {item.phase === 'relay_stored'
                            ? t('history:transfer.targetRelayStored')
                            : t('history:transfer.completed')}
                        </Text>
                      </View>
                      <Text style={[styles.recentMeta, { color: secondaryLabel }]} numberOfLines={1}>
                        {[
                          formatRelativeTime(item.updatedAtMs),
                          sizeStr,
                          badge?.label,
                        ]
                          .filter(Boolean)
                          .join(' · ')}
                      </Text>
                    </View>
                  );
                })}
              </>
            ) : null}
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
    paddingHorizontal: 16,
    paddingTop: 18,
    paddingBottom: 12,
    gap: 8,
  },
  headerSide: {
    width: 44,
    alignItems: 'flex-start',
    justifyContent: 'center',
  },
  headerSideRight: {
    alignItems: 'flex-end',
  },
  headerTitle: {
    flex: 1,
    textAlign: 'center',
    fontSize: 17,
    fontWeight: '600',
  },
  closeBtn: {
    width: 40,
    height: 40,
    alignItems: 'center',
    justifyContent: 'center',
  },
  scroll: {
    flex: 1,
  },
  scrollContent: {
    paddingHorizontal: 16,
    paddingTop: 4,
    gap: 14,
  },
  segmented: {
    flexDirection: 'row',
    borderRadius: 10,
    padding: 2.5,
    gap: 2,
  },
  segBtn: {
    flex: 1,
    paddingVertical: 7,
    borderRadius: 8,
    alignItems: 'center',
    justifyContent: 'center',
  },
  segBtnActive: {
    shadowColor: '#000',
    shadowOffset: { width: 0, height: 1 },
    shadowOpacity: 0.1,
    shadowRadius: 4,
  },
  segText: {
    fontSize: 13,
    fontWeight: '600',
  },
  sectionHead: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 4,
    marginBottom: -4,
  },
  sectionLabel: {
    fontSize: 12.5,
    fontWeight: '600',
  },
  sectionHint: {
    fontSize: 12,
    fontWeight: '500',
  },
  emptyCard: {
    borderRadius: 18,
    borderCurve: 'continuous',
    padding: 18,
    alignItems: 'center',
  },
  emptyText: {
    fontSize: 14,
  },
  transferCard: {
    borderRadius: 18,
    borderCurve: 'continuous',
    padding: 14,
    gap: 11,
  },
  tcTop: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 11,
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
  ringInner: {
    width: 36,
    height: 36,
    borderRadius: 18,
    alignItems: 'center',
    justifyContent: 'center',
  },
  tcInfo: {
    flex: 1,
    minWidth: 0,
    gap: 2,
  },
  tcTitle: {
    fontSize: 15,
    fontWeight: '600',
    lineHeight: 20,
  },
  tcMetaRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    flexWrap: 'wrap',
  },
  tcMetaText: {
    fontSize: 12.5,
    lineHeight: 17,
    flexShrink: 1,
  },
  routeTag: {
    paddingHorizontal: 6,
    paddingVertical: 1.5,
    borderRadius: 6,
  },
  routeTagText: {
    fontSize: 10.5,
    fontWeight: '700',
  },
  tcPct: {
    fontSize: 14,
    fontWeight: '700',
    fontVariant: ['tabular-nums'],
    flexShrink: 0,
  },
  tcProgressBlock: {
    gap: 6,
  },
  barTrack: {
    height: 5,
    borderRadius: 99,
    overflow: 'hidden',
  },
  barFill: {
    height: '100%',
    borderRadius: 99,
  },
  metricsRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 8,
  },
  metricsText: {
    fontSize: 12,
    fontVariant: ['tabular-nums'],
    flexShrink: 1,
  },
  targetsWrap: {
    paddingTop: 8,
    borderTopWidth: StyleSheet.hairlineWidth,
    gap: 7,
  },
  targetRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 8,
  },
  targetLeft: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 7,
    flex: 1,
    minWidth: 0,
  },
  targetName: {
    fontSize: 12.5,
    fontWeight: '600',
    flexShrink: 1,
  },
  targetStateWrap: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
  },
  targetStateText: {
    fontSize: 12.5,
    fontWeight: '600',
    fontVariant: ['tabular-nums'],
  },
  actionsRow: {
    flexDirection: 'row',
    gap: 8,
  },
  primaryBtn: {
    flex: 1,
    height: 36,
    borderRadius: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  primaryBtnText: {
    fontSize: 13.5,
    fontWeight: '600',
  },
  secondaryBtn: {
    flex: 1,
    height: 36,
    borderRadius: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  secondaryBtnText: {
    fontSize: 13.5,
    fontWeight: '600',
  },
  dangerBtn: {
    height: 36,
    paddingHorizontal: 16,
    borderRadius: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  dangerBtnText: {
    fontSize: 13.5,
    fontWeight: '600',
  },
  toggleRow: {
    borderRadius: 16,
    borderCurve: 'continuous',
    paddingHorizontal: 14,
    paddingVertical: 11,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 10,
  },
  toggleLeft: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    flex: 1,
    minWidth: 0,
  },
  toggleIconBox: {
    width: 28,
    height: 28,
    borderRadius: 7,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  toggleLabel: {
    fontSize: 14.5,
    fontWeight: '500',
    flexShrink: 1,
  },
  recentCard: {
    borderRadius: 16,
    borderCurve: 'continuous',
    paddingHorizontal: 14,
    paddingVertical: 12,
    gap: 4,
  },
  recentTop: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 8,
  },
  recentTitle: {
    fontSize: 13.5,
    fontWeight: '600',
    flex: 1,
    minWidth: 0,
  },
  recentStatus: {
    fontSize: 12,
    fontWeight: '600',
  },
  recentMeta: {
    fontSize: 12,
  },
});
