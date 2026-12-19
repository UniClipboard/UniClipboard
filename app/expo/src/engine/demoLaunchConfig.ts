import type { AppLanguage } from "@/i18n/languages";
import type { SettingsSubSection } from "@/navigation/AppNavigator.types";
import type { ThemeMode } from "@/theme";
import { getNativeDemoLaunchConfig, hasNativeUnicEngineModule } from "./nativeRuntime";
import type { DemoRuntimeStage } from "./runtime";

export type DemoMainTab = "Clipboard" | "Devices" | "Preferences";

export interface DemoLaunchConfig {
  runtime?: "demo" | "native";
  scene?: string;
  stage?: DemoRuntimeStage;
  language?: AppLanguage;
  theme?: ThemeMode;
  tab?: DemoMainTab;
  settingsSection?: SettingsSubSection;
  seedOverride?: Record<string, unknown>;
  hasNativeDemoOverride: boolean;
}

const VALID_SETTINGS_SECTIONS = new Set<string>([
  "account",
  "sync",
  "network",
  "syncChannel",
  "space",
  "spaceSettings",
  "relay",
  "relayEditor",
  "lanServers",
  "keyboard",
  "share",
  "clipboard",
  "history",
  "background",
  "storage",
  "privacy",
  "diagnostics",
  "about",
  "developer",
]);

const BASE64_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

function decodeBase64Bytes(input: string): Uint8Array | null {
  const clean = input.replace(/[\r\n\s]/g, "").replace(/-/g, "+").replace(/_/g, "/");
  if (clean.length === 0) return null;
  const padded = clean.length % 4 === 0 ? clean : clean + "=".repeat(4 - (clean.length % 4));
  const out: number[] = [];
  for (let i = 0; i < padded.length; i += 4) {
    const c0 = BASE64_ALPHABET.indexOf(padded[i]);
    const c1 = BASE64_ALPHABET.indexOf(padded[i + 1]);
    const c2 = padded[i + 2] === "=" ? -1 : BASE64_ALPHABET.indexOf(padded[i + 2]);
    const c3 = padded[i + 3] === "=" ? -1 : BASE64_ALPHABET.indexOf(padded[i + 3]);
    if (c0 < 0 || c1 < 0 || (padded[i + 2] !== "=" && c2 < 0) || (padded[i + 3] !== "=" && c3 < 0)) {
      return null;
    }
    const triple = (c0 << 18) | (c1 << 12) | ((c2 < 0 ? 0 : c2) << 6) | (c3 < 0 ? 0 : c3);
    out.push((triple >> 16) & 0xff);
    if (c2 >= 0) out.push((triple >> 8) & 0xff);
    if (c3 >= 0) out.push(triple & 0xff);
  }
  return new Uint8Array(out);
}

function decodeUtf8(bytes: Uint8Array): string {
  if (typeof TextDecoder === "function") {
    return new TextDecoder("utf-8").decode(bytes);
  }
  let result = "";
  let i = 0;
  while (i < bytes.length) {
    const b0 = bytes[i++];
    if (b0 < 0x80) {
      result += String.fromCharCode(b0);
    } else if ((b0 & 0xe0) === 0xc0 && i < bytes.length) {
      const b1 = bytes[i++];
      result += String.fromCharCode(((b0 & 0x1f) << 6) | (b1 & 0x3f));
    } else if ((b0 & 0xf0) === 0xe0 && i + 1 < bytes.length) {
      const b1 = bytes[i++];
      const b2 = bytes[i++];
      result += String.fromCharCode(((b0 & 0x0f) << 12) | ((b1 & 0x3f) << 6) | (b2 & 0x3f));
    } else if ((b0 & 0xf8) === 0xf0 && i + 2 < bytes.length) {
      const b1 = bytes[i++];
      const b2 = bytes[i++];
      const b3 = bytes[i++];
      const cp =
        (((b0 & 0x07) << 18) | ((b1 & 0x3f) << 12) | ((b2 & 0x3f) << 6) | (b3 & 0x3f)) - 0x10000;
      result += String.fromCharCode(0xd800 + (cp >> 10), 0xdc00 + (cp & 0x3ff));
    }
  }
  return result;
}

export function normalizeDemoLanguage(raw?: string | null): AppLanguage | undefined {
  const value = raw?.trim().toLowerCase().replace(/_/g, "-");
  if (!value) return undefined;
  if (value === "zh" || value === "zh-cn" || value === "zh-hans" || value === "zh-hans-cn") {
    return "zh-CN";
  }
  if (value === "en" || value === "en-us" || value === "en-gb") {
    return "en";
  }
  if (value === "ru" || value === "ru-ru") {
    return "ru";
  }
  if (value === "pt" || value === "pt-br") {
    return "pt-BR";
  }
  if (value === "de" || value === "de-de") {
    return "de";
  }
  return undefined;
}

export function normalizeDemoTheme(raw?: string | null): ThemeMode | undefined {
  const value = raw?.trim().toLowerCase();
  if (value === "light" || value === "dark" || value === "auto") {
    return value;
  }
  if (value === "system") return "auto";
  return undefined;
}

export function normalizeDemoStage(raw?: string | null): DemoRuntimeStage | undefined {
  const value = raw?.trim().toLowerCase();
  if (value === "main" || value === "onboarding" || value === "setup") {
    return value;
  }
  return undefined;
}

export function normalizeDemoTab(raw?: string | null): DemoMainTab | undefined {
  const value = raw?.trim().toLowerCase();
  if (!value) return undefined;
  if (value === "clipboard" || value === "home") return "Clipboard";
  if (value === "devices") return "Devices";
  if (value === "preferences" || value === "settings") return "Preferences";
  return undefined;
}

export function normalizeDemoSettingsSection(raw?: string | null): SettingsSubSection | undefined {
  const value = raw?.trim();
  if (value && VALID_SETTINGS_SECTIONS.has(value)) {
    return value as SettingsSubSection;
  }
  return undefined;
}

function parseSeedObject(rawJson?: string | null, rawB64?: string | null): Record<string, unknown> | undefined {
  const candidates: string[] = [];
  if (rawB64 && rawB64.trim().length > 0) {
    const bytes = decodeBase64Bytes(rawB64);
    if (bytes) {
      candidates.push(decodeUtf8(bytes));
    }
  }
  if (rawJson && rawJson.trim().length > 0) {
    candidates.push(rawJson);
  }
  for (const text of candidates) {
    try {
      const parsed: unknown = JSON.parse(text);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        return parsed as Record<string, unknown>;
      }
    } catch {
      // Ignore malformed inline override and try fallback.
    }
  }
  return undefined;
}

function readNativeConfigMap(): Record<string, string> {
  const raw = getNativeDemoLaunchConfig();
  if (!raw) return {};
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return {};
    }
    const out: Record<string, string> = {};
    for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof value === "string" && value.trim().length > 0) {
        out[key] = value.trim();
      }
    }
    return out;
  } catch {
    return {};
  }
}

let cachedConfig: DemoLaunchConfig | null = null;

export function getDemoLaunchConfig(): DemoLaunchConfig {
  if (cachedConfig) return cachedConfig;

  const nativeMap = readNativeConfigMap();
  const runtimeRaw = nativeMap.UNIC_RUNTIME ?? process.env.EXPO_PUBLIC_UNIC_RUNTIME;
  const runtime = runtimeRaw === "demo" || runtimeRaw === "native" ? runtimeRaw : undefined;
  const scene = nativeMap.UNIC_DEMO_SCENE ?? process.env.EXPO_PUBLIC_UNIC_DEMO_SCENE?.trim() ?? undefined;
  const stage = normalizeDemoStage(nativeMap.UNIC_DEMO_STAGE ?? process.env.EXPO_PUBLIC_UNIC_DEMO_STAGE);
  const language = normalizeDemoLanguage(
    nativeMap.UNIC_DEMO_LANGUAGE ?? process.env.EXPO_PUBLIC_UNIC_DEMO_LANGUAGE,
  );
  const theme = normalizeDemoTheme(nativeMap.UNIC_DEMO_THEME ?? process.env.EXPO_PUBLIC_UNIC_DEMO_THEME);
  const tab = normalizeDemoTab(nativeMap.UNIC_DEMO_TAB ?? process.env.EXPO_PUBLIC_UNIC_DEMO_TAB);
  const settingsSection = normalizeDemoSettingsSection(
    nativeMap.UNIC_DEMO_SETTINGS_SECTION ?? process.env.EXPO_PUBLIC_UNIC_DEMO_SETTINGS_SECTION,
  );
  const seedOverride = parseSeedObject(
    nativeMap.UNIC_DEMO_SEED_JSON ?? process.env.EXPO_PUBLIC_UNIC_DEMO_SEED_JSON,
    nativeMap.UNIC_DEMO_SEED_B64 ?? process.env.EXPO_PUBLIC_UNIC_DEMO_SEED_B64,
  );

  const hasNativeDemoOverride = Boolean(
    nativeMap.UNIC_RUNTIME === "demo" ||
      nativeMap.UNIC_DEMO_SCENE ||
      nativeMap.UNIC_DEMO_STAGE ||
      nativeMap.UNIC_DEMO_LANGUAGE ||
      nativeMap.UNIC_DEMO_THEME ||
      nativeMap.UNIC_DEMO_TAB ||
      nativeMap.UNIC_DEMO_SETTINGS_SECTION ||
      nativeMap.UNIC_DEMO_SEED_JSON ||
      nativeMap.UNIC_DEMO_SEED_B64,
  );

  cachedConfig = {
    runtime,
    scene: scene && scene.length > 0 ? scene : undefined,
    stage,
    language,
    theme,
    tab,
    settingsSection,
    seedOverride,
    hasNativeDemoOverride,
  };
  return cachedConfig;
}

export function shouldActivateDemoRuntime(): boolean {
  const cfg = getDemoLaunchConfig();
  if (cfg.runtime === "demo" || cfg.hasNativeDemoOverride) {
    return true;
  }
  if (cfg.runtime === "native") {
    return false;
  }
  if (
    cfg.scene ||
    cfg.stage ||
    cfg.language ||
    cfg.theme ||
    cfg.tab ||
    cfg.settingsSection ||
    cfg.seedOverride
  ) {
    return true;
  }
  return !hasNativeUnicEngineModule();
}
