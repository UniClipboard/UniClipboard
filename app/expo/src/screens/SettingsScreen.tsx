import type { SettingsSubSection } from "@/navigation/AppNavigator.types";
import { SettingsScreenContent } from "./settings/SettingsScreenContent";

export function SettingsScreen({ initialSection }: { initialSection?: SettingsSubSection } = {}) {
  return <SettingsScreenContent page={initialSection ?? "root"} />;
}
