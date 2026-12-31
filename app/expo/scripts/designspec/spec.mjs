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
export function validateDesignSpec(laws, scenesDoc, stabilityDoc) {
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

  for (const file of ["../ios/Unic/Transfers.swift", "../ios/Unic/SendPanel.swift"]) {
    if (!typo.scoped_files.includes(file)) fail("Missing native typography scope " + file);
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
  if (!Array.isArray(pages) || !pages.includes("../ios/Unic/Developer.swift") ||
      !pages.includes("src/screens/settings/android/DeveloperSection.tsx")) {
    fail("settings_interaction must cover both Developer Options pages");
  }

  const stab = laws.state_stability;
  if (!stab || stab.enabled !== true) {
    fail("state_stability.enabled cannot be disabled");
  }
  if (typeof stab.max_region_shift_px !== "number" || stab.max_region_shift_px < 0 || stab.max_region_shift_px > 2) {
    fail("state_stability.max_region_shift_px must be in [0, 2]");
  }
  if (typeof stab.max_anchor_edge_shift_px !== "number" || stab.max_anchor_edge_shift_px < 0 || stab.max_anchor_edge_shift_px > 2) {
    fail("state_stability.max_anchor_edge_shift_px must be in [0, 2]");
  }
  if (typeof stab.max_single_row_height_delta_px !== "number" || stab.max_single_row_height_delta_px < 0 || stab.max_single_row_height_delta_px > 2) {
    fail("state_stability.max_single_row_height_delta_px must be in [0, 2]");
  }
  if (typeof stab.surface_rgb_threshold !== "number" || stab.surface_rgb_threshold < 6 || stab.surface_rgb_threshold > 30) {
    fail("state_stability.surface_rgb_threshold must be in [6, 30]");
  }
  if (stab.require_fixed_height_for_dynamic_sheets !== true) {
    fail("state_stability.require_fixed_height_for_dynamic_sheets cannot be disabled");
  }
  const requiredFixedHeightSheets = [
    "src/screens/pairing/PairingNearbySheet.tsx",
    "src/components/ReceiveResultsSheet.tsx",
    "src/screens/SendSheet.tsx",
  ];
  for (const reqFile of requiredFixedHeightSheets) {
    if (!Array.isArray(stab.fixed_height_sheet_files) || !stab.fixed_height_sheet_files.includes(reqFile)) {
      fail(`state_stability.fixed_height_sheet_files must include ${reqFile}`);
    }
  }
  const anchors = stab.fixed_height_sheet_anchors;
  if (!Array.isArray(anchors) ||
      anchors.some(entry => !Array.isArray(entry) || entry.length !== 2 ||
        entry.some(value => typeof value !== "string" || !value)) ||
      !anchors.some(([file, anchor]) => file === "src/screens/DevicesScreen.android.tsx" && anchor === "devices-rename-input")) {
    fail("state_stability.fixed_height_sheet_anchors must include the Android paired device sheet");
  }
  if (stab.require_fixed_nearby_header !== true) {
    fail("state_stability.require_fixed_nearby_header cannot be disabled");
  }
  if (
    !Array.isArray(stab.nearby_header_files) ||
    !stab.nearby_header_files.includes("../ios/Unic/Devices.swift") ||
    !stab.nearby_header_files.includes("src/screens/pairing/NearbyPairingSection.tsx")
  ) {
    fail("state_stability.nearby_header_files must cover both iOS and Android nearby headers");
  }

  const groups = stabilityDoc?.groups;
  if (!Array.isArray(groups) || groups.length < 2) {
    fail("stability.toml must register both iOS and Android stability groups");
  }
  const hasIosGroup = groups.some((g) => g.platform === "ios" && Array.isArray(g.states) && g.states.length >= 2);
  const hasAndroidGroup = groups.some((g) => g.platform === "android" && Array.isArray(g.states) && g.states.length >= 2);
  if (!hasIosGroup || !hasAndroidGroup) {
    fail("stability.toml must include multi-state groups for both ios and android");
  }

  const sheet = laws.android_device_sheet;
  if (sheet?.openings !== 5 || !Number.isInteger(sheet.max_reverse_px) ||
      sheet.max_reverse_px < 0 || sheet.max_reverse_px > 2) {
    fail("android_device_sheet must check five openings with at most 2px reverse travel");
  }

  const swipe = laws.ios_swipe_motion;
  if (!swipe || swipe.enabled !== true) {
    fail("ios_swipe_motion.enabled cannot be disabled");
  }
  if (swipe.row_file !== "../ios/Unic/History.swift") {
    fail("ios_swipe_motion.row_file must target ../ios/Unic/History.swift");
  }
  if (swipe.logic_file !== "../ios/Unic/SwipeRow.swift") {
    fail("ios_swipe_motion.logic_file must target ../ios/Unic/SwipeRow.swift");
  }
  if (swipe.forbid_translucent_pressed_swap !== true) {
    fail("ios_swipe_motion.forbid_translucent_pressed_swap cannot be disabled");
  }
  if (typeof swipe.max_bleed_through_ratio !== "number" || swipe.max_bleed_through_ratio < 0 || swipe.max_bleed_through_ratio > 0.02) {
    fail("ios_swipe_motion.max_bleed_through_ratio must be in [0, 0.02]");
  }
  if (swipe.require_proportional_actions !== true) {
    fail("ios_swipe_motion.require_proportional_actions cannot be disabled");
  }
  if (typeof swipe.min_mid_swipe_secondary_ratio !== "number" || swipe.min_mid_swipe_secondary_ratio < 0.2 || swipe.min_mid_swipe_secondary_ratio > 0.5) {
    fail("ios_swipe_motion.min_mid_swipe_secondary_ratio must be in [0.2, 0.5]");
  }
  if (swipe.require_spring_snap !== true) {
    fail("ios_swipe_motion.require_spring_snap cannot be disabled");
  }
  if (typeof swipe.max_snap_stall_frames !== "number" || swipe.max_snap_stall_frames < 1 || swipe.max_snap_stall_frames > 3) {
    fail("ios_swipe_motion.max_snap_stall_frames must be in [1, 3]");
  }
  if (typeof swipe.max_post_stall_jump_px !== "number" || swipe.max_post_stall_jump_px < 20 || swipe.max_post_stall_jump_px > 80) {
    fail("ios_swipe_motion.max_post_stall_jump_px must be in [20, 80]");
  }
  if (swipe.require_stationary_separator !== true) {
    fail("ios_swipe_motion.require_stationary_separator cannot be disabled");
  }
  if (typeof swipe.max_separator_left_drift_px !== "number" || swipe.max_separator_left_drift_px < 0 || swipe.max_separator_left_drift_px > 3) {
    fail("ios_swipe_motion.max_separator_left_drift_px must be in [0, 3]");
  }

  const refresh = laws.refresh_feedback;
  if (!refresh || refresh.enabled !== true) {
    fail("refresh_feedback.enabled cannot be disabled");
  }
  if (
    typeof refresh.min_feedback_duration_ms !== "number" ||
    refresh.min_feedback_duration_ms < 400 ||
    refresh.min_feedback_duration_ms > 1000
  ) {
    fail("refresh_feedback.min_feedback_duration_ms must be in [400, 1000]");
  }
  if (
    typeof refresh.max_feedback_duration_ms !== "number" ||
    refresh.max_feedback_duration_ms < refresh.min_feedback_duration_ms ||
    refresh.max_feedback_duration_ms > 1500
  ) {
    fail("refresh_feedback.max_feedback_duration_ms must be in [min_feedback_duration_ms, 1500]");
  }
  if (
    typeof refresh.min_video_episode_ms !== "number" ||
    refresh.min_video_episode_ms < 400 ||
    refresh.min_video_episode_ms > 1000
  ) {
    fail("refresh_feedback.min_video_episode_ms must be in [400, 1000]");
  }
  if (!Number.isInteger(refresh.min_rotated_poses) || refresh.min_rotated_poses < 3) {
    fail("refresh_feedback.min_rotated_poses must be at least 3");
  }
  if (
    !Array.isArray(refresh.target_files) ||
    !refresh.target_files.includes("src/screens/pairing/useNearby.ts")
  ) {
    fail("refresh_feedback.target_files must include src/screens/pairing/useNearby.ts");
  }
}

export function loadDesignSpec(expoRoot) {
  const laws = parseToml(readFileSync(resolve(expoRoot, "designspec/laws.toml"), "utf8"));
  const scenesDoc = parseToml(readFileSync(resolve(expoRoot, "designspec/scenes.toml"), "utf8"));
  const stabilityDoc = parseToml(readFileSync(resolve(expoRoot, "designspec/stability.toml"), "utf8"));
  validateDesignSpec(laws, scenesDoc, stabilityDoc);
  return { laws, scenes: scenesDoc.scenes, stabilityGroups: stabilityDoc.groups };
}

/**
 * Fault-injection self-test verifying that SPEC_TAMPERED catches loosened laws.
 */
export function runAntiTamperSelfTest(laws, scenes, stabilityGroups) {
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
    ["disable state_stability gate", (l) => { l.state_stability.enabled = false; }],
    ["loosen state_stability max_region_shift_px to 5", (l) => { l.state_stability.max_region_shift_px = 5; }],
    ["loosen state_stability max_anchor_edge_shift_px to 6", (l) => { l.state_stability.max_anchor_edge_shift_px = 6; }],
    ["loosen state_stability max_single_row_height_delta_px to 8", (l) => { l.state_stability.max_single_row_height_delta_px = 8; }],
    ["disable require_fixed_height_for_dynamic_sheets", (l) => { l.state_stability.require_fixed_height_for_dynamic_sheets = false; }],
    ["drop PairingNearbySheet from fixed_height_sheet_files", (l) => { l.state_stability.fixed_height_sheet_files = l.state_stability.fixed_height_sheet_files.filter((f) => !f.endsWith("PairingNearbySheet.tsx")); }],
    ["drop ReceiveResultsSheet from fixed_height_sheet_files", (l) => { l.state_stability.fixed_height_sheet_files = l.state_stability.fixed_height_sheet_files.filter((f) => !f.endsWith("ReceiveResultsSheet.tsx")); }],
    ["drop SendSheet from fixed_height_sheet_files", (l) => { l.state_stability.fixed_height_sheet_files = l.state_stability.fixed_height_sheet_files.filter((f) => !f.endsWith("SendSheet.tsx")); }],
    ["drop the Android paired device sheet", (laws) => { laws.state_stability.fixed_height_sheet_anchors = []; }],
    ["check only the first opening", (laws) => { laws.android_device_sheet.openings = 1; }],
    ["allow a device sheet reversal", (laws) => { laws.android_device_sheet.max_reverse_px = 3; }],
    ["disable require_fixed_nearby_header", (l) => { l.state_stability.require_fixed_nearby_header = false; }],
    ["drop iOS header from nearby_header_files", (l) => { l.state_stability.nearby_header_files = ["src/screens/pairing/NearbyPairingSection.tsx"]; }],
    ["disable ios_swipe_motion gate", (l) => { l.ios_swipe_motion.enabled = false; }],
    ["disable ios_swipe_motion forbid_translucent_pressed_swap", (l) => { l.ios_swipe_motion.forbid_translucent_pressed_swap = false; }],
    ["loosen ios_swipe_motion max_bleed_through_ratio to 0.2", (l) => { l.ios_swipe_motion.max_bleed_through_ratio = 0.2; }],
    ["disable ios_swipe_motion require_proportional_actions", (l) => { l.ios_swipe_motion.require_proportional_actions = false; }],
    ["lower ios_swipe_motion min_mid_swipe_secondary_ratio to 0.05", (l) => { l.ios_swipe_motion.min_mid_swipe_secondary_ratio = 0.05; }],
    ["disable ios_swipe_motion require_spring_snap", (l) => { l.ios_swipe_motion.require_spring_snap = false; }],
    ["loosen ios_swipe_motion max_snap_stall_frames to 8", (l) => { l.ios_swipe_motion.max_snap_stall_frames = 8; }],
    ["loosen ios_swipe_motion max_post_stall_jump_px to 180", (l) => { l.ios_swipe_motion.max_post_stall_jump_px = 180; }],
    ["disable ios_swipe_motion require_stationary_separator", (l) => { l.ios_swipe_motion.require_stationary_separator = false; }],
    ["loosen ios_swipe_motion max_separator_left_drift_px to 20", (l) => { l.ios_swipe_motion.max_separator_left_drift_px = 20; }],
    ["disable refresh_feedback gate", (l) => { l.refresh_feedback.enabled = false; }],
    ["lower refresh_feedback min_feedback_duration_ms", (l) => { l.refresh_feedback.min_feedback_duration_ms = 399; }],
    ["lower refresh_feedback min_video_episode_ms", (l) => { l.refresh_feedback.min_video_episode_ms = 399; }],
    ["accept two alternating glyph states", (l) => { l.refresh_feedback.min_rotated_poses = 2; }],
    ["drop useNearby.ts from refresh_feedback.target_files", (l) => { l.refresh_feedback.target_files = []; }],
  ];

  for (const [label, mutate] of cases) {
    const mutated = clone(laws);
    mutate(mutated);
    let caught = false;
    try {
      validateDesignSpec(mutated, { scenes }, { groups: stabilityGroups });
    } catch (err) {
      if (err && err.code === "SPEC_TAMPERED") caught = true;
    }
    if (!caught) {
      throw new Error(`Anti-tamper self-test failed to reject: ${label}`);
    }
  }

  // Also ensure deleting stability groups is rejected.
  let emptyGroupsCaught = false;
  try {
    validateDesignSpec(clone(laws), { scenes }, { groups: [] });
  } catch (err) {
    if (err && err.code === "SPEC_TAMPERED") emptyGroupsCaught = true;
  }
  if (!emptyGroupsCaught) {
    throw new Error("Anti-tamper self-test failed to reject empty stability.toml groups");
  }
}
