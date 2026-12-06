#!/usr/bin/env node
// Generates 30 days of deterministic, realistic synthetic clipboard data
// for unic-desktop-demo (-seed) during AI UI Preview runs.
// Zero external dependencies; contains strictly synthetic business data.

import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";

function parseArgs(argv) {
  const args = { out: ".build/ui-preview/seed.json", days: 30 };
  for (let i = 2; i < argv.length; i += 1) {
    const token = argv[i];
    if ((token === "--out" || token === "-o") && argv[i + 1]) {
      args.out = argv[++i];
    } else if (token === "--days" && argv[i + 1]) {
      args.days = Math.max(7, Math.min(90, Number.parseInt(argv[++i], 10) || 30));
    }
  }
  return args;
}

function formatDayLabel(daysAgo, hour, minute) {
  const hh = String(hour).padStart(2, "0");
  const mm = String(minute).padStart(2, "0");
  if (daysAgo === 0) return `今天 ${hh}:${mm}`;
  if (daysAgo === 1) return `昨天 ${hh}:${mm}`;
  if (daysAgo === 2) return `前天 ${hh}:${mm}`;
  return `${daysAgo} 天前 ${hh}:${mm}`;
}

function buildSeed(days) {
  const featured = [
    {
      id: "sprint-review",
      title: "Q4 桌面端发布检查清单",
      text: "Q4 桌面端发布检查清单\n\n1. 核对三栏布局、窄窗口折叠与深色模式对比度。\n2. 验证 macOS / Windows / Linux 快捷键一致性。\n3. 检查多设备审批弹窗与指纹展示。\n4. 确认自动更新与插件市场安装链路。",
      source: "local",
      date: formatDayLabel(0, 10, 48),
      size: "112 个字符",
      sourceAppName: "Notion",
      sourceAppId: "notion.id",
      sourceAppIcon: "notion",
      kind: "text",
      tags: ["工作", "发布"],
      pinned: true,
    },
    {
      id: "go-middleware",
      title: "HTTP 超时与链路追踪中间件",
      text: "func WithTimeout(d time.Duration, next http.Handler) http.Handler {\n\treturn http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {\n\t\tctx, cancel := context.WithTimeout(r.Context(), d)\n\t\tdefer cancel()\n\t\tnext.ServeHTTP(w, r.WithContext(ctx))\n\t})\n}",
      source: "linux",
      date: formatDayLabel(0, 10, 31),
      size: "Go · 7 行",
      sourceAppName: "VS Code",
      sourceAppId: "com.microsoft.VSCode",
      sourceAppIcon: "vscode",
      kind: "code",
      tags: ["开发"],
      pinned: true,
    },
    {
      id: "repo-link",
      title: "UniClipboard 设计系统文档",
      text: "https://github.com/UniClipboard/UniClipboard/tree/main/app/desktop/boardui",
      source: "windows",
      date: formatDayLabel(0, 10, 14),
      size: "链接",
      sourceAppName: "Google Chrome",
      sourceAppId: "com.google.Chrome",
      sourceAppIcon: "chrome",
      kind: "text",
      tags: ["工作", "link"],
      pinned: false,
    },
    {
      id: "figma-shot",
      title: "主窗口三栏布局-2x.png",
      text: "主窗口三栏布局-2x.png",
      source: "phone",
      date: formatDayLabel(0, 9, 52),
      size: "2200 × 1440 · PNG · 418 KB",
      sourceAppName: "Figma",
      sourceAppId: "com.figma.Desktop",
      sourceAppIcon: "figma",
      kind: "image",
      tags: ["设计"],
      pinned: false,
    },
    {
      id: "release-bundle",
      title: "设计交付包 · 4 个文件",
      text: "界面规范-v2.4.pdf\n组件状态矩阵.csv\n暗色令牌对比表.png\n图标切图.zip",
      source: "windows",
      date: formatDayLabel(0, 9, 26),
      size: "4 个文件 · 18.6 MB",
      sourceAppName: "访达",
      sourceAppId: "com.apple.finder",
      sourceAppIcon: "finder",
      kind: "file",
      tags: ["设计", "工作"],
      pinned: false,
    },
    {
      id: "meeting-sync",
      title: "下午 14:30 交互走查会议室",
      text: "已预订 5 楼海棠会议室（14:30—15:30）。\n议题：Quick Panel 搜索高亮、标签筛选动效与设备页开关反馈。",
      source: "local",
      date: formatDayLabel(0, 8, 55),
      size: "54 个字符",
      sourceAppName: "Slack",
      sourceAppId: "com.tinyspeck.slackmacgap",
      sourceAppIcon: "slack",
      kind: "text",
      tags: ["工作"],
      pinned: false,
    },
    {
      id: "sql-query",
      title: "近 30 天同步延迟 P95 查询",
      text: "SELECT date(created_at) AS day,\n       COUNT(*) AS deliveries,\n       ROUND(AVG(latency_ms), 1) AS avg_ms\nFROM sync_events\nWHERE created_at >= datetime('now', '-30 days')\nGROUP BY day\nORDER BY day DESC;",
      source: "linux",
      date: formatDayLabel(1, 19, 12),
      size: "SQL · 7 行",
      sourceAppName: "VS Code",
      sourceAppId: "com.microsoft.VSCode",
      sourceAppIcon: "vscode",
      kind: "code",
      tags: ["开发"],
      pinned: false,
    },
    {
      id: "wechat-reply",
      title: "测试反馈：深色模式下搜索框边框对比度偏弱",
      text: "收到，下午把深色主题下输入框 hover/focus 描边和选中行背景再拉高一档，录屏确认后再合入。",
      source: "phone",
      date: formatDayLabel(1, 16, 40),
      size: "44 个字符",
      sourceAppName: "微信",
      sourceAppId: "com.tencent.xinWeChat",
      sourceAppIcon: "wechat",
      kind: "text",
      tags: ["设计", "工作"],
      pinned: false,
    },
  ];

  const rollingTemplates = [
    {
      title: "剪贴板历史搜索防抖阈值调整说明",
      text: "将本地模糊匹配防抖保持在 16ms 内，避免快速键入中文拼音时候选列表闪烁。",
      source: "local",
      app: ["Notion", "notion.id", "notion"],
      kind: "text",
      tags: ["工作"],
    },
    {
      title: "Docker Compose 本地联调配置",
      text: "services:\n  relay:\n    image: ghcr.io/uniclipboard/relay:dev\n    ports:\n      - \"8443:8443\"",
      source: "linux",
      app: ["VS Code", "com.microsoft.VSCode", "vscode"],
      kind: "code",
      tags: ["开发"],
    },
    {
      title: "组件圆角与阴影层级对照图.png",
      text: "组件圆角与阴影层级对照图.png",
      source: "local",
      app: ["Figma", "com.figma.Desktop", "figma"],
      kind: "image",
      tags: ["设计"],
    },
    {
      title: "多端设备配对文案校对表.csv",
      text: "多端设备配对文案校对表.csv\n多语言术语表-zh-en.xlsx",
      source: "windows",
      app: ["访达", "com.apple.finder", "finder"],
      kind: "file",
      tags: ["发布", "工作"],
    },
    {
      title: "Tailcat 直连与 DERP 回退指标说明",
      text: "局域网内优先直连（延迟 < 5ms）；跨网段自动切换中转节点并保留端到端加密。",
      source: "windows",
      app: ["Slack", "com.tinyspeck.slackmacgap", "slack"],
      kind: "text",
      tags: ["开发"],
    },
    {
      title: "图标规范与无障碍标签审查链接",
      text: "https://docs.uniclipboard.dev/design/accessibility-labels",
      source: "local",
      app: ["Google Chrome", "com.google.Chrome", "chrome"],
      kind: "text",
      tags: ["设计", "link"],
    },
  ];

  const entries = [...featured];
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
        tags: tpl.tags,
        pinned: false,
      });
    }
  }

  const quickEntries = [
    {
      ID: "sprint-review",
      Title: "Q4 桌面端发布检查清单",
      Text: featured[0].text,
      Kind: "文本",
      Source: "本机",
      Age: "刚刚",
      Tags: ["工作", "发布"],
      Favorite: true,
    },
    {
      ID: "go-middleware",
      Title: "HTTP 超时与链路追踪中间件",
      Text: featured[1].text,
      Kind: "代码",
      Source: "Linux 工作站",
      Age: "3分钟前",
      Tags: ["代码", "开发"],
      Favorite: true,
    },
    {
      ID: "repo-link",
      Title: "github.com/UniClipboard/UniClipboard",
      Text: featured[2].text,
      Kind: "链接",
      Source: "工作电脑",
      Age: "8分钟前",
      Tags: ["链接", "工作"],
    },
    {
      ID: "figma-shot",
      Title: "主窗口三栏布局-2x.png",
      Text: "主窗口三栏布局-2x.png",
      Kind: "图片",
      Source: "我的手机",
      Age: "15分钟前",
      Tags: ["设计"],
    },
    {
      ID: "release-bundle",
      Title: "设计交付包 · 4 个文件",
      Text: featured[4].text,
      Kind: "文件",
      Source: "工作电脑",
      Age: "28分钟前",
      Tags: ["设计", "工作"],
    },
    {
      ID: "meeting-sync",
      Title: "下午 14:30 交互走查会议室",
      Text: featured[5].text,
      Kind: "文本",
      Source: "本机",
      Age: "42分钟前",
      Tags: ["工作"],
    },
    {
      ID: "sql-query",
      Title: "近 30 天同步延迟 P95 查询",
      Text: featured[6].text,
      Kind: "代码",
      Source: "Linux 工作站",
      Age: "昨天",
      Tags: ["开发"],
    },
    {
      ID: "lost-archive",
      Title: "旧版切图归档.zip",
      Text: "旧版切图归档.zip",
      Kind: "文件",
      Source: "工作电脑",
      Age: "3天前",
      Tags: ["设计"],
      Lost: true,
    },
  ];

  return {
    deviceName: "MacBook Pro · 设计评审机",
    selected: "sprint-review",
    layout: "list",
    entries,
    tags: [
      { id: "工作", name: "工作", color: "blue", sidebar: true },
      { id: "开发", name: "开发", color: "green", sidebar: true },
      { id: "设计", name: "设计", color: "purple", sidebar: true },
      { id: "发布", name: "发布", color: "orange", sidebar: true },
    ],
    quickEntries,
  };
}

const args = parseArgs(process.argv);
const outPath = resolve(args.out);
mkdirSync(dirname(outPath), { recursive: true });
const seed = buildSeed(args.days);
writeFileSync(outPath, `${JSON.stringify(seed, null, 2)}\n`, "utf8");
console.log(
  `[seed] wrote ${seed.entries.length} history entries (${args.days}d) + ${seed.quickEntries.length} quick entries to ${outPath}`,
);
