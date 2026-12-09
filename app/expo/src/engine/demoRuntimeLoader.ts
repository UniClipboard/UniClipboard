import { createDemoEngineRuntime } from "./demoRuntime";
import type { DemoRuntimeSeed, UnicEngineRuntime } from "./runtime";

export function loadDemoEngineRuntime(seed?: DemoRuntimeSeed): UnicEngineRuntime | null {
  return createDemoEngineRuntime(seed);
}
