import { useEffect, useMemo, useRef, useState } from "react";
import {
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
  ArrowDown,
  Check,
  FileText,
  Folder,
  Image as ImageIcon,
  X,
} from "lucide-react-native";
import { useTranslation } from "react-i18next";

import { AppBottomSheet } from "@/components/ui";
import { buildDeviceNameMap } from "@/engine/mapper";
import { useEngineStore } from "@/engine/store";
import type { ReceivedContent } from "@/engine/types";
import { useTheme } from "@/hooks/useTheme";
import {
  acquireOperationsWatcher,
  formatBytesPair,
  formatTransferSpeed,
  useEngineOperationsStore,
  type EngineTransferItem,
  type TransferRoute,
} from "@/stores/engineOperationsStore";
import { alpha } from "@/theme";
import type { ClipboardItem } from "@/types/clipboard";
import { formatFileSize } from "@/utils";
import { formatRelativeTime } from "@/utils/displayKind";

type ReceivedContentKind = "file" | "image" | "text" | "other";

interface ReceiveActivityRow {
  key: string;
  source: "transfer" | "receipt";
  id: string;
  historyId?: string;
  kind: ReceivedContentKind;
  title: string;
  sender: string;
  route: TransferRoute;
  status: "receiving" | "applying" | "done" | "failed";
  pct: number;
  subtitle: string;
  timestampMs: number;
  clearable: boolean;
}

function resolveReceiptKind(entry: ReceivedContent): ReceivedContentKind {
  const parts = entry.content?.parts ?? [];
  if (parts.some((p) => p.kind === "file")) return "file";
  if (parts.some((p) => p.mime?.startsWith("image/"))) return "image";
  if (parts.some((p) => p.mime === "text/plain" || p.mime === "text/html")) return "text";
  return "other";
}

function resolveTransferKind(item: EngineTransferItem): ReceivedContentKind {
  if (item.contentKind === "file" || item.contentKind === "files" || item.fileCount > 0) return "file";
  if (item.contentKind === "image") return "image";
  if (item.contentKind === "text") return "text";
  return "other";
}

function describeReceiptTitle(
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

function describeTransferTitle(
  item: EngineTransferItem,
  recordMap: Map<string, ClipboardItem>,
  t: (key: string, opts?: Record<string, unknown>) => string,
): string {
  if (item.historyId) {
    const rec = recordMap.get(item.historyId);
    if (rec) {
      return rec.dataName || rec.text?.trim().slice(0, 48) || t("history:receiveQueue.clipboardContent");
    }
  }
  if (item.fileCount > 1) {
    return t("history:receiveQueue.filesCount", { count: item.fileCount });
  }
  if (item.contentKind === "image") return t("history:receiveQueue.imageContent");
  if (item.contentKind === "file" || item.contentKind === "files") return t("history:kind.file");
  if (item.contentKind === "text") return t("history:receiveQueue.textContent");
  return t("history:receiveQueue.clipboardContent");
}

function normalizeDeliveryRoute(mode?: string): TransferRoute {
  if (mode === "lan_direct" || mode === "p2p" || mode === "relay" || mode === "hybrid") {
    return mode;
  }
  return "";
}

/**
 * Android / cross-platform Receive Activity sheet — Proposal A (Minimalist Status Stream):
 * - Pure read-only status viewer aligned with iOS (`ReceiveResultsSheet.ios.tsx`):
 *   no redundant per-row Copy buttons and no duplicate Auto-Apply toggle (already in Settings).
 * - Fixed-height detent (`fixedHeightRatio={0.44}`) so transitions across active transfers,
 *   completed items, failed receives, and cleared empty states stay locked at 0px vertical shift.
 * - In-flight receives use full-card soft progress fill + right percentage; completed items show
 *   a read-only status pill and open their history detail on tap when available.
 */
export function ReceiveResultsSheet({
  visible,
  onClose,
  onSelectItem,
}: {
  visible: boolean;
  onClose: () => void;
  onSelectItem?: (item: ClipboardItem) => void;
}) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const colors = theme.colors;
  const received = useEngineStore((s) => s.received);
  const devices = useEngineStore((s) => s.devices);
  const records = useEngineStore((s) => s.records);
  const transfers = useEngineOperationsStore((s) => s.transfers);
  const dismissTransfer = useEngineOperationsStore((s) => s.dismissTransfer);

  const [clearing, setClearing] = useState(false);
  const hadItemsWhileOpen = useRef(false);

  useEffect(() => {
    if (!visible) return;
    return acquireOperationsWatcher();
  }, [visible]);

  const deviceNames = useMemo(() => buildDeviceNameMap(devices), [devices]);
  const recordMap = useMemo(() => new Map(records.map((r) => [r.profileHash, r])), [records]);

  const rows = useMemo<ReceiveActivityRow[]>(() => {
    const deviceLabel = (peerId?: string, fallback?: string) => {
      if (peerId) return deviceNames.get(peerId) ?? peerId.slice(0, 8);
      return fallback || t("history:receiveQueue.remoteDevice");
    };

    const out: ReceiveActivityRow[] = [];
    const seenHistoryIds = new Set<string>();
    const seenIds = new Set<string>();

    const receiveTransfers = transfers.filter((item) => item.direction === "receive");
    for (const item of receiveTransfers) {
      if (item.phase === "discarded") continue;
      seenIds.add(item.id);
      if (item.historyId) seenHistoryIds.add(item.historyId);

      const sender = deviceLabel(item.peerId);
      const pct = Math.round(item.progress * 100);
      const bytesText = formatBytesPair(item.bytesTransferred, item.totalBytes);
      const speedText = formatTransferSpeed(item.speedBps);

      let status: ReceiveActivityRow["status"] = "done";
      let subtitle = t("history:receiveQueue.fromSender", {
        sender,
        time: formatRelativeTime(item.updatedAtMs),
      });

      if (item.phase === "active") {
        status = "receiving";
        const fromLabel = t("home:detail.fromDevice", { device: sender });
        subtitle = [fromLabel, bytesText, speedText].filter(Boolean).join(" · ");
      } else if (item.phase === "failed") {
        status = "failed";
        const reason = item.errorMessage || t("history:receiveQueue.state.failed");
        subtitle = `${sender} · ${reason}`;
      } else if (item.totalBytes > 0) {
        subtitle = `${subtitle} · ${formatFileSize(item.totalBytes)}`;
      }

      out.push({
        key: `tx:${item.id}`,
        source: "transfer",
        id: item.id,
        historyId: item.historyId,
        kind: resolveTransferKind(item),
        title: describeTransferTitle(item, recordMap, t),
        sender,
        route: item.route,
        status,
        pct,
        subtitle,
        timestampMs: item.updatedAtMs,
        clearable: item.phase !== "active",
      });
    }

    for (const entry of received) {
      if (seenIds.has(entry.receipt_id)) continue;
      if (entry.history_id && seenHistoryIds.has(entry.history_id)) continue;

      const sender = deviceLabel(entry.peer_id, entry.channel_id);
      const isFailed = entry.apply_state === "failed";
      const isApplying = entry.apply_state === "applying";
      const sizeSuffix = entry.content?.total_size
        ? ` · ${formatFileSize(entry.content.total_size)}`
        : "";
      const baseMeta = t("history:receiveQueue.fromSender", {
        sender,
        time: formatRelativeTime(entry.received_at_ms),
      });
      const subtitle = isFailed
        ? `${sender} · ${t("history:receiveQueue.state.failed")}`
        : `${baseMeta}${sizeSuffix}`;

      out.push({
        key: `rcpt:${entry.receipt_id}`,
        source: "receipt",
        id: entry.receipt_id,
        historyId: entry.history_id,
        kind: resolveReceiptKind(entry),
        title: describeReceiptTitle(entry, t),
        sender,
        route: normalizeDeliveryRoute(entry.delivery_mode),
        status: isFailed ? "failed" : isApplying ? "applying" : "done",
        pct: 100,
        subtitle,
        timestampMs: entry.received_at_ms,
        clearable: true,
      });
    }

    out.sort((a, b) => {
      if (a.status === "receiving" && b.status !== "receiving") return -1;
      if (b.status === "receiving" && a.status !== "receiving") return 1;
      return b.timestampMs - a.timestampMs;
    });

    return out;
  }, [transfers, received, deviceNames, recordMap, t]);

  useEffect(() => {
    if (!visible) {
      hadItemsWhileOpen.current = false;
      return;
    }
    if (rows.length > 0) {
      hadItemsWhileOpen.current = true;
    }
  }, [visible, rows.length]);

  const clearableRows = useMemo(() => rows.filter((r) => r.clearable), [rows]);

  const handleClearAll = async () => {
    if (clearing || clearableRows.length === 0) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    setClearing(true);
    try {
      for (const row of clearableRows) {
        if (row.source === "transfer") {
          dismissTransfer(row.id);
        } else {
          await useEngineStore.getState().dismissReceived(row.id);
        }
      }
    } catch (err) {
      Alert.alert(
        t("history:receiveQueue.clearAll"),
        err instanceof Error ? err.message : t("shell:unavailable"),
      );
    } finally {
      setClearing(false);
    }
  };

  const routeBadge = (route: TransferRoute) => {
    if (route === "lan_direct") {
      return {
        label: t("history:receiveQueue.routeLan"),
        bg: colors.successContainer,
        fg: colors.onSuccessContainer,
      };
    }
    if (route === "relay" || route === "hybrid") {
      return {
        label: route === "hybrid" ? "Hybrid" : t("history:receiveQueue.routeRelay"),
        bg: colors.infoContainer,
        fg: colors.onInfoContainer,
      };
    }
    if (route === "p2p") {
      return {
        label: "P2P",
        bg: colors.accentContainer,
        fg: colors.onAccentContainer,
      };
    }
    return null;
  };

  return (
    <AppBottomSheet
      visible={visible}
      onDismiss={onClose}
      containerColor={colors.surfaceLow}
      fixedHeightRatio={0.44}
    >
      <View style={styles.container}>
        {/* M3 Header Row (fixed 36dp height: title + tabular count pill + Clear + circular close) */}
        <View style={styles.headerRow}>
          <View style={styles.headerTitleGroup}>
            <Text
              accessibilityRole="header"
              numberOfLines={1}
              style={[styles.headerTitle, { color: colors.textPrimary }]}
            >
              {t("history:receiveQueue.activityTitle")}
            </Text>
            <View
              style={[
                styles.countPill,
                {
                  backgroundColor:
                    rows.length > 0 ? colors.accentContainer : colors.surfaceHigh,
                },
              ]}
            >
              <Text
                style={[
                  styles.countPillText,
                  {
                    color:
                      rows.length > 0 ? colors.onAccentContainer : colors.textSecondary,
                  },
                ]}
              >
                {rows.length}
              </Text>
            </View>
          </View>

          <View style={styles.headerRight}>
            {clearableRows.length > 0 ? (
              <Pressable
                testID="receive-clear-all"
                accessibilityRole="button"
                disabled={clearing}
                hitSlop={6}
                onPress={() => void handleClearAll()}
                android_ripple={{ color: colors.fillTertiary as string, borderless: true }}
                style={[styles.clearBtn, { opacity: clearing ? 0.45 : 1 }]}
              >
                <Text
                  numberOfLines={1}
                  style={[styles.clearBtnText, { color: colors.textSecondary }]}
                >
                  {t("history:receiveQueue.clearAll")}
                </Text>
              </Pressable>
            ) : null}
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
        </View>

        {/* Minimalist Receive Activity Viewport (flex: 1 — 0px top anchor across states) */}
        <View style={styles.body}>
          {rows.length === 0 ? (
            <View
              testID="receive-results-empty"
              style={[styles.emptyCard, { backgroundColor: colors.surfaceLowest }]}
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
                    size={21}
                    color={colors.onSuccessContainer as string}
                    strokeWidth={2.5}
                  />
                ) : (
                  <ArrowDown
                    size={21}
                    color={colors.textSecondary as string}
                    strokeWidth={2.2}
                  />
                )}
              </View>
              <Text
                numberOfLines={1}
                style={[styles.emptyTitle, { color: colors.textPrimary }]}
              >
                {t("history:receiveQueue.activityEmpty")}
              </Text>
              <Text
                numberOfLines={2}
                style={[styles.emptySub, { color: colors.textSecondary }]}
              >
                {t("history:receiveQueue.activityEmptySub")}
              </Text>
            </View>
          ) : (
            <ScrollView
              style={styles.listScroll}
              contentContainerStyle={styles.listContent}
              showsVerticalScrollIndicator={false}
            >
              {rows.map((row) => {
                const isLive = row.status === "receiving";
                const isFailed = row.status === "failed";
                const isApplying = row.status === "applying";
                const badge = routeBadge(row.route);
                const linkedRecord =
                  row.historyId && row.status === "done"
                    ? recordMap.get(row.historyId)
                    : undefined;
                const canOpenDetail = Boolean(linkedRecord && onSelectItem);

                const iconBg: ColorValue = isFailed
                  ? colors.errorContainer
                  : isLive
                    ? colors.accentContainer
                    : colors.successContainer;
                const iconFg = (
                  isFailed
                    ? colors.onErrorContainer
                    : isLive
                      ? colors.onAccentContainer
                      : colors.onSuccessContainer
                ) as string;

                return (
                  <Pressable
                    key={row.key}
                    testID={`receive-item-${row.id}`}
                    disabled={!canOpenDetail}
                    onPress={() => {
                      if (!linkedRecord || !onSelectItem) return;
                      void Haptics.selectionAsync().catch(() => {});
                      onSelectItem(linkedRecord);
                    }}
                    android_ripple={
                      canOpenDetail ? { color: colors.fillTertiary as string } : undefined
                    }
                    style={[styles.itemCard, { backgroundColor: colors.surfaceLowest }]}
                  >
                    {isLive ? (
                      <View style={styles.progressBg} pointerEvents="none">
                        <View
                          style={[
                            styles.progressFill,
                            {
                              width: `${Math.max(6, row.pct)}%`,
                              backgroundColor: alpha(
                                colors.accent,
                                theme.isDark ? 0.18 : 0.12,
                              ),
                            },
                          ]}
                        />
                      </View>
                    ) : null}

                    <View style={styles.itemInner}>
                      <View style={[styles.itemIconBox, { backgroundColor: iconBg }]}>
                        {isFailed ? (
                          <AlertCircle size={18} color={iconFg} strokeWidth={2.2} />
                        ) : row.kind === "image" ? (
                          <ImageIcon size={18} color={iconFg} />
                        ) : row.kind === "file" ? (
                          <Folder size={18} color={iconFg} />
                        ) : (
                          <FileText size={18} color={iconFg} />
                        )}
                      </View>

                      <View style={styles.itemMetaCol}>
                        <View style={styles.itemTitleRow}>
                          <Text
                            numberOfLines={1}
                            style={[styles.itemTitle, { color: colors.textPrimary }]}
                          >
                            {row.title}
                          </Text>
                          {badge ? (
                            <View style={[styles.routeTag, { backgroundColor: badge.bg }]}>
                              <Text
                                numberOfLines={1}
                                style={[styles.routeTagText, { color: badge.fg }]}
                              >
                                {badge.label}
                              </Text>
                            </View>
                          ) : null}
                        </View>
                        <Text
                          numberOfLines={1}
                          style={[
                            styles.itemSub,
                            { color: isFailed ? colors.error : colors.textSecondary },
                          ]}
                        >
                          {row.subtitle}
                        </Text>
                      </View>

                      <View style={styles.itemRight}>
                        {isLive ? (
                          <Text style={[styles.pctText, { color: colors.accent }]}>
                            {row.pct}%
                          </Text>
                        ) : isFailed ? (
                          <View
                            style={[
                              styles.statusPill,
                              { backgroundColor: colors.errorContainer },
                            ]}
                          >
                            <Text
                              numberOfLines={1}
                              style={[
                                styles.statusPillText,
                                { color: colors.onErrorContainer },
                              ]}
                            >
                              {t("history:receiveQueue.failedBadge")}
                            </Text>
                          </View>
                        ) : isApplying ? (
                          <View
                            style={[
                              styles.statusPill,
                              { backgroundColor: colors.accentContainer },
                            ]}
                          >
                            <Text
                              numberOfLines={1}
                              style={[
                                styles.statusPillText,
                                { color: colors.onAccentContainer },
                              ]}
                            >
                              {t("history:receiveQueue.state.applying")}
                            </Text>
                          </View>
                        ) : (
                          <View
                            style={[
                              styles.statusPill,
                              { backgroundColor: colors.successContainer },
                            ]}
                          >
                            <Check
                              size={12}
                              color={colors.onSuccessContainer as string}
                              strokeWidth={2.7}
                            />
                            <Text
                              numberOfLines={1}
                              style={[
                                styles.statusPillText,
                                { color: colors.onSuccessContainer },
                              ]}
                            >
                              {t("history:receiveQueue.receivedBadge")}
                            </Text>
                          </View>
                        )}
                      </View>
                    </View>
                  </Pressable>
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
    fontSize: 20,
    fontWeight: "600",
    flexShrink: 1,
  },
  countPill: {
    height: 22,
    minWidth: 22,
    paddingHorizontal: 7,
    borderRadius: 99,
    alignItems: "center",
    justifyContent: "center",
    flexShrink: 0,
  },
  countPillText: {
    fontSize: 11.5,
    fontWeight: "700",
    fontVariant: ["tabular-nums"],
  },
  headerRight: {
    flexDirection: "row",
    alignItems: "center",
    gap: 4,
    flexShrink: 0,
  },
  clearBtn: {
    height: 32,
    paddingHorizontal: 10,
    borderRadius: 99,
    alignItems: "center",
    justifyContent: "center",
  },
  clearBtnText: {
    fontSize: 12.5,
    fontWeight: "600",
  },
  closeBtn: {
    width: 36,
    height: 36,
    borderRadius: 18,
    alignItems: "center",
    justifyContent: "center",
    flexShrink: 0,
  },
  body: {
    flex: 1,
    minHeight: 0,
  },
  emptyCard: {
    flex: 1,
    borderRadius: 20,
    alignItems: "center",
    justifyContent: "center",
    paddingHorizontal: 24,
    gap: 7,
  },
  emptyIconCircle: {
    width: 44,
    height: 44,
    borderRadius: 22,
    alignItems: "center",
    justifyContent: "center",
    marginBottom: 2,
  },
  emptyTitle: {
    fontSize: 14.5,
    fontWeight: "600",
    textAlign: "center",
  },
  emptySub: {
    fontSize: 12,
    lineHeight: 18,
    textAlign: "center",
    maxWidth: 260,
  },
  listScroll: {
    flex: 1,
  },
  listContent: {
    gap: 9,
    paddingBottom: 4,
  },
  itemCard: {
    minHeight: 68,
    borderRadius: 18,
    overflow: "hidden",
  },
  progressBg: {
    position: "absolute",
    top: 0,
    right: 0,
    bottom: 0,
    left: 0,
  },
  progressFill: {
    position: "absolute",
    top: 0,
    bottom: 0,
    left: 0,
  },
  itemInner: {
    paddingHorizontal: 12,
    paddingVertical: 11,
    flexDirection: "row",
    alignItems: "center",
    gap: 11,
  },
  itemIconBox: {
    width: 38,
    height: 38,
    borderRadius: 13,
    alignItems: "center",
    justifyContent: "center",
    flexShrink: 0,
  },
  itemMetaCol: {
    flex: 1,
    minWidth: 0,
    gap: 2,
  },
  itemTitleRow: {
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
  },
  itemTitle: {
    fontSize: 14,
    fontWeight: "600",
    flexShrink: 1,
  },
  routeTag: {
    paddingHorizontal: 6,
    paddingVertical: 1.5,
    borderRadius: 5,
    flexShrink: 0,
  },
  routeTagText: {
    fontSize: 10.5,
    fontWeight: "700",
  },
  itemSub: {
    fontSize: 12,
    fontVariant: ["tabular-nums"],
  },
  itemRight: {
    flexShrink: 0,
    alignItems: "flex-end",
    justifyContent: "center",
  },
  pctText: {
    fontSize: 13.5,
    fontWeight: "700",
    fontVariant: ["tabular-nums"],
  },
  statusPill: {
    flexDirection: "row",
    alignItems: "center",
    gap: 4,
    paddingHorizontal: 9,
    paddingVertical: 4,
    borderRadius: 99,
  },
  statusPillText: {
    fontSize: 11.5,
    fontWeight: "600",
  },
});
