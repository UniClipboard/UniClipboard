export const DOCS_ORIGIN = 'https://docs.uniclipboard.app';

// The docs site prefixes Chinese paths with /zh and serves English at the root.
function localizedDocsUrl(path: string, language?: string | null): string {
  const normalized = language?.trim().toLowerCase() ?? '';
  const prefix = normalized === 'zh' || normalized.startsWith('zh-') ? '/zh' : '';
  return `${DOCS_ORIGIN}${prefix}${path}`;
}

export function getDesktopInstallDocsUrl(language?: string | null): string {
  return localizedDocsUrl('/getting-started/install', language);
}

export function getRelaySelfHostingDocsUrl(language?: string | null): string {
  return localizedDocsUrl('/core-features/self-hosting-relay', language);
}
