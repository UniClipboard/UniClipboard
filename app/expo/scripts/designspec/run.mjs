import { existsSync, readdirSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  evaluateKeyboardSheetFullscreenPixels,
  evaluateScreenshotPixels,
} from "./pixel.mjs";
import { evaluateSheetKeyboardLaws } from "./sheet_keyboard.mjs";
import { evaluateSettingsInteractions } from "./settings.mjs";
import { loadDesignSpec, runAntiTamperSelfTest } from "./spec.mjs";
import { evaluateIosTypographyLaws } from "./typography.mjs";

const expoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../..");

function parseArgs(argv) {
  const args = { screenshotsDir: null, platform: null };
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === "--screenshots" && argv[i + 1]) {
      args.screenshotsDir = resolve(argv[i + 1]);
      i += 1;
    } else if (argv[i] === "--platform" && argv[i + 1]) {
      args.platform = argv[i + 1];
      i += 1;
    }
  }
  return args;
}

function findFileRecursive(dir, filename) {
  if (!existsSync(dir)) return null;
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      const hit = findFileRecursive(full, filename);
      if (hit) return hit;
    } else if (entry.name === filename) {
      return full;
    }
  }
  return null;
}

function main() {
  const args = parseArgs(process.argv.slice(2));
  const { laws, scenes } = loadDesignSpec(expoRoot);

  // 1. Anti-tamper fault-injection self-test (SPEC_TAMPERED).
  runAntiTamperSelfTest(laws, scenes);

  // 2. Evaluate iOS HIG typography & hit-target laws on scoped surfaces.
  const violations = [
    ...evaluateIosTypographyLaws(expoRoot, laws.ios_typography),
    ...evaluateSheetKeyboardLaws(expoRoot, laws.sheet_keyboard),
    ...evaluateSettingsInteractions(expoRoot, laws.settings_interaction),
  ];

  // 3. Evaluate pixel laws on rendered simulator screenshots if provided.
  let screenshotsChecked = 0;
  if (args.screenshotsDir) {
    for (const scene of scenes) {
      if (!scene.screenshot) continue;
      if (args.platform && scene.platform !== args.platform) continue;
      const hit = findFileRecursive(args.screenshotsDir, scene.screenshot);
      if (!hit) {
        violations.push({
          ruleId: "SPEC-MOB-SCENE-MISSING",
          location: scene.id,
          message: `Missing rendered screenshot "${scene.screenshot}" under ${args.screenshotsDir}`,
        });
        continue;
      }
      const res = evaluateScreenshotPixels(scene.id, hit, laws.pixel);
      screenshotsChecked += 1;
      violations.push(...res.violations);
      if (scene.keyboard_open) {
        const kbRes = evaluateKeyboardSheetFullscreenPixels(
          scene.id,
          hit,
          laws.sheet_keyboard,
        );
        violations.push(...kbRes.violations);
      }
    }
  }

  if (violations.length > 0) {
    console.error(`Mobile DesignSpec FAILED (${violations.length} violation(s)):`);
    for (const v of violations) {
      console.error(`  [${v.ruleId}] ${v.location}: ${v.message}`);
    }
    process.exit(1);
  }

  console.log(
    `Mobile DesignSpec PASSED (anti-tamper=ok, scoped_files=${laws.ios_typography.scoped_files.length}, scenes=${scenes.length}, screenshots=${screenshotsChecked})`,
  );
}

main();
