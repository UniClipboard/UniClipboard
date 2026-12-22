import { useEffect, useMemo, useRef, useState } from "react";
import {
  ActivityIndicator,
  Alert,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
  type ColorValue,
} from "react-native";
import * as Haptics from "expo-haptics";
import {
  AlertCircle,
  Check,
  ClipboardCheck,
  Copy,
  FileText,
  Folder,
  Image as ImageIcon,
  Inbox,
  X,
} from "lucide-react-native";
import { useTranslation } from "react-i18next";

import { AppBottomSheet, AppHost, AppSwitch } from "@/components/ui";
import { buildDeviceNameMap } from "@/engine/mapper";
import { useEngineStore } from "@/engine/store";
import type { ReceivedContent } from "@/engine/types";
import { useTheme } from "@/hooks/useTheme";
import { formatFileSize } from "@/utils";
import { formatRelativeTime } from "@/utils/displayKind";

type ReceivedContentKind = "file" | "image" | "text" | "other";

function resolveReceivedKind(entry: ReceivedContent): ReceivedContentKind {
  const parts = entry.content?.parts ?? [];
  if (parts.some((p) => p.kind === "file")) return "file";
  if (parts.some((p) => p.mime?.startsWith("image/"))) return "image";
  if (parts.some((p) => p.mime === "text/plain" || p.mime === "text/html")) return "text";
  return "other";
}

function describeReceivedContent(
  entry: ReceivedContent,
  t: (key: string, opts?: Record<string, unknown>) => string,
): string {
  const parts = entry.content?.parts ?? [];
  const fileParts = parts.filter((p) => p.kind === "file");
  if (fileParts.length > 1) {
    return t("history:receiveQueue.filesCount", { count: fileParts.length });
  }
  if (fileParts.length === 1) {
    return fileParts[0].name || t("history:kind.file");
  }
  if (parts.some((p) => p.mime?.startsWith("image/"))) {
    return t("history:receiveQueue.imageContent");
  }
  if (parts.some((p) => p.mime === "text/plain" || p.mime === "text/html")) {
    return t("history:receiveQueue.textContent");
  }
  return t("history:receiveQueue.clipboardContent");
}

function applyStateLabel(
  state: string,
  t: (key: string) => string,
): string {
  switch (state) {
    case "applied":
      return t("history:receiveQueue.state.applied");
    case "applying":
      return t("history:receiveQueue.state.applying");
    case "failed":
      return t("history:receiveQueue.state.failed");
    case "deferred":
      return t("history:receiveQueue.state.deferred");
    default:
      return t("history:receiveQueue.state.pending");
  }
}

/**
 * Android / cross-platform Receive Queue sheet aligned with Material 3 Expressive:
 * - Fixed-height bottom sheet (`fixedHeightRatio={0.48}`) so queue transitions
 *   (N items → 1 item → empty) and auto-apply toggling never shift upper controls.
 * - Header matches SendSheet (21sp title + live count pill + circular top-right Close).
 * - Static top tonal preference card hosts the native M3 Auto-Apply switch.
 * - Compact single-row M3 cards (leading 42dp squircle + metadata + inline Copy pill & Dismiss ×).
 * - Balanced full-body centered completion/empty state avoids dead whitespace when cleared.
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
  const colors = theme.colors;
  const received = useEngineStore((s) => s.received);
  const devices = useEngineStore((s) => s.devices);
  const autoApplyReceived = useEngineStore((s) => s.autoApplyReceived);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [dismissingAll, setDismissingAll] = useState(false);
  const hadItemsWhileOpen = useRef(false);

  useEffect(() => {
    if (!visible) {
      hadItemsWhileOpen.current = false;
      return;
    }
    if (received.length > 0) {
      hadItemsWhileOpen.current = true;
    }
  }, [visible, received.length]);

  const deviceNames = useMemo(() => buildDeviceNameMap(devices), [devices]);
  const isActionLocked = busyId !== null || dismissingAll;

  const handleToggleAutoApply = (next: boolean) => {
    void Haptics.selectionAsync().catch(() => {});
    void useEngineStore
      .getState()
      .setAutoApplyReceived(next)
      .catch((error) => {
        Alert.alert(
          t("settingsStorage:setFailed"),
          error instanceof Error ? error.message : undefined,
        );
      });
  };

  const handleApply = async (entry: ReceivedContent) => {
    if (isActionLocked) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    setBusyId(entry.receipt_id);
    try {
      await useEngineStore.getState().applyReceivedToClipboard(entry.receipt_id);
    } catch (err) {
      Alert.alert(
        t("common:action.copy"),
        err instanceof Error ? err.message : t("shell:unavailable"),
      );
    } finally {
      setBusyId(null);
    }
  };

  const handleDismiss = async (entry: ReceivedContent) => {
    if (isActionLocked) return;
    void Haptics.selectionAsync().catch(() => {});
    setBusyId(entry.receipt_id);
    try {
      await useEngineStore.getState().dismissReceived(entry.receipt_id);
    } catch (err) {
      Alert.alert(
        t("common:action.close"),
        err instanceof Error ? err.message : t("shell:unavailable"),
      );
    } finally {
      setBusyId(null);
    }
  };

  const handleDismissAll = async () => {
    if (isActionLocked || received.length === 0) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    setDismissingAll(true);
    try {
      const ids = received.map((item) => item.receipt_id);
      for (const receiptId of ids) {
        await useEngineStore.getState().dismissReceived(receiptId);
      }
    } catch (err) {
      Alert.alert(
        t("common:action.close"),
        err instanceof Error ? err.message : t("shell:unavailable"),
      );
    } finally {
      setDismissingAll(false);
    }
  };

  return (
    <AppBottomSheet
      visible={visible}
      onDismiss={onClose}
      containerColor={colors.surfaceLow}
      fixedHeightRatio={0.48}
    >
      <View style={styles.container}>
        {/* M3 Header Row (matches SendSheet: 36dp height, live count pill + circular close) */}
        <View style={styles.headerRow}>
          <View style={styles.headerTitleGroup}>
            <Text
              accessibilityRole="header"
              numberOfLines={1}
              style={[styles.headerTitle, { color: colors.textPrimary }]}
            >
              {t("history:receiveQueue.title")}
            </Text>
            <View
              style={[
                styles.countPill,
                {
                  backgroundColor:
                    received.length > 0 ? colors.accentContainer : colors.surfaceHigh,
                },
              ]}
            >
              <Text
                style={[
                  styles.countPillText,
                  {
                    color:
                      received.length > 0 ? colors.onAccentContainer : colors.textSecondary,
                  },
                ]}
              >
                {received.length}
              </Text>
            </View>
          </View>
          <Pressable
            testID="receive-results-close"
            accessibilityRole="button"
            accessibilityLabel={t("common:action.close")}
            onPress={onClose}
            android_ripple={{ color: colors.fillTertiary as string, borderless: true }}
            style={styles.closeBtn}
          >
            <X size={20} color={colors.textSecondary as string} />
          </Pressable>
        </View>

        {/* Static Top Preference Anchor Card (fixed 64dp height, 0px shift across states) */}
        <View style={[styles.prefCard, { backgroundColor: colors.surfaceHigh }]}>
          <Pressable
            testID="receive-auto-apply-toggle"
            accessibilityRole="switch"
            accessibilityState={{ checked: autoApplyReceived }}
            onPress={() => handleToggleAutoApply(!autoApplyReceived)}
            style={styles.prefCardLeading}
          >
            <View
              style={[
                styles.prefIconBox,
                {
                  backgroundColor: autoApplyReceived
                    ? colors.accentContainer
                    : colors.surfaceLowest,
                },
              ]}
            >
              <ClipboardCheck
                size={19}
                color={
                  (autoApplyReceived
                    ? colors.onAccentContainer
                    : colors.textSecondary) as string
                }
              />
            </View>
            <View style={styles.prefTextCol}>
              <Text
                numberOfLines={1}
                style={[styles.prefTitle, { color: colors.textPrimary }]}
              >
                {t("history:receiveQueue.autoApply")}
              </Text>
              <Text
                numberOfLines={1}
                style={[styles.prefSub, { color: colors.textSecondary }]}
              >
                {autoApplyReceived
                  ? t("history:receiveQueue.autoApplyOnHint")
                  : t("history:receiveQueue.autoApplyOffHint")}
              </Text>
            </View>
          </Pressable>
          <View style={styles.prefSwitchWrap}>
            <AppHost matchContents>
              <AppSwitch
                value={autoApplyReceived}
                onValueChange={handleToggleAutoApply}
              />
            </AppHost>
          </View>
        </View>

        {/* Fixed Section Header Row (22dp height, single-line for verbose locales) */}
        <View style={styles.sectionHeader}>
          <Text
            numberOfLines={1}
            style={[styles.sectionLabel, { color: colors.accent }]}
          >
            {t("history:receiveQueue.queueSection", { count: received.length })}
          </Text>
          {received.length > 1 ? (
            <Pressable
              testID="receive-dismiss-all"
              accessibilityRole="button"
              disabled={isActionLocked}
              hitSlop={8}
              onPress={() => void handleDismissAll()}
              style={{ opacity: isActionLocked ? 0.45 : 1 }}
            >
              <Text
                numberOfLines={1}
                style={[styles.dismissAllText, { color: colors.textSecondary }]}
              >
                {t("history:receiveQueue.dismissAll")}
              </Text>
            </Pressable>
          ) : received.length === 1 ? (
            <Text
              numberOfLines={1}
              style={[styles.sectionHint, { color: colors.textSecondary }]}
            >
              {t("history:receiveQueue.tapCopyHint")}
            </Text>
          ) : null}
        </View>

        {/* Dynamic Queue Viewport (flex: 1 — smooth scroll for 3+, centered M3 card when empty) */}
        <View style={styles.body}>
          {received.length === 0 ? (
            <View
              testID="receive-results-empty"
              style={[styles.emptyStateCard, { backgroundColor: colors.surfaceLowest }]}
            >
              <View
                style={[
                  styles.emptyIconCircle,
                  {
                    backgroundColor: hadItemsWhileOpen.current
                      ? colors.successContainer
                      : colors.surfaceHigh,
                  },
                ]}
              >
                {hadItemsWhileOpen.current ? (
                  <Check
                    size={22}
                    color={colors.onSuccessContainer as string}
                    strokeWidth={2.5}
                  />
                ) : (
                  <Inbox
                    size={22}
                    color={colors.textSecondary as string}
                    strokeWidth={2}
                  />
                )}
              </View>
              <Text
                numberOfLines={1}
                style={[styles.emptyTitle, { color: colors.textPrimary }]}
              >
                {hadItemsWhileOpen.current
                  ? t("history:receiveQueue.allHandled")
                  : t("history:receiveQueue.empty")}
              </Text>
              <Text
                numberOfLines={2}
                style={[styles.emptySub, { color: colors.textSecondary }]}
              >
                {autoApplyReceived
                  ? t("history:receiveQueue.autoApplyOnHint")
                  : t("history:receiveQueue.emptySub")}
              </Text>
            </View>
          ) : (
            <ScrollView
              style={styles.listScroll}
              contentContainerStyle={styles.listContent}
              showsVerticalScrollIndicator={false}
            >
              {received.map((entry) => {
                const sender = entry.peer_id
                  ? deviceNames.get(entry.peer_id) ?? entry.peer_id.slice(0, 8)
                  : entry.channel_id || t("history:receiveQueue.remoteDevice");
                const isBusy = busyId === entry.receipt_id || dismissingAll;
                const isApplied = entry.apply_state === "applied";
                const isFailed = entry.apply_state === "failed";
                const isApplying = entry.apply_state === "applying";
                const kind = resolveReceivedKind(entry);

                const iconBg: ColorValue = isApplied
                  ? colors.successContainer
                  : isFailed
                    ? colors.errorContainer
                    : colors.accentContainer;
                const iconFg = (
                  isApplied
                    ? colors.onSuccessContainer
                    : isFailed
                      ? colors.onErrorContainer
                      : colors.onAccentContainer
                ) as string;

                const metaColor: ColorValue = isApplied
                  ? colors.success
                  : isFailed
                    ? colors.error
                    : colors.textSecondary;

                const senderMeta = t("history:receiveQueue.fromSender", {
                  sender,
                  time: formatRelativeTime(entry.received_at_ms),
                });
                const sizeSuffix = entry.content?.total_size
                  ? ` · ${formatFileSize(entry.content.total_size)}`
                  : "";
                const subtitleText =
                  isApplied || isFailed || isApplying
                    ? `${applyStateLabel(entry.apply_state, t)} · ${sender}`
                    : `${senderMeta}${sizeSuffix}`;

                return (
                  <View
                    key={entry.receipt_id}
                    testID={`receive-item-${entry.receipt_id}`}
                    style={[styles.itemCard, { backgroundColor: colors.surfaceLowest }]}
                  >
                    <View style={[styles.itemIconBox, { backgroundColor: iconBg }]}>
                      {isApplied ? (
                        <Check size={19} color={iconFg} strokeWidth={2.5} />
                      ) : isFailed ? (
                        <AlertCircle size={19} color={iconFg} strokeWidth={2.2} />
                      ) : kind === "image" ? (
                        <ImageIcon size={19} color={iconFg} />
                      ) : kind === "file" ? (
                        <Folder size={19} color={iconFg} />
                      ) : (
                        <FileText size={19} color={iconFg} />
                      )}
                    </View>

                    <View style={styles.itemMetaCol}>
                      <Text
                        numberOfLines={1}
                        style={[styles.itemTitle, { color: colors.textPrimary }]}
                      >
                        {describeReceivedContent(entry, t)}
                      </Text>
                      <Text
                        numberOfLines={1}
                        style={[styles.itemSub, { color: metaColor }]}
                      >
                        {subtitleText}
                      </Text>
                    </View>

                    <View style={styles.itemActions}>
                      <Pressable
                        testID={`receive-item-apply-${entry.receipt_id}`}
                        accessibilityRole="button"
                        accessibilityLabel={t("history:receiveQueue.copyToClipboard")}
                        disabled={isBusy}
                        hitSlop={4}
                        onPress={() => void handleApply(entry)}
                        android_ripple={{ color: colors.fillTertiary as string }}
                        style={[
                          styles.copyBtn,
                          {
                            backgroundColor: isApplied
                              ? colors.successContainer
                              : colors.accent,
                            opacity: isBusy ? 0.55 : 1,
                          },
                        ]}
                      >
                        {isBusy && busyId === entry.receipt_id ? (
                          <ActivityIndicator
                            size="small"
                            color={(isApplied ? colors.onSuccessContainer : colors.onAccent) as string}
                          />
                        ) : isApplied ? (
                          <>
                            <Check
                              size={13}
                              color={colors.onSuccessContainer as string}
                              strokeWidth={2.6}
                            />
                            <Text
                              numberOfLines={1}
                              style={[
                                styles.copyBtnText,
                                { color: colors.onSuccessContainer },
                              ]}
                            >
                              {t("history:receiveQueue.copiedShort")}
                            </Text>
                          </>
                        ) : (
                          <>
                            <Copy
                              size={13}
                              color={colors.onAccent as string}
                              strokeWidth={2.3}
                            />
                            <Text
                              numberOfLines={1}
                              style={[styles.copyBtnText, { color: colors.onAccent }]}
                            >
                              {t("common:action.copy")}
                            </Text>
                          </>
                        )}
                      </Pressable>

                      <Pressable
                        testID={`receive-item-dismiss-${entry.receipt_id}`}
                        accessibilityRole="button"
                        accessibilityLabel={t("history:receiveQueue.dismiss")}
                        disabled={isBusy}
                        hitSlop={4}
                        onPress={() => void handleDismiss(entry)}
                        android_ripple={{ color: colors.fillTertiary as string, borderless: true }}
                        style={[
                          styles.dismissBtn,
                          {
                            backgroundColor: colors.surfaceHigh,
                            opacity: isBusy ? 0.45 : 1,
                          },
                        ]}
                      >
                        <X
                          size={16}
                          color={colors.textSecondary as string}
                          strokeWidth={2.2}
                        />
                      </Pressable>
                    </View>
                  </View>
                );
              })}
            </ScrollView>
          )}
        </View>
      </View>
    </AppBottomSheet>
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
  headerTitleGroup: {
    flex: 1,
    minWidth: 0,
    flexDirection: "row",
    alignItems: "center",
    gap: 8,
  },
  headerTitle: {
    fontSize: 21,
    fontWeight: "500",
    flexShrink: 1,
  },
  countPill: {
    height: 24,
    minWidth: 24,
    paddingHorizontal: 8,
    borderRadius: 99,
    alignItems: "center",
    justifyContent: "center",
    flexShrink: 0,
  },
  countPillText: {
    fontSize: 12,
    fontWeight: "700",
    fontVariant: ["tabular-nums"],
  },
  closeBtn: {
    width: 36,
    height: 36,
    borderRadius: 18,
    alignItems: "center",
    justifyContent: "center",
    flexShrink: 0,
  },
  prefCard: {
    height: 64,
    borderRadius: 20,
    paddingHorizontal: 12,
    flexDirection: "row",
    alignItems: "center",
    gap: 10,
  },
  prefCardLeading: {
    flex: 1,
    minWidth: 0,
    flexDirection: "row",
    alignItems: "center",
    gap: 12,
  },
  prefIconBox: {
    width: 40,
    height: 40,
    borderRadius: 14,
    alignItems: "center",
    justifyContent: "center",
    flexShrink: 0,
  },
  prefTextCol: {
    flex: 1,
    minWidth: 0,
    gap: 2,
  },
  prefTitle: {
    fontSize: 14,
    fontWeight: "600",
  },
  prefSub: {
    fontSize: 12,
  },
  prefSwitchWrap: {
    flexShrink: 0,
  },
  sectionHeader: {
    height: 22,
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
  dismissAllText: {
    fontSize: 12,
    fontWeight: "600",
  },
  sectionHint: {
    fontSize: 11.5,
    flexShrink: 1,
    textAlign: "right",
  },
  body: {
    flex: 1,
    minHeight: 0,
  },
  emptyStateCard: {
    flex: 1,
    borderRadius: 22,
    alignItems: "center",
    justifyContent: "center",
    paddingHorizontal: 24,
    gap: 8,
  },
  emptyIconCircle: {
    width: 48,
    height: 48,
    borderRadius: 24,
    alignItems: "center",
    justifyContent: "center",
    marginBottom: 2,
  },
  emptyTitle: {
    fontSize: 15,
    fontWeight: "600",
    textAlign: "center",
  },
  emptySub: {
    fontSize: 12.5,
    lineHeight: 18,
    textAlign: "center",
  },
  listScroll: {
    flex: 1,
  },
  listContent: {
    gap: 10,
    paddingBottom: 4,
  },
  itemCard: {
    minHeight: 74,
    borderRadius: 20,
    paddingHorizontal: 12,
    paddingVertical: 12,
    flexDirection: "row",
    alignItems: "center",
    gap: 12,
  },
  itemIconBox: {
    width: 42,
    height: 42,
    borderRadius: 14,
    alignItems: "center",
    justifyContent: "center",
    flexShrink: 0,
  },
  itemMetaCol: {
    flex: 1,
    minWidth: 0,
    gap: 3,
  },
  itemTitle: {
    fontSize: 14.5,
    fontWeight: "600",
  },
  itemSub: {
    fontSize: 12,
  },
  itemActions: {
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
    flexShrink: 0,
  },
  copyBtn: {
    height: 36,
    paddingHorizontal: 13,
    borderRadius: 99,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "center",
    gap: 5,
    overflow: "hidden",
  },
  copyBtnText: {
    fontSize: 12.5,
    fontWeight: "600",
  },
  dismissBtn: {
    width: 36,
    height: 36,
    borderRadius: 18,
    alignItems: "center",
    justifyContent: "center",
    overflow: "hidden",
  },
});
