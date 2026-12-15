import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import {
  applySeedOverlay,
  countOverlayItems,
  sanitizeSeedOverlay,
  summarizeSeedForPrompt,
} from "./seed-overlay.mjs";
import { buildSeedFromBaseline } from "./seed.mjs";
import { harvestOverlaysIntoBaseline, renderHarvestSummary } from "./harvest-seed.mjs";
import { renderComment } from "./render-comment.mjs";

const __dirname = dirname(fileURLToPath(import.meta.url));
const baselinePath = resolve(__dirname, "fixtures/baseline.json");

test("baseline.json builds deterministic 30-day seed", () => {
  const baseline = JSON.parse(readFileSync(baselinePath, "utf8"));
  const seed = buildSeedFromBaseline(baseline, 30);

  assert.equal(seed.deviceName, "MacBook Pro · 设计评审机");
  assert.equal(seed.selected, "sprint-review");
  assert.equal(seed.layout, "list");
  assert.ok(seed.entries.length >= 40, `expected >= 40 entries, got ${seed.entries.length}`);
  assert.deepEqual(seed.quickEntries.slice(-baseline.quickEntries.length), baseline.quickEntries);
  assert.deepEqual(seed.tags.slice(0, baseline.tags.length), baseline.tags);
  assert.deepEqual(seed, buildSeedFromBaseline(baseline, 30));
});

test("sanitizeSeedOverlay preserves leading blank lines and CRLF in titles and text", () => {
  const raw = {
    reason: "复现前导空行与 CRLF 换行标题单行规范化",
    entries: [
      {
        id: "leading-blank-crlf",
        title: "\r\n   \n  Q4 发布说明\r\n第二行副标题  ",
        text: "\r\n   \n  Q4 发布说明\r\n第二行副标题\n\n正文保持多行格式。",
        kind: "text",
        tags: ["工作"],
      },
    ],
    quickEntries: [
      {
        ID: "qp-crlf",
        Title: "  \n带空行的快捷条目\r\n第二行",
        Text: "  \n带空行的快捷条目\r\n第二行",
        Kind: "文本",
      },
    ],
    devices: [
      {
        id: "local", // must be rejected
        name: "Should Ignore Local",
      },
      {
        id: "linux-offline",
        name: "离线测试机",
        os: "linux",
        online: false,
        bindings: [{ id: "b1", state: "approved", connection: "relay", lastError: "dial timeout", latencyMs: 320 }],
      },
    ],
  };

  const sanitized = sanitizeSeedOverlay(raw);
  assert.ok(sanitized);
  assert.equal(countOverlayItems(sanitized), 3);
  assert.equal(sanitized.entries[0].title, "\r\n   \n  Q4 发布说明\r\n第二行副标题  ");
  assert.equal(sanitized.entries[0].text, "\r\n   \n  Q4 发布说明\r\n第二行副标题\n\n正文保持多行格式。");
  assert.equal(sanitized.quickEntries[0].Title, "  \n带空行的快捷条目\r\n第二行");
  assert.equal(sanitized.devices.length, 1);
  assert.equal(sanitized.devices[0].id, "linux-offline");
});

test("applySeedOverlay prepends entries and selects first custom entry by default", () => {
  const baseline = JSON.parse(readFileSync(baselinePath, "utf8"));
  const baseSeed = buildSeedFromBaseline(baseline, 30);
  const overlay = sanitizeSeedOverlay({
    entries: [
      {
        id: "pr2848-crlf",
        title: "\n\n  多行标题测试\r\n次行",
        text: "\n\n  多行标题测试\r\n次行\n正文第三行",
      },
    ],
  });

  const merged = applySeedOverlay(baseSeed, overlay);
  assert.equal(merged.entries[0].id, "pr2848-crlf");
  assert.equal(merged.selected, "pr2848-crlf");
  assert.equal(merged.entries.length, baseSeed.entries.length + 1);
  assert.match(summarizeSeedForPrompt(merged), /pr2848-crlf/);
});

test("harvestOverlaysIntoBaseline merges, deduplicates, and resolves ID collisions", () => {
  const existingEdge = {
    id: "pr-2800",
    prNumber: 2800,
    quickEntries: [{ ID: "harvested-quick", Title: "Previously harvested sample" }],
  };
  const baseline = {
    selected: "sprint-review",
    featured: [{ id: "sprint-review", title: "Sprint review" }],
    quickEntries: [{ ID: "base-quick", Title: "Curated sample" }],
    tags: [{ id: "工作", name: "工作", color: "blue" }],
    edgeCases: [existingEdge],
  };
  const inputs = [
    {
      name: "pr-2848",
      prNumber: 2848,
      doc: {
        prNumber: 2848,
        prTitle: "fix(desktop): flatten line breaks in single-line history titles",
        reason: "复现前导空行与 CRLF 标题",
        overlay: {
          entries: [
            {
              id: "sprint-review", // collides with featured
              title: "\n  前导空行标题\r\n第二行",
              text: "\n  前导空行标题\r\n第二行\n正文",
            },
          ],
          quickEntries: [{ ID: "harvested-quick", Title: "New sample" }],
          tags: [
            { id: "工作", name: "工作", color: "blue" }, // already in baseline.tags -> deduped
            { id: "回归", name: "回归", color: "red" },
          ],
        },
      },
    },
  ];

  const first = harvestOverlaysIntoBaseline(baseline, inputs);
  assert.equal(first.harvested.length, 1);
  assert.equal(first.baseline.edgeCases.length, 2);
  const [preservedEdge, newEdge] = first.baseline.edgeCases;
  assert.deepEqual(preservedEdge, existingEdge);
  assert.equal(newEdge.id, "pr-2848");
  assert.equal(newEdge.entries[0].id, "pr2848-sprint-review");
  assert.deepEqual(newEdge.tags.map((tag) => tag.id), ["回归"]);

  // Re-running with the same PR skips it cleanly.
  const second = harvestOverlaysIntoBaseline(first.baseline, inputs);
  assert.equal(second.harvested.length, 0);
  assert.equal(second.skipped.length, 1);
  assert.equal(second.skipped[0].reason, "already-in-baseline");

  // Building a 30-day seed from the harvested baseline includes edgeCases without hijacking default selection.
  const rebuilt = buildSeedFromBaseline(first.baseline, 30);
  assert.equal(rebuilt.selected, "sprint-review");
  assert.ok(rebuilt.entries.some((e) => e.id === "pr2848-sprint-review"));
  assert.deepEqual(rebuilt.quickEntries.map((entry) => entry.ID), [
    "pr2848-harvested-quick",
    "harvested-quick",
    "base-quick",
  ]);

  const summary = renderHarvestSummary(first.harvested, first.skipped);
  assert.match(summary, /#2848/);
  assert.match(summary, /复现前导空行与 CRLF 标题/);
});

test("renderComment displays custom seed badge and details when overlay is provided", () => {
  const manifest = {
    source: "llm-grounded",
    model: "gpt-6-luna",
    coverage: "supported",
    summary: "单行标题折叠换行",
    impactedAreas: [{ surface: "history", reason: "标题规范化" }],
    reviewHints: ["观察前导空行标题"],
    scenarios: [],
  };
  const seedOverlayDoc = {
    reason: "复现前导空行与 CRLF 标题",
    overlay: {
      entries: [{ id: "crlf-title", title: "\n  前导空行标题", text: "\n  前导空行标题", kind: "text" }],
    },
  };

  const withOverlay = renderComment(manifest, { seedOverlayDoc });
  assert.match(withOverlay, /AI 定制样本（1 条）/);
  assert.match(withOverlay, /ui-preview:custom-seed/);
  assert.match(withOverlay, /crlf-title/);

  const withoutOverlay = renderComment(manifest, {});
  assert.doesNotMatch(withoutOverlay, /AI 定制样本/);
});
