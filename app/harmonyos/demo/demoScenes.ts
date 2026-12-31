import rawScenes from "./demoScenes.json";
import type { DemoSeedDocument } from "./demoFixtures";

export type DemoSceneCategory = "approval" | "home" | "devices" | "settings" | "setup" | "sheet";

export interface DemoSceneSummary {
  id: string;
  category: DemoSceneCategory;
  description: string;
}

export interface DemoSceneDefinition extends DemoSceneSummary {
  seed: DemoSeedDocument;
}

interface DemoScenesManifest {
  $schema_version: number;
  scenes: DemoSceneDefinition[];
}

const manifest = rawScenes as DemoScenesManifest;
const sceneMap = new Map<string, DemoSceneDefinition>(
  manifest.scenes.map((scene) => [scene.id, scene]),
);

export function listDemoSceneDefinitions(): readonly DemoSceneDefinition[] {
  return manifest.scenes;
}

export function listDemoSceneSummaries(): readonly DemoSceneSummary[] {
  return manifest.scenes.map(({ id, category, description }) => ({
    id,
    category,
    description,
  }));
}

export function getDemoSceneDefinition(sceneId: string | undefined): DemoSceneDefinition | undefined {
  if (!sceneId) return undefined;
  return sceneMap.get(sceneId.trim());
}
