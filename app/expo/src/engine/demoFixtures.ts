import { Image, Platform } from "react-native";
import type { AppLanguage } from "@/i18n/languages";
import type { SettingsSubSection } from "@/navigation/AppNavigator.types";
import type { ThemeMode } from "@/theme";
import {
  getDemoLaunchConfig,
  normalizeDemoLanguage,
  normalizeDemoSettingsSection,
  normalizeDemoStage,
  normalizeDemoTab,
  normalizeDemoTheme,
  type DemoMainTab,
} from "./demoLaunchConfig";
import { getDemoSceneDefinition } from "./demoScenes";
import defaultSeedJson from "./demoSeed.default.json";
import type {
  DemoIncomingShareSeed,
  DemoNearbySeed,
  DemoRuntimeSeed,
  DemoRuntimeStage,
  SmoothnessSnapshot,
  TelemetryState,
} from "./runtime";
import type {
  ActionInfo,
  BackgroundSyncStatus,
  Capabilities,
  CloudRelayUsageSnapshot,
  CloudStatusSnapshot,
  DeviceBinding,
  EngineCandidate,
  EngineDevice,
  EngineOperation,
  EngineSettings,
  HistoryItem,
  HistoryOrigin,
  HistoryPartSummary,
  HostCapabilities,
  KeyboardExtensionStatus,
  PairingCode,
  PartDescriptor,
  ReceivedContent,
  ShortcutPreferences,
  SourceDetectionResult,
  SyncCompatibility,
} from "./types";

export interface DemoHistoryRecord {
  item: HistoryItem;
  text?: string;
  html?: string;
  files?: PartDescriptor[];
  folderEntries?: Array<{ path: string; directory: boolean; size: number }>;
  imageUri?: string;
}

export interface DemoSeedHistoryEntry {
  id: string;
  revision?: string;
  kind: HistoryItem["kind"];
  origin: HistoryOrigin;
  source_application?: { name?: string };
  created_at_ms?: number;
  created_offset_ms?: number;
  updated_at_ms?: number;
  updated_offset_ms?: number;
  expires_at_ms?: number;
  expires_offset_ms?: number;
  tags?: string[];
  parts?: HistoryPartSummary[];
  total_bytes?: number;
  sync_state?: string;
  text?: string;
  html?: string;
  files?: PartDescriptor[];
  folderEntries?: Array<{ path: string; directory: boolean; size: number }>;
  imageUri?: string;
  imageAsset?: "app_icon";
}

export interface DemoSeedSyncCompatibility
  extends Omit<SyncCompatibility, "peer_version_observed_ms"> {
  peer_version_observed_ms?: number;
  peer_version_observed_offset_ms?: number;
}

export interface DemoSeedDeviceEntry
  extends Omit<EngineDevice, "updated_ms" | "bindings" | "lan_request_expires_ms" | "sync_compatibility"> {
  updated_ms?: number;
  updated_offset_ms?: number;
  lan_request_expires_ms?: number;
  lan_request_expires_offset_ms?: number;
  sync_compatibility?: DemoSeedSyncCompatibility;
  bindings?: Array<
    Omit<DeviceBinding, "last_active_ms"> & {
      last_active_ms?: number;
      last_active_offset_ms?: number;
    }
  >;
}

export interface DemoSeedCandidateEntry extends Omit<EngineCandidate, "last_seen_ms"> {
  last_seen_ms?: number;
  last_seen_offset_ms?: number;
}

export interface DemoSeedReceivedEntry
  extends Omit<ReceivedContent, "received_at_ms" | "expires_at_ms"> {
  received_at_ms?: number;
  received_offset_ms?: number;
  expires_at_ms?: number;
  expires_offset_ms?: number;
}

export interface DemoSeedOperationEntry
  extends Omit<EngineOperation, "created_at_ms" | "updated_at_ms"> {
  created_at_ms?: number;
  created_offset_ms?: number;
  updated_at_ms?: number;
  updated_offset_ms?: number;
}

export interface DemoSeedCapabilitiesOverride {
  host?: Partial<HostCapabilities>;
  core_formats?: string[];
  effective?: Partial<HostCapabilities>;
  restrictions?: string[];
}

export interface DemoSeedPairingCodeEntry {
  code: string;
  expires_at_ms?: number;
  expires_offset_ms?: number;
}

export interface DemoSeedUiConfig {
  language?: string;
  theme?: string;
  tab?: string;
  settings_section?: string;
  dismissed_approval_device_ids?: string[];
}

export interface ResolvedDemoUiConfig {
  language?: AppLanguage;
  theme?: ThemeMode;
  tab?: DemoMainTab;
  settingsSection?: SettingsSubSection;
  dismissedApprovalDeviceIds: string[];
}

export interface DemoSeedDocument {
  $schema_version?: number;
  stage?: DemoRuntimeStage;
  ui?: DemoSeedUiConfig;
  self?: { id: string; name: string };
  settings?: Partial<EngineSettings> & {
    history?: Partial<EngineSettings["history"]>;
    storage?: Partial<EngineSettings["storage"]>;
    sync?: Partial<EngineSettings["sync"]>;
  };
  capabilities?: DemoSeedCapabilitiesOverride;
  setup_source?: SourceDetectionResult;
  incoming_shares?: DemoIncomingShareSeed[];
  pairing_code?: DemoSeedPairingCodeEntry | null;
  nearby?: DemoNearbySeed;
  telemetry?: TelemetryState;
  devices?: DemoSeedDeviceEntry[];
  candidates?: DemoSeedCandidateEntry[];
  history?: DemoSeedHistoryEntry[];
  received?: DemoSeedReceivedEntry[];
  operations?: DemoSeedOperationEntry[];
  cloud?: {
    status?: Partial<
      Omit<
        CloudStatusSnapshot,
        "signed_in_at_ms" | "credential_expires_at_ms" | "credential_rotate_after_ms"
      >
    > & {
      signed_in_at_ms?: number;
      signed_in_offset_ms?: number;
      credential_expires_at_ms?: number;
      credential_expires_offset_ms?: number;
      credential_rotate_after_ms?: number;
      credential_rotate_after_offset_ms?: number;
    };
    usage?: (Omit<CloudRelayUsageSnapshot, "fetched_at_ms"> & { fetched_at_ms?: number }) | null;
  };
  background_sync?: Partial<BackgroundSyncStatus>;
  keyboard?: Partial<Omit<KeyboardExtensionStatus, "last_seen_at_ms">> & {
    last_seen_at_ms?: number;
    last_seen_offset_ms?: number;
  };
  shortcuts?: ShortcutPreferences;
}

const DEFAULT_RETENTION_MS = 30 * 24 * 3_600_000;

export function resolveDemoIconUri(): string {
  try {
    const resolved = Image.resolveAssetSource(require("../../assets/icon.png"));
    return resolved?.uri ?? "";
  } catch {
    return "";
  }
}

function resolveTimestamp(
  now: number,
  absoluteMs?: number,
  offsetMs?: number,
  fallbackOffsetMs = 0,
): number {
  if (typeof absoluteMs === "number") return absoluteMs;
  if (typeof offsetMs === "number") return now + offsetMs;
  return now + fallbackOffsetMs;
}

function resolveOptionalTimestamp(
  now: number,
  absoluteMs?: number,
  offsetMs?: number,
): number | undefined {
  if (typeof absoluteMs === "number") return absoluteMs;
  if (typeof offsetMs === "number") return now + offsetMs;
  return undefined;
}

function mergeSettings(
  base: EngineSettings,
  patch?: DemoSeedDocument["settings"],
): EngineSettings {
  if (!patch) return base;
  return {
    ...base,
    ...patch,
    history: patch.history ? { ...base.history, ...patch.history } : base.history,
    storage: patch.storage ? { ...base.storage, ...patch.storage } : base.storage,
    sync: patch.sync
      ? {
          ...base.sync,
          ...patch.sync,
          directories: patch.sync.directories
            ? { ...base.sync.directories, ...patch.sync.directories }
            : base.sync.directories,
          lan_direct: patch.sync.lan_direct
            ? { ...base.sync.lan_direct, ...patch.sync.lan_direct }
            : base.sync.lan_direct,
          transport_policy: patch.sync.transport_policy
            ? {
                ...(base.sync.transport_policy ?? {
                  enabled: false,
                  p2p: true,
                  cloud: true,
                  lan_direct: true,
                }),
                ...patch.sync.transport_policy,
              }
            : base.sync.transport_policy,
          relay: patch.sync.relay
            ? {
                ...(base.sync.relay ?? { enabled: false }),
                ...patch.sync.relay,
              }
            : base.sync.relay,
        }
      : base.sync,
    backend_policies: patch.backend_policies
      ? { ...base.backend_policies, ...patch.backend_policies }
      : base.backend_policies,
  };
}

export function mergeDemoSeedDocuments(
  base: DemoSeedDocument,
  patch?: DemoSeedDocument,
): DemoSeedDocument {
  if (!patch) return base;
  return {
    ...base,
    ...patch,
    ui: patch.ui || base.ui ? { ...(base.ui ?? {}), ...(patch.ui ?? {}) } : undefined,
    self: patch.self ?? base.self,
    settings:
      patch.settings && base.settings
        ? mergeSettings(base.settings as EngineSettings, patch.settings)
        : (patch.settings ?? base.settings),
    capabilities:
      patch.capabilities || base.capabilities
        ? {
            ...(base.capabilities ?? {}),
            ...(patch.capabilities ?? {}),
            host: {
              ...(base.capabilities?.host ?? {}),
              ...(patch.capabilities?.host ?? {}),
            },
            effective: {
              ...(base.capabilities?.effective ?? {}),
              ...(patch.capabilities?.effective ?? {}),
            },
          }
        : undefined,
    cloud:
      patch.cloud || base.cloud
        ? {
            status:
              patch.cloud?.status || base.cloud?.status
                ? { ...(base.cloud?.status ?? {}), ...(patch.cloud?.status ?? {}) }
                : undefined,
            usage:
              patch.cloud && "usage" in patch.cloud
                ? patch.cloud.usage
                : base.cloud?.usage,
          }
        : undefined,
    background_sync:
      patch.background_sync || base.background_sync
        ? {
            ...(base.background_sync ?? {}),
            ...(patch.background_sync ?? {}),
            authorization:
              patch.background_sync?.authorization || base.background_sync?.authorization
                ? {
                    ...(base.background_sync?.authorization ?? {
                      status: "ready",
                      monitoring_status: "ready",
                    }),
                    ...(patch.background_sync?.authorization ?? {}),
                  }
                : undefined,
          }
        : undefined,
    keyboard:
      patch.keyboard || base.keyboard
        ? { ...(base.keyboard ?? {}), ...(patch.keyboard ?? {}) }
        : undefined,
  };
}

export function resolveDemoSeedForScene(
  sceneId: string,
  overrides?: DemoSeedDocument,
): DemoSeedDocument | null {
  const scene = getDemoSceneDefinition(sceneId);
  if (!scene) return null;
  const base = defaultSeedJson as DemoSeedDocument;
  const withScene = mergeDemoSeedDocuments(base, scene.seed);
  return overrides ? mergeDemoSeedDocuments(withScene, overrides) : withScene;
}

export function loadDefaultDemoSeedDocument(): DemoSeedDocument {
  const launch = getDemoLaunchConfig();
  let doc: DemoSeedDocument = defaultSeedJson as DemoSeedDocument;

  if (launch.scene) {
    const scene = getDemoSceneDefinition(launch.scene);
    if (scene) {
      doc = mergeDemoSeedDocuments(doc, scene.seed);
    }
  }

  if (launch.seedOverride) {
    doc = mergeDemoSeedDocuments(doc, launch.seedOverride as DemoSeedDocument);
  }

  const discreteUiPatch: DemoSeedUiConfig = {};
  if (launch.language) discreteUiPatch.language = launch.language;
  if (launch.theme) discreteUiPatch.theme = launch.theme;
  if (launch.tab) discreteUiPatch.tab = launch.tab;
  if (launch.settingsSection) {
    discreteUiPatch.settings_section = launch.settingsSection;
    if (!discreteUiPatch.tab) {
      discreteUiPatch.tab = "Preferences";
    }
  }

  const hasDiscreteUi = Object.keys(discreteUiPatch).length > 0;
  if (launch.stage || hasDiscreteUi) {
    doc = mergeDemoSeedDocuments(doc, {
      ...(launch.stage ? { stage: launch.stage } : {}),
      ...(hasDiscreteUi ? { ui: discreteUiPatch } : {}),
    });
  }

  return doc;
}

export function resolveDemoUiConfig(doc?: DemoSeedDocument): ResolvedDemoUiConfig {
  const source = doc ?? loadDefaultDemoSeedDocument();
  const ui = source.ui;
  const settingsSection = normalizeDemoSettingsSection(ui?.settings_section);
  const tab = normalizeDemoTab(ui?.tab) ?? (settingsSection ? "Preferences" : undefined);
  return {
    language: normalizeDemoLanguage(ui?.language),
    theme: normalizeDemoTheme(ui?.theme),
    tab,
    settingsSection,
    dismissedApprovalDeviceIds: Array.isArray(ui?.dismissed_approval_device_ids)
      ? ui.dismissed_approval_device_ids.filter((id): id is string => typeof id === "string" && id.length > 0)
      : [],
  };
}

function computeDemoApprovalKey(device: DemoSeedDeviceEntry): string {
  const pendingBindings = (device.bindings ?? [])
    .filter((b) => b.state === "pending")
    .map((b) => `${b.id}@${b.revision}`)
    .sort()
    .join(",");
  return (
    `${device.id}@${device.revision}:${pendingBindings}` +
    (device.lan_request_id ? `:${device.lan_request_id}` : "")
  );
}

export function resolveDemoDismissedApprovalKeys(doc?: DemoSeedDocument): Record<string, true> {
  const source = doc ?? loadDefaultDemoSeedDocument();
  const ids = resolveDemoUiConfig(source).dismissedApprovalDeviceIds;
  if (ids.length === 0) return {};
  const idSet = new Set(ids);
  const out: Record<string, true> = {};
  for (const device of source.devices ?? []) {
    if (idSet.has(device.id)) {
      out[computeDemoApprovalKey(device)] = true;
    }
  }
  return out;
}

export function createDefaultDemoCapabilities(): Capabilities {
  return {
    host: {
      read_formats: ["text/plain", "text/html", "image/png", "image/jpeg"],
      write_formats: ["text/plain", "text/html", "image/png"],
      read_files: true,
      write_files: true,
      observe: Platform.OS === "android" ? "background" : "foreground",
      apply: "explicit",
    },
    core_formats: [
      "text/plain",
      "text/html",
      "image/png",
      "image/jpeg",
      "application/octet-stream",
    ],
    effective: {
      read_formats: ["text/plain", "text/html", "image/png", "image/jpeg"],
      write_formats: ["text/plain", "text/html", "image/png"],
      read_files: true,
      write_files: true,
      observe: Platform.OS === "android" ? "background" : "foreground",
      apply: "explicit",
    },
    restrictions: [],
  };
}

function hydrateCapabilities(override?: DemoSeedCapabilitiesOverride): Capabilities {
  const defaults = createDefaultDemoCapabilities();
  if (!override) return defaults;
  return {
    host: {
      ...defaults.host,
      ...(override.host ?? {}),
    },
    core_formats: override.core_formats ?? defaults.core_formats,
    effective: {
      ...defaults.effective,
      ...(override.effective ?? {}),
    },
    restrictions: override.restrictions ?? defaults.restrictions,
  };
}

export function hydrateDemoSeedDocument(
  doc: DemoSeedDocument,
  now = Date.now(),
): Required<
  Pick<
    DemoRuntimeSeed,
    | "initialStage"
    | "self"
    | "settings"
    | "capabilities"
    | "setupSource"
    | "incomingShares"
    | "pairingCode"
    | "telemetry"
    | "devices"
    | "candidates"
    | "history"
    | "received"
    | "operations"
    | "cloudStatus"
    | "cloudUsage"
    | "backgroundSync"
    | "keyboardStatus"
    | "shortcutPreferences"
  >
> & { nearby?: DemoNearbySeed } {
  const iconUri = resolveDemoIconUri();
  const base = defaultSeedJson as DemoSeedDocument;
  const merged = mergeDemoSeedDocuments(base, doc);

  const self = merged.self ?? { id: "demo-self-phone", name: "Unic Demo Phone" };
  const settings = mergeSettings(base.settings as EngineSettings, merged.settings);
  const capabilities = hydrateCapabilities(merged.capabilities);

  const devices: EngineDevice[] = (merged.devices ?? []).map((d) => ({
    id: d.id,
    name: d.name,
    reported_name: d.reported_name,
    fingerprint: d.fingerprint ?? "",
    trust: d.trust ?? "approved",
    revision: d.revision ?? 1,
    lan_request_id: d.lan_request_id,
    lan_request_expires_ms: resolveOptionalTimestamp(
      now,
      d.lan_request_expires_ms,
      d.lan_request_expires_offset_ms,
    ),
    lan_request_sent: d.lan_request_sent,
    updated_ms: resolveTimestamp(now, d.updated_ms, d.updated_offset_ms),
    device_info: d.device_info,
    sync_compatibility: d.sync_compatibility
      ? {
          local_version: d.sync_compatibility.local_version,
          peer_version: d.sync_compatibility.peer_version,
          peer_version_observed_ms: resolveOptionalTimestamp(
            now,
            d.sync_compatibility.peer_version_observed_ms,
            d.sync_compatibility.peer_version_observed_offset_ms,
          ),
          peer_version_cached: d.sync_compatibility.peer_version_cached,
          status: d.sync_compatibility.status,
        }
      : undefined,
    bindings: d.bindings?.map((b) => ({
      id: b.id,
      instance_id: b.instance_id,
      state: b.state,
      sync_enabled: b.sync_enabled,
      revision: b.revision,
      last_active_ms: resolveOptionalTimestamp(now, b.last_active_ms, b.last_active_offset_ms),
      last_error: b.last_error,
      connection: b.connection,
      relay_route_ready: b.relay_route_ready,
      ticket: b.ticket,
    })),
  }));

  const candidates: EngineCandidate[] = (merged.candidates ?? []).map((c) => ({
    device_id: c.device_id,
    backend_id: c.backend_id,
    name: c.name,
    introducers: c.introducers,
    last_seen_ms: resolveTimestamp(now, c.last_seen_ms, c.last_seen_offset_ms),
    ignored: c.ignored,
    requested: c.requested,
    requested_until_ms: c.requested_until_ms,
  }));

  const history: DemoHistoryRecord[] = (merged.history ?? []).map((h) => {
    const createdAt = resolveTimestamp(now, h.created_at_ms, h.created_offset_ms);
    const updatedAt = resolveTimestamp(now, h.updated_at_ms, h.updated_offset_ms, createdAt - now);
    const expiresAt = resolveTimestamp(
      now,
      h.expires_at_ms,
      h.expires_offset_ms,
      DEFAULT_RETENTION_MS,
    );
    const textBytes = h.text ? h.text.length : 0;
    const totalBytes = h.total_bytes ?? textBytes;
    const parts: HistoryPartSummary[] =
      h.parts ??
      (h.text !== undefined
        ? [{ available: true, kind: "representation", mime: "text/plain", size: textBytes }]
        : []);

    return {
      item: {
        id: h.id,
        revision: h.revision ?? "1",
        kind: h.kind,
        origin: h.origin,
        source_application: h.source_application,
        created_at_ms: createdAt,
        updated_at_ms: updatedAt,
        expires_at_ms: expiresAt,
        tags: h.tags ?? [],
        parts,
        total_bytes: totalBytes,
        sync_state: h.sync_state ?? "synced",
      },
      text: h.text,
      html: h.html,
      files: h.files,
      folderEntries: h.folderEntries,
      imageUri: h.imageUri ?? (h.imageAsset === "app_icon" ? iconUri : undefined),
    };
  });

  const received: ReceivedContent[] = (merged.received ?? []).map((r) => ({
    receipt_id: r.receipt_id,
    content: r.content,
    peer_id: r.peer_id,
    channel_id: r.channel_id,
    auto_apply: r.auto_apply,
    delivery_mode: r.delivery_mode,
    send_seq: r.send_seq,
    auto_apply_superseded: r.auto_apply_superseded,
    received_at_ms: resolveTimestamp(now, r.received_at_ms, r.received_offset_ms),
    expires_at_ms: resolveTimestamp(now, r.expires_at_ms, r.expires_offset_ms, 600_000),
    apply_state: r.apply_state,
    history_id: r.history_id,
  }));

  const operations: EngineOperation[] = (merged.operations ?? []).map((op) => ({
    id: op.id,
    request_id: op.request_id,
    kind: op.kind,
    history_id: op.history_id,
    created_at_ms: resolveTimestamp(now, op.created_at_ms, op.created_offset_ms),
    updated_at_ms: resolveTimestamp(now, op.updated_at_ms, op.updated_offset_ms),
    phase: op.phase,
    error: op.error,
    targets: op.targets,
    receive: op.receive,
    pairing: op.pairing,
  }));

  const rawCloudStatus = merged.cloud?.status;
  const cloudStatus: CloudStatusSnapshot = rawCloudStatus
    ? {
        signed_in: rawCloudStatus.signed_in ?? false,
        reauth_required: rawCloudStatus.reauth_required,
        state: rawCloudStatus.state ?? (rawCloudStatus.signed_in ? "active" : "signed_out"),
        cloud_url: rawCloudStatus.cloud_url,
        account: rawCloudStatus.account,
        email: rawCloudStatus.email,
        device_name: rawCloudStatus.device_name,
        signed_in_at_ms: resolveOptionalTimestamp(
          now,
          rawCloudStatus.signed_in_at_ms,
          rawCloudStatus.signed_in_offset_ms,
        ),
        relay_url: rawCloudStatus.relay_url,
        credential_prefix: rawCloudStatus.credential_prefix,
        credential_expires_at_ms: resolveOptionalTimestamp(
          now,
          rawCloudStatus.credential_expires_at_ms,
          rawCloudStatus.credential_expires_offset_ms,
        ),
        credential_rotate_after_ms: resolveOptionalTimestamp(
          now,
          rawCloudStatus.credential_rotate_after_ms,
          rawCloudStatus.credential_rotate_after_offset_ms,
        ),
      }
    : { signed_in: false, state: "signed_out" };

  const rawCloudUsage = merged.cloud?.usage;
  const cloudUsage: CloudRelayUsageSnapshot | null = rawCloudUsage
    ? {
        ...rawCloudUsage,
        fetched_at_ms: rawCloudUsage.fetched_at_ms ?? now,
      }
    : null;

  const baseBg = base.background_sync as BackgroundSyncStatus;
  const backgroundSync: BackgroundSyncStatus = {
    ...baseBg,
    ...(merged.background_sync ?? {}),
    authorization: {
      ...baseBg.authorization,
      ...(merged.background_sync?.authorization ?? {}),
    },
  };

  const rawKb = merged.keyboard ?? base.keyboard;
  const keyboardStatus: KeyboardExtensionStatus = rawKb
    ? {
        added: rawKb.added ?? false,
        has_full_access_seen: rawKb.has_full_access_seen ?? false,
        last_seen_at_ms: resolveOptionalTimestamp(
          now,
          rawKb.last_seen_at_ms,
          rawKb.last_seen_offset_ms,
        ),
        sound_enabled: rawKb.sound_enabled ?? true,
        haptic_enabled: rawKb.haptic_enabled ?? true,
        auto_sync_enabled: rawKb.auto_sync_enabled ?? true,
        extension_bundle_id: rawKb.extension_bundle_id,
      }
    : {
        added: false,
        has_full_access_seen: false,
        sound_enabled: true,
        haptic_enabled: true,
        auto_sync_enabled: true,
      };

  const shortcutPreferences: ShortcutPreferences = merged.shortcuts ?? {
    default_target_device_id: null,
  };

  const initialStage: DemoRuntimeStage =
    normalizeDemoStage(merged.stage) ?? "main";

  const setupSource: SourceDetectionResult =
    merged.setup_source ??
    (initialStage === "setup"
      ? {
          status: "found",
          source: "/demo/legacy-vault",
          source_kind: "v1_vault",
          requires_unlock: false,
        }
      : {
          status: "none",
          source: "",
        });

  const incomingShares: DemoIncomingShareSeed[] = (merged.incoming_shares ?? []).map((entry) => ({
    id: entry.id,
    history_id: entry.history_id,
    text: entry.text,
  }));

  const pairingCode: PairingCode | null = merged.pairing_code
    ? {
        code: merged.pairing_code.code,
        expires_at_ms: resolveTimestamp(
          now,
          merged.pairing_code.expires_at_ms,
          merged.pairing_code.expires_offset_ms,
          5 * 60_000,
        ),
      }
    : null;

  const telemetry: TelemetryState = merged.telemetry ?? {
    configured_enabled: false,
    effective_enabled: false,
  };

  return {
    initialStage,
    self,
    settings,
    capabilities,
    setupSource,
    incomingShares,
    pairingCode,
    nearby: merged.nearby,
    telemetry,
    devices,
    candidates,
    history,
    received,
    operations,
    cloudStatus,
    cloudUsage,
    backgroundSync,
    keyboardStatus,
    shortcutPreferences,
  };
}

export function createDefaultDemoActions(): ActionInfo[] {
  return [];
}

export function createDefaultDemoSmoothness(activeScreen: string): SmoothnessSnapshot {
  const overall = {
    total_frames: 3600,
    janky_frames: 12,
    janky_pct: 0.33,
    frozen_frames: 0,
    hitch_ms: 14,
    elapsed_seconds: 60,
    hitch_time_ratio_ms_per_sec: 0.23,
    p95_ms: 8.1,
    p99_ms: 11.4,
    max_frame_ms: 16.2,
  };
  return {
    platform: Platform.OS === "android" ? "android" : "ios",
    active_screen: activeScreen,
    refresh_rate_hz: 120,
    frame_budget_ms: 8.33,
    overall,
    screens: {
      Main: overall,
      Settings: {
        ...overall,
        total_frames: 720,
        janky_frames: 1,
        janky_pct: 0.14,
      },
    },
  };
}
