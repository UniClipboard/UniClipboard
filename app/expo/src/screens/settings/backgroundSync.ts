import type { SettingsGroup } from "./SettingsPage.types";

export const supportsBackgroundSync = false;

export function useBackgroundSyncGroups(_enabled: boolean): SettingsGroup[] {
  return [];
}
