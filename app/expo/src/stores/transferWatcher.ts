import { unicEngineNative } from "@/engine/nativeModule";

export function watchTransfers(refresh: () => void, includeReceived = false) {
  const events = unicEngineNative.addEventListener((eventJSON) => {
    let kind: string | undefined;
    try {
      kind = JSON.parse(eventJSON).kind;
    } catch {
      return;
    }
    if (kind === "operations" || (includeReceived && kind === "received")) refresh();
  });
  return () => events.remove();
}
