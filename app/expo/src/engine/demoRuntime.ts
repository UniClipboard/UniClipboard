import {
  createDefaultDemoActions,
  createDefaultDemoSmoothness,
  hydrateDemoSeedDocument,
  loadDefaultDemoSeedDocument,
  resolveDemoIconUri,
  resolveDemoSeedForScene,
  type DemoHistoryRecord,
  type DemoSeedDocument,
} from "./demoFixtures";
import { listDemoSceneSummaries } from "./demoScenes";
import { hideNativeAndroidSplashScreen } from "./nativeRuntime";
import type {
  AndroidUpdateCheckResult,
  AndroidUpdateDownloadResult,
  DemoIncomingShareSeed,
  DemoNearbySeed,
  DemoRuntimeSeed,
  DiagnosticArchiveResult,
  DiagnosticLogLevelState,
  RuntimeSubscription,
  TelemetryState,
  UnicEngineRuntime,
} from "./runtime";
import {
  LAN_INSTANCE,
  type ActionInfo,
  type ActionResult,
  type BackgroundSyncStatus,
  type Capabilities,
  type ClipboardChangedEvent,
  type CloudRelayUsageSnapshot,
  type CloudStatusSnapshot,
  type ContentDescriptor,
  type DeviceBinding,
  EngineError,
  type EngineCandidate,
  type EngineDevice,
  type EngineEvent,
  type EngineOperation,
  type EngineSettings,
  type EngineStateSnapshot,
  type FileCacheState,
  type HistoryFolder,
  type HistoryItem,
  type HistoryPage,
  type HistorySearchCountsResult,
  type HistorySearchHit,
  type HistorySearchPage,
  type ImagePreviewResult,
  type KeyboardExtensionStatus,
  type MigrationProgress,
  type MigrationRunResult,
  type NearbyState,
  type NearbyPairingPeer,
  type PairingCode,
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

const DAY_MS = 24 * 3_600_000;

function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function asStringArray(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : [];
}

function asNumber(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

function normalizeHistoryKindForFilter(kind: string): string {
  if (kind === "file") return "files";
  if (kind === "html") return "text";
  return kind;
}

function normalizeHistoryKindForSearch(kind: string): string {
  if (kind === "file") return "files";
  if (kind === "html") return "richtext";
  return kind;
}

function searchableTextForRecord(record: DemoHistoryRecord): string {
  if (record.text) return record.text;
  if (record.files && record.files.length > 0) {
    return record.files
      .map((part) => part.name ?? part.mime)
      .filter(Boolean)
      .join(" ");
  }
  return record.item.id;
}

function findHighlights(text: string, terms: string[]): Array<{ start: number; end: number }> {
  const lower = text.toLowerCase();
  const ranges: Array<{ start: number; end: number }> = [];
  for (const term of terms) {
    const needle = term.toLowerCase();
    if (!needle) continue;
    const idx = lower.indexOf(needle);
    if (idx >= 0) {
      ranges.push({ start: idx, end: idx + needle.length });
    }
  }
  return ranges;
}

interface DemoInternalState {
  instanceId: string;
  revision: number;
  historyRevision: number;
  settingsRevision: number;
  nextIdSeq: number;
  self: { id: string; name: string };
  setupState: SetupFlowState;
  setupSourceDetection: SourceDetectionResult;
  capabilities: Capabilities;
  settings: EngineSettings;
  history: DemoHistoryRecord[];
  devices: EngineDevice[];
  candidates: EngineCandidate[];
  received: ReceivedContent[];
  operations: EngineOperation[];
  actions: ActionInfo[];
  incomingShares: DemoIncomingShareSeed[];
  pairingCode: PairingCode | null;
  nearbySeed?: DemoNearbySeed;
  cloudStatus: CloudStatusSnapshot;
  cloudUsage: CloudRelayUsageSnapshot | null;
  backgroundSync: BackgroundSyncStatus;
  smsCodeAutoCapture: boolean;
  keyboardStatus: KeyboardExtensionStatus;
  shortcutPreferences: ShortcutPreferences;
  telemetry: TelemetryState;
  diagnosticLogLevel: DiagnosticLogLevelState;
  activeScreen: string;
  lastCopiedText: string;
  automaticCapture: boolean;
  autoApplyReceived: boolean;
  shareSessionActive: boolean;
}

function buildDemoState(seed?: DemoRuntimeSeed): DemoInternalState {
  const now = Date.now();
  const baseDoc: DemoSeedDocument = seed?.sceneId
    ? (resolveDemoSeedForScene(seed.sceneId, seed.seedDocument as DemoSeedDocument | undefined) ??
        loadDefaultDemoSeedDocument())
    : seed?.seedDocument
      ? (seed.seedDocument as DemoSeedDocument)
      : loadDefaultDemoSeedDocument();
  const hydrated = hydrateDemoSeedDocument(baseDoc, now);
  const stage = seed?.initialStage ?? hydrated.initialStage;
  const self = seed?.self ? clone(seed.self) : clone(hydrated.self);
  const settings = seed?.settings ? clone(seed.settings) : clone(hydrated.settings);
  const setupComplete = stage === "main";
  const setupSourceDetection: SourceDetectionResult = seed?.setupSource
    ? clone(seed.setupSource)
    : clone(hydrated.setupSource);

  return {
    instanceId: "demo-instance-1",
    revision: 1,
    historyRevision: 1,
    settingsRevision: 1,
    nextIdSeq: 100,
    self,
    setupState: {
      complete: setupComplete,
      source: setupSourceDetection.source,
      source_kind: setupSourceDetection.source_kind,
      requires_unlock: setupSourceDetection.requires_unlock,
      default_source: setupSourceDetection.source,
    },
    setupSourceDetection,
    capabilities: seed?.capabilities ? clone(seed.capabilities) : clone(hydrated.capabilities),
    settings,
    history: seed?.history ? clone(seed.history) : clone(hydrated.history),
    devices: seed?.devices ? clone(seed.devices) : clone(hydrated.devices),
    candidates: seed?.candidates ? clone(seed.candidates) : clone(hydrated.candidates),
    received: seed?.received ? clone(seed.received) : clone(hydrated.received),
    operations: seed?.operations ? clone(seed.operations) : clone(hydrated.operations),
    actions: createDefaultDemoActions(),
    incomingShares: seed?.incomingShares
      ? clone(seed.incomingShares)
      : clone(hydrated.incomingShares),
    pairingCode:
      seed?.pairingCode !== undefined ? clone(seed.pairingCode) : clone(hydrated.pairingCode),
    nearbySeed:
      seed?.nearby !== undefined
        ? clone(seed.nearby)
        : hydrated.nearby !== undefined
          ? clone(hydrated.nearby)
          : undefined,
    cloudStatus: seed?.cloudStatus ? clone(seed.cloudStatus) : clone(hydrated.cloudStatus),
    cloudUsage:
      seed?.cloudUsage !== undefined
        ? clone(seed.cloudUsage)
        : clone(hydrated.cloudUsage),
    backgroundSync: seed?.backgroundSync
      ? clone(seed.backgroundSync)
      : clone(hydrated.backgroundSync),
    smsCodeAutoCapture: false,
    keyboardStatus: seed?.keyboardStatus
      ? clone(seed.keyboardStatus)
      : clone(hydrated.keyboardStatus),
    shortcutPreferences: seed?.shortcutPreferences
      ? clone(seed.shortcutPreferences)
      : clone(hydrated.shortcutPreferences),
    telemetry: seed?.telemetry ? clone(seed.telemetry) : clone(hydrated.telemetry),
    diagnosticLogLevel: {
      local: {
        configured_level: "info",
        effective_level: "info",
        source: "config",
        expires_at_ms: null,
        dropped_records: 0,
      },
      remote: {
        configured_level: "warn",
        effective_level: "warn",
        source: "config",
        expires_at_ms: null,
        dropped_records: 0,
      },
      telemetry_enabled: false,
      remote_logs_enabled: false,
    },
    activeScreen: "Main",
    lastCopiedText: "",
    automaticCapture: true,
    autoApplyReceived: false,
    shareSessionActive: false,
  };
}

const DEMO_NEARBY_PEERS: readonly NearbyPairingPeer[] = [
  { handle: 'demo-nearby-1', instance: '0123456789abcdef0123456789abcdef', label: '4821' },
  { handle: 'demo-nearby-2', instance: 'fedcba9876543210fedcba9876543210', label: '7352' },
];

const DEMO_VERIFY_DEVICE: EngineDevice = {
  id: 'demo-macbook-pro',
  name: 'Mark 的 MacBook Pro',
  reported_name: 'Mark 的 MacBook Pro',
  trust: 'pending',
  fingerprint: 'A72C 09BF 83D1 E564 72A8 F9C0 16BE 4D35',
  revision: 1,
  lan_request_id: 'demo-lan-req-1',
  updated_ms: 0,
  device_info: { kind: 'computer', os: 'macos' },
  bindings: [
    {
      id: 'demo-cross-binding-1',
      instance_id: 'builtin.tailcat',
      state: 'pending',
      sync_enabled: true,
      revision: 1,
      connection: 'connecting',
    },
    {
      id: 'demo-lan-binding-1',
      instance_id: 'engine:lan',
      state: 'pending',
      sync_enabled: true,
      revision: 1,
      connection: 'connecting',
    },
  ],
};

export function createDemoEngineRuntime(initialSeed?: DemoRuntimeSeed): UnicEngineRuntime {
  let external = { enabled: false, listen: "127.0.0.1:17420", allow_read: true, allow_write: true };
  let state = buildDemoState(initialSeed);
  let nearby: NearbyState | undefined;

  const eventListeners = new Set<(eventJSON: string) => void>();
  const resyncListeners = new Set<(reason: string) => void>();
  const migrationListeners = new Set<(progress: MigrationProgress) => void>();
  const clipboardListeners = new Set<(payload: ClipboardChangedEvent) => void>();
  const incomingShareListeners = new Set<() => void>();
  const backgroundSyncListeners = new Set<(reason: string) => void>();
  const updateProgressListeners = new Set<
    (payload: { progress: number; bytesReceived: number; totalBytes: number }) => void
  >();

  const subscribe = <T,>(set: Set<T>, cb: T): RuntimeSubscription => {
    set.add(cb);
    return {
      remove: () => {
        set.delete(cb);
      },
    };
  };

  const emitEvent = (kind: string, objects?: Array<{ type: string; id: string }>) => {
    state.revision += 1;
    const event: EngineEvent = {
      instance_id: state.instanceId,
      revision: String(state.revision),
      at_ms: Date.now(),
      kind,
      objects,
    };
    const serialized = JSON.stringify(event);
    for (const listener of eventListeners) {
      listener(serialized);
    }
  };

  const emitResync = (reason: string) => {
    for (const listener of resyncListeners) {
      listener(reason);
    }
  };

  const emitBackgroundSyncChanged = (reason: string) => {
    for (const listener of backgroundSyncListeners) {
      listener(reason);
    }
  };

  const nextId = (prefix: string) => {
    state.nextIdSeq += 1;
    return `${prefix}-${state.nextIdSeq}`;
  };

  const buildSnapshot = (): EngineStateSnapshot => ({
    instance_id: state.instanceId,
    revision: String(state.revision),
    lifecycle: "running",
    runtime: "demo",
    self: clone(state.self),
    settings: {
      revision: String(state.settingsRevision),
      value: clone(state.settings),
    },
    capabilities: clone(state.capabilities),
    devices: clone(state.devices),
    pairing_code: state.pairingCode
      ? { active: true, expires_at_ms: state.pairingCode.expires_at_ms }
      : { active: false },
    operations: clone(state.operations),
    received: clone(state.received),
    history_revision: String(state.historyRevision),
  });

  const matchesListFilter = (
    record: DemoHistoryRecord,
    filter?: Record<string, unknown>,
  ): boolean => {
    if (!filter) return true;
    const { item } = record;
    const fromMs = asNumber(filter.created_from_ms);
    if (fromMs !== undefined && item.created_at_ms < fromMs) return false;
    const beforeMs = asNumber(filter.created_before_ms);
    if (beforeMs !== undefined && item.created_at_ms >= beforeMs) return false;

    const tags = asStringArray(filter.tags);
    if (tags.length > 0 && !tags.every((tag) => item.tags.includes(tag))) {
      return false;
    }

    const kinds = asStringArray(filter.kinds);
    if (kinds.length > 0) {
      const normalized = normalizeHistoryKindForFilter(item.kind);
      if (!kinds.includes(item.kind) && !kinds.includes(normalized)) {
        return false;
      }
    }

    const originKinds = asStringArray(filter.origin_kinds);
    if (originKinds.length > 0 && !originKinds.includes(item.origin.kind)) {
      return false;
    }

    return true;
  };

  const matchesSearchQuery = (
    record: DemoHistoryRecord,
    query: Record<string, unknown>,
  ): boolean => {
    const { item } = record;
    const fromMs = asNumber(query.created_from_ms);
    if (fromMs !== undefined && item.created_at_ms < fromMs) return false;
    const beforeMs = asNumber(query.created_before_ms);
    if (beforeMs !== undefined && item.created_at_ms >= beforeMs) return false;

    const tags = asStringArray(query.tags);
    if (tags.length > 0 && !tags.every((tag) => item.tags.includes(tag))) {
      return false;
    }

    const types = asStringArray(query.types);
    if (types.length > 0) {
      const normalized = normalizeHistoryKindForSearch(item.kind);
      if (!types.includes(item.kind) && !types.includes(normalized)) {
        return false;
      }
    }

    if (Array.isArray(query.sources) && query.sources.length > 0) {
      const matchedSource = query.sources.some((src) => {
        if (!src || typeof src !== "object") return false;
        const source = src as { kind?: string; device_id?: string };
        if (source.kind === "local") {
          return (
            item.origin.kind === "local_system" ||
            item.origin.kind === "explicit" ||
            item.origin.kind === "action"
          );
        }
        if (source.kind === "remote_device") return item.origin.kind === "remote_device";
        if (source.kind === "migration") return item.origin.kind === "migration";
        if (source.kind === "external") return item.origin.kind === "external";
        if (source.kind === "device") {
          return item.origin.kind === "remote_device" && item.origin.device_id === source.device_id;
        }
        return false;
      });
      if (!matchedSource) return false;
    }

    const terms = asStringArray(query.text_terms);
    if (terms.length > 0) {
      const haystack = searchableTextForRecord(record).toLowerCase();
      if (!terms.every((term) => haystack.includes(term.toLowerCase()))) {
        return false;
      }
    }

    return true;
  };

  const createSendOperation = (historyID: string, deviceIds?: string[]): EngineOperation => {
    const now = Date.now();
    const targetIds =
      deviceIds && deviceIds.length > 0
        ? deviceIds
        : state.devices
            .filter(
              (d) =>
                d.trust === "trusted" &&
                (d.bindings ?? []).some((b) => b.state === "authorized" && b.sync_enabled),
            )
            .map((d) => d.id);

    const record = state.history.find((rec) => rec.item.id === historyID);
    const totalBytes = Math.max(record?.item.total_bytes ?? 512_000, 1_536_000);
    const opId = nextId("demo-op");
    const reqId = nextId("demo-req");

    const op: EngineOperation = {
      id: opId,
      request_id: reqId,
      kind: "send",
      history_id: historyID,
      created_at_ms: now,
      updated_at_ms: now,
      phase: "sending",
      targets: targetIds.map((peerId) => {
        const device = state.devices.find((d) => d.id === peerId);
        const connected = (device?.bindings ?? []).some((b) => b.connection === "connected");
        return {
          backend_id: "tailcat",
          peer_id: peerId,
          target_id: peerId,
          state: "sending",
          transport_route: connected ? "p2p" : "relay",
          progress: {
            bytes_sent: Math.round(totalBytes * 0.25),
            total_bytes: totalBytes,
          },
        };
      }),
    };
    state.operations = [op, ...state.operations].slice(0, 20);
    emitEvent("operations", [{ type: "operation", id: op.id }]);

    // Progress through realistic transfer stages so SendSheet & HomeTransferDock animate naturally.
    setTimeout(() => {
      const current = state.operations.find((entry) => entry.id === opId);
      if (!current || current.phase !== "sending") return;
      current.updated_at_ms = Date.now();
      current.targets = (current.targets ?? []).map((target) => ({
        ...target,
        state: "sending",
        progress: {
          bytes_sent: Math.round(totalBytes * 0.72),
          total_bytes: totalBytes,
        },
      }));
      emitEvent("operations", [{ type: "operation", id: opId }]);
    }, 550);

    setTimeout(() => {
      const current = state.operations.find((entry) => entry.id === opId);
      if (!current || current.phase !== "sending") return;
      current.phase = "succeeded";
      current.updated_at_ms = Date.now();
      current.targets = (current.targets ?? []).map((target) => {
        const isRelay = target.transport_route === "relay";
        return {
          ...target,
          state: "sent",
          receipt_stage: isRelay ? "relay_stored" : "remote_received",
          progress: {
            bytes_sent: totalBytes,
            total_bytes: totalBytes,
          },
        };
      });
      emitEvent("operations", [{ type: "operation", id: opId }]);
    }, 1_200);

    return op;
  };

  let demoReceiveCounter = 0;

  const startDemoReceive = (): EngineOperation => {
    const now = Date.now();
    const opId = nextId("demo-recv-op");
    const reqId = nextId("demo-recv-req");
    const historyId = nextId("demo-recv-hist");
    const receiptId = nextId("demo-receipt");
    const peer =
      state.devices.find((d) => d.trust === "trusted") ?? state.devices[0];
    const peerId = peer?.id ?? "macbook-pro";
    const peerName = peer?.name ?? "MacBook Pro";
    const sampleFiles = [
      { name: "Q4_Design_Review.pdf", bytes: 24_600_000, mime: "application/pdf" },
      { name: "Release_Assets_2026.zip", bytes: 38_400_000, mime: "application/zip" },
      { name: "Keynote_Final_Deck.pdf", bytes: 19_200_000, mime: "application/pdf" },
    ];
    const sample = sampleFiles[demoReceiveCounter++ % sampleFiles.length];
    const totalBytes = sample.bytes;

    const op: EngineOperation = {
      id: opId,
      request_id: reqId,
      kind: "receive",
      history_id: historyId,
      created_at_ms: now,
      updated_at_ms: now,
      phase: "receiving",
      receive: {
        backend_id: "tailcat",
        peer_id: peerId,
        state: "receiving",
        content_kind: "file",
        file_count: 1,
        transport_route: "lan_direct",
        progress: {
          bytes_received: Math.round(totalBytes * 0.12),
          total_bytes: totalBytes,
          part_index: 0,
          part_count: 1,
        },
      },
    };
    state.operations = [op, ...state.operations].slice(0, 20);
    emitEvent("operations", [{ type: "operation", id: opId }]);

    const steps = [0.28, 0.46, 0.65, 0.84, 0.96];
    steps.forEach((fraction, idx) => {
      setTimeout(() => {
        const current = state.operations.find((entry) => entry.id === opId);
        if (!current || current.phase !== "receiving" || !current.receive) return;
        current.updated_at_ms = Date.now();
        current.receive = {
          ...current.receive,
          progress: {
            bytes_received: Math.round(totalBytes * fraction),
            total_bytes: totalBytes,
            part_index: 0,
            part_count: 1,
          },
        };
        emitEvent("operations", [{ type: "operation", id: opId }]);
      }, (idx + 1) * 950);
    });

    setTimeout(() => {
      const current = state.operations.find((entry) => entry.id === opId);
      if (!current || current.phase !== "receiving" || !current.receive) return;
      const doneAt = Date.now();
      current.phase = "succeeded";
      current.updated_at_ms = doneAt;
      current.receive = {
        ...current.receive,
        state: "committed",
        progress: {
          bytes_received: totalBytes,
          total_bytes: totalBytes,
          part_index: 0,
          part_count: 1,
        },
      };

      const content: ContentDescriptor = {
        id: nextId("demo-content"),
        total_size: totalBytes,
        parts: [
          {
            id: nextId("demo-part"),
            kind: "file",
            name: sample.name,
            mime: sample.mime,
            size: totalBytes,
          },
        ],
      };

      const record: DemoHistoryRecord = {
        item: {
          id: historyId,
          revision: "1",
          kind: "files",
          origin: { kind: "remote_device", device_id: peerId },
          created_at_ms: doneAt,
          updated_at_ms: doneAt,
          expires_at_ms: doneAt + 30 * DAY_MS,
          tags: [],
          parts: [
            {
              available: true,
              kind: "file",
              mime: sample.mime,
              size: totalBytes,
            },
          ],
          total_bytes: totalBytes,
          sync_state: "synced",
        },
        files: [
          {
            id: content.parts[0].id,
            kind: "file",
            name: sample.name,
            mime: sample.mime,
            size: totalBytes,
          },
        ],
      };
      state.history = [record, ...state.history];
      state.historyRevision += 1;
      state.received = [
        {
          receipt_id: receiptId,
          content,
          peer_id: peerId,
          delivery_mode: "live",
          received_at_ms: doneAt,
          expires_at_ms: doneAt + 30 * 60 * 1000,
          apply_state: "available",
          history_id: historyId,
        },
        ...state.received,
      ];
      emitEvent("operations", [{ type: "operation", id: opId }]);
      emitEvent("history", [{ type: "history", id: historyId }]);
      emitEvent("received", [{ type: "received", id: receiptId }]);
    }, (steps.length + 1) * 950);

    return op;
  };

  const appendTextRecord = (text: string, deviceIds?: string[]): SubmissionResult => {
    const now = Date.now();
    const id = nextId("demo");
    const item: HistoryItem = {
      id,
      revision: "1",
      kind: "text",
      origin: { kind: "explicit" },
      created_at_ms: now,
      updated_at_ms: now,
      expires_at_ms: now + 30 * DAY_MS,
      tags: [],
      parts: [{ available: true, kind: "representation", mime: "text/plain", size: text.length }],
      total_bytes: text.length,
      sync_state: "synced",
    };
    state.history = [{ item, text }, ...state.history];
    state.historyRevision += 1;
    emitEvent("history", [{ type: "history", id }]);
    const op = createSendOperation(id, deviceIds);
    return {
      request_id: op.request_id,
      history_id: id,
      phase: "succeeded",
      sync_disposition: "queued",
      operation_id: op.id,
    };
  };

  return {
    kind: "demo",

    resetDemoState(seed?: DemoRuntimeSeed) {
      state = buildDemoState(seed ?? initialSeed);
      emitResync("demo-reset");
      if (state.incomingShares.length > 0) {
        for (const listener of incomingShareListeners) {
          listener();
        }
      }
    },

    applyDemoScene(sceneId: string, overrides?: Record<string, unknown>): boolean {
      const resolved = resolveDemoSeedForScene(
        sceneId,
        overrides as DemoSeedDocument | undefined,
      );
      if (!resolved) return false;
      state = buildDemoState({ seedDocument: resolved as unknown as Record<string, unknown> });
      emitResync("demo-reset");
      if (state.incomingShares.length > 0) {
        for (const listener of incomingShareListeners) {
          listener();
        }
      }
      return true;
    },

    listDemoScenes() {
      return listDemoSceneSummaries();
    },

    addIncomingShareListener: (cb) => subscribe(incomingShareListeners, cb),
    getBackgroundSyncEnabled: async () => state.backgroundSync.enabled,
    setBackgroundSyncEnabled: async (enabled) => {
      state.backgroundSync = {
        ...state.backgroundSync,
        enabled,
        running: enabled && !state.backgroundSync.temp_disabled,
      };
      emitBackgroundSyncChanged("toggle");
      return state.backgroundSync.enabled;
    },
    getSmsCodeAutoCaptureEnabled: async () => state.smsCodeAutoCapture,
    setSmsCodeAutoCaptureEnabled: async (enabled) => {
      state.smsCodeAutoCapture = enabled;
      return state.smsCodeAutoCapture;
    },
    getBackgroundSyncStatus: async () => clone(state.backgroundSync),
    updateBackgroundSyncConfig: async (patch) => {
      state.backgroundSync = {
        ...state.backgroundSync,
        ...patch,
      };
      state.backgroundSync.running =
        state.backgroundSync.enabled && !state.backgroundSync.temp_disabled;
      emitBackgroundSyncChanged("config");
      return clone(state.backgroundSync);
    },
    requestIgnoreBatteryOptimizations: async () => {
      state.backgroundSync.ignoring_battery_optimizations = true;
      emitBackgroundSyncChanged("battery");
      return true;
    },
    requestOverlayPermission: async () => true,
    requestShizukuPermission: async () => true,
    openShizukuAppOrGuide: async () => true,
    resolveBackgroundClipboardRestriction: async () => true,
    addBackgroundSyncStateListener: (cb) => subscribe(backgroundSyncListeners, cb),
    listIncomingShares: async () => state.incomingShares.map((entry) => entry.id),
    setShareSessionActive: async (active) => {
      state.shareSessionActive = active;
    },
    saveIncomingShare: async (id) => {
      const idx = state.incomingShares.findIndex((entry) => entry.id === id);
      if (idx === -1) return null;
      const [share] = state.incomingShares.splice(idx, 1);
      if (share.history_id) {
        const existing = state.history.find((rec) => rec.item.id === share.history_id);
        if (existing) {
          return {
            request_id: nextId("demo-share-req"),
            history_id: existing.item.id,
            phase: "succeeded",
          };
        }
      }
      const text = share.text ?? "Shared from Unic Demo";
      const now = Date.now();
      const historyId = nextId("demo-share");
      const item: HistoryItem = {
        id: historyId,
        revision: "1",
        kind: "text",
        origin: { kind: "explicit" },
        created_at_ms: now,
        updated_at_ms: now,
        expires_at_ms: now + 30 * DAY_MS,
        tags: [],
        parts: [{ available: true, kind: "representation", mime: "text/plain", size: text.length }],
        total_bytes: text.length,
        sync_state: "local_only",
      };
      state.history = [{ item, text }, ...state.history];
      state.historyRevision += 1;
      emitEvent("history", [{ type: "history", id: historyId }]);
      return {
        request_id: nextId("demo-share-req"),
        history_id: historyId,
        phase: "succeeded",
      };
    },
    getKeyboardExtensionStatus: async () => clone(state.keyboardStatus),
    setKeyboardPreferences: async (soundEnabled, hapticEnabled, autoSyncEnabled = true) => {
      state.keyboardStatus = {
        ...state.keyboardStatus,
        sound_enabled: soundEnabled,
        haptic_enabled: hapticEnabled,
        auto_sync_enabled: autoSyncEnabled,
      };
      return clone(state.keyboardStatus);
    },
    syncKeyboardSnapshot: async () => ({ count: state.history.length }),
    getShortcutPreferences: async () => clone(state.shortcutPreferences),
    setShortcutDefaultTargetDevice: async (deviceId) => {
      state.shortcutPreferences = { default_target_device_id: deviceId };
      return clone(state.shortcutPreferences);
    },
    openShortcutsApp: async () => true,
    addEventListener: (cb) => subscribe(eventListeners, cb),
    addResyncListener: (cb) => subscribe(resyncListeners, cb),
    addMigrationProgressListener: (cb) => subscribe(migrationListeners, cb),
    addClipboardChangedListener: (cb) => subscribe(clipboardListeners, cb),

    openSetupFlow: async () => clone(state.setupState),
    recordStartup: () => {},
    beginStartupResume: () => {},
    setSmoothnessScreen: (screen) => {
      state.activeScreen = screen;
    },
    getSmoothnessSnapshot: async () => createDefaultDemoSmoothness(state.activeScreen),
    resetSmoothnessMetrics: () => {},
    getSetupState: async () => clone(state.setupState),
    detectSetupSource: async (dir = "") => {
      if (dir && dir.trim().length > 0) {
        state.setupSourceDetection = {
          status: "found",
          source: dir.trim(),
          source_kind: "v1_vault",
          requires_unlock: false,
        };
        state.setupState = {
          ...state.setupState,
          source: dir.trim(),
          source_kind: "v1_vault",
          requires_unlock: false,
        };
      }
      return clone(state.setupSourceDetection);
    },
    selectSetupCustomSource: async () => ({
      cancelled: false,
      source: "/demo/custom-vault",
      source_kind: "v1_vault",
      requires_unlock: false,
    }),
    beginLaterMigration: async () => {
      state.setupState = {
        ...state.setupState,
        complete: false,
      };
      state.setupSourceDetection = {
        status: "found",
        source: "/demo/legacy-vault",
        source_kind: "v1_vault",
        requires_unlock: false,
      };
    },
    runSetupMigration: async () => {
      const total = state.history.length;
      for (const listener of migrationListeners) {
        listener({ stage: "import", processed: total, total });
        listener({ stage: "verify", processed: total, total });
      }
      return {
        status: "complete",
        total,
        imported: total,
        recoverable: 0,
        skipped: 0,
        failed: 0,
        missing_parts: 0,
        verified: total,
        verification_failed: 0,
        tags: 3,
        tag_failures: 0,
        unsupported_tags: 0,
        tag_mismatches: 0,
        tags_repaired: 0,
        tag_repairs_skipped: 0,
        colors_imported: 0,
        colors_preserved: 0,
        colors_missing: 0,
        colors_verified: 0,
        color_failures: 0,
      };
    },
    cancelSetupMigration: async () => {},
    markSetupComplete: async () => {
      state.setupState = { ...state.setupState, complete: true };
    },

    initializeEngine: async (deviceName) => {
      if (deviceName && deviceName.trim()) {
        state.self.name = deviceName.trim();
        state.settings.device_name = deviceName.trim();
      }
      return buildSnapshot();
    },
    shutdownEngine: async () => {},
    getState: async () => buildSnapshot(),
    getTelemetryState: async () => clone(state.telemetry),
    setTelemetryEnabled: async (enabled) => {
      state.telemetry = { configured_enabled: enabled, effective_enabled: enabled };
      state.diagnosticLogLevel = {
        ...state.diagnosticLogLevel,
        telemetry_enabled: enabled,
        remote_logs_enabled: enabled,
      };
      return clone(state.telemetry);
    },
    exportRecentDiagnosticLogs: async () =>
      JSON.stringify([
        {
          ts_ms: Date.now(),
          level: "info",
          runtime: "demo",
          msg: "Demo runtime diagnostic log sample",
        },
      ]),
    recordException: async () => {},
    getDiagnosticLogLevelState: async () => clone(state.diagnosticLogLevel),
    setLocalLogLevelOverride: async (level, durationSeconds, reset) => {
      if (reset) {
        state.diagnosticLogLevel = {
          ...state.diagnosticLogLevel,
          local: {
            ...state.diagnosticLogLevel.local,
            effective_level: state.diagnosticLogLevel.local.configured_level,
            source: "config",
            expires_at_ms: null,
          },
        };
      } else {
        state.diagnosticLogLevel = {
          ...state.diagnosticLogLevel,
          local: {
            ...state.diagnosticLogLevel.local,
            effective_level: level || "debug",
            source: "override",
            expires_at_ms: Date.now() + durationSeconds * 1000,
          },
        };
      }
      return clone(state.diagnosticLogLevel);
    },
    exportDiagnosticArchive: async (): Promise<DiagnosticArchiveResult> => ({
      saved: true,
      file_name: "unic-demo-diagnostics.zip",
      size_bytes: 24_576,
      log_file_count: 2,
      warnings: [],
    }),
    getCapabilities: async () => clone(state.capabilities),
    updateSettings: async (req): Promise<SettingsState> => {
      if (req.expected_revision !== String(state.settingsRevision)) {
        throw new EngineError({
          code: "conflict",
          message: "Settings revision mismatch",
        });
      }
      const tp = req.value.sync.transport_policy;
      if (tp?.enabled && !tp.p2p && !tp.cloud && !tp.lan_direct) {
        throw new EngineError({
          code: "invalid_argument",
          message: "sync.transport_policy: at least one transport must be enabled",
        });
      }
      state.settings = clone(req.value);
      if (req.relay_access_key !== undefined && state.settings.sync.relay) {
        state.settings.sync.relay.has_access_key = req.relay_access_key.length > 0;
      }
      state.self.name = state.settings.device_name || state.self.name;
      state.settingsRevision += 1;
      emitEvent("settings");
      return {
        revision: String(state.settingsRevision),
        value: clone(state.settings),
      };
    },
    getCloudStatus: async () => clone(state.cloudStatus),
    getCloudRelayUsage: async () => {
      if (!state.cloudUsage) {
        state.cloudUsage = hydrateDemoSeedDocument(loadDefaultDemoSeedDocument()).cloudUsage;
      }
      if (!state.cloudUsage) {
        throw new EngineError({ code: "unavailable", message: "Cloud relay usage unavailable" });
      }
      return clone(state.cloudUsage);
    },
    finishCloudLogin: async (req) => {
      const defaults = hydrateDemoSeedDocument(loadDefaultDemoSeedDocument());
      state.cloudStatus = {
        ...defaults.cloudStatus,
        signed_in: true,
        state: "active",
        cloud_url: req.cloud_url || "https://cloud.uniclipboard.app",
        device_name: req.device_name || state.self.name,
      };
      state.cloudUsage = defaults.cloudUsage;
      if (req.auto_enable_relay && state.settings.sync.relay) {
        state.settings.sync.relay.enabled = true;
        state.settingsRevision += 1;
        emitEvent("settings");
      }
      return clone(state.cloudStatus);
    },
    ensureCloudRelay: async () => {
      if (!state.cloudStatus.signed_in) {
        state.cloudStatus = hydrateDemoSeedDocument(loadDefaultDemoSeedDocument()).cloudStatus;
      }
      if (state.settings.sync.relay) {
        state.settings.sync.relay.enabled = true;
        state.settingsRevision += 1;
        emitEvent("settings");
      }
      return clone(state.cloudStatus);
    },
    refreshRelay: async () => {},
    logoutCloud: async () => {
      state.cloudStatus = { signed_in: false, state: "signed_out" };
      state.cloudUsage = null;
      return clone(state.cloudStatus);
    },
    deleteCloudAccount: async () => {
      state.cloudStatus = { signed_in: false, state: "signed_out" };
      state.cloudUsage = null;
      return clone(state.cloudStatus);
    },

    getFileCacheState: async (): Promise<FileCacheState> => {
      const storedBytes = state.history.reduce((sum, rec) => sum + rec.item.total_bytes, 0);
      return {
        stored_bytes: storedBytes,
        reserved_bytes: 0,
        total_bytes: storedBytes + 181 * 1024 * 1024,
        app_bytes: 95 * 1024 * 1024,
        received_bytes: 76 * 1024 * 1024,
        database_bytes: 4 * 1024 * 1024,
        cache_bytes: storedBytes,
      };
    },
    setAutomaticCapture: async (enabled) => {
      state.automaticCapture = enabled;
    },
    setAutoApplyReceived: async (enabled) => {
      state.autoApplyReceived = enabled;
    },
    clearHistoryPreviews: async () => {},
    reconcileHistoryPreviews: async () => {},
    historyFileMetadata: async (id): Promise<PartDescriptor[] | null> => {
      const found = state.history.find((rec) => rec.item.id === id);
      return found?.files ? clone(found.files) : null;
    },
    listHistoryFolder: async (id): Promise<HistoryFolder> => {
      const found = state.history.find((rec) => rec.item.id === id);
      return {
        entries: found?.folderEntries ? clone(found.folderEntries) : [],
        truncated: false,
      };
    },
    copyPairingTicket: async (text) => {
      state.lastCopiedText = text;
    },
    copyPlainText: async (text) => {
      state.lastCopiedText = text;
    },
    pickAndCommitImage: async (): Promise<PickAndCommitFileResult> => {
      const now = Date.now();
      const id = nextId("demo");
      const iconUri = resolveDemoIconUri();
      const item: HistoryItem = {
        id,
        revision: "1",
        kind: "image",
        origin: { kind: "explicit" },
        created_at_ms: now,
        updated_at_ms: now,
        expires_at_ms: now + 30 * DAY_MS,
        tags: [],
        parts: [{ available: true, kind: "representation", mime: "image/png", size: 128_000 }],
        total_bytes: 128_000,
        sync_state: "synced",
      };
      state.history = [
        {
          item,
          imageUri: iconUri,
          files: [{ id: `part-${id}`, kind: "representation", mime: "image/png", name: "Photo.png", size: 128_000 }],
        },
        ...state.history,
      ];
      state.historyRevision += 1;
      emitEvent("history", [{ type: "history", id }]);
      const op = createSendOperation(id);
      return {
        cancelled: false,
        submission: {
          request_id: op.request_id,
          history_id: id,
          phase: "succeeded",
          sync_disposition: "queued",
          operation_id: op.id,
        },
      };
    },
    scanQRCode: async () => null,
    exportHistoryMedia: async () => true,
    shareHistoryMedia: async () => {},

    listHistory: async (req = {}): Promise<HistoryPage> => {
      const limit = req.limit ?? 50;
      const offset = req.cursor ? Number.parseInt(req.cursor, 10) || 0 : 0;
      const filtered = state.history.filter((rec) => matchesListFilter(rec, req.filter));
      const slice = filtered.slice(offset, offset + limit);
      const nextOffset = offset + slice.length;
      return {
        items: slice.map((rec) => clone(rec.item)),
        next_cursor: nextOffset < filtered.length ? String(nextOffset) : undefined,
        history_revision: String(state.historyRevision),
      };
    },
    getHistoryItem: async (historyID): Promise<HistoryItem> => {
      const found = state.history.find((rec) => rec.item.id === historyID);
      if (!found) {
        throw new EngineError({ code: "not_found", message: `History item ${historyID} not found` });
      }
      return clone(found.item);
    },
    readHistoryTextPreview: async (historyID, maxBytes = 512): Promise<TextPreview> => {
      const found = state.history.find((rec) => rec.item.id === historyID);
      const text = found?.text ?? "";
      const truncated = text.length > maxBytes;
      return {
        text: truncated ? text.slice(0, maxBytes) : text,
        html: found?.html,
        truncated,
      };
    },
    readHistoryFullText: async (historyID, maxBytes = 2_097_152): Promise<TextPreview> => {
      const found = state.history.find((rec) => rec.item.id === historyID);
      const text = found?.text ?? "";
      const truncated = text.length > maxBytes;
      return {
        text: truncated ? text.slice(0, maxBytes) : text,
        html: found?.html,
        truncated,
      };
    },
    exportHistoryImagePreview: async (historyID): Promise<ImagePreviewResult> => {
      const found = state.history.find((rec) => rec.item.id === historyID);
      const part = found?.files?.[0];
      return {
        part: part ? clone(part) : undefined,
        mime: part?.mime ?? "image/png",
        name: part?.name ?? "image.png",
        bytes_written: part?.size ?? 128_000,
        uri: found?.imageUri ?? "",
      };
    },
    updateHistoryItem: async (req): Promise<HistoryItem> => {
      const idx = state.history.findIndex((rec) => rec.item.id === req.id);
      if (idx === -1) {
        throw new EngineError({ code: "not_found", message: `History item ${req.id} not found` });
      }
      const existing = state.history[idx];
      if (existing.item.revision !== req.expected_revision) {
        throw new EngineError({ code: "conflict", message: "History item revision mismatch" });
      }
      const nextRev = String((Number.parseInt(existing.item.revision, 10) || 1) + 1);
      const updated: HistoryItem = {
        ...existing.item,
        revision: nextRev,
        updated_at_ms: Date.now(),
        tags: req.tags ? [...req.tags] : existing.item.tags,
      };
      state.history[idx] = { ...existing, item: updated };
      state.historyRevision += 1;
      emitEvent("history", [{ type: "history", id: updated.id }]);
      return clone(updated);
    },
    deleteHistoryItem: async (historyID, expectedRevision) => {
      const idx = state.history.findIndex((rec) => rec.item.id === historyID);
      if (idx === -1) return;
      if (state.history[idx].item.revision !== expectedRevision) {
        throw new EngineError({ code: "conflict", message: "History item revision mismatch" });
      }
      state.history.splice(idx, 1);
      state.historyRevision += 1;
      emitEvent("history", [{ type: "history", id: historyID }]);
    },
    listHistoryTags: async () => {
      const tags = new Set<string>();
      for (const rec of state.history) {
        for (const tag of rec.item.tags) {
          tags.add(tag);
        }
      }
      return Array.from(tags).sort();
    },
    searchHistory: async (req): Promise<HistorySearchPage> => {
      const limit = req.limit ?? 50;
      const offset = req.cursor ? Number.parseInt(req.cursor, 10) || 0 : 0;
      const terms = asStringArray(req.query.text_terms);
      const matched = state.history.filter((rec) => matchesSearchQuery(rec, req.query));
      const slice = matched.slice(offset, offset + limit);
      const nextOffset = offset + slice.length;
      const hits: HistorySearchHit[] = slice.map((rec) => {
        const text = searchableTextForRecord(rec);
        return {
          item: clone(rec.item),
          preview: {
            text,
            highlights: findHighlights(text, terms),
          },
        };
      });
      return {
        hits,
        next_cursor: nextOffset < matched.length ? String(nextOffset) : undefined,
        history_revision: String(state.historyRevision),
        evaluated_at_ms: Date.now(),
      };
    },
    countHistorySearches: async (queries): Promise<HistorySearchCountsResult> => ({
      counts: queries.map(
        (query) => state.history.filter((rec) => matchesSearchQuery(rec, query)).length,
      ),
      history_revision: String(state.historyRevision),
      evaluated_at_ms: Date.now(),
    }),
    beginSendSession: async () => nextId("demo-send-session"),
    cancelSendSession: async () => {},
    commitText: async (text, deviceIds) => appendTextRecord(text, deviceIds),
    pickAndCommitFile: async (deviceIds): Promise<PickAndCommitFileResult> => {
      const now = Date.now();
      const id = nextId("demo");
      const item: HistoryItem = {
        id,
        revision: "1",
        kind: "file",
        origin: { kind: "explicit" },
        created_at_ms: now,
        updated_at_ms: now,
        expires_at_ms: now + 30 * DAY_MS,
        tags: [],
        parts: [{ available: true, kind: "file", mime: "application/pdf", size: 245_760 }],
        total_bytes: 245_760,
        sync_state: "synced",
      };
      state.history = [
        {
          item,
          files: [{ id: `part-${id}`, kind: "file", mime: "application/pdf", name: "Shared-Document.pdf", size: 245_760 }],
        },
        ...state.history,
      ];
      state.historyRevision += 1;
      emitEvent("history", [{ type: "history", id }]);
      const op = createSendOperation(id, deviceIds);
      return {
        cancelled: false,
        submission: {
          request_id: op.request_id,
          history_id: id,
          phase: "succeeded",
          sync_disposition: "queued",
          operation_id: op.id,
        },
      };
    },
    resendHistoryItem: async (req): Promise<SubmissionResult> => {
      const op = createSendOperation(req.history_id, req.device_ids);
      return {
        request_id: req.request_id,
        history_id: req.history_id,
        phase: "succeeded",
        sync_disposition: "queued",
        operation_id: op.id,
      };
    },
    externalAccess: async (settings) => {
      if (settings) external = { ...settings, enabled: settings.enabled };
      return { ...external, listening: false };
    },
    externalToken: async () => { throw new Error("unavailable"); },
    listReceived: async () => clone(state.received),
    dismissReceived: async (receiptID) => {
      state.received = state.received.filter((r) => r.receipt_id !== receiptID);
      emitEvent("received");
    },
    applyReceivedToClipboard: async (receiptID) => {
      const target = state.received.find((r) => r.receipt_id === receiptID);
      if (target) {
        target.apply_state = "applied";
        emitEvent("received");
      }
      return { applied: true };
    },
    applyHistoryToClipboard: async (historyID) => {
      const found = state.history.find((rec) => rec.item.id === historyID);
      if (!found) {
        throw new EngineError({ code: "not_found", message: `History item ${historyID} not found` });
      }
      state.lastCopiedText = found.text ?? found.files?.[0]?.name ?? historyID;
      return { applied: true };
    },
    readSystemClipboardAndCommit: async (explicit) => {
      // In demo mode, explicit "+ -> Sync now / Upload clipboard" without an active receive
      // triggers a realistic ~5.7s incoming large-file transfer so Placeholder Card & Transfer Sheet
      // animations can be verified deterministically without network throttling.
      const hasActiveRecv = state.operations.some(
        (op) => op.kind === "receive" && op.phase === "receiving"
      );
      if (explicit !== false && !hasActiveRecv) {
        const recvOp = startDemoReceive();
        return {
          disposition: "committed",
          operation_id: recvOp.id,
        };
      }
      const text = state.lastCopiedText || "Copied from Demo Clipboard";
      const res = appendTextRecord(text);
      return {
        disposition: "committed",
        operation_id: res.operation_id,
      };
    },
    requestClipboardPastePermission: async () => {},
    probeSystemClipboard: async () => {},

    listActions: async () => clone(state.actions),
    runAction: async (req): Promise<ActionResult> => ({
      request_id: req.request_id,
      history_id: req.history_id,
    }),

    nearby: async (req) => {
      if (req.action === "open") {
        const seed = state.nearbySeed;
        const status = seed?.status ?? "ready";
        const defaultLabel =
          status === "denied" || status === "failed" || status === "expired"
            ? ""
            : nearby
              ? String(1000 + Math.floor(Math.random() * 9000))
              : "9263";
        const label = seed?.label !== undefined ? seed.label : defaultLabel;
        const peers =
          seed?.peers !== undefined
            ? clone(seed.peers)
            : status === "ready"
              ? [...DEMO_NEARBY_PEERS]
              : [];
        nearby = {
          window: nextId("nearby"),
          label,
          expires_at_ms: Date.now() + 120_000,
          status,
          peers,
        };
      } else if (!nearby || nearby.window !== req.window) {
        throw new EngineError({ code: "conflict", message: "Window changed" });
      } else if (req.action === "close" || Date.now() >= nearby.expires_at_ms) {
        state.devices = state.devices.filter(d => d.lan_request_id !== req.window);
        nearby.status = req.action === "close" ? "closed" : "expired";
        emitEvent("devices");
      } else if (req.action === "select") {
        const device = clone(DEMO_VERIFY_DEVICE);
        device.id = nextId("nearby-peer");
        device.lan_request_id = req.window;
        if (req.handle === "demo-nearby-2") device.name = device.reported_name = "Mark 的 iPad";
        state.devices.unshift(device);
        nearby.peer_id = device.id;
        nearby.status = "review";
        nearby.peers = [];
      }
      return clone(nearby);
    },
    createPairingCode: async (): Promise<PairingCode> => {
      state.pairingCode = {
        code: "482913",
        expires_at_ms: Date.now() + 5 * 60_000,
      };
      emitEvent("pairing_code");
      return clone(state.pairingCode);
    },
    getPairingCode: async () => {
      if (state.pairingCode && state.pairingCode.expires_at_ms > Date.now()) {
        return clone(state.pairingCode);
      }
      state.pairingCode = null;
      return null;
    },
    cancelPairingCode: async () => {
      state.pairingCode = null;
      emitEvent("pairing_code");
    },
    exportPairingTicket: async (): Promise<SensitiveTicket> => ({
      ticket: "unic-demo-ticket-v2-eyJkZW1vIjp0cnVlfQ",
      expires_at_ms: Date.now() + 5 * 60_000,
    }),
    joinByCode: async (req): Promise<string> => {
      const digits = req.code.replace(/[^0-9]/g, "");
      if (digits === "000000") {
        throw new EngineError({ code: "not_found", message: "Pairing code not found" });
      }
      const now = Date.now();
      const peerId = nextId("demo-peer");
      const newDevice: EngineDevice = {
        id: peerId,
        name: `Paired Device (${digits.slice(-3) || "001"})`,
        reported_name: `Paired Device (${digits.slice(-3) || "001"})`,
        fingerprint: "7a1d9e3c5b2f80461e9a4c7d2f0b8e537a1d9e3c5b2f80461e9a4c7d2f0b8e53",
        trust: "pending",
        revision: 1,
        updated_ms: now,
        device_info: { kind: "computer", os: "macos" },
        bindings: [
          {
            id: `bind-${peerId}`,
            instance_id: "tailcat",
            state: "pending",
            sync_enabled: true,
            revision: 1,
            connection: "connecting",
          },
        ],
      };
      state.devices = [newDevice, ...state.devices];
      const op: EngineOperation = {
        id: nextId("demo-pair-op"),
        request_id: req.request_id,
        kind: "pair",
        created_at_ms: now,
        updated_at_ms: now,
        phase: "running",
        pairing: {
          peer_id: peerId,
          awaiting_local_approval: true,
          awaiting_remote_approval: false,
        },
      };
      state.operations = [op, ...state.operations];
      emitEvent("devices", [{ type: "device", id: peerId }]);
      emitEvent("operations", [{ type: "operation", id: op.id }]);
      return op.id;
    },
    joinByTicket: async (req): Promise<string> => {
      const now = Date.now();
      const peerId = nextId("demo-ticket-peer");
      const newDevice: EngineDevice = {
        id: peerId,
        name: "Ticket Paired Mac",
        reported_name: "Ticket Paired Mac",
        fingerprint: "c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2",
        trust: "pending",
        revision: 1,
        updated_ms: now,
        device_info: { kind: "computer", os: "macos" },
        bindings: [
          {
            id: `bind-${peerId}`,
            instance_id: "tailcat",
            state: "pending",
            sync_enabled: true,
            revision: 1,
            connection: "connecting",
          },
        ],
      };
      state.devices = [newDevice, ...state.devices];
      const op: EngineOperation = {
        id: nextId("demo-pair-op"),
        request_id: req.request_id,
        kind: "pair",
        created_at_ms: now,
        updated_at_ms: now,
        phase: "running",
        pairing: {
          peer_id: peerId,
          awaiting_local_approval: true,
          awaiting_remote_approval: false,
        },
      };
      state.operations = [op, ...state.operations];
      emitEvent("devices", [{ type: "device", id: peerId }]);
      emitEvent("operations", [{ type: "operation", id: op.id }]);
      return op.id;
    },
    getOperation: async (opID) => {
      const found = state.operations.find((op) => op.id === opID);
      if (!found) {
        throw new EngineError({ code: "not_found", message: `Operation ${opID} not found` });
      }
      return clone(found);
    },
    listOperations: async () => clone(state.operations),
    discardReceive: async (opID) => {
      state.operations = state.operations.filter((op) => op.id !== opID);
      emitEvent("operations");
    },
    updateSendLiveActivity: async () => false,
    endSendLiveActivity: async () => false,
    listDevices: async () => clone(state.devices),
    approveDevice: async (req): Promise<EngineDevice> => {
      if (req.lan_request_id || req.lan_action) {
        const peer = state.devices.find((d) => d.id === req.id);
        if (!peer) {
          throw new EngineError({ code: "not_found", message: `Device ${req.id} not found` });
        }
        if (nearby?.status === "review" && nearby.window === req.lan_request_id && nearby.peer_id === req.id) {
          if (req.lan_action === "reject" || req.lan_action === "cancel") {
            state.devices = state.devices.filter(d => d !== peer);
            nearby.status = "failed";
            emitEvent("devices", [{ type: "device", id: peer.id }]);
            return clone(peer);
          }
          if (req.lan_action === "allow" && (peer.trust === "trusted" || peer.fingerprint === req.expected_fingerprint)) {
            peer.bindings = peer.bindings?.filter((b) =>
              b.state === "authorized" ||
              req.bindings.some((choice) => choice.id === b.id && choice.expected_revision === b.revision),
            );
            delete peer.lan_request_id;
            delete peer.lan_request_expires_ms;
            delete peer.lan_request_sent;
            nearby.status = "connected";
          } else {
            throw new EngineError({ code: "conflict", message: "Request changed" });
          }
        } else if (peer.lan_request_id && peer.lan_request_id === req.lan_request_id) {
          if (peer.revision !== req.expected_revision) {
            throw new EngineError({ code: "conflict", message: "Device revision mismatch" });
          }
          if (req.lan_action === "reject" || req.lan_action === "cancel") {
            if (peer.trust === "trusted") {
              delete peer.lan_request_id;
              delete peer.lan_request_expires_ms;
              delete peer.lan_request_sent;
              peer.bindings = (peer.bindings ?? []).filter(
                (b) => !(b.instance_id === LAN_INSTANCE && b.state === "pending"),
              );
              peer.revision += 1;
              peer.updated_ms = Date.now();
            } else {
              state.devices = state.devices.filter((d) => d !== peer);
            }
            emitEvent("devices", [{ type: "device", id: peer.id }]);
            return clone(peer);
          }
          if (req.lan_action === "allow") {
            if (peer.trust !== "trusted" && peer.fingerprint !== req.expected_fingerprint) {
              throw new EngineError({ code: "identity_mismatch", message: "Fingerprint mismatch" });
            }
            peer.bindings = (peer.bindings ?? []).filter(
              (b) =>
                b.state === "authorized" ||
                req.bindings.some((choice) => choice.id === b.id && choice.expected_revision === b.revision),
            );
            peer.lan_request_sent = true;
            peer.revision += 1;
            peer.updated_ms = Date.now();
            emitEvent("devices", [{ type: "device", id: peer.id }]);
            return clone(peer);
          }
          throw new EngineError({ code: "invalid_argument", message: "Unsupported LAN approval action" });
        } else {
          throw new EngineError({ code: "conflict", message: "LAN approval requires a live session" });
        }
      }
      const device = state.devices.find((d) => d.id === req.id);
      if (!device) {
        throw new EngineError({ code: "not_found", message: `Device ${req.id} not found` });
      }
      if (device.revision !== req.expected_revision) {
        throw new EngineError({ code: "conflict", message: "Device revision mismatch" });
      }
      if (device.fingerprint !== req.expected_fingerprint) {
        throw new EngineError({ code: "identity_mismatch", message: "Fingerprint mismatch" });
      }
      if (req.pairing_scope && device.bindings?.length === 1) {
        const path = device.bindings[0];
        path.sync_enabled = req.pairing_scope === "both";
        device.bindings.push({ ...path, id: nextId("lan"), instance_id: "engine:lan", sync_enabled: true });
      }
      device.trust = "trusted";
      device.revision += 1;
      device.updated_ms = Date.now();
      device.bindings = (device.bindings ?? []).map((binding) => ({
        ...binding,
        state: "authorized",
        connection: "connected",
        revision: binding.revision + 1,
        last_active_ms: Date.now(),
      }));
      for (const op of state.operations) {
        if (op.kind === "pair" && op.pairing?.peer_id === device.id) {
          op.phase = "succeeded";
          op.updated_at_ms = Date.now();
          op.pairing = {
            ...op.pairing,
            awaiting_local_approval: false,
            awaiting_remote_approval: false,
          };
        }
      }
      emitEvent("devices", [{ type: "device", id: device.id }]);
      emitEvent("operations");
      return clone(device);
    },
    renameDevice: async (req): Promise<EngineDevice> => {
      const device = state.devices.find((d) => d.id === req.id);
      if (!device) {
        throw new EngineError({ code: "not_found", message: `Device ${req.id} not found` });
      }
      if (device.revision !== req.expected_revision) {
        throw new EngineError({ code: "conflict", message: "Device revision mismatch" });
      }
      device.name = req.name;
      device.revision += 1;
      device.updated_ms = Date.now();
      emitEvent("devices", [{ type: "device", id: device.id }]);
      return clone(device);
    },
    setBindingSync: async (req): Promise<DeviceBinding> => {
      for (const device of state.devices) {
        const binding = (device.bindings ?? []).find((b) => b.id === req.id);
        if (binding) {
          if (binding.revision !== req.expected_revision) {
            throw new EngineError({ code: "conflict", message: "Binding revision mismatch" });
          }
          binding.sync_enabled = req.enabled;
          binding.revision += 1;
          device.revision += 1;
          device.updated_ms = Date.now();
          emitEvent("devices", [{ type: "device", id: device.id }]);
          return clone(binding);
        }
      }
      throw new EngineError({ code: "not_found", message: `Binding ${req.id} not found` });
    },
    unpairDevice: async (deviceID, expectedRevision) => {
      const device = state.devices.find((d) => d.id === deviceID);
      if (!device) return;
      if (device.revision !== expectedRevision) {
        throw new EngineError({ code: "conflict", message: "Device revision mismatch" });
      }
      state.devices = state.devices.filter((d) => d.id !== deviceID);
      emitEvent("devices", [{ type: "device", id: deviceID }]);
    },
    listCandidates: async () => clone(state.candidates),
    pairCandidate: async (req) => {
      const candidate = state.candidates.find((c) => c.device_id === req.device_id);
      if (candidate) {
        candidate.requested = true;
        candidate.requested_until_ms = Date.now() + 5 * 60_000;
      }
      const op: EngineOperation = {
        id: nextId("demo-cand-op"),
        request_id: req.request_id,
        kind: "pair",
        created_at_ms: Date.now(),
        updated_at_ms: Date.now(),
        phase: "running",
        pairing: {
          peer_id: req.device_id,
          awaiting_local_approval: false,
          awaiting_remote_approval: true,
        },
      };
      state.operations = [op, ...state.operations];
      emitEvent("devices");
      emitEvent("operations", [{ type: "operation", id: op.id }]);
      return op.id;
    },
    ignoreCandidate: async (deviceID, ignored) => {
      const candidate = state.candidates.find((c) => c.device_id === deviceID);
      if (candidate) {
        candidate.ignored = ignored;
        emitEvent("devices");
      }
    },

    addUpdateDownloadProgressListener: (cb) => subscribe(updateProgressListeners, cb),
    checkAndroidUpdate: async (channel): Promise<AndroidUpdateCheckResult> => ({
      found: false,
      channel,
      supported_abis: ["arm64-v8a"],
    }),
    downloadAndInstallAndroidUpdate: async (): Promise<AndroidUpdateDownloadResult> => {
      throw new EngineError({ code: "unsupported", message: "android update download unavailable in demo" });
    },
    cancelAndroidUpdateDownload: async () => {},
    cleanAndroidUpdateCache: async () => {},
    hideAndroidSplashScreen: () => hideNativeAndroidSplashScreen(),
  };
}
