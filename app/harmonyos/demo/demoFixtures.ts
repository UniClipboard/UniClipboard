import type {
  BackgroundSyncStatus,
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
  NearbyPairingPeer,
  NearbyPairingStatus,
  PartDescriptor,
  ReceivedContent,
  SourceDetectionResult,
  SyncCompatibility,
} from "./types";

export type DemoRuntimeStage = "main" | "onboarding" | "setup";

export type TelemetryState = { configured_enabled: boolean; effective_enabled: boolean };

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
}
