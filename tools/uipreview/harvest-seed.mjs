#!/usr/bin/env node
// Merges downloaded PR-specific seed-overlay.json files into
// tools/uipreview/fixtures/baseline.json (under edgeCases) for the weekly
// seed-harvest PR workflow.

import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { countOverlayItems, sanitizeSeedOverlay } from "./seed-overlay.mjs";

const __dirname = dirname(fileURLToPath(import.meta.url));
const DEFAULT_BASELINE_PATH = resolve(__dirname, "fixtures/baseline.json");

function parseArgs(argv) {
  const args = {
    baseline: DEFAULT_BASELINE_PATH,
    overlaysDir: "",
    outSummary: "",
    outResult: "",
    dryRun: false,
  };
  for (let i = 2; i < argv.length; i += 1) {
    const token = argv[i];
    if (token === "--baseline" && argv[i + 1]) args.baseline = resolve(argv[++i]);
    else if (token === "--overlays-dir" && argv[i + 1]) args.overlaysDir = resolve(argv[++i]);
    else if (token === "--out-summary" && argv[i + 1]) args.outSummary = resolve(argv[++i]);
    else if (token === "--out-result" && argv[i + 1]) args.outResult = resolve(argv[++i]);
    else if (token === "--dry-run") args.dryRun = true;
  }
  return args;
}

function collectExistingIds(baseline) {
  const sets = {
    entries: new Set((baseline.featured || []).map((e) => e.id).filter(Boolean)),
    quickEntries: new Set((baseline.quickEntries || []).map((q) => q.ID).filter(Boolean)),
    tags: new Set((baseline.tags || []).map((t) => t.id).filter(Boolean)),
    devices: new Set(),
    syncChannels: new Set(),
    channels: new Set(),
    pending: new Set(),
    candidates: new Set(),
  };
  for (const edge of baseline.edgeCases || []) {
    for (const e of edge.entries || []) if (e.id) sets.entries.add(e.id);
    for (const q of edge.quickEntries || []) if (q.ID) sets.quickEntries.add(q.ID);
    for (const t of edge.tags || []) if (t.id) sets.tags.add(t.id);
    for (const d of edge.devices || []) if (d.id) sets.devices.add(d.id);
    for (const s of edge.syncChannels || []) if (s.id) sets.syncChannels.add(s.id);
    for (const c of edge.channels || []) if (c.id) sets.channels.add(c.id);
    for (const p of edge.pending || []) if (p.id) sets.pending.add(p.id);
    for (const c of edge.candidates || []) if (c.id) sets.candidates.add(c.id);
  }
  return sets;
}

function ensureUniqueId(rawId, usedSet, prefix) {
  let candidate = rawId;
  if (usedSet.has(candidate)) {
    candidate = `${prefix}-${rawId}`.slice(0, 48);
  }
  let n = 2;
  while (usedSet.has(candidate)) {
    candidate = `${prefix}-${rawId}-${n}`.slice(0, 48);
    n += 1;
  }
  usedSet.add(candidate);
  return candidate;
}

function extractPrNumber(doc, fileName) {
  const fromDoc = Number.parseInt(String(doc?.prNumber ?? ""), 10);
  if (Number.isFinite(fromDoc) && fromDoc > 0) return fromDoc;
  const match = basename(fileName).match(/pr-(\d+)/i);
  if (match) {
    const parsed = Number.parseInt(match[1], 10);
    if (Number.isFinite(parsed) && parsed > 0) return parsed;
  }
  return null;
}

export function harvestOverlaysIntoBaseline(baseline, overlayInputs) {
  const nextBaseline = JSON.parse(JSON.stringify(baseline));
  if (!Array.isArray(nextBaseline.edgeCases)) {
    nextBaseline.edgeCases = [];
  }

  const existingEdgeIds = new Set(nextBaseline.edgeCases.map((e) => e.id).filter(Boolean));
  const existingPrNums = new Set(nextBaseline.edgeCases.map((e) => e.prNumber).filter(Boolean));
  const usedIds = collectExistingIds(nextBaseline);

  const harvested = [];
  const skipped = [];

  const sortedInputs = [...overlayInputs].sort((a, b) => (a.prNumber || 0) - (b.prNumber || 0));

  for (const input of sortedInputs) {
    const prNumber = input.prNumber;
    const edgeId = prNumber ? `pr-${prNumber}` : `custom-${input.name}`;
    if (existingEdgeIds.has(edgeId) || (prNumber && existingPrNums.has(prNumber))) {
      skipped.push({ prNumber, id: edgeId, reason: "already-in-baseline" });
      continue;
    }

    const sanitized = sanitizeSeedOverlay(input.doc?.overlay ?? input.doc);
    if (!sanitized) {
      skipped.push({ prNumber, id: edgeId, reason: "empty-or-invalid-overlay" });
      continue;
    }

    const prefix = prNumber ? `pr${prNumber}` : "custom";
    const edgeRecord = {
      id: edgeId,
      ...(prNumber ? { prNumber } : {}),
      ...(input.doc?.prTitle ? { prTitle: String(input.doc.prTitle).slice(0, 120) } : {}),
      reason: String(input.doc?.reason || sanitized.reason || input.doc?.summary || "PR-specific UI preview edge case").slice(0, 240),
    };

    if (Array.isArray(sanitized.entries) && sanitized.entries.length > 0) {
      edgeRecord.entries = sanitized.entries.map((e) => ({
        ...e,
        id: ensureUniqueId(e.id, usedIds.entries, prefix),
      }));
    }
    if (Array.isArray(sanitized.quickEntries) && sanitized.quickEntries.length > 0) {
      edgeRecord.quickEntries = sanitized.quickEntries.map((q) => ({
        ...q,
        ID: ensureUniqueId(q.ID, usedIds.quickEntries, prefix),
      }));
    }
    if (Array.isArray(sanitized.tags) && sanitized.tags.length > 0) {
      const uniqueTags = [];
      for (const t of sanitized.tags) {
        if (!usedIds.tags.has(t.id)) {
          usedIds.tags.add(t.id);
          uniqueTags.push(t);
        }
      }
      if (uniqueTags.length > 0) edgeRecord.tags = uniqueTags;
    }
    for (const key of ["devices", "syncChannels", "channels", "pending", "candidates"]) {
      if (Array.isArray(sanitized[key]) && sanitized[key].length > 0) {
        edgeRecord[key] = sanitized[key].map((item) => ({
          ...item,
          id: ensureUniqueId(item.id, usedIds[key], prefix),
        }));
      }
    }

    const itemCount = countOverlayItems(edgeRecord);
    if (itemCount === 0) {
      skipped.push({ prNumber, id: edgeId, reason: "all-items-deduplicated" });
      continue;
    }

    nextBaseline.edgeCases.push(edgeRecord);
    existingEdgeIds.add(edgeId);
    if (prNumber) existingPrNums.add(prNumber);
    harvested.push({
      prNumber,
      prTitle: edgeRecord.prTitle || "",
      id: edgeId,
      itemCount,
      reason: edgeRecord.reason,
      sections: ["entries", "quickEntries", "tags", "devices", "syncChannels", "channels", "pending", "candidates"].filter(
        (k) => Array.isArray(edgeRecord[k]) && edgeRecord[k].length > 0,
      ),
    });
  }

  return { baseline: nextBaseline, harvested, skipped };
}

export function renderHarvestSummary(harvested, skipped) {
  const lines = [
    "## 🌱 AI UI Preview 定制假数据周度沉淀",
    "",
    `本次共汇总 **${harvested.length}** 个已合并 PR 的定制合成样本，已归入 \`tools/uipreview/fixtures/baseline.json\` 的 \`edgeCases\` 分组，供后续所有 PR 预览与回归测试复用。`,
    "",
    "### 收割清单",
    "",
    "| 源 PR | 注入域 | 条目数 | 场景说明 |",
    "|---|---|---|---|",
  ];
  for (const item of harvested) {
    const prRef = item.prNumber ? `#${item.prNumber}` : item.id;
    const titleSuffix = item.prTitle ? ` (${item.prTitle.replace(/\|/g, " ")})` : "";
    lines.push(
      `| ${prRef}${titleSuffix} | \`${item.sections.join(", ")}\` | ${item.itemCount} | ${item.reason.replace(/\|/g, " ")} |`,
    );
  }
  if (skipped.length > 0) {
    lines.push("");
    lines.push(`<details><summary>跳过 ${skipped.length} 条记录</summary>`);
    lines.push("");
    for (const s of skipped) {
      lines.push(`- ${s.prNumber ? `#${s.prNumber}` : s.id}: \`${s.reason}\``);
    }
    lines.push("");
    lines.push("</details>");
  }
  lines.push("");
  lines.push("### 评审检查点");
  lines.push("- [ ] 确认新增样本均为纯合成数据，不含敏感信息或真实凭据。");
  lines.push("- [ ] 确认样本具有长期 UI 回归价值，不会导致基线列表过度膨胀。");
  return `${lines.join("\n")}\n`;
}

function isDirectRun() {
  return process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
}

if (isDirectRun()) {
  const args = parseArgs(process.argv);
  if (!args.overlaysDir || !existsSync(args.overlaysDir)) {
    console.error("[harvest-seed] --overlays-dir is required and must exist");
    process.exit(1);
  }

  const baseline = JSON.parse(readFileSync(args.baseline, "utf8"));
  const files = readdirSync(args.overlaysDir)
    .filter((f) => f.endsWith(".json"))
    .sort();

  const overlayInputs = [];
  for (const file of files) {
    const fullPath = join(args.overlaysDir, file);
    try {
      const doc = JSON.parse(readFileSync(fullPath, "utf8"));
      overlayInputs.push({
        name: basename(file, ".json"),
        prNumber: extractPrNumber(doc, file),
        doc,
      });
    } catch (err) {
      console.warn(`[harvest-seed] skipping unreadable overlay ${file}: ${err.message}`);
    }
  }

  const { baseline: updated, harvested, skipped } = harvestOverlaysIntoBaseline(baseline, overlayInputs);

  if (!args.dryRun && harvested.length > 0) {
    writeFileSync(args.baseline, `${JSON.stringify(updated, null, 2)}\n`, "utf8");
  }
  if (args.outSummary) {
    mkdirSync(dirname(args.outSummary), { recursive: true });
    writeFileSync(args.outSummary, renderHarvestSummary(harvested, skipped), "utf8");
  }
  if (args.outResult) {
    mkdirSync(dirname(args.outResult), { recursive: true });
    writeFileSync(args.outResult, `${JSON.stringify({ harvested, skipped }, null, 2)}\n`, "utf8");
  }

  console.log(
    `[harvest-seed] harvested=${harvested.length}, skipped=${skipped.length}${args.dryRun ? " (dry-run)" : ""}`,
  );
}
