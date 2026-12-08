/** Shared mobile locale resources. Keep namespace names aligned across language folders. */

import zh from './locales/zh';
import en from './locales/en';
import ru from './locales/ru';
import ptBR from './locales/pt-BR';
import de from './locales/de';

export const DEFAULT_NS = 'common' as const;

export const NS_LIST = [
  'common',
  'onboarding',
  'home',
  'share',
  'sync',
  'history',
  'errors',
  'settings',
  'settingsSync',
  'settingsBackground',
  'settingsStorage',
  'settingsAbout',
  'settingsPermissions',
  'settingsIos',
  'shell',
] as const;

type Namespaces = Record<(typeof NS_LIST)[number], object>;

// Register code, native name and bundled resources together.
export const LANGUAGES = [
  { value: 'zh-CN', label: '简体中文', namespaces: zh },
  { value: 'en', label: 'English', namespaces: en },
  { value: 'ru', label: 'Русский', namespaces: ru },
  { value: 'pt-BR', label: 'Português (Brasil)', namespaces: ptBR },
  { value: 'de', label: 'Deutsch', namespaces: de },
] as const satisfies readonly { value: string; label: string; namespaces: Namespaces }[];

export type AppLanguage = (typeof LANGUAGES)[number]['value'];

export const resources = Object.fromEntries(
  LANGUAGES.map(({ value, namespaces }) => [value, namespaces]),
) as Record<AppLanguage, Namespaces>;
