#!/usr/bin/env node
/**
 * Reproducible mobile UI scene preview & screenshot capture script for iOS Simulator
 *
 * Drives the isolated dev shell (`app.uniclipboard.UniClipboard.dev`)
 * in Demo Runtime mode via native launch overrides (`SIMCTL_CHILD_*`),
 * avoiding external URL Schemes (no iOS system confirmation dialog) and requiring zero edits
 * to production screen components.
 */

import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

const EXPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const REPO_ROOT = resolve(EXPO_ROOT, "../..");
const DEFAULT_ARTIFACTS_ROOT = join(REPO_ROOT, ".artifacts", "mobile-demo-scenes");
const SCENES_PATH = join(EXPO_ROOT, "src/engine/demoScenes.json");
const IOS_APP_ID = "app.uniclipboard.UniClipboard.dev";

const LANGUAGE_ALIASES = {
  zh: "zh-CN",
  "zh-cn": "zh-CN",
  "zh-hans": "zh-CN",
  "zh-hans-cn": "zh-CN",
  en: "en",
  "en-us": "en",
  "en-gb": "en",
  ru: "ru",
  "ru-ru": "ru",
  pt: "pt-BR",
  "pt-br": "pt-BR",
  de: "de",
  "de-de": "de",
};

const APPLE_LANGUAGE_MAP = {
  "zh-CN": "zh-Hans",
  en: "en",
  ru: "ru",
  "pt-BR": "pt-BR",
  de: "de",
};

function printHelp() {
  console.log(`Usage:
  node scripts/capture-demo-scenes.mjs --list-scenes [--json]
  node scripts/capture-demo-scenes.mjs --platform ios [options]

Scene selection:
  --list-scenes                  Print all registered declarative scenes and exit
  --scene <id[,id...]>           One or more scene IDs (repeatable or comma-separated)
  --category <cat[,cat...]>      Select scenes by category (approval|home|devices|settings|setup|sheet)
  --all                          Capture all registered scenes
  --seed-file <path>             Optional JSON seed file (standalone or merged on top of --scene)
  --seed-json <json>             Optional inline JSON seed override

Overrides (repeatable / comma-separated for matrix capture):
  --language <lang[,lang...]>    zh-CN|en|de|ru|pt-BR (aliases: zh, zh-Hans, pt)
  --theme <theme[,theme...]>     light|dark|auto
  --tab <tab>                    Clipboard|Devices|Preferences
  --settings-section <section>   e.g. clipboard|storage|account|sync|history|privacy|about
  --stage <stage>                main|onboarding|setup

Platform & build options:
  --platform <ios>  Target simulator platform
  --ios-device <udid>            Booted iOS Simulator UDID (default: auto-detect booted)
  --ios-app <path>               Path to isolated Simulator .app bundle to install
  --build                        Build isolated Release Demo .app before capturing
  --settle-ms <ms>               Wait time after launch before screenshot (default: 3600 iOS)
  --out <dir>                    Output directory (default: <repo>/.artifacts/mobile-demo-scenes/<timestamp>)
  --no-status-bar-override       Keep live simulator status bar instead of 09:41 clean state
  --json                         Print JSON manifest/list to stdout
  --help                         Show this help message
`);
}

function loadScenesManifest() {
  const raw = JSON.parse(readFileSync(SCENES_PATH, "utf8"));
  return raw.scenes;
}

function splitCsvValues(values) {
  if (!values) return [];
  const items = [];
  for (const entry of values) {
    for (const part of entry.split(",")) {
      const trimmed = part.trim();
      if (trimmed) items.push(trimmed);
    }
  }
  return items;
}

function normalizeLanguage(raw) {
  const key = raw.trim().toLowerCase().replace(/_/g, "-");
  const resolved = LANGUAGE_ALIASES[key];
  if (!resolved) {
    throw new Error(
      `Unsupported language "${raw}". Supported: zh-CN, en, de, ru, pt-BR`,
    );
  }
  return resolved;
}

function normalizeTheme(raw) {
  const value = raw.trim().toLowerCase();
  if (value === "system") return "auto";
  if (value === "light" || value === "dark" || value === "auto") return value;
  throw new Error(`Unsupported theme "${raw}". Supported: light, dark, auto`);
}

function execText(cmd, args, options = {}) {
  return execFileSync(cmd, args, {
    cwd: options.cwd ?? EXPO_ROOT,
    encoding: "utf8",
    maxBuffer: 32 * 1024 * 1024,
    env: options.env ?? process.env,
    stdio: options.inherit ? "inherit" : ["ignore", "pipe", "pipe"],
  });
}

function parsePngDimensions(buffer) {
  const magic = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
  if (buffer.length < 24 || !buffer.subarray(0, 8).equals(magic)) {
    throw new Error("Captured file is not a valid PNG image");
  }
  const width = buffer.readUInt32BE(16);
  const height = buffer.readUInt32BE(20);
  if (width === 0 || height === 0) {
    throw new Error(`Invalid PNG dimensions: ${width}x${height}`);
  }
  return { width, height };
}

function sha256(buffer) {
  return createHash("sha256").update(buffer).digest("hex");
}

function resolveIosDevice(explicitUdid) {
  const raw = JSON.parse(execText("xcrun", ["simctl", "list", "devices", "--json"]));
  const all = [];
  for (const [runtime, list] of Object.entries(raw.devices ?? {})) {
    if (!runtime.includes(".iOS-")) continue;
    for (const dev of list) {
      all.push({ ...dev, runtime });
    }
  }
  if (explicitUdid) {
    const found = all.find((d) => d.udid === explicitUdid);
    if (!found) {
      throw new Error(`iOS Simulator "${explicitUdid}" not found`);
    }
    if (found.state !== "Booted") {
      throw new Error(
        `iOS Simulator "${found.name}" (${found.udid}) is ${found.state}. Boot it first: xcrun simctl boot ${found.udid}`,
      );
    }
    return found;
  }
  const booted = all.filter((d) => d.state === "Booted");
  if (booted.length === 0) {
    throw new Error(
      "No booted iOS Simulator found. Boot one first (e.g. `open -a Simulator` or `xcrun simctl boot <udid>`) or pass --ios-device <udid>.",
    );
  }
  return booted[0];
}

function ensureIosApp(udid, appPath, shouldBuild) {
  let targetApp = appPath ? resolve(appPath) : null;
  if (shouldBuild) {
    console.error("[ios] Building isolated Release Demo Simulator .app...");
    const metroTmp = mkdtempSync(join(tmpdir(), "unic-ios-demo-metro-"));
    const derivedData = join(REPO_ROOT, ".cache/ios-demo/DerivedData");
    const buildEnv = {
      ...process.env,
      EXPO_NO_TELEMETRY: "1",
      EXPO_PUBLIC_UNIC_RUNTIME: "demo",
      TMPDIR: metroTmp,
    };
    try {
      if (!existsSync(join(EXPO_ROOT, "ios/UniClipboardUIShell.xcworkspace"))) {
        execText("npx", ["expo", "prebuild", "--platform", "ios", "--no-install"], {
          env: buildEnv,
          inherit: true,
        });
      }
      if (!existsSync(join(EXPO_ROOT, "ios/Pods"))) {
        execText("pod", ["install"], {
          cwd: join(EXPO_ROOT, "ios"),
          env: buildEnv,
          inherit: true,
        });
      }
      const arch = process.arch === "x64" ? "x86_64" : "arm64";
      execText(
        "xcodebuild",
        [
          "-workspace",
          "ios/UniClipboardUIShell.xcworkspace",
          "-scheme",
          "UniClipboardUIShell",
          "-configuration",
          "Release",
          "-destination",
          "generic/platform=iOS Simulator",
          "-derivedDataPath",
          derivedData,
          "-xcconfig",
          join(EXPO_ROOT, "ios-cache.xcconfig"),
          `ARCHS=${arch}`,
          "CODE_SIGN_IDENTITY=-",
        ],
        { env: buildEnv, inherit: true },
      );
      targetApp = join(
        derivedData,
        "Build/Products/Release-iphonesimulator/UniClipboardUIShell.app",
      );
    } finally {
      rmSync(metroTmp, { recursive: true, force: true });
    }
  }

  if (targetApp) {
    const bundleId = execText("/usr/libexec/PlistBuddy", [
      "-c",
      "Print :CFBundleIdentifier",
      join(targetApp, "Info.plist"),
    ]).trim();
    if (bundleId !== IOS_APP_ID) {
      throw new Error(
        `Refusing to install iOS bundle "${bundleId}"; expected isolated dev bundle "${IOS_APP_ID}".`,
      );
    }
    console.error(`[ios] Installing ${targetApp} onto ${udid}...`);
    execText("xcrun", ["simctl", "install", udid, targetApp]);
    return;
  }

  try {
    execText("xcrun", ["simctl", "get_app_container", udid, IOS_APP_ID, "app"]);
  } catch {
    throw new Error(
      `Isolated iOS dev app (${IOS_APP_ID}) is not installed on Simulator ${udid}. Re-run with --build or --ios-app /path/to/UniClipboardUIShell.app.`,
    );
  }
}

function buildFilename(platform, sceneId, language, theme, multiLang, multiTheme) {
  const parts = [platform, sceneId];
  if (multiLang && language) parts.push(language);
  if (multiTheme && theme) parts.push(theme);
  return `${parts.join("-")}.png`;
}

async function captureIosTasks(device, tasks, opts) {
  const results = [];
  if (!opts.noStatusBarOverride) {
    try {
      execText("xcrun", [
        "simctl",
        "status_bar",
        device.udid,
        "override",
        "--time",
        "9:41",
        "--batteryState",
        "charged",
        "--batteryLevel",
        "100",
        "--wifiBars",
        "3",
        "--cellularMode",
        "active",
        "--cellularBars",
        "4",
      ]);
    } catch {
      // Status bar override is best-effort across Xcode versions.
    }
  }

  try {
    for (let idx = 0; idx < tasks.length; idx += 1) {
      const task = tasks[idx];
      const effectiveTheme = task.theme ?? task.sceneTheme;
      if (effectiveTheme === "light" || effectiveTheme === "dark") {
        execText("xcrun", ["simctl", "ui", device.udid, "appearance", effectiveTheme]);
      }

      const env = {
        ...process.env,
        SIMCTL_CHILD_UNIC_RUNTIME: "demo",
      };
      if (task.sceneId) env.SIMCTL_CHILD_UNIC_DEMO_SCENE = task.sceneId;
      if (task.language) env.SIMCTL_CHILD_UNIC_DEMO_LANGUAGE = task.language;
      if (task.theme) env.SIMCTL_CHILD_UNIC_DEMO_THEME = task.theme;
      if (task.tab) env.SIMCTL_CHILD_UNIC_DEMO_TAB = task.tab;
      if (task.settingsSection) env.SIMCTL_CHILD_UNIC_DEMO_SETTINGS_SECTION = task.settingsSection;
      if (task.stage) env.SIMCTL_CHILD_UNIC_DEMO_STAGE = task.stage;
      if (task.seedB64) env.SIMCTL_CHILD_UNIC_DEMO_SEED_B64 = task.seedB64;

      const launchArgs = [
        "simctl",
        "launch",
        "--terminate-running-process",
        device.udid,
        IOS_APP_ID,
      ];
      const effectiveLanguage = task.language ?? task.sceneLanguage;
      if (effectiveLanguage && APPLE_LANGUAGE_MAP[effectiveLanguage]) {
        launchArgs.push("-AppleLanguages", `(${APPLE_LANGUAGE_MAP[effectiveLanguage]})`);
      }

      execText("xcrun", launchArgs, { env });
      const baseSettleMs = opts.settleMs ?? 3600;
      const firstLaunchBonusMs = idx === 0 && opts.justInstalled ? 2400 : 0;
      await delay(baseSettleMs + firstLaunchBonusMs);

      const fileName = buildFilename(
        "ios",
        task.slug,
        task.language,
        task.theme,
        opts.multiLang,
        opts.multiTheme,
      );
      const outPath = join(opts.outDir, fileName);
      execText("xcrun", ["simctl", "io", device.udid, "screenshot", "--type=png", outPath]);
      const bytes = readFileSync(outPath);
      const { width, height } = parsePngDimensions(bytes);
      results.push({
        platform: "ios",
        device: device.name,
        scene: task.slug,
        language: effectiveLanguage ?? "system",
        theme: effectiveTheme ?? "system",
        file: outPath,
        fileName,
        width,
        height,
        bytes: bytes.length,
        sha256: sha256(bytes),
      });
      console.error(`[ios] Captured ${fileName} (${width}x${height})`);
    }
  } finally {
    if (!opts.noStatusBarOverride) {
      try {
        execText("xcrun", ["simctl", "status_bar", device.udid, "clear"]);
      } catch {
        // ignore cleanup failure
      }
    }
  }
  return results;
}

async function main() {
  const { values } = parseArgs({
    args: process.argv.slice(2),
    options: {
      help: { type: "boolean" },
      "list-scenes": { type: "boolean" },
      json: { type: "boolean" },
      platform: { type: "string" },
      scene: { type: "string", multiple: true },
      category: { type: "string", multiple: true },
      all: { type: "boolean" },
      "seed-file": { type: "string" },
      "seed-json": { type: "string" },
      language: { type: "string", multiple: true },
      theme: { type: "string", multiple: true },
      tab: { type: "string" },
      "settings-section": { type: "string" },
      stage: { type: "string" },
      "ios-device": { type: "string" },
      "ios-app": { type: "string" },
      build: { type: "boolean" },
      "settle-ms": { type: "string" },
      out: { type: "string" },
      "no-status-bar-override": { type: "boolean" },
    },
  });

  if (values.help) {
    printHelp();
    return;
  }

  const allScenes = loadScenesManifest();
  const sceneMap = new Map(allScenes.map((scene) => [scene.id, scene]));

  if (values["list-scenes"]) {
    if (values.json) {
      console.log(
        JSON.stringify(
          allScenes.map(({ id, category, description }) => ({ id, category, description })),
          null,
          2,
        ),
      );
      return;
    }
    const maxId = Math.max(...allScenes.map((s) => s.id.length));
    for (const scene of allScenes) {
      console.log(
        `${scene.id.padEnd(maxId + 2)} [${scene.category.padEnd(8)}]  ${scene.description}`,
      );
    }
    return;
  }

  if (values.platform !== "ios") {
    throw new Error("--platform must be ios (see --help)");
  }

  let seedB64;
  if (values["seed-file"] && values["seed-json"]) {
    throw new Error("Pass either --seed-file or --seed-json, not both");
  }
  if (values["seed-file"]) {
    const rawSeed = readFileSync(resolve(values["seed-file"]), "utf8");
    JSON.parse(rawSeed);
    seedB64 = Buffer.from(rawSeed, "utf8").toString("base64");
  } else if (values["seed-json"]) {
    JSON.parse(values["seed-json"]);
    seedB64 = Buffer.from(values["seed-json"], "utf8").toString("base64");
  }

  const requestedSceneIds = splitCsvValues(values.scene);
  const requestedCategories = splitCsvValues(values.category);
  const selectedScenes = [];

  if (values.all) {
    selectedScenes.push(...allScenes);
  } else {
    for (const cat of requestedCategories) {
      const matched = allScenes.filter((scene) => scene.category === cat);
      if (matched.length === 0) {
        throw new Error(`No scenes found in category "${cat}"`);
      }
      for (const scene of matched) {
        if (!selectedScenes.some((item) => item.id === scene.id)) {
          selectedScenes.push(scene);
        }
      }
    }
    for (const id of requestedSceneIds) {
      const scene = sceneMap.get(id);
      if (!scene) {
        const known = allScenes.map((s) => s.id).join(", ");
        throw new Error(`Unknown scene "${id}". Registered scenes: ${known}`);
      }
      if (!selectedScenes.some((item) => item.id === scene.id)) {
        selectedScenes.push(scene);
      }
    }
  }

  if (selectedScenes.length === 0 && !seedB64) {
    throw new Error("Select at least one scene (--scene, --category, --all) or provide --seed-file/--seed-json.");
  }

  const languages = splitCsvValues(values.language).map(normalizeLanguage);
  const themes = splitCsvValues(values.theme).map(normalizeTheme);
  const langLoop = languages.length > 0 ? languages : [undefined];
  const themeLoop = themes.length > 0 ? themes : [undefined];

  const baseEntries =
    selectedScenes.length > 0
      ? selectedScenes.map((scene) => ({
          slug: scene.id,
          sceneId: scene.id,
          sceneLanguage: scene.seed?.ui?.language,
          sceneTheme: scene.seed?.ui?.theme,
        }))
      : [{ slug: "custom", sceneId: undefined, sceneLanguage: undefined, sceneTheme: undefined }];

  const tasks = [];
  for (const entry of baseEntries) {
    for (const language of langLoop) {
      for (const theme of themeLoop) {
        tasks.push({
          ...entry,
          language,
          theme,
          tab: values.tab,
          settingsSection: values["settings-section"],
          stage: values.stage,
          seedB64,
        });
      }
    }
  }

  const settleMs =
    values["settle-ms"] !== undefined ? Number.parseInt(values["settle-ms"], 10) : undefined;
  if (settleMs !== undefined && (!Number.isFinite(settleMs) || settleMs < 0)) {
    throw new Error("--settle-ms must be a non-negative integer");
  }

  const stamp = new Date().toISOString().replace(/[:.]/g, "-");
  const outDir = resolve(values.out ?? join(DEFAULT_ARTIFACTS_ROOT, stamp));
  mkdirSync(outDir, { recursive: true });

  const captureOpts = {
    outDir,
    settleMs,
    multiLang: languages.length > 1,
    multiTheme: themes.length > 1,
    noStatusBarOverride: Boolean(values["no-status-bar-override"]),
  };

  const iosDevice = resolveIosDevice(values["ios-device"]);
  ensureIosApp(iosDevice.udid, values["ios-app"], Boolean(values.build));
  const captures = await captureIosTasks(iosDevice, tasks, {
    ...captureOpts,
    justInstalled: Boolean(values.build || values["ios-app"]),
  });

  const manifest = {
    generatedAt: new Date().toISOString(),
    outputDir: outDir,
    count: captures.length,
    captures,
  };
  const manifestPath = join(outDir, "manifest.json");
  writeFileSync(manifestPath, `${JSON.stringify(manifest, null, 2)}\n`);

  if (values.json) {
    console.log(JSON.stringify(manifest, null, 2));
    return;
  }

  console.log(`\nCaptured ${captures.length} PNG screenshot(s) in ${outDir}:`);
  for (const item of captures) {
    console.log(
      `  - ${item.fileName} (${item.width}x${item.height}, ${item.language}, ${item.theme}) -> ${item.file}`,
    );
  }
  console.log(`\nManifest: ${manifestPath}`);
  console.log("\nPR visual evidence attachment snippet:");
  const attachFlags = captures
    .map((item) => `  --attach "${item.file}#${item.platform} ${item.scene}"`)
    .join(" \\\n");
  console.log(`gh pr edit <pr-number> \\\n${attachFlags}`);
}

main().catch((error) => {
  console.error(`Error: ${error instanceof Error ? error.message : String(error)}`);
  process.exit(1);
});
