import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import {
  evaluateRefreshFeedbackCodeLaws,
  evaluateRefreshSequencePixels,
} from "./refresh_feedback.mjs";
import { encodePng } from "./stability.mjs";

const DEFAULT_LAW = {
  enabled: true,
  min_feedback_duration_ms: 400,
  max_feedback_duration_ms: 1000,
  min_video_episode_ms: 400,
  target_files: ["src/screens/pairing/useNearby.ts"],
};

const BG = [242, 242, 247];
const CARD = [255, 255, 255];
const CIRCLE = [232, 232, 237];
const ICON = [120, 120, 128];
const SPINNER = [72, 72, 78];
const NEW_ACCENT = [0, 122, 255];
const BUTTON = [270, 320, 31, 31];

function fillRect(rgba, w, h, x0, y0, x1, y1, color) {
  const cx0 = Math.max(0, Math.floor(x0));
  const cy0 = Math.max(0, Math.floor(y0));
  const cx1 = Math.min(w - 1, Math.floor(x1));
  const cy1 = Math.min(h - 1, Math.floor(y1));
  for (let y = cy0; y <= cy1; y += 1) {
    for (let x = cx0; x <= cx1; x += 1) {
      const idx = (y * w + x) * 4;
      rgba[idx] = color[0];
      rgba[idx + 1] = color[1];
      rgba[idx + 2] = color[2];
      rgba[idx + 3] = 255;
    }
  }
}

/**
 * Renders a synthetic 360x640 Add Device frame with an in-place circular refresh
 * button at (270..300, 320..350). The scan indicator has its own animation.
 */
function renderRefreshFrame({ spinningPhase = null, recovered = false, scan, pressed = false } = {}) {
  const w = 360;
  const h = 640;
  const rgba = new Uint8Array(w * h * 4);
  fillRect(rgba, w, h, 0, 0, w - 1, h - 1, BG);
  fillRect(rgba, w, h, 16, 300, 344, 370, CARD);
  if (scan !== undefined) {
    const x = 44 + (scan % 5) * 8;
    fillRect(rgba, w, h, x, 322, x + 7, 338, NEW_ACCENT);
  }

  if (recovered) {
    // Recovered LAN peer row badge
    fillRect(rgba, w, h, 28, 320, 56, 348, NEW_ACCENT);
    fillRect(rgba, w, h, 270, 320, 324, 348, NEW_ACCENT);
    return encodePng(w, h, rgba);
  }

  // Circular refresh button background
  fillRect(rgba, w, h, 270, 320, 300, 350, CIRCLE);
  if (spinningPhase === null) {
    fillRect(rgba, w, h, 283, 324, 287, 336, pressed ? SPINNER : ICON);
  } else {
    // Rotating spinner spoke position
    const phase = spinningPhase % 4;
    if (phase === 0) fillRect(rgba, w, h, 283, 324, 287, 336, SPINNER);
    if (phase === 1) fillRect(rgba, w, h, 286, 333, 296, 337, SPINNER);
    if (phase === 2) fillRect(rgba, w, h, 283, 335, 287, 346, SPINNER);
    if (phase === 3) fillRect(rgba, w, h, 274, 333, 284, 337, SPINNER);
  }
  return encodePng(w, h, rgba);
}

function runSequence(buffers, fps = 30, options = {}) {
  const dir = mkdtempSync(join(tmpdir(), "unic-refresh-test-"));
  try {
    const paths = buffers.map((buf, idx) => {
      const p = join(dir, `frame_${String(idx).padStart(4, "0")}.png`);
      writeFileSync(p, buf);
      return p;
    });
    return evaluateRefreshSequencePixels(paths, DEFAULT_LAW, {
      fps, sourceLabel: "synthetic", roi: BUTTON, ...options,
    });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("RED 1: 67ms rapid spinner flash on unavailable retry is caught", () => {
  const frames = [
    ...Array.from({ length: 10 }, () => renderRefreshFrame()),
    renderRefreshFrame({ spinningPhase: 0 }),
    renderRefreshFrame({ spinningPhase: 1 }),
    ...Array.from({ length: 10 }, () => renderRefreshFrame()),
  ];
  const res = runSequence(frames, 30);
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-PIX-REFRESH-NO-FLICKER"),
    JSON.stringify(res),
  );
  assert.equal(res.episodes.length, 1);
  assert.ok(res.episodes[0].durationMs < 100);
});

test("RED 2: 200ms sub-threshold spinner flash before recovering is caught", () => {
  const frames = [
    ...Array.from({ length: 6 }, () => renderRefreshFrame()),
    ...Array.from({ length: 6 }, (_, idx) => renderRefreshFrame({ spinningPhase: idx })),
    ...Array.from({ length: 12 }, () => renderRefreshFrame({ recovered: true })),
  ];
  const res = runSequence(frames, 30);
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-PIX-REFRESH-NO-FLICKER"),
    JSON.stringify(res),
  );
});

test("GREEN 1: 600ms calm spinner episode returning to unavailable passes", () => {
  const frames = [
    ...Array.from({ length: 8 }, () => renderRefreshFrame()),
    ...Array.from({ length: 18 }, (_, idx) => renderRefreshFrame({ spinningPhase: idx })),
    ...Array.from({ length: 8 }, () => renderRefreshFrame()),
  ];
  const res = runSequence(frames, 30);
  assert.equal(res.violations.length, 0, JSON.stringify(res.violations));
  assert.equal(res.episodes.length, 1);
  assert.ok(res.episodes[0].durationMs >= 550);
});

test("GREEN 2: 600ms calm spinner episode settling into recovered state passes", () => {
  const frames = [
    ...Array.from({ length: 6 }, () => renderRefreshFrame()),
    ...Array.from({ length: 18 }, (_, idx) => renderRefreshFrame({ spinningPhase: idx })),
    ...Array.from({ length: 12 }, () => renderRefreshFrame({ recovered: true })),
  ];
  const res = runSequence(frames, 30);
  assert.equal(res.violations.length, 0, JSON.stringify(res.violations));
  assert.equal(res.episodes.length, 1);
  assert.equal(res.episodes[0].kind, "settled-new-state");
  assert.equal(res.episodes[0].durationMs, 600);
});

test("GREEN 3: static one-frame baseline drift before a 600ms refresh does not false-positive", () => {
  const frames = [
    ...Array.from({ length: 6 }, () => renderRefreshFrame({ recovered: true })),
    ...Array.from({ length: 12 }, () => renderRefreshFrame()),
    ...Array.from({ length: 18 }, (_, idx) => renderRefreshFrame({ spinningPhase: idx })),
    ...Array.from({ length: 8 }, () => renderRefreshFrame()),
  ];
  const res = runSequence(frames, 30);
  assert.equal(res.violations.length, 0, JSON.stringify(res.violations));
  assert.equal(res.episodes.length, 1);
  assert.equal(res.episodes[0].durationMs, 600);
});

test("RED 3: static recording with zero refresh tap is rejected", () => {
  const frames = Array.from({ length: 12 }, () => renderRefreshFrame());
  const res = runSequence(frames, 30);
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-PIX-REFRESH-NO-EPISODE"),
    JSON.stringify(res),
  );
});

test("a continuous scan cannot stand in for a refresh or hide a flash", () => {
  const scan = (animation) => Array.from({ length: 42 }, (_, i) =>
    renderRefreshFrame({ scan: i, spinningPhase: animation(i) }));
  const idle = runSequence(scan(() => null));
  assert.equal(idle.episodes.length, 0);
  assert.equal(idle.violations[0].ruleId, "SPEC-MOB-PIX-REFRESH-NO-EPISODE");
  const flash = runSequence(scan(i => i === 9 ? 1 : null));
  assert.deepEqual(flash.episodes.map(e => e.durationMs), [33]);
  assert.equal(flash.violations[0].ruleId, "SPEC-MOB-PIX-REFRESH-NO-FLICKER");
});

test("three taps stay independent across scan changes and a brief press before rotation", () => {
  const frames = Array.from({ length: 114 }, (_, i) => {
    const offset = (i % 38) - 12;
    return renderRefreshFrame({
      scan: i, pressed: offset >= -9 && offset < -6,
      spinningPhase: offset >= 0 && offset < 18 ? offset : null,
    });
  });
  const report = runSequence(frames, 30, { expectedTaps: 3 });
  assert.deepEqual(report.violations, []);
  assert.deepEqual(report.episodes.map(e => e.durationMs), [600, 600, 600]);
  assert.ok(report.episodes.every(e => e.poses >= 2));
  const missing = runSequence(frames.slice(0, 76), 30, { expectedTaps: 3 });
  assert.ok(missing.violations.some(v => v.ruleId === "SPEC-MOB-PIX-REFRESH-TAP-COUNT"));
});

test("a long pulsing highlight or a held glyph is not a turn", () => {
  for (const phase of [i => i % 2 ? 0 : null, () => 1]) {
    const frames = Array.from({ length: 36 }, (_, i) => {
      const active = i >= 5 && i < 23;
      return renderRefreshFrame({ spinningPhase: active ? phase(i) : null });
    });
    assert.ok(runSequence(frames).violations.length > 0);
  }
});

test("the duration floor includes 400ms but requires the end of the turn", () => {
  const rest = Array(6).fill(renderRefreshFrame());
  const moving = Array.from({ length: 12 }, (_, i) => renderRefreshFrame({ spinningPhase: i }));
  assert.deepEqual(runSequence([...rest, ...moving, ...rest]).violations, []);
  assert.equal(runSequence([...rest, ...moving.slice(1), ...rest]).violations[0].ruleId,
    "SPEC-MOB-PIX-REFRESH-NO-FLICKER");
  assert.ok(runSequence([...rest, ...moving]).violations.length > 0);
});

test("missing, invalid and full-screen crops fail closed", () => {
  const frames = [renderRefreshFrame(), renderRefreshFrame({ spinningPhase: 1 })];
  for (const roi of [undefined, [-1, 0, 30, 30], [359, 630, 20, 20], [0, 0, 360, 640]]) {
    const report = runSequence(frames, 30, { roi });
    assert.equal(report.violations[0].ruleId, "SPEC-MOB-PIX-REFRESH-REGION");
  }
});

test("the default DesignSpec command replays both revisions of all three recorded scenes", () => {
  const run = spawnSync(process.execPath, ["scripts/designspec/run.mjs", "--json"], {
    cwd: new URL("../../", import.meta.url), encoding: "utf8",
  });
  assert.equal(run.status, 0, run.stderr || run.stdout);
  const { refreshReport } = JSON.parse(run.stdout);
  assert.equal(refreshReport.cases.length, 6);
  for (const name of ["ios-unavailable", "ios-ready", "android-ready"]) {
    for (const revision of ["before", "after"]) {
      const result = refreshReport.cases.find(c => c.id === `${name}-${revision}`);
      assert.equal(result.episodes.length, 3);
      assert.ok(result.episodes.every(e => revision === "before"
        ? e.durationMs < 400
        : e.durationMs >= 400 && e.poses >= 2));
    }
  }
});

test("AST gate catches controller that clears refreshing immediately without minimum hold", () => {
  const dir = mkdtempSync(join(tmpdir(), "unic-refresh-ast-"));
  try {
    const file = join(dir, "useNearby.ts");
    writeFileSync(
      file,
      `export function useNearby() {
        const setRefreshing = (v: boolean) => v;
        setRefreshing(true);
        setRefreshing(false);
      }`,
    );
    const violations = evaluateRefreshFeedbackCodeLaws(dir, {
      ...DEFAULT_LAW,
      target_files: ["useNearby.ts"],
    });
    assert.ok(
      violations.some((v) => v.ruleId === "SPEC-MOB-REFRESH-MIN-DURATION"),
      JSON.stringify(violations),
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
