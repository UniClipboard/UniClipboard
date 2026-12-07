import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, AppState, Linking } from "react-native";
import { applicationId } from "expo-application";
import { parseEngineError, unicEngineNative } from "@/engine/nativeModule";
import { useEngineStore } from "@/engine/store";
import i18n from "@/i18n";
import { useMessageStore } from "@/stores/messageStore";
import { useTransferProgressStore } from "@/stores/transferProgressStore";
import { SendSheet } from "./SendSheet";
import { loadSendDeviceUsage } from "./sendDeviceUsage";
import { HANDS_OFF_TRANSFER_ON_CLOSE } from "./sendSheetClosePolicy";
import { useSendSheetStore } from "./sendSheetStore";

const shareURL = applicationId ? `${applicationId.toLowerCase()}://share` : null;

export function SendSheetHost() {
  const mode = useEngineStore((state) => state.mode);
  const request = useSendSheetStore((state) => state.queue[0]);
  const finish = useSendSheetStore((state) => state.finish);
  const [closing, setClosing] = useState(false);
  const closedPresentationRef = useRef<number | null>(null);
  const [deviceUsageLoaded, setDeviceUsageLoaded] = useState(false);
  const close = useCallback(() => {
    if (!request || useSendSheetStore.getState().queue[0] !== request) return;
    if (closedPresentationRef.current === request.sendSession.presentationID) {
      setClosing(true);
      return;
    }
    closedPresentationRef.current = request.sendSession.presentationID;
    const transferStore = useTransferProgressStore.getState();
    const shouldHandOff =
      HANDS_OFF_TRANSFER_ON_CLOSE &&
      transferStore.hasActiveForSession(request.sendSession);
    if (shouldHandOff) {
      transferStore.notifyHandoff();
      useMessageStore.getState().showMessage(i18n.t("share:send.backgroundHandoff"), "info");
    } else {
      void request.sendSession.cancel().catch(() => {
        Alert.alert(i18n.t("share:send.unconfirmed"));
      });
    }
    setClosing(true);
  }, [request]);
  const didDismiss = useCallback(() => {
    if (!request || useSendSheetStore.getState().queue[0] !== request) return;
    close();
    finish();
    setClosing(false);
    closedPresentationRef.current = null;
  }, [close, finish, request]);

  useEffect(() => {
    if (mode !== "live") return;
    let disposed = false;
    void loadSendDeviceUsage().then(() => {
      if (!disposed) setDeviceUsageLoaded(true);
    });
    let running = false;
    let requested = false;
    const syncShareSession = () => {
      const active = useSendSheetStore.getState().queue.length > 0;
      if (!active && running) return;
      void useEngineStore.getState().setShareSessionActive(active).catch(() => {});
    };
    const unsubscribeQueue = useSendSheetStore.subscribe((state, previous) => {
      if (Boolean(state.queue.length) !== Boolean(previous.queue.length)) syncShareSession();
    });
    const reportFailure = (error: unknown) => {
      Alert.alert(i18n.t("share:incoming.failed"), i18n.t(`errors:engine.${parseEngineError(error).code}`, {
        defaultValue: i18n.t("errors:engine.internal"),
      }));
    };

    const importShares = async () => {
      requested = true;
      if (running) return;
      running = true;
      try {
        while (requested && !disposed) {
          requested = false;
          for (const id of await unicEngineNative.listIncomingShares()) {
            if (disposed) return;
            try {
              const item = await useEngineStore.getState().saveIncomingShare(id);
              if (disposed) return;
              if (item === null) break;
              if (item) useSendSheetStore.getState().open({ item });
              else Alert.alert(i18n.t("share:incoming.notSaved"));
            } catch (error) {
              if (!disposed) reportFailure(error);
            }
          }
        }
      } catch (error) {
        if (!disposed) reportFailure(error);
      } finally {
        running = false;
        if (!disposed) syncShareSession();
      }
    };
    const incoming = unicEngineNative.addIncomingShareListener(() => void importShares());
    const link = Linking.addEventListener("url", ({ url }) => {
      if (url.toLowerCase() === shareURL) void importShares();
    });
    const app = AppState.addEventListener("change", (state) => {
      if (state === "active") void importShares();
    });
    void importShares();
    return () => {
      disposed = true;
      unsubscribeQueue();
      incoming.remove();
      link.remove();
      app.remove();
    };
  }, [mode]);

  return (
    <SendSheet
      key={request?.sendSession.presentationID}
      visible={Boolean(request) && !closing && (mode !== "live" || deviceUsageLoaded)}
      targetItem={request?.item}
      initialDraftText={request?.draftText}
      sendSession={request?.sendSession}
      onClose={close}
      onDidDismiss={didDismiss}
    />
  );
}
