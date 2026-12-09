import { Image, Platform } from "react-native";
import defaultSeedJson from "./demoSeed.default.json";
import type {
  DemoRuntimeSeed,
  DemoRuntimeStage,
  SmoothnessSnapshot,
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
  KeyboardExtensionStatus,
  PartDescriptor,
  ReceivedContent,
  ShortcutPreferences,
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

export interface DemoSeedDeviceEntry extends Omit<EngineDevice, "updated_ms" | "bindings"> {
  updated_ms?: number;
  updated_offset_ms?: number;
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

export interface DemoSeedDocument {
  $schema_version?: number;
  stage?: DemoRuntimeStage;
  self?: { id: string; name: string };
  settings?: EngineSettings;
  devices?: DemoSeedDeviceEntry[];
  candidates?: DemoSeedCandidateEntry[];
  history?: DemoSeedHistoryEntry[];
  received?: DemoSeedReceivedEntry[];
  operations?: DemoSeedOperationEntry[];
  cloud?: {
    status?: Omit<
      CloudStatusSnapshot,
      "signed_in_at_ms" | "credential_expires_at_ms" | "credential_rotate_after_ms"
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
  background_sync?: BackgroundSyncStatus;
  keyboard?: Omit<KeyboardExtensionStatus, "last_seen_at_ms"> & {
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

export function loadDefaultDemoSeedDocument(): DemoSeedDocument {
  const inlineOverride = process.env.EXPO_PUBLIC_UNIC_DEMO_SEED_JSON;
  if (inlineOverride && inlineOverride.trim().length > 0) {
    try {
      const parsed = JSON.parse(inlineOverride) as DemoSeedDocument;
      return {
        ...(defaultSeedJson as DemoSeedDocument),
        ...parsed,
      };
    } catch {
      // Ignore malformed inline override and fall back to bundled default seed.
    }
  }
  return defaultSeedJson as DemoSeedDocument;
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
> {
  const iconUri = resolveDemoIconUri();
  const base = defaultSeedJson as DemoSeedDocument;
  const merged: DemoSeedDocument = {
    ...base,
    ...doc,
    cloud: doc.cloud ?? base.cloud,
  };

  const self = merged.self ?? { id: "demo-self-phone", name: "Unic Demo Phone" };
  const settings = merged.settings ?? (base.settings as EngineSettings);

  const devices: EngineDevice[] = (merged.devices ?? []).map((d) => ({
    id: d.id,
    name: d.name,
    reported_name: d.reported_name,
    fingerprint: d.fingerprint,
    trust: d.trust,
    revision: d.revision,
    updated_ms: resolveTimestamp(now, d.updated_ms, d.updated_offset_ms),
    device_info: d.device_info,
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
        signed_in: rawCloudStatus.signed_in,
        reauth_required: rawCloudStatus.reauth_required,
        state: rawCloudStatus.state,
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

  const backgroundSync: BackgroundSyncStatus =
    merged.background_sync ?? (base.background_sync as BackgroundSyncStatus);

  const rawKb = merged.keyboard ?? base.keyboard;
  const keyboardStatus: KeyboardExtensionStatus = rawKb
    ? {
        added: rawKb.added,
        has_full_access_seen: rawKb.has_full_access_seen,
        last_seen_at_ms: resolveOptionalTimestamp(
          now,
          rawKb.last_seen_at_ms,
          rawKb.last_seen_offset_ms,
        ),
        sound_enabled: rawKb.sound_enabled,
        haptic_enabled: rawKb.haptic_enabled,
        auto_sync_enabled: rawKb.auto_sync_enabled,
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

  const envStage = process.env.EXPO_PUBLIC_UNIC_DEMO_STAGE;
  const initialStage: DemoRuntimeStage =
    envStage === "onboarding" || envStage === "setup" || envStage === "main"
      ? envStage
      : merged.stage ?? "main";

  return {
    initialStage,
    self,
    settings,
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
