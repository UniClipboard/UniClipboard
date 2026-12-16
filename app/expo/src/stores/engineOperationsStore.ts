import { create } from "zustand";
import { unicEngineNative } from "@/engine/nativeModule";
import type { EngineOperation } from "@/engine/types";
import { formatFileSize } from "@/utils";

export type TransferDirection = "send" | "receive";
export type TransferItemPhase = "active" | "done" | "relay_stored" | "failed" | "discarded";
export type TransferRoute = "p2p" | "relay" | "hybrid" | "lan_direct" | "";

export interface SendTargetView {
  peerId: string;
  state: "queued" | "sending" | "sent" | "discarded" | "failed" | "superseded" | "interrupted";
  receiptStage?: string;
  route: TransferRoute;
  bytesSent: number;
  totalBytes: number;
  progress: number;
}

export interface EngineTransferItem {
  id: string;
  direction: TransferDirection;
  phase: TransferItemPhase;
  progress: number;
  bytesTransferred: number;
  totalBytes: number;
  speedBps: number;
  etaSeconds: number | null;
  partIndex: number;
  partCount: number;
  fileCount: number;
  contentKind: string;
  historyId?: string;
  peerId?: string;
  route: TransferRoute;
  targets: SendTargetView[];
  createdAtMs: number;
  updatedAtMs: number;
  errorMessage?: string;
}

const ACTIVE_SEND_STATES = new Set(["queued", "sending"]);
const TERMINAL_OP_PHASES = new Set(["completed", "succeeded", "failed"]);
const ANTI_FLICKER_BYTES = 1024 * 1024; // 1 MiB
const ANTI_FLICKER_MS = 300;
const RECENT_RETENTION_MS = 5 * 60 * 1000;

interface SpeedSample {
  bytes: number;
  atMs: number;
  speedBps: number;
}

const speedSamples = new Map<string, SpeedSample>();

function clamp01(value: number): number {
  if (!Number.isFinite(value)) return 0;
  return Math.max(0, Math.min(1, value));
}

function normalizeRoute(route?: string): TransferRoute {
  if (route === "p2p" || route === "relay" || route === "hybrid" || route === "lan_direct") return route;
  return "";
}

export function aggregateSendRoute<T extends string>(routes: T[]): T | "hybrid" | "" {
  if (!routes.length || routes.some((route) => route === "")) return "";
  return routes.every((route) => route === routes[0]) ? routes[0] : "hybrid";
}

function updateSpeed(opId: string, bytes: number, nowMs: number, isActive: boolean): number {
  if (!isActive) {
    speedSamples.delete(opId);
    return 0;
  }
  const prev = speedSamples.get(opId);
  if (!prev) {
    speedSamples.set(opId, { bytes, atMs: nowMs, speedBps: 0 });
    return 0;
  }
  const dtMs = nowMs - prev.atMs;
  const dBytes = bytes - prev.bytes;
  if (dtMs >= 180 && dBytes >= 0) {
    const instant = (dBytes * 1000) / dtMs;
    const smoothed = prev.speedBps > 0 ? prev.speedBps * 0.65 + instant * 0.35 : instant;
    speedSamples.set(opId, { bytes, atMs: nowMs, speedBps: smoothed });
    return smoothed;
  }
  return prev.speedBps;
}

function deriveSendItem(op: EngineOperation, nowMs: number): EngineTransferItem | null {
  const rawTargets = op.targets ?? [];
  const targets: SendTargetView[] = rawTargets
    .filter((t) => Boolean(t.peer_id || t.target_id))
    .map((t) => {
      const total = t.progress?.total_bytes ?? 0;
      const sent = total > 0 ? Math.min(t.progress?.bytes_sent ?? 0, total) : 0;
      let progress = 0;
      if (t.state === "sent" || t.state === "discarded" || t.state === "failed") {
        progress = 1;
      } else if (total > 0) {
        progress = clamp01(sent / total);
      }
      return {
        peerId: (t.peer_id || t.target_id)!,
        state: t.state,
        receiptStage: t.receipt_stage,
        route: normalizeRoute(t.transport_route),
        bytesSent: sent,
        totalBytes: total,
        progress,
      };
    });

  const hasActiveTarget = targets.some((t) => ACTIVE_SEND_STATES.has(t.state));
  const isOpTerminal = TERMINAL_OP_PHASES.has(op.phase);
  const isActive = !isOpTerminal || hasActiveTarget;

  let phase: TransferItemPhase = "active";
  if (!isActive) {
    if (
      op.phase === "failed" ||
      targets.some((t) => t.state === "failed" || t.state === "interrupted")
    ) {
      phase = "failed";
    } else if (
      targets.length > 0 &&
      targets.every((t) => t.state === "sent" && t.receiptStage === "relay_stored")
    ) {
      phase = "relay_stored";
    } else if (targets.length > 0 && targets.every((t) => t.state === "discarded")) {
      phase = "discarded";
    } else {
      phase = "done";
    }
  }

  let totalBytes = 0;
  let bytesTransferred = 0;
  let partIndex = 0;
  let partCount = 0;
  for (const t of rawTargets) {
    if (t.progress && t.progress.total_bytes > 0) {
      totalBytes += t.progress.total_bytes;
      bytesTransferred += Math.min(t.progress.bytes_sent, t.progress.total_bytes);
      partIndex = Math.max(partIndex, t.progress.part_index ?? 0);
      partCount = Math.max(partCount, t.progress.part_count ?? 0);
    }
  }

  const progress =
    phase === "done" || phase === "relay_stored"
      ? 1
      : totalBytes > 0
        ? clamp01(bytesTransferred / totalBytes)
        : targets.length > 0
          ? clamp01(targets.reduce((sum, t) => sum + t.progress, 0) / targets.length)
          : isActive
            ? 0
            : 1;

  const route = aggregateSendRoute(targets.map((t) => t.route));

  const speedBps = updateSpeed(op.id, bytesTransferred, nowMs, phase === "active");
  const etaSeconds =
    phase === "active" && speedBps > 1024 && totalBytes > bytesTransferred
      ? Math.max(1, Math.ceil((totalBytes - bytesTransferred) / speedBps))
      : null;

  return {
    id: op.id,
    direction: "send",
    phase,
    progress,
    bytesTransferred,
    totalBytes,
    speedBps,
    etaSeconds,
    partIndex,
    partCount,
    fileCount: partCount,
    contentKind: "",
    historyId: op.history_id,
    peerId: targets[0]?.peerId,
    route,
    targets,
    createdAtMs: op.created_at_ms,
    updatedAtMs: op.updated_at_ms,
    errorMessage: op.error?.message,
  };
}

function deriveReceiveItem(op: EngineOperation, nowMs: number): EngineTransferItem | null {
  const recv = op.receive;
  if (!recv) return null;

  let phase: TransferItemPhase = "active";
  if (recv.state === "committed") phase = "done";
  else if (recv.state === "discarded") phase = "discarded";
  else if (recv.state === "failed" || op.phase === "failed") phase = "failed";

  const totalBytes = recv.progress?.total_bytes ?? 0;
  const bytesTransferred =
    totalBytes > 0
      ? Math.min(recv.progress?.bytes_received ?? 0, totalBytes)
      : recv.progress?.bytes_received ?? 0;

  const progress =
    phase === "done"
      ? 1
      : totalBytes > 0
        ? clamp01(bytesTransferred / totalBytes)
        : phase === "active"
          ? 0.12
          : 0;

  const speedBps = updateSpeed(op.id, bytesTransferred, nowMs, phase === "active");
  const etaSeconds =
    phase === "active" && speedBps > 1024 && totalBytes > bytesTransferred
      ? Math.max(1, Math.ceil((totalBytes - bytesTransferred) / speedBps))
      : null;

  const route = normalizeRoute(recv.transport_route) || (recv.backend_id?.includes("relay") ? "relay" : "p2p");

  return {
    id: op.id,
    direction: "receive",
    phase,
    progress,
    bytesTransferred,
    totalBytes,
    speedBps,
    etaSeconds,
    partIndex: recv.progress?.part_index ?? 0,
    partCount: recv.progress?.part_count ?? 0,
    fileCount: recv.file_count ?? 0,
    contentKind: recv.content_kind ?? "",
    historyId: op.history_id,
    peerId: recv.peer_id,
    route,
    targets: [],
    createdAtMs: op.created_at_ms,
    updatedAtMs: op.updated_at_ms,
    errorMessage: op.error?.message,
  };
}

/** Anti-flicker guard: skip transient tiny text transfers (< 1 MiB and < 300ms). */
export function shouldDisplayTransfer(item: EngineTransferItem, nowMs = Date.now()): boolean {
  if (item.phase === "failed") return true;
  if (item.phase !== "active") return false;
  if (item.totalBytes >= ANTI_FLICKER_BYTES) return true;
  return nowMs - item.createdAtMs >= ANTI_FLICKER_MS;
}

export function formatTransferSpeed(speedBps: number): string {
  if (!Number.isFinite(speedBps) || speedBps < 1024) return "";
  return `${formatFileSize(speedBps)}/s`;
}

export function formatBytesPair(transferred: number, total: number): string {
  if (total <= 0) return "";
  return `${formatFileSize(Math.min(transferred, total))} / ${formatFileSize(total)}`;
}

export function formatTransferEta(
  etaSeconds: number | null,
  t: (key: string, opts?: Record<string, unknown>) => string,
): string {
  if (etaSeconds == null || !Number.isFinite(etaSeconds) || etaSeconds < 0) return "";
  const totalSeconds = Math.max(1, Math.round(etaSeconds));
  if (totalSeconds < 60) {
    return t("history:transfer.etaSeconds", { seconds: totalSeconds });
  }
  const totalMinutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  if (totalMinutes < 60) {
    if (seconds === 0) {
      return t("history:transfer.etaMinutes", { minutes: totalMinutes });
    }
    return t("history:transfer.etaMinutesSeconds", { minutes: totalMinutes, seconds });
  }
  const hours = Math.floor(totalMinutes / 60);
  const minutes = totalMinutes % 60;
  return t("history:transfer.etaHoursMinutes", { hours, minutes });
}

interface EngineOperationsState {
  transfers: EngineTransferItem[];
  dismissedIds: Record<string, true>;
  refresh: () => Promise<void>;
  discardReceive: (opID: string) => Promise<void>;
  dismissTransfer: (opID: string) => void;
}

let pollTimer: ReturnType<typeof setTimeout> | undefined;
let eventSub: { remove: () => void } | null = null;
let watchRefCount = 0;
let inFlight = false;
let pendingRefresh = false;

function schedulePoll(hasActive: boolean) {
  if (pollTimer) {
    clearTimeout(pollTimer);
    pollTimer = undefined;
  }
  if (watchRefCount > 0 && hasActive) {
    pollTimer = setTimeout(() => {
      void useEngineOperationsStore.getState().refresh();
    }, 220);
  }
}

export function acquireOperationsWatcher(): () => void {
  watchRefCount += 1;
  if (watchRefCount === 1) {
    eventSub = unicEngineNative.addEventListener((eventJSON) => {
      try {
        const ev = JSON.parse(eventJSON) as { kind?: string };
        if (ev.kind === "operations" || ev.kind === "received") {
          void useEngineOperationsStore.getState().refresh();
        }
      } catch {
        // Ignore malformed event payloads.
      }
    });
    void useEngineOperationsStore.getState().refresh();
  }
  return () => {
    watchRefCount = Math.max(0, watchRefCount - 1);
    if (watchRefCount === 0) {
      if (pollTimer) {
        clearTimeout(pollTimer);
        pollTimer = undefined;
      }
      if (eventSub) {
        eventSub.remove();
        eventSub = null;
      }
      speedSamples.clear();
    }
  };
}

export const useEngineOperationsStore = create<EngineOperationsState>((set, get) => ({
  transfers: [],
  dismissedIds: {},

  refresh: async () => {
    if (inFlight) {
      pendingRefresh = true;
      return;
    }
    inFlight = true;
    try {
      const ops = await unicEngineNative.listOperations();
      const nowMs = Date.now();
      const dismissed = get().dismissedIds;
      const items: EngineTransferItem[] = [];

      for (const op of ops) {
        if (dismissed[op.id]) continue;
        let item: EngineTransferItem | null = null;
        if (op.kind === "send") {
          item = deriveSendItem(op, nowMs);
        } else if (op.kind === "receive") {
          item = deriveReceiveItem(op, nowMs);
        }
        if (!item) continue;
        if (item.phase !== "active" && nowMs - item.updatedAtMs > RECENT_RETENTION_MS) {
          continue;
        }
        items.push(item);
      }

      items.sort((a, b) => {
        if (a.phase === "active" && b.phase !== "active") return -1;
        if (b.phase === "active" && a.phase !== "active") return 1;
        return b.updatedAtMs - a.updatedAtMs;
      });

      set({ transfers: items });
      const hasActive = items.some((i) => i.phase === "active");
      schedulePoll(hasActive);
    } catch {
      // Native module unavailable in JS-only preview mode.
    } finally {
      inFlight = false;
      if (pendingRefresh) {
        pendingRefresh = false;
        void get().refresh();
      }
    }
  },

  discardReceive: async (opID: string) => {
    await unicEngineNative.discardReceive(opID);
    await get().refresh();
  },

  dismissTransfer: (opID: string) => {
    set((state) => ({
      dismissedIds: { ...state.dismissedIds, [opID]: true },
      transfers: state.transfers.filter((item) => item.id !== opID),
    }));
  },
}));
