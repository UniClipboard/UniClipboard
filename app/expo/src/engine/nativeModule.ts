import { loadDemoEngineRuntime, shouldUseDemoRuntime } from "./demoRuntimeLoader";
import {
  createNativeEngineRuntime,
  hasNativeUnicEngineModule,
  parseEngineError,
} from "./nativeRuntime";
import type {
  DemoRuntimeSeed,
  EngineRuntimeKind,
  UnicEngineRuntime,
} from "./runtime";

export {
  parseEngineError,
  hasNativeUnicEngineModule,
};

export type {
  AndroidUpdateCheckResult,
  AndroidUpdateDownloadResult,
  DemoRuntimeSeed,
  DemoRuntimeStage,
  DiagnosticArchiveResult,
  DiagnosticLevelInfo,
  DiagnosticLogLevelState,
  EngineRuntimeKind,
  RecordExceptionPayload,
  RuntimeSubscription,
  SendLiveActivityPayload,
  SmoothnessBucketMetrics,
  SmoothnessSnapshot,
  TelemetryState,
  UnicEngineRuntime,
} from "./runtime";

function resolveEngineRuntime(): UnicEngineRuntime {
  if (shouldUseDemoRuntime()) {
    const demo = loadDemoEngineRuntime();
    if (demo) return demo;
  }
  if (hasNativeUnicEngineModule()) {
    return createNativeEngineRuntime();
  }
  if (process.env.EXPO_PUBLIC_UNIC_RUNTIME !== "native") {
    const demo = loadDemoEngineRuntime();
    if (demo) return demo;
  }
  return createNativeEngineRuntime();
}

export const unicEngineNative: UnicEngineRuntime = resolveEngineRuntime();

export function getEngineRuntimeKind(): EngineRuntimeKind {
  return unicEngineNative.kind;
}

export function isDemoRuntime(): boolean {
  return unicEngineNative.kind === "demo";
}

export function isEngineRuntimeAvailable(): boolean {
  return unicEngineNative.kind !== "unavailable";
}

/**
 * Reports whether an active Engine runtime (native Go Engine or in-memory demo runtime)
 * is available to serve the unified production UI.
 *
 * For native-only host integrations (such as Android self-update APK installation),
 * check `getEngineRuntimeKind() === "native"`.
 */
export function isNativeEngineAvailable(): boolean {
  return isEngineRuntimeAvailable();
}

export function resetDemoRuntime(seed?: DemoRuntimeSeed): void {
  unicEngineNative.resetDemoState?.(seed);
}

export function applyDemoScene(sceneId: string, overrides?: Record<string, unknown>): boolean {
  return unicEngineNative.applyDemoScene?.(sceneId, overrides) ?? false;
}

export function listDemoScenes(): ReadonlyArray<{ id: string; category: string; description: string }> {
  return unicEngineNative.listDemoScenes?.() ?? [];
}
