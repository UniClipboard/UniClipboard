import { unicEngineNative } from "@/engine/nativeModule";
import { useEngineStore } from "@/engine/store";

export function usePhotoLibrary() {
  return async () => {
    const result = await unicEngineNative.pickAndCommitImage(false);
    if (!result.cancelled) await useEngineStore.getState().refreshHistory();
  };
}
