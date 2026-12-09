import type { ReactElement } from "react";

export type SettingsRow = {
  id: string;
  title: string;
  description?: string;
  value?: string;
  onPress?: () => void;
  toggle?: { value: boolean; onChange: (value: boolean) => void };
  choices?: {
    value: string;
    options: { value: string; label: string }[];
    onChange: (value: string) => void;
  };
};

export type SettingsGroup = {
  title?: string;
  footer?: string;
  rows: SettingsRow[];
};

export type SettingsPageProps = {
  title: string;
  groups: (Omit<SettingsGroup, "rows"> & { rows: (SettingsRow & { leading?: ReactElement })[] })[];
  onBack?: () => void;
};
