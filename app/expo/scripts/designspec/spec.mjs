import { readFileSync } from "node:fs";
import { resolve } from "node:path";

/**
 * Minimal zero-dependency TOML parser supporting sections (`[a]`),
 * arrays of tables (`[[scenes]]`), numbers, booleans, strings, and multiline arrays.
 */
export function parseToml(text) {
  const root = {};
  let current = root;
  const lines = text.split(/\r?\n/);

  for (let i = 0; i < lines.length; i += 1) {
    const raw = lines[i].replace(/#.*$/, "").trim();
    if (!raw) continue;

    if (raw.startsWith("[[") && raw.endsWith("]]")) {
      const key = raw.slice(2, -2).trim();
      if (!Array.isArray(root[key])) root[key] = [];
      const item = {};
      root[key].push(item);
      current = item;
      continue;
    }

    if (raw.startsWith("[") && raw.endsWith("]")) {
      const key = raw.slice(1, -1).trim();
      if (!root[key]) root[key] = {};
      current = root[key];
      continue;
    }

    const eq = raw.indexOf("=");
    if (eq === -1) {
      throw new Error(`Invalid TOML line ${i + 1}: ${raw}`);
    }
    const key = raw.slice(0, eq).trim();
    let valueStr = raw.slice(eq + 1).trim();

    // Handle multiline array literals.
    while (valueStr.startsWith("[") && !valueStr.endsWith("]") && i + 1 < lines.length) {
      i += 1;
      const next = lines[i].replace(/#.*$/, "").trim();
      if (next) valueStr += ` ${next}`;
    }

    current[key] = parseTomlValue(valueStr, i + 1);
  }
  return root;
}

function parseTomlValue(raw, lineNo) {
  if (raw === "true") return true;
  if (raw === "false") return false;
  if (/^-?\d+(?:\.\d+)?$/.test(raw)) return Number(raw);
  if (raw.startsWith('"') && raw.endsWith('"')) {
    return JSON.parse(raw);
  }
  if (raw.startsWith("[") && raw.endsWith("]")) {
    const inner = raw.slice(1, -1).trim();
    if (!inner) return [];
    // Parse JSON-compatible array elements.
    return JSON.parse(`[${inner.replace(/,\s*$/, "")}]`);
  }
  throw new Error(`Unsupported TOML value at line ${lineNo}: ${raw}`);
}

const LEGAL_APPLE_HIG_SIZES = new Set([11, 12, 13, 15, 16, 17, 20, 22, 28, 34]);

/**
 * Enforces hard anti-tamper meta-invariants (SPEC_TAMPERED),
 * mirroring app/desktop/internal/desktopui/designspec/spec.go.
 */
export function validateDesignSpec(laws, scenesDoc) {
  const fail = (reason) => {
    const err = new Error(`SPEC_TAMPERED: ${reason}`);
    err.code = "SPEC_TAMPERED";
    throw err;
  };

  if (laws.version !== 1) fail("laws.toml version must be 1");

  const typo = laws.ios_typography;
  if (!typo || typo.enabled !== true) {
    fail("ios_typography.enabled cannot be disabled");
  }
  if (typeof typo.min_font_size_pt !== "number" || typo.min_font_size_pt < 11.0) {
    fail("ios_typography.min_font_size_pt cannot be lower than Apple HIG 11pt Caption 2 floor");
  }
  if (typo.require_integer_pt !== true) {
    fail("ios_typography.require_integer_pt cannot be disabled");
  }
  if (!Array.isArray(typo.allowed_sizes_pt) || typo.allowed_sizes_pt.length === 0) {
    fail("ios_typography.allowed_sizes_pt cannot be empty");
  }
  for (const size of typo.allowed_sizes_pt) {
    if (typeof size !== "number" || !Number.isInteger(size) || !LEGAL_APPLE_HIG_SIZES.has(size)) {
      fail(`ios_typography.allowed_sizes_pt contains non-HIG size: ${size}`);
    }
  }
  if (typeof typo.min_close_button_hit_pt !== "number" || typo.min_close_button_hit_pt < 44.0) {
    fail("ios_typography.min_close_button_hit_pt cannot be lower than Apple HIG 44pt tap target");
  }
  if (!Array.isArray(typo.scoped_files) || typo.scoped_files.length === 0) {
    fail("ios_typography.scoped_files cannot be empty");
  }

  const pixel = laws.pixel;
  if (!pixel || pixel.enabled !== true) {
    fail("pixel.enabled cannot be disabled");
  }
  if (pixel.contrast_enabled !== true || typeof pixel.min_contrast_ratio !== "number" || pixel.min_contrast_ratio < 3.0) {
    fail("pixel.min_contrast_ratio cannot be disabled or lowered below 3.0");
  }
  if (pixel.edge_bleed_enabled !== true) {
    fail("pixel.edge_bleed_enabled cannot be disabled");
  }
  if (typeof pixel.non_blank_min_stddev !== "number" || pixel.non_blank_min_stddev < 5.0) {
    fail("pixel.non_blank_min_stddev cannot be lowered below 5.0");
  }

  const scenes = scenesDoc?.scenes;
  if (!Array.isArray(scenes) || scenes.length === 0) {
    fail("scenes.toml must register at least one scene");
  }

  const sheetKb = laws.sheet_keyboard;
  if (!sheetKb || sheetKb.enabled !== true) {
    fail("sheet_keyboard.enabled cannot be disabled");
  }
  if (sheetKb.require_fullscreen_on_keyboard !== true) {
    fail("sheet_keyboard.require_fullscreen_on_keyboard cannot be disabled");
  }
  if (typeof sheetKb.android_sheet_file !== "string" || !sheetKb.android_sheet_file.trim()) {
    fail("sheet_keyboard.android_sheet_file cannot be empty");
  }
  if (sheetKb.ios_require_large_detent !== true) {
    fail("sheet_keyboard.ios_require_large_detent cannot be disabled");
  }
  if (typeof sheetKb.max_expanded_top_ratio !== "number" || sheetKb.max_expanded_top_ratio > 0.15 || sheetKb.max_expanded_top_ratio <= 0) {
    fail("sheet_keyboard.max_expanded_top_ratio must be in (0, 0.15]");
  }
  if (typeof sheetKb.surface_match_rgb_threshold !== "number" || sheetKb.surface_match_rgb_threshold > 36 || sheetKb.surface_match_rgb_threshold < 8) {
    fail("sheet_keyboard.surface_match_rgb_threshold must be in [8, 36]");
  }
  if (sheetKb.require_primary_input_fullscreen !== true) {
    fail("sheet_keyboard.require_primary_input_fullscreen cannot be disabled");
  }
  if (!Array.isArray(sheetKb.primary_input_sheet_files) || sheetKb.primary_input_sheet_files.length === 0) {
    fail("sheet_keyboard.primary_input_sheet_files cannot be empty");
  }

  const pages = laws.settings_interaction?.developer_pages;
  if (!Array.isArray(pages) || !pages.includes("src/screens/settings/ios/DeveloperPage.tsx") ||
      !pages.includes("src/screens/settings/android/DeveloperSection.tsx")) {
    fail("settings_interaction must cover both Developer Options pages");
  }
}

export function loadDesignSpec(expoRoot) {
  const laws = parseToml(readFileSync(resolve(expoRoot, "designspec/laws.toml"), "utf8"));
  const scenesDoc = parseToml(readFileSync(resolve(expoRoot, "designspec/scenes.toml"), "utf8"));
  validateDesignSpec(laws, scenesDoc);
  return { laws, scenes: scenesDoc.scenes };
}

/**
 * Fault-injection self-test verifying that SPEC_TAMPERED catches loosened laws.
 */
export function runAntiTamperSelfTest(laws, scenes) {
  const clone = (v) => JSON.parse(JSON.stringify(v));
  const cases = [
    ["disable ios_typography", (l) => { l.ios_typography.enabled = false; }],
    ["lower min_font_size_pt to 10.5", (l) => { l.ios_typography.min_font_size_pt = 10.5; }],
    ["disable require_integer_pt", (l) => { l.ios_typography.require_integer_pt = false; }],
    ["inject non-HIG 13.5pt into allowed_sizes_pt", (l) => { l.ios_typography.allowed_sizes_pt.push(13.5); }],
    ["inject non-HIG 14pt into allowed_sizes_pt", (l) => { l.ios_typography.allowed_sizes_pt.push(14); }],
    ["lower min_close_button_hit_pt to 40", (l) => { l.ios_typography.min_close_button_hit_pt = 40; }],
    ["lower min_contrast_ratio to 2.0", (l) => { l.pixel.min_contrast_ratio = 2.0; }],
    ["disable pixel gate", (l) => { l.pixel.enabled = false; }],
    ["disable sheet_keyboard gate", (l) => { l.sheet_keyboard.enabled = false; }],
    ["disable sheet_keyboard require_fullscreen_on_keyboard", (l) => { l.sheet_keyboard.require_fullscreen_on_keyboard = false; }],
    ["disable sheet_keyboard ios_require_large_detent", (l) => { l.sheet_keyboard.ios_require_large_detent = false; }],
    ["loosen sheet_keyboard max_expanded_top_ratio to 0.35", (l) => { l.sheet_keyboard.max_expanded_top_ratio = 0.35; }],
    ["disable sheet_keyboard require_primary_input_fullscreen", (l) => { l.sheet_keyboard.require_primary_input_fullscreen = false; }],
    ["empty sheet_keyboard primary_input_sheet_files", (l) => { l.sheet_keyboard.primary_input_sheet_files = []; }],
    ["omit a Developer Options page", (l) => { l.settings_interaction.developer_pages.pop(); }],
  ];

  for (const [label, mutate] of cases) {
    const mutated = clone(laws);
    mutate(mutated);
    let caught = false;
    try {
      validateDesignSpec(mutated, { scenes });
    } catch (err) {
      if (err && err.code === "SPEC_TAMPERED") caught = true;
    }
    if (!caught) {
      throw new Error(`Anti-tamper self-test failed to reject: ${label}`);
    }
  }
}
