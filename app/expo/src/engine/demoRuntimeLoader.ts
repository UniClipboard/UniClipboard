import type { AppLanguage } from "@/i18n/languages";
import type { SettingsSubSection } from "@/navigation/AppNavigator.types";
import type { ThemeMode } from "@/theme";
import { shouldActivateDemoRuntime, type DemoMainTab } from "./demoLaunchConfig";
import {
  resolveDemoDismissedApprovalKeys,
  resolveDemoUiConfig,
} from "./demoFixtures";
import { createDemoEngineRuntime } from "./demoRuntime";
import type { DemoRuntimeSeed, UnicEngineRuntime } from "./runtime";

export interface DemoInitialNavigation {
  tab: DemoMainTab;
  settingsSection?: SettingsSubSection;
}

export function shouldUseDemoRuntime(): boolean {
  return shouldActivateDemoRuntime();
}

export function loadDemoEngineRuntime(seed?: DemoRuntimeSeed): UnicEngineRuntime | null {
  return createDemoEngineRuntime(seed);
}

export function getDemoInitialLanguage(): AppLanguage | undefined {
  if (!shouldActivateDemoRuntime()) return undefined;
  return resolveDemoUiConfig().language;
}

export function getDemoInitialTheme(): ThemeMode | undefined {
  if (!shouldActivateDemoRuntime()) return undefined;
  return resolveDemoUiConfig().theme;
}

export function getDemoInitialNavigation(): DemoInitialNavigation | undefined {
  if (!shouldActivateDemoRuntime()) return undefined;
  const ui = resolveDemoUiConfig();
  if (!ui.tab && !ui.settingsSection) return undefined;
  return {
    tab: ui.tab ?? "Preferences",
    settingsSection: ui.settingsSection,
  };
}

export function getDemoInitialDismissedApprovalKeys(): Record<string, true> {
  if (!shouldActivateDemoRuntime()) return {};
  return resolveDemoDismissedApprovalKeys();
}
