# AI UI 自动录屏预览（`tools/uipreview`）

当 PR 修改 `app/desktop/**` 时，[`.github/workflows/ui-preview.yml`](../../.github/workflows/ui-preview.yml) 会自动执行以下闭环：

1. **30 天业务数据灌入（`seed.mjs`）**：生成包含文本、代码、链接、图片、文件、标签、收藏、多设备来源的 30 天合成业务数据（零个人隐私）。
2. **AI Diff 影响分析与剧本编排（`plan.mjs`）**：读取 `git diff`，调用 OpenAI 兼容接口（优先读取 `UI_PREVIEW_LLM_*` / `CODEX_*` / `OPENAI_*` / `DEEPSEEK_*`），判断受影响的桌面页面、深浅色与 Owner 检查点，生成结构化交互步骤；无 Key 或调用异常时自动降级为按变更路径映射的确定性剧本。
3. **无头录屏与光标动效合成（`cmd/recorder`）**：在 Ubuntu CI（`Xvfb` + `GDK_SCALE=2`）或本机 macOS 下启动带 `-tags ui_preview` 的 `unic-desktop-demo`，经 `mygo/plugins/automation` Unix socket 读取无障碍树并执行点击/输入/按键，同时以 24 fps 叠画平滑缓动鼠标轨迹与点击涟漪，输出 2x PNG 截图、H.264 MP4 与 PR 内联 GIF。
4. **回贴 PR 评论（`render-comment.mjs`）**：将素材发布到独立 orphan 分支 `ui-preview-assets`，并在 PR 中维护一条可覆盖更新的置顶预览评论（`<!-- unic-ui-preview -->`）。

## 本地一键体验

```sh
# 1. 编译预览宿主与录屏器
mkdir -p .build/ui-preview/bin
go build -tags ui_preview -o .build/ui-preview/bin/unic-desktop-demo ./app/desktop/cmd/unic-desktop-demo
go build -o .build/ui-preview/bin/recorder ./tools/uipreview/cmd/recorder

# 2. 生成 30 天合成数据 & 编排剧本
node tools/uipreview/seed.mjs --out .build/ui-preview/seed.json
node tools/uipreview/plan.mjs --base origin/main --head HEAD --out .build/ui-preview/plan.json

# 3. 录制 2x 截图 + MP4 + GIF（Linux 无头环境前置 xvfb-run -a -s '-screen 0 2560x1600x24' dbus-run-session --）
.build/ui-preview/bin/recorder \
  -demo-bin .build/ui-preview/bin/unic-desktop-demo \
  -seed .build/ui-preview/seed.json \
  -plan .build/ui-preview/plan.json \
  -out .build/ui-preview/out
```

## CI 环境变量与 Secrets

| 名称 | 类型 | 说明 |
|---|---|---|
| `CODEX_API_ENDPOINT` | Secret | Responses API 完整地址（与仓库发版工作流保持一致，配置后直连 `/responses`） |
| `CODEX_API_KEY` / `UI_PREVIEW_LLM_API_KEY` | Secret | LLM API Key（缺失时自动降级为确定性剧本） |
| `UI_PREVIEW_LLM_BASE_URL` / `OPENAI_BASE_URL` / `DEEPSEEK_BASE_URL` | Secret（可选） | 备用 OpenAI 兼容 Base URL |
| `UI_PREVIEW_LLM_MODEL` / `CODEX_MODEL` | Variable（可选） | 指定模型名，使用 `CODEX_API_ENDPOINT` 时默认 `gpt-5.6-luna` |
