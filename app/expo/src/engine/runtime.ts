import type {
  ActionInfo,
  ActionResult,
  BackgroundSyncConfigPatch,
  BackgroundSyncStatus,
  Capabilities,
  ClipboardChangedEvent,
  CloudRelayUsageSnapshot,
  CloudStatusSnapshot,
  CustomSourceSelectionResult,
  DeviceBinding,
  EngineCandidate,
  EngineDevice,
  EngineOperation,
  EngineSettings,
  EngineStateSnapshot,
  FileCacheState,
  HistoryFolder,
  HistoryItem,
  HistoryPage,
  HistorySearchCountsResult,
  HistorySearchPage,
  ImagePreviewResult,
  KeyboardExtensionStatus,
  MigrationProgress,
  MigrationRunResult,
  NearbyPairingPeer,
  NearbyPairingStatus,
  NearbyRequest,
  NearbyState,
  PairingCode,
  PartDescriptor,
  PickAndCommitFileResult,
  ReceivedContent,
  SensitiveTicket,
  SettingsState,
  SetupFlowState,
  ShortcutPreferences,
  SourceDetectionResult,
  SubmissionResult,
  TextPreview,
} from "./types";

export type EngineRuntimeKind = "native" | "demo" | "unavailable";

export type RuntimeSubscription = { remove: () => void };

export type TelemetryState = { configured_enabled: boolean; effective_enabled: boolean };

export type DiagnosticLevelInfo = {
  configured_level: string;
  effective_level: string;
  source: "config" | "override" | string;
  expires_at_ms: number | null;
  dropped_records: number;
};

export type DiagnosticLogLevelState = {
  local: DiagnosticLevelInfo;
  remote: DiagnosticLevelInfo;
  telemetry_enabled: boolean;
  remote_logs_enabled: boolean;
};

export type DiagnosticArchiveResult = {
  saved: boolean;
  file_name: string;
  size_bytes: number;
  log_file_count: number;
  warnings: string[];
};

export type SmoothnessBucketMetrics = {
  total_frames: number;
  janky_frames: number;
  janky_pct: number;
  frozen_frames: number;
  hitch_ms: number;
  elapsed_seconds: number;
  hitch_time_ratio_ms_per_sec: number;
  p95_ms: number;
  p99_ms: number;
  max_frame_ms: number;
};

export type SmoothnessSnapshot = {
  platform: "ios" | "android";
  active_screen: string;
  refresh_rate_hz: number;
  frame_budget_ms: number;
  overall: SmoothnessBucketMetrics;
  screens: Record<string, SmoothnessBucketMetrics>;
};

export type RecordExceptionPayload = {
  process_role?: string;
  type: string;
  value?: string;
  handled: boolean;
  fingerprint?: string;
  frames?: Array<{
    function: string;
    filename?: string;
    lineno?: number;
    colno?: number;
    in_app?: boolean;
    platform?: string;
    lang?: string;
  }>;
};

export type SendLiveActivityPayload = {
  contentTitle: string;
  contentKind: string;
  direction?: "send" | "receive" | "both";
  phase: string;
  progress: number;
  targetSummary: string;
  targetCount: number;
  succeededCount: number;
  failedCount: number;
  route: string;
  detailText?: string;
  etaText?: string;
};

export type AndroidUpdateCheckResult = {
  found: boolean;
  channel: "alpha" | "stable";
  manifest?: Record<string, unknown>;
  supported_abis: string[];
};

export type AndroidUpdateDownloadResult = {
  status: "installer_launched" | "needs_install_permission";
  cached: boolean;
  path: string;
};

export type DemoRuntimeStage = "main" | "onboarding" | "setup";

export interface DemoIncomingShareSeed {
  id: string;
  history_id?: string;
  text?: string;
}

export interface DemoNearbySeed {
  status?: NearbyPairingStatus;
  label?: string;
  peers?: NearbyPairingPeer[];
}

export interface DemoRuntimeSeed {
  initialStage?: DemoRuntimeStage;
  self?: { id: string; name: string };
  history?: Array<{
    item: HistoryItem;
    text?: string;
    html?: string;
    files?: PartDescriptor[];
    folderEntries?: Array<{ path: string; directory: boolean; size: number }>;
    imageUri?: string;
  }>;
  devices?: EngineDevice[];
  candidates?: EngineCandidate[];
  received?: ReceivedContent[];
  operations?: EngineOperation[];
  settings?: EngineSettings;
  capabilities?: Capabilities;
  setupSource?: SourceDetectionResult;
  incomingShares?: DemoIncomingShareSeed[];
  pairingCode?: PairingCode | null;
  nearby?: DemoNearbySeed;
  telemetry?: TelemetryState;
  cloudStatus?: CloudStatusSnapshot;
  cloudUsage?: CloudRelayUsageSnapshot | null;
  backgroundSync?: BackgroundSyncStatus;
  keyboardStatus?: KeyboardExtensionStatus;
  shortcutPreferences?: ShortcutPreferences;
  /** Optional scene ID registered in demoScenes.json. */
  sceneId?: string;
  /** Optional raw JSON seed document (same schema as demoSeed.default.json). */
  seedDocument?: Record<string, unknown>;
}

export type ExternalAccess = {
  enabled: boolean;
  listen: string;
  allow_read: boolean;
  allow_write: boolean;
  listening?: boolean;
  listen_error?: string;
};

export interface UnicEngineRuntime {
  externalAccess(settings?: ExternalAccess): Promise<ExternalAccess>;
  externalToken(action: "show" | "rotate"): Promise<string>;
  readonly kind: EngineRuntimeKind;

  addIncomingShareListener(cb: () => void): RuntimeSubscription;
  getBackgroundSyncEnabled(): Promise<boolean>;
  setBackgroundSyncEnabled(enabled: boolean): Promise<boolean>;
  getSmsCodeAutoCaptureEnabled(): Promise<boolean>;
  setSmsCodeAutoCaptureEnabled(enabled: boolean): Promise<boolean>;
  getBackgroundSyncStatus(): Promise<BackgroundSyncStatus>;
  updateBackgroundSyncConfig(patch: BackgroundSyncConfigPatch): Promise<BackgroundSyncStatus>;
  requestIgnoreBatteryOptimizations(): Promise<boolean>;
  requestOverlayPermission(): Promise<boolean>;
  requestShizukuPermission(): Promise<boolean>;
  openShizukuAppOrGuide(): Promise<boolean>;
  resolveBackgroundClipboardRestriction(): Promise<boolean>;
  addBackgroundSyncStateListener(cb: (reason: string) => void): RuntimeSubscription;
  listIncomingShares(): Promise<string[]>;
  setShareSessionActive(active: boolean): Promise<void>;
  saveIncomingShare(id: string): Promise<SubmissionResult | null>;
  getKeyboardExtensionStatus(): Promise<KeyboardExtensionStatus>;
  setKeyboardPreferences(
    soundEnabled: boolean,
    hapticEnabled: boolean,
    autoSyncEnabled?: boolean,
  ): Promise<KeyboardExtensionStatus>;
  syncKeyboardSnapshot(): Promise<{ count: number }>;
  getShortcutPreferences(): Promise<ShortcutPreferences>;
  setShortcutDefaultTargetDevice(deviceId: string | null): Promise<ShortcutPreferences>;
  openShortcutsApp(importUrl?: string | null): Promise<boolean>;
  addEventListener(cb: (eventJSON: string) => void): RuntimeSubscription;
  addResyncListener(cb: (reason: string) => void): RuntimeSubscription;
  addMigrationProgressListener(cb: (progress: MigrationProgress) => void): RuntimeSubscription;
  addClipboardChangedListener(cb: (payload: ClipboardChangedEvent) => void): RuntimeSubscription;

  openSetupFlow(): Promise<SetupFlowState>;
  recordStartup(marker: "" | "setup" | "migration" | "history", code?: string): void;
  beginStartupResume(): void;
  setSmoothnessScreen(screen: string): void;
  getSmoothnessSnapshot(): Promise<SmoothnessSnapshot | null>;
  resetSmoothnessMetrics(): void;
  getSetupState(): Promise<SetupFlowState>;
  detectSetupSource(dir?: string): Promise<SourceDetectionResult>;
  selectSetupCustomSource(): Promise<CustomSourceSelectionResult>;
  beginLaterMigration(): Promise<void>;
  runSetupMigration(passphrase?: string | null): Promise<MigrationRunResult>;
  cancelSetupMigration(): Promise<void>;
  markSetupComplete(): Promise<void>;

  initializeEngine(deviceName?: string): Promise<EngineStateSnapshot>;
  shutdownEngine(): Promise<void>;
  getState(): Promise<EngineStateSnapshot>;
  getTelemetryState(): Promise<TelemetryState>;
  setTelemetryEnabled(enabled: boolean): Promise<TelemetryState>;
  exportRecentDiagnosticLogs(): Promise<string>;
  recordException(payload: RecordExceptionPayload): Promise<void>;
  getDiagnosticLogLevelState(): Promise<DiagnosticLogLevelState>;
  setLocalLogLevelOverride(
    level: string,
    durationSeconds: number,
    reset: boolean,
  ): Promise<DiagnosticLogLevelState>;
  exportDiagnosticArchive(action?: "share" | "save"): Promise<DiagnosticArchiveResult>;
  getCapabilities(): Promise<Capabilities>;
  updateSettings(req: {
    expected_revision: string;
    value: EngineSettings;
    relay_access_key?: string;
  }): Promise<SettingsState>;
  getCloudStatus(): Promise<CloudStatusSnapshot>;
  getCloudRelayUsage(): Promise<CloudRelayUsageSnapshot>;
  finishCloudLogin(req: {
    cloud_url?: string;
    code: string;
    code_verifier: string;
    redirect_uri: string;
    device_name?: string;
    auto_enable_relay?: boolean;
  }): Promise<CloudStatusSnapshot>;
  ensureCloudRelay(): Promise<CloudStatusSnapshot>;
  refreshRelay(): Promise<void>;
  logoutCloud(): Promise<CloudStatusSnapshot>;
  deleteCloudAccount(): Promise<CloudStatusSnapshot>;

  getFileCacheState(): Promise<FileCacheState>;
  setAutomaticCapture(enabled: boolean): Promise<void>;
  setAutoApplyReceived(enabled: boolean): Promise<void>;
  clearHistoryPreviews(): Promise<void>;
  reconcileHistoryPreviews(): Promise<void>;
  historyFileMetadata(id: string): Promise<PartDescriptor[] | null>;
  listHistoryFolder(id: string): Promise<HistoryFolder>;
  copyPairingTicket(text: string, expiresAtMs: number): Promise<void>;
  copyPlainText(text: string): Promise<void>;
  pickAndCommitImage(camera: boolean): Promise<PickAndCommitFileResult>;
  scanQRCode(cancelLabel: string, hint: string): Promise<string | null>;
  exportHistoryMedia(id: string, action: "photos" | "files"): Promise<boolean>;
  shareHistoryMedia(ids: string[], text?: string): Promise<void>;

  listHistory(req?: {
    limit?: number;
    cursor?: string;
    filter?: Record<string, unknown>;
  }): Promise<HistoryPage>;
  getHistoryItem(historyID: string): Promise<HistoryItem>;
  readHistoryTextPreview(historyID: string, maxBytes?: number): Promise<TextPreview>;
  readHistoryFullText(historyID: string, maxBytes?: number): Promise<TextPreview>;
  exportHistoryImagePreview(historyID: string): Promise<ImagePreviewResult>;
  updateHistoryItem(req: {
    id: string;
    expected_revision: string;
    tags?: string[];
  }): Promise<HistoryItem>;
  deleteHistoryItem(historyID: string, expectedRevision: string): Promise<void>;
  listHistoryTags(): Promise<string[]>;
  searchHistory(req: {
    query: Record<string, unknown>;
    cursor?: string;
    limit?: number;
  }): Promise<HistorySearchPage>;
  countHistorySearches(
    queries: Array<Record<string, unknown>>,
  ): Promise<HistorySearchCountsResult>;
  beginSendSession(): Promise<string>;
  cancelSendSession(sessionID: string): Promise<void>;
  commitText(text: string, deviceIds?: string[], sessionID?: string): Promise<SubmissionResult>;
  pickAndCommitFile(deviceIds?: string[], sessionID?: string): Promise<PickAndCommitFileResult>;
  resendHistoryItem(
    req: {
      send_intent?: "share" | "explicit";
      request_id: string;
      history_id: string;
      device_ids?: string[];
      backend_ids?: string[];
    },
    sessionID?: string,
  ): Promise<SubmissionResult>;
  listReceived(): Promise<ReceivedContent[]>;
  dismissReceived(receiptID: string): Promise<void>;
  applyReceivedToClipboard(receiptID: string, automatic?: boolean): Promise<{ applied: boolean }>;
  applyHistoryToClipboard(historyID: string): Promise<{ applied: boolean }>;
  readSystemClipboardAndCommit(
    explicit?: boolean,
    expectedChangeCount?: number,
    sessionID?: string,
  ): Promise<{ skipped?: boolean; reason?: string; disposition?: string; operation_id?: string }>;
  requestClipboardPastePermission(): Promise<void>;
  probeSystemClipboard(): Promise<void>;

  listActions(): Promise<ActionInfo[]>;
  runAction(req: { request_id: string; key: string; history_id: string }): Promise<ActionResult>;

  nearby(req: NearbyRequest): Promise<NearbyState>;
  createPairingCode(): Promise<PairingCode>;
  getPairingCode(): Promise<PairingCode | null>;
  cancelPairingCode(): Promise<void>;
  exportPairingTicket(): Promise<SensitiveTicket>;
  joinByCode(req: { request_id: string; code: string; backend_id?: string }): Promise<string>;
  joinByTicket(req: { request_id: string; ticket: string; backend_id?: string }): Promise<string>;
  getOperation(opID: string): Promise<EngineOperation>;
  listOperations(): Promise<EngineOperation[]>;
  discardReceive(opID: string): Promise<void>;
  updateSendLiveActivity(payload: SendLiveActivityPayload): Promise<boolean>;
  endSendLiveActivity(): Promise<boolean>;
  listDevices(): Promise<EngineDevice[]>;
  approveDevice(req: {
    pairing_scope?: import("./types").ApprovalScope;
    lan_request_id?: string;
    lan_action?: "allow" | "reject" | "cancel" | "restore" | "rearm";
    id: string;
    expected_revision: number;
    expected_fingerprint: string;
    bindings: Array<{ id: string; expected_revision: number }>;
  }): Promise<EngineDevice>;
  renameDevice(req: {
    id: string;
    expected_revision: number;
    name: string;
  }): Promise<EngineDevice>;
  setBindingSync(req: {
    id: string;
    expected_revision: number;
    enabled: boolean;
  }): Promise<DeviceBinding>;
  unpairDevice(deviceID: string, expectedRevision: number): Promise<void>;
  listCandidates(): Promise<EngineCandidate[]>;
  pairCandidate(req: {
    request_id: string;
    device_id: string;
    backend_id: string;
  }): Promise<string>;
  ignoreCandidate(deviceID: string, ignored: boolean): Promise<void>;

  addUpdateDownloadProgressListener(
    cb: (payload: { progress: number; bytesReceived: number; totalBytes: number }) => void,
  ): RuntimeSubscription;
  checkAndroidUpdate(channel: "alpha" | "stable", from: string | null): Promise<AndroidUpdateCheckResult>;
  downloadAndInstallAndroidUpdate(
    url: string,
    filename: string,
    expectedSha256: string | null,
    versionKey: string,
  ): Promise<AndroidUpdateDownloadResult>;
  cancelAndroidUpdateDownload(): Promise<void>;
  cleanAndroidUpdateCache(keepVersionKey?: string | null): Promise<void>;
  hideAndroidSplashScreen(): void;

  resetDemoState?(seed?: DemoRuntimeSeed): void;
  applyDemoScene?(sceneId: string, overrides?: Record<string, unknown>): boolean;
  listDemoScenes?(): ReadonlyArray<{ id: string; category: string; description: string }>;
}
