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

// Notifications only wake this wait. Re-read the Engine before sending, and
// never carry a route, an item or a grant over to a new Engine instance.
function waitForRoute(
  original: ReturnType<typeof grants>,
  instance: string,
  historyID: string,
  signal: AbortSignal,
  deadline: number,
): Promise<string[]> {
  return new Promise((resolve) => {
    let settled = false;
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
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      unsubscribe();
      signal.removeEventListener("abort", stop);
      resolve(ids);
    }
    async function check() {
      if (settled) return;
      if (reading) {
        pending = true;
        return;
      }
      reading = true;
      try {
        do {
          pending = false;
          const state = await unicEngineNative.getState();
          if (settled) return;
          if (state.instance_id !== instance ||
              state.operations?.some((op) => op.history_id === historyID && op.kind === "send")) return stop();
          const retained = grants(state).filter(({ peer, binding }) => original.some((grant) =>
            grant.peer === peer && grant.binding.id === binding.id &&
            grant.binding.instance_id === binding.instance_id && grant.binding.revision === binding.revision));
          if (!retained.length) return stop();
          const ready = retained.filter(({ binding }) => binding.connection === "connected");
          if (state.runtime !== "active" || !ready.length) continue;
          const item = await unicEngineNative.getHistoryItem(historyID);
          if (item.id !== historyID || item.sync_state !== "not_requested" ||
              item.kind !== "files" || item.parts.length !== 1 || !item.parts[0].available ||
              item.parts[0].kind !== "file") return stop();
          if (!pending) finish([...new Set(ready.map((b) => b.peer))]);
        } while (pending && !settled);
      } catch {
        stop();
      } finally {
        reading = false;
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
    const picked = await unicEngineNative.pickAndCommitImage(false);
    if (picked.cancelled || signal.aborted) return;
    const deadline = performance.now() + reconnectWindowMs;
    const submission = picked.submission;
    const id = submission?.history_id;
    const cancel = () => attempt.abort();
    const sheets = useSendSheetStore.subscribe(({ queue }) => {
      if (id && queue.some((entry) => entry.item?.profileHash === id)) cancel();
    });
    const app = AppState.addEventListener("change", (state) => {
      if (state !== "active") cancel();
    });
    const messages = useMessageStore.getState();
    const progress = useTransferProgressStore.getState();
    const isCurrent = () => !signal.aborted &&
      (!before || useEngineStore.getState().snapshot?.instance_id === before.instance_id);
    try {
      await useEngineStore.getState().refreshHistory();
      if (!isCurrent()) return;
      if (submission?.operation_id) {
        progress.trackUploadSubmission(submission, "Image", t("fab.pickImage"));
        return;
      }
      if (!id || !submission || submission.phase !== "committed" || submission.sync_disposition === "queued") {
        messages.showMessage(t("share:send.unconfirmed"), "info");
        return;
      }
      let result = submission;
      if (before && original.length && noTargets(submission) && AppState.currentState === "active" &&
          performance.now() < deadline && !useSendSheetStore.getState().queue.some((e) => e.item?.profileHash === id)) {
        messages.showMessage(t("toast.waitingForDevice"), "info", {
          holdMs: reconnectWindowMs,
          action: { label: t("common:action.cancel"), onPress: cancel },
          onTimeout: cancel,
        });
        const waiting = useMessageStore.getState().message;
        const ids = await waitForRoute(original, before.instance_id, id, signal, deadline);
        if (useMessageStore.getState().message === waiting) messages.clearMessage();
        if (!isCurrent()) return;
        if (ids.length && AppState.currentState === "active" && performance.now() < deadline) {
          // Exactly one targeted send of the saved row. Never repeat the commit
          // or interpret an uncertain result as permission for another send.
          const sent = await useEngineStore.getState().resendHistoryItem(id, ids).catch(() => undefined);
          if (!isCurrent()) return;
          if (!sent || sent.history_id !== id || sent.phase !== "committed" ||
              (sent.sync_disposition === "queued" && !sent.operation_id)) {
            messages.showMessage(t("share:send.unconfirmed"), "info");
            return;
          }
          if (sent.operation_id) {
            progress.trackUploadSubmission(sent, "Image", t("fab.pickImage"), ids);
            return;
          }
          result = sent;
        }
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
