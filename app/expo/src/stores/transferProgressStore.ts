import { create } from "zustand";
import { unicEngineNative } from "@/engine/nativeModule";
import { useEngineStore } from "@/engine/store";
import type { EngineDevice, EngineOperation, SubmissionResult } from "@/engine/types";
import type { ClipboardItem } from "@/types/clipboard";
import type { SendSession } from "@/screens/sendSession";
import { isDeviceConnected, isDeviceRelayReady } from "@/screens/useSendDevices";

export type TransferPhase =
  | "idle"
  | "preparing"
  | "queued"
  | "sending"
  | "confirming"
  | "relay_stored"
  | "success"
  | "remote_discarded"
  | "failed"
  | "unconfirmed";

export interface TransferDeviceSlot {
  opID?: string;
  submitting: boolean;
  unconfirmed: boolean;
  session?: SendSession;
}

export type TransferContentKind = "Image" | "File" | "Group" | "Text";

export interface ActiveTransferJob {
  id: string;
  title: string;
  kind: TransferContentKind;
  size?: number;
  item?: ClipboardItem;
  draftText?: string;
  sendSession?: SendSession;
  slots: Record<string, TransferDeviceSlot>;
  operations: Record<string, EngineOperation>;
  updatedAt: number;
}

export interface PeerTransferSnapshot {
  deviceId: string;
  device?: EngineDevice;
  phase: TransferPhase;
  progress: number;
  route?: string;
  errorCode?: string;
}

export interface TransferJobSummary {
  phase: TransferPhase;
  progress: number;
  primaryDevice?: EngineDevice;
  primaryDeviceId?: string;
  peers: PeerTransferSnapshot[];
  totalCount: number;
  activeCount: number;
  hasActive: boolean;
}

export const ACTIVE_TRANSFER_PHASES = new Set<TransferPhase>([
  "preparing",
  "queued",
  "sending",
  "confirming",
]);
const TERMINAL_OP_PHASES = new Set(["completed", "succeeded", "failed"]);

let nextJobID = 0;

function clampProgress(value: number): number {
  if (!Number.isFinite(value)) return 0;
  return Math.max(0, Math.min(1, value));
}

export function isTerminalOperation(op?: EngineOperation): boolean {
  return Boolean(op && TERMINAL_OP_PHASES.has(op.phase));
}

export function derivePeerPhase(
  deviceId: string,
  slot: TransferDeviceSlot | undefined,
  operations: Record<string, EngineOperation>,
): TransferPhase {
  if (!slot) return "idle";
  if (slot.unconfirmed) return "unconfirmed";
  const op = slot.opID ? operations[slot.opID] : undefined;
  const targets =
    op?.targets?.filter((target) => target.peer_id === deviceId || target.target_id === deviceId) ??
    [];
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
  if (
    targets.some(
      (target) => target.state === "discarded" || target.receipt_stage === "remote_discarded",
    )
  ) {
    return "remote_discarded";
  }
  if (targets.some((target) => target.state === "failed")) {
    return "failed";
  }
  if (isTerminalOperation(op)) {
    return op?.phase === "failed" ? "failed" : "success";
  }
  if (slot.opID) return "queued";
  if (slot.submitting) return "preparing";
  return "idle";
}

export function derivePeerProgress(
  deviceId: string,
  slot: TransferDeviceSlot | undefined,
  operations: Record<string, EngineOperation>,
): number {
  const phase = derivePeerPhase(deviceId, slot, operations);
  if (phase === "idle") return 0;
  if (
    phase === "success" ||
    phase === "relay_stored" ||
    phase === "remote_discarded" ||
    phase === "failed"
  ) {
    return 1;
  }
  const op = slot?.opID ? operations[slot.opID] : undefined;
  const targets =
    op?.targets?.filter((target) => target.peer_id === deviceId || target.target_id === deviceId) ??
    [];
  let totalBytes = 0;
  let sentBytes = 0;
  for (const target of targets) {
    if (target.progress && target.progress.total_bytes > 0) {
      totalBytes += target.progress.total_bytes;
      sentBytes += Math.min(target.progress.bytes_sent, target.progress.total_bytes);
    }
  }
  return totalBytes > 0 ? clampProgress(sentBytes / totalBytes) : 0;
}

export function summarizeTransferJob(
  job: ActiveTransferJob | null,
  devices: EngineDevice[],
): TransferJobSummary | null {
  if (!job) return null;
  const deviceIds = Object.keys(job.slots);
  if (deviceIds.length === 0) return null;

  const byId = new Map(devices.map((d) => [d.id, d]));
  const peers: PeerTransferSnapshot[] = deviceIds.map((deviceId) => {
    const slot = job.slots[deviceId];
    const phase = derivePeerPhase(deviceId, slot, job.operations);
    const progress = derivePeerProgress(deviceId, slot, job.operations);
    const op = slot?.opID ? job.operations[slot.opID] : undefined;
    const target = op?.targets?.find((t) => t.peer_id === deviceId || t.target_id === deviceId);
    return {
      deviceId,
      device: byId.get(deviceId),
      phase,
      progress,
      route: target?.transport_route,
      errorCode: target?.error?.code,
    };
  });

  const active = peers.filter((p) => ACTIVE_TRANSFER_PHASES.has(p.phase));
  const discarded = peers.filter((p) => p.phase === "remote_discarded");
  const failed = peers.filter((p) => p.phase === "failed" || p.phase === "unconfirmed");
  const relay = peers.filter((p) => p.phase === "relay_stored");
  const avgProgress = peers.reduce((sum, p) => sum + p.progress, 0) / peers.length;

  let phase: TransferPhase = "sending";
  if (active.length > 0) {
    if (active.every((p) => p.phase === "preparing" || p.phase === "queued")) {
      phase = "preparing";
    } else if (active.every((p) => p.phase === "confirming")) {
      phase = "confirming";
    } else {
      phase = "sending";
    }
  } else if (failed.length > 0) {
    phase = "failed";
  } else if (discarded.length > 0) {
    phase = "remote_discarded";
  } else if (relay.length === peers.length) {
    phase = "relay_stored";
  } else {
    phase = "success";
  }

  const primary = active[0] ?? failed[0] ?? discarded[0] ?? peers[0];
  return {
    phase,
    progress: avgProgress,
    primaryDevice: primary?.device,
    primaryDeviceId: primary?.deviceId,
    peers,
    totalCount: peers.length,
    activeCount: active.length,
    hasActive: active.length > 0,
  };
}

function getActiveOpIDs(job: ActiveTransferJob | null): string[] {
  if (!job) return [];
  const ids = new Set<string>();
  for (const slot of Object.values(job.slots)) {
    if (slot.opID && !slot.unconfirmed && !isTerminalOperation(job.operations[slot.opID])) {
      ids.add(slot.opID);
    }
  }
  return Array.from(ids);
}

// Module-level watcher so background transfers continue polling after SendSheet unmounts.
let pollTimer: ReturnType<typeof setTimeout> | undefined;
let eventSub: { remove: () => void } | null = null;
let inFlight = false;
let pendingRefresh = false;

function stopWatcher() {
  if (pollTimer) {
    clearTimeout(pollTimer);
    pollTimer = undefined;
  }
  if (eventSub) {
    eventSub.remove();
    eventSub = null;
  }
  pendingRefresh = false;
}

async function refreshTrackedOperations() {
  const store = useTransferProgressStore.getState();
  const opIDs = getActiveOpIDs(store.job);
  if (opIDs.length === 0) {
    stopWatcher();
    return;
  }
  if (inFlight) {
    pendingRefresh = true;
    return;
  }
  inFlight = true;
  try {
    let anyPending = false;
    await Promise.all(
      opIDs.map(async (opID) => {
        try {
          const next = await unicEngineNative.getOperation(opID);
          useTransferProgressStore.getState().applyOperationSnapshot(opID, next);
          if (!isTerminalOperation(next)) {
            anyPending = true;
          }
        } catch {
          useTransferProgressStore.getState().markOperationUnconfirmed(opID);
        }
      }),
    );
    const stillActive = getActiveOpIDs(useTransferProgressStore.getState().job).length > 0;
    if (anyPending && stillActive) {
      pollTimer = setTimeout(() => void refreshTrackedOperations(), 150);
    } else if (!stillActive) {
      stopWatcher();
    }
  } finally {
    inFlight = false;
    if (pendingRefresh) {
      pendingRefresh = false;
      void refreshTrackedOperations();
    }
  }
}

function ensureWatcher() {
  const opIDs = getActiveOpIDs(useTransferProgressStore.getState().job);
  if (opIDs.length === 0) {
    stopWatcher();
    return;
  }
  if (!eventSub) {
    eventSub = unicEngineNative.addEventListener((eventJSON) => {
      try {
        const ev = JSON.parse(eventJSON) as { kind?: string };
        if (ev.kind === "operations") {
          if (pollTimer) {
            clearTimeout(pollTimer);
            pollTimer = undefined;
          }
          void refreshTrackedOperations();
        }
      } catch {
        // Ignore malformed event payloads; fallback polling still refreshes.
      }
    });
  }
  if (pollTimer) {
    clearTimeout(pollTimer);
    pollTimer = undefined;
  }
  void refreshTrackedOperations();
}

export interface TrackOperationInput {
  opID: string;
  deviceIds: string[];
  title: string;
  kind: TransferContentKind;
  size?: number;
  item?: ClipboardItem;
  draftText?: string;
  sendSession?: SendSession;
  deviceSession?: SendSession;
}

interface TransferProgressStore {
  job: ActiveTransferJob | null;
  handoffNonce: number;

  beginSubmitting: (input: {
    deviceIds: string[];
    title: string;
    kind: TransferContentKind;
    size?: number;
    item?: ClipboardItem;
    draftText?: string;
    sendSession?: SendSession;
    deviceSession?: SendSession;
  }) => void;
  clearSubmitting: (deviceIds: string[]) => void;
  trackOperation: (input: TrackOperationInput) => void;
  trackUploadSubmission: (
    submission: SubmissionResult | undefined,
    kind: TransferContentKind,
    fallbackTitle: string,
  ) => void;
  applyOperationSnapshot: (opID: string, op: EngineOperation) => void;
  markOperationUnconfirmed: (opID: string) => void;
  hasActiveForSession: (session?: SendSession) => boolean;
  notifyHandoff: () => void;
  cancelDevice: (deviceId: string) => Promise<void>;
  cancelTransfer: () => Promise<void>;
  dismissTransfer: () => void;
}

// Results belong to the sheet that started the send. Only ongoing transfers
// follow the same history item into a new sheet.
export function transferSlotsForSheet(
  current: ActiveTransferJob | null,
  historyID?: string,
  sendSession?: SendSession,
): ActiveTransferJob["slots"] | undefined {
  if (!current) return;
  if (sendSession && current.sendSession === sendSession) return current.slots;
  if (!historyID || current.item?.profileHash !== historyID) return;
  const active = Object.entries(current.slots).filter(([id, slot]) =>
    ACTIVE_TRANSFER_PHASES.has(derivePeerPhase(id, slot, current.operations)),
  );
  return active.length ? Object.fromEntries(active) : undefined;
}

export const useTransferProgressStore = create<TransferProgressStore>((set, get) => ({
  job: null,
  handoffNonce: 0,

  beginSubmitting: ({ deviceIds, title, kind, size, item, draftText, sendSession, deviceSession }) => {
    if (deviceIds.length === 0) return;
    set((state) => {
      const reuse = transferSlotsForSheet(state.job, item?.profileHash, sendSession);
      const baseSlots = { ...reuse };
      for (const id of deviceIds) {
        baseSlots[id] = {
          submitting: true,
          unconfirmed: false,
          session: deviceSession ?? sendSession,
        };
      }
      return {
        job: {
          id: reuse && state.job ? state.job.id : `job-${++nextJobID}`,
          title: title || state.job?.title || "",
          kind,
          size: size ?? (reuse ? state.job?.size : undefined),
          item: item ?? (reuse ? state.job?.item : undefined),
          draftText: draftText ?? (reuse ? state.job?.draftText : undefined),
          sendSession: sendSession ?? (reuse ? state.job?.sendSession : undefined),
          slots: baseSlots,
          operations: reuse && state.job ? { ...state.job.operations } : {},
          updatedAt: Date.now(),
        },
      };
    });
  },

  clearSubmitting: (deviceIds) => {
    if (deviceIds.length === 0) return;
    set((state) => {
      if (!state.job) return state;
      const nextSlots = { ...state.job.slots };
      for (const id of deviceIds) {
        if (nextSlots[id] && !nextSlots[id].opID) {
          delete nextSlots[id];
        }
      }
      if (Object.keys(nextSlots).length === 0) {
        return { job: null };
      }
      return { job: { ...state.job, slots: nextSlots, updatedAt: Date.now() } };
    });
  },

  trackOperation: ({ opID, deviceIds, title, kind, size, item, draftText, sendSession, deviceSession }) => {
    if (!opID) return;
    const effectiveIds =
      deviceIds.length > 0
        ? deviceIds
        : useEngineStore
            .getState()
            .devices.filter((d) => d.trust === "trusted" && (isDeviceConnected(d) || isDeviceRelayReady(d)))
            .map((d) => d.id);
    if (effectiveIds.length === 0) return;

    set((state) => {
      const reuse = transferSlotsForSheet(state.job, item?.profileHash, sendSession);
      const nextSlots = { ...reuse };
      for (const id of effectiveIds) {
        nextSlots[id] = {
          opID,
          submitting: false,
          unconfirmed: false,
          session: deviceSession ?? nextSlots[id]?.session ?? sendSession,
        };
      }
      return {
        job: {
          id: reuse && state.job ? state.job.id : `job-${++nextJobID}`,
          title: title || state.job?.title || "",
          kind,
          size: size ?? (reuse ? state.job?.size : undefined),
          item: item ?? (reuse ? state.job?.item : undefined),
          draftText: draftText ?? (reuse ? state.job?.draftText : undefined),
          sendSession: sendSession ?? (reuse ? state.job?.sendSession : undefined),
          slots: nextSlots,
          operations: reuse && state.job ? { ...state.job.operations } : {},
          updatedAt: Date.now(),
        },
      };
    });
    ensureWatcher();
  },

  trackUploadSubmission: (submission, kind, fallbackTitle) => {
    if (!submission?.operation_id) return;
    const engineState = useEngineStore.getState();
    const matchedItem = submission.history_id
      ? engineState.records.find((r) => r.profileHash === submission.history_id)
      : undefined;
    const availableIds = engineState.devices
      .filter((d) => d.trust === "trusted" && (isDeviceConnected(d) || isDeviceRelayReady(d)))
      .map((d) => d.id);
    const title = matchedItem?.dataName || matchedItem?.text?.trim() || fallbackTitle;
    get().trackOperation({
      opID: submission.operation_id,
      deviceIds: availableIds,
      title,
      kind,
      size: matchedItem?.size,
      item: matchedItem,
    });
    get().notifyHandoff();
  },

  applyOperationSnapshot: (opID, op) => {
    set((state) => {
      if (!state.job) return state;
      const nextOperations = { ...state.job.operations, [opID]: op };
      const nextSlots = { ...state.job.slots };
      // Reconcile actual target peer IDs reported by the Engine for this operation.
      const opTargetIds = new Set<string>();
      for (const target of op.targets ?? []) {
        const peerId = target.peer_id || target.target_id;
        if (peerId) opTargetIds.add(peerId);
      }
      if (opTargetIds.size > 0) {
        for (const peerId of opTargetIds) {
          if (!nextSlots[peerId]) {
            nextSlots[peerId] = { opID, submitting: false, unconfirmed: false };
          }
        }
        for (const [devId, slot] of Object.entries(nextSlots)) {
          if (slot.opID === opID && !opTargetIds.has(devId)) {
            delete nextSlots[devId];
          }
        }
      }
      return {
        job: {
          ...state.job,
          slots: nextSlots,
          operations: nextOperations,
          updatedAt: Date.now(),
        },
      };
    });
  },

  markOperationUnconfirmed: (opID) => {
    set((state) => {
      if (!state.job) return state;
      const nextSlots = { ...state.job.slots };
      for (const [devId, slot] of Object.entries(nextSlots)) {
        if (slot.opID === opID) {
          nextSlots[devId] = { ...slot, unconfirmed: true, submitting: false };
        }
      }
      return { job: { ...state.job, slots: nextSlots, updatedAt: Date.now() } };
    });
  },

  hasActiveForSession: (session) => {
    const job = get().job;
    if (!job || !session || job.sendSession !== session) return false;
    const summary = summarizeTransferJob(job, useEngineStore.getState().devices);
    return Boolean(summary?.hasActive);
  },

  notifyHandoff: () => set((state) => ({ handoffNonce: state.handoffNonce + 1 })),

  cancelDevice: async (deviceId) => {
    const current = get().job;
    if (!current || !current.slots[deviceId]) return;
    const slotSession = current.slots[deviceId].session;
    const nextSlots = { ...current.slots };
    delete nextSlots[deviceId];
    const remaining = Object.keys(nextSlots);
    if (remaining.length === 0) {
      stopWatcher();
      set({ job: null });
    } else {
      set({ job: { ...current, slots: nextSlots, updatedAt: Date.now() } });
    }
    const stillUsedByOther = remaining.some((id) => nextSlots[id]?.session === slotSession);
    if (slotSession && !stillUsedByOther && !slotSession.closed) {
      await slotSession.cancel().catch(() => {});
    }
  },

  cancelTransfer: async () => {
    const current = get().job;
    const sessions = new Set<SendSession>();
    if (current?.sendSession) sessions.add(current.sendSession);
    for (const slot of Object.values(current?.slots ?? {})) {
      if (slot.session) sessions.add(slot.session);
    }
    stopWatcher();
    set({ job: null });
    await Promise.all(
      Array.from(sessions).map((session) =>
        !session.closed ? session.cancel().catch(() => {}) : Promise.resolve(),
      ),
    );
  },

  dismissTransfer: () => {
    const job = get().job;
    if (!job) return;
    const summary = summarizeTransferJob(job, useEngineStore.getState().devices);
    if (!summary?.hasActive) {
      stopWatcher();
      set({ job: null });
    }
  },
}));
