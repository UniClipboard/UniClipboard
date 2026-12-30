// Pure scene resolution shared by Expo and the HarmonyOS demo build.
import type { DemoSeedDocument } from "./demoFixtures";
import type { EngineSettings } from "./types";
import { getDemoSceneDefinition } from "./demoScenes";
import defaultSeedJson from "./demoSeed.default.json";

export function mergeSettings(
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
