#!/usr/bin/env node
/** Capture declarative demo scenes on an isolated Android emulator. */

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
const ANDROID_APP_ID = "app.uniclipboard.android.dev";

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

function printHelp() {
  console.log(`Usage:
  node scripts/capture-demo-scenes.mjs --list-scenes [--json]
  node scripts/capture-demo-scenes.mjs --platform android [options]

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
  --platform <android>  Target the Android emulator
  --android-device <serial>      Booted Android Emulator serial (default: auto-detect emulator-*)
  --android-app <path>           Path to isolated Emulator .apk to install
  --build                        Build the Android demo APK before capture
  --settle-ms <ms>               Wait time after launch before screenshot (default: 3200)
  --out <dir>                    Output directory (default: <repo>/.artifacts/mobile-demo-scenes/<timestamp>)
  --no-status-bar-override       Keep live emulator status bar instead of 09:41 clean state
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

function execBuffer(cmd, args, options = {}) {
  return execFileSync(cmd, args, {
    cwd: options.cwd ?? EXPO_ROOT,
    maxBuffer: 64 * 1024 * 1024,
    env: options.env ?? process.env,
    stdio: ["ignore", "pipe", "pipe"],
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

function resolveAndroidDevice(explicitSerial) {
  const output = execText("adb", ["devices", "-l"]);
  const online = output
    .split("\n")
    .slice(1)
    .map((line) => line.trim())
    .filter((line) => line && /\bdevice\b/.test(line))
    .map((line) => line.split(/\s+/)[0]);

  const verifyEmulator = (serial) => {
    if (!/^emulator-\d+$/.test(serial)) {
      throw new Error(
        `Refusing to target non-emulator Android device "${serial}". Only Android Emulators (emulator-*) are allowed.`,
      );
    }
    const qemu = execText("adb", ["-s", serial, "shell", "getprop", "ro.kernel.qemu"]).trim();
    if (qemu !== "1") {
      throw new Error(
        `Refusing to target physical Android device "${serial}" (ro.kernel.qemu=${qemu}).`,
      );
    }
    const booted = execText("adb", [
      "-s",
      serial,
      "shell",
      "getprop",
      "sys.boot_completed",
    ]).trim();
    if (booted !== "1") {
      throw new Error(`Android Emulator "${serial}" has not finished booting yet.`);
    }
    const model = execText("adb", ["-s", serial, "shell", "getprop", "ro.product.model"]).trim();
    const abi = execText("adb", ["-s", serial, "shell", "getprop", "ro.product.cpu.abi"]).trim();
    return { serial, model: model || serial, abi: abi || "arm64-v8a" };
  };

  if (explicitSerial) {
    if (!online.includes(explicitSerial)) {
      throw new Error(`Android Emulator "${explicitSerial}" is not online in adb devices.`);
    }
    return verifyEmulator(explicitSerial);
  }

  const emulators = online.filter((serial) => /^emulator-\d+$/.test(serial));
  if (emulators.length === 0) {
    throw new Error(
      "No booted Android Emulator found. Start an AVD first (e.g. `emulator -avd Pixel_8`) or pass --android-device emulator-5554.",
    );
  }
  return verifyEmulator(emulators[0]);
}

function ensureAndroidApp(device, apkPath, shouldBuild) {
  let targetApk = apkPath ? resolve(apkPath) : null;
  if (shouldBuild) {
    console.error(`[android] Building isolated Release Demo APK (${device.abi})...`);
    const metroTmp = mkdtempSync(join(tmpdir(), "unic-android-demo-metro-"));
    const buildEnv = {
      ...process.env,
      EXPO_NO_TELEMETRY: "1",
      EXPO_PUBLIC_UNIC_RUNTIME: "demo",
      TMPDIR: metroTmp,
    };
    try {
      if (!existsSync(join(EXPO_ROOT, "android/gradlew"))) {
        execText("npx", ["expo", "prebuild", "--platform", "android", "--no-install"], {
          env: buildEnv,
          inherit: true,
        });
      }
      execText(
        "./gradlew",
        [
          ":app:assembleRelease",
          `--no-build-cache`,
          `-PreactNativeArchitectures=${device.abi}`,
        ],
        {
          cwd: join(EXPO_ROOT, "android"),
          env: buildEnv,
          inherit: true,
        },
      );
      targetApk = join(EXPO_ROOT, "android/app/build/outputs/apk/release/app-release.apk");
    } finally {
      rmSync(metroTmp, { recursive: true, force: true });
    }
  }

  if (targetApk) {
    try {
      const appId = execText(process.env.APKANALYZER_BIN ?? "apkanalyzer", [
        "manifest",
        "application-id",
        targetApk,
      ]).trim();
      if (appId !== ANDROID_APP_ID) {
        throw new Error(
          `Refusing to install Android package "${appId}"; expected isolated dev package "${ANDROID_APP_ID}".`,
        );
      }
    } catch (error) {
      if (error instanceof Error && error.message.startsWith("Refusing to install")) {
        throw error;
      }
      // apkanalyzer is optional; fall back to adb install validation.
    }
    console.error(`[android] Installing ${targetApk} onto ${device.serial}...`);
    execText("adb", ["-s", device.serial, "install", "-r", "--no-streaming", targetApk]);
    return;
  }

  const installed = execText("adb", [
    "-s",
    device.serial,
    "shell",
    "pm",
    "path",
    ANDROID_APP_ID,
  ]).trim();
  if (!installed.startsWith("package:")) {
    throw new Error(
      `Isolated Android dev app (${ANDROID_APP_ID}) is not installed on ${device.serial}. Re-run with --build or --android-app /path/to/app-release.apk.`,
    );
  }
}

function buildFilename(platform, sceneId, language, theme, multiLang, multiTheme) {
  const parts = [platform, sceneId];
  if (multiLang && language) parts.push(language);
  if (multiTheme && theme) parts.push(theme);
  return `${parts.join("-")}.png`;
}

function assertSafeShellToken(name, value) {
  if (!/^[A-Za-z0-9_+=/:-]+$/.test(value)) {
    throw new Error(`Unsafe launch parameter value for ${name}`);
  }
}

async function captureAndroidTasks(device, tasks, opts) {
  const results = [];
  const adb = ["-s", device.serial];
  const shell = (...cmdArgs) => execText("adb", [...adb, "shell", ...cmdArgs]);

  try {
    shell("wm", "dismiss-keyguard");
  } catch {
    // best-effort
  }

  let demoStatusEnabled = false;
  if (!opts.noStatusBarOverride) {
    try {
      shell("settings", "put", "global", "sysui_demo_allowed", "1");
      shell("am", "broadcast", "-a", "com.android.systemui.demo", "-e", "command", "enter");
      shell(
        "am",
        "broadcast",
        "-a",
        "com.android.systemui.demo",
        "-e",
        "command",
        "clock",
        "-e",
        "hhmm",
        "0941",
      );
      shell(
        "am",
        "broadcast",
        "-a",
        "com.android.systemui.demo",
        "-e",
        "command",
        "battery",
        "-e",
        "level",
        "100",
        "-e",
        "plugged",
        "false",
      );
      shell(
        "am",
        "broadcast",
        "-a",
        "com.android.systemui.demo",
        "-e",
        "command",
        "network",
        "-e",
        "wifi",
        "show",
        "-e",
        "level",
        "4",
        "-e",
        "fully",
        "true",
      );
      shell(
        "am",
        "broadcast",
        "-a",
        "com.android.systemui.demo",
        "-e",
        "command",
        "notifications",
        "-e",
        "visible",
        "false",
      );
      demoStatusEnabled = true;
    } catch {
      // Status bar demo mode is best-effort across emulator system images.
    }
  }

  try {
    for (const task of tasks) {
      const effectiveTheme = task.theme ?? task.sceneTheme;
      if (effectiveTheme === "light" || effectiveTheme === "dark") {
        shell("cmd", "uimode", "night", effectiveTheme === "dark" ? "yes" : "no");
      }
      try {
        shell("cmd", "statusbar", "collapse");
      } catch {
        // best-effort
      }

      shell("am", "force-stop", ANDROID_APP_ID);

      const extras = [["UNIC_RUNTIME", "demo"]];
      if (task.sceneId) extras.push(["UNIC_DEMO_SCENE", task.sceneId]);
      if (task.language) extras.push(["UNIC_DEMO_LANGUAGE", task.language]);
      if (task.theme) extras.push(["UNIC_DEMO_THEME", task.theme]);
      if (task.tab) extras.push(["UNIC_DEMO_TAB", task.tab]);
      if (task.settingsSection) extras.push(["UNIC_DEMO_SETTINGS_SECTION", task.settingsSection]);
      if (task.stage) extras.push(["UNIC_DEMO_STAGE", task.stage]);
      if (task.seedB64) extras.push(["UNIC_DEMO_SEED_B64", task.seedB64]);

      const startArgs = ["am", "start", "-W", "-n", `${ANDROID_APP_ID}/.MainActivity`];
      for (const [key, value] of extras) {
        assertSafeShellToken(key, value);
        startArgs.push("--es", key, value);
      }

      const startOut = shell(...startArgs);
      if (!/^Status: ok$/m.test(startOut)) {
        throw new Error(`Android am start failed for scene "${task.slug}":\n${startOut}`);
      }

      await delay(opts.settleMs ?? 3200);

      const fileName = buildFilename(
        "android",
        task.slug,
        task.language,
        task.theme,
        opts.multiLang,
        opts.multiTheme,
      );
      const outPath = join(opts.outDir, fileName);
      const bytes = execBuffer("adb", [...adb, "exec-out", "screencap", "-p"]);
      const { width, height } = parsePngDimensions(bytes);
      writeFileSync(outPath, bytes);
      const effectiveLanguage = task.language ?? task.sceneLanguage;
      results.push({
        platform: "android",
        device: `${device.model} (${device.serial})`,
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
      console.error(`[android] Captured ${fileName} (${width}x${height})`);
    }
  } finally {
    if (demoStatusEnabled) {
      try {
        shell("am", "broadcast", "-a", "com.android.systemui.demo", "-e", "command", "exit");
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
      "android-device": { type: "string" },
      "android-app": { type: "string" },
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

  if (values.platform !== "android") {
    throw new Error("Use --platform android (see --help)");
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

  const device = resolveAndroidDevice(values["android-device"]);
  ensureAndroidApp(device, values["android-app"], Boolean(values.build));
  const captures = await captureAndroidTasks(device, tasks, captureOpts);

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
