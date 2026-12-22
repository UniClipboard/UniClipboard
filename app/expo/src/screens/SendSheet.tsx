import { useEffect, useState } from "react";
import {
  Alert,
  Image as RNImage,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
  type ColorValue,
} from "react-native";
import * as Haptics from "expo-haptics";
import {
  Check,
  Clipboard as ClipboardIcon,
  FileText,
  Folder,
  FolderOpen,
  Image as ImageIcon,
  X,
} from "lucide-react-native";
import { useTranslation } from "react-i18next";

import { AppBottomSheet, AppButton, AppHost } from "@/components/ui";
import { parseEngineError } from "@/engine/nativeModule";
import { useEngineStore } from "@/engine/store";
import type { EngineDevice } from "@/engine/types";
import { useHistoryImagePreview } from "@/hooks/useHistoryImagePreview";
import { useTheme } from "@/hooks/useTheme";
import type { ClipboardItem } from "@/types/clipboard";
import { formatFileSize } from "@/utils";
import { SendDeviceAvatar } from "./SendDeviceAvatar";
import { recordSendDeviceUsage } from "./sendDeviceUsage";
import { HANDS_OFF_TRANSFER_ON_CLOSE } from "./sendSheetClosePolicy";
import { useSendSheetStore } from "./sendSheetStore";
import type { SendSession } from "./sendSession";
import { useHistorySend, type HistorySendPhase } from "./useHistorySend";
import { estimatedSendRoute, operationDeviceIds, useSendDevices } from "./useSendDevices";

/**
 * Android / cross-platform Send sheet — Proposal A (Tap-to-Send Pixel-Cat Tile Grid)
 * aligned with Material 3 Expressive (Shape Morphing, Material You tonal containers & Ripple).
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
  const errorMessage = (error: unknown) =>
    t(`errors:engine.${parseEngineError(error).code}`, {
      defaultValue: t("errors:engine.internal"),
    });
  const { theme } = useTheme();
  const colors = theme.colors;
  const mode = useEngineStore((s) => s.mode);
  const [draftText, setDraftText] = useState("");
  const [composeSubmitting, setComposeSubmitting] = useState(false);
  const [pendingCancelId, setPendingCancelId] = useState<string | null>(null);

  const {
    trustedDevices,
    availableIds,
    broadcastIds,
    broadcastTitle,
    allowCloud,
    broadcastHint,
    selectedDeviceIds,
    multiSelect,
    toggleDeviceSelection,
    enterMultiSelect,
    exitMultiSelect,
    toggleMultiSelect,
  } = useSendDevices(visible);
  const historySend = useHistorySend(visible, sendSession, targetItem?.profileHash, {
    handoffToStore: HANDS_OFF_TRANSFER_ON_CLOSE,
    item: targetItem,
    draftText,
    fallbackTitle: t("share:compose.sendFile"),
  });
  const imagePreview = useHistoryImagePreview(targetItem ?? null, visible);

  useEffect(() => {
    if (visible) {
      setDraftText(initialDraftText ?? "");
      setComposeSubmitting(false);
    } else {
      setComposeSubmitting(false);
      setPendingCancelId(null);
    }
  }, [visible, initialDraftText, targetItem?.profileHash]);

  useEffect(() => {
    if (!pendingCancelId) return;
    if (multiSelect || !historySend.isDeviceBusy(pendingCancelId)) {
      setPendingCancelId(null);
      return;
    }
    const timer = setTimeout(() => setPendingCancelId(null), 3500);
    return () => clearTimeout(timer);
  }, [pendingCancelId, multiSelect, historySend]);

  const isSending = historySend.busy || composeSubmitting;
  const targetType = targetItem
    ? t(`errors:contentType.${targetItem.type.toLowerCase()}`, {
        defaultValue: t("errors:contentType.unknown"),
      })
    : "";

  const commitTextToDevices = async (targetIds: string[]) => {
    const trimmed = draftText.trim();
    if (!trimmed) {
      Alert.alert(t("share:send.title"), t("share:compose.textHint"));
      return;
    }
    if (!sendSession || sendSession.closed || composeSubmitting) return;
    setComposeSubmitting(true);
    try {
      const res = await sendSession.run((id) =>
        useEngineStore.getState().commitText(trimmed, targetIds.length > 0 ? targetIds : undefined, id),
      );
      if (!res || sendSession.closed) return;
      setDraftText("");
      if (res.operation_id) {
        recordSendDeviceUsage(targetIds);
        const trackIds = targetIds.length > 0 ? targetIds : operationDeviceIds(trustedDevices);
        historySend.trackOperation(res.operation_id, trackIds);
      } else {
        onClose();
      }
    } catch (err) {
      if (!sendSession.closed) Alert.alert(t("home:detail.sendTo"), errorMessage(err));
    } finally {
      if (!sendSession.closed) setComposeSubmitting(false);
    }
  };

  const handleDirectSend = (deviceIds: string[]) => {
    if (deviceIds.length === 0) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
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
        Alert.alert(t("share:compose.clipboard"), t("share:compose.emptyClipboard"));
      } else if (res.operation_id) {
        const tracked = operationDeviceIds(trustedDevices);
        historySend.trackOperation(
          res.operation_id,
          tracked.length > 0 ? tracked : trustedDevices.map((d) => d.id),
        );
      } else {
        onClose();
      }
    } catch (err) {
      if (!sendSession.closed) Alert.alert(t("share:compose.readClipboard"), errorMessage(err));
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
          const trackIds = targetIds ?? operationDeviceIds(trustedDevices);
          historySend.trackOperation(res.submission.operation_id, trackIds, "File");
        } else {
          if (res.selectDeviceFor) useSendSheetStore.getState().open({ item: res.selectDeviceFor });
          onClose();
        }
      }
    } catch (err) {
      if (!sendSession.closed) Alert.alert(t("share:compose.sendFile"), errorMessage(err));
    } finally {
      if (!sendSession.closed) setComposeSubmitting(false);
    }
  };

  const allSelectedSucceeded =
    selectedDeviceIds.length > 0 &&
    selectedDeviceIds.every((id) => {
      const p = historySend.phaseFor(id);
      return p === "success" || p === "relay_stored";
    });
  const footerDone = multiSelect && allSelectedSucceeded && !isSending;

  const headerTitle = multiSelect
    ? t("share:send.selectedCount", { count: selectedDeviceIds.length })
    : targetItem
      ? t("home:detail.sendTo")
      : t("share:compose.sendTitle");

  return (
    <AppBottomSheet
      visible={visible}
      onDismiss={onClose}
      onDidDismiss={onDidDismiss}
      containerColor={colors.surfaceLow}
      fixedHeightRatio={0.70}
    >
      <View style={styles.container}>
        {/* Contextual M3 Header */}
        <View style={styles.headerRow}>
          <Text
            accessibilityRole="header"
            numberOfLines={1}
            style={[styles.headerTitle, { color: colors.textPrimary }]}
          >
            {headerTitle}
          </Text>
          <View style={styles.headerActions}>
            {trustedDevices.length > 0 ? (
              <Pressable
                testID="send-toggle-multiselect"
                onPress={() => {
                  void Haptics.selectionAsync().catch(() => {});
                  toggleMultiSelect();
                }}
                android_ripple={{ color: colors.fillTertiary as string }}
                style={[
                  styles.tonalChip,
                  {
                    backgroundColor: multiSelect
                      ? colors.accentContainer
                      : colors.surfaceHigh,
                    borderRadius: multiSelect ? 12 : 99,
                  },
                ]}
              >
                <Text
                  style={[
                    styles.tonalChipText,
                    {
                      color: multiSelect
                        ? colors.onAccentContainer
                        : colors.textPrimary,
                    },
                  ]}
                >
                  {multiSelect ? t("share:send.done") : t("share:send.multiSelect")}
                </Text>
              </Pressable>
            ) : null}
            <Pressable
              testID="send-close"
              accessibilityLabel={t("common:action.close")}
              onPress={onClose}
              android_ripple={{ color: colors.fillTertiary as string, borderless: true }}
              style={styles.iconBtn}
            >
              <X size={20} color={colors.textSecondary as string} />
            </Pressable>
          </View>
        </View>

        {/* Content Preview or Compose Card */}
        {targetItem ? (
          <View style={[styles.previewCard, { backgroundColor: colors.surfaceHigh }]}>
            <AndroidItemLeading item={targetItem} imageUri={imagePreview.uri} />
            <View style={{ flex: 1, minWidth: 0, gap: 2 }}>
              <Text
                style={{ color: colors.textPrimary, fontWeight: "600", fontSize: 14 }}
                numberOfLines={1}
              >
                {targetItem.dataName || targetItem.text?.trim() || `[${targetType}]`}
              </Text>
              <Text style={{ color: colors.textSecondary, fontSize: 12 }} numberOfLines={1}>
                {targetType}
                {targetItem.size ? ` · ${formatFileSize(targetItem.size)}` : ""}
              </Text>
            </View>
          </View>
        ) : (
          <View
            style={[
              styles.composeCard,
              {
                backgroundColor: colors.surfaceLowest,
                borderColor: colors.separator,
              },
            ]}
          >
            <TextInput
              testID="send-compose-input"
              value={draftText}
              onChangeText={setDraftText}
              placeholder={t("share:compose.textHint")}
              placeholderTextColor={colors.textSecondary}
              multiline
              style={[styles.composeInput, { color: colors.textPrimary }]}
            />
            <View style={styles.composeChipRow}>
              <Pressable
                testID="send-read-clipboard"
                disabled={isSending}
                onPress={() => void handleReadClipboard()}
                android_ripple={{ color: colors.fillTertiary as string }}
                style={[
                  styles.assistChip,
                  {
                    backgroundColor: colors.surfaceLow,
                    borderColor: colors.separator,
                  },
                ]}
              >
                <ClipboardIcon size={14} color={colors.textPrimary as string} />
                <Text
                  style={[styles.assistChipText, { color: colors.textPrimary }]}
                  numberOfLines={1}
                >
                  {t("share:compose.readClipboard")}
                </Text>
              </Pressable>
              <Pressable
                testID="send-pick-file"
                disabled={isSending}
                onPress={() => void handlePickFile()}
                android_ripple={{ color: colors.fillTertiary as string }}
                style={[
                  styles.assistChip,
                  {
                    backgroundColor: colors.surfaceLow,
                    borderColor: colors.separator,
                  },
                ]}
              >
                <FolderOpen size={14} color={colors.textPrimary as string} />
                <Text
                  style={[styles.assistChipText, { color: colors.textPrimary }]}
                  numberOfLines={1}
                >
                  {t("share:compose.chooseFile")}
                </Text>
              </Pressable>
            </View>
          </View>
        )}

        {/* Section Header */}
        {trustedDevices.length > 0 ? (
          <View style={styles.sectionHeader}>
            <Text
              numberOfLines={1}
              style={[styles.sectionLabel, { color: colors.accent }]}
            >
              {t("share:send.devices")} ·{" "}
              {t("share:send.availableSummary", {
                available: availableIds.length,
                total: trustedDevices.length,
              })}
            </Text>
            <Text
              numberOfLines={1}
              style={[styles.sectionHint, { color: colors.textSecondary }]}
            >
              {multiSelect ? t("share:send.selectHint") : t("share:send.tapToSendHint")}
            </Text>
          </View>
        ) : null}

        {/* M3 Expressive 2-Column Pixel-Cat Tile Grid */}
        {trustedDevices.length > 0 ? (
          <ScrollView
            style={styles.gridScroll}
            contentContainerStyle={styles.gridContent}
            showsVerticalScrollIndicator={false}
          >
            {trustedDevices.map((dev) => (
              <AndroidPixelCatTile
                key={dev.id}
                device={dev}
                allowCloud={allowCloud}
                multiSelect={multiSelect}
                selected={selectedDeviceIds.includes(dev.id)}
                phase={historySend.phaseFor(dev.id)}
                progress={historySend.progressFor(dev.id)}
                errorCode={historySend.errorCodeFor(dev.id)}
                pendingCancel={pendingCancelId === dev.id && historySend.isDeviceBusy(dev.id)}
                onPress={() => handleTilePress(dev)}
                onLongPress={() => handleTileLongPress(dev)}
              />
            ))}
          </ScrollView>
        ) : (
          <View style={styles.emptyWrap}>
            <Text style={{ color: colors.textSecondary, fontSize: 13, paddingVertical: 12 }}>
              {t(targetItem ? "share:send.noDevices" : "share:compose.noTargets")}
            </Text>
          </View>
        )}

        {/* Broadcast Strip (Single-Tap Mode) or Multi-Select Action Row */}
        {!multiSelect && trustedDevices.length > 0 ? (
          <View style={[styles.broadcastBar, { backgroundColor: colors.surfaceHigh }]}>
            <View style={{ flex: 1, minWidth: 0 }}>
              <Text
                style={{ color: colors.textPrimary, fontWeight: "600", fontSize: 13.5 }}
                numberOfLines={1}
              >
                {t(broadcastTitle, { count: broadcastIds.length })}
              </Text>
              <Text style={{ color: colors.textSecondary, fontSize: 11.5 }} numberOfLines={1}>
                {t(broadcastHint, { count: availableIds.length })}
              </Text>
            </View>
            <Pressable
              testID="send-all-available"
              disabled={
                broadcastIds.length === 0 ||
                isSending ||
                (!targetItem && !draftText.trim())
              }
              onPress={() => handleDirectSend(broadcastIds)}
              android_ripple={{ color: colors.fillTertiary as string }}
              style={[
                styles.broadcastBtn,
                {
                  backgroundColor: colors.accentContainer,
                  opacity:
                    broadcastIds.length === 0 ||
                    isSending ||
                    (!targetItem && !draftText.trim())
                      ? 0.42
                      : 1,
                },
              ]}
            >
              <Text style={[styles.broadcastBtnText, { color: colors.onAccentContainer }]}>
                {t("share:send.sendAllAvailable")}
              </Text>
            </Pressable>
          </View>
        ) : null}

        {multiSelect ? (
          <View style={styles.multiFooter}>
            <View style={{ flex: 0.9 }}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="send-cancel-multiselect"
                  title={t("share:send.cancel")}
                  variant="tonal"
                  fullWidth
                  onPress={exitMultiSelect}
                />
              </AppHost>
            </View>
            <View style={{ flex: 1.6 }}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID={targetItem ? "send-resend-item" : "send-commit-text"}
                  title={
                    isSending
                      ? historySend.waitingLabel
                      : footerDone
                        ? t("share:send.done")
                        : t("share:send.sendToCount", { count: selectedDeviceIds.length })
                  }
                  variant="filled"
                  fullWidth
                  disabled={
                    isSending ||
                    (!footerDone &&
                      (targetItem
                        ? selectedDeviceIds.length === 0
                        : !draftText.trim()))
                  }
                  onPress={() => {
                    if (footerDone) onClose();
                    else handleDirectSend(selectedDeviceIds);
                  }}
                />
              </AppHost>
            </View>
          </View>
        ) : !targetItem && Boolean(draftText.trim()) ? (
          <AppHost matchContents={{ vertical: true }}>
            <AppButton
              testID="send-commit-text"
              title={isSending ? historySend.waitingLabel : t("share:compose.commitText")}
              variant="filled"
              fullWidth
              disabled={isSending || !draftText.trim()}
              onPress={() => void commitTextToDevices([])}
            />
          </AppHost>
        ) : null}
      </View>
    </AppBottomSheet>
  );
}

function AndroidPixelCatTile({
  device,
  allowCloud,
  multiSelect,
  selected,
  phase,
  progress,
  errorCode,
  pendingCancel = false,
  onPress,
  onLongPress,
}: {
  device: EngineDevice;
  allowCloud: boolean;
  multiSelect: boolean;
  selected: boolean;
  phase: HistorySendPhase;
  progress: number;
  errorCode?: string;
  pendingCancel?: boolean;
  onPress: () => void;
  onLongPress: () => void;
}) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const colors = theme.colors;
  const route = estimatedSendRoute(device, allowCloud);
  const displayName = device.name || device.reported_name || device.id.slice(0, 8);

  let statusText = t(
    route === "p2p"
      ? "share:compose.connected"
      : route === "relay"
        ? "share:compose.relayReady"
        : "share:compose.offline",
  );
  if (pendingCancel) {
    statusText = t("share:send.tapAgainToCancel");
  } else if (phase === "sending") {
    statusText = progress > 0
      ? t("share:send.sendingPercent", { percent: Math.round(progress * 100) })
      : t("share:send.sending");
  } else if (phase === "remote_discarded" && errorCode === "limit_exceeded") {
    statusText = t("share:send.targetState.receiver_size_limit");
  } else if (phase === "failed") {
    statusText = t("share:send.failedRetry");
  } else if (phase !== "idle") {
    statusText = t(`share:send.targetState.${phase}`);
  }

  // M3 Expressive Tonal Containers with Google-style rounded rectangle avatar
  let tileRadius = 24;
  let tileBg: ColorValue = colors.surfaceLowest;
  let tileBorder: ColorValue = "transparent";
  let nameColor: ColorValue = colors.textPrimary;
  let badgeBg: ColorValue = colors.surfaceHigh;
  let badgeFg: ColorValue = colors.textSecondary;
  let innerRadius = 14;

  if (pendingCancel) {
    tileRadius = 16;
    tileBg = colors.errorContainer;
    tileBorder = colors.error;
    nameColor = colors.onErrorContainer;
    badgeBg = colors.fillQuaternary;
    badgeFg = colors.onErrorContainer;
    innerRadius = 12;
  } else if (multiSelect && selected) {
    tileRadius = 16;
    tileBg = colors.accentContainer;
    tileBorder = colors.accent;
    nameColor = colors.onAccentContainer;
    badgeBg = colors.fillQuaternary;
    badgeFg = colors.onAccentContainer;
    innerRadius = 16;
  } else if (phase === "success") {
    tileRadius = 20;
    tileBg = colors.successContainer;
    nameColor = colors.onSuccessContainer;
    badgeBg = colors.fillQuaternary;
    badgeFg = colors.onSuccessContainer;
    innerRadius = 16;
  } else if (phase === "relay_stored") {
    tileRadius = 20;
    tileBg = colors.infoContainer;
    nameColor = colors.onInfoContainer;
    badgeBg = colors.fillQuaternary;
    badgeFg = colors.onInfoContainer;
    innerRadius = 16;
  } else if (phase === "failed" || phase === "unconfirmed" || phase === "remote_discarded") {
    tileRadius = 16;
    tileBg = colors.errorContainer;
    nameColor = colors.onErrorContainer;
    badgeBg = colors.fillQuaternary;
    badgeFg = colors.onErrorContainer;
    innerRadius = 12;
  } else if (phase === "sending" || phase === "confirming" || phase === "preparing") {
    tileRadius = 18;
    tileBg = colors.surfaceMid;
  }

  // Concentric outer ring corner radius: (ringSize - innerSize) / 2 - strokeWidth / 2 = 7 - 2 = 5
  const ringRadius = innerRadius + 5;

  const innerBg: ColorValue =
    (multiSelect && selected) || phase !== "idle" ? colors.surfaceLowest : colors.surfaceHigh;

  return (
    <Pressable
      testID={`send-device-tile-${device.id}`}
      accessibilityRole={multiSelect ? "checkbox" : "button"}
      accessibilityState={multiSelect ? { checked: selected } : undefined}
      accessibilityLabel={`${displayName}, ${statusText}`}
      onPress={onPress}
      onLongPress={onLongPress}
      delayLongPress={380}
      android_ripple={{ color: colors.fillTertiary as string }}
      style={({ pressed }) => [
        styles.tile,
        {
          borderRadius: tileRadius,
          backgroundColor: tileBg,
          borderColor: tileBorder,
          opacity: !route && phase === "idle" ? 0.56 : 1,
          transform: [{ scale: pressed ? 0.97 : 1 }],
        },
      ]}
    >
      {multiSelect ? (
        <View
          style={[
            styles.m3Checkbox,
            {
              borderColor: selected ? colors.accent : colors.border,
              backgroundColor: selected ? colors.accent : "transparent",
            },
          ]}
        >
          {selected ? (
            <Check size={12} color={colors.onAccent as string} strokeWidth={3} />
          ) : null}
        </View>
      ) : null}

      <SendDeviceAvatar
        device={device}
        phase={phase}
        progress={progress}
        pendingCancel={pendingCancel}
        ringSize={66}
        strokeWidth={4}
        ringBorderRadius={ringRadius}
        innerBorderRadius={innerRadius}
        innerBackgroundColor={innerBg}
        trackColor={colors.surfaceHighest as string}
        activeRingColor={colors.accent as string}
        successRingColor={colors.success as string}
        relayRingColor={colors.info as string}
        failedRingColor={colors.error as string}
        badgeBorderColor={tileBg}
        badgeIdleBg={colors.accentContainer}
        badgeIdleFg={colors.onAccentContainer as string}
      />

      <Text style={[styles.tileName, { color: nameColor }]} numberOfLines={1}>
        {displayName}
      </Text>
      <View style={[styles.tileBadge, { backgroundColor: badgeBg }]}>
        <Text style={[styles.tileBadgeText, { color: badgeFg }]} numberOfLines={1}>
          {statusText}
        </Text>
      </View>
    </Pressable>
  );
}

function AndroidItemLeading({
  item,
  imageUri,
}: {
  item: ClipboardItem;
  imageUri?: string;
}) {
  const { theme } = useTheme();
  const colors = theme.colors;
  if (item.type === "Image" && imageUri) {
    return (
      <RNImage
        source={{ uri: imageUri }}
        style={styles.previewImage}
        resizeMode="cover"
      />
    );
  }
  const Icon =
    item.type === "Image"
      ? ImageIcon
      : item.type === "Group"
        ? Folder
        : FileText;
  return (
    <View
      style={[
        styles.previewIconBox,
        { backgroundColor: colors.accentContainer },
      ]}
    >
      <Icon size={20} color={colors.onAccentContainer as string} />
    </View>
  );
}

const styles = StyleSheet.create({
  container: {
    flex: 1,
    paddingHorizontal: 16,
    paddingBottom: 16,
    gap: 12,
  },
  headerRow: {
    height: 36,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 8,
  },
  headerTitle: {
    fontSize: 21,
    fontWeight: "500",
    flex: 1,
    minWidth: 0,
  },
  headerActions: {
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
  },
  tonalChip: {
    height: 34,
    paddingHorizontal: 14,
    alignItems: "center",
    justifyContent: "center",
    overflow: "hidden",
  },
  tonalChipText: {
    fontSize: 12.5,
    fontWeight: "600",
  },
  iconBtn: {
    width: 36,
    height: 36,
    borderRadius: 18,
    alignItems: "center",
    justifyContent: "center",
  },
  previewCard: {
    borderRadius: 20,
    padding: 12,
    flexDirection: "row",
    alignItems: "center",
    gap: 12,
  },
  previewImage: {
    width: 44,
    height: 44,
    borderRadius: 12,
  },
  previewIconBox: {
    width: 42,
    height: 42,
    borderRadius: 14,
    alignItems: "center",
    justifyContent: "center",
  },
  composeCard: {
    borderRadius: 20,
    borderWidth: 1,
    padding: 12,
    gap: 10,
  },
  composeInput: {
    minHeight: 56,
    fontSize: 14,
    lineHeight: 20,
    textAlignVertical: "top",
  },
  composeChipRow: {
    flexDirection: "row",
    gap: 8,
  },
  assistChip: {
    flex: 1,
    height: 34,
    borderRadius: 10,
    borderWidth: 1,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "center",
    gap: 6,
    paddingHorizontal: 8,
    overflow: "hidden",
  },
  assistChipText: {
    fontSize: 12,
    fontWeight: "500",
  },
  sectionHeader: {
    height: 20,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 8,
    paddingHorizontal: 2,
  },
  sectionLabel: {
    fontSize: 12.5,
    fontWeight: "600",
    flexShrink: 0,
    maxWidth: "56%",
  },
  sectionHint: {
    fontSize: 11.5,
    flexShrink: 1,
    textAlign: "right",
  },
  gridScroll: {
    flex: 1,
    minHeight: 0,
  },
  emptyWrap: {
    flex: 1,
  },
  gridContent: {
    flexDirection: "row",
    flexWrap: "wrap",
    gap: 10,
    paddingBottom: 4,
  },
  tile: {
    width: "48.4%",
    paddingVertical: 14,
    paddingHorizontal: 10,
    alignItems: "center",
    borderWidth: 1.5,
    gap: 7,
    overflow: "hidden",
  },
  m3Checkbox: {
    position: "absolute",
    top: 10,
    right: 10,
    width: 20,
    height: 20,
    borderRadius: 6,
    borderWidth: 1.8,
    alignItems: "center",
    justifyContent: "center",
  },
  tileName: {
    fontSize: 14,
    fontWeight: "600",
    maxWidth: "100%",
  },
  tileBadge: {
    paddingHorizontal: 8,
    paddingVertical: 2,
    borderRadius: 99,
    maxWidth: "100%",
  },
  tileBadgeText: {
    fontSize: 11,
    fontWeight: "600",
  },
  broadcastBar: {
    minHeight: 60,
    borderRadius: 24,
    paddingVertical: 10,
    paddingLeft: 16,
    paddingRight: 10,
    flexDirection: "row",
    alignItems: "center",
    gap: 10,
  },
  broadcastBtn: {
    height: 40,
    paddingHorizontal: 16,
    borderRadius: 99,
    alignItems: "center",
    justifyContent: "center",
    overflow: "hidden",
  },
  broadcastBtnText: {
    fontSize: 13,
    fontWeight: "600",
  },
  multiFooter: {
    minHeight: 60,
    flexDirection: "row",
    gap: 10,
    alignItems: "center",
  },
});
