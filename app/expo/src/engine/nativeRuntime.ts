import { type NativeModule, requireOptionalNativeModule } from "expo";
import type {
  AndroidUpdateCheckResult,
  AndroidUpdateDownloadResult,
  DiagnosticArchiveResult,
  DiagnosticLogLevelState,
  RecordExceptionPayload,
  SendLiveActivityPayload,
  SmoothnessSnapshot,
  TelemetryState,
  UnicEngineRuntime,
} from "./runtime";
import {
  type ActionInfo,
  type ActionResult,
  type BackgroundSyncConfigPatch,
  type BackgroundSyncStatus,
  type Capabilities,
  type ClipboardChangedEvent,
  type CloudRelayUsageSnapshot,
  type CloudStatusSnapshot,
  type CustomSourceSelectionResult,
  type DeviceBinding,
  EngineError,
  type EngineCandidate,
  type EngineDevice,
  type EngineErrorPayload,
  type EngineOperation,
  type EngineSettings,
  type EngineStateSnapshot,
  type FileCacheState,
  type HistoryFolder,
  type HistoryItem,
  type HistoryPage,
  type HistorySearchCountsResult,
  type HistorySearchPage,
  type ImagePreviewResult,
  type KeyboardExtensionStatus,
  type MigrationProgress,
  type MigrationRunResult,
  type NearbyState,
  type PairingCode,
  type PairingCodeResponse,
  type PartDescriptor,
  type PickAndCommitFileResult,
  type ReceivedContent,
  type SensitiveTicket,
  type SettingsState,
  type SetupFlowState,
  type ShortcutPreferences,
  type SourceDetectionResult,
  type SubmissionResult,
  type TextPreview,
} from "./types";

type NativeEvents = {
  onIncomingShare: () => void;
  onEngineEvent: (payload: { event: string }) => void;
  onEngineResync: (payload: { reason: string }) => void;
  onMigrationProgress: (payload: MigrationProgress) => void;
  onClipboardChanged: (payload: ClipboardChangedEvent) => void;
  onBackgroundSyncStateChanged: (payload: { reason: string }) => void;
  onUpdateDownloadProgress: (payload: {
    progress: number;
    bytesReceived: number;
    totalBytes: number;
  }) => void;
};

declare class NativeUnicEngineModule extends NativeModule<NativeEvents> {
  recordStartup?(marker: string, code: string): void;
  beginStartupResume?(): void;
  setSmoothnessScreen?(screen: string): void;
  getSmoothnessSnapshot?(): Promise<string>;
  resetSmoothnessMetrics?(): void;
  openSetupFlow(): Promise<string>;
  getSetupState(): Promise<string>;
  detectSetupSource(dir: string): Promise<string>;
  selectSetupCustomSource(): Promise<string>;
  beginLaterMigration(): Promise<void>;
  runSetupMigration(passphrase: string | null): Promise<string>;
  cancelSetupMigration(): Promise<void>;
  markSetupComplete(): Promise<void>;

  initializeEngine(deviceName: string | null): Promise<string>;
  shutdownEngine(): Promise<void>;
  getState(): Promise<string>;
  getTelemetryState(): Promise<string>;
  setTelemetryEnabled(enabled: boolean): Promise<string>;
  exportRecentDiagnosticLogs(): Promise<string>;
  recordException?(payloadJSON: string): Promise<void>;
  getDiagnosticLogLevelState(): Promise<string>;
  setLocalLogLevelOverride(level: string, durationSeconds: number, reset: boolean): Promise<string>;
  exportDiagnosticArchive(action: string): Promise<string>;
  getCapabilities(): Promise<string>;
  updateSettings(reqJSON: string): Promise<string>;
  getCloudStatus(): Promise<string>;
  getCloudRelayUsage?(): Promise<string>;
  finishCloudLogin(reqJSON: string): Promise<string>;
  ensureCloudRelay(): Promise<string>;
  refreshRelay(): Promise<void>;
  logoutCloud(): Promise<string>;
  deleteCloudAccount(): Promise<string>;
  getFileCacheState(): Promise<string>;
  setAutomaticCapture(enabled: boolean): Promise<void>;
  setAutoApplyReceived?(enabled: boolean): Promise<void>;
  clearHistoryPreviews(): Promise<void>;
  reconcileHistoryPreviews(): Promise<void>;
  historyFileMetadata(historyID: string): Promise<string>;
  listHistoryFolder(historyID: string, limit: number): Promise<string>;
  getBackgroundSyncEnabled(): Promise<boolean>;
  setBackgroundSyncEnabled(enabled: boolean): Promise<boolean>;
  getSmsCodeAutoCaptureEnabled?(): Promise<boolean>;
  setSmsCodeAutoCaptureEnabled?(enabled: boolean): Promise<boolean>;
  getBackgroundSyncStatus?(): Promise<string>;
  updateBackgroundSyncConfig?(patchJSON: string): Promise<string>;
  requestIgnoreBatteryOptimizations?(): Promise<boolean>;
  requestOverlayPermission?(): Promise<boolean>;
  requestShizukuPermission?(): Promise<boolean>;
  openShizukuAppOrGuide?(): Promise<boolean>;
  resolveBackgroundClipboardRestriction?(): Promise<boolean>;
  listIncomingShares(): Promise<string>;
  setShareSessionActive(active: boolean): Promise<void>;
  saveIncomingShare(id: string): Promise<string>;
  getKeyboardExtensionStatus?(): Promise<string>;
  setKeyboardPreferences?(
    soundEnabled: boolean,
    hapticEnabled: boolean,
    autoSyncEnabled: boolean,
  ): Promise<string>;
  syncKeyboardSnapshot?(): Promise<string>;
  getShortcutPreferences?(): Promise<string>;
  setShortcutDefaultTargetDevice?(deviceId: string | null): Promise<string>;
  openShortcutsApp?(importUrl: string | null): Promise<boolean>;
  copyPlainText(text: string): Promise<void>;
  copyPairingTicket(text: string, expiresAtMs: number): Promise<void>;
  pickAndCommitImage(camera: boolean): Promise<string>;
  scanQRCode?(cancelLabel: string, hint: string): Promise<string | null>;
  exportHistoryMedia(historyID: string, action: string): Promise<boolean>;
  shareHistoryMedia(idsJSON: string, text: string | null): Promise<void>;

  listHistory(reqJSON: string): Promise<string>;
  getHistoryItem(historyID: string): Promise<string>;
  readHistoryTextPreview(historyID: string, maxBytes: number): Promise<string>;
  readHistoryFullText(historyID: string, maxBytes: number): Promise<string>;
  exportHistoryImagePreview(historyID: string): Promise<string>;
  updateHistoryItem(reqJSON: string): Promise<string>;
  deleteHistoryItem(historyID: string, expectedRevision: string): Promise<void>;
  listHistoryTags(): Promise<string>;
  searchHistory(reqJSON: string): Promise<string>;
  countHistorySearches(reqJSON: string): Promise<string>;
  beginSendSession(): Promise<string>;
  cancelSendSession(sessionID: string): Promise<void>;
  commitText(text: string, deviceIdsJson: string | null, sessionID?: string): Promise<string>;
  pickAndCommitFile(deviceIdsJson: string | null, sessionID?: string): Promise<string>;
  resendHistoryItem(reqJSON: string, sessionID?: string): Promise<string>;
  externalAccess(command: string): Promise<string>;
  listReceived(): Promise<string>;
  dismissReceived(receiptID: string): Promise<void>;
  applyReceivedToClipboard(receiptID: string, automatic?: boolean): Promise<string>;
  applyHistoryToClipboard(historyID: string): Promise<string>;
  readSystemClipboardAndCommit(
    explicit?: boolean,
    expectedChangeCount?: number | null,
    sessionID?: string,
  ): Promise<string>;
  requestClipboardPastePermission(): Promise<void>;
  probeSystemClipboard?(): Promise<void>;

  listActions(): Promise<string>;
  runAction(reqJSON: string): Promise<string>;

  nearby(reqJSON: string): Promise<string>;
  createPairingCode(): Promise<string>;
  getPairingCode(): Promise<string>;
  cancelPairingCode(): Promise<void>;
  exportPairingTicket(): Promise<string>;
  joinByCode(reqJSON: string): Promise<string>;
  joinByTicket(reqJSON: string): Promise<string>;
  getOperation(opID: string): Promise<string>;
  listOperations?(): Promise<string>;
  discardReceive?(opID: string): Promise<void>;
  updateSendLiveActivity?(payloadJSON: string): Promise<boolean>;
  endSendLiveActivity?(): Promise<boolean>;
  listDevices(): Promise<string>;
  approveDevice(reqJSON: string): Promise<string>;
  renameDevice(reqJSON: string): Promise<string>;
  setBindingSync(reqJSON: string): Promise<string>;
  unpairDevice(deviceID: string, expectedRevision: number): Promise<void>;
  listCandidates(): Promise<string>;
  pairCandidate(reqJSON: string): Promise<string>;
  ignoreCandidate(deviceID: string, ignored: boolean): Promise<void>;

  checkAndroidUpdate?(channel: string, from: string | null): Promise<string>;
  downloadAndInstallAndroidUpdate?(
    url: string,
    filename: string,
    expectedSha256: string | null,
    versionKey: string,
  ): Promise<string>;
  cancelAndroidUpdateDownload?(): Promise<void>;
  cleanAndroidUpdateCache?(keepVersionKey: string | null): Promise<void>;
  hideAndroidSplashScreen?(): void;
  getDemoLaunchConfig?(): string | null;
  segmentWords?(text: string): string[];
}

const nativeMod = requireOptionalNativeModule<NativeUnicEngineModule>("UnicEngine");

export function hasNativeUnicEngineModule(): boolean {
  return nativeMod !== null;
}

export function getNativeDemoLaunchConfig(): string | null {
  try {
    return nativeMod?.getDemoLaunchConfig?.() ?? null;
  } catch {
    return null;
  }
}

export function hideNativeAndroidSplashScreen(): void {
  try {
    nativeMod?.hideAndroidSplashScreen?.();
  } catch {
    // ignore if native splash already dismissed or unavailable
  }
}

export function segmentNativeWords(text: string): string[] | null {
  try {
    const words = nativeMod?.segmentWords?.(text);
    return Array.isArray(words) ? words : null;
  } catch {
    return null;
  }
}

export function parseEngineError(err: unknown): EngineError {
  if (err instanceof EngineError) return err;
  const raw = err instanceof Error ? err.message : String(err ?? "");
  const tagged = raw.match(/\[unic:([a-z0-9_]+)\]\s*(\{[\s\S]*\})/);
  if (tagged) {
    try {
      const payload = JSON.parse(tagged[2]) as Partial<EngineErrorPayload>;
      return new EngineError({
        code: (payload.code ?? tagged[1] ?? "internal") as EngineError["code"],
        message: payload.message ?? "operation failed",
        retryable: payload.retryable,
        retry_after_ms: payload.retry_after_ms,
      });
    } catch {
      return new EngineError({ code: tagged[1] as EngineError["code"], message: "operation failed" });
    }
  }
  const trimmed = raw.trim();
  if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
    try {
      const payload = JSON.parse(trimmed) as Partial<EngineErrorPayload>;
      if (payload.code) {
        return new EngineError({
          code: payload.code,
          message: payload.message ?? "operation failed",
          retryable: payload.retryable,
          retry_after_ms: payload.retry_after_ms,
        });
      }
    } catch {
      // ignore non-JSON message
    }
  }
  return new EngineError({ code: "internal", message: trimmed || "engine error" });
}

function requireMod(mod: NativeUnicEngineModule | null): NativeUnicEngineModule {
  if (!mod) {
    throw new EngineError({
      code: "unavailable",
      message: "Native UnicEngine module is unavailable in this runtime",
    });
  }
  return mod;
}

async function callJSON<T>(fn: () => Promise<string>): Promise<T> {
  try {
    const raw = await fn();
    return JSON.parse(raw) as T;
  } catch (err) {
    throw parseEngineError(err);
  }
}

async function callString(fn: () => Promise<string>): Promise<string> {
  try {
    return await fn();
  } catch (err) {
    throw parseEngineError(err);
  }
}

async function callVoid(fn: () => Promise<void>): Promise<void> {
  try {
    await fn();
  } catch (err) {
    throw parseEngineError(err);
  }
}

export function createNativeEngineRuntime(): UnicEngineRuntime {
  const mod = nativeMod;
  return {
    kind: mod ? "native" : "unavailable",

    addIncomingShareListener: (cb) => {
      if (!mod) return { remove: () => {} };
      return mod.addListener("onIncomingShare", cb);
    },
    getBackgroundSyncEnabled: () => requireMod(mod).getBackgroundSyncEnabled(),
    setBackgroundSyncEnabled: (enabled) =>
      requireMod(mod)
        .setBackgroundSyncEnabled(enabled)
        .catch((error) => {
          throw parseEngineError(error);
        }),
    getSmsCodeAutoCaptureEnabled: () =>
      requireMod(mod).getSmsCodeAutoCaptureEnabled?.() ?? Promise.resolve(false),
    setSmsCodeAutoCaptureEnabled: (enabled) =>
      requireMod(mod).setSmsCodeAutoCaptureEnabled?.(enabled) ?? Promise.resolve(false),
    getBackgroundSyncStatus: () =>
      callJSON<BackgroundSyncStatus>(() => {
        const current = requireMod(mod);
        if (!current.getBackgroundSyncStatus) {
          throw new EngineError({ code: "unsupported", message: "background sync status unavailable" });
        }
        return current.getBackgroundSyncStatus();
      }),
    updateBackgroundSyncConfig: (patch: BackgroundSyncConfigPatch) =>
      callJSON<BackgroundSyncStatus>(() => {
        const current = requireMod(mod);
        if (!current.updateBackgroundSyncConfig) {
          throw new EngineError({ code: "unsupported", message: "background sync config unavailable" });
        }
        return current.updateBackgroundSyncConfig(JSON.stringify(patch));
      }),
    requestIgnoreBatteryOptimizations: async () => {
      const current = requireMod(mod);
      if (!current.requestIgnoreBatteryOptimizations) return false;
      try {
        return await current.requestIgnoreBatteryOptimizations();
      } catch (err) {
        throw parseEngineError(err);
      }
    },
    requestOverlayPermission: async () => {
      const current = requireMod(mod);
      if (!current.requestOverlayPermission) return false;
      try {
        return await current.requestOverlayPermission();
      } catch (err) {
        throw parseEngineError(err);
      }
    },
    requestShizukuPermission: async () => {
      const current = requireMod(mod);
      if (!current.requestShizukuPermission) return false;
      try {
        return await current.requestShizukuPermission();
      } catch (err) {
        throw parseEngineError(err);
      }
    },
    openShizukuAppOrGuide: async () => {
      const current = requireMod(mod);
      if (!current.openShizukuAppOrGuide) return false;
      try {
        return await current.openShizukuAppOrGuide();
      } catch (err) {
        throw parseEngineError(err);
      }
    },
    resolveBackgroundClipboardRestriction: async () => {
      const current = requireMod(mod);
      if (!current.resolveBackgroundClipboardRestriction) return false;
      try {
        return await current.resolveBackgroundClipboardRestriction();
      } catch (err) {
        throw parseEngineError(err);
      }
    },
    addBackgroundSyncStateListener: (cb) => {
      if (!mod) return { remove: () => {} };
      return mod.addListener("onBackgroundSyncStateChanged", ({ reason }) => cb(reason));
    },
    listIncomingShares: () => callJSON<string[]>(() => requireMod(mod).listIncomingShares()),
    setShareSessionActive: (active) => callVoid(() => requireMod(mod).setShareSessionActive(active)),
    saveIncomingShare: (id) =>
      callJSON<SubmissionResult | null>(() => requireMod(mod).saveIncomingShare(id)),
    getKeyboardExtensionStatus: async () => {
      if (!mod?.getKeyboardExtensionStatus) {
        return {
          added: false,
          has_full_access_seen: false,
          sound_enabled: true,
          haptic_enabled: true,
          auto_sync_enabled: true,
        };
      }
      const status = await callJSON<KeyboardExtensionStatus>(() => mod.getKeyboardExtensionStatus!());
      return {
        ...status,
        auto_sync_enabled: status.auto_sync_enabled ?? true,
      };
    },
    setKeyboardPreferences: async (soundEnabled, hapticEnabled, autoSyncEnabled = true) => {
      const current = requireMod(mod);
      if (!current.setKeyboardPreferences) {
        throw new EngineError({ code: "unsupported", message: "keyboard preferences unavailable" });
      }
      const status = await callJSON<KeyboardExtensionStatus>(() =>
        current.setKeyboardPreferences!(soundEnabled, hapticEnabled, autoSyncEnabled),
      );
      return {
        ...status,
        auto_sync_enabled: status.auto_sync_enabled ?? autoSyncEnabled,
      };
    },
    syncKeyboardSnapshot: async () => {
      if (!mod?.syncKeyboardSnapshot) return { count: 0 };
      return callJSON<{ count: number }>(() => mod.syncKeyboardSnapshot!());
    },
    getShortcutPreferences: async () => {
      if (!mod?.getShortcutPreferences) {
        return { default_target_device_id: null };
      }
      const raw = await callJSON<{ default_target_device_id?: string | null }>(() =>
        mod.getShortcutPreferences!(),
      );
      return {
        default_target_device_id: raw.default_target_device_id ?? null,
      };
    },
    setShortcutDefaultTargetDevice: async (deviceId) => {
      const current = requireMod(mod);
      if (!current.setShortcutDefaultTargetDevice) {
        throw new EngineError({ code: "unsupported", message: "shortcut preferences unavailable" });
      }
      const raw = await callJSON<{ default_target_device_id?: string | null }>(() =>
        current.setShortcutDefaultTargetDevice!(deviceId),
      );
      return {
        default_target_device_id: raw.default_target_device_id ?? null,
      };
    },
    openShortcutsApp: async (importUrl = null) => {
      if (!mod?.openShortcutsApp) return false;
      try {
        return await mod.openShortcutsApp(importUrl);
      } catch {
        return false;
      }
    },
    addEventListener: (cb) => {
      if (!mod) return { remove: () => {} };
      return mod.addListener("onEngineEvent", ({ event }) => cb(event));
    },
    addResyncListener: (cb) => {
      if (!mod) return { remove: () => {} };
      return mod.addListener("onEngineResync", ({ reason }) => cb(reason));
    },
    addMigrationProgressListener: (cb) => {
      if (!mod) return { remove: () => {} };
      return mod.addListener("onMigrationProgress", cb);
    },
    addClipboardChangedListener: (cb) => {
      if (!mod) return { remove: () => {} };
      return mod.addListener("onClipboardChanged", cb);
    },

    openSetupFlow: () => callJSON<SetupFlowState>(() => requireMod(mod).openSetupFlow()),
    recordStartup: (marker, code = "") => {
      mod?.recordStartup?.(marker, code);
    },
    beginStartupResume: () => {
      mod?.beginStartupResume?.();
    },
    setSmoothnessScreen: (screen) => {
      mod?.setSmoothnessScreen?.(screen);
    },
    getSmoothnessSnapshot: async () => {
      if (!mod?.getSmoothnessSnapshot) return null;
      try {
        const raw = await mod.getSmoothnessSnapshot();
        return JSON.parse(raw) as SmoothnessSnapshot;
      } catch {
        return null;
      }
    },
    resetSmoothnessMetrics: () => {
      mod?.resetSmoothnessMetrics?.();
    },
    getSetupState: () => callJSON<SetupFlowState>(() => requireMod(mod).getSetupState()),
    detectSetupSource: (dir = "") =>
      callJSON<SourceDetectionResult>(() => requireMod(mod).detectSetupSource(dir)),
    selectSetupCustomSource: () =>
      callJSON<CustomSourceSelectionResult>(() => requireMod(mod).selectSetupCustomSource()),
    beginLaterMigration: () => callVoid(() => requireMod(mod).beginLaterMigration()),
    runSetupMigration: (passphrase) =>
      callJSON<MigrationRunResult>(() =>
        requireMod(mod).runSetupMigration(passphrase && passphrase.length > 0 ? passphrase : null),
      ),
    cancelSetupMigration: () => callVoid(() => requireMod(mod).cancelSetupMigration()),
    markSetupComplete: () => callVoid(() => requireMod(mod).markSetupComplete()),

    initializeEngine: (deviceName) =>
      callJSON<EngineStateSnapshot>(() => requireMod(mod).initializeEngine(deviceName ?? null)),
    shutdownEngine: () => callVoid(() => requireMod(mod).shutdownEngine()),
    getState: () => callJSON<EngineStateSnapshot>(() => requireMod(mod).getState()),
    getTelemetryState: () => callJSON<TelemetryState>(() => requireMod(mod).getTelemetryState()),
    setTelemetryEnabled: (enabled) =>
      callJSON<TelemetryState>(() => requireMod(mod).setTelemetryEnabled(enabled)),
    exportRecentDiagnosticLogs: () => callString(() => requireMod(mod).exportRecentDiagnosticLogs()),
    recordException: async (payload: RecordExceptionPayload) => {
      if (!mod || typeof mod.recordException !== "function") {
        return;
      }
      try {
        await mod.recordException(JSON.stringify(payload));
      } catch {
        // Telemetry failures must never disrupt or recurse on app execution.
      }
    },
    getDiagnosticLogLevelState: () =>
      callJSON<DiagnosticLogLevelState>(() => requireMod(mod).getDiagnosticLogLevelState()),
    setLocalLogLevelOverride: (level, durationSeconds, reset) =>
      callJSON<DiagnosticLogLevelState>(() =>
        requireMod(mod).setLocalLogLevelOverride(level, durationSeconds, reset),
      ),
    exportDiagnosticArchive: (action = "share") =>
      callJSON<DiagnosticArchiveResult>(() => requireMod(mod).exportDiagnosticArchive(action)),
    getCapabilities: () => callJSON<Capabilities>(() => requireMod(mod).getCapabilities()),
    updateSettings: (req) =>
      callJSON<SettingsState>(() => requireMod(mod).updateSettings(JSON.stringify(req))),
    getCloudStatus: () => callJSON<CloudStatusSnapshot>(() => requireMod(mod).getCloudStatus()),
    getCloudRelayUsage: () =>
      callJSON<CloudRelayUsageSnapshot>(() => {
        const current = requireMod(mod);
        if (!current.getCloudRelayUsage) {
          throw new Error("getCloudRelayUsage is unavailable in this native build");
        }
        return current.getCloudRelayUsage();
      }),
    finishCloudLogin: (req) =>
      callJSON<CloudStatusSnapshot>(() => requireMod(mod).finishCloudLogin(JSON.stringify(req))),
    ensureCloudRelay: () => callJSON<CloudStatusSnapshot>(() => requireMod(mod).ensureCloudRelay()),
    refreshRelay: () => callVoid(() => requireMod(mod).refreshRelay()),
    logoutCloud: () => callJSON<CloudStatusSnapshot>(() => requireMod(mod).logoutCloud()),
    deleteCloudAccount: () => callJSON<CloudStatusSnapshot>(() => requireMod(mod).deleteCloudAccount()),

    getFileCacheState: () => callJSON<FileCacheState>(() => requireMod(mod).getFileCacheState()),
    setAutomaticCapture: (enabled) => callVoid(() => requireMod(mod).setAutomaticCapture(enabled)),
    setAutoApplyReceived: (enabled) =>
      callVoid(async () => {
        if (mod?.setAutoApplyReceived) {
          await mod.setAutoApplyReceived(enabled);
        }
      }),
    clearHistoryPreviews: () => callVoid(() => requireMod(mod).clearHistoryPreviews()),
    reconcileHistoryPreviews: () => callVoid(() => requireMod(mod).reconcileHistoryPreviews()),
    historyFileMetadata: (id) =>
      callJSON<PartDescriptor[] | null>(() => requireMod(mod).historyFileMetadata(id)),
    listHistoryFolder: (id) =>
      callJSON<HistoryFolder>(() => requireMod(mod).listHistoryFolder(id, 200)),
    copyPairingTicket: (text, expiresAtMs) =>
      callVoid(() => requireMod(mod).copyPairingTicket(text, expiresAtMs)),
    copyPlainText: (text) => callVoid(() => requireMod(mod).copyPlainText(text)),
    pickAndCommitImage: (camera) =>
      callJSON<PickAndCommitFileResult>(() => requireMod(mod).pickAndCommitImage(camera)),
    scanQRCode: async (cancelLabel, hint) => {
      const current = requireMod(mod);
      if (!current.scanQRCode) {
        throw new EngineError({ code: "unsupported", message: "native QR scanner unavailable" });
      }
      try {
        return await current.scanQRCode(cancelLabel, hint);
      } catch (err) {
        throw parseEngineError(err);
      }
    },
    exportHistoryMedia: async (id, action) => {
      try {
        return await requireMod(mod).exportHistoryMedia(id, action);
      } catch (err) {
        throw parseEngineError(err);
      }
    },
    shareHistoryMedia: (ids, text) =>
      callVoid(() => requireMod(mod).shareHistoryMedia(JSON.stringify(ids), text ?? null)),

    listHistory: (req = {}) =>
      callJSON<HistoryPage>(() => requireMod(mod).listHistory(JSON.stringify(req))),
    getHistoryItem: (historyID) =>
      callJSON<HistoryItem>(() => requireMod(mod).getHistoryItem(historyID)),
    readHistoryTextPreview: (historyID, maxBytes = 512) =>
      callJSON<TextPreview>(() => requireMod(mod).readHistoryTextPreview(historyID, maxBytes)),
    readHistoryFullText: (historyID, maxBytes = 2_097_152) =>
      callJSON<TextPreview>(() => requireMod(mod).readHistoryFullText(historyID, maxBytes)),
    exportHistoryImagePreview: async (historyID) => {
      const raw = await callJSON<ImagePreviewResult>(() =>
        requireMod(mod).exportHistoryImagePreview(historyID),
      );
      return {
        ...raw,
        mime: raw.part?.mime ?? raw.mime,
        name: raw.part?.name ?? raw.name,
      };
    },
    updateHistoryItem: (req) =>
      callJSON<HistoryItem>(() => requireMod(mod).updateHistoryItem(JSON.stringify(req))),
    deleteHistoryItem: (historyID, expectedRevision) =>
      callVoid(() => requireMod(mod).deleteHistoryItem(historyID, expectedRevision)),
    listHistoryTags: () => callJSON<string[]>(() => requireMod(mod).listHistoryTags()),
    searchHistory: (req) =>
      callJSON<HistorySearchPage>(() => requireMod(mod).searchHistory(JSON.stringify(req))),
    countHistorySearches: async (queries) => {
      const raw = await callJSON<{
        counts: Array<string | number>;
        history_revision: string;
        evaluated_at_ms: number;
      }>(() => requireMod(mod).countHistorySearches(JSON.stringify({ queries })));
      return {
        counts: (raw.counts ?? []).map((c) => Number(c) || 0),
        history_revision: raw.history_revision,
        evaluated_at_ms: raw.evaluated_at_ms,
      };
    },
    beginSendSession: () => callString(() => requireMod(mod).beginSendSession()),
    cancelSendSession: (sessionID) => callVoid(() => requireMod(mod).cancelSendSession(sessionID)),
    commitText: (text, deviceIds, sessionID) =>
      callJSON<SubmissionResult>(() =>
        requireMod(mod).commitText(
          text,
          deviceIds && deviceIds.length > 0 ? JSON.stringify(deviceIds) : null,
          sessionID,
        ),
      ),
    pickAndCommitFile: (deviceIds, sessionID) =>
      callJSON<PickAndCommitFileResult>(() =>
        requireMod(mod).pickAndCommitFile(
          deviceIds && deviceIds.length > 0 ? JSON.stringify(deviceIds) : null,
          sessionID,
        ),
      ),
    resendHistoryItem: (req, sessionID) =>
      callJSON<SubmissionResult>(() =>
        requireMod(mod).resendHistoryItem(JSON.stringify(req), sessionID),
      ),
    externalAccess: (settings) => callJSON<import("./runtime").ExternalAccess>(() =>
      requireMod(mod).externalAccess(settings ? JSON.stringify(settings) : "status")),
    externalToken: (action) => callString(() => requireMod(mod).externalAccess(action)),
    listReceived: () => callJSON<ReceivedContent[]>(() => requireMod(mod).listReceived()),
    dismissReceived: (receiptID) => callVoid(() => requireMod(mod).dismissReceived(receiptID)),
    applyReceivedToClipboard: (receiptID, automatic = false) =>
      callJSON<{ applied: boolean }>(() =>
        requireMod(mod).applyReceivedToClipboard(receiptID, automatic),
      ),
    applyHistoryToClipboard: (historyID) =>
      callJSON<{ applied: boolean }>(() => requireMod(mod).applyHistoryToClipboard(historyID)),
    readSystemClipboardAndCommit: (explicit = true, expectedChangeCount, sessionID) =>
      callJSON<{ skipped?: boolean; reason?: string; disposition?: string; operation_id?: string }>(
        () =>
          requireMod(mod).readSystemClipboardAndCommit(
            explicit,
            expectedChangeCount ?? null,
            sessionID,
          ),
      ),
    requestClipboardPastePermission: () =>
      callVoid(() => requireMod(mod).requestClipboardPastePermission()),
    probeSystemClipboard: async () => {
      if (!mod?.probeSystemClipboard) return;
      await callVoid(() => mod.probeSystemClipboard!());
    },

    listActions: () => callJSON<ActionInfo[]>(() => requireMod(mod).listActions()),
    runAction: (req) => callJSON<ActionResult>(() => requireMod(mod).runAction(JSON.stringify(req))),

    nearby: (req) => callJSON<NearbyState>(() => requireMod(mod).nearby(JSON.stringify(req))),
    createPairingCode: () => callJSON<PairingCode>(() => requireMod(mod).createPairingCode()),
    getPairingCode: async () => {
      const raw = await callJSON<PairingCodeResponse>(() => requireMod(mod).getPairingCode());
      if (!raw || !raw.exists || !raw.code) {
        return null;
      }
      return { code: raw.code, expires_at_ms: raw.expires_at_ms };
    },
    cancelPairingCode: () => callVoid(() => requireMod(mod).cancelPairingCode()),
    exportPairingTicket: () => callJSON<SensitiveTicket>(() => requireMod(mod).exportPairingTicket()),
    joinByCode: (req) => callString(() => requireMod(mod).joinByCode(JSON.stringify(req))),
    joinByTicket: (req) => callString(() => requireMod(mod).joinByTicket(JSON.stringify(req))),
    getOperation: (opID) => callJSON<EngineOperation>(() => requireMod(mod).getOperation(opID)),
    listOperations: async () => {
      if (!mod) return [];
      if (typeof mod.listOperations === "function") {
        return callJSON<EngineOperation[]>(() => mod.listOperations!());
      }
      try {
        const state = await callJSON<{ operations?: EngineOperation[] }>(() =>
          requireMod(mod).getState(),
        );
        return state.operations ?? [];
      } catch {
        return [];
      }
    },
    discardReceive: async (opID) => {
      if (!mod || typeof mod.discardReceive !== "function") {
        return;
      }
      await callVoid(() => mod.discardReceive!(opID));
    },
    updateSendLiveActivity: async (payload: SendLiveActivityPayload) => {
      if (!mod || typeof mod.updateSendLiveActivity !== "function") {
        return false;
      }
      try {
        return await mod.updateSendLiveActivity(JSON.stringify(payload));
      } catch {
        return false;
      }
    },
    endSendLiveActivity: async () => {
      if (!mod || typeof mod.endSendLiveActivity !== "function") {
        return false;
      }
      try {
        return await mod.endSendLiveActivity();
      } catch {
        return false;
      }
    },
    listDevices: () => callJSON<EngineDevice[]>(() => requireMod(mod).listDevices()),
    approveDevice: (req) =>
      callJSON<EngineDevice>(() => requireMod(mod).approveDevice(JSON.stringify(req))),
    renameDevice: (req) =>
      callJSON<EngineDevice>(() => requireMod(mod).renameDevice(JSON.stringify(req))),
    setBindingSync: (req) =>
      callJSON<DeviceBinding>(() => requireMod(mod).setBindingSync(JSON.stringify(req))),
    unpairDevice: (deviceID, expectedRevision) =>
      callVoid(() => requireMod(mod).unpairDevice(deviceID, expectedRevision)),
    listCandidates: () => callJSON<EngineCandidate[]>(() => requireMod(mod).listCandidates()),
    pairCandidate: (req) => callString(() => requireMod(mod).pairCandidate(JSON.stringify(req))),
    ignoreCandidate: (deviceID, ignored) =>
      callVoid(() => requireMod(mod).ignoreCandidate(deviceID, ignored)),

    addUpdateDownloadProgressListener: (cb) => {
      if (!mod) return { remove: () => {} };
      return mod.addListener("onUpdateDownloadProgress", cb);
    },
    checkAndroidUpdate: (channel, from) =>
      callJSON<AndroidUpdateCheckResult>(() => {
        const current = requireMod(mod);
        if (!current.checkAndroidUpdate) {
          throw new EngineError({ code: "unsupported", message: "android update check unavailable" });
        }
        return current.checkAndroidUpdate(channel, from);
      }),
    downloadAndInstallAndroidUpdate: (url, filename, expectedSha256, versionKey) =>
      callJSON<AndroidUpdateDownloadResult>(() => {
        const current = requireMod(mod);
        if (!current.downloadAndInstallAndroidUpdate) {
          throw new EngineError({
            code: "unsupported",
            message: "android update download unavailable",
          });
        }
        return current.downloadAndInstallAndroidUpdate(url, filename, expectedSha256, versionKey);
      }),
    cancelAndroidUpdateDownload: () =>
      callVoid(async () => {
        if (mod?.cancelAndroidUpdateDownload) {
          await mod.cancelAndroidUpdateDownload();
        }
      }),
    cleanAndroidUpdateCache: (keepVersionKey) =>
      callVoid(async () => {
        if (mod?.cleanAndroidUpdateCache) {
          await mod.cleanAndroidUpdateCache(keepVersionKey ?? null);
        }
      }),
    hideAndroidSplashScreen: () => {
      try {
        mod?.hideAndroidSplashScreen?.();
      } catch {
        // ignore if native splash already dismissed or unavailable
      }
    },
  };
}
