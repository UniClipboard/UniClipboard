import { useCallback, useRef } from "react";
import { AppState } from "react-native";
import { useFocusEffect } from "@react-navigation/native";
import { useTranslation } from "react-i18next";
import { unicEngineNative } from "@/engine/nativeModule";
import { loadHistoryRecord, useEngineStore } from "@/engine/store";
import type { EngineStateSnapshot, SubmissionResult } from "@/engine/types";
import { useMessageStore } from "@/stores/messageStore";
import { useTransferProgressStore } from "@/stores/transferProgressStore";
import { useSendSheetStore } from "./sendSheetStore";

const reconnectWindowMs = 30_000;

function grants(state: EngineStateSnapshot) {
  const sync = state.settings.value.sync;
  if (!state.instance_id || !sync.enabled || !sync.files) return [];
  return (state.devices ?? []).flatMap((peer) => {
    if (!peer.id || peer.trust !== "trusted") return [];
    return (peer.bindings ?? [])
      .filter((b) => b.id && b.instance_id && Number.isSafeInteger(b.revision) &&
        b.state === "authorized" && b.sync_enabled)
      .map((b) => ({ peer: peer.id, binding: b }));
  });
}

function noTargets(result: SubmissionResult) {
  return result.phase === "committed" && result.sync_disposition === "no_targets" &&
    !result.operation_id && !result.sync_error && !result.error &&
    !!result.backend_results?.length &&
    result.backend_results.every((b) => !b.error && b.disposition === "no_targets");
}

// Return undefined to wait for another event, or [] to stop without sending.
async function readyTargets(state: EngineStateSnapshot, original: ReturnType<typeof grants>, id: string) {
  if (state.operations?.some((op) => op.history_id === id && op.kind === "send")) return [];
  const retained = grants(state).filter(({ peer, binding }) => original.some((grant) =>
    grant.peer === peer && grant.binding.id === binding.id &&
    grant.binding.instance_id === binding.instance_id && grant.binding.revision === binding.revision));
  if (!retained.length) return [];
  const ready = retained.filter(({ binding }) => binding.connection === "connected");
  if (state.runtime !== "active" || !ready.length) return undefined;

  const item = await unicEngineNative.getHistoryItem(id);
  if (item.id !== id || item.sync_state !== "not_requested" || item.kind !== "files" ||
      item.parts.length !== 1 || !item.parts[0].available || item.parts[0].kind !== "file") return [];
  return [...new Set(ready.map(({ peer }) => peer))];
}

function waitForRoute(
  original: ReturnType<typeof grants>, instance: string, id: string, signal: AbortSignal, deadline: number,
): Promise<string[]> {
  return new Promise((resolve) => {
    let reading = false;
    let pending = false;
    const stop = () => finish([]);
    const timer = setTimeout(stop, Math.max(0, deadline - performance.now()));
    signal.addEventListener("abort", stop);
    const unsubscribe = useEngineStore.subscribe((state, previous) => {
      if (state.snapshot?.instance_id !== instance) stop();
      else if (state.devices !== previous.devices || state.snapshot !== previous.snapshot) void check();
    });
    function finish(ids: string[]) {
      pending = false;
      clearTimeout(timer);
      unsubscribe();
      signal.removeEventListener("abort", stop);
      resolve(ids);
    }
    // Coalesce events during a native read. Never dispatch its stale result.
    async function check() {
      pending = true;
      if (reading) return;
      reading = true;
      try {
        while (pending) {
          pending = false;
          const state = await unicEngineNative.getState();
          if (signal.aborted || performance.now() >= deadline || state.instance_id !== instance) return stop();
          const ids = await readyTargets(state, original, id);
          if (ids && (!ids.length || !pending)) return finish(ids);
        }
        reading = false;
      } catch {
        stop();
      }
    }
    void check();
  });
}

export function usePhotoLibrary() {
  const { t } = useTranslation("home");
  const current = useRef<AbortController | null>(null);
  useFocusEffect(useCallback(() => () => current.current?.abort(), []));

  return async () => {
    current.current?.abort();
    const attempt = new AbortController();
    current.current = attempt;
    const { signal } = attempt;
    const before = await unicEngineNative.getState().catch(() => undefined);
    if (signal.aborted) return;
    const original = before?.runtime === "active"
      ? grants(before).filter(({ binding }) => binding.connection === "connected")
      : [];
    const { cancelled, submission } = await unicEngineNative.pickAndCommitImage(false);
    if (cancelled || signal.aborted) return;

    const id = submission?.history_id;
    const deadline = performance.now() + reconnectWindowMs;
    const cancel = () => attempt.abort();
    const isCurrent = () => !signal.aborted &&
      (!before || useEngineStore.getState().snapshot?.instance_id === before.instance_id);
    const canWait = () => AppState.currentState === "active" && performance.now() < deadline;
    const manualSend = () => id && useSendSheetStore.getState().queue.some((e) => e.item?.profileHash === id);
    const sheets = useSendSheetStore.subscribe(() => { if (manualSend()) cancel(); });
    const app = AppState.addEventListener("change", (state) => { if (state !== "active") cancel(); });
    const messages = useMessageStore.getState();
    try {
      await useEngineStore.getState().refreshHistory();
      if (!isCurrent()) return;
      let result = submission;
      let targets: string[] | undefined;
      if (before && original.length && id && result && noTargets(result) && canWait() && !manualSend()) {
        const dismiss = messages.showPending(t("toast.waitingForDevice"), {
          label: t("common:action.cancel"), onPress: cancel,
        });
        targets = await waitForRoute(original, before.instance_id, id, signal, deadline).finally(dismiss);
        if (!isCurrent()) return;
        if (targets.length && canWait()) {
          const sent = await useEngineStore.getState().resendHistoryItem(id, targets).catch(() => undefined);
          if (!isCurrent()) return;
          result = sent && sent.history_id === id && sent.phase === "committed" ? sent : undefined;
        }
      }

      if (result?.operation_id) {
        useTransferProgressStore.getState().trackUploadSubmission(result, "Image", t("fab.pickImage"), targets);
        return;
      }
      if (!id || result?.phase !== "committed" || result.sync_disposition === "queued") {
        messages.showMessage(t("share:send.unconfirmed"), "info");
        return;
      }
      const failed = result.sync_disposition === "failed" || result.sync_error || result.error;
      messages.showMessage(failed ? t("share:send.failed") : t("toast.photoSavedOnly"), failed ? "error" : "info", {
        action: {
          label: t("detail.sendTo"),
          onPress: async () => {
            if (!isCurrent()) return;
            const item = await loadHistoryRecord(id).catch(() => undefined);
            if (!isCurrent() || AppState.currentState !== "active") return;
            if (item?.profileHash === id) useSendSheetStore.getState().open({ item });
            else messages.showMessage(t("toast.sendToUnavailable"), "error");
          },
        },
      });
    } finally {
      app.remove();
      sheets();
    }
  };
}
