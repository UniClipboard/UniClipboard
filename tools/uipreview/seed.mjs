#!/usr/bin/env node
// Generates 30 days of deterministic, realistic synthetic clipboard data
// for unic-desktop-demo (-seed) during AI UI Preview runs.
// Reads structured baseline data from tools/uipreview/fixtures/baseline.json
// (including harvested PR regression edgeCases) and optionally applies a
// runtime PR-specific overlay (--overlay).

import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { applySeedOverlay, sanitizeSeedOverlay } from "./seed-overlay.mjs";

const __dirname = dirname(fileURLToPath(import.meta.url));
const DEFAULT_BASELINE_PATH = resolve(__dirname, "fixtures/baseline.json");

function parseArgs(argv) {
  const args = {
    out: ".build/ui-preview/seed.json",
    days: 30,
    baseline: DEFAULT_BASELINE_PATH,
    overlay: "",
  };
  for (let i = 2; i < argv.length; i += 1) {
    const token = argv[i];
    if ((token === "--out" || token === "-o") && argv[i + 1]) {
      args.out = argv[++i];
    } else if (token === "--days" && argv[i + 1]) {
      args.days = Math.max(7, Math.min(90, Number.parseInt(argv[++i], 10) || 30));
    } else if (token === "--baseline" && argv[i + 1]) {
      args.baseline = resolve(argv[++i]);
    } else if (token === "--overlay" && argv[i + 1]) {
      args.overlay = resolve(argv[++i]);
    }
  }
  return args;
}

export function formatDayLabel(daysAgo, hour, minute) {
  const hh = String(hour).padStart(2, "0");
  const mm = String(minute).padStart(2, "0");
  if (daysAgo === 0) return `今天 ${hh}:${mm}`;
  if (daysAgo === 1) return `昨天 ${hh}:${mm}`;
  if (daysAgo === 2) return `前天 ${hh}:${mm}`;
  return `${daysAgo} 天前 ${hh}:${mm}`;
}

function materializeFeaturedEntry(raw) {
  const date = raw.date || formatDayLabel(Number(raw.daysAgo) || 0, Number(raw.hour) || 10, Number(raw.minute) || 0);
  return {
    id: raw.id,
    title: raw.title,
    text: raw.text,
    source: raw.source,
    date,
    size: raw.size,
    sourceAppName: raw.sourceAppName,
    sourceAppId: raw.sourceAppId,
    sourceAppIcon: raw.sourceAppIcon,
    kind: raw.kind,
    tags: Array.isArray(raw.tags) ? [...raw.tags] : [],
    pinned: Boolean(raw.pinned),
  };
}

export function buildSeedFromBaseline(baseline, days = 30) {
  const featured = (Array.isArray(baseline.featured) ? baseline.featured : []).map(materializeFeaturedEntry);
  const rollingTemplates = Array.isArray(baseline.rollingTemplates) ? baseline.rollingTemplates : [];

  const entries = [...featured];
  if (rollingTemplates.length > 0) {
    for (let day = 2; day < days; day += 1) {
      const countForDay = day < 7 ? 2 : 1;
      for (let slot = 0; slot < countForDay; slot += 1) {
        const tpl = rollingTemplates[(day * 3 + slot) % rollingTemplates.length];
        const hour = 18 - slot * 5 - (day % 3);
        const minute = (day * 17 + slot * 23) % 60;
        const size =
          tpl.kind === "code"
            ? "YAML · 5 行"
            : tpl.kind === "image"
              ? "1600 × 1000 · PNG · 264 KB"
              : tpl.kind === "file"
                ? "2 个文件 · 4.2 MB"
                : `${tpl.text.length} 个字符`;
        entries.push({
          id: `day-${String(day).padStart(2, "0")}-${slot}`,
          title: `${tpl.title}（D-${day}）`,
          text: tpl.text,
          source: tpl.source,
          date: formatDayLabel(day, Math.max(8, hour), minute),
          size,
          sourceAppName: tpl.app[0],
          sourceAppId: tpl.app[1],
          sourceAppIcon: tpl.app[2],
          kind: tpl.kind,
          tags: [...tpl.tags],
          pinned: false,
        });
      }
    }
  }

  let seed = {
    deviceName: baseline.deviceName || "MacBook Pro · 设计评审机",
    selected: baseline.selected || (featured[0]?.id ?? ""),
    layout: baseline.layout || "list",
    entries,
    tags: Array.isArray(baseline.tags) ? baseline.tags.map((t) => ({ ...t })) : [],
    quickEntries: Array.isArray(baseline.quickEntries) ? baseline.quickEntries.map((q) => ({ ...q })) : [],
  };

  // Merge harvested regression edge cases into the baseline seed.
  // Keep baseline.selected stable so harvested edgeCases enrich the corpus
  // without unexpectedly hijacking default selection.
  const defaultSelected = seed.selected;
  const edgeCases = Array.isArray(baseline.edgeCases) ? baseline.edgeCases : [];
  for (const edge of edgeCases) {
    const sanitized = sanitizeSeedOverlay(edge);
    if (!sanitized) continue;
    // Do not let historical edge cases override layout or default selected item.
    delete sanitized.selected;
    delete sanitized.layout;
    seed = applySeedOverlay(seed, sanitized);
  }
  if (defaultSelected && seed.entries.some((e) => e.id === defaultSelected)) {
    seed.selected = defaultSelected;
  }

  return seed;
}

function isDirectRun() {
  return process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
}

if (isDirectRun()) {
  const args = parseArgs(process.argv);
  const outPath = resolve(args.out);
  mkdirSync(dirname(outPath), { recursive: true });
  const baseline = JSON.parse(readFileSync(args.baseline, "utf8"));
  let seed = buildSeedFromBaseline(baseline, args.days);

  if (args.overlay) {
    const rawOverlayDoc = JSON.parse(readFileSync(args.overlay, "utf8"));
    const sanitized = sanitizeSeedOverlay(rawOverlayDoc?.overlay ?? rawOverlayDoc);
    if (sanitized) {
      seed = applySeedOverlay(seed, sanitized);
    }
  }

  writeFileSync(outPath, `${JSON.stringify(seed, null, 2)}\n`, "utf8");
  console.log(
    `[seed] wrote ${seed.entries.length} history entries (${args.days}d) + ${seed.quickEntries.length} quick entries to ${outPath}`,
  );
}
