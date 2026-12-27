import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { measureDeviceSheet } from "./sheet_motion.mjs";
import { encodePng, evaluateStabilityGroup } from "./stability.mjs";

const DEFAULT_LAW = {
  enabled: true,
  max_region_shift_px: 1,
  max_anchor_edge_shift_px: 1,
  max_single_row_height_delta_px: 1,
  surface_rgb_threshold: 12,
};

const sheetLaw = { openings: 5, max_reverse_px: 2 };

function sheetFrame(handle, dimmed = true, dark = false) {
  const background = dark ? 24 : 246;
  const frame = Buffer.alloc(48 * 600, dimmed ? Math.round(background * 0.68) : background);
  if (handle !== null) {
    frame.fill(dark ? 30 : 242, (handle - 10) * 48);
    for (let row = handle; row < handle + 3; row++) {
      frame.fill(dark ? 162 : 120, row * 48 + 13, row * 48 + 35);
    }
  }
  return frame;
}

function sheetRun(entrance, dark = false, count = 5) {
  const rest = sheetFrame(null, false, dark);
  const open = sheetFrame(86, true, dark);
  const frames = [sheetFrame(279), rest, rest, rest];
  for (let attempt = 0; attempt < count; attempt++) {
    if (attempt === 2) frames.push(...entrance);
    frames.push(open, open, sheetFrame(265, true, dark), rest, rest, rest);
  }
  return measureDeviceSheet(frames, sheetLaw);
}

test("device sheet accepts direct presentation and monotonic light and dark entries", () => {
  for (const dark of [true, false]) {
    const frames = [535, 475, 264, 153, 154, 88].map(position => sheetFrame(position, true, dark));
    const result = sheetRun(frames, dark);
    assert.equal(result.openings.length, 5);
    assert.deepEqual(result.violations, []);
  }
});

test("device sheet rejects a single exposed frame before the scrim, a drop or a disappearance", () => {
  for (const frames of [
    [sheetFrame(149, false), sheetFrame(125, false)],
    [sheetFrame(149), sheetFrame(537), sheetFrame(449)],
    [sheetFrame(86), sheetFrame(537), sheetFrame(449)],
    [sheetFrame(220), sheetFrame(null), sheetFrame(155)],
  ]) {
    const result = sheetRun(frames);
    assert.deepEqual(result.violations.map(item => item.ruleId), ["SPEC-MOB-PIX-SHEET-FLASH"]);
    assert.equal(result.violations[0].location, "opening 3");
  }
});

test("device sheet rejects missing and extra openings", () => {
  for (const count of [0, 4, 6]) {
    assert.equal(sheetRun([], false, count).violations[0].ruleId, "SPEC-MOB-PIX-SHEET-COUNT");
  }
});

function fillRect(rgba, width, height, x0, y0, x1, y1, color) {
  const cx0 = Math.max(0, Math.floor(x0));
  const cy0 = Math.max(0, Math.floor(y0));
  const cx1 = Math.min(width - 1, Math.floor(x1));
  const cy1 = Math.min(height - 1, Math.floor(y1));
  for (let y = cy0; y <= cy1; y += 1) {
    for (let x = cx0; x <= cx1; x += 1) {
      const idx = (y * width + x) * 4;
      rgba[idx] = color[0];
      rgba[idx + 1] = color[1];
      rgba[idx + 2] = color[2];
      rgba[idx + 3] = 255;
    }
  }
}

/**
 * Renders a synthetic 300x600 mobile sheet frame for deterministic red/green gate tests.
 */
function renderSyntheticSheet({
  sheetOffsetY = 0,
  pillTopY = 276,
  pillHeight = 20,
  cardTopY = 304,
  cardHeight = 56,
  headingTopY = 280,
} = {}) {
  const w = 300;
  const h = 600;
  const rgba = new Uint8Array(w * h * 4);
  // Sheet backdrop
  fillRect(rgba, w, h, 0, 0, w - 1, h - 1, [242, 242, 247]);
  // Top static card (white with 3 rows + dark text bars)
  const topY = 90 + sheetOffsetY;
  fillRect(rgba, w, h, 16, topY, 284, topY + 150, [255, 255, 255]);
  fillRect(rgba, w, h, 40, topY + 22, 160, topY + 30, [40, 40, 46]);
  fillRect(rgba, w, h, 40, topY + 72, 175, topY + 80, [40, 40, 46]);
  fillRect(rgba, w, h, 40, topY + 122, 150, topY + 130, [40, 40, 46]);

  // Dynamic section header: left heading text + right capsule
  const hY = headingTopY + sheetOffsetY;
  fillRect(rgba, w, h, 24, hY, 108, hY + 10, [110, 110, 120]);
  const pY = pillTopY + sheetOffsetY;
  fillRect(rgba, w, h, 215, pY, 280, pY + pillHeight - 1, [224, 224, 232]);

  // Dynamic nearby card below header
  const cY = cardTopY + sheetOffsetY;
  fillRect(rgba, w, h, 16, cY, 284, cY + cardHeight - 1, [255, 255, 255]);
  fillRect(rgba, w, h, 42, cY + 18, 170, cY + 26, [30, 30, 35]);

  return encodePng(w, h, rgba);
}

const GROUP = {
  id: "synthetic:add-device",
  platform: "ios",
  baseline: "scanning.png",
  states: ["scanning.png", "denied.png"],
  single_row_states: ["scanning.png", "denied.png"],
  frozen_band: [0.14, 0.42],
  header_band: [0.44, 0.51],
  header_left_x: [0.06, 0.38],
  header_right_x: [0.68, 0.95],
  card_band: [0.47, 0.85],
  backdrop_sample: [0.03, 0.90],
};

function runPair(baseBuf, targetBuf) {
  const dir = mkdtempSync(join(tmpdir(), "unic-mob-stab-test-"));
  try {
    const p1 = join(dir, "scanning.png");
    const p2 = join(dir, "denied.png");
    writeFileSync(p1, baseBuf);
    writeFileSync(p2, targetBuf);
    return evaluateStabilityGroup(
      GROUP,
      new Map([
        ["scanning.png", p1],
        ["denied.png", p2],
      ]),
      DEFAULT_LAW,
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("GREEN: identical anchor layout across states passes with zero violations", () => {
  const res = runPair(renderSyntheticSheet(), renderSyntheticSheet());
  assert.equal(res.violations.length, 0);
});

test("RED counterexample 1: wrap-content / reorder vertical shift (+45px) is caught", () => {
  const res = runPair(renderSyntheticSheet({ sheetOffsetY: 0 }), renderSyntheticSheet({ sheetOffsetY: 45 }));
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-STAB-FROZEN-SHIFT" && v.message.includes("+45px")),
    `Expected SPEC-MOB-STAB-FROZEN-SHIFT (+45px), got: ${JSON.stringify(res.violations)}`,
  );
});

test("RED counterexample 2: Android wrap-content upward jump (-80px) is caught", () => {
  const res = runPair(renderSyntheticSheet({ sheetOffsetY: 0 }), renderSyntheticSheet({ sheetOffsetY: -80 }));
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-STAB-FROZEN-SHIFT" && v.message.includes("-80px")),
    `Expected SPEC-MOB-STAB-FROZEN-SHIFT (-80px), got: ${JSON.stringify(res.violations)}`,
  );
});

test("RED counterexample 3: 8px header capsule height mismatch shifting card top edge is caught", () => {
  const res = runPair(
    renderSyntheticSheet({ pillTopY: 276, pillHeight: 20, cardTopY: 304 }),
    renderSyntheticSheet({ pillTopY: 276, pillHeight: 12, cardTopY: 296 }),
  );
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-STAB-HEADER-SHIFT" && v.message.includes("pillHeight")),
    `Expected SPEC-MOB-STAB-HEADER-SHIFT (pillHeight), got: ${JSON.stringify(res.violations)}`,
  );
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-STAB-CARD-TOP-SHIFT" && v.message.includes("8px")),
    `Expected SPEC-MOB-STAB-CARD-TOP-SHIFT (8px), got: ${JSON.stringify(res.violations)}`,
  );
});

test("RED counterexample 4: single-row empty/error card height expansion (+64px) is caught", () => {
  const res = runPair(
    renderSyntheticSheet({ cardHeight: 56 }),
    renderSyntheticSheet({ cardHeight: 120 }),
  );
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-STAB-ROW-HEIGHT" && v.message.includes("64px")),
    `Expected SPEC-MOB-STAB-ROW-HEIGHT (64px), got: ${JSON.stringify(res.violations)}`,
  );
});

test("RED counterexample 5: bottom-anchored footer shift (+18px) and 2-column card shift are caught", () => {
  const renderTwoColSheet = ({ footerOffsetY = 0, cardOffsetY = 0 } = {}) => {
    const w = 300;
    const h = 600;
    const rgba = new Uint8Array(w * h * 4);
    fillRect(rgba, w, h, 0, 0, w - 1, h - 1, [242, 242, 247]);
    // Static preview card
    fillRect(rgba, w, h, 16, 180, 284, 224, [230, 232, 240]);
    fillRect(rgba, w, h, 36, 196, 180, 206, [30, 30, 36]);
    // Two-column tile row (center x=150 stays backdrop!)
    const cY = 250 + cardOffsetY;
    fillRect(rgba, w, h, 16, cY, 142, cY + 90, [255, 255, 255]);
    fillRect(rgba, w, h, 158, cY, 284, cY + 90, [255, 255, 255]);
    // Footer close button
    const fY = 530 + footerOffsetY;
    fillRect(rgba, w, h, 100, fY, 200, fY + 28, [64, 96, 168]);
    return encodePng(w, h, rgba);
  };

  const group = {
    id: "synthetic:two-col-footer",
    platform: "android",
    baseline: "a.png",
    states: ["a.png", "b.png"],
    frozen_band: [0.29, 0.39],
    card_band: [0.40, 0.72],
    card_probe_x: [0.16, 0.25, 0.34],
    footer_band: [0.85, 0.96],
    backdrop_sample: [0.50, 0.50],
  };

  const dir = mkdtempSync(join(tmpdir(), "unic-mob-stab-test-"));
  try {
    const p1 = join(dir, "a.png");
    const p2 = join(dir, "b.png");
    writeFileSync(p1, renderTwoColSheet());
    writeFileSync(p2, renderTwoColSheet({ footerOffsetY: 18, cardOffsetY: 12 }));
    const res = evaluateStabilityGroup(
      group,
      new Map([
        ["a.png", p1],
        ["b.png", p2],
      ]),
      DEFAULT_LAW,
    );
    assert.ok(
      res.violations.some((v) => v.ruleId === "SPEC-MOB-STAB-FOOTER-SHIFT" && v.message.includes("+18px")),
      `Expected SPEC-MOB-STAB-FOOTER-SHIFT (+18px), got: ${JSON.stringify(res.violations)}`,
    );
    assert.ok(
      res.violations.some((v) => v.ruleId === "SPEC-MOB-STAB-CARD-TOP-SHIFT" && v.message.includes("12px")),
      `Expected SPEC-MOB-STAB-CARD-TOP-SHIFT (12px), got: ${JSON.stringify(res.violations)}`,
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
