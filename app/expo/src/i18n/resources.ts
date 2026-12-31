/**
 * Shared mobile locale resources. Keep namespace names aligned across language folders.
 *
 * Locale JSON bundles are loaded synchronously on demand via static `require(...)`
 * calls so Metro bundles every language into Hermes bytecode while avoiding eager
 * module evaluation and JS-heap retention for inactive languages at startup.
 */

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

export type Namespace = (typeof NS_LIST)[number];
export type NamespaceBundle = Record<string, unknown>;
export type Namespaces = Record<Namespace, NamespaceBundle>;

// Register code and native display name together.
export const LANGUAGES = [
  { value: 'zh-CN', label: '简体中文' },
  { value: 'en', label: 'English' },
  { value: 'ru', label: 'Русский' },
  { value: 'pt-BR', label: 'Português (Brasil)' },
  { value: 'de', label: 'Deutsch' },
] as const;

export type AppLanguage = (typeof LANGUAGES)[number]['value'];

const NAMESPACE_SET = new Set<string>(NS_LIST);

export function isNamespace(value: string): value is Namespace {
  return NAMESPACE_SET.has(value);
}

function unwrapDefault<T>(mod: unknown): T {
  if (mod && typeof mod === 'object' && 'default' in mod) {
    const value = (mod as { default?: T }).default;
    if (value !== undefined) return value;
  }
  return mod as T;
}

export function loadLanguageNamespaces(language: AppLanguage): Namespaces {
  switch (language) {
    case 'zh-CN':
      return unwrapDefault<Namespaces>(require('../../../mobile/locales/zh'));
    case 'en':
      return unwrapDefault<Namespaces>(require('../../../mobile/locales/en'));
    case 'ru':
      return unwrapDefault<Namespaces>(require('../../../mobile/locales/ru'));
    case 'pt-BR':
      return unwrapDefault<Namespaces>(require('../../../mobile/locales/pt-BR'));
    case 'de':
      return unwrapDefault<Namespaces>(require('../../../mobile/locales/de'));
  }
}

export function loadFallbackNamespace(ns: Namespace): NamespaceBundle {
  switch (ns) {
    case 'common':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/common.json'));
    case 'onboarding':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/onboarding.json'));
    case 'home':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/home.json'));
    case 'share':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/share.json'));
    case 'sync':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/sync.json'));
    case 'history':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/history.json'));
    case 'errors':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/errors.json'));
    case 'settings':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/settings.json'));
    case 'settingsSync':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/settingsSync.json'));
    case 'settingsBackground':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/settingsBackground.json'));
    case 'settingsStorage':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/settingsStorage.json'));
    case 'settingsAbout':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/settingsAbout.json'));
    case 'settingsPermissions':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/settingsPermissions.json'));
    case 'settingsIos':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/settingsIos.json'));
    case 'shell':
      return unwrapDefault<NamespaceBundle>(require('../../../mobile/locales/en/shell.json'));
  }
}
