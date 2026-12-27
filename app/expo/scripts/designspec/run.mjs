import { existsSync, readdirSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  evaluateKeyboardSheetFullscreenPixels,
  evaluateScreenshotPixels,
} from "./pixel.mjs";
import { evaluateSettingsInteractions } from "./settings.mjs";
import { evaluateSheetKeyboardLaws } from "./sheet_keyboard.mjs";
import { evaluateDeviceSheetVideo } from "./sheet_motion.mjs";
import { loadDesignSpec, parseToml, runAntiTamperSelfTest } from "./spec.mjs";
import {
  evaluateStabilityGroup,
  evaluateStateStabilityCodeLaws,
  scanDynamicSheetRisks,
} from "./stability.mjs";
import {
  evaluateIosSwipeMotionCodeLaws,
  evaluateSwipeSequencePixels,
  evaluateSwipeVideoPixels,
} from "./swipe_motion.mjs";
import {
  evaluateRefreshFeedbackCodeLaws,
  evaluateRefreshRecordings,
  evaluateRefreshSequencePixels,
  evaluateRefreshVideoPixels,
} from "./refresh_feedback.mjs";
import { evaluateIosTypographyLaws } from "./typography.mjs";

const expoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../..");

function parseArgs(argv) {
  const refreshOptions = new Set();
  const args = {
    screenshotsDir: null,
    stabilityDir: null,
    stabilitySpecPath: null,
    stripsDir: null,
    swipeFramesDir: null,
    swipeVideoPath: null,
    refreshFramesDir: null,
    refreshVideoPath: null,
    platform: null,
    groups: [],
    scanSheets: false,
    json: false,
  };
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === "--screenshots" && argv[i + 1]) {
      args.screenshotsDir = resolve(argv[i + 1]);
      i += 1;
    } else if (argv[i] === "--stability-dir" && argv[i + 1]) {
      args.stabilityDir = resolve(argv[i + 1]);
      i += 1;
    } else if (argv[i] === "--stability-spec" && argv[i + 1]) {
      args.stabilitySpecPath = resolve(argv[i + 1]);
      i += 1;
    } else if (argv[i] === "--strips-dir" && argv[i + 1]) {
      args.stripsDir = resolve(argv[i + 1]);
      i += 1;
    } else if (argv[i] === "--swipe-frames" && argv[i + 1]) {
      args.swipeFramesDir = resolve(argv[i + 1]);
      i += 1;
    } else if (argv[i] === "--swipe-video" && argv[i + 1]) {
      args.swipeVideoPath = resolve(argv[i + 1]);
      i += 1;
    } else if (argv[i] === "--device-sheet-video") {
      const value = argv[++i];
      if (!value || value.startsWith("--") || args.deviceSheetVideo) throw new Error("Expected one device sheet video");
      args.deviceSheetVideo = resolve(value);
    } else if (argv[i].startsWith("--refresh-")) {
      const key = argv[i];
      if (refreshOptions.has(key)) throw new Error(`Repeated refresh option: ${key}`);
      refreshOptions.add(key);
      const value = argv[++i];
      if (!value || value.startsWith("--")) throw new Error(`Missing value for ${key}`);
      if (key === "--refresh-frames") args.refreshFramesDir = resolve(value);
      else if (key === "--refresh-video") args.refreshVideoPath = resolve(value);
      else if (key === "--refresh-roi" && /^\d+(,\d+){3}$/.test(value)) args.roi = value.split(",").map(Number);
      else if (key === "--refresh-taps" && /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value))) {
        args.expectedTaps = Number(value);
      }
      else throw new Error(`Invalid refresh option: ${key}`);
    } else if (argv[i] === "--platform" && argv[i + 1]) {
      args.platform = argv[i + 1];
      i += 1;
    } else if (argv[i] === "--group" && argv[i + 1]) {
      args.groups.push(...argv[i + 1].split(",").map((s) => s.trim()).filter(Boolean));
      i += 1;
    } else if (argv[i] === "--scan-sheets") {
      args.scanSheets = true;
    } else if (argv[i] === "--json") {
      args.json = true;
    }
  }
  const inputs = [args.refreshFramesDir, args.refreshVideoPath].filter(Boolean).length;
  if (args.deviceSheetVideo && args.scanSheets) throw new Error("Cannot scan sheets and evaluate a video together");
  if (inputs > 1 || (!inputs && (args.roi || args.expectedTaps)) || (inputs && args.scanSheets)) {
    throw new Error("Use exactly one of --refresh-video or --refresh-frames for a capture");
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
  const { laws, scenes, stabilityGroups } = loadDesignSpec(expoRoot);

  // Optional static codebase risk scanner for unpinned dynamic Android bottom sheets.
  if (args.scanSheets) {
    const findings = scanDynamicSheetRisks(expoRoot);
    if (args.json) {
      console.log(JSON.stringify(findings, null, 2));
    } else {
      console.log(`Dynamic Android <AppBottomSheet> Risk Scan (${findings.length} sheet(s)):`);
      for (const f of findings) {
        const tag = f.risk.toUpperCase().padEnd(6);
        console.log(
          `  [${tag}] ${f.file}:${f.line}  (${f.pinMode})  triggers=[${f.triggers.join(", ")}]`,
        );
      }
    }
    return;
  }

  // 1. Anti-tamper fault-injection self-test (SPEC_TAMPERED).
  runAntiTamperSelfTest(laws, scenes, stabilityGroups);

  // 2. Evaluate static design laws on scoped surfaces.
  const violations = [
    ...evaluateIosTypographyLaws(expoRoot, laws.ios_typography),
    ...evaluateSheetKeyboardLaws(expoRoot, laws.sheet_keyboard),
    ...evaluateSettingsInteractions(expoRoot, laws.settings_interaction),
    ...evaluateStateStabilityCodeLaws(expoRoot, laws.state_stability),
    ...evaluateIosSwipeMotionCodeLaws(expoRoot, laws.ios_swipe_motion),
    ...evaluateRefreshFeedbackCodeLaws(expoRoot, laws.refresh_feedback),
  ];

  // 3. Evaluate single-frame pixel laws on rendered simulator screenshots if provided.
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

  // 4. Evaluate cross-state pixel stability groups if `--stability-dir` (or custom spec) is provided.
  let stabilityGroupsChecked = 0;
  const stabilityReports = [];
  if (args.stabilityDir) {
    const groupsToRun = args.stabilitySpecPath
      ? (parseToml(readFileSync(args.stabilitySpecPath, "utf8")).groups ?? [])
      : stabilityGroups;

    for (const group of groupsToRun) {
      if (args.platform && group.platform !== args.platform) continue;
      if (
        args.groups.length > 0 &&
        !args.groups.some((f) => group.id === f || group.id.startsWith(`${f}:`) || group.id.includes(f))
      ) {
        continue;
      }
      const resolved = new Map();
      for (const name of group.states ?? []) {
        const hit = findFileRecursive(args.stabilityDir, name);
        if (hit) resolved.set(name, hit);
      }
      const res = evaluateStabilityGroup(group, resolved, laws.state_stability, {
        stripsDir: args.stripsDir,
      });
      stabilityGroupsChecked += 1;
      stabilityReports.push(res);
      violations.push(...res.violations);
    }
  }

  // 5. Evaluate iOS swipe motion pixel sequence (PNG frames directory or MP4 recording) if provided.
  let swipeReport = null;
  if (args.swipeFramesDir) {
    const frames = readdirSync(args.swipeFramesDir)
      .filter((f) => f.endsWith(".png"))
      .sort()
      .map((f) => join(args.swipeFramesDir, f));
    swipeReport = evaluateSwipeSequencePixels(frames, laws.ios_swipe_motion, args.swipeFramesDir);
    violations.push(...swipeReport.violations);
  } else if (args.swipeVideoPath) {
    swipeReport = evaluateSwipeVideoPixels(args.swipeVideoPath, laws.ios_swipe_motion);
    violations.push(...swipeReport.violations);
  }

  // 6. Replay the six recording controls by default, or inspect one supplied capture.
  const { roi, expectedTaps } = args;
  let refreshReport;
  if (args.refreshFramesDir) {
    const frames = readdirSync(args.refreshFramesDir)
      .filter((f) => f.endsWith(".png"))
      .sort(new Intl.Collator("en", { numeric: true }).compare)
      .map((f) => join(args.refreshFramesDir, f));
    refreshReport = evaluateRefreshSequencePixels(frames, laws.refresh_feedback, {
      sourceLabel: args.refreshFramesDir,
      roi, expectedTaps,
    });
  } else if (args.refreshVideoPath) {
    refreshReport = evaluateRefreshVideoPixels(args.refreshVideoPath, laws.refresh_feedback, {
      roi, expectedTaps,
    });
  } else {
    refreshReport = evaluateRefreshRecordings(expoRoot, laws.refresh_feedback);
  }
  violations.push(...refreshReport.violations);

  const deviceSheetReport = args.deviceSheetVideo
    ? evaluateDeviceSheetVideo(args.deviceSheetVideo, laws.android_device_sheet)
    : null;
  if (deviceSheetReport) violations.push(...deviceSheetReport.violations);

  if (args.json) {
    console.log(
      JSON.stringify(
        {
          passed: violations.length === 0,
          scopedFiles: laws.ios_typography.scoped_files.length,
          scenes: scenes.length,
          screenshotsChecked,
          stabilityGroupsChecked,
          stabilityReports,
          swipeReport,
          deviceSheetReport,
          refreshReport,
          violations,
        },
        null,
        2,
      ),
    );
    if (violations.length > 0) process.exit(1);
    return;
  }

  if (violations.length > 0) {
    console.error(`Mobile DesignSpec FAILED (${violations.length} violation(s)):`);
    for (const v of violations) {
      console.error(`  [${v.ruleId}] ${v.location}: ${v.message}`);
    }
    process.exit(1);
  }

  console.log(
    `Mobile DesignSpec PASSED (anti-tamper=ok, scoped_files=${laws.ios_typography.scoped_files.length}, scenes=${scenes.length}, screenshots=${screenshotsChecked}, stability_groups=${stabilityGroupsChecked}, refresh_recordings=${refreshReport.cases?.length ?? 1})`,
  );
}

main();
