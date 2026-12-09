#!/usr/bin/env node
// Renders a sticky GitHub PR comment (<!-- unic-ui-preview -->) from manifest.json.

import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { countOverlayItems } from "./seed-overlay.mjs";

function parseArgs(argv) {
  const args = {
    manifest: ".build/ui-preview/out/manifest.json",
    out: ".build/ui-preview/comment.md",
    assetBaseUrl: "",
    artifactUrl: "",
    commitSha: "",
    seedOverlay: "",
  };
  for (let i = 2; i < argv.length; i += 1) {
    const token = argv[i];
    if (token === "--manifest" && argv[i + 1]) args.manifest = argv[++i];
    else if ((token === "--out" || token === "-o") && argv[i + 1]) args.out = argv[++i];
    else if (token === "--asset-base-url" && argv[i + 1]) args.assetBaseUrl = argv[++i].replace(/\/+$/, "");
    else if (token === "--artifact-url" && argv[i + 1]) args.artifactUrl = argv[++i];
    else if (token === "--sha" && argv[i + 1]) args.commitSha = argv[++i];
    else if (token === "--seed-overlay" && argv[i + 1]) args.seedOverlay = argv[++i];
  }
  return args;
}

function escapeMd(s) {
  return String(s || "").replace(/[<>|]/g, " ");
}

function formatCustomSeedLines(seedOverlayDoc) {
  const overlay = seedOverlayDoc?.overlay;
  if (!overlay) return [];
  const items = [];
  for (const e of overlay.entries || []) {
    items.push(`- 历史记录 \`${escapeMd(e.id)}\` (${escapeMd(e.kind || "text")}): \`${escapeMd(JSON.stringify(e.title || "").slice(0, 80))}\``);
  }
  for (const q of overlay.quickEntries || []) {
    items.push(`- Quick Panel \`${escapeMd(q.ID)}\` (${escapeMd(q.Kind || "文本")}): \`${escapeMd(JSON.stringify(q.Title || "").slice(0, 80))}\``);
  }
  for (const t of overlay.tags || []) {
    items.push(`- 标签 \`${escapeMd(t.name)}\` (${escapeMd(t.color || "blue")})`);
  }
  for (const d of overlay.devices || []) {
    items.push(`- 设备 \`${escapeMd(d.name)}\` (${escapeMd(d.os || "unknown")}, ${d.online ? "在线" : "离线"})`);
  }
  for (const c of overlay.channels || []) {
    items.push(`- 外部通道 \`${escapeMd(c.name)}\``);
  }
  for (const p of overlay.pending || []) {
    items.push(`- 待审批设备 \`${escapeMd(p.name)}\``);
  }
  for (const c of overlay.candidates || []) {
    items.push(`- 候选设备 \`${escapeMd(c.name)}\``);
  }
  return items;
}

export function renderComment(manifest, opts = {}) {
  const lines = [];
  const shortSha = (opts.commitSha || "").slice(0, 7);
  const customSeedDoc = opts.seedOverlayDoc || null;
  const customSeedCount = customSeedDoc?.overlay ? countOverlayItems(customSeedDoc.overlay) : 0;

  lines.push("<!-- unic-ui-preview -->");
  lines.push("## 🎬 AI UI 自动录屏预览");
  lines.push("");
  lines.push(`> ${escapeMd(manifest.summary)}`);
  lines.push("");

  const isFallback = String(manifest.source || "").startsWith("fallback");
  const engineBadge = isFallback ? `🟡 \`${manifest.source}\`` : `🟢 \`${manifest.source}\` (\`${manifest.model}\`)`;
  const allSteps = (manifest.scenarios || []).flatMap((sc) => sc.steps || []);
  const okSteps = allSteps.filter((s) => s.status === "ok").length;
  const seedBadge =
    customSeedCount > 0
      ? `30 天合成业务数据 + 🧪 AI 定制样本（${customSeedCount} 条）`
      : "30 天合成业务数据";
  const metaParts = [
    `**规划引擎**: ${engineBadge}`,
    `**数据基线**: ${seedBadge}`,
  ];
  if (allSteps.length > 0) {
    const stepBadge = okSteps === allSteps.length ? `✅ ${okSteps}/${allSteps.length}` : `⚠️ ${okSteps}/${allSteps.length}`;
    metaParts.push(`**步骤命中**: ${stepBadge}`);
  }
  if (shortSha) metaParts.push(`**提交**: \`${shortSha}\``);
  if (opts.artifactUrl) metaParts.push(`[📦 下载全部原始素材](${opts.artifactUrl})`);
  lines.push(metaParts.join(" · "));
  lines.push("");
  if (isFallback) {
    lines.push("> 🟡 本次规划触发了规则降级（未走 LLM），若持续出现请检查 CI `CODEX_API_ENDPOINT` / `CODEX_API_KEY` 配置。");
    lines.push("");
  }
  if (customSeedCount > 0) {
    lines.push(
      `> 🧪 **已实时注入 PR 专属合成样本**（${escapeMd(customSeedDoc.reason || "补齐本次 PR 所需边界场景")}）。PR 已标记 \`ui-preview:custom-seed\`，合并后将由每周定时工作流汇总沉淀至业务基线数据。`,
    );
    const seedItems = formatCustomSeedLines(customSeedDoc);
    if (seedItems.length > 0) {
      lines.push("");
      lines.push("<details>");
      lines.push(`<summary>🧪 查看本次注入的 ${customSeedCount} 条定制样本</summary>`);
      lines.push("");
      lines.push(...seedItems);
      lines.push("");
      lines.push("</details>");
    }
    lines.push("");
  }

  if (Array.isArray(manifest.impactedAreas) && manifest.impactedAreas.length > 0) {
    lines.push("### 🎯 AI 识别的受影响界面");
    lines.push("");
    for (const area of manifest.impactedAreas) {
      lines.push(`- **${escapeMd(area.surface)}**：${escapeMd(area.reason)}`);
    }
    lines.push("");
  }

  if (Array.isArray(manifest.reviewHints) && manifest.reviewHints.length > 0) {
    lines.push("### 👀 Owner 品味检查点");
    lines.push("");
    for (const hint of manifest.reviewHints) {
      lines.push(`- [ ] ${escapeMd(hint)}`);
    }
    lines.push("");
  }

  if (manifest.coverage === "unsupported" || !Array.isArray(manifest.scenarios) || manifest.scenarios.length === 0) {
    lines.push("### ⏭️ 已跳过自动录屏（避免展示无关画面）");
    lines.push("");
    lines.push(
      `> ${escapeMd(manifest.unsupportedReason || "本次改动超出当前离线 unic-desktop-demo 预览宿主覆盖范围，未强行录制无关页面。")}`,
    );
    lines.push("");
    lines.push("---");
    lines.push("如需将该页面纳入自动录屏覆盖，可在 `app/desktop/internal/desktopdemo` 补充对应预览入口与合成样本。");
    return `${lines.join("\n")}\n`;
  }

  for (const sc of manifest.scenarios || []) {
    const scaleLabel = sc.pixelScale >= 1.5 ? `${sc.pixelScale.toFixed(0)}x` : "1x";
    const failedSteps = (sc.steps || []).filter((st) => st.status === "failed" || st.status === "warn");
    lines.push(`### 🎥 ${escapeMd(sc.title)}`);
    lines.push(
      `页面: \`${sc.page}\` · 主题: \`${sc.theme}\` · 视口: \`${sc.width}×${sc.height}\` (${scaleLabel}) · 时长: \`${Number(sc.durationSec || 0).toFixed(1)}s\``,
    );
    lines.push("");
    if (failedSteps.length > 0) {
      lines.push(`> ⚠️ 注意：本场景有 ${failedSteps.length} 步未能严格命中目标控件，已跳过误点以避免展示无关画面。`);
      lines.push("");
    }

    if (opts.assetBaseUrl) {
      if (sc.gif) {
        const gifUrl = `${opts.assetBaseUrl}/${encodeURIComponent(sc.gif)}`;
        const mp4Url = sc.mp4 ? `${opts.assetBaseUrl}/${encodeURIComponent(sc.mp4)}` : "";
        lines.push(`![${escapeMd(sc.title)} 动图预览](${gifUrl})`);
        lines.push("");
        if (mp4Url) {
          lines.push(`▶️ [查看高清 MP4 原片 (${sc.mp4})](${mp4Url})`);
          lines.push("");
        }
      }
      if (Array.isArray(sc.screenshots) && sc.screenshots.length > 0) {
        lines.push("<details>");
        lines.push(`<summary>📸 关键帧截图（${sc.screenshots.length} 张，点击展开）</summary>`);
        lines.push("");
        for (const shot of sc.screenshots) {
          const pngUrl = `${opts.assetBaseUrl}/${encodeURIComponent(shot.file)}`;
          lines.push(`**${escapeMd(shot.caption || shot.name)}** (\`${shot.width}×${shot.height}\`)`);
          lines.push("");
          lines.push(`![${escapeMd(shot.caption || shot.name)}](${pngUrl})`);
          lines.push("");
        }
        lines.push("</details>");
        lines.push("");
      }
    } else {
      lines.push(
        `> 本次运行未启用素材分支直链（例如 fork PR），请在上方 Actions Artifact 中下载 \`${sc.mp4}\` 与截图。`,
      );
      lines.push("");
    }

    if (Array.isArray(sc.steps) && sc.steps.length > 0) {
      lines.push("<details>");
      lines.push(`<summary>🧭 交互步骤轨迹（${sc.steps.length} 步）</summary>`);
      lines.push("");
      lines.push("| # | 动作 | 目标 | 说明 | 状态 |");
      lines.push("|---|---|---|---|---|");
      sc.steps.forEach((st, i) => {
        const icon = st.status === "ok" ? "✅" : st.status === "failed" ? "❌" : st.status === "skipped" ? "⏭️" : "⚠️";
        lines.push(
          `| ${i + 1} | \`${st.action}\` | ${escapeMd(st.target || "-")} | ${escapeMd(st.caption || "-")} | ${icon} |`,
        );
      });
      lines.push("");
      lines.push("</details>");
      lines.push("");
    }
  }

  lines.push("---");
  lines.push(
    "💬 **发现不好看或不顺手的地方？** 直接在 PR 里回复一句品味反馈（例如「深色模式下搜索框边框太暗」），Agent 可将其固化为新的 UI 规范与回归测试。",
  );
  return `${lines.join("\n")}\n`;
}

function isDirectRun() {
  return process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
}

if (isDirectRun()) {
  const args = parseArgs(process.argv);
  const manifest = JSON.parse(readFileSync(resolve(args.manifest), "utf8"));
  let seedOverlayDoc = null;
  if (args.seedOverlay && existsSync(resolve(args.seedOverlay))) {
    try {
      seedOverlayDoc = JSON.parse(readFileSync(resolve(args.seedOverlay), "utf8"));
    } catch (err) {
      console.warn(`[render-comment] ignoring unreadable seed overlay ${args.seedOverlay}: ${err.message}`);
    }
  }
  const body = renderComment(manifest, { ...args, seedOverlayDoc });
  writeFileSync(resolve(args.out), body, "utf8");
  console.log(`[render-comment] wrote ${body.length} bytes to ${resolve(args.out)}`);
}
