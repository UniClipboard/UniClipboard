import { useCallback, useEffect, useRef, useState } from 'react';
import {
  ActivityIndicator,
  Alert,
  Image as RNImage,
  KeyboardAvoidingView,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  useWindowDimensions,
  View,
  type ColorValue,
} from 'react-native';
import * as Haptics from 'expo-haptics';
import {
  Check,
  FileText,
  Folder,
  Image as ImageIcon,
  RefreshCw,
  X,
} from 'lucide-react-native';
import { RNHostView } from '@expo/ui/swift-ui';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { useTranslation } from 'react-i18next';

import { DETAIL_TOOLBAR_HEIGHT } from '@/components/ios/ClipboardDetailPage';
import { GlassContainer, IosBottomSheet } from '@/components/ui';
import { parseEngineError, unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import type { EngineDevice } from '@/engine/types';
import { useHistoryImagePreview } from '@/hooks/useHistoryImagePreview';
import { useTheme } from '@/hooks/useTheme';
import { showUnavailable } from '@/shell/notice';
import { iosAccent, iosColors, iosKindTints, iosSystemHex } from '@/theme/iosDesignTokens';
import type { ClipboardItem } from '@/types/clipboard';
import { formatFileSize } from '@/utils';
import { SendDeviceAvatar } from './SendDeviceAvatar';
import { recordSendDeviceUsage } from './sendDeviceUsage';
import { useSendSheetStore } from './sendSheetStore';
import type { SendSession } from './sendSession';
import { useHistorySend } from './useHistorySend';
import {
  isDeviceConnected,
  isDeviceRelayReady,
  useSendDevices,
} from './useSendDevices';

const SHEET_BACKGROUND = iosColors?.systemGroupedBackground ?? '#F2F2F7';

/**
 * Native iOS Send sheet — Proposal A (Tap-to-Send Pixel-Cat Tile Grid).
 *
 * Typography, button dimensions, glass chrome, and surface colors align strictly
 * with `ClipboardDetailPage.tsx`:
 * - Header: 44pt Liquid Glass controls + 17pt semibold centered title
 * - Typography scale: 17pt title/CTA · 15pt card titles & inline pills · 13pt metadata/hints
 * - Primary CTA: 52pt (`DETAIL_TOOLBAR_HEIGHT`) full capsule, 17pt semibold
 * - Surfaces: transparent root over `IosBottomSheet(systemGroupedBackground)` +
 *   native `PlatformColor('secondarySystemGroupedBackground')` cards (zero bottom seam)
 */
export function SendSheet({
  visible,
  onClose,
  onDidDismiss,
  targetItem,
  initialDraftText,
  sendSession,
}: {
  visible: boolean;
  onClose: () => void;
  onDidDismiss: () => void;
  targetItem?: ClipboardItem | null;
  initialDraftText?: string | null;
  sendSession?: SendSession;
}) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const isDark = theme.isDark;
  const { width: windowWidth } = useWindowDimensions();
  const insets = useSafeAreaInsets();
  const mode = useEngineStore((s) => s.mode);
  const [draftText, setDraftText] = useState('');
  const [composeSubmitting, setComposeSubmitting] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [gridContainerWidth, setGridContainerWidth] = useState(0);
  const [pendingCancelId, setPendingCancelId] = useState<string | null>(null);

  const {
    trustedDevices,
    availableDevices,
    selectedDeviceIds,
    multiSelect,
    toggleDeviceSelection,
    enterMultiSelect,
    toggleMultiSelect,
  } = useSendDevices(visible);
  const historySend = useHistorySend(visible, sendSession, targetItem?.profileHash);
  const imagePreview = useHistoryImagePreview(targetItem ?? null, visible);
  const lastLiveActivitySig = useRef<string | null>(null);

  // Native PlatformColor surfaces so iOS elevated Dark Mode (#1C1C1E sheet + #2C2C2E cards)
  // and Light Mode (#F2F2F7 sheet + #FFFFFF cards) match system chrome with zero bottom seam.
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
  const tertiaryLabel: ColorValue =
    iosColors?.tertiaryLabel ??
    (isDark ? 'rgba(235, 235, 245, 0.36)' : 'rgba(60, 60, 67, 0.38)');
  const separatorColor: ColorValue =
    iosColors?.separator ??
    (isDark ? 'rgba(84, 84, 88, 0.56)' : 'rgba(60, 60, 67, 0.16)');
  const primaryIconHex = isDark ? '#FFFFFF' : '#000000';
  const secondaryIconHex = isDark ? 'rgba(235, 235, 245, 0.62)' : 'rgba(60, 60, 67, 0.60)';
  const accentInk = isDark ? iosAccent.dark : iosAccent.light;
  const onAccentInk = isDark ? iosAccent.light : '#FFFFFF';
  const blueColor = isDark ? '#0A84FF' : '#007AFF';
  const greenColor = isDark ? '#30D158' : '#248A3D';
  const greenBright = isDark ? '#30D158' : '#34C759';
  const redColor = isDark ? '#FF453A' : '#FF3B30';
  const fillQuaternary: ColorValue =
    iosColors?.tertiarySystemFill ??
    (isDark ? 'rgba(118, 118, 128, 0.24)' : 'rgba(116, 116, 128, 0.08)');
  const trackColor = isDark ? 'rgba(235, 235, 245, 0.14)' : 'rgba(120, 120, 128, 0.14)';

  useEffect(() => {
    if (visible) {
      setDraftText(initialDraftText ?? '');
      setComposeSubmitting(false);
      lastLiveActivitySig.current = null;
    } else {
      setComposeSubmitting(false);
      lastLiveActivitySig.current = null;
    }
  }, [visible, initialDraftText, targetItem?.profileHash]);

  const buildContentSummary = useCallback(() => {
    const contentKind = targetItem ? targetItem.type.toLowerCase() : 'text';
    const contentTitle =
      targetItem?.dataName ||
      targetItem?.text?.trim().slice(0, 48) ||
      draftText.trim().slice(0, 48) ||
      t('share:send.title');
    return { contentKind, contentTitle };
  }, [targetItem, draftText, t]);

  useEffect(() => {
    if (!visible || sendSession?.closed || mode !== 'live') return;
    const tracked = trustedDevices
      .map((device) => ({
        device,
        phase: historySend.phaseFor(device.id),
        progress: historySend.progressFor(device.id),
        route: historySend.routeFor(device.id),
      }))
      .filter((entry) => entry.phase !== 'idle');

    if (tracked.length === 0) return;

    const active = tracked.filter(
      (e) =>
        e.phase === 'preparing' ||
        e.phase === 'queued' ||
        e.phase === 'sending' ||
        e.phase === 'confirming',
    );
    const succeeded = tracked.filter((e) => e.phase === 'success' || e.phase === 'relay_stored');
    const failed = tracked.filter((e) => e.phase === 'failed' || e.phase === 'unconfirmed');

    let overallPhase: string;
    if (active.length > 0) {
      overallPhase = active.every((e) => e.phase === 'confirming') ? 'confirming' : 'sending';
    } else if (failed.length > 0) {
      overallPhase = 'failed';
    } else if (succeeded.every((e) => e.phase === 'relay_stored')) {
      overallPhase = 'relay_stored';
    } else {
      overallPhase = 'success';
    }

    const avgProgress =
      active.length > 0
        ? tracked.reduce((sum, e) => sum + e.progress, 0) / tracked.length
        : 1;
    const roundedPercent = Math.round(avgProgress * 100);

    const firstDevice = tracked[0].device;
    const firstName = firstDevice.name || firstDevice.reported_name || firstDevice.id.slice(0, 8);
    const targetSummary =
      tracked.length === 1
        ? `${t('home:detail.sendTo')} ${firstName}`
        : t('share:send.sendToCount', { count: tracked.length });

    const routes = new Set(
      tracked
        .map(
          (e) =>
            e.route ??
            (isDeviceConnected(e.device)
              ? 'p2p'
              : isDeviceRelayReady(e.device)
                ? 'relay'
                : ''),
        )
        .filter(Boolean),
    );
    const route = routes.size === 1 ? Array.from(routes)[0] : routes.size > 1 ? 'hybrid' : '';

    const { contentKind, contentTitle } = buildContentSummary();
    const sig = `${overallPhase}|${roundedPercent}|${targetSummary}|${succeeded.length}|${failed.length}|${route}`;
    if (lastLiveActivitySig.current === sig) return;
    lastLiveActivitySig.current = sig;

    void unicEngineNative.updateSendLiveActivity({
      contentTitle,
      contentKind,
      phase: overallPhase,
      progress: avgProgress,
      targetSummary,
      targetCount: tracked.length,
      succeededCount: succeeded.length,
      failedCount: failed.length,
      route,
    });
  }, [visible, mode, sendSession, trustedDevices, historySend, buildContentSummary, t]);

  const errorMessage = (error: unknown) =>
    t(`errors:engine.${parseEngineError(error).code}`, {
      defaultValue: t('errors:engine.internal'),
    });

  const handleRefreshDevices = useCallback(async () => {
    if (refreshing || mode !== 'live') return;
    setRefreshing(true);
    try {
      await useEngineStore.getState().refreshDevicesAndCandidates();
    } catch {
      // Keep last known device snapshot on refresh failure.
    } finally {
      setRefreshing(false);
    }
  }, [refreshing, mode]);

  const pageTitle = multiSelect
    ? t('share:send.selectedCount', { count: selectedDeviceIds.length })
    : targetItem
      ? t('home:detail.sendTo')
      : t('share:send.title');

  const isSending = historySend.busy || composeSubmitting;

  const stopLiveActivity = () => {
    const phase = lastLiveActivitySig.current?.split('|', 1)[0];
    if (phase === 'sending' || phase === 'confirming') {
      lastLiveActivitySig.current = null;
      void unicEngineNative.endSendLiveActivity();
    }
  };

  const dismiss = () => {
    stopLiveActivity();
    onClose();
  };

  const startLiveActivityImmediately = (deviceIds: string[]) => {
    const targets = deviceIds
      .map((id) => trustedDevices.find((d) => d.id === id))
      .filter((d): d is EngineDevice => Boolean(d));
    if (targets.length === 0) return;

    const first = targets[0];
    const firstName = first.name || first.reported_name || first.id.slice(0, 8);
    const targetSummary =
      targets.length === 1
        ? `${t('home:detail.sendTo')} ${firstName}`
        : t('share:send.sendToCount', { count: targets.length });

    const routes = new Set(
      targets
        .map((d) => (isDeviceConnected(d) ? 'p2p' : isDeviceRelayReady(d) ? 'relay' : ''))
        .filter(Boolean),
    );
    const route = routes.size === 1 ? Array.from(routes)[0] : routes.size > 1 ? 'hybrid' : '';
    const { contentKind, contentTitle } = buildContentSummary();

    lastLiveActivitySig.current = `sending|8|${targetSummary}|0|0|${route}`;
    void unicEngineNative.updateSendLiveActivity({
      contentTitle,
      contentKind,
      phase: 'sending',
      progress: 0.08,
      targetSummary,
      targetCount: targets.length,
      succeededCount: 0,
      failedCount: 0,
      route,
    });
  };

  const commitTextToDevices = async (targetIds: string[]) => {
    const trimmed = draftText.trim();
    if (!trimmed) {
      Alert.alert(t('share:send.title'), t('share:compose.textHint'));
      return;
    }
    if (!sendSession || sendSession.closed || composeSubmitting) return;
    setComposeSubmitting(true);
    const effectiveIds = targetIds.length > 0 ? targetIds : availableDevices.map((d) => d.id);
    if (effectiveIds.length > 0) {
      startLiveActivityImmediately(effectiveIds);
    }
    try {
      const res = await sendSession.run((id) =>
        useEngineStore.getState().commitText(trimmed, targetIds.length > 0 ? targetIds : undefined, id),
      );
      if (!res || sendSession.closed) return;
      setDraftText('');
      if (res.operation_id) {
        recordSendDeviceUsage(targetIds);
        historySend.trackOperation(res.operation_id, effectiveIds);
      } else {
        dismiss();
      }
    } catch (err) {
      if (!sendSession.closed) Alert.alert(t('home:detail.sendTo'), errorMessage(err));
    } finally {
      if (!sendSession.closed) setComposeSubmitting(false);
    }
  };

  const handleDirectSend = (deviceIds: string[]) => {
    if (!sendSession || sendSession.closed || deviceIds.length === 0) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    startLiveActivityImmediately(deviceIds);
    if (targetItem) {
      void historySend.send(deviceIds);
    } else {
      void commitTextToDevices(deviceIds);
    }
  };

  const handleTilePress = (device: EngineDevice) => {
    if (multiSelect) {
      void Haptics.selectionAsync().catch(() => {});
      toggleDeviceSelection(device.id);
      return;
    }
    if (historySend.isDeviceBusy(device.id)) {
      if (pendingCancelId === device.id) {
        void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium).catch(() => {});
        setPendingCancelId(null);
        void historySend.cancelDevice(device.id);
      } else {
        void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
        setPendingCancelId(device.id);
      }
      return;
    }
    if (pendingCancelId !== null) setPendingCancelId(null);
    handleDirectSend([device.id]);
  };

  useEffect(() => {
    if (!visible) {
      setPendingCancelId(null);
    }
  }, [visible]);

  useEffect(() => {
    if (!pendingCancelId) return;
    if (multiSelect || !historySend.isDeviceBusy(pendingCancelId)) {
      setPendingCancelId(null);
      return;
    }
    const timer = setTimeout(() => setPendingCancelId(null), 3500);
    return () => clearTimeout(timer);
  }, [pendingCancelId, multiSelect, historySend]);

  const handleTileLongPress = (device: EngineDevice) => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium).catch(() => {});
    enterMultiSelect(device.id);
  };

  const handleReadClipboard = async () => {
    if (!sendSession || sendSession.closed || isSending) return;
    setComposeSubmitting(true);
    try {
      const res = await sendSession.run((id) =>
        useEngineStore.getState().readSystemClipboardAndCommit(true, undefined, id),
      );
      if (!res || sendSession.closed) return;
      if (res.skipped) {
        Alert.alert(t('share:compose.clipboard'), t('share:compose.emptyClipboard'));
      } else if (res.operation_id) {
        const targets = availableDevices.length > 0 ? availableDevices : trustedDevices;
        const ids = targets.map((d) => d.id);
        startLiveActivityImmediately(ids);
        historySend.trackOperation(res.operation_id, ids);
      } else {
        dismiss();
      }
    } catch (err) {
      if (!sendSession.closed) Alert.alert(t('share:compose.readClipboard'), errorMessage(err));
    } finally {
      if (!sendSession.closed) setComposeSubmitting(false);
    }
  };

  const handlePickFile = async () => {
    if (!sendSession || sendSession.closed || isSending) return;
    setComposeSubmitting(true);
    const targetIds = selectedDeviceIds.length > 0 ? selectedDeviceIds : undefined;
    try {
      const res = await sendSession.run((id) => useEngineStore.getState().pickAndCommitFile(targetIds, id));
      if (!res || sendSession.closed) return;
      if (!res.cancelled) {
        if (res.submission?.operation_id) {
          if (targetIds) recordSendDeviceUsage(targetIds);
          const trackIds =
            targetIds && targetIds.length > 0
              ? targetIds
              : availableDevices.map((d) => d.id);
          startLiveActivityImmediately(trackIds);
          historySend.trackOperation(res.submission.operation_id, trackIds);
        } else {
          if (res.selectDeviceFor) useSendSheetStore.getState().open({ item: res.selectDeviceFor });
          dismiss();
        }
      }
    } catch (err) {
      if (!sendSession.closed) Alert.alert(t('share:compose.sendFile'), errorMessage(err));
    } finally {
      if (!sendSession.closed) setComposeSubmitting(false);
    }
  };

  const allSelectedSucceeded =
    selectedDeviceIds.length > 0 &&
    selectedDeviceIds.every((id) => {
      const p = historySend.phaseFor(id);
      return p === 'success' || p === 'relay_stored';
    });

  const canSubmitMulti = targetItem
    ? selectedDeviceIds.length > 0
    : Boolean(draftText.trim());
  const footerDone = multiSelect && allSelectedSucceeded && !isSending;

  const effectiveGridWidth = gridContainerWidth > 0 ? gridContainerWidth : windowWidth - 32;
  const tileGap = 12;
  const tileWidth = Math.floor((effectiveGridWidth - tileGap) / 2);
  const bottomPadding = Math.max(insets.bottom, 16);

  return (
    <IosBottomSheet
      standalone
      visible={visible}
      onDismiss={dismiss}
      onDidDismiss={() => {
        stopLiveActivity();
        onDidDismiss();
      }}
      detents={['large']}
      backgroundColor={SHEET_BACKGROUND}
    >
      <RNHostView>
        <KeyboardAvoidingView
          behavior="padding"
          style={[styles.sheetRoot, { maxWidth: windowWidth }]}
        >
          {/* Header matched to ClipboardDetailPage: 44pt Liquid Glass controls + 17pt semibold centered title */}
          <View style={styles.header}>
            <View style={styles.headerSideLeft}>
              {mode === 'live' && trustedDevices.length > 0 ? (
                multiSelect ? (
                  <Pressable
                    testID="send-toggle-multiselect"
                    onPress={() => {
                      void Haptics.selectionAsync().catch(() => {});
                      toggleMultiSelect();
                    }}
                    style={({ pressed }) => [
                      styles.solidHeaderPill,
                      {
                        backgroundColor: accentInk,
                        opacity: pressed ? 0.82 : 1,
                      },
                    ]}
                  >
                    <Text style={[styles.headerPillText, { color: onAccentInk }]}>
                      {t('share:send.done')}
                    </Text>
                  </Pressable>
                ) : (
                  <Pressable
                    testID="send-toggle-multiselect"
                    onPress={() => {
                      void Haptics.selectionAsync().catch(() => {});
                      toggleMultiSelect();
                    }}
                  >
                    <GlassContainer shape="capsule" interactive style={styles.glassHeaderPill}>
                      <Text style={[styles.headerPillText, { color: labelColor }]}>
                        {t('share:send.multiSelect')}
                      </Text>
                    </GlassContainer>
                  </Pressable>
                )
              ) : null}
            </View>

            <Text
              style={[styles.headerTitle, { color: labelColor }]}
              numberOfLines={1}
              accessibilityRole="header"
            >
              {pageTitle}
            </Text>

            <View style={styles.headerSideRight}>
              <Pressable
                testID="send-close"
                accessibilityRole="button"
                accessibilityLabel={t('common:action.close')}
                onPress={dismiss}
              >
                <GlassContainer shape="circle" interactive style={styles.circleButton}>
                  <X size={20} color={primaryIconHex} strokeWidth={2.2} />
                </GlassContainer>
              </Pressable>
            </View>
          </View>

          {mode !== 'live' ? (
            <View style={[styles.body, { paddingBottom: bottomPadding }]}>
              <Text style={{ color: secondaryLabel, fontSize: 15 }}>{t('shell:unavailable')}</Text>
              {(['demoMac', 'demoPhone'] as const).map((device) => (
                <Pressable
                  key={device}
                  testID={`send-${device}`}
                  onPress={showUnavailable}
                  style={[styles.previewCard, { backgroundColor: cardBg }]}
                >
                  <View style={{ flex: 1 }}>
                    <Text style={[styles.previewTitle, { color: labelColor }]}>
                      {t(`settingsSync:pairing.${device}`)}
                    </Text>
                    <Text style={[styles.previewMeta, { color: secondaryLabel }]}>
                      {t('shell:disconnected')}
                    </Text>
                  </View>
                </Pressable>
              ))}
              <View style={{ marginTop: 'auto' }}>
                <Pressable
                  onPress={dismiss}
                  style={[styles.capsuleCta, { backgroundColor: accentInk }]}
                >
                  <Text style={[styles.capsuleCtaText, { color: onAccentInk }]}>
                    {t('common:action.close')}
                  </Text>
                </Pressable>
              </View>
            </View>
          ) : (
            <>
              <ScrollView
                style={styles.scroll}
                contentContainerStyle={styles.scrollContent}
                keyboardShouldPersistTaps="handled"
                showsVerticalScrollIndicator={false}
              >
                {/* Compact Content Preview Card or Unified Compose Card */}
                {targetItem ? (
                  <IosItemPreviewCard
                    item={targetItem}
                    imageUri={imagePreview.uri}
                    cardBg={cardBg}
                    labelColor={labelColor}
                    secondaryLabel={secondaryLabel}
                  />
                ) : (
                  <View style={[styles.composeCard, { backgroundColor: cardBg }]}>
                    <TextInput
                      testID="send-compose-input"
                      value={draftText}
                      onChangeText={setDraftText}
                      placeholder={t('share:compose.textHint')}
                      placeholderTextColor={tertiaryLabel}
                      multiline
                      style={[styles.composeInput, { color: labelColor }]}
                    />
                    <View style={[styles.composeDivider, { backgroundColor: separatorColor }]} />
                    <View style={styles.composeActionRow}>
                      <Pressable
                        testID="send-read-clipboard"
                        disabled={isSending}
                        onPress={() => void handleReadClipboard()}
                        style={({ pressed }) => [
                          styles.composeActionBtn,
                          { opacity: pressed ? 0.55 : isSending ? 0.4 : 1 },
                        ]}
                      >
                        <Text style={[styles.composeActionText, { color: blueColor }]}>
                          {t('share:compose.readClipboard')}
                        </Text>
                      </Pressable>
                      <View
                        style={[styles.composeVerticalSep, { backgroundColor: separatorColor }]}
                      />
                      <Pressable
                        testID="send-pick-file"
                        disabled={isSending}
                        onPress={() => void handlePickFile()}
                        style={({ pressed }) => [
                          styles.composeActionBtn,
                          { opacity: pressed ? 0.55 : isSending ? 0.4 : 1 },
                        ]}
                      >
                        <Text style={[styles.composeActionText, { color: blueColor }]}>
                          {t('share:compose.chooseFile')}
                        </Text>
                      </Pressable>
                    </View>
                  </View>
                )}

                {/* Section Header + Inline Hint (13pt aligned with ClipboardDetailPage) */}
                <View style={styles.sectionHead}>
                  <View style={styles.sectionHeadLeft}>
                    <Text style={[styles.sectionLabel, { color: secondaryLabel }]}>
                      {trustedDevices.length > 0
                        ? `${t('share:send.devices')} (${t('share:send.availableSummary', {
                            available: availableDevices.length,
                            total: trustedDevices.length,
                          })})`
                        : t('share:send.devices')}
                    </Text>
                    <Pressable
                      accessibilityLabel={t('common:action.refresh')}
                      disabled={refreshing || isSending}
                      onPress={() => void handleRefreshDevices()}
                      hitSlop={10}
                      style={{ opacity: refreshing || isSending ? 0.35 : 0.78 }}
                    >
                      <RefreshCw size={15} color={secondaryIconHex} strokeWidth={2.1} />
                    </Pressable>
                  </View>
                  {trustedDevices.length > 0 ? (
                    <Text style={[styles.sectionHint, { color: tertiaryLabel }]}>
                      {multiSelect
                        ? t('share:send.selectHint')
                        : t('share:send.tapToSendHint')}
                    </Text>
                  ) : null}
                </View>

                {/* 2-Column Pixel Cat Tile Matrix */}
                {refreshing && trustedDevices.length === 0 ? (
                  <View style={styles.emptyBox}>
                    <ActivityIndicator />
                  </View>
                ) : trustedDevices.length === 0 ? (
                  <View style={[styles.emptyCard, { backgroundColor: cardBg }]}>
                    <Text style={{ color: secondaryLabel, fontSize: 15 }}>
                      {t('share:send.noDevices')}
                    </Text>
                  </View>
                ) : (
                  <View
                    style={[styles.tileGrid, { gap: tileGap }]}
                    onLayout={(e) => {
                      const nextW = Math.floor(e.nativeEvent.layout.width);
                      if (nextW > 0 && nextW !== gridContainerWidth) {
                        setGridContainerWidth(nextW);
                      }
                    }}
                  >
                    {trustedDevices.map((dev) => {
                      const selected = selectedDeviceIds.includes(dev.id);
                      const connected = isDeviceConnected(dev);
                      const relayReady = isDeviceRelayReady(dev);
                      const offline = !connected && !relayReady;
                      const phase = historySend.phaseFor(dev.id);
                      const progress = historySend.progressFor(dev.id);
                      const pendingCancel = pendingCancelId === dev.id && historySend.isDeviceBusy(dev.id);
                      const displayName = dev.name || dev.reported_name || dev.id.slice(0, 8);

                      let statusText = t(
                        connected
                          ? 'share:compose.connected'
                          : relayReady
                            ? 'share:compose.relayReady'
                            : 'share:compose.offline',
                      );
                      if (pendingCancel) {
                        statusText = t('share:send.tapAgainToCancel');
                      } else if (phase === 'sending') {
                        statusText = t('share:send.sendingPercent', {
                          percent: Math.round(progress * 100),
                        });
                      } else if (phase === 'failed') {
                        statusText = t('share:send.failedRetry');
                      } else if (phase !== 'idle') {
                        statusText = t(`share:send.targetState.${phase}`);
                      }

                      const routeDotColor = connected
                        ? greenBright
                        : relayReady
                          ? blueColor
                          : tertiaryLabel;

                      let borderColor: ColorValue = 'transparent';
                      if (pendingCancel) borderColor = redColor;
                      else if (multiSelect && selected) borderColor = accentInk;
                      else if (phase === 'success') borderColor = 'rgba(52, 199, 89, 0.45)';
                      else if (phase === 'relay_stored') borderColor = 'rgba(0, 122, 255, 0.42)';
                      else if (phase === 'failed' || phase === 'remote_discarded') {
                        borderColor = 'rgba(255, 59, 48, 0.55)';
                      }

                      let statusColor: ColorValue = secondaryLabel;
                      if (pendingCancel) {
                        statusColor = redColor;
                      } else if (
                        phase === 'sending' ||
                        phase === 'confirming' ||
                        phase === 'preparing' ||
                        phase === 'queued' ||
                        phase === 'relay_stored'
                      ) {
                        statusColor = blueColor;
                      } else if (phase === 'success') {
                        statusColor = greenColor;
                      } else if (phase === 'failed' || phase === 'remote_discarded') {
                        statusColor = redColor;
                      }

                      return (
                        <Pressable
                          key={dev.id}
                          testID={`send-device-tile-${dev.id}`}
                          accessibilityRole={multiSelect ? 'checkbox' : 'button'}
                          accessibilityState={multiSelect ? { checked: selected } : undefined}
                          accessibilityLabel={`${displayName}, ${statusText}`}
                          onPress={() => handleTilePress(dev)}
                          onLongPress={() => handleTileLongPress(dev)}
                          delayLongPress={380}
                          style={({ pressed }) => [
                            styles.tile,
                            {
                              width: tileWidth,
                              backgroundColor: cardBg,
                              borderColor,
                              opacity: offline && phase === 'idle' ? 0.56 : 1,
                              transform: [{ scale: pressed ? 0.96 : 1 }],
                            },
                          ]}
                        >
                          <View style={[styles.routeDot, { backgroundColor: routeDotColor }]} />
                          {multiSelect ? (
                            <View
                              style={[
                                styles.checkCircle,
                                {
                                  borderColor: selected ? accentInk : tertiaryLabel,
                                  backgroundColor: selected ? accentInk : 'transparent',
                                },
                              ]}
                            >
                              {selected ? (
                                <Check size={13} color={onAccentInk} strokeWidth={3} />
                              ) : null}
                            </View>
                          ) : null}

                          <SendDeviceAvatar
                            device={dev}
                            phase={phase}
                            progress={progress}
                            pendingCancel={pendingCancel}
                            ringSize={68}
                            strokeWidth={2.5}
                            innerBackgroundColor={fillQuaternary}
                            trackColor={trackColor}
                            activeRingColor={blueColor}
                            successRingColor={greenBright}
                            relayRingColor={blueColor}
                            failedRingColor={redColor}
                            badgeBorderColor={cardBg}
                            badgeIdleBg={cardBg}
                            badgeIdleFg={secondaryIconHex}
                          />

                          <Text style={[styles.tileName, { color: labelColor }]} numberOfLines={1}>
                            {displayName}
                          </Text>
                          <Text
                            style={[styles.tileStatus, { color: statusColor }]}
                            numberOfLines={1}
                          >
                            {statusText}
                          </Text>
                        </Pressable>
                      );
                    })}
                  </View>
                )}
              </ScrollView>

              {/* Bottom-Anchored Action Area (matches Detail page 52pt CTA & 15/13pt card scale) */}
              <View style={[styles.footerArea, { paddingBottom: bottomPadding }]}>
                {!multiSelect && trustedDevices.length > 0 ? (
                  <View style={[styles.broadcastRow, { backgroundColor: cardBg }]}>
                    <View style={{ flex: 1, minWidth: 0, gap: 2 }}>
                      <Text
                        style={[styles.broadcastTitle, { color: labelColor }]}
                        numberOfLines={1}
                      >
                        {t('share:send.allAvailableTitle', { count: availableDevices.length })}
                      </Text>
                      <Text
                        style={[styles.broadcastSub, { color: secondaryLabel }]}
                        numberOfLines={1}
                      >
                        {availableDevices.length > 0
                          ? t('share:send.allAvailableHint')
                          : t('share:send.noAvailableHint')}
                      </Text>
                    </View>
                    <Pressable
                      testID="send-all-available"
                      disabled={
                        availableDevices.length === 0 ||
                        isSending ||
                        (!targetItem && !draftText.trim())
                      }
                      onPress={() => handleDirectSend(availableDevices.map((d) => d.id))}
                      style={({ pressed }) => [
                        styles.broadcastBtn,
                        {
                          backgroundColor: accentInk,
                          opacity:
                            availableDevices.length === 0 ||
                            isSending ||
                            (!targetItem && !draftText.trim())
                              ? 0.35
                              : pressed
                                ? 0.82
                                : 1,
                        },
                      ]}
                    >
                      <Text style={[styles.broadcastBtnText, { color: onAccentInk }]}>
                        {t('share:send.sendAllAvailable')}
                      </Text>
                    </Pressable>
                  </View>
                ) : null}

                {multiSelect ? (
                  <Pressable
                    testID={targetItem ? 'send-resend-item' : 'send-commit-text'}
                    disabled={(!footerDone && !canSubmitMulti) || isSending}
                    onPress={() => {
                      if (footerDone) dismiss();
                      else handleDirectSend(selectedDeviceIds);
                    }}
                    style={({ pressed }) => [
                      styles.capsuleCta,
                      {
                        backgroundColor: footerDone ? greenBright : accentInk,
                        opacity:
                          (!footerDone && !canSubmitMulti) || isSending
                            ? 0.35
                            : pressed
                              ? 0.86
                              : 1,
                      },
                    ]}
                  >
                    {isSending ? (
                      <ActivityIndicator size="small" color={onAccentInk} />
                    ) : footerDone ? (
                      <Check size={19} color="#FFFFFF" strokeWidth={2.8} />
                    ) : null}
                    <Text
                      style={[
                        styles.capsuleCtaText,
                        { color: footerDone ? '#FFFFFF' : onAccentInk },
                      ]}
                    >
                      {isSending
                        ? historySend.waitingLabel
                        : footerDone
                          ? t('share:send.done')
                          : t('share:send.sendToCount', { count: selectedDeviceIds.length })}
                    </Text>
                  </Pressable>
                ) : !targetItem && Boolean(draftText.trim()) ? (
                  <Pressable
                    testID="send-commit-text"
                    disabled={isSending}
                    onPress={() => void commitTextToDevices([])}
                    style={({ pressed }) => [
                      styles.capsuleCta,
                      {
                        marginTop: 12,
                        backgroundColor: accentInk,
                        opacity: isSending ? 0.35 : pressed ? 0.86 : 1,
                      },
                    ]}
                  >
                    {isSending ? <ActivityIndicator size="small" color={onAccentInk} /> : null}
                    <Text style={[styles.capsuleCtaText, { color: onAccentInk }]}>
                      {isSending ? historySend.waitingLabel : t('share:compose.commitText')}
                    </Text>
                  </Pressable>
                ) : null}
              </View>
            </>
          )}
        </KeyboardAvoidingView>
      </RNHostView>
    </IosBottomSheet>
  );
}

function IosItemPreviewCard({
  item,
  imageUri,
  cardBg,
  labelColor,
  secondaryLabel,
}: {
  item: ClipboardItem;
  imageUri?: string;
  cardBg: ColorValue;
  labelColor: ColorValue;
  secondaryLabel: ColorValue;
}) {
  const { t } = useTranslation();
  const targetType = t(`errors:contentType.${item.type.toLowerCase()}`, {
    defaultValue: t('errors:contentType.unknown'),
  });
  const displayTitle = item.dataName || item.text?.trim() || `[${targetType}]`;
  const sizeLabel = item.size ? formatFileSize(item.size) : '';
  const metaText =
    item.type === 'Text'
      ? sizeLabel || targetType
      : sizeLabel
        ? `${targetType} · ${sizeLabel}`
        : targetType;

  let tint: string = iosKindTints.file;
  let IconComp = FileText;
  if (item.type === 'Text') {
    tint = iosKindTints.text;
    IconComp = FileText;
  } else if (item.type === 'Image') {
    tint = iosKindTints.image;
    IconComp = ImageIcon;
  } else if (item.type === 'Group') {
    tint = iosKindTints.group;
    IconComp = Folder;
  }

  return (
    <View style={[styles.previewCard, { backgroundColor: cardBg }]}>
      {item.type === 'Image' && imageUri ? (
        <RNImage source={{ uri: imageUri }} style={styles.previewImage} resizeMode="cover" />
      ) : (
        <View style={[styles.kindIconBox, { backgroundColor: `${tint}20` }]}>
          <IconComp size={22} color={tint} strokeWidth={2.1} />
        </View>
      )}
      <View style={{ flex: 1, minWidth: 0, gap: 2 }}>
        <Text style={[styles.previewTitle, { color: labelColor }]} numberOfLines={1}>
          {displayTitle}
        </Text>
        <Text style={[styles.previewMeta, { color: secondaryLabel }]} numberOfLines={1}>
          {metaText}
        </Text>
      </View>
    </View>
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
  headerSideLeft: {
    minWidth: 72,
    alignItems: 'flex-start',
    justifyContent: 'center',
  },
  headerSideRight: {
    minWidth: 72,
    alignItems: 'flex-end',
    justifyContent: 'center',
  },
  headerTitle: {
    flex: 1,
    textAlign: 'center',
    fontSize: 17,
    fontWeight: '600',
  },
  circleButton: {
    width: 44,
    height: 44,
    alignItems: 'center',
    justifyContent: 'center',
  },
  glassHeaderPill: {
    height: 44,
    paddingHorizontal: 16,
    alignItems: 'center',
    justifyContent: 'center',
  },
  solidHeaderPill: {
    height: 44,
    paddingHorizontal: 16,
    borderRadius: 22,
    alignItems: 'center',
    justifyContent: 'center',
  },
  headerPillText: {
    fontSize: 15,
    fontWeight: '600',
  },
  body: {
    flex: 1,
    paddingHorizontal: 16,
    gap: 12,
  },
  scroll: {
    flex: 1,
  },
  scrollContent: {
    paddingHorizontal: 16,
    paddingTop: 4,
    paddingBottom: 16,
    gap: 14,
  },
  previewCard: {
    borderRadius: 18,
    borderCurve: 'continuous',
    paddingHorizontal: 14,
    paddingVertical: 12,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
  },
  previewImage: {
    width: 44,
    height: 44,
    borderRadius: 10,
  },
  kindIconBox: {
    width: 42,
    height: 42,
    borderRadius: 11,
    borderCurve: 'continuous',
    alignItems: 'center',
    justifyContent: 'center',
  },
  previewTitle: {
    fontSize: 15,
    lineHeight: 20,
    fontWeight: '600',
  },
  previewMeta: {
    fontSize: 13,
    lineHeight: 18,
  },
  composeCard: {
    borderRadius: 18,
    borderCurve: 'continuous',
    overflow: 'hidden',
  },
  composeInput: {
    minHeight: 74,
    paddingHorizontal: 16,
    paddingVertical: 12,
    fontSize: 16,
    lineHeight: 22,
    textAlignVertical: 'top',
  },
  composeDivider: {
    height: StyleSheet.hairlineWidth,
    marginLeft: 16,
  },
  composeActionRow: {
    flexDirection: 'row',
    alignItems: 'center',
  },
  composeActionBtn: {
    flex: 1,
    paddingVertical: 13,
    alignItems: 'center',
    justifyContent: 'center',
  },
  composeActionText: {
    fontSize: 15,
    fontWeight: '600',
  },
  composeVerticalSep: {
    width: StyleSheet.hairlineWidth,
    height: 24,
  },
  sectionHead: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 4,
    marginBottom: -2,
  },
  sectionHeadLeft: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 7,
  },
  sectionLabel: {
    fontSize: 13,
    lineHeight: 18,
    fontWeight: '600',
  },
  sectionHint: {
    fontSize: 13,
    lineHeight: 18,
  },
  tileGrid: {
    flexDirection: 'row',
    flexWrap: 'wrap',
  },
  tile: {
    borderRadius: 18,
    borderCurve: 'continuous',
    paddingTop: 16,
    paddingBottom: 14,
    paddingHorizontal: 12,
    alignItems: 'center',
    borderWidth: 1.5,
    gap: 7,
  },
  routeDot: {
    position: 'absolute',
    top: 13,
    left: 13,
    width: 7,
    height: 7,
    borderRadius: 3.5,
  },
  checkCircle: {
    position: 'absolute',
    top: 11,
    right: 11,
    width: 22,
    height: 22,
    borderRadius: 11,
    borderWidth: 1.5,
    alignItems: 'center',
    justifyContent: 'center',
  },
  tileName: {
    fontSize: 15,
    lineHeight: 20,
    fontWeight: '600',
    maxWidth: '100%',
  },
  tileStatus: {
    fontSize: 13,
    lineHeight: 18,
    minHeight: 18,
    maxWidth: '100%',
  },
  emptyBox: {
    paddingVertical: 32,
    alignItems: 'center',
  },
  emptyCard: {
    borderRadius: 18,
    padding: 18,
    alignItems: 'center',
  },
  footerArea: {
    paddingHorizontal: 16,
    paddingTop: 10,
  },
  broadcastRow: {
    borderRadius: 18,
    borderCurve: 'continuous',
    paddingHorizontal: 14,
    paddingVertical: 12,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 12,
  },
  broadcastTitle: {
    fontSize: 15,
    lineHeight: 20,
    fontWeight: '600',
  },
  broadcastSub: {
    fontSize: 13,
    lineHeight: 18,
  },
  broadcastBtn: {
    height: 38,
    paddingHorizontal: 16,
    borderRadius: 19,
    alignItems: 'center',
    justifyContent: 'center',
  },
  broadcastBtnText: {
    fontSize: 15,
    fontWeight: '600',
  },
  capsuleCta: {
    width: '100%',
    height: DETAIL_TOOLBAR_HEIGHT,
    borderRadius: DETAIL_TOOLBAR_HEIGHT / 2,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 8,
  },
  capsuleCtaText: {
    fontSize: 17,
    fontWeight: '600',
  },
});
