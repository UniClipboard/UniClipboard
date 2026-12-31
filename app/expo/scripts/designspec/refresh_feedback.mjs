import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, readFileSync, statSync } from "node:fs";
import { join, resolve } from "node:path";
import ts from "typescript";
import { decodePng } from "./pixel.mjs";
import { measureRefresh } from "./refresh_motion.mjs";
import recordings from "../../designspec/refresh/recordings.json" with { type: "json" };

function lineNumberOf(sourceFile, node) {
  return sourceFile.getLineAndCharacterOfPosition(node.getStart(sourceFile)).line + 1;
}

// Frozen clips exercise the detector. Also check the current render paths so
// restoring just one old spinner branch cannot leave the default gate green.
function checkRefreshButtons(expoRoot, file, ios, law) {
  const path = join(expoRoot, file);
  if (!existsSync(path)) {
    return [{ ruleId: "SPEC-MOB-REFRESH-FILE-MISSING", location: file, message: "Missing refresh controls" }];
  }
  const content = readFileSync(path, "utf8");
  if (ios) {
    // A single native header stays mounted above both ready and unavailable states.
    const control = content.match(/Button \{ attempt \+= 1 \} label: \{[\s\S]*?devices-nearby-refresh/)?.[0] ?? "";
    const duration = Number(control.match(/easeInOut\(duration: ([\d.]+)\), value: attempt/)?.[1]) * 1000;
    if (control.includes('"arrow.clockwise"') && control.includes("360 * Double(attempt)") &&
        duration >= Math.max(law.min_video_episode_ms, law.min_feedback_duration_ms) &&
        duration <= law.max_feedback_duration_ms && content.includes(".task(id: state.active ? attempt : -1)")) return [];
    return [{ruleId: "SPEC-MOB-REFRESH-IN-PLACE", location: file,
      message: "Keep the native refresh arrow mounted and rotate it for the required feedback interval"}];
  }
  const source = ts.createSourceFile(file, content, ts.ScriptTarget.Latest);
  const printer = ts.createPrinter({ removeComments: true });
  const code = node => node ? printer.printNode(ts.EmitHint.Unspecified, node, source).replace(/\s+/g, "") : "";
  const controls = [];
  function visit(node) {
    if (ts.isJsxElement(node)) {
      const id = node.openingElement.attributes.properties.find(
        a => ts.isJsxAttribute(a) && a.name.getText(source) === "testID");
      if (/-nearby-(?:refresh|retry)["'`]/.test(id?.initializer?.getText(source) ?? "")) controls.push(node);
    }
    ts.forEachChild(node, visit);
  }
  visit(source);
  const violations = [];
  if (controls.length !== 2) {
    violations.push({
      ruleId: "SPEC-MOB-REFRESH-CONTROLS", location: file,
      message: "Expected the ready and unavailable nearby refresh buttons",
    });
  }
  for (const control of controls) {
    const glyph = control.children.find(ts.isJsxSelfClosingElement);
    const jsx = code(glyph);
    let durationMs;
    if (jsx.includes("spinning={nearbyRefreshing}")) {
      const icon = source.statements.find(n =>
        ts.isFunctionDeclaration(n) && n.name?.text === glyph.tagName.getText(source));
      const body = code(icon?.body);
      if (body.includes("if(!spinning)return;") && body.includes("<RefreshCw") &&
          body.includes("rotate:`${rotation.value}deg`") && body.includes("<Animated.Viewstyle={animatedStyle}")) {
        durationMs = Number(body.match(/rotation\.value=withTiming\(rotation\.value\+360,\{duration:(\d+)/)?.[1]);
      }
    }
    if (!code(control.openingElement).includes("onPress={handleRefreshNearby}") ||
        !(durationMs >= law.min_video_episode_ms)) {
      violations.push({
        ruleId: "SPEC-MOB-REFRESH-IN-PLACE", location: `${file}:${lineNumberOf(source, control)}`,
        message: `Keep the refresh arrow mounted and rotate it for at least ${law.min_video_episode_ms}ms`,
      });
    }
  }
  return violations;
}

/**
 * Evaluates permanent code invariants ensuring manual refresh actions enforce
 * a minimum visible feedback duration even when the underlying operation fails
 * or completes instantaneously (preventing single-frame spinner flicker).
 */
export function evaluateRefreshFeedbackCodeLaws(expoRoot, law) {
  if (!law?.enabled) return [];
  const violations = [];

  for (const relPath of law.target_files ?? []) {
    const absPath = resolve(expoRoot, relPath);
    if (!existsSync(absPath)) {
      violations.push({
        ruleId: "SPEC-MOB-REFRESH-FILE-MISSING",
        location: relPath,
        message: `Missing refresh feedback target file: ${relPath}`,
      });
      continue;
    }

    const content = readFileSync(absPath, "utf8");
    const sf = ts.createSourceFile(absPath, content, ts.ScriptTarget.Latest, true);

    let minConstName = null;
    let minConstValue = null;
    let minConstLine = 1;
    let hasStartTimestamp = false;
    let hasHoldTimeoutUsingConst = false;
    let hasClearTimeout = false;

    const visit = (node) => {
      if (
        ts.isVariableDeclaration(node) &&
        ts.isIdentifier(node.name) &&
        /(?:MIN_REFRESH.*MS|REFRESH_MIN.*MS)/i.test(node.name.text) &&
        node.initializer &&
        ts.isNumericLiteral(node.initializer)
      ) {
        minConstName = node.name.text;
        minConstValue = Number(node.initializer.text);
        minConstLine = lineNumberOf(sf, node);
      }

      if (ts.isCallExpression(node)) {
        const expr = node.expression.getText(sf);
        if (expr === "Date.now") {
          hasStartTimestamp = true;
        }
        if (expr === "clearTimeout") {
          hasClearTimeout = true;
        }
      }

      ts.forEachChild(node, visit);
    };
    visit(sf);

    if (minConstName === null || !Number.isFinite(minConstValue)) {
      violations.push({
        ruleId: "SPEC-MOB-REFRESH-MIN-DURATION",
        location: relPath,
        message:
          `Manual refresh controller must declare a numeric minimum feedback duration constant ` +
          `(*MIN_REFRESH*_MS) in [${law.min_feedback_duration_ms}, ${law.max_feedback_duration_ms}] ms`,
      });
    } else {
      if (
        minConstValue < law.min_feedback_duration_ms ||
        minConstValue > law.max_feedback_duration_ms
      ) {
        violations.push({
          ruleId: "SPEC-MOB-REFRESH-MIN-DURATION",
          location: `${relPath}:${minConstLine}`,
          message:
            `${minConstName} (${minConstValue}ms) must be within ` +
            `[${law.min_feedback_duration_ms}, ${law.max_feedback_duration_ms}] ms`,
        });
      }

      // Confirm the constant is actively referenced in timing logic with setTimeout + setRefreshing(false).
      const constUses = content.match(new RegExp(`\\b${minConstName}\\b`, "g"))?.length ?? 0;
      const hasSetTimeout = /\bsetTimeout\s*\(/.test(content);
      const hasRefreshingFalse = /\bsetRefreshing\s*\(\s*false\s*\)/.test(content);
      hasHoldTimeoutUsingConst = constUses >= 2 && hasSetTimeout && hasRefreshingFalse;
    }

    if (!hasStartTimestamp || !hasHoldTimeoutUsingConst || !hasClearTimeout) {
      violations.push({
        ruleId: "SPEC-MOB-REFRESH-HOLD-TIMER",
        location: relPath,
        message:
          "Manual refresh must record start time (Date.now()), hold refreshing feedback via setTimeout " +
          "until the minimum feedback duration elapses before clearing setRefreshing(false), and cancel " +
          "the timer with clearTimeout on cleanup",
      });
    }
  }

  return [
    ...violations,
    ...checkRefreshButtons(expoRoot, "../ios/Unic/Devices.swift", true, law),
    ...checkRefreshButtons(expoRoot, "src/screens/pairing/NearbyPairingSection.tsx", false, law),
  ];
}

// The checked-in strips preserve the scan indicator, changing label and button
// in three adjacent cells. Only the button enters the motion detector.
const CELL = 60;
const STRIP_ROI = [2 * CELL, 0, CELL, CELL];

function failure(location, code, message) {
  return {
    frameCount: 0, episodes: [],
    violations: [{ ruleId: `SPEC-MOB-PIX-REFRESH-${code}`, location, message }],
  };
}

function validRegion(roi, width, height) {
  if (roi?.length !== 4 || !roi.every(Number.isSafeInteger)) return false;
  const [x, y, w, h] = roi;
  return x >= 0 && y >= 0 && w === h && w >= 8 &&
    w <= Math.min(width, height) / 3 && x + w <= width && y + h <= height;
}

function cropButton(image, [x, y, w, h], row = 0) {
  const crop = new Uint8Array(w * h);
  for (let j = 0; j < h; j++) {
    let p = ((row + y + j) * image.width + x) * 4;
    for (let i = 0; i < w; i++, p += 4) {
      // Full-range BT.601 luma. This also preserves the grayscale fixture bytes.
      const rgb = image.pixels;
      crop[j * w + i] = (77 * rgb[p] + 150 * rgb[p + 1] + 29 * rgb[p + 2] + 128) >> 8;
    }
  }
  return crop;
}

const regionError = label => failure(label, "REGION",
  "Supply --refresh-roi x,y,width,height tightly centered on the square refresh button in native pixels");

export function evaluateRefreshSequencePixels(paths, law, options = {}) {
  const { sourceLabel = "frames", roi } = options;
  if (paths.length < 2) return failure(sourceLabel, "NO-EPISODE", "Need at least two frames");
  const frames = [];
  try {
    let width, height;
    for (const path of paths) {
      const image = decodePng(path);
      width ??= image.width;
      height ??= image.height;
      if (width !== image.width || height !== image.height || !validRegion(roi, width, height)) {
        return regionError(path);
      }
      frames.push(cropButton(image, roi));
    }
  } catch (error) {
    return failure(sourceLabel, "FRAMES", error.message);
  }
  return measureRefresh(frames, law, { ...options, sourceLabel });
}

// A source digest supplies only geometry and tap count for the archived movies.
// Always decode and classify the supplied pixels, including known recordings.
function recordedRegion(path, bytes) {
  // Only read a movie into memory if it could be one of the small reference files.
  const candidates = Object.values(recordings).filter(r =>
    r.before.bytes === bytes || r.after.bytes === bytes);
  if (!candidates.length) return;
  const hash = createHash("sha256").update(readFileSync(path)).digest("hex");
  const match = candidates.find(r => r.before.sha256 === hash || r.after.sha256 === hash);
  return match && [match.x, match.y, CELL, CELL];
}

export function evaluateRefreshVideoPixels(videoPath, law, options = {}) {
  const path = resolve(videoPath);
  const file = statSync(path, { throwIfNoEntry: false });
  if (!file?.isFile()) return failure(path, "VIDEO-MISSING", "Missing refresh recording");
  const { fps = 30 } = options;
  const recorded = recordedRegion(path, file.size);
  const roi = options.roi ?? recorded;
  if (!roi) return regionError(path);
  const probe = spawnSync("ffprobe", [
    "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height",
    "-of", "csv=p=0", path,
  ], { encoding: "utf8" });
  if (probe.status !== 0) return failure(path, "FFMPEG-FAILED", "Could not read video dimensions with ffprobe");
  const [width, height] = probe.stdout.trim().split(",").map(Number);
  if (!validRegion(roi, width, height)) return regionError(path);
  const [x, y, w, h] = roi;
  const decoded = spawnSync("ffmpeg", [
    "-v", "error", "-xerror", "-nostdin", "-noautorotate", "-i", path, "-map", "0:v:0",
    "-vf", `fps=${fps},crop=${w}:${h}:${x}:${y}:exact=1,format=gray`, "-f", "rawvideo", "pipe:1",
  ], { maxBuffer: 64 * 1024 * 1024 });
  const pixels = decoded.stdout;
  const area = w * h;
  if (decoded.status !== 0 || pixels.length % area !== 0 || pixels.length < 2 * area) {
    return failure(path, "FFMPEG-FAILED", decoded.error?.message || "Could not decode complete refresh frames");
  }
  const frames = [];
  for (let offset = 0; offset < pixels.length; offset += area) {
    frames.push(pixels.subarray(offset, offset + area));
  }
  return measureRefresh(frames, law, {
    roi, fps, sourceLabel: path, expectedTaps: options.expectedTaps ?? (recorded ? 3 : undefined),
  });
}

export function evaluateRefreshRecordings(expoRoot, law) {
  const cases = [];
  const violations = [];
  for (const scene of ["ios-unavailable", "ios-ready", "android-ready"]) {
    for (const revision of ["before", "after"]) {
      const id = `${scene}-${revision}`;
      const source = recordings[scene]?.[revision];
      try {
        const image = decodePng(join(expoRoot, "designspec/refresh", `${id}.png`));
        if (image.width !== 3 * CELL || image.height !== CELL * source?.frames ||
            createHash("sha256").update(image.pixels).digest("hex") !== source.rgbaSha256) {
          throw new Error("Unexpected recording dimensions, frame count or pixels");
        }
        const frames = Array.from({ length: source.frames }, (_, i) =>
          cropButton(image, STRIP_ROI, i * CELL));
        const report = measureRefresh(frames, law, {
          roi: STRIP_ROI, sourceLabel: id, expectedTaps: 3,
        });
        const rules = report.violations.map(v => v.ruleId);
        const expected = revision === "before" ? "three-short-flashes" : "three-turns";
        cases.push({ id, expected, frameCount: frames.length, episodes: report.episodes, rules });
        // A negative control must fail specifically for all three short flashes.
        // A different error or a single merged episode must fail the suite.
        if (revision === "before") {
          if (rules.length !== 3 || rules.some(rule => rule !== "SPEC-MOB-PIX-REFRESH-NO-FLICKER")) {
            throw new Error(`Expected three short refresh events, got ${rules.join(", ") || "none"}`);
          }
        } else {
          violations.push(...report.violations);
        }
      } catch (error) {
        violations.push({ ruleId: "SPEC-MOB-PIX-REFRESH-FIXTURE", location: id, message: error.message });
      }
    }
  }
  return { fps: 30, roi: STRIP_ROI, cases, violations };
}
