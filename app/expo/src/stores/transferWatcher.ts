import { AppState, Platform } from "react-native";
import { parseEngineError, unicEngineNative } from "@/engine/nativeModule";

const foregroundOnly = Platform.OS === "ios";

export function transferPollingPaused() {
  return foregroundOnly && AppState.currentState === "background";
}

export function transferEngineSuspended(error: unknown) {
  return foregroundOnly && parseEngineError(error).code === "suspended";
}

export function watchTransfers(refresh: () => void, includeReceived = false) {
  const resume = foregroundOnly
    ? AppState.addEventListener("change", (state) => {
        if (state === "active") refresh();
      })
    : undefined;
  const events = unicEngineNative.addEventListener((eventJSON) => {
    let kind: string | undefined;
    try {
      kind = JSON.parse(eventJSON).kind;
    } catch {
      return;
    }
    if (kind === "operations" || (includeReceived && kind === "received")) refresh();
  });
  return () => {
    events.remove();
    resume?.remove();
  };
}
