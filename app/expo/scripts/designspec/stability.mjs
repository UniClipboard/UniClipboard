import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { deflateSync } from "node:zlib";
import ts from "typescript";
import { decodePng } from "./pixel.mjs";

// ---------------------------------------------------------------------------
// Minimal zero-dependency PNG encoder (RGB 8-bit) for diagnostic strips & tests
// ---------------------------------------------------------------------------
const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n += 1) {
    let c = n;
    for (let k = 0; k < 8; k += 1) {
      c = (c & 1) !== 0 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i += 1) {
    c = CRC_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

function pngChunk(type, data) {
  const typeBuf = Buffer.from(type, "ascii");
  const lenBuf = Buffer.alloc(4);
  lenBuf.writeUInt32BE(data.length, 0);
  const crcInput = Buffer.concat([typeBuf, data]);
  const crcBuf = Buffer.alloc(4);
  crcBuf.writeUInt32BE(crc32(crcInput), 0);
  return Buffer.concat([lenBuf, typeBuf, data, crcBuf]);
}

/**
 * Encodes an RGBA Uint8Array (width * height * 4) into a standard 8-bit RGB PNG Buffer.
 */
export function encodePng(width, height, rgba) {
  const sig = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 2; // RGB
  ihdr[10] = 0;
  ihdr[11] = 0;
  ihdr[12] = 0;

  const stride = width * 3;
  const raw = Buffer.alloc(height * (stride + 1));
  for (let y = 0; y < height; y += 1) {
    const rowOut = y * (stride + 1);
    raw[rowOut] = 0; // filter None
    for (let x = 0; x < width; x += 1) {
      const src = (y * width + x) * 4;
      const dst = rowOut + 1 + x * 3;
      raw[dst] = rgba[src];
      raw[dst + 1] = rgba[src + 1];
      raw[dst + 2] = rgba[src + 2];
    }
  }

  return Buffer.concat([
    sig,
    pngChunk("IHDR", ihdr),
    pngChunk("IDAT", deflateSync(raw, { level: 6 })),
    pngChunk("IEND", Buffer.alloc(0)),
  ]);
}

// ---------------------------------------------------------------------------
// Pixel-level Cross-State Stability Evaluator
// ---------------------------------------------------------------------------
function clampInt(val, lo, hi) {
  return Math.max(lo, Math.min(hi, Math.round(val)));
}

function rgbAt(img, x, y) {
  const cx = clampInt(x, 0, img.width - 1);
  const cy = clampInt(y, 0, img.height - 1);
  const idx = (cy * img.width + cx) * 4;
  return [img.pixels[idx], img.pixels[idx + 1], img.pixels[idx + 2]];
}

function l1Diff(a, b) {
  return Math.abs(a[0] - b[0]) + Math.abs(a[1] - b[1]) + Math.abs(a[2] - b[2]);
}

function sampleBackdropColor(img, sampleRatio) {
  const sx = clampInt((sampleRatio?.[0] ?? 0.02) * img.width, 2, img.width - 3);
  const sy = clampInt((sampleRatio?.[1] ?? 0.88) * img.height, 2, img.height - 3);
  const rs = [];
  const gs = [];
  const bs = [];
  for (let dy = -2; dy <= 2; dy += 1) {
    for (let dx = -2; dx <= 2; dx += 1) {
      const [r, g, b] = rgbAt(img, sx + dx, sy + dy);
      rs.push(r);
      gs.push(g);
      bs.push(b);
    }
  }
  const med = (arr) => {
    arr.sort((a, b) => a - b);
    return arr[Math.floor(arr.length / 2)] ?? 0;
  };
  return [med(rs), med(gs), med(bs)];
}

/**
 * Computes a 1D row luminance + horizontal-edge signature across [x0, x1] for every row y.
 * Row signatures capture horizontal structure (headers, cards, dividers, text baselines)
 * while staying resilient to minor sub-pixel rendering jitter.
 */
function buildRowSignatures(img, xStartRatio = 0.06, xEndRatio = 0.94) {
  const x0 = clampInt(img.width * xStartRatio, 0, img.width - 2);
  const x1 = clampInt(img.width * xEndRatio, x0 + 1, img.width - 1);
  const stepX = Math.max(1, Math.floor((x1 - x0) / 160));
  const meanLum = new Float32Array(img.height);
  const edgeEnergy = new Float32Array(img.height);

  for (let y = 0; y < img.height; y += 1) {
    let sumLum = 0;
    let sumEdge = 0;
    let prevLum = -1;
    let count = 0;
    for (let x = x0; x <= x1; x += stepX) {
      const idx = (y * img.width + x) * 4;
      const lum = 0.299 * img.pixels[idx] + 0.587 * img.pixels[idx + 1] + 0.114 * img.pixels[idx + 2];
      sumLum += lum;
      if (prevLum >= 0) sumEdge += Math.abs(lum - prevLum);
      prevLum = lum;
      count += 1;
    }
    meanLum[y] = count > 0 ? sumLum / count : 0;
    edgeEnergy[y] = count > 1 ? sumEdge / (count - 1) : 0;
  }
  return { meanLum, edgeEnergy };
}

/**
 * Estimates the vertical pixel shift `dy` (targetY - baseY) of `frozenBand` between
 * `baseSig` and `targetSig` using coarse-to-fine 1D signature correlation.
 * Positive `dy` means the frozen content moved DOWN in the target frame;
 * negative `dy` means it moved UP.
 */
export function estimateVerticalShiftPx(baseSig, targetSig, height, bandRatio, maxSearchRatio = 0.25) {
  const y0 = clampInt(height * bandRatio[0], 0, height - 2);
  const y1 = clampInt(height * bandRatio[1], y0 + 1, height - 1);
  const maxShift = Math.max(4, Math.floor(height * maxSearchRatio));

  const scoreAt = (dy) => {
    let sum = 0;
    let count = 0;
    for (let y = y0; y <= y1; y += 1) {
      const ty = y + dy;
      if (ty < 0 || ty >= height) continue;
      sum +=
        Math.abs(baseSig.meanLum[y] - targetSig.meanLum[ty]) +
        2.5 * Math.abs(baseSig.edgeEnergy[y] - targetSig.edgeEnergy[ty]);
      count += 1;
    }
    if (count < Math.floor((y1 - y0 + 1) * 0.6)) return Number.POSITIVE_INFINITY;
    return sum / count;
  };

  const scoreZero = scoreAt(0);
  // Early-exit when frozen band is virtually identical at dy=0.
  if (scoreZero < 0.35) {
    return { dy: 0, scoreZero, scoreBest: scoreZero };
  }

  let bestDy = 0;
  let bestScore = scoreZero;
  for (let dy = -maxShift; dy <= maxShift; dy += 1) {
    const s = scoreAt(dy);
    if (s < bestScore - 1e-6 || (Math.abs(s - bestScore) <= 1e-6 && Math.abs(dy) < Math.abs(bestDy))) {
      bestScore = s;
      bestDy = dy;
    }
  }

  // Only report a non-zero shift when shifting genuinely aligns the content much better
  // than dy=0 (avoids false positives if a small badge/label changed in place inside frozen_band).
  if (bestDy !== 0 && bestScore > scoreZero * 0.65) {
    return { dy: 0, scoreZero, scoreBest: scoreZero };
  }

  return { dy: bestDy, scoreZero, scoreBest: bestScore };
}

/**
 * Locates the first card's top and bottom edges within `cardBand` by finding contiguous
 * surface runs that differ from `backdrop` across 3 interior probe columns (median-filtered
 * so a stray icon or glyph does not split a card run).
 */
export function detectFirstCardBounds(img, backdrop, cardBandRatio, rgbThreshold, probeXRatios = null) {
  const y0 = clampInt(img.height * cardBandRatio[0], 0, img.height - 2);
  const y1 = clampInt(img.height * cardBandRatio[1], y0 + 1, img.height - 1);
  const ratios =
    Array.isArray(probeXRatios) && probeXRatios.length >= 3
      ? probeXRatios
      : [0.44, 0.50, 0.56];
  const probeXs = ratios.map((r) => clampInt(img.width * r, 0, img.width - 1));
  const minRunHeight = Math.max(24, Math.floor(img.height * 0.025));

  const isSurfaceRow = (y) => {
    let hits = 0;
    for (const x of probeXs) {
      if (l1Diff(rgbAt(img, x, y), backdrop) > rgbThreshold) hits += 1;
    }
    return hits >= Math.ceil(probeXs.length * 0.6);
  };

  let inCard = false;
  let runStart = 0;
  for (let y = y0; y <= y1; y += 1) {
    const on = isSurfaceRow(y);
    if (on && !inCard) {
      inCard = true;
      runStart = y;
    } else if (!on && inCard) {
      const runLen = y - runStart;
      if (runLen >= minRunHeight) {
        return { topY: runStart, bottomY: y, height: runLen };
      }
      inCard = false;
    }
  }
  if (inCard && y1 - runStart >= minRunHeight) {
    return { topY: runStart, bottomY: y1, height: y1 - runStart };
  }
  return null;
}

/**
 * Measures the left heading ink Y-span and right status/identity capsule Y-span
 * inside `headerBand`. When `cardTopY` is provided, clamps scan below `cardTopY - 3`
 * so the header probe never bleeds into the dynamic card underneath.
 */
export function detectHeaderMetrics(
  img,
  backdrop,
  headerBandRatio,
  leftXRatio,
  rightXRatio,
  rgbThreshold,
  cardTopY = null,
) {
  const y0 = clampInt(img.height * headerBandRatio[0], 0, img.height - 2);
  let y1 = clampInt(img.height * headerBandRatio[1], y0 + 1, img.height - 1);
  if (typeof cardTopY === "number" && cardTopY - 3 > y0) {
    y1 = Math.min(y1, cardTopY - 3);
  }
  const lx0 = clampInt(img.width * (leftXRatio?.[0] ?? 0.05), 0, img.width - 2);
  const lx1 = clampInt(img.width * (leftXRatio?.[1] ?? 0.38), lx0 + 1, img.width - 1);
  const rx0 = clampInt(img.width * (rightXRatio?.[0] ?? 0.68), 0, img.width - 2);
  const rx1 = clampInt(img.width * (rightXRatio?.[1] ?? 0.94), rx0 + 1, img.width - 1);

  const inkThreshold = Math.max(36, rgbThreshold * 3);
  let headingTopY = null;
  let headingBottomY = null;
  const stepLX = Math.max(1, Math.floor((lx1 - lx0) / 80));
  for (let y = y0; y <= y1; y += 1) {
    for (let x = lx0; x <= lx1; x += stepLX) {
      if (l1Diff(rgbAt(img, x, y), backdrop) > inkThreshold) {
        if (headingTopY === null) headingTopY = y;
        headingBottomY = y;
        break;
      }
    }
  }

  // Right capsule: capture the first contiguous vertical surface run in rightX band.
  const pillThreshold = Math.max(8, Math.floor(rgbThreshold * 0.7));
  let pillTopY = null;
  let pillBottomY = null;
  let missStreak = 0;
  const stepRX = Math.max(1, Math.floor((rx1 - rx0) / 60));
  for (let y = y0; y <= y1; y += 1) {
    let activeCols = 0;
    for (let x = rx0; x <= rx1; x += stepRX) {
      if (l1Diff(rgbAt(img, x, y), backdrop) > pillThreshold) activeCols += 1;
    }
    if (activeCols >= 3) {
      if (pillTopY === null) pillTopY = y;
      pillBottomY = y;
      missStreak = 0;
    } else if (pillTopY !== null) {
      missStreak += 1;
      if (missStreak >= 3) break;
    }
  }

  return {
    headingTopY,
    headingBottomY,
    pillTopY,
    pillBottomY,
    pillHeight: pillTopY !== null && pillBottomY !== null ? pillBottomY - pillTopY + 1 : null,
  };
}

function drawHorizontalLine(rgba, width, height, y, color) {
  if (y < 0 || y >= height) return;
  for (let x = 0; x < width; x += 1) {
    const idx = (y * width + x) * 4;
    rgba[idx] = color[0];
    rgba[idx + 1] = color[1];
    rgba[idx + 2] = color[2];
    rgba[idx + 3] = 255;
  }
}

/**
 * Writes a zero-dependency visual stability diagnostic strip PNG stacking the group's
 * states with reference hairlines drawn at the baseline's key Y anchors:
 * - Red: baseline right-pill topY (or frozen_band topY)
 * - Blue: baseline first-card topY
 * - Green: baseline first-card bottomY
 */
export function writeStabilityStripPng(decodedList, baselineMetrics, group, outPath) {
  if (decodedList.length === 0) return;
  const width = decodedList[0].img.width;
  const height = decodedList[0].img.height;

  // Crop band covering header + card (or frozen_band if no header/card)
  let cropY0;
  let cropY1;
  if (group.header_band || group.card_band) {
    const startRatio = Math.max(0, (group.header_band?.[0] ?? group.card_band[0]) - 0.015);
    const endRatio = Math.min(1, (group.card_band?.[1] ?? group.header_band[1]) - 0.05);
    cropY0 = clampInt(height * startRatio, 0, height - 2);
    cropY1 = clampInt(height * endRatio, cropY0 + 40, height - 1);
    if (baselineMetrics.card?.bottomY) {
      cropY1 = Math.min(height - 1, Math.max(cropY1, baselineMetrics.card.bottomY + 36));
      cropY1 = Math.min(cropY1, baselineMetrics.card.bottomY + 90);
    }
  } else if (group.frozen_band) {
    cropY0 = clampInt(height * Math.max(0, group.frozen_band[0] - 0.02), 0, height - 2);
    cropY1 = clampInt(height * Math.min(1, group.frozen_band[1] + 0.04), cropY0 + 40, height - 1);
  } else {
    cropY0 = 0;
    cropY1 = height - 1;
  }

  const sliceH = cropY1 - cropY0 + 1;
  const gap = 10;
  const totalH = sliceH * decodedList.length + gap * (decodedList.length - 1);
  const out = new Uint8Array(width * totalH * 4);
  // Fill neutral gray separator background
  for (let i = 0; i < out.length; i += 4) {
    out[i] = 216;
    out[i + 1] = 220;
    out[i + 2] = 228;
    out[i + 3] = 255;
  }

  const guides = [];
  if (baselineMetrics.header?.pillTopY != null) {
    guides.push([baselineMetrics.header.pillTopY, [255, 70, 70]]);
  }
  if (baselineMetrics.card?.topY != null) {
    guides.push([baselineMetrics.card.topY, [0, 130, 255]]);
  }
  if (baselineMetrics.card?.bottomY != null) {
    guides.push([baselineMetrics.card.bottomY, [0, 180, 90]]);
  }
  if (guides.length === 0 && group.frozen_band) {
    guides.push([clampInt(height * group.frozen_band[0], 0, height - 1), [255, 70, 70]]);
    guides.push([clampInt(height * group.frozen_band[1], 0, height - 1), [0, 130, 255]]);
  }

  for (let i = 0; i < decodedList.length; i += 1) {
    const { img } = decodedList[i];
    const destY0 = i * (sliceH + gap);
    for (let y = 0; y < sliceH; y += 1) {
      const srcOffset = ((cropY0 + y) * width) * 4;
      const dstOffset = ((destY0 + y) * width) * 4;
      out.set(img.pixels.subarray(srcOffset, srcOffset + width * 4), dstOffset);
    }
    for (const [gy, color] of guides) {
      const localY = gy - cropY0;
      if (localY >= 0 && localY < sliceH) {
        drawHorizontalLine(out, width, totalH, destY0 + localY, color);
      }
    }
  }

  mkdirSync(dirname(outPath), { recursive: true });
  writeFileSync(outPath, encodePng(width, totalH, out));
}

/**
 * Evaluates cross-state pixel stability for a single stability group.
 *
 * @param {object} group - Stability group spec (id, platform, baseline, states, ...)
 * @param {Map<string, string>} resolvedFiles - Map from state filename -> absolute PNG path
 * @param {object} law - `[state_stability]` law section from laws.toml
 * @param {object} [opts] - Optional `{ stripsDir?: string }`
 */
export function evaluateStabilityGroup(group, resolvedFiles, law, opts = {}) {
  const violations = [];
  const stateNames = group.states ?? [];
  const decodedList = [];

  for (const name of stateNames) {
    const absPath = resolvedFiles.get(name);
    if (!absPath) {
      violations.push({
        ruleId: "SPEC-MOB-STAB-MISSING-STATE",
        location: `${group.id} (${name})`,
        message: `Missing state screenshot "${name}" for stability group "${group.id}"`,
      });
      continue;
    }
    decodedList.push({ name, path: absPath, img: decodePng(absPath) });
  }

  if (decodedList.length < 2) {
    return { groupId: group.id, statesChecked: decodedList.length, metrics: [], violations };
  }

  const baseEntry =
    decodedList.find((d) => d.name === group.baseline) ?? decodedList[0];
  const { width: baseW, height: baseH } = baseEntry.img;

  for (const item of decodedList) {
    if (item.img.width !== baseW || item.img.height !== baseH) {
      violations.push({
        ruleId: "SPEC-MOB-STAB-DIM-MISMATCH",
        location: `${group.id} (${item.name})`,
        message: `Viewport size ${item.img.width}x${item.img.height} does not match baseline ${baseEntry.name} (${baseW}x${baseH})`,
      });
    }
  }
  if (violations.length > 0) {
    return { groupId: group.id, statesChecked: decodedList.length, metrics: [], violations };
  }

  const baseSig = group.frozen_band || group.footer_band ? buildRowSignatures(baseEntry.img) : null;
  const metricsByName = new Map();

  for (const item of decodedList) {
    const backdrop = sampleBackdropColor(item.img, group.backdrop_sample);
    const targetSig =
      item !== baseEntry && (group.frozen_band || group.footer_band)
        ? buildRowSignatures(item.img)
        : null;
    const shift = group.frozen_band
      ? item === baseEntry
        ? { dy: 0, scoreZero: 0, scoreBest: 0 }
        : estimateVerticalShiftPx(
            baseSig,
            targetSig,
            baseH,
            group.frozen_band,
            group.max_search_ratio ?? 0.30,
          )
      : null;

    const footerShift = group.footer_band
      ? item === baseEntry
        ? { dy: 0, scoreZero: 0, scoreBest: 0 }
        : estimateVerticalShiftPx(
            baseSig,
            targetSig,
            baseH,
            group.footer_band,
            group.max_search_ratio ?? 0.30,
          )
      : null;

    const card = group.card_band
      ? detectFirstCardBounds(
          item.img,
          backdrop,
          group.card_band,
          law.surface_rgb_threshold,
          group.card_probe_x,
        )
      : null;

    const header = group.header_band
      ? detectHeaderMetrics(
          item.img,
          backdrop,
          group.header_band,
          group.header_left_x,
          group.header_right_x,
          law.surface_rgb_threshold,
          card?.topY ?? null,
        )
      : null;

    metricsByName.set(item.name, { name: item.name, shift, footerShift, header, card });

    if (shift && Math.abs(shift.dy) > law.max_region_shift_px) {
      violations.push({
        ruleId: "SPEC-MOB-STAB-FROZEN-SHIFT",
        location: `${group.id} (${item.name} vs ${baseEntry.name})`,
        message: `Static frozen_band [${group.frozen_band.join(", ")}] shifted vertically by ${shift.dy > 0 ? "+" : ""}${shift.dy}px (max allowed: ±${law.max_region_shift_px}px)`,
      });
    }
    if (footerShift && Math.abs(footerShift.dy) > law.max_region_shift_px) {
      violations.push({
        ruleId: "SPEC-MOB-STAB-FOOTER-SHIFT",
        location: `${group.id} (${item.name} vs ${baseEntry.name})`,
        message: `Static footer_band [${group.footer_band.join(", ")}] shifted vertically by ${footerShift.dy > 0 ? "+" : ""}${footerShift.dy}px (max allowed: ±${law.max_region_shift_px}px)`,
      });
    }
  }

  const allMetrics = [...metricsByName.values()];

  // 2. Check dynamic section header text & right-capsule vertical alignment across all states
  if (group.header_band) {
    const checkSpread = (label, getter) => {
      const vals = allMetrics
        .map((m) => ({ name: m.name, val: getter(m) }))
        .filter((x) => typeof x.val === "number");
      if (vals.length < 2) return;
      let min = vals[0];
      let max = vals[0];
      for (const v of vals) {
        if (v.val < min.val) min = v;
        if (v.val > max.val) max = v;
      }
      const spread = max.val - min.val;
      if (spread > law.max_anchor_edge_shift_px) {
        violations.push({
          ruleId: "SPEC-MOB-STAB-HEADER-SHIFT",
          location: `${group.id} (${min.name} vs ${max.name})`,
          message: `Header ${label} drifted by ${spread}px (${min.name}=${min.val}px, ${max.name}=${max.val}px; max allowed: ${law.max_anchor_edge_shift_px}px)`,
        });
      }
    };

    checkSpread("headingTopY", (m) => m.header?.headingTopY);
    checkSpread("pillTopY", (m) => m.header?.pillTopY);
    checkSpread("pillHeight", (m) => m.header?.pillHeight);
  }

  // 3. Check first dynamic card top edge across all states
  if (group.card_band) {
    const tops = allMetrics
      .map((m) => ({ name: m.name, val: m.card?.topY }))
      .filter((x) => typeof x.val === "number");
    if (tops.length >= 2) {
      let min = tops[0];
      let max = tops[0];
      for (const v of tops) {
        if (v.val < min.val) min = v;
        if (v.val > max.val) max = v;
      }
      const spread = max.val - min.val;
      if (spread > law.max_anchor_edge_shift_px) {
        violations.push({
          ruleId: "SPEC-MOB-STAB-CARD-TOP-SHIFT",
          location: `${group.id} (${min.name} vs ${max.name})`,
          message: `First dynamic card top edge drifted by ${spread}px (${min.name}=${min.val}px, ${max.name}=${max.val}px; max allowed: ${law.max_anchor_edge_shift_px}px)`,
        });
      }
    }

    // 4. Check single-row status/empty card height parity
    const singleRowSet = new Set(group.single_row_states ?? []);
    if (singleRowSet.size >= 2) {
      const heights = allMetrics
        .filter((m) => singleRowSet.has(m.name))
        .map((m) => ({ name: m.name, val: m.card?.height }))
        .filter((x) => typeof x.val === "number");
      if (heights.length >= 2) {
        let min = heights[0];
        let max = heights[0];
        for (const v of heights) {
          if (v.val < min.val) min = v;
          if (v.val > max.val) max = v;
        }
        const delta = max.val - min.val;
        if (delta > law.max_single_row_height_delta_px) {
          violations.push({
            ruleId: "SPEC-MOB-STAB-ROW-HEIGHT",
            location: `${group.id} (${min.name} vs ${max.name})`,
            message: `Single-row card height differed by ${delta}px (${min.name}=${min.val}px, ${max.name}=${max.val}px; max allowed: ${law.max_single_row_height_delta_px}px)`,
          });
        }
      }
    }
  }

  let stripPath = null;
  if (opts.stripsDir) {
    const slug = group.id.replace(/[^a-zA-Z0-9_-]+/g, "-");
    stripPath = join(opts.stripsDir, `${slug}-stability-strip.png`);
    writeStabilityStripPng(decodedList, metricsByName.get(baseEntry.name), group, stripPath);
  }

  return {
    groupId: group.id,
    platform: group.platform,
    statesChecked: decodedList.length,
    metrics: allMetrics,
    stripPath,
    violations,
  };
}

// ---------------------------------------------------------------------------
// Static TypeScript AST Structural Guards + Codebase Dynamic Sheet Risk Scanner
// ---------------------------------------------------------------------------
function collectTsxFiles(dir) {
  if (!existsSync(dir)) return [];
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...collectTsxFiles(full));
    } else if (entry.name.endsWith(".tsx")) {
      out.push(full);
    }
  }
  return out;
}

function lineNumberOf(sourceFile, node) {
  return sourceFile.getLineAndCharacterOfPosition(node.getStart(sourceFile)).line + 1;
}

function getJsxTagName(tagName) {
  if (ts.isIdentifier(tagName)) return tagName.text;
  if (ts.isPropertyAccessExpression(tagName)) return tagName.name.text;
  return null;
}

function inspectAppBottomSheetAttrs(openTag, sourceFile) {
  let hasFullScreen = false;
  let fixedHeightRatio = null;
  for (const attr of openTag.attributes.properties) {
    if (!ts.isJsxAttribute(attr)) continue;
    const name = attr.name.getText(sourceFile);
    if (name === "fullScreen") {
      if (!attr.initializer) {
        hasFullScreen = true;
      } else if (
        ts.isJsxExpression(attr.initializer) &&
        attr.initializer.expression &&
        attr.initializer.expression.kind !== ts.SyntaxKind.FalseKeyword
      ) {
        hasFullScreen = true;
      }
    }
    if (name === "fixedHeightRatio" && attr.initializer && ts.isJsxExpression(attr.initializer) && attr.initializer.expression) {
      const raw = attr.initializer.expression.getText(sourceFile).trim();
      const num = Number(raw);
      if (Number.isFinite(num)) {
        fixedHeightRatio = num;
      }
    }
  }
  return { hasFullScreen, fixedHeightRatio };
}

function containsTestID(node, target) {
  if (ts.isJsxAttribute(node) && node.name.getText() === "testID" && node.initializer) {
    return ts.isStringLiteral(node.initializer) && node.initializer.text === target;
  }
  return ts.forEachChild(node, (child) => containsTestID(child, target));
}

function evaluateFixedHeightDynamicSheets(expoRoot, law) {
  if (!law.require_fixed_height_for_dynamic_sheets) return [];
  const violations = [];
  const targets = [
    ...(law.fixed_height_sheet_files ?? []).map((file) => [file]),
    ...(law.fixed_height_sheet_anchors ?? []),
  ];
  for (const [relPath, anchor] of targets) {
    const absPath = resolve(expoRoot, relPath);
    if (!existsSync(absPath)) {
      violations.push({
        ruleId: "SPEC-MOB-STAB-SHEET-FIXED-HEIGHT",
        location: relPath,
        message: `Dynamic sheet file not found: ${relPath}`,
      });
      continue;
    }
    const content = readFileSync(absPath, "utf8");
    const sourceFile = ts.createSourceFile(absPath, content, ts.ScriptTarget.Latest, true);
    let foundSheet = false;

    const visit = (node) => {
      if (ts.isJsxElement(node)) {
        const openTag = node.openingElement;
        if (getJsxTagName(openTag.tagName) === "IosBottomSheet" && relPath.endsWith(".ios.tsx")) {
          foundSheet = true;
          const attr = openTag.attributes.properties.find(
            (item) => ts.isJsxAttribute(item) && item.name.getText(sourceFile) === "detents",
          );
          const value = attr?.initializer;
          const detents = value && ts.isJsxExpression(value) && value.expression;
          if (!detents || !ts.isArrayLiteralExpression(detents) || !detents.elements.length ||
              !detents.elements.every((item) => ts.isStringLiteral(item) && ["medium", "large"].includes(item.text))) {
            violations.push({
              ruleId: "SPEC-MOB-STAB-SHEET-FIXED-HEIGHT",
              location: `${relPath}:${lineNumberOf(sourceFile, openTag)}`,
              message: "Use explicit iOS detents so content changes do not resize the sheet.",
            });
          }
        }
        if (getJsxTagName(openTag.tagName) === "AppBottomSheet" && (!anchor || containsTestID(node, anchor))) {
          foundSheet = true;
          const { hasFullScreen, fixedHeightRatio } = inspectAppBottomSheetAttrs(openTag, sourceFile);
          const validRatio = fixedHeightRatio !== null && fixedHeightRatio >= 0.4 && fixedHeightRatio <= 0.9;
          if (!hasFullScreen && !validRatio) {
            violations.push({
              ruleId: "SPEC-MOB-STAB-SHEET-FIXED-HEIGHT",
              location: `${relPath}:${lineNumberOf(sourceFile, openTag)}`,
              message:
                "Dynamic multi-state <AppBottomSheet> must set fullScreen or fixedHeightRatio in [0.4, 0.9] so lower content changes never shift the sheet top edge or upper controls",
            });
          }
        }
      }
      ts.forEachChild(node, visit);
    };
    visit(sourceFile);

    if (!foundSheet) {
      violations.push({
        ruleId: "SPEC-MOB-STAB-SHEET-FIXED-HEIGHT",
        location: relPath,
        message: `Expected a sheet with pinned height${anchor ? ` containing ${anchor}` : ""} in ${relPath}`,
      });
    }
  }
  return violations;
}

function evaluateNearbyHeaderHeightLaw(expoRoot, law) {
  if (!law.require_fixed_nearby_header) return [];
  const violations = [];

  for (const relPath of law.nearby_header_files ?? []) {
    const absPath = resolve(expoRoot, relPath);
    if (!existsSync(absPath)) {
      violations.push({
        ruleId: "SPEC-MOB-STAB-NEARBY-HEADER-HEIGHT",
        location: relPath,
        message: `Nearby header file not found: ${relPath}`,
      });
      continue;
    }
    const content = readFileSync(absPath, "utf8");
    const sourceFile = ts.createSourceFile(absPath, content, ts.ScriptTarget.Latest, true);

    if (relPath.endsWith("PairingSheets.tsx")) {
      // Find the <Section header={...}> containing nearbySectionHeading and verify
      // its outer <HStack> and all capsule chips lock to the same integer height.
      let foundNearbyHeader = false;
      const visit = (node) => {
        if (ts.isJsxAttribute(node) && node.name.getText(sourceFile) === "header") {
          const text = node.getText(sourceFile);
          if (text.includes("nearbySectionHeading")) {
            foundNearbyHeader = true;
            const heights = [...text.matchAll(/frame\(\{[^}]*\bheight:\s*(\d+)\b[^}]*\}\)/g)].map((m) =>
              Number(m[1]),
            );
            // Expect outer HStack + inner title HStack + probing + expired + unavailable + idChip (6 frames of equal height, >= 24pt, excluding 22x22 refresh icon button).
            const capsuleHeights = heights.filter((h) => h >= 24);
            const unique = new Set(capsuleHeights);
            if (capsuleHeights.length < 6 || unique.size !== 1) {
              violations.push({
                ruleId: "SPEC-MOB-STAB-NEARBY-HEADER-HEIGHT",
                location: `${relPath}:${lineNumberOf(sourceFile, node)}`,
                message: `iOS nearby Section header and all status/identity capsules must lock to one identical height >= 24pt (found heights: [${capsuleHeights.join(", ")}])`,
              });
            }
          }
        }
        ts.forEachChild(node, visit);
      };
      visit(sourceFile);

      if (!foundNearbyHeader) {
        violations.push({
          ruleId: "SPEC-MOB-STAB-NEARBY-HEADER-HEIGHT",
          location: relPath,
          message: "Could not locate nearby Section header containing nearbySectionHeading",
        });
      }
    } else if (relPath.endsWith("NearbyPairingSection.tsx")) {
      // Verify StyleSheet entries nearbySecHead, secTitleWrap, liveChip, idChip all declare
      // the exact same numeric `height` (preventing 5dp header jumps between chips).
      const requiredStyles = ["nearbySecHead", "secTitleWrap", "liveChip", "idChip"];
      const foundHeights = new Map();
      const visit = (node) => {
        if (ts.isPropertyAssignment(node) && ts.isIdentifier(node.name) && requiredStyles.includes(node.name.text)) {
          if (ts.isObjectLiteralExpression(node.initializer)) {
            for (const prop of node.initializer.properties) {
              if (ts.isPropertyAssignment(prop) && ts.isIdentifier(prop.name) && prop.name.text === "height") {
                const num = Number(prop.initializer.getText(sourceFile).trim());
                if (Number.isFinite(num)) {
                  foundHeights.set(node.name.text, num);
                }
              }
            }
          }
        }
        ts.forEachChild(node, visit);
      };
      visit(sourceFile);

      const missing = requiredStyles.filter((k) => !foundHeights.has(k));
      const unique = new Set(foundHeights.values());
      if (missing.length > 0 || unique.size !== 1) {
        violations.push({
          ruleId: "SPEC-MOB-STAB-NEARBY-HEADER-HEIGHT",
          location: relPath,
          message: `NearbyPairingSection styles [${requiredStyles.join(", ")}] must all declare one identical fixed numeric height (found=${JSON.stringify(Object.fromEntries(foundHeights))}, missing=[${missing.join(", ")}])`,
        });
      }
    }
  }

  return violations;
}

export function evaluateStateStabilityCodeLaws(expoRoot, law) {
  return [
    ...evaluateFixedHeightDynamicSheets(expoRoot, law),
    ...evaluateNearbyHeaderHeightLaw(expoRoot, law),
  ];
}

/**
 * Codebase-wide scanner that inspects every <AppBottomSheet> in `app/expo/src/`
 * and flags unpinned wrap-content sheets that render dynamic/conditional content
 * (lists, scroll views, tabs, spinners, toggles) susceptible to vertical layout jumps.
 */
export function scanDynamicSheetRisks(expoRoot) {
  const srcRoot = resolve(expoRoot, "src");
  const files = collectTsxFiles(srcRoot);
  const findings = [];

  for (const absPath of files) {
    const content = readFileSync(absPath, "utf8");
    if (!content.includes("AppBottomSheet")) continue;
    const relPath = relative(expoRoot, absPath).replace(/\\/g, "/");
    if (relPath.startsWith("src/components/ui/AppBottomSheet")) continue;

    const sourceFile = ts.createSourceFile(absPath, content, ts.ScriptTarget.Latest, true);
    const visit = (node) => {
      if (ts.isJsxElement(node)) {
        const openTag = node.openingElement;
        if (getJsxTagName(openTag.tagName) === "AppBottomSheet") {
          const { hasFullScreen, fixedHeightRatio } = inspectAppBottomSheetAttrs(openTag, sourceFile);
          const bodyText = node.children.map((c) => c.getText(sourceFile)).join("\n");
          const triggers = [];
          if (/\.map\s*\(/.test(bodyText)) triggers.push("dynamic-list(.map)");
          if (/\bScrollView\b|\bFlatList\b|\bFlashList\b/.test(bodyText)) triggers.push("scrollable-body");
          if (/\bActivityIndicator\b/.test(bodyText)) triggers.push("loading-spinner");
          if (/\?\s*[\(\<]/.test(bodyText)) triggers.push("conditional-branches");
          if (/\btab\b|\bphase\b|\bmultiSelect\b|\bmode\b/i.test(bodyText)) triggers.push("multi-state-switch");

          const pinned = hasFullScreen || fixedHeightRatio !== null;
          findings.push({
            file: relPath,
            line: lineNumberOf(sourceFile, openTag),
            pinned,
            pinMode: hasFullScreen ? "fullScreen" : fixedHeightRatio !== null ? `fixedHeightRatio=${fixedHeightRatio}` : "wrap-content (UNPINNED)",
            risk: pinned ? "safe" : triggers.length >= 2 ? "high" : triggers.length === 1 ? "medium" : "low",
            triggers,
          });
        }
      }
      ts.forEachChild(node, visit);
    };
    visit(sourceFile);
  }

  return findings;
}
