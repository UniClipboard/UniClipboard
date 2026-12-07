import { useCallback, useEffect, useState } from "react";
import { Alert } from "react-native";
import { useTranslation } from "react-i18next";
import { parseEngineError, unicEngineNative } from "@/engine/nativeModule";
import { useEngineStore } from "@/engine/store";
import type { EngineOperation } from "@/engine/types";
import { recordSendDeviceUsage } from "./sendDeviceUsage";
import type { SendSession } from "./sendSession";

export type HistorySendPhase =
  | "idle"
  | "preparing"
  | "queued"
  | "sending"
  | "confirming"
  | "relay_stored"
  | "success"
  | "failed"
  | "unconfirmed";

type DeviceSendSlot = {
  opID?: string;
  submitting: boolean;
  unconfirmed: boolean;
};

const ACTIVE_PHASES = new Set<HistorySendPhase>(["preparing", "queued", "sending", "confirming"]);
const TERMINAL_OP_PHASES = new Set(["completed", "succeeded", "failed"]);

function clampProgress(value: number): number {
  if (!Number.isFinite(value)) return 0;
  return Math.max(0, Math.min(1, value));
}

function isTerminalOperation(op?: EngineOperation): boolean {
  return Boolean(op && TERMINAL_OP_PHASES.has(op.phase));
}

export function useHistorySend(visible: boolean, sendSession?: SendSession, historyID?: string) {
  const { t } = useTranslation();
  const [slots, setSlots] = useState<Record<string, DeviceSendSlot>>({});
  const [operations, setOperations] = useState<Record<string, EngineOperation>>({});

  useEffect(() => {
    if (visible) return;
    setSlots({});
    setOperations({});
  }, [visible]);

  const activeOpIDs = Array.from(
    new Set(
      Object.values(slots)
        .filter((slot) => slot.opID && !slot.unconfirmed && !isTerminalOperation(operations[slot.opID]))
        .map((slot) => slot.opID as string),
    ),
  );
  const activeKey = activeOpIDs.join(",");

  useEffect(() => {
    if (!visible || activeOpIDs.length === 0) return;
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
              setOperations((prev) => ({ ...prev, [opID]: next }));
              if (!isTerminalOperation(next)) {
                anyPending = true;
              }
            } catch {
              if (cancelled) return;
              setSlots((prev) => {
                const updated: Record<string, DeviceSendSlot> = { ...prev };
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
  }, [visible, activeKey]);

  const phaseFor = useCallback(
    (id: string): HistorySendPhase => {
      const slot = slots[id];
      if (!slot) return "idle";
      if (slot.unconfirmed) return "unconfirmed";
      const op = slot.opID ? operations[slot.opID] : undefined;
      const targets =
        op?.targets?.filter((target) => target.peer_id === id || target.target_id === id) ?? [];
      const sentTargets = targets.filter((target) => target.state === "sent");
      if (sentTargets.length > 0) {
        if (sentTargets.every((target) => target.receipt_stage === "relay_stored")) {
          return "relay_stored";
        }
        return "success";
      }
      const sendingTargets = targets.filter((target) => target.state === "sending");
      if (sendingTargets.length > 0) {
        if (sendingTargets.some((target) => target.receipt_stage === "local_written")) {
          return "confirming";
        }
        return "sending";
      }
      if (targets.some((target) => target.state === "queued")) return "queued";
      if (targets.some((target) => target.state === "failed" || target.state === "discarded")) {
        return "failed";
      }
      if (isTerminalOperation(op)) return "failed";
      if (slot.opID) return "queued";
      if (slot.submitting) return "preparing";
      return "idle";
    },
    [slots, operations],
  );

  const progressFor = useCallback(
    (id: string): number => {
      const phase = phaseFor(id);
      if (phase === "idle") return 0;
      if (phase === "success" || phase === "relay_stored" || phase === "failed") return 1;
      if (phase === "confirming") return 0.92;
      if (phase === "preparing") return 0.08;

      const slot = slots[id];
      const op = slot?.opID ? operations[slot.opID] : undefined;
      const targets =
        op?.targets?.filter((target) => target.peer_id === id || target.target_id === id) ?? [];
      let totalBytes = 0;
      let sentBytes = 0;
      for (const target of targets) {
        if (target.progress && target.progress.total_bytes > 0) {
          totalBytes += target.progress.total_bytes;
          sentBytes += Math.min(target.progress.bytes_sent, target.progress.total_bytes);
        }
      }
      if (totalBytes > 0) {
        // Reserve the final 8% for receipt confirmation so the ring doesn't freeze at 100%.
        return clampProgress(0.08 + (sentBytes / totalBytes) * 0.84);
      }
      return phase === "sending" ? 0.45 : 0.14;
    },
    [phaseFor, slots, operations],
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

  const isDeviceBusy = useCallback(
    (id: string): boolean => ACTIVE_PHASES.has(phaseFor(id)),
    [phaseFor],
  );

  const trackOperation = useCallback((opID: string, deviceIds: string[]) => {
    if (!opID || deviceIds.length === 0) return;
    setSlots((prev) => {
      const next = { ...prev };
      for (const id of deviceIds) {
        next[id] = { opID, submitting: false, unconfirmed: false };
      }
      return next;
    });
  }, []);

  const send = useCallback(
    async (deviceIds: string[]) => {
      if (!sendSession || sendSession.closed || !historyID || deviceIds.length === 0) return;
      const eligible = deviceIds.filter((id) => !ACTIVE_PHASES.has(phaseFor(id)));
      if (eligible.length === 0) return;

      const showSizeLimit = () =>
        Alert.alert(t("share:send.sizeLimitTitle"), t("share:send.sizeLimitMessage"));

      setSlots((prev) => {
        const next = { ...prev };
        for (const id of eligible) {
          next[id] = { submitting: true, unconfirmed: false };
        }
        return next;
      });

      try {
        const result = await sendSession.run((id) =>
          useEngineStore.getState().resendHistoryItem(historyID, eligible, id),
        );
        if (!result || sendSession.closed) return;
        const opID = result.sync_disposition === "queued" ? result.operation_id : undefined;
        if (opID) {
          recordSendDeviceUsage(eligible);
          setSlots((prev) => {
            const next = { ...prev };
            for (const id of eligible) {
              next[id] = { opID, submitting: false, unconfirmed: false };
            }
            return next;
          });
        } else {
          setSlots((prev) => {
            const next = { ...prev };
            for (const id of eligible) {
              delete next[id];
            }
            return next;
          });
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
        if (sendSession.closed) return;
        setSlots((prev) => {
          const next = { ...prev };
          for (const id of eligible) {
            delete next[id];
          }
          return next;
        });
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
    },
    [historyID, phaseFor, sendSession, t],
  );

  const trackedIds = Object.keys(slots);
  const busy = trackedIds.some((id) => ACTIVE_PHASES.has(phaseFor(id)));
  const done =
    trackedIds.length > 0 &&
    !busy &&
    trackedIds.every((id) => {
      const p = phaseFor(id);
      return p === "success" || p === "relay_stored" || p === "failed" || p === "unconfirmed";
    });
  const anyQueued = trackedIds.some((id) => phaseFor(id) === "queued");
  const waitingLabel = anyQueued ? t("share:send.targetState.queued") : t("share:send.sending");

  return {
    send,
    trackOperation,
    busy,
    done,
    phaseFor,
    progressFor,
    routeFor,
    isDeviceBusy,
    waitingLabel,
  };
}
