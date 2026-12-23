import { readFileSync } from "node:fs";
import { inflateSync } from "node:zlib";

function paethPredictor(a, b, c) {
  const p = a + b - c;
  const pa = Math.abs(p - a);
  const pb = Math.abs(p - b);
  const pc = Math.abs(p - c);
  if (pa <= pb && pa <= pc) return a;
  if (pb <= pc) return b;
  return c;
}

/**
 * Pure Node.js 8-bit grayscale/RGB/RGBA PNG decoder (zero external dependencies).
 */
export function decodePng(filePath) {
  const buf = readFileSync(filePath);
  const sig = "89504e470d0a1a0a";
  if (buf.subarray(0, 8).toString("hex") !== sig) {
    throw new Error(`Not a valid PNG: ${filePath}`);
  }

  let width = 0;
  let height = 0;
  let bitDepth = 0;
  let colorType = 0;
  const idatChunks = [];

  let offset = 8;
  while (offset + 8 <= buf.length) {
    const length = buf.readUInt32BE(offset);
    const type = buf.subarray(offset + 4, offset + 8).toString("ascii");
    const dataStart = offset + 8;
    const dataEnd = dataStart + length;
    if (type === "IHDR") {
      width = buf.readUInt32BE(dataStart);
      height = buf.readUInt32BE(dataStart + 4);
      bitDepth = buf[dataStart + 8];
      colorType = buf[dataStart + 9];
    } else if (type === "IDAT") {
      idatChunks.push(buf.subarray(dataStart, dataEnd));
    } else if (type === "IEND") {
      break;
    }
    offset = dataEnd + 4;
  }

  if (bitDepth !== 8 || ![0, 2, 6].includes(colorType)) {
    throw new Error(`Unsupported PNG format (bitDepth=${bitDepth}, colorType=${colorType}): ${filePath}`);
  }

  const bpp = colorType === 0 ? 1 : colorType === 6 ? 4 : 3;
  const stride = width * bpp;
  const raw = inflateSync(Buffer.concat(idatChunks));
  const pixels = new Uint8Array(width * height * 4);
  const prevRow = new Uint8Array(stride);
  const curRow = new Uint8Array(stride);

  for (let y = 0; y < height; y += 1) {
    const rowStart = y * (stride + 1);
    const filterType = raw[rowStart];
    for (let x = 0; x < stride; x += 1) {
      const byte = raw[rowStart + 1 + x];
      const left = x >= bpp ? curRow[x - bpp] : 0;
      const up = prevRow[x];
      const upLeft = x >= bpp ? prevRow[x - bpp] : 0;
      let val = byte;
      if (filterType === 1) val = (byte + left) & 0xff;
      else if (filterType === 2) val = (byte + up) & 0xff;
      else if (filterType === 3) val = (byte + ((left + up) >> 1)) & 0xff;
      else if (filterType === 4) val = (byte + paethPredictor(left, up, upLeft)) & 0xff;
      curRow[x] = val;
    }

    for (let x = 0; x < width; x += 1) {
      const src = x * bpp;
      const dst = (y * width + x) * 4;
      pixels[dst] = curRow[src];
      pixels[dst + 1] = curRow[bpp === 1 ? src : src + 1];
      pixels[dst + 2] = curRow[bpp === 1 ? src : src + 2];
      pixels[dst + 3] = bpp === 4 ? curRow[src + 3] : 255;
    }
    prevRow.set(curRow);
  }

  return { width, height, pixels };
}

function relativeLuminance(r, g, b) {
  const lin = (c) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function contrastRatio(lum1, lum2) {
  const hi = Math.max(lum1, lum2);
  const lo = Math.min(lum1, lum2);
  return (hi + 0.05) / (lo + 0.05);
}

/**
 * Evaluates rendered PNG pixel laws on a mobile simulator screenshot:
 * - SPEC-MOB-PIX-NON-BLANK: frame is not blank/crashed
 * - SPEC-MOB-PIX-CONTRAST: foreground ink vs backdrop achieves >= min_contrast_ratio
 * - SPEC-MOB-PIX-EDGE-BLEED: content region does not bleed clipped text into screen edges
 */
export function evaluateScreenshotPixels(sceneId, pngPath, pixelLaw) {
  const violations = [];
  const { width, height, pixels } = decodePng(pngPath);

  // Sample content band (skip top status bar 8% and bottom home indicator 5%).
  const yStart = Math.floor(height * 0.08);
  const yEnd = Math.floor(height * 0.95);

  // 1. Non-blank luminance variance check + p05/p95 contrast range check.
  const lums = [];
  let sum = 0;
  const stepX = Math.max(1, Math.floor(width / 120));
  const stepY = Math.max(1, Math.floor((yEnd - yStart) / 160));
  for (let y = yStart; y < yEnd; y += stepY) {
    for (let x = 0; x < width; x += stepX) {
      const idx = (y * width + x) * 4;
      const lum = relativeLuminance(pixels[idx], pixels[idx + 1], pixels[idx + 2]);
      lums.push(lum);
      sum += lum;
    }
  }
  const mean = sum / lums.length;
  let varSum = 0;
  for (const lum of lums) {
    varSum += (lum - mean) ** 2;
  }
  const stddev255 = Math.sqrt(varSum / lums.length) * 255;

  if (stddev255 < pixelLaw.non_blank_min_stddev) {
    violations.push({
      ruleId: "SPEC-MOB-PIX-NON-BLANK",
      location: `${sceneId} (${pngPath})`,
      message: `Frame luminance stddev ${stddev255.toFixed(2)} < ${pixelLaw.non_blank_min_stddev} (blank or flat frame)`,
    });
  }

  if (pixelLaw.contrast_enabled) {
    lums.sort((a, b) => a - b);
    // Text/glyph ink typically occupies 1-4% of screen area on sparse dark/light sheets,
    // so compare p99 foreground highlight against p01 shadow/backdrop.
    const p01 = lums[Math.floor(lums.length * 0.01)];
    const p99 = lums[Math.min(lums.length - 1, Math.floor(lums.length * 0.99))];
    const ratio = contrastRatio(p99, p01);
    if (ratio < pixelLaw.min_contrast_ratio) {
      violations.push({
        ruleId: "SPEC-MOB-PIX-CONTRAST",
        location: `${sceneId} (${pngPath})`,
        message: `Foreground/background contrast ratio ${ratio.toFixed(2)}:1 < ${pixelLaw.min_contrast_ratio}:1`,
      });
    }
  }

  // 2. Horizontal edge bleed check on left/right 2px margin of content band.
  if (pixelLaw.edge_bleed_enabled) {
    const inset = Math.max(1, Math.floor(pixelLaw.edge_bleed_inset_px));
    const midYStart = Math.floor(height * 0.2);
    const midYEnd = Math.floor(height * 0.85);
    const sampleColumn = (xCol) => {
      let baseR = 0;
      let baseG = 0;
      let baseB = 0;
      let count = 0;
      for (let y = midYStart; y < midYEnd; y += 8) {
        const idx = (y * width + xCol) * 4;
        baseR += pixels[idx];
        baseG += pixels[idx + 1];
        baseB += pixels[idx + 2];
        count += 1;
      }
      baseR /= count;
      baseG /= count;
      baseB /= count;
      let bleedPixels = 0;
      let total = 0;
      for (let y = midYStart; y < midYEnd; y += 2) {
        const idx = (y * width + xCol) * 4;
        const dr = Math.abs(pixels[idx] - baseR);
        const dg = Math.abs(pixels[idx + 1] - baseG);
        const db = Math.abs(pixels[idx + 2] - baseB);
        if (Math.max(dr, dg, db) > pixelLaw.edge_bleed_rgb_threshold) {
          bleedPixels += 1;
        }
        total += 1;
      }
      return bleedPixels / Math.max(1, total);
    };

    const leftBleed = sampleColumn(inset);
    const rightBleed = sampleColumn(width - 1 - inset);
    if (leftBleed > 0.25 || rightBleed > 0.25) {
      violations.push({
        ruleId: "SPEC-MOB-PIX-EDGE-BLEED",
        location: `${sceneId} (${pngPath})`,
        message: `Edge bleed detected (left=${(leftBleed * 100).toFixed(1)}%, right=${(rightBleed * 100).toFixed(1)}%)`,
      });
    }
  }

  return { width, height, stddev255, violations };
}

/**
 * Evaluates whether a bottom sheet with an open soft keyboard expanded to full screen.
 *
 * Samples the left/right outer gutters (avoiding centered controls/text) just above
 * the soft keyboard (58%-63% height, guaranteed to be inside the sheet surface whether
 * partial or expanded) to establish the sheet surface color, then scans downward from
 * below the status bar (6%-62% height) to locate the top edge of the sheet surface.
 *
 * - Expanded full-screen sheet: sheet surface reaches <= max_expanded_top_ratio * height
 * - Non-expanded partial sheet (counterexample): dimmed backdrop scrim occupies the
 *   upper screen, pushing the sheet top edge well below max_expanded_top_ratio.
 */
export function evaluateKeyboardSheetFullscreenPixels(sceneId, pngPath, sheetKeyboardLaw) {
  const violations = [];
  const { width, height, pixels } = decodePng(pngPath);

  const gutterLeft = Math.max(4, Math.floor(width * 0.02));
  const gutterRight = Math.min(width - 5, width - 1 - gutterLeft);
  const refYStart = Math.floor(height * 0.58);
  const refYEnd = Math.floor(height * 0.63);

  const refRs = [];
  const refGs = [];
  const refBs = [];
  for (let y = refYStart; y < refYEnd; y += 2) {
    for (const x of [gutterLeft, gutterRight]) {
      const idx = (y * width + x) * 4;
      refRs.push(pixels[idx]);
      refGs.push(pixels[idx + 1]);
      refBs.push(pixels[idx + 2]);
    }
  }
  const median = (arr) => {
    const s = [...arr].sort((a, b) => a - b);
    return s[Math.floor(s.length / 2)] ?? 0;
  };
  const surfR = median(refRs);
  const surfG = median(refGs);
  const surfB = median(refBs);

  const threshold = sheetKeyboardLaw.surface_match_rgb_threshold;
  const scanStart = Math.floor(height * 0.06);
  const scanEnd = Math.floor(height * 0.62);
  const runRequired = Math.max(8, Math.floor(height * 0.01));

  let sheetTopY = scanEnd;
  let consecutive = 0;
  for (let y = scanStart; y < scanEnd; y += 1) {
    const lIdx = (y * width + gutterLeft) * 4;
    const rIdx = (y * width + gutterRight) * 4;
    const lDiff = Math.max(
      Math.abs(pixels[lIdx] - surfR),
      Math.abs(pixels[lIdx + 1] - surfG),
      Math.abs(pixels[lIdx + 2] - surfB),
    );
    const rDiff = Math.max(
      Math.abs(pixels[rIdx] - surfR),
      Math.abs(pixels[rIdx + 1] - surfG),
      Math.abs(pixels[rIdx + 2] - surfB),
    );
    if (lDiff <= threshold && rDiff <= threshold) {
      consecutive += 1;
      if (consecutive >= runRequired) {
        sheetTopY = y - runRequired + 1;
        break;
      }
    } else {
      consecutive = 0;
    }
  }

  const topRatio = sheetTopY / height;
  if (topRatio > sheetKeyboardLaw.max_expanded_top_ratio) {
    violations.push({
      ruleId: "SPEC-MOB-PIX-SHEET-KEYBOARD-FULLSCREEN",
      location: `${sceneId} (${pngPath})`,
      message: `Bottom sheet did not expand to full screen while keyboard is open: sheet top edge at ${(topRatio * 100).toFixed(1)}% of screen height (y=${sheetTopY}px) > max ${(sheetKeyboardLaw.max_expanded_top_ratio * 100).toFixed(1)}%`,
    });
  }

  return { width, height, sheetTopY, topRatio, violations };
}
