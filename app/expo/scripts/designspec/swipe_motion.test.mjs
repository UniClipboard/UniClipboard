import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { encodePng } from "./stability.mjs";
import { evaluateSwipeSequencePixels } from "./swipe_motion.mjs";

const DEFAULT_LAW = {
  enabled: true,
  forbid_translucent_pressed_swap: true,
  max_bleed_through_ratio: 0.0,
  require_proportional_actions: true,
  min_mid_swipe_secondary_ratio: 0.25,
  require_spring_snap: true,
  max_snap_stall_frames: 2,
  max_post_stall_jump_px: 60,
  require_stationary_separator: true,
  max_separator_left_drift_px: 2,
};

const BG = [242, 242, 247];
const WHITE = [255, 255, 255];
const PRESSED = [223, 222, 229];
const SEP = [220, 220, 224];
const MORE = [142, 142, 147];
const DEL = [255, 59, 48];
const COPY = [21, 23, 28];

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
 * Renders a synthetic 400x700 iOS grouped UITableView list frame (3 rows inside [16..383])
 * with flush inset-grouped actions on row 2 (y=280..359) for deterministic Red/Green tests.
 */
function renderRowFrame({
  dir = null,
  revealed = 0,
  proportional = true,
  pressedBleed = false,
  separatorDrifted = false,
} = {}) {
  const w = 400;
  const h = 700;
  const rgba = new Uint8Array(w * h * 4);
  fillRect(rgba, w, h, 0, 0, w - 1, h - 1, BG);

  const cardL = 16;
  const cardR = 383;
  const r1Top = 200;
  const r2Top = 280;
  const r2Bot = 359;
  const r3Bot = 440;

  // Row 1 and Row 3 stationary white cards
  fillRect(rgba, w, h, cardL, r1Top, cardR, r2Top - 1, WHITE);
  fillRect(rgba, w, h, cardL, r2Bot + 1, cardR, r3Bot, WHITE);

  // Foreground row 2 surface
  const fgColor = pressedBleed ? PRESSED : WHITE;
  if (!dir || revealed <= 0) {
    fillRect(rgba, w, h, cardL, r2Top, cardR, r2Bot, WHITE);
  } else if (dir === "left") {
    const fgRight = Math.max(cardL, cardR - revealed);
    fillRect(rgba, w, h, cardL, r2Top, fgRight, r2Bot, fgColor);
    if (proportional) {
      const half = Math.floor(revealed / 2);
      const delX0 = Math.max(cardL, cardR - half + 1);
      const moreX0 = Math.max(cardL, delX0 - half);
      fillRect(rgba, w, h, moreX0, r2Top, delX0 - 1, r2Bot, MORE);
      fillRect(rgba, w, h, delX0, r2Top, cardR, r2Bot, DEL);
    } else {
      // Curtain wipe: Delete sits statically on the right (74px); More hidden until revealed > 74px
      const delW = Math.min(74, revealed);
      fillRect(rgba, w, h, cardR - delW + 1, r2Top, cardR, r2Bot, DEL);
      if (revealed > 74) {
        const moreW = Math.min(74, revealed - 74);
        fillRect(rgba, w, h, cardR - 74 - moreW + 1, r2Top, cardR - 74, r2Bot, MORE);
      }
    }
  } else if (dir === "right") {
    const fgLeft = Math.min(cardR, cardL + revealed);
    fillRect(rgba, w, h, fgLeft, r2Top, cardR, r2Bot, fgColor);
    fillRect(rgba, w, h, cardL, r2Top, cardL + revealed - 1, r2Bot, COPY);
  }

  // Indented separator at y = r2Top (x = cardL + 68..cardR at rest; fades when swiped unless drifted)
  if (!dir || revealed <= 0) {
    fillRect(rgba, w, h, cardL + 68, r2Top, cardR, r2Top, SEP);
  } else if (separatorDrifted) {
    fillRect(rgba, w, h, cardL, r2Top, Math.max(cardL, cardR - revealed), r2Top, SEP);
  }

  return encodePng(w, h, rgba);
}

function runSequence(buffers) {
  const dir = mkdtempSync(join(tmpdir(), "unic-swipe-test-"));
  try {
    const paths = buffers.map((buf, idx) => {
      const p = join(dir, `frame_${String(idx).padStart(4, "0")}.png`);
      writeFileSync(p, buf);
      return p;
    });
    return evaluateSwipeSequencePixels(paths, DEFAULT_LAW, "synthetic");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("GREEN: opaque proportional flush UITableView swipe with smooth spring passes", () => {
  const res = runSequence([
    renderRowFrame(),
    renderRowFrame({ dir: "left", revealed: 74 }),
    renderRowFrame({ dir: "left", revealed: 112 }),
    renderRowFrame({ dir: "left", revealed: 148 }),
    renderRowFrame({ dir: "left", revealed: 102 }),
    renderRowFrame({ dir: "left", revealed: 54 }),
    renderRowFrame({ dir: "left", revealed: 18 }),
    renderRowFrame(),
    renderRowFrame({ dir: "right", revealed: 88 }),
    renderRowFrame({ dir: "right", revealed: 58 }),
    renderRowFrame({ dir: "right", revealed: 26 }),
    renderRowFrame(),
  ]);
  assert.equal(res.violations.length, 0, JSON.stringify(res.violations));
});

test("RED 1: translucent pressed bleed-through is caught", () => {
  const res = runSequence([
    renderRowFrame(),
    renderRowFrame({ dir: "left", revealed: 148, pressedBleed: true }),
    renderRowFrame({ dir: "left", revealed: 148 }),
  ]);
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-PIX-SWIPE-NO-BLEED"),
    JSON.stringify(res.violations),
  );
});

test("RED 2: curtain-wipe reveal (Delete visible while More is 0px mid-swipe) is caught", () => {
  const res = runSequence([
    renderRowFrame(),
    renderRowFrame({ dir: "left", revealed: 70, proportional: false }),
    renderRowFrame({ dir: "left", revealed: 148, proportional: false }),
  ]);
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-PIX-SWIPE-PROPORTIONAL-REVEAL"),
    JSON.stringify(res.violations),
  );
});

test("RED 3: multi-frame copy snap stall followed by single-frame teleport is caught", () => {
  const res = runSequence([
    renderRowFrame(),
    renderRowFrame({ dir: "right", revealed: 120 }),
    renderRowFrame({ dir: "right", revealed: 90 }),
    renderRowFrame({ dir: "right", revealed: 90 }),
    renderRowFrame({ dir: "right", revealed: 90 }),
    renderRowFrame({ dir: "right", revealed: 90 }),
    renderRowFrame({ dir: "right", revealed: 8 }),
    renderRowFrame(),
  ]);
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-PIX-SWIPE-SMOOTH-SNAP"),
    JSON.stringify(res.violations),
  );
});

test("RED 4: indented separator drifting into leading card margin during left swipe is caught", () => {
  const res = runSequence([
    renderRowFrame(),
    renderRowFrame({ dir: "left", revealed: 148, separatorDrifted: true }),
  ]);
  assert.ok(
    res.violations.some((v) => v.ruleId === "SPEC-MOB-PIX-SWIPE-STATIONARY-SEPARATOR"),
    JSON.stringify(res.violations),
  );
});
