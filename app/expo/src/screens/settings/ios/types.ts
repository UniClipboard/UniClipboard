export type IosSettingsPage =
  | 'root'
  | 'account'
  | 'sync'
  | 'history'
  | 'storage'
  | 'network'
  | 'clipboard'
  | 'keyboard'
  | 'share'
  | 'diagnostics'
  | 'privacy'
  | 'about'
  | 'developer';

export type IosSettingFieldEdit = {
  id: string;
  title: string;
  value: string;
  placeholder?: string;
  save: (value: string) => Promise<void>;
};
