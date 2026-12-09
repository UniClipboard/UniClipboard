import { useCallback, useEffect, useState } from "react";
import { Alert } from "react-native";
import { useTranslation } from "react-i18next";
import { parseEngineError, unicEngineNative } from "@/engine/nativeModule";
import { useEngineStore } from "@/engine/store";
import type { EngineOperation } from "@/engine/types";
import {
  ACTIVE_TRANSFER_PHASES,
  derivePeerPhase,
  derivePeerProgress,
  isTerminalOperation,
  useTransferProgressStore,
  type TransferContentKind,
  type TransferDeviceSlot,
  type TransferPhase,
} from "@/stores/transferProgressStore";
import type { ClipboardItem } from "@/types/clipboard";
import { recordSendDeviceUsage } from "./sendDeviceUsage";
import { SendSession } from "./sendSession";

export type HistorySendPhase = TransferPhase;

export interface UseHistorySendOptions {
  /** Persist & sync transfer state in the global background transfer store (Android FAB handoff). */
  handoffToStore?: boolean;
  item?: ClipboardItem | null;
  draftText?: string | null;
  fallbackTitle?: string;
}

function resolveTransferKind(item?: ClipboardItem | null): TransferContentKind {
  if (!item) return "Text";
  if (item.type === "Image" || item.type === "File" || item.type === "Group") {
    return item.type;
  }
  return "Text";
}

export function useHistorySend(
  visible: boolean,
  sendSession?: SendSession,
  historyID?: string,
  options?: UseHistorySendOptions,
) {
  const { t } = useTranslation();
  const handoffToStore = Boolean(options?.handoffToStore);
  const storeJob = useTransferProgressStore((s) => (handoffToStore ? s.job : null));
  const [localSlots, setLocalSlots] = useState<Record<string, TransferDeviceSlot>>({});
  const [localOperations, setLocalOperations] = useState<Record<string, EngineOperation>>({});

  const storeMatchesCurrent = Boolean(
    handoffToStore &&
      storeJob &&
      ((sendSession && storeJob.sendSession === sendSession) ||
        (historyID && storeJob.item?.profileHash === historyID)),
  );
  const slots = storeMatchesCurrent && storeJob ? storeJob.slots : localSlots;
  const operations = storeMatchesCurrent && storeJob ? storeJob.operations : localOperations;

  useEffect(() => {
    if (visible) return;
    if (!handoffToStore) {
      for (const slot of Object.values(localSlots)) {
        if (slot.session && slot.session !== sendSession && !slot.session.closed) {
          void slot.session.cancel().catch(() => {});
        }
      }
    }
    setLocalSlots({});
    setLocalOperations({});
  }, [visible]);

  const activeOpIDs = handoffToStore
    ? []
    : Array.from(
        new Set(
          Object.values(localSlots)
            .filter(
              (slot) =>
                slot.opID && !slot.unconfirmed && !isTerminalOperation(localOperations[slot.opID]),
            )
            .map((slot) => slot.opID as string),
        ),
      );
  const activeKey = activeOpIDs.join(",");

  useEffect(() => {
    if (handoffToStore || !visible || activeOpIDs.length === 0) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let inFlight = false;
    let pendingRefresh = false;

    const refreshAll = async () => {
      if (cancelled) return;
      if (inFlight) {
        pendingRefresh = true;
        return;
      }
      inFlight = true;
      try {
        const currentOpIDs = activeKey.split(",").filter(Boolean);
        let anyPending = false;
        await Promise.all(
          currentOpIDs.map(async (opID) => {
            try {
              const next = await unicEngineNative.getOperation(opID);
              if (cancelled) return;
              setLocalOperations((prev) => ({ ...prev, [opID]: next }));
              if (!isTerminalOperation(next)) {
                anyPending = true;
              }
            } catch {
              if (cancelled) return;
              setLocalSlots((prev) => {
                const updated: Record<string, TransferDeviceSlot> = { ...prev };
                for (const [devID, slot] of Object.entries(prev)) {
                  if (slot.opID === opID) {
                    updated[devID] = { ...slot, unconfirmed: true, submitting: false };
                  }
                }
                return updated;
              });
            }
          }),
        );
        if (!cancelled && anyPending) {
          timer = setTimeout(() => void refreshAll(), 150);
        }
      } finally {
        inFlight = false;
        if (!cancelled && pendingRefresh) {
          pendingRefresh = false;
          void refreshAll();
        }
      }
    };

    const sub = unicEngineNative.addEventListener((eventJSON) => {
      if (cancelled) return;
      try {
        const ev = JSON.parse(eventJSON) as { kind?: string };
        if (ev.kind === "operations") {
          clearTimeout(timer);
          void refreshAll();
        }
      } catch {
        // Ignore malformed event payloads; fallback polling still refreshes.
      }
    });

    void refreshAll();
    return () => {
      cancelled = true;
      clearTimeout(timer);
      sub.remove();
    };
  }, [handoffToStore, visible, activeKey]);

  const phaseFor = useCallback(
    (id: string): HistorySendPhase => derivePeerPhase(id, slots[id], operations),
    [slots, operations],
  );

  const progressFor = useCallback(
    (id: string): number => derivePeerProgress(id, slots[id], operations),
    [slots, operations],
  );

  const routeFor = useCallback(
    (id: string): string | undefined => {
      const slot = slots[id];
      const op = slot?.opID ? operations[slot.opID] : undefined;
      const target = op?.targets?.find((entry) => entry.peer_id === id || entry.target_id === id);
      return target?.transport_route;
    },
    [slots, operations],
  );

  const errorCodeFor = useCallback(
    (id: string): string | undefined => {
      const slot = slots[id];
      const op = slot?.opID ? operations[slot.opID] : undefined;
      return op?.targets?.find((entry) => entry.peer_id === id || entry.target_id === id)?.error?.code;
    },
    [slots, operations],
  );

  const isDeviceBusy = useCallback(
    (id: string): boolean => ACTIVE_TRANSFER_PHASES.has(phaseFor(id)),
    [phaseFor],
  );

  const itemRef = options?.item ?? undefined;
  const draftTextRef = options?.draftText ?? undefined;
  const fallbackTitleRef = options?.fallbackTitle;

  const resolveMeta = useCallback(() => {
    const title =
      itemRef?.dataName ||
      itemRef?.text?.trim() ||
      draftTextRef?.trim() ||
      fallbackTitleRef ||
      t("home:detail.sendTo");
    return {
      title,
      kind: resolveTransferKind(itemRef),
      size: itemRef?.size,
      item: itemRef,
      draftText: draftTextRef,
      sendSession,
    };
  }, [draftTextRef, fallbackTitleRef, itemRef, sendSession, t]);

  const trackOperation = useCallback(
    (opID: string, deviceIds: string[], kindOverride?: TransferContentKind) => {
      if (!opID || deviceIds.length === 0) return;
      if (handoffToStore) {
        const meta = resolveMeta();
        useTransferProgressStore.getState().trackOperation({
          ...meta,
          kind: kindOverride ?? meta.kind,
          opID,
          deviceIds,
        });
        return;
      }
      setLocalSlots((prev) => {
        const next = { ...prev };
        for (const id of deviceIds) {
          next[id] = { opID, submitting: false, unconfirmed: false };
        }
        return next;
      });
    },
    [handoffToStore, resolveMeta],
  );

  const cancelDevice = useCallback(
    async (deviceId: string) => {
      if (handoffToStore) {
        await useTransferProgressStore.getState().cancelDevice(deviceId);
        return;
      }
      const slot = localSlots[deviceId];
      setLocalSlots((prev) => {
        if (!prev[deviceId]) return prev;
        const next = { ...prev };
        delete next[deviceId];
        return next;
      });
      if (slot?.session && !slot.session.closed) {
        await slot.session.cancel().catch(() => {});
      }
    },
    [handoffToStore, localSlots],
  );

  const send = useCallback(
    async (deviceIds: string[]) => {
      if (!sendSession || sendSession.closed || !historyID || deviceIds.length === 0) return;
      const eligible = deviceIds.filter((id) => !ACTIVE_TRANSFER_PHASES.has(phaseFor(id)));
      if (eligible.length === 0) return;

      const showSizeLimit = () =>
        Alert.alert(t("share:send.sizeLimitTitle"), t("share:send.sizeLimitMessage"));

      let alerted = false;
      await Promise.all(
        eligible.map(async (deviceId) => {
          const deviceSession = new SendSession();
          if (handoffToStore) {
            useTransferProgressStore.getState().beginSubmitting({
              ...resolveMeta(),
              deviceIds: [deviceId],
              deviceSession,
            });
          } else {
            setLocalSlots((prev) => ({
              ...prev,
              [deviceId]: { submitting: true, unconfirmed: false, session: deviceSession },
            }));
          }

          try {
            const result = await deviceSession.run((id) =>
              useEngineStore.getState().resendHistoryItem(historyID, [deviceId], id),
            );
            if (!result || deviceSession.closed || sendSession.closed) return;
            const opID = result.sync_disposition === "queued" ? result.operation_id : undefined;
            if (opID) {
              recordSendDeviceUsage([deviceId]);
              if (handoffToStore) {
                useTransferProgressStore.getState().trackOperation({
                  ...resolveMeta(),
                  opID,
                  deviceIds: [deviceId],
                  deviceSession,
                });
              } else {
                setLocalSlots((prev) => ({
                  ...prev,
                  [deviceId]: { opID, submitting: false, unconfirmed: false, session: deviceSession },
                }));
              }
            } else {
              if (handoffToStore) {
                useTransferProgressStore.getState().clearSubmitting([deviceId]);
              } else {
                setLocalSlots((prev) => {
                  const next = { ...prev };
                  delete next[deviceId];
                  return next;
                });
              }
              if (alerted) return;
              alerted = true;
              if (result.sync_error?.code === "limit_exceeded") {
                showSizeLimit();
                return;
              }
              const detail =
                result.sync_disposition === "no_targets"
                  ? t("share:send.offline")
                  : result.sync_disposition === "disabled"
                    ? t("settings:live.status.sync_disabled")
                    : undefined;
              Alert.alert(t("share:send.notStarted"), detail);
            }
          } catch (error) {
            if (deviceSession.closed || sendSession.closed) return;
            if (handoffToStore) {
              useTransferProgressStore.getState().clearSubmitting([deviceId]);
            } else {
              setLocalSlots((prev) => {
                const next = { ...prev };
                delete next[deviceId];
                return next;
              });
            }
            if (alerted) return;
            alerted = true;
            const { code } = parseEngineError(error);
            if (code === "limit_exceeded") {
              showSizeLimit();
              return;
            }
            Alert.alert(
              t("share:send.failed"),
              t(`errors:engine.${code}`, {
                defaultValue: t("errors:engine.internal"),
              }),
            );
          }
        }),
      );
    },
    [handoffToStore, historyID, phaseFor, resolveMeta, sendSession, t],
  );

  const trackedIds = Object.keys(slots);
  const busy = trackedIds.some((id) => ACTIVE_TRANSFER_PHASES.has(phaseFor(id)));
  const done =
    trackedIds.length > 0 &&
    !busy &&
    trackedIds.every((id) => {
      const p = phaseFor(id);
      return (
        p === "success" ||
        p === "relay_stored" ||
        p === "remote_discarded" ||
        p === "failed" ||
        p === "unconfirmed"
      );
    });
  const anyQueued = trackedIds.some((id) => phaseFor(id) === "queued");
  const waitingLabel = anyQueued ? t("share:send.targetState.queued") : t("share:send.sending");

  return {
    send,
    cancelDevice,
    trackOperation,
    busy,
    done,
    phaseFor,
    progressFor,
    routeFor,
    errorCodeFor,
    isDeviceBusy,
    waitingLabel,
  };
}
