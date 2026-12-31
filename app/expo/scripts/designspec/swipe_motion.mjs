import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { decodePng } from "./pixel.mjs";

// Check the native row and its call site. The frame analysis below is independent
// of SwiftUI and also applies to recordings from the earlier iOS client.
export function evaluateIosSwipeMotionCodeLaws(root, law) {
  const row = readFileSync(resolve(root, law.row_file), "utf8");
  const logic = readFileSync(resolve(root, law.logic_file), "utf8");
  const violations = [];
  const check = (ok, rule, message) => {
    if (!ok) violations.push({ruleId: "SPEC-MOB-SWIPE-" + rule, location: law.logic_file, message});
  };
  check(row.includes("SwipeRow(id: clip.id") && !row.includes(".swipeActions("),
    "FILE-MISSING", "History must use the native gesture owner");
  if (law.forbid_translucent_pressed_swap) {
    check(/\.background\(Color\.card\)[\s\S]*?\.offset\(x: offset\)/.test(logic) &&
      !/\.opacity\(|systemFill/.test(logic), "OPAQUE-SURFACE", "Keep the moving surface opaque");
  }
  if (law.require_proportional_actions) {
    check(["reveal / 2", "width * 0.55", "resisted(", "width * 0.72", "target < -148",
      "stiffness: 360, damping: 22"].every(token => logic.includes(token)),
      "PROPORTIONAL-REVEAL", "Missing proportional reveal, resistance or full-swipe takeover");
  }
  if (law.require_spring_snap) {
    check(["stiffness: 320, damping: 28", "origin = dx - offset", "abs(dx) >= 12",
      "abs(drag.translation.height) > 10", "settle(0, then: copy)", "completionCriteria: .removed",
      ".onChange(of: touching)", ".onDisappear", "stamp == generation"].every(token => logic.includes(token)),
      "SPRING-SNAP", "Keep dead zone, spring return, deferred copy and cancellation handling");
  }
  if (law.require_stationary_separator) {
    check(logic.indexOf(".offset(x: offset)") < logic.indexOf("Color(uiColor: .separator).frame(height: 0.5).padding(.leading"),
      "STATIONARY-SEPARATOR", "Render an inset divider outside the moving surface");
  }
  return violations;
}

// 2. Rendered Pixel & Frame-Sequence Evaluator (PNG directory or MP4 video)
// ---------------------------------------------------------------------------

function rgbAt(img, x, y) {
  const cx = Math.max(0, Math.min(img.width - 1, Math.round(x)));
  const cy = Math.max(0, Math.min(img.height - 1, Math.round(y)));
  const idx = (cy * img.width + cx) * 4;
  return [img.pixels[idx], img.pixels[idx + 1], img.pixels[idx + 2]];
}

function l1Diff(a, b) {
  return Math.abs(a[0] - b[0]) + Math.abs(a[1] - b[1]) + Math.abs(a[2] - b[2]);
}

function isRedDelete([r, g, b]) {
  return r >= 195 && g <= 95 && b <= 95 && r - g >= 115;
}

function isMoreGrey([r, g, b]) {
  // Neutral mid-grey capsule fill (#8E8E93 light / #636366 dark) distinct from white card
  // (#FFFFFF), light pressed fill (~223), and light backdrop (~242).
  return (
    r >= 85 &&
    r <= 165 &&
    g >= 85 &&
    g <= 165 &&
    b >= 88 &&
    b <= 172 &&
    Math.abs(r - g) <= 10 &&
    Math.abs(b - g) <= 14
  );
}

function isCopyActionFill([r, g, b], isDarkTheme) {
  if (isDarkTheme) {
    // Dark mode accent fill (#F4F2EE) distinct from #1C1C1E card surface
    return r >= 225 && g >= 220 && b >= 215 && Math.abs(r - b) <= 18;
  }
  return r <= 48 && g <= 48 && b <= 58;
}

function isPressedTint([r, g, b], cardSurface) {
  // Light mode pressed tint (~223,222,229 on 255,255,255) or dark mode elevated fill
  const delta = l1Diff([r, g, b], cardSurface);
  if (delta < 25 || delta > 140) return false;
  return Math.abs(r - g) <= 10 && Math.abs(b - g) <= 14 && !isMoreGrey([r, g, b]) && !isRedDelete([r, g, b]);
}

function sampleMedianRgb(img, points) {
  const rs = [];
  const gs = [];
  const bs = [];
  for (const [x, y] of points) {
    const [r, g, b] = rgbAt(img, x, y);
    rs.push(r);
    gs.push(g);
    bs.push(b);
  }
  const med = (arr) => {
    arr.sort((a, b) => a - b);
    return arr[Math.floor(arr.length / 2)] ?? 0;
  };
  return [med(rs), med(gs), med(bs)];
}

/**
 * Finds the grouped card horizontal bounds [cardLeft, cardRight], canvas backdrop color,
 * and unswiped card surface color from the rest frame.
 */
function detectCardGeometry(restImg) {
  const w = restImg.width;
  const h = restImg.height;
  // Sample canvas backdrop along the outer 1.5% margin in the middle list band.
  const marginX = Math.max(2, Math.floor(w * 0.01));
  const bgPoints = [];
  for (let y = Math.floor(h * 0.25); y < Math.floor(h * 0.78); y += Math.max(2, Math.floor(h / 120))) {
    bgPoints.push([marginX, y]);
    bgPoints.push([w - 1 - marginX, y]);
  }
  const backdrop = sampleMedianRgb(restImg, bgPoints);

  // Locate horizontal span of grouped white/dark cards in the middle list band.
  const leftVotes = [];
  const rightVotes = [];
  const surfacePoints = [];
  for (let y = Math.floor(h * 0.30); y < Math.floor(h * 0.75); y += Math.max(3, Math.floor(h / 80))) {
    let lx = -1;
    let rx = -1;
    for (let x = 2; x < Math.floor(w * 0.2); x += 1) {
      if (l1Diff(rgbAt(restImg, x, y), backdrop) > 18) {
        lx = x;
        break;
      }
    }
    for (let x = w - 3; x > Math.floor(w * 0.8); x -= 1) {
      if (l1Diff(rgbAt(restImg, x, y), backdrop) > 18) {
        rx = x;
        break;
      }
    }
    if (lx >= 0 && rx > lx + w * 0.75) {
      leftVotes.push(lx);
      rightVotes.push(rx);
      surfacePoints.push([Math.floor((lx + rx) * 0.5), y]);
    }
  }
  leftVotes.sort((a, b) => a - b);
  rightVotes.sort((a, b) => a - b);
  const cardLeft = leftVotes.length > 0 ? leftVotes[Math.floor(leftVotes.length * 0.35)] : Math.round(w * 0.04);
  const cardRight = rightVotes.length > 0 ? rightVotes[Math.floor(rightVotes.length * 0.65)] : Math.round(w * 0.96);
  const cardSurface = surfacePoints.length > 0 ? sampleMedianRgb(restImg, surfacePoints) : [255, 255, 255];
  const isDarkTheme = (backdrop[0] + backdrop[1] + backdrop[2]) / 3 < 64;

  return { cardLeft, cardRight, cardWidth: cardRight - cardLeft + 1, backdrop, cardSurface, isDarkTheme };
}

/**
 * Scans a single frame to detect any active swiping row (either left-swipe with trailing
 * red/grey actions or right-swipe with leading copy action), returning its exact vertical
 * span, action widths, bleed-through status, and separator state.
 */
function analyzeSwipeFrame(img, restImg, geom) {
  const { cardLeft, cardRight, cardWidth, backdrop, cardSurface, isDarkTheme } = geom;
  const h = img.height;
  // Ignore full-screen modal / context-menu overlays where outer canvas gutters are blurred/dimmed.
  const gutterX = Math.max(2, Math.floor(img.width * 0.01));
  let bgDrift = 0;
  for (const yr of [0.18, 0.35, 0.55, 0.75]) {
    if (l1Diff(rgbAt(img, gutterX, Math.round(h * yr)), backdrop) > 20) bgDrift += 1;
  }
  if (bgDrift >= 3) return null;

  const yStart = Math.floor(h * 0.16);
  const yEnd = Math.floor(h * 0.88);
  const rightProbeX = cardRight - Math.max(8, Math.round(cardWidth * 0.03));
  const leftProbeX = cardLeft + Math.max(8, Math.round(cardWidth * 0.03));

  // Find contiguous vertical runs with red delete action on right OR dark copy action on left.
  let activeDir = null;
  let activeTop = -1;
  let activeBottom = -1;

  const findBestRun = (probeX, predicate, fallbackOffset) => {
    let best = null;
    let runStart = -1;
    for (let y = yStart; y <= yEnd; y += 2) {
      const hit =
        predicate(rgbAt(img, probeX, y)) ||
        predicate(rgbAt(img, probeX + fallbackOffset, y));
      if (hit && runStart === -1) {
        runStart = y;
      } else if (!hit && runStart !== -1) {
        const len = y - runStart;
        if (len >= Math.max(24, Math.floor(h * 0.015))) {
          if (!best || len > best.len) best = { top: runStart, bottom: y - 1, len };
        }
        runStart = -1;
      }
    }
    if (runStart !== -1) {
      const len = yEnd - runStart;
      if (len >= Math.max(24, Math.floor(h * 0.015)) && (!best || len > best.len)) {
        best = { top: runStart, bottom: yEnd, len };
      }
    }
    return best;
  };

  const rightRun = findBestRun(rightProbeX, isRedDelete, -Math.round(cardWidth * 0.03));
  const leftRun = findBestRun(
    leftProbeX,
    (rgb) => isCopyActionFill(rgb, isDarkTheme),
    Math.round(cardWidth * 0.03),
  );

  if (rightRun && (!leftRun || rightRun.len >= leftRun.len)) {
    activeDir = "left";
    activeTop = rightRun.top;
    activeBottom = rightRun.bottom;
  } else if (leftRun) {
    activeDir = "right";
    activeTop = leftRun.top;
    activeBottom = leftRun.bottom;
  } else {
    return null;
  }

  // Refine row outer vertical span by comparing against restImg along the revealed side
  // (where the row tray transitions cleanly from rest cardSurface to backdrop/capsule).
  const midY = Math.round((activeTop + activeBottom) / 2);
  let rowTop = activeTop;
  let rowBottom = activeBottom;
  const maxExpand = Math.round((activeBottom - activeTop) * 0.35) + 24;
  const rowProbes =
    activeDir === "left"
      ? [cardRight - 10, cardRight - Math.round(cardWidth * 0.06), cardRight - Math.round(cardWidth * 0.12)]
      : [cardLeft + 10, cardLeft + Math.round(cardWidth * 0.06), cardLeft + Math.round(cardWidth * 0.12)];
  const isRowChangedY = (y) => {
    let changed = 0;
    for (const x of rowProbes) {
      if (l1Diff(rgbAt(img, x, y), rgbAt(restImg, x, y)) > 16) changed += 1;
    }
    return changed >= 2;
  };
  for (let y = activeTop; y >= Math.max(yStart, activeTop - maxExpand); y -= 1) {
    if (isRowChangedY(y)) rowTop = y;
    else if (activeTop - y > 12) break;
  }
  for (let y = activeBottom; y <= Math.min(yEnd, activeBottom + maxExpand); y += 1) {
    if (isRowChangedY(y)) rowBottom = y;
    else if (y - activeBottom > 12) break;
  }

  // Sample horizontal clean strip inside the upper part of the active pill (avoiding centered icon/label).
  const actionHeight = activeBottom - activeTop + 1;
  const scanY = Math.min(activeBottom - 2, activeTop + Math.max(4, Math.round(actionHeight * 0.14)));

  if (activeDir === "left") {
    let redStart = -1;
    let redEnd = -1;
    let greyStart = -1;
    let greyEnd = -1;
    for (let x = cardRight; x >= cardLeft; x -= 1) {
      const rgb = rgbAt(img, x, scanY);
      if (isRedDelete(rgb)) {
        if (redEnd === -1) redEnd = x;
        redStart = x;
      } else if (redStart !== -1 && isMoreGrey(rgb)) {
        if (greyEnd === -1) greyEnd = x;
        greyStart = x;
      } else if (greyStart !== -1 && x < greyStart - 12) {
        break;
      }
    }
    const redW = redStart >= 0 ? redEnd - redStart + 1 : 0;
    const greyW = greyStart >= 0 ? greyEnd - greyStart + 1 : 0;
    const revealedRightEdge = redEnd >= 0 ? redEnd : cardRight;
    const revealedLeftEdge = greyStart >= 0 ? greyStart : redStart >= 0 ? redStart : cardRight;
    const revealedSpan = Math.max(0, revealedRightEdge - revealedLeftEdge + 1);
    const interGap = greyEnd >= 0 && redStart >= 0 ? Math.max(0, redStart - greyEnd - 1) : 0;

    // Bleed-through check: sample foreground interior left of the action tray.
    // Translucent pressed grey tint while trailing actions are already exposed is a direct bleed defect.
    let pressedSamples = 0;
    let fgTotal = 0;
    const fgEnd = Math.max(cardLeft + 20, revealedLeftEdge - 16);
    for (let x = cardLeft + 16; x < fgEnd; x += Math.max(4, Math.floor((fgEnd - cardLeft) / 24))) {
      const rgb = rgbAt(img, x, scanY);
      if (isPressedTint(rgb, cardSurface)) pressedSamples += 1;
      fgTotal += 1;
    }
    const hasTranslucentPressedBleed = fgTotal > 0 && pressedSamples / fgTotal >= 0.45;

    // Separator drift check on middle rows (where restImg has an indented hairline starting
    // around cardLeft + ~68pt, leaving [cardLeft+6 .. cardLeft+48] pure cardSurface).
    let separatorDriftedLeft = false;
    const checkSepAt = (sepY) => {
      if (sepY <= yStart + 2 || sepY >= yEnd - 2) return false;
      // Verify rest frame actually has a hairline on the right side and clean surface on the left margin.
      const rightRest = rgbAt(restImg, Math.round(cardLeft + cardWidth * 0.55), sepY);
      const rightAbove = rgbAt(restImg, Math.round(cardLeft + cardWidth * 0.55), sepY - 3);
      if (l1Diff(rightRest, rightAbove) < 18) return false;

      let leftMarginRestClean = 0;
      let leftMarginNowHairline = 0;
      const samples = 10;
      const xA = cardLeft + 10;
      const xB = cardLeft + Math.min(120, Math.round(cardWidth * 0.12));
      for (let i = 0; i < samples; i += 1) {
        const x = Math.round(xA + ((xB - xA) * i) / (samples - 1));
        const rRest = l1Diff(rgbAt(restImg, x, sepY), rgbAt(restImg, x, sepY - 3));
        const rNow = l1Diff(rgbAt(img, x, sepY), rgbAt(img, x, sepY - 3));
        if (rRest < 14) leftMarginRestClean += 1;
        if (rNow >= 22 && l1Diff(rgbAt(img, x, sepY), cardSurface) >= 22) {
          leftMarginNowHairline += 1;
        }
      }
      return leftMarginRestClean >= 8 && leftMarginNowHairline >= 7;
    };
    for (const dy of [-1, 0, 1, 2]) {
      if (checkSepAt(rowTop + dy)) {
        separatorDriftedLeft = true;
        break;
      }
    }

    return {
      dir: "left",
      rowTop,
      rowBottom,
      redW,
      greyW,
      revealedSpan,
      hasTranslucentPressedBleed,
      separatorDriftedLeft,
    };
  }

  // Right swipe (leading copy action)
  let copyStart = -1;
  let copyEnd = -1;
  for (let x = cardLeft; x <= cardRight; x += 1) {
    const rgb = rgbAt(img, x, scanY);
    if (isCopyActionFill(rgb, isDarkTheme)) {
      if (copyStart === -1) copyStart = x;
      copyEnd = x;
    } else if (copyStart !== -1 && x > copyEnd + 10) {
      break;
    }
  }
  const copyW = copyStart >= 0 ? copyEnd - copyStart + 1 : 0;

  let pressedSamples = 0;
  let fgTotal = 0;
  const fgStart = Math.min(cardRight - 20, (copyEnd >= 0 ? copyEnd : cardLeft) + 24);
  for (let x = fgStart; x < cardRight - 16; x += Math.max(4, Math.floor((cardRight - fgStart) / 24))) {
    const rgb = rgbAt(img, x, scanY);
    if (isPressedTint(rgb, cardSurface)) pressedSamples += 1;
    fgTotal += 1;
  }
  const hasTranslucentPressedBleed = fgTotal > 0 && pressedSamples / fgTotal >= 0.45;

  return {
    dir: "right",
    rowTop,
    rowBottom,
    copyW,
    revealedSpan: copyW,
    hasTranslucentPressedBleed,
    separatorDriftedLeft: false,
  };
}

/**
 * Evaluates a sequential list of PNG frames (e.g., 30-60fps recording of iOS list swipes)
 * against `[ios_swipe_motion]` pixel laws.
 *
 * @param {string[]} framePaths - Chronologically ordered PNG paths (first frame must be at rest)
 * @param {object} law - `[ios_swipe_motion]` section from laws.toml
 * @param {string} [sourceLabel] - Optional label for diagnostic locations
 */
export function evaluateSwipeSequencePixels(framePaths, law, sourceLabel = "swipe-sequence") {
  const violations = [];
  if (!framePaths || framePaths.length < 2) {
    violations.push({
      ruleId: "SPEC-MOB-PIX-SWIPE-EMPTY",
      location: sourceLabel,
      message: "Swipe pixel gate requires at least 2 sequential PNG frames (rest + active)",
    });
    return { framesChecked: framePaths?.length ?? 0, violations };
  }

  const restImg = decodePng(framePaths[0]);
  const geom = detectCardGeometry(restImg);
  const analyses = [];

  for (let i = 0; i < framePaths.length; i += 1) {
    const img = i === 0 ? restImg : decodePng(framePaths[i]);
    const info = analyzeSwipeFrame(img, restImg, geom);
    analyses.push({ index: i, file: framePaths[i], info });
  }

  const activeFrames = analyses.filter((a) => a.info !== null);
  const leftFrames = activeFrames.filter((a) => a.info.dir === "left");
  const rightFrames = activeFrames.filter((a) => a.info.dir === "right");

  // 1. Zero translucent pressed bleed-through across active swipe frames.
  const bleedFrames = activeFrames.filter((a) => a.info.hasTranslucentPressedBleed);
  const bleedRatio = activeFrames.length > 0 ? bleedFrames.length / activeFrames.length : 0;
  if (bleedRatio > law.max_bleed_through_ratio) {
    const sample = bleedFrames.slice(0, 5).map((f) => `#${f.index}`).join(", ");
    violations.push({
      ruleId: "SPEC-MOB-PIX-SWIPE-NO-BLEED",
      location: sourceLabel,
      message: `Translucent pressed foreground bled action tray through in ${bleedFrames.length}/${activeFrames.length} active swipe frames (${(bleedRatio * 100).toFixed(1)}% > ${(law.max_bleed_through_ratio * 100).toFixed(1)}%; e.g. frames ${sample})`,
    });
  }

  // 2. Proportional reveal check on pre-takeover mid-open left-swipe frames.
  //    Sample frames whose revealed span sits in [14%, 36%] of cardWidth (clearly before the
  //    55% full-swipe delete takeover, yet wide enough that both More and Delete must appear).
  if (leftFrames.length > 0) {
    const minMidPx = Math.round(geom.cardWidth * 0.14);
    const maxMidPx = Math.round(geom.cardWidth * 0.36);
    const midFrames = leftFrames.filter(
      (f) =>
        !f.info.hasTranslucentPressedBleed &&
        f.info.revealedSpan >= minMidPx &&
        f.info.revealedSpan <= maxMidPx,
    );
    const curtainViolations = midFrames.filter(
      (f) => f.info.greyW / Math.max(1, f.info.revealedSpan) < law.min_mid_swipe_secondary_ratio,
    );
    if (curtainViolations.length > 0) {
      const worst = curtainViolations[0];
      const ratio = worst.info.greyW / Math.max(1, worst.info.revealedSpan);
      violations.push({
        ruleId: "SPEC-MOB-PIX-SWIPE-PROPORTIONAL-REVEAL",
        location: `${sourceLabel} (frame #${worst.index})`,
        message: `Curtain-wipe reveal detected during mid-swipe (revealed=${worst.info.revealedSpan}px, More=${worst.info.greyW}px [${(ratio * 100).toFixed(1)}% < ${(law.min_mid_swipe_secondary_ratio * 100).toFixed(0)}%], Delete=${worst.info.redW}px)`,
      });
    }
  }

  // 4. Smooth snap-back check: detect multi-frame freeze followed by single-frame teleport on release.
  for (const dir of ["right", "left"]) {
    // Build a dense span timeline for the same row closing back to 0.
    let i = 1;
    while (i < analyses.length - 1) {
      const cur = analyses[i].info;
      const prev = analyses[i - 1].info;
      if (
        cur &&
        prev &&
        cur.dir === dir &&
        prev.dir === dir &&
        Math.abs(cur.rowTop - prev.rowTop) <= 12 &&
        cur.revealedSpan < prev.revealedSpan - 12 &&
        cur.revealedSpan > 30
      ) {
        // We entered a closing snap sequence. Count consecutive stalled frames (delta <= 2px).
        let stallCount = 1;
        let j = i + 1;
        while (j < analyses.length) {
          const nxt = analyses[j].info;
          if (
            nxt &&
            nxt.dir === dir &&
            Math.abs(nxt.rowTop - cur.rowTop) <= 12 &&
            Math.abs(nxt.revealedSpan - cur.revealedSpan) <= 2
          ) {
            stallCount += 1;
            j += 1;
          } else {
            break;
          }
        }
        if (stallCount > law.max_snap_stall_frames && j < analyses.length) {
          const afterSpan =
            analyses[j].info && analyses[j].info.dir === dir ? analyses[j].info.revealedSpan : 0;
          const jumpPx = cur.revealedSpan - afterSpan;
          if (jumpPx > law.max_post_stall_jump_px) {
            violations.push({
              ruleId: "SPEC-MOB-PIX-SWIPE-SMOOTH-SNAP",
              location: `${sourceLabel} (frames #${i}..#${j})`,
              message: `Snap-back animation stalled for ${stallCount} frames at ${cur.revealedSpan}px then teleported ${jumpPx}px in a single frame (max stall=${law.max_snap_stall_frames}, max jump=${law.max_post_stall_jump_px}px)`,
            });
          }
        }
        i = j;
      } else {
        i += 1;
      }
    }
  }

  // 5. Stationary separator check: hairline must not drift into leading margin during left swipe.
  const driftedSepFrames = leftFrames.filter((f) => f.info.separatorDriftedLeft);
  if (driftedSepFrames.length > 0) {
    violations.push({
      ruleId: "SPEC-MOB-PIX-SWIPE-STATIONARY-SEPARATOR",
      location: `${sourceLabel} (frame #${driftedSepFrames[0].index})`,
      message: `Indented row separator drifted into the leading card margin during left swipe (${driftedSepFrames.length} frame(s))`,
    });
  }

  return {
    framesChecked: framePaths.length,
    activeFrames: activeFrames.length,
    leftFrames: leftFrames.length,
    rightFrames: rightFrames.length,
    bleedFrames: bleedFrames.length,
    violations,
  };
}

/**
 * Extracts PNG frames from an MP4/MOV screen recording using ffmpeg into a temp directory,
 * runs `evaluateSwipeSequencePixels`, and cleans up the temp frames automatically.
 */
export function evaluateSwipeVideoPixels(videoPath, law, fps = 60) {
  const tmpDir = mkdtempSync(join(tmpdir(), "unic-ios-swipe-gate-"));
  try {
    const res = spawnSync(
      "ffmpeg",
      ["-y", "-i", videoPath, "-vf", `fps=${fps}`, join(tmpDir, "frame_%04d.png")],
      { encoding: "utf8" },
    );
    if (res.status !== 0) {
      return {
        framesChecked: 0,
        violations: [
          {
            ruleId: "SPEC-MOB-PIX-SWIPE-VIDEO-EXTRACT",
            location: videoPath,
            message: `ffmpeg frame extraction failed: ${res.stderr?.slice(0, 300) ?? "unknown error"}`,
          },
        ],
      };
    }
    const frames = readdirSync(tmpDir)
      .filter((f) => f.endsWith(".png"))
      .sort()
      .map((f) => join(tmpDir, f));
    return evaluateSwipeSequencePixels(frames, law, videoPath);
  } finally {
    rmSync(tmpDir, { recursive: true, force: true });
  }
}
