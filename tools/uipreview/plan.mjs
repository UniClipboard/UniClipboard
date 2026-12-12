#!/usr/bin/env node
// Two-stage Grounded AI UI Preview Planner:
//   Stage 1 (Triage): Reads git diff and decides whether unic-desktop-demo can
//     faithfully render the modified UI (coverage: "supported" | "unsupported")
//     and selects 1-2 target pages/themes.
//   Stage 2 (Grounded Steps): Launches recorder -dump-tree on each target page
//     to capture the REAL accessibility tree, then asks the LLM to pick only
//     real existing nodeId/role/label elements from that tree.

import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import {
  applySeedOverlay,
  countOverlayItems,
  sanitizeSeedOverlay,
  summarizeSeedForPrompt,
} from "./seed-overlay.mjs";

const VALID_PAGES = new Set(["history", "devices", "audit", "plugins", "settings", "quick-panel", "cue", "receive-cue", "stack", "stack-cursor", "transfer-failure"]);
const TRANSFER_FAILURE_TARGET = {
  id: "transfer-failure", page: "transfer-failure", title: "未送达传输的保留与移除",
  goal: "关闭传输浮层并等待 9 秒，重新打开查看未送达记录与底部提示，再手动移除记录",
};
const SEED_OVERLAY_PAGES = new Set(["history", "quick-panel", "devices"]);
const OVERLAY_TARGETS = [
  { page: "cue", title: "动作提示", goal: "观察动作胶囊，悬停检查主次动作和关闭按钮的反馈", hover: "打开链接" },
  { page: "receive-cue", title: "接收进度提示", goal: "检查模拟文件接收中的进度、设备信息和取消按钮" },
  { page: "stack", title: "悬浮 Stack 控制条", goal: "点击下一张，检查当前序号和预览内容随选择更新", click: "下一张" },
  { page: "stack-cursor", title: "悬浮 Stack 光标卡片", goal: "检查堆叠卡片、当前项和猫咪的位置" },
];
const VALID_THEMES = new Set(["light", "dark"]);
const VALID_ACTIONS = new Set(["hover", "click", "type", "key", "observe", "screenshot"]);

function parseArgs(argv) {
  const args = {
    base: "",
    head: "HEAD",
    out: ".build/ui-preview/plan.json",
    recorderBin: "",
    demoBin: "",
    seed: "",
    seedOverlayOut: "",
    prNumber: "",
    maxDiffChars: 14000,
    maxScenarios: Math.max(1, Math.min(10, Number.parseInt(process.env.UI_PREVIEW_MAX_SCENARIOS || "6", 10) || 6)),
    noLlm: false,
  };
  for (let i = 2; i < argv.length; i += 1) {
    const token = argv[i];
    if (token === "--base" && argv[i + 1]) args.base = argv[++i];
    else if (token === "--head" && argv[i + 1]) args.head = argv[++i];
    else if ((token === "--out" || token === "-o") && argv[i + 1]) args.out = argv[++i];
    else if (token === "--recorder-bin" && argv[i + 1]) args.recorderBin = argv[++i];
    else if (token === "--demo-bin" && argv[i + 1]) args.demoBin = argv[++i];
    else if (token === "--seed" && argv[i + 1]) args.seed = argv[++i];
    else if (token === "--seed-overlay-out" && argv[i + 1]) args.seedOverlayOut = argv[++i];
    else if (token === "--pr-number" && argv[i + 1]) args.prNumber = argv[++i];
    else if (token === "--max-diff-chars" && argv[i + 1]) {
      args.maxDiffChars = Number.parseInt(argv[++i], 10) || 14000;
    } else if (token === "--max-scenarios" && argv[i + 1]) {
      args.maxScenarios = Math.max(1, Math.min(10, Number.parseInt(argv[++i], 10) || 6));
    } else if (token === "--no-llm") args.noLlm = true;
  }
  return args;
}

function runGit(gitArgs) {
  try {
    return execFileSync("git", gitArgs, {
      encoding: "utf8",
      maxBuffer: 10 * 1024 * 1024,
      stdio: ["ignore", "pipe", "pipe"],
    }).trim();
  } catch {
    return "";
  }
}

function collectDiff(base, head, maxDiffChars) {
  const rangeArgs = base ? [`${base}...${head}`] : ["HEAD"];
  const rawFiles = runGit(["diff", "--name-only", ...rangeArgs, "--", "app/desktop"]);
  const files = rawFiles
    ? rawFiles.split("\n").map((f) => f.trim()).filter(Boolean)
    : [];
  const stat = runGit(["diff", "--stat", ...rangeArgs, "--", "app/desktop"]);
  let patch = runGit(["diff", "--unified=2", ...rangeArgs, "--", "app/desktop"]);
  if (patch.length > maxDiffChars) {
    patch = `${patch.slice(0, maxDiffChars)}\n\n... [diff truncated at ${maxDiffChars} chars]`;
  }
  return { files, stat, patch };
}

function resolveLlmConfig() {
  const apiKey =
    process.env.UI_PREVIEW_LLM_API_KEY ||
    process.env.CODEX_API_KEY ||
    process.env.OPENAI_API_KEY ||
    process.env.DEEPSEEK_API_KEY ||
    "";
  const rawResponsesEndpoint = (
    process.env.UI_PREVIEW_LLM_RESPONSES_URL ||
    process.env.CODEX_API_ENDPOINT ||
    ""
  ).trim();
  const rawBaseUrl = (
    process.env.UI_PREVIEW_LLM_BASE_URL ||
    process.env.CODEX_BASE_URL ||
    process.env.OPENAI_BASE_URL ||
    process.env.DEEPSEEK_BASE_URL ||
    (process.env.DEEPSEEK_API_KEY ? "https://api.deepseek.com/v1" : "https://api.openai.com/v1")
  ).replace(/\/+$/, "");

  let responsesUrl = "";
  let baseUrl = rawBaseUrl;
  if (rawResponsesEndpoint) {
    const cleaned = rawResponsesEndpoint.replace(/\/+$/, "");
    responsesUrl = cleaned.endsWith("/responses") ? cleaned : `${cleaned}/responses`;
    baseUrl = cleaned.replace(/\/responses$/, "");
  } else if (rawBaseUrl.endsWith("/responses")) {
    responsesUrl = rawBaseUrl;
    baseUrl = rawBaseUrl.replace(/\/responses$/, "");
  }

  const model =
    process.env.UI_PREVIEW_LLM_MODEL ||
    process.env.CODEX_MODEL ||
    process.env.OPENAI_MODEL ||
    process.env.DEEPSEEK_MODEL ||
    (responsesUrl ? "gpt-5.6-luna" : baseUrl.includes("deepseek") ? "deepseek-chat" : "gpt-4o-mini");

  return { apiKey, baseUrl, responsesUrl, model };
}

function extractJsonObject(text) {
  const trimmed = text.trim();
  const fenced = trimmed.match(/```(?:json)?\s*([\s\S]*?)```/i);
  const candidate = fenced ? fenced[1].trim() : trimmed;
  const start = candidate.indexOf("{");
  const end = candidate.lastIndexOf("}");
  if (start === -1 || end === -1 || end <= start) {
    throw new Error("LLM response did not contain a JSON object");
  }
  return JSON.parse(candidate.slice(start, end + 1));
}

async function callResponsesApi(url, headers, model, systemPrompt, userPrompt) {
  const resp = await fetch(url, {
    method: "POST",
    headers,
    signal: AbortSignal.timeout(45_000),
    body: JSON.stringify({
      model,
      instructions: systemPrompt,
      input: userPrompt,
    }),
  });
  if (!resp.ok) {
    const body = await resp.text().catch(() => "");
    throw new Error(`responses HTTP ${resp.status}: ${body.slice(0, 240)}`);
  }
  const data = await resp.json();
  const outputText =
    data?.output_text ||
    data?.output
      ?.flatMap((item) => item?.content || [])
      ?.map((part) => part?.text || "")
      ?.join("\n") ||
    "";
  if (!outputText.trim()) {
    throw new Error("responses API returned empty output");
  }
  return extractJsonObject(outputText);
}

async function callLlmJson(config, systemPrompt, userPrompt) {
  const headers = {
    "Content-Type": "application/json",
    Authorization: `Bearer ${config.apiKey}`,
  };
  if (config.responsesUrl) {
    return callResponsesApi(config.responsesUrl, headers, config.model, systemPrompt, userPrompt);
  }
  const chatUrl = `${config.baseUrl}/chat/completions`;
  const chatResp = await fetch(chatUrl, {
    method: "POST",
    headers,
    signal: AbortSignal.timeout(45_000),
    body: JSON.stringify({
      model: config.model,
      temperature: 0.2,
      response_format: { type: "json_object" },
      messages: [
        { role: "system", content: systemPrompt },
        { role: "user", content: userPrompt },
      ],
    }),
  });
  if (chatResp.ok) {
    const data = await chatResp.json();
    const content = data?.choices?.[0]?.message?.content;
    if (typeof content === "string" && content.trim()) {
      return extractJsonObject(content);
    }
  } else if (chatResp.status !== 404 && chatResp.status !== 405 && chatResp.status !== 400) {
    const body = await chatResp.text().catch(() => "");
    throw new Error(`chat/completions HTTP ${chatResp.status}: ${body.slice(0, 240)}`);
  }
  return callResponsesApi(`${config.baseUrl}/responses`, headers, config.model, systemPrompt, userPrompt);
}

function buildTriagePrompt(maxScenarios) {
  return [
    "你是 UniClipboard (unic-desktop) 的资深 UI/UX 评审与预览分诊专家。",
    `任务：阅读本次 PR 的 git diff，首先严格判断预览宿主 \`unic-desktop-demo\` **能否真实呈现本次改动**，然后为**每一个受影响且宿主支持的页面**编排至少 1 个录屏目标（最多 ${maxScenarios} 个；若涉及主题/色彩/通用组件改动，可为关键页面补充深浅双色）。`,
    "",
    "`unic-desktop-demo` 当前支持以下页面（使用离线合成数据，不含真实 unicd IPC）：",
    "- history: 剪贴板历史主工作区（侧边栏标签、搜索、列表、右侧详情预览）",
    `- transfer-failure: ${TRANSFER_FAILURE_TARGET.title}（${TRANSFER_FAILURE_TARGET.goal}）`,
    "- devices: 设备管理工作区（本机、已配对设备、通道、待审批、候选设备）",
    "- audit: 审计日志工作区（审计记录列表 + 右侧详情时间线、同步目标路由、P2P/中转接收卡片；性能统计的 CPU、内存趋势、时间窗与后台进程）",
    "- plugins: 插件工作区（插件市场与配置视图）",
    "- settings: 设置工作区（外观、通用、快捷键、云用量、存储、备份、诊断、关于）",
    "- quick-panel: 快捷剪贴板浮窗（紧凑搜索、键盘上下切换）",
    ...OVERLAY_TARGETS.map(({ page, title, goal }) => `- ${page}: ${title}（${goal}）`),
    "",
    "`unic-desktop-demo` **不支持**（必须诚实返回 coverage: \"unsupported\"）：",
    "- 首次安装引导向导（setup / onboarding / macOS 辅助功能权限引导）",
    "- 系统托盘菜单、原生 OS 权限弹窗、纯后台/测试文件/无 UI 变化的改动",
    "- 需要真实后台服务实时联动才能触发的状态",
    "",
    "定制合成假数据（可选字段 `seedOverlay`）：",
    "- 你还会看到当前基线 `seed.json` 的内容摘要。仅当 `coverage` 为 `supported` 且受影响页面包含 `history`、`quick-panel` 或 `devices`，且**现有基线数据缺少能够复现本次 PR 边界/视觉效果的样本**时（例如：带前导空行/CRLF 换行的历史标题、超长无空格 URL、不可用/丢失的快捷条目、离线/报错设备通道、待审批配对设备等），才返回 `seedOverlay`（1-3 条最小、真实、严格合成的假数据，严禁包含真实凭据或隐私）。",
    "- 若现有基线已足以清晰展示本次改动，请返回 `\"seedOverlay\": null`，不要无故编造额外数据。",
    "- `seedOverlay` 仅支持 `SeedDocument` 字段：`reason`、`selected`、`layout`、`entries`（id/title/text/source/date/size/sourceAppName/sourceAppId/sourceAppIcon/kind/tags/pinned）、`quickEntries`（ID/Title/Text/Kind/Source/Age/Tags/Favorite/Lost）、`tags`（id/name/color/sidebar）、`devices`、`syncChannels`、`channels`、`pending`、`candidates`。",
    "",
    "只返回严格 JSON：",
    "{",
    "  \"coverage\": \"supported\" | \"unsupported\",",
    "  \"unsupportedReason\": \"若 unsupported，简明说明原因；若 supported 留空字符串\",",
    "  \"summary\": \"一句话总结本次改动对 UI 的核心影响\",",
    "  \"impactedAreas\": [{\"surface\": \"页面/组件名\", \"reason\": \"受影响原因\"}],",
    "  \"reviewHints\": [\"Owner 重点观察项 1\", \"Owner 重点观察项 2\"],",
    "  \"seedOverlay\": null,",
    "  \"targets\": [",
    "    {",
    "      \"id\": \"audit-light\",",
    "      \"title\": \"审计日志传输路径与接收详情（浅色）\",",
    "      \"page\": \"audit\",",
    "      \"theme\": \"light\",",
    "      \"width\": 1280,",
    "      \"height\": 780,",
    "      \"goal\": \"查看多条审计记录详情中的 P2P 与中转传输路径、状态色与时间线\"",
    "    }",
    "  ]",
    "}",
  ].join("\n");
}

function buildGroundedStepsPrompt(isFollowup) {
  return [
    "你是 UniClipboard (unic-desktop) 的 UI 交互录屏编排专家。",
    "你将看到目标页面**实际运行时的无障碍树节点清单**（每行格式：`win=<窗口ID> | id | role | label | bounds`）。",
    isFollowup
      ? "这是**第一轮操作执行后**的最新多窗口无障碍树（可能已弹出卫星窗/菜单/弹窗，表现为新的 `win=` ID）。请仅编排**后续追加**的 2-5 步动作（例如在卫星窗中切换分隔符、点击合并操作、观察效果并截图），不要重复第一轮已经做过的步骤。"
      : "请严格基于这份**真实节点清单**，为当前录屏目标编排 4-7 步自然、直击改动点的交互动作。如果你的步骤会打开新弹窗、二级菜单或 Quick Panel 卫星窗（例如点击「操作」或选中多条记录后弹出卫星窗），请返回 `\"needsFollowup\": true`，系统会在执行完这一轮后重新抓取包含卫星窗的新无障碍树供你续排。",
    "",
    "硬性规则（违反会导致录屏点击错误）：",
    "1. 任何 `click` / `hover` / `type` 步骤，必须直接引用节点清单里**真实存在**的 `nodeId`、`role` 和 `label`！严禁凭空编造清单里不存在的按钮或文案。",
    "2. 如果清单里找不到你想点的控件，改为使用清单里真实存在的相近交互（例如切换列表项、切换侧边栏项、按方向键）或只做 `observe` + `screenshot`。",
    "3. 每轮至少包含 1 个 `screenshot` 步骤，并为每个步骤写简短中文 `caption` 说明。",
    "4. 允许的 action：`observe`、`screenshot`、`hover`、`click`、`type`、`key`。",
    isFollowup
      ? "5. 只返回合法 JSON：`{\"steps\": [...]}`。"
      : "5. 只返回合法 JSON：`{\"needsFollowup\": true|false, \"steps\": [...]}`。",
  ].join("\n");
}

function dumpLiveTree(args, target, workDir, preSteps = null, suffix = "") {
  if (!args.recorderBin || !args.demoBin) {
    return null;
  }
  const treeFile = join(workDir, `tree-${target.id}${suffix}.json`);
  const cmdArgs = [
    "-dump-tree",
    "-demo-bin", args.demoBin,
    "-page", target.page,
    "-theme", target.theme,
    "-width", String(target.width),
    "-height", String(target.height),
    "-out", treeFile,
  ];
  if (args.seed) {
    cmdArgs.push("-seed", args.seed);
  }
  if (Array.isArray(preSteps) && preSteps.length > 0) {
    const preFile = join(workDir, `presteps-${target.id}${suffix}.json`);
    writeFileSync(preFile, `${JSON.stringify(preSteps, null, 2)}\n`, "utf8");
    cmdArgs.push("-dump-tree-after", preFile);
  }
  try {
    execFileSync(args.recorderBin, cmdArgs, {
      stdio: ["ignore", "inherit", "inherit"],
      timeout: 65_000,
    });
    const parsed = JSON.parse(readFileSync(treeFile, "utf8"));
    return {
      nodes: Array.isArray(parsed?.nodes) ? parsed.nodes : [],
      windows: Array.isArray(parsed?.windows) ? parsed.windows : [],
    };
  } catch (err) {
    console.warn(`[plan] dump-tree failed for ${target.id}${suffix}: ${err.message}`);
    return null;
  }
}

function formatNodesForPrompt(nodes) {
  return nodes
    .slice(0, 140)
    .map((n) => {
      const b = n.bounds || {};
      const label = String(n.label || "").replace(/\s+/g, " ").slice(0, 60);
      const win = n.windowId ? `win=${n.windowId}` : "win=1";
      return `${win} | ${n.id} | ${n.role} | ${label} | (${Math.round(b.x || 0)},${Math.round(b.y || 0)},${Math.round(b.width || 0)}x${Math.round(b.height || 0)})`;
    })
    .join("\n");
}

function sanitizeGroundedStep(raw, idx, nodeMap) {
  if (!raw || typeof raw !== "object") return null;
  const action = String(raw.action || "").toLowerCase().trim();
  if (!VALID_ACTIONS.has(action)) return null;
  const caption = String(raw.caption || "").slice(0, 90);
  if (action === "observe") {
    return { action, ms: Math.max(300, Math.min(3000, Number(raw.ms) || 800)), caption };
  }
  if (action === "screenshot") {
    const name =
      String(raw.name || `step-${idx + 1}`)
        .toLowerCase()
        .replace(/[^a-z0-9-]+/g, "-")
        .replace(/^-+|-+$/g, "") || `step-${idx + 1}`;
    return { action, name, caption };
  }
  if (action === "key") {
    return { action, key: String(raw.key || "Down").trim(), caption };
  }

  // Validate pointer/type steps against live accessibility tree when available.
  const rawNodeId = String(raw.nodeId || "").trim();
  const rawRole = String(raw.role || "").trim();
  const rawLabel = String(raw.label || "").trim();

  if (nodeMap && nodeMap.size > 0) {
    let matched = rawNodeId ? nodeMap.get(rawNodeId) : null;
    if (!matched && rawLabel) {
      for (const n of nodeMap.values()) {
        if ((!rawRole || rawRole === "any" || n.role === rawRole) && n.label === rawLabel) {
          matched = n;
          break;
        }
      }
    }
    if (!matched) {
      console.warn(`[plan] dropping hallucinated step ${action} (nodeId=${rawNodeId} role=${rawRole} label=${rawLabel})`);
      return null;
    }
    const base = {
      action,
      nodeId: matched.id,
      role: matched.role,
      label: matched.label,
      caption,
    };
    if (action === "type") {
      base.text = String(raw.text || "").slice(0, 80);
    }
    return base;
  }

  if (!rawLabel && !rawNodeId) return null;
  const base = { action, nodeId: rawNodeId, role: rawRole || "any", label: rawLabel, caption };
  if (action === "type") base.text = String(raw.text || "").slice(0, 80);
  return base;
}

function supportsOverlayStep(page, step) {
  if (!step) return false;
  if (!OVERLAY_TARGETS.some((target) => target.page === page)) return true;
  if (step.action === "observe" || step.action === "screenshot") return true;
  if (page === "cue") return step.action === "hover";
  return page === "stack" && step.action === "click" && ["上一张", "下一张"].includes(step.label);
}

function buildFallbackStepsFromTree(target, nodes) {
  const steps = [
    { action: "observe", ms: 700, caption: `查看 ${target.page} 页面初始界面` },
    { action: "screenshot", name: "initial", caption: `${target.title} · 初始态` },
  ];
  if (target.page === "quick-panel") {
    steps.push(
      { action: "key", key: "Down", caption: "键盘向下切换历史条目" },
      { action: "observe", ms: 600, caption: "检查选中态高亮" },
      { action: "screenshot", name: "selected", caption: "键盘切换后的状态" },
    );
    return steps;
  }
  const overlay = OVERLAY_TARGETS.find(({ page }) => page === target.page);
  if (overlay) {
    const label = overlay.click || overlay.hover;
    const node = label && nodes?.find((n) => n.role === "button" && n.label === label);
    if (node) {
      steps.push(
        { action: overlay.click ? "click" : "hover", nodeId: node.id, role: node.role, label, caption: overlay.goal },
        { action: "observe", ms: 600, caption: "观察浮窗反馈" },
        { action: "screenshot", name: "after-interaction", caption: `${target.title} · 交互后` },
      );
    }
    return steps;
  }
  if (target.page === "audit" && target.id === "audit-perf") {
    const perf = nodes?.find((node) => node.label === "性能统计" && node.bounds?.width > 0);
    if (perf) {
      steps.push(
        { action: "click", nodeId: perf.id, role: perf.role, label: perf.label, caption: "打开性能统计" },
        { action: "observe", ms: 900, caption: "查看 CPU、内存和后台进程" },
        { action: "screenshot", name: "performance", caption: "审计性能统计" },
      );
    }
    return steps;
  }
  const clickable = (nodes || []).filter(
    (n) =>
      ["button", "listitem", "tab", "switch", "checkbox", "row"].includes(String(n.role || "").toLowerCase()) &&
      n.label &&
      (n.bounds?.x || 0) > 40,
  );
  // Pick up to 2 distinct real interactive elements on the page.
  const picked = [];
  for (const n of clickable) {
    if (picked.length >= 2) break;
    if (picked.some((p) => p.label === n.label)) continue;
    picked.push(n);
  }
  for (const n of picked) {
    steps.push(
      { action: "click", nodeId: n.id, role: n.role, label: n.label, caption: `点击「${n.label.slice(0, 28)}」` },
      { action: "observe", ms: 700, caption: "观察交互后界面变化" },
    );
  }
  steps.push({ action: "screenshot", name: "after-interaction", caption: `${target.title} · 交互后` });
  return steps;
}

function changedOverlayTargets(files) {
  const joined = files.filter((file) => !file.endsWith("_test.go")).join("\n");
  const shared = /\/desktopdemo\/overlay\.go|\/designspec\/cues\.toml/.test(joined);
  const cue = shared || /\/(?:cue|cuehelper)\/|\/cue_entry\.go/.test(joined);
  const stack = shared || /\/(?:stackui|stackhelper)\/|\/stack_entry\.go/.test(joined);
  return OVERLAY_TARGETS.filter(({ page }) => (page.startsWith("stack") ? stack : cue))
    .map(({ page, title, goal }) => sanitizeTarget({ id: `${page}-light`, page, title, goal, theme: "light" }, 0));
}

function changedTransferFailureTarget({ files, patch }) {
  if (files.includes("app/desktop/internal/desktopdemo/demoapi/operations.go") ||
      (files.includes("app/desktop/internal/desktopui/live_operations.go") && /^[+-][^\n]*props\.FooterHint\s*=/m.test(patch))) {
    return sanitizeTarget(TRANSFER_FAILURE_TARGET, 0);
  }
  return null;
}

function transferFailureSteps() {
  const open = { action: "click", role: "button", label: "传输任务" };
  const footer = "未送达的传输仍会保留，可在此移除。";
  return [
    { ...open, caption: "打开传输任务，查看未送达记录" },
    { action: "observe", ms: 1200, caption: "查看失败记录和底部提示" },
    { action: "screenshot", name: "failed-transfer", caption: "失败记录与底部提示" },
    { action: "click", role: "button", label: "关闭", caption: "关闭传输浮层" },
    { action: "absent", label: footer, caption: "确认传输浮层已关闭" },
    { action: "observe", ms: 9000, caption: "等待 9 秒，超过 8 秒自动收起窗口" },
    { ...open, caption: "重新打开传输任务" },
    { action: "observe", ms: 1200, caption: "查看仍然保留的失败记录" },
    { action: "visible", label: footer, caption: "确认未送达记录仍在，底部提示可手动移除" },
    { action: "screenshot", name: "retained-after-wait", caption: "超过 8 秒后仍保留" },
    { action: "click", role: "button", label: "展开设备详情", caption: "展开失败记录的设备详情" },
    { action: "click", role: "button", label: "移除记录", caption: "移除该失败记录" },
    { action: "observe", ms: 700, caption: "查看移除后的侧栏" },
    { action: "absent", role: "button", label: "传输任务", caption: "确认最后一条记录已移除" },
    { action: "screenshot", name: "removed", caption: "手动移除后的侧栏" },
  ];
}

function buildFallbackTriage(files, reason, maxScenarios, transferFailure) {
  const nonTestDesktop = files.filter((f) => !f.endsWith("_test.go") && !f.startsWith("app/desktop/e2e/"));
  const joined = nonTestDesktop.join("\n").toLowerCase();

  // Pure test/e2e or setup-only changes cannot be rendered by unic-desktop-demo.
  if (nonTestDesktop.length === 0) {
    return {
      source: `fallback (${reason})`,
      model: "deterministic",
      coverage: "unsupported",
      unsupportedReason: "本次桌面端改动仅涉及测试或 E2E 用例文件，无直接界面渲染变更，跳过录屏。",
      summary: "本次 PR 仅包含桌面端测试/E2E 代码变更，跳过无头 UI 录屏。",
      impactedAreas: [],
      reviewHints: [],
      targets: [],
    };
  }
  if (nonTestDesktop.every((f) => /setup|onboarding|accessibility_guide|tray|shortcut_permissions/.test(f.toLowerCase()))) {
    return {
      source: `fallback (${reason})`,
      model: "deterministic",
      coverage: "unsupported",
      unsupportedReason: "本次改动属于首次安装向导/系统权限/托盘流程，当前 unic-desktop-demo 预览宿主未包含该流程，已跳过录屏以避免误导。",
      summary: "检测到向导或原生系统壳层改动，当前离线预览宿主暂不支持录制该流程。",
      impactedAreas: [{ surface: "Setup / 系统壳层", reason: "超出离线 unic-desktop-demo 覆盖范围" }],
      reviewHints: [],
      targets: [],
    };
  }

  const targets = changedOverlayTargets(nonTestDesktop);
  const impactedAreas = targets.map(({ title }) => ({ surface: title, reason: "检测到对应浮窗实现变更" }));
  if (transferFailure) {
    targets.unshift(transferFailure);
    impactedAreas.unshift({ surface: transferFailure.title, reason: transferFailure.goal });
  }
  if (/audit/.test(joined)) {
    impactedAreas.push({ surface: "审计日志工作区", reason: "检测到 audit 视图或详情组件变更" });
    if (/audit_perf|demoapi\/audit/.test(joined)) {
      targets.push({ id: "audit-perf", title: "审计性能统计", page: "audit", theme: "light", width: 1280, height: 820, goal: "切换到性能统计，查看时间窗、CPU、内存趋势和后台进程" });
    }
    targets.push({ id: "audit-light", title: "审计日志与传输路径详情（浅色）", page: "audit", theme: "light", width: 1280, height: 780, goal: "浏览审计列表并切换多条记录查看传输路径与时间线" });
  }
  if (/quick_panel|quickpanel/.test(joined)) {
    impactedAreas.push({ surface: "Quick Panel", reason: "检测到快捷面板视图或交互变更" });
    targets.push({ id: "quick-panel-dark", title: "快捷面板键盘浏览（深色）", page: "quick-panel", theme: "dark", width: 680, height: 560, goal: "检查快捷面板初始列表与键盘切换高亮" });
  }
  if (/device|pairing|relay|channel/.test(joined)) {
    impactedAreas.push({ surface: "设备管理", reason: "检测到设备列表、配对或通道界面变更" });
    targets.push({ id: "devices-light", title: "设备管理与通道状态（浅色）", page: "devices", theme: "light", width: 1180, height: 740, goal: "切换已配对设备查看通道状态与延迟" });
  }
  if (/plugin_marketplace|plugin_schema|plugin_settings/.test(joined)) {
    impactedAreas.push({ surface: "插件工作区", reason: "检测到插件市场或插件设置界面变更" });
    targets.push({ id: "plugins-light", title: "插件工作区浏览（浅色）", page: "plugins", theme: "light", width: 1180, height: 740, goal: "检查插件工作区布局与控件状态" });
  }
  if (/settings|security|backup|about/.test(joined)) {
    impactedAreas.push({ surface: "设置页", reason: "检测到设置页面变更" });
    targets.push({ id: "settings-light", title: "设置面板浏览与切换（浅色）", page: "settings", theme: "light", width: 1180, height: 740, goal: "切换设置分组并检查排版对齐" });
  }
  if (targets.length === 0 || /history|live_search|live_details|live_browsing|tag_/.test(joined)) {
    impactedAreas.push({ surface: "剪贴板历史主窗口", reason: "检测到桌面端主界面或通用组件变更" });
    targets.unshift({ id: "history-light", title: "剪贴板历史浏览与详情预览（浅色）", page: "history", theme: "light", width: 1180, height: 740, goal: "切换历史条目与标签筛选，检查排版与状态反馈" });
    if (/boardui|desktopkit|color|theme|windowchrome|tokens/.test(joined)) {
      targets.push({ id: "history-dark", title: "剪贴板历史与侧边栏对比度（深色）", page: "history", theme: "dark", width: 1180, height: 740, goal: "核对深色模式下边框、文字与选中态对比度" });
    }
  }
  const boundedTargets = targets.slice(0, maxScenarios);

  return {
    source: `fallback (${reason})`,
    model: "deterministic",
    coverage: "supported",
    unsupportedReason: "",
    summary: `检测到 ${nonTestDesktop.length} 个桌面端 UI 文件变更，已编排 ${boundedTargets.length} 组定向预览场景。`,
    impactedAreas,
    reviewHints: [
      "检查受影响页面的布局间距、文字截断与信息层级",
      "观察点击交互后的选中态与局部刷新是否顺滑无闪烁",
    ],
    targets: boundedTargets,
  };
}

function sanitizeTarget(raw, idx) {
  if (!VALID_PAGES.has(raw?.page)) return null;
  const page = raw.page;
  const theme = VALID_THEMES.has(raw?.theme) ? raw.theme : "light";
  const id =
    String(raw?.id || `${page}-${theme}-${idx + 1}`)
      .toLowerCase()
      .replace(/[^a-z0-9-]+/g, "-")
      .replace(/^-+|-+$/g, "") || `scenario-${idx + 1}`;
  const width = Math.max(680, Math.min(1440, Number(raw?.width) || (page === "quick-panel" ? 680 : 1200)));
  const height = Math.max(520, Math.min(960, Number(raw?.height) || (page === "quick-panel" ? 560 : 760)));
  return {
    id,
    title: String(raw?.title || `${page} (${theme})`).slice(0, 80),
    page,
    theme,
    width,
    height,
    goal: String(raw?.goal || "").slice(0, 160),
  };
}

async function main() {
  const args = parseArgs(process.argv);
  const outPath = resolve(args.out);
  const workDir = dirname(outPath);
  mkdirSync(workDir, { recursive: true });

  const diff = collectDiff(args.base, args.head, args.maxDiffChars);
  const transferFailure = changedTransferFailureTarget(diff);
  const llm = resolveLlmConfig();
  const useLlm = !args.noLlm && Boolean(llm.apiKey) && (diff.files.length > 0 || Boolean(diff.patch));

  let baseSeed = null;
  if (args.seed && existsSync(resolve(args.seed))) {
    try {
      baseSeed = JSON.parse(readFileSync(resolve(args.seed), "utf8"));
    } catch (err) {
      console.warn(`[plan] failed to read baseline seed ${args.seed}: ${err.message}`);
    }
  }

  // Stage 1: Triage diff -> supported/unsupported + target pages (+ optional PR-specific seedOverlay).
  let triage;
  let customSeedDoc = null;
  if (useLlm) {
    const triageUserPrompt = [
      `变更文件 (${diff.files.length}):`,
      diff.files.map((f) => `- ${f}`).join("\n"),
      "",
      "Diff Stat:",
      diff.stat || "(none)",
      "",
      ...(baseSeed ? ["当前基线 seed.json 摘要:", summarizeSeedForPrompt(baseSeed), ""] : []),
      "Git Diff:",
      diff.patch || "(empty)",
    ].join("\n");
    try {
      const raw = await callLlmJson(llm, buildTriagePrompt(args.maxScenarios), triageUserPrompt);
      const coverage = raw?.coverage === "unsupported" ? "unsupported" : "supported";
      let targets =
        coverage === "supported" && Array.isArray(raw?.targets)
          ? raw.targets.slice(0, args.maxScenarios).map(sanitizeTarget).filter(Boolean)
          : [];
      const overlays = changedOverlayTargets(diff.files);
      if (coverage === "unsupported" && (overlays.length > 0 || transferFailure)) {
        throw new Error("triage marked a directly supported preview as unsupported");
      }
      if (transferFailure) {
        const otherTargets = targets.filter(({ page }) => page !== transferFailure.page);
        targets = [transferFailure, ...otherTargets.slice(0, args.maxScenarios - 1)];
      }
      if (coverage === "supported" && targets.length === 0) {
        throw new Error("triage returned supported with zero targets");
      }
      for (const overlay of overlays) {
        if (!targets.some(({ page }) => page === overlay.page)) targets.push(overlay);
      }
      triage = {
        source: "llm-grounded",
        model: llm.model,
        coverage,
        unsupportedReason: String(raw?.unsupportedReason || "").slice(0, 240),
        summary: String(raw?.summary || "已根据本次 UI 改动生成预览计划。").slice(0, 240),
        impactedAreas: Array.isArray(raw?.impactedAreas)
          ? raw.impactedAreas.slice(0, 6).map((a) => ({
              surface: String(a?.surface || "Desktop UI").slice(0, 60),
              reason: String(a?.reason || "").slice(0, 140),
            }))
          : [],
        reviewHints: Array.isArray(raw?.reviewHints)
          ? raw.reviewHints.slice(0, 5).map((h) => String(h).slice(0, 140))
          : [],
        targets,
      };
      console.log(`[plan] Stage 1 triage (${llm.model}): coverage=${triage.coverage}, targets=${triage.targets.length}`);

      const seedEligiblePages = targets
        .map((t) => t.page)
        .filter((p) => SEED_OVERLAY_PAGES.has(p));
      if (coverage === "supported" && seedEligiblePages.length > 0 && raw?.seedOverlay) {
        const sanitizedOverlay = sanitizeSeedOverlay(raw.seedOverlay);
        if (sanitizedOverlay) {
          const itemCount = countOverlayItems(sanitizedOverlay);
          if (baseSeed && args.seed) {
            const enrichedSeed = applySeedOverlay(baseSeed, sanitizedOverlay);
            writeFileSync(resolve(args.seed), `${JSON.stringify(enrichedSeed, null, 2)}\n`, "utf8");
          }
          const prNum = Number.parseInt(args.prNumber, 10);
          customSeedDoc = {
            schemaVersion: 1,
            prNumber: Number.isFinite(prNum) && prNum > 0 ? prNum : null,
            generatedAt: new Date().toISOString(),
            model: llm.model,
            summary: triage.summary,
            reason: sanitizedOverlay.reason || triage.summary,
            impactedPages: [...new Set(seedEligiblePages)],
            itemCount,
            overlay: sanitizedOverlay,
          };
          if (args.seedOverlayOut) {
            const overlayOutPath = resolve(args.seedOverlayOut);
            mkdirSync(dirname(overlayOutPath), { recursive: true });
            writeFileSync(overlayOutPath, `${JSON.stringify(customSeedDoc, null, 2)}\n`, "utf8");
          }
          console.log(
            `[plan] Stage 1 applied PR-specific seedOverlay (${itemCount} item(s)) for pages=[${customSeedDoc.impactedPages.join(",")}]`,
          );
        }
      }
    } catch (err) {
      console.warn(`[plan] Stage 1 LLM triage failed, falling back: ${err.message}`);
      triage = buildFallbackTriage(diff.files, "llm-error", args.maxScenarios, transferFailure);
    }
  } else {
    triage = buildFallbackTriage(
      diff.files,
      args.noLlm ? "--no-llm" : !llm.apiKey ? "no-api-key" : "empty-diff",
      args.maxScenarios,
      transferFailure,
    );
  }

  // Stage 2: For each supported target, dump the live accessibility tree and ground every step to real nodes.
  // If Round 1 opens a secondary window/flyout/dialog (e.g. Quick Panel satellite), run a post-interaction
  // dump-tree-after pass so Round 2 can inspect and click inside the newly opened window.
  const scenarios = [];
  for (const target of triage.targets) {
    if (target.page === "transfer-failure") {
      scenarios.push({ ...target, steps: transferFailureSteps() });
      continue;
    }
    const initialDump = dumpLiveTree(args, target, workDir);
    const liveNodes = initialDump?.nodes || null;
    const nodeMap = new Map((liveNodes || []).map((n) => [n.id, n]));
    let steps = null;
    let needsFollowup = false;

    if (useLlm && liveNodes && liveNodes.length > 0) {
      const stepUserPrompt = [
        `PR 改动摘要：${triage.summary}`,
        `当前录屏目标：${target.title} (page=${target.page}, theme=${target.theme})`,
        `具体检查目标：${target.goal}`,
        ...(customSeedDoc && SEED_OVERLAY_PAGES.has(target.page)
          ? [`本次预览已注入 PR 专属合成样本（${customSeedDoc.reason}），请优先观察或点击相关新增条目。`]
          : []),
        ...(OVERLAY_TARGETS.some(({ page }) => page === target.page)
          ? ["浮窗使用合成数据。动作提示可悬停，Stack 控制条可点击上一张/下一张，其余场景只观察和截图。"]
          : []),
        "",
        `页面真实无障碍树节点（共 ${liveNodes.length} 个，只能从这里选 nodeId/role/label）：`,
        formatNodesForPrompt(liveNodes),
      ].join("\n");
      try {
        const rawSteps = await callLlmJson(llm, buildGroundedStepsPrompt(false), stepUserPrompt);
        needsFollowup = Boolean(rawSteps?.needsFollowup) || target.page === "quick-panel";
        const cleaned = (Array.isArray(rawSteps?.steps) ? rawSteps.steps : [])
          .map((s, i) => sanitizeGroundedStep(s, i, nodeMap))
          .filter((step) => supportsOverlayStep(target.page, step))
          .slice(0, 10);
        if (cleaned.length > 0) {
          steps = cleaned;
          console.log(
            `[plan] Stage 2 Round 1 grounded ${steps.length} step(s) for ${target.id} (needsFollowup=${needsFollowup})`,
          );
        }
      } catch (err) {
        console.warn(`[plan] Stage 2 Round 1 LLM steps failed for ${target.id}, using tree fallback: ${err.message}`);
      }
    }

    if (!steps) {
      steps = buildFallbackStepsFromTree(target, liveNodes);
    }

    // Round 2: Re-dump multi-window live tree after Round 1 steps when follow-up is requested.
    if (useLlm && needsFollowup && steps.some((s) => s.action === "click" || s.action === "key" || s.action === "type")) {
      const postDump = dumpLiveTree(args, target, workDir, steps, "-after");
      const postNodes = postDump?.nodes || [];
      if (postNodes.length > 0) {
        const postNodeMap = new Map(postNodes.map((n) => [n.id, n]));
        const followupPrompt = [
          `PR 改动摘要：${triage.summary}`,
          `当前录屏目标：${target.title} (page=${target.page}, theme=${target.theme})`,
          `具体检查目标：${target.goal}`,
          `第一轮已执行动作：${steps.map((s) => `${s.action}(${s.label || s.key || s.name || ""})`).join(" → ")}`,
          `当前可见窗口数：${(postDump?.windows || []).length}`,
          "",
          `执行第一轮后的最新多窗口无障碍树（共 ${postNodes.length} 个节点，注意新出现的 win=2 卫星窗/弹窗控件）：`,
          formatNodesForPrompt(postNodes),
        ].join("\n");
        try {
          const rawFollow = await callLlmJson(llm, buildGroundedStepsPrompt(true), followupPrompt);
          const extra = (Array.isArray(rawFollow?.steps) ? rawFollow.steps : [])
            .map((s, i) => sanitizeGroundedStep(s, steps.length + i, postNodeMap))
            .filter((step) => supportsOverlayStep(target.page, step))
            .slice(0, 6);
          if (extra.length > 0) {
            steps = [...steps, ...extra];
            console.log(`[plan] Stage 2 Round 2 appended ${extra.length} follow-up step(s) for ${target.id}`);
          }
        } catch (err) {
          console.warn(`[plan] Stage 2 Round 2 failed for ${target.id}: ${err.message}`);
        }
      }
    }

    if (!steps.some((s) => s.action === "screenshot")) {
      steps.push({ action: "screenshot", name: "final", caption: "最终界面状态" });
    }

    scenarios.push({
      id: target.id,
      title: target.title,
      page: target.page,
      theme: target.theme,
      width: target.width,
      height: target.height,
      steps,
    });
  }

  const plan = {
    source: triage.source,
    model: triage.model,
    coverage: triage.coverage,
    unsupportedReason: triage.unsupportedReason,
    changedFiles: diff.files,
    summary: triage.summary,
    impactedAreas: triage.impactedAreas,
    reviewHints: triage.reviewHints,
    ...(customSeedDoc
      ? {
          customSeed: {
            itemCount: customSeedDoc.itemCount,
            reason: customSeedDoc.reason,
            impactedPages: customSeedDoc.impactedPages,
          },
        }
      : {}),
    scenarios,
  };

  writeFileSync(outPath, `${JSON.stringify(plan, null, 2)}\n`, "utf8");
  console.log(`[plan] wrote coverage=${plan.coverage}, scenarios=${plan.scenarios.length} (${plan.source}) to ${outPath}`);
}

main().catch((err) => {
  console.error("[plan] fatal:", err);
  process.exit(1);
});
