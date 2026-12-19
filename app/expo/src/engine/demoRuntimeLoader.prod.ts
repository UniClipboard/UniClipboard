import type { AppLanguage } from "@/i18n/languages";
import type { SettingsSubSection } from "@/navigation/AppNavigator.types";
import type { ThemeMode } from "@/theme";
import type { DemoRuntimeSeed, UnicEngineRuntime } from "./runtime";

export interface DemoInitialNavigation {
  tab: "Clipboard" | "Devices" | "Preferences";
  settingsSection?: SettingsSubSection;
}

export function shouldUseDemoRuntime(): boolean {
  return false;
}

export function loadDemoEngineRuntime(_seed?: DemoRuntimeSeed): UnicEngineRuntime | null {
  return null;
}

export function getDemoInitialLanguage(): AppLanguage | undefined {
  return undefined;
}

export function getDemoInitialTheme(): ThemeMode | undefined {
  return undefined;
}

export function getDemoInitialNavigation(): DemoInitialNavigation | undefined {
  return undefined;
}

export function getDemoInitialDismissedApprovalKeys(): Record<string, true> {
  return {};
}
