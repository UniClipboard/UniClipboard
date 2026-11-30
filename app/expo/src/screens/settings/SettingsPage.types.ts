import type { ReactElement } from "react";
import type { ShellGroup, ShellRow } from "@/shell/settings";
export type SettingsPageProps = {
  title: string;
  groups: (Omit<ShellGroup, "rows"> & { rows: (ShellRow & { leading?: ReactElement })[] })[];
  onBack?: () => void;
};
