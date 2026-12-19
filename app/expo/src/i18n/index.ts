/**
 * i18next 初始化(应用全局单例)。
 *
 * - 导入本文件即完成初始化(副作用);在 index.ts 入口顶部 import,保证所有
 *   AppRegistry 入口(main / quickAction / serviceRestart)在渲染任何组件前就绪。
 * - 初始语言取系统语言,且仅同步加载当前激活语言资源;其余语言留在未求值的
 *   Metro/Hermes 模块中,避免冷启动全量展开进 JS 堆。
 * - 缺失键按 namespace 懒加载英文回退包;切换语言时先同步注入目标语言并清理旧语言。
 * - 组件内用 useTranslation();非组件(store/util/Alert)用 `import i18n from '@/i18n'; i18n.t(...)`。
 */
import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';

import { getDemoInitialLanguage } from '@/engine/demoRuntimeLoader';
import {
  type AppLanguage,
  FALLBACK_LANGUAGE,
  SUPPORTED_LANGUAGES,
  resolveDeviceLanguage,
} from './languages';
import {
  DEFAULT_NS,
  NS_LIST,
  isNamespace,
  loadFallbackNamespace,
  loadLanguageNamespaces,
} from './resources';

const SUPPORTED_LANGUAGE_SET = new Set<string>(SUPPORTED_LANGUAGES);

function isSupportedLanguage(language: string | undefined): language is AppLanguage {
  return language !== undefined && SUPPORTED_LANGUAGE_SET.has(language);
}

function ensureLanguageLoaded(language: AppLanguage): void {
  if (NS_LIST.every((ns) => i18n.hasResourceBundle(language, ns))) {
    return;
  }
  const namespaces = loadLanguageNamespaces(language);
  for (const ns of NS_LIST) {
    i18n.addResourceBundle(language, ns, namespaces[ns], true, true);
  }
}

function pruneInactiveLanguages(activeLanguage: AppLanguage): void {
  const data = i18n.store?.data as Record<string, unknown> | undefined;
  if (!data) return;
  for (const language of Object.keys(data)) {
    if (language !== activeLanguage) {
      delete data[language];
    }
  }
}

if (!i18n.isInitialized) {
  const initialLanguage = getDemoInitialLanguage() ?? resolveDeviceLanguage();
  void i18n.use(initReactI18next).init({
    resources: {
      [initialLanguage]: loadLanguageNamespaces(initialLanguage),
    },
    lng: initialLanguage,
    fallbackLng: FALLBACK_LANGUAGE,
    supportedLngs: [...SUPPORTED_LANGUAGES],
    ns: [...NS_LIST],
    defaultNS: DEFAULT_NS,
    // 缺失键回退到 fallbackLng 的同名键
    returnNull: false,
    returnEmptyString: false,
    appendNamespaceToMissingKey: true,
    parseMissingKeyHandler(fullKey, defaultValue, options) {
      const sep = fullKey.indexOf(':');
      const ns = sep >= 0 ? fullKey.slice(0, sep) : DEFAULT_NS;
      const key = sep >= 0 ? fullKey.slice(sep + 1) : fullKey;
      const requestedLng = typeof options?.lng === 'string' ? options.lng : undefined;
      if (
        requestedLng !== FALLBACK_LANGUAGE &&
        isNamespace(ns) &&
        !i18n.hasResourceBundle(FALLBACK_LANGUAGE, ns)
      ) {
        i18n.addResourceBundle(FALLBACK_LANGUAGE, ns, loadFallbackNamespace(ns), true, true);
        return i18n.t(key, { ...options, ns, lng: FALLBACK_LANGUAGE });
      }
      return defaultValue !== undefined ? defaultValue : key;
    },
    interpolation: {
      // RN 无 XSS 风险,关闭转义以保留原文
      escapeValue: false,
    },
    react: {
      useSuspense: false,
    },
  });

  const originalChangeLanguage = i18n.changeLanguage.bind(i18n);
  i18n.changeLanguage = (lng, callback) => {
    if (isSupportedLanguage(lng)) {
      ensureLanguageLoaded(lng);
    }
    return originalChangeLanguage(lng, callback).then((t) => {
      if (isSupportedLanguage(i18n.language)) {
        pruneInactiveLanguages(i18n.language);
      }
      return t;
    });
  };
}

export default i18n;
export { i18n };
