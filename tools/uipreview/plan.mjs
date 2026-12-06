#!/usr/bin/env node
// Analyzes git diff with an OpenAI-compatible LLM (Codex / OpenAI / DeepSeek)
// to infer UI impact and orchestrate interactive recording scenarios.
// Automatically falls back to deterministic path-based planning when no API key
// is available or if the remote call fails.

import { execFileSync } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";

const VALID_PAGES = new Set(["history", "devices", "settings", "quick-panel"]);
const VALID_THEMES = new Set(["light", "dark"]);
const VALID_ACTIONS = new Set(["hover", "click", "type", "key", "observe", "screenshot"]);

function parseArgs(argv) {
  const args = {
    base: "",
    head: "HEAD",
    out: ".build/ui-preview/plan.json",
    maxDiffChars: 14000,
    noLlm: false,
  };
  for (let i = 2; i < argv.length; i += 1) {
    const token = argv[i];
    if (token === "--base" && argv[i + 1]) args.base = argv[++i];
    else if (token === "--head" && argv[i + 1]) args.head = argv[++i];
    else if ((token === "--out" || token === "-o") && argv[i + 1]) args.out = argv[++i];
    else if (token === "--max-diff-chars" && argv[i + 1]) {
      args.maxDiffChars = Number.parseInt(argv[++i], 10) || 14000;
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

function buildSystemPrompt() {
  return [
    "你是 UniClipboard (unic-desktop, 基于 mygo + BoardUI 的原生桌面端) 的资深 UI/UX 评审与交互编排专家。",
    "你的任务：阅读本次 PR 的 git diff，准确判断影响了哪些桌面端界面与交互，并输出一份严格的 JSON 录制计划，交给自动化录屏器录制 2x 截图与 MP4 给 Owner 审阅。",
    "",
    "可用的页面 (page)：",
    "- history: 主窗口剪贴板历史（包含侧边栏标签筛选、搜索框、历史列表、右侧详情预览、收藏/复制/标签操作）",
    "- devices: 设备管理页（包含本机信息、已配对设备、同步通道开关、待审批设备、添加设备/配对码）",
    "- settings: 设置页（包含外观/主题、快捷键、存储、通知、备份、外部 API、插件市场、诊断）",
    "- quick-panel: 快捷剪贴板浮窗（紧凑搜索、键盘上下选择、快速预览）",
    "",
    "每个 scenario 的 steps 仅允许以下 action：",
    "- observe: { action: \"observe\", ms: 900, caption: \"...\" } 停留展示当前画面",
    "- screenshot: { action: \"screenshot\", name: \"ascii-slug\", caption: \"...\" } 保存 2x 关键帧截图",
    "- hover: { action: \"hover\", role: \"button|textbox|tab|switch|listitem|checkbox|any\", label: \"中文控件文案或~正则\", caption: \"...\" }",
    "- click: { action: \"click\", role: \"...\", label: \"...\", caption: \"...\" }",
    "- type: { action: \"type\", role: \"textbox\", label: \"~搜索|Search\", text: \"关键词\", caption: \"...\" }",
    "- key: { action: \"key\", key: \"Down|Up|Enter|Escape|Tab\", caption: \"...\" }",
    "",
    "严格要求：",
    "1. 只返回合法 JSON 对象，不要包含 markdown 代码块以外的多余说明。",
    "2. scenarios 数量控制在 1 到 3 个（总录制时长简短紧凑、直击改动点）。如果改动涉及颜色/主题/BoardUI 基础组件，务必同时覆盖 light 与 dark 场景。",
    "3. 每个 scenario 至少包含 2 个 screenshot（初始态与交互后态）和 3-7 个 steps。",
    "4. label 尽量使用界面中真实的中文文案（如「设备」「设置」「历史」「工作」「开发」「外观」「深色」「搜索」），或用 ~前缀 的宽容正则（如 \"~搜索\"）。",
    "5. JSON 结构：",
    "{",
    "  \"summary\": \"一句话总结本次改动对 UI 的核心影响\",",
    "  \"impactedAreas\": [{\"surface\": \"页面/组件名\", \"reason\": \"受影响原因\"}],",
    "  \"reviewHints\": [\"Owner 重点观察项 1\", \"Owner 重点观察项 2\"],",
    "  \"scenarios\": [",
    "    {",
    "      \"id\": \"history-light\",",
    "      \"title\": \"历史列表与搜索交互（浅色）\",",
    "      \"page\": \"history\",",
    "      \"theme\": \"light\",",
    "      \"width\": 1100,",
    "      \"height\": 720,",
    "      \"steps\": [...]",
    "    }",
    "  ]",
    "}",
  ].join("\n");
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

async function callLlm(config, userPrompt) {
  const headers = {
    "Content-Type": "application/json",
    Authorization: `Bearer ${config.apiKey}`,
  };
  const systemPrompt = buildSystemPrompt();

  // When a Responses API endpoint (e.g. CODEX_API_ENDPOINT) is explicitly configured,
  // call it directly without hitting /chat/completions.
  if (config.responsesUrl) {
    return callResponsesApi(config.responsesUrl, headers, config.model, systemPrompt, userPrompt);
  }

  // Otherwise try OpenAI-compatible /chat/completions first.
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

  // Fallback to OpenAI /responses API.
  return callResponsesApi(`${config.baseUrl}/responses`, headers, config.model, systemPrompt, userPrompt);
}

function sanitizeStep(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const action = String(raw.action || "").toLowerCase().trim();
  if (!VALID_ACTIONS.has(action)) return null;
  const caption = String(raw.caption || "").slice(0, 80);
  if (action === "observe") {
    const ms = Math.max(300, Math.min(3500, Number(raw.ms) || 800));
    return { action, ms, caption };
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
    const key = String(raw.key || "Down").trim();
    return { action, key, caption };
  }
  const role = String(raw.role || "any").trim();
  const label = String(raw.label || "").trim();
  if (!label) return null;
  if (action === "type") {
    return { action, role, label, text: String(raw.text || "").slice(0, 80), caption };
  }
  return { action, role, label, caption };
}

function sanitizePlan(raw, meta) {
  const scenarios = Array.isArray(raw?.scenarios) ? raw.scenarios.slice(0, 3) : [];
  const cleaned = [];
  for (let i = 0; i < scenarios.length; i += 1) {
    const sc = scenarios[i];
    const page = VALID_PAGES.has(sc?.page) ? sc.page : "history";
    const theme = VALID_THEMES.has(sc?.theme) ? sc.theme : "light";
    const id =
      String(sc?.id || `${page}-${theme}-${i + 1}`)
        .toLowerCase()
        .replace(/[^a-z0-9-]+/g, "-")
        .replace(/^-+|-+$/g, "") || `scenario-${i + 1}`;
    const width = Math.max(760, Math.min(1440, Number(sc?.width) || (page === "quick-panel" ? 680 : 1100)));
    const height = Math.max(520, Math.min(960, Number(sc?.height) || (page === "quick-panel" ? 560 : 720)));
    const steps = (Array.isArray(sc?.steps) ? sc.steps : [])
      .map(sanitizeStep)
      .filter(Boolean)
      .slice(0, 12);
    if (steps.length === 0) continue;
    if (!steps.some((s) => s.action === "screenshot")) {
      steps.push({ action: "screenshot", name: "final", caption: "最终界面状态" });
    }
    cleaned.push({
      id,
      title: String(sc?.title || `${page} (${theme})`).slice(0, 80),
      page,
      theme,
      width,
      height,
      steps,
    });
  }
  if (cleaned.length === 0) {
    throw new Error("LLM produced zero valid scenarios");
  }
  return {
    source: meta.source,
    model: meta.model,
    changedFiles: meta.changedFiles,
    summary: String(raw?.summary || "已根据本次 UI 改动生成交互录屏预览。").slice(0, 240),
    impactedAreas: Array.isArray(raw?.impactedAreas)
      ? raw.impactedAreas.slice(0, 6).map((a) => ({
          surface: String(a?.surface || "Desktop UI").slice(0, 60),
          reason: String(a?.reason || "").slice(0, 140),
        }))
      : [],
    reviewHints: Array.isArray(raw?.reviewHints)
      ? raw.reviewHints.slice(0, 5).map((h) => String(h).slice(0, 140))
      : [],
    scenarios: cleaned,
  };
}

function buildFallbackPlan(files, reason) {
  const joined = files.join("\n").toLowerCase();
  const touchesQuick = /quick_panel|quickpanel/.test(joined);
  const touchesDevices = /device|pairing|relay|channel/.test(joined);
  const touchesSettings = /settings|plugin_marketplace|plugin_schema|security|backup|about/.test(joined);
  const touchesThemeOrKit = /boardui|desktopkit|color|theme|windowchrome|tokens/.test(joined);

  const impactedAreas = [];
  const scenarios = [];

  if (touchesQuick) {
    impactedAreas.push({ surface: "Quick Panel", reason: "检测到快捷面板视图或交互代码变更" });
    scenarios.push({
      id: "quick-panel-dark",
      title: "快捷面板键盘浏览与预览（深色）",
      page: "quick-panel",
      theme: "dark",
      width: 680,
      height: 560,
      steps: [
        { action: "observe", ms: 700, caption: "打开快捷面板初始状态" },
        { action: "screenshot", name: "initial", caption: "快捷面板初始视图" },
        { action: "key", key: "Down", caption: "键盘向下切换第二条历史" },
        { action: "observe", ms: 600, caption: "查看代码条目高亮与预览" },
        { action: "key", key: "Down", caption: "继续向下切换条目" },
        { action: "observe", ms: 600, caption: "检查选中态与滚动顺滑度" },
        { action: "screenshot", name: "selected", caption: "键盘切换后的选中态" },
      ],
    });
  }

  if (touchesDevices) {
    impactedAreas.push({ surface: "设备管理", reason: "检测到设备列表、配对或同步通道相关变更" });
    scenarios.push({
      id: "devices-light",
      title: "设备管理与通道状态（浅色）",
      page: "devices",
      theme: "light",
      width: 1100,
      height: 720,
      steps: [
        { action: "observe", ms: 800, caption: "进入设备管理页" },
        { action: "screenshot", name: "initial", caption: "设备管理总览" },
        { action: "hover", role: "any", label: "~工作电脑", caption: "悬停查看已配对设备卡片" },
        { action: "click", role: "any", label: "~工作电脑", caption: "展开/选中设备详情" },
        { action: "observe", ms: 800, caption: "检查通道延迟与状态标签" },
        { action: "screenshot", name: "detail", caption: "设备详情与操作态" },
      ],
    });
  }

  if (touchesSettings) {
    impactedAreas.push({ surface: "设置页", reason: "检测到设置面板、插件或外观配置相关变更" });
    scenarios.push({
      id: "settings-light",
      title: "设置面板浏览与切换（浅色）",
      page: "settings",
      theme: "light",
      width: 1100,
      height: 720,
      steps: [
        { action: "observe", ms: 800, caption: "打开设置页" },
        { action: "screenshot", name: "initial", caption: "设置页初始布局" },
        { action: "click", role: "any", label: "~外观|通用|同步|快捷键", caption: "切换设置分组" },
        { action: "observe", ms: 800, caption: "核对分组间距与控件对齐" },
        { action: "screenshot", name: "after-tab", caption: "切换分组后的界面" },
      ],
    });
  }

  if (scenarios.length === 0 || touchesThemeOrKit) {
    impactedAreas.push({
      surface: touchesThemeOrKit ? "BoardUI 通用组件与主题" : "剪贴板历史主窗口",
      reason: touchesThemeOrKit
        ? "检测到基础组件/色彩令牌变更，需要覆盖浅色与深色主流程"
        : "默认覆盖桌面端主窗口历史浏览与筛选交互",
    });
    scenarios.unshift({
      id: "history-light",
      title: "剪贴板历史浏览、筛选与预览（浅色）",
      page: "history",
      theme: "light",
      width: 1100,
      height: 720,
      steps: [
        { action: "observe", ms: 800, caption: "主窗口 30 天历史数据初始视图" },
        { action: "screenshot", name: "initial", caption: "历史主界面（浅色）" },
        { action: "click", role: "any", label: "~HTTP 超时|代码|设计交付", caption: "选中历史条目查看详情预览" },
        { action: "observe", ms: 700, caption: "核对右侧详情排版与元信息" },
        { action: "click", role: "any", label: "~开发|工作", caption: "按标签筛选历史记录" },
        { action: "observe", ms: 700, caption: "检查筛选后列表密度与对齐" },
        { action: "screenshot", name: "filtered", caption: "标签筛选与详情预览" },
      ],
    });
    if (touchesThemeOrKit && scenarios.length < 3) {
      scenarios.push({
        id: "history-dark",
        title: "剪贴板历史与侧边栏对比度（深色）",
        page: "history",
        theme: "dark",
        width: 1100,
        height: 720,
        steps: [
          { action: "observe", ms: 800, caption: "深色模式初始视图" },
          { action: "screenshot", name: "dark-initial", caption: "历史主界面（深色）" },
          { action: "click", role: "any", label: "~设备|设置", caption: "切换导航查看深色对比度" },
          { action: "observe", ms: 800, caption: "检查深色态边框与文字可读性" },
          { action: "screenshot", name: "dark-nav", caption: "深色模式导航切换后" },
        ],
      });
    }
  }

  return {
    source: `fallback (${reason})`,
    model: "deterministic",
    changedFiles: files,
    summary:
      files.length > 0
        ? `检测到 ${files.length} 个桌面端文件变更，已自动编排 ${scenarios.length} 组核心交互录屏场景。`
        : "未检测到指定范围的 UI diff，已生成默认主窗口交互录屏基线。",
    impactedAreas,
    reviewHints: [
      "检查列表行高、文字截断与侧边栏对齐是否自然",
      "观察鼠标移动与点击后的选中态反馈是否清晰、无多余闪烁",
      "确认浅色/深色主题下的边框、次要文字和徽章对比度",
    ],
    scenarios: scenarios.slice(0, 3),
  };
}

async function main() {
  const args = parseArgs(process.argv);
  const diff = collectDiff(args.base, args.head, args.maxDiffChars);
  const llm = resolveLlmConfig();

  let plan;
  if (args.noLlm) {
    plan = buildFallbackPlan(diff.files, "--no-llm");
  } else if (!llm.apiKey) {
    plan = buildFallbackPlan(diff.files, "no-api-key");
  } else if (diff.files.length === 0 && !diff.patch) {
    plan = buildFallbackPlan(diff.files, "empty-diff");
  } else {
    const userPrompt = [
      `变更文件 (${diff.files.length}):`,
      diff.files.map((f) => `- ${f}`).join("\n"),
      "",
      "Diff Stat:",
      diff.stat || "(none)",
      "",
      "Git Diff:",
      diff.patch || "(empty)",
    ].join("\n");
    try {
      const raw = await callLlm(llm, userPrompt);
      plan = sanitizePlan(raw, {
        source: "llm",
        model: llm.model,
        changedFiles: diff.files,
      });
      console.log(`[plan] LLM (${llm.model}) generated ${plan.scenarios.length} scenario(s)`);
    } catch (err) {
      console.warn(`[plan] LLM planning failed, falling back: ${err.message}`);
      plan = buildFallbackPlan(diff.files, "llm-error");
    }
  }

  const outPath = resolve(args.out);
  mkdirSync(dirname(outPath), { recursive: true });
  writeFileSync(outPath, `${JSON.stringify(plan, null, 2)}\n`, "utf8");
  console.log(`[plan] wrote ${plan.scenarios.length} scenario(s) (${plan.source}) to ${outPath}`);
}

main().catch((err) => {
  console.error("[plan] fatal:", err);
  process.exit(1);
});
