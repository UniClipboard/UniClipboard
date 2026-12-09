import { loadDemoEngineRuntime } from "./demoRuntimeLoader";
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

export { isRootModeRecoveryState } from "./runtime";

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
  RootModeProbeState,
  RootModeRecoveryState,
  RuntimeSubscription,
  SendLiveActivityPayload,
  SmoothnessBucketMetrics,
  SmoothnessSnapshot,
  TelemetryState,
  UnicEngineRuntime,
} from "./runtime";

function resolveEngineRuntime(): UnicEngineRuntime {
  const requested = process.env.EXPO_PUBLIC_UNIC_RUNTIME;
  if (requested === "demo") {
    const demo = loadDemoEngineRuntime();
    if (demo) return demo;
  }
  if (hasNativeUnicEngineModule()) {
    return createNativeEngineRuntime();
  }
  if (requested !== "native") {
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
