export const DOCS_ORIGIN = 'https://docs.uniclipboard.app';
const DESKTOP_INSTALL_PATH = '/getting-started/install';

/**
 * Returns the localized desktop installation guide URL.
 * Matches docs-site locales (`zh` prefixed, `en` default without prefix).
 */
export function getDesktopInstallDocsUrl(language?: string | null): string {
  const normalized = language?.trim().toLowerCase() ?? '';
  if (normalized === 'zh' || normalized.startsWith('zh-')) {
    return `${DOCS_ORIGIN}/zh${DESKTOP_INSTALL_PATH}`;
  }
  return `${DOCS_ORIGIN}${DESKTOP_INSTALL_PATH}`;
}
