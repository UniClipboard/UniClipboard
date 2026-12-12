# AI UI 自动录屏预览（`tools/uipreview`）

当 PR 修改 `app/desktop/**` 时，[`.github/workflows/ui-preview.yml`](../../.github/workflows/ui-preview.yml) 会自动执行以下闭环：

```text
git diff ─▶ seed.mjs (读取 fixtures/baseline.json 生成 30 天合成数据)
         ─▶ plan.mjs Stage 1 (LLM 分诊：supported / unsupported + 目标页面 + 可选 PR 定制假数据 seedOverlay)
         ─▶ recorder -dump-tree (Xvfb 下导出真实多窗口无障碍树)
         ─▶ plan.mjs Stage 2 (只从真实 nodeId 编排步骤；必要时 -dump-tree-after 续排卫星窗/弹窗)
         ─▶ recorder (多窗口同框 24fps 录制 + 缓动光标/点击涟漪 + 2x PNG / MP4 / GIF)
         ─▶ ui-preview-assets 分支托管（含 seed-overlay.json）+ render-comment.mjs 回贴置顶 PR 评论 + 自动打 ui-preview:custom-seed 标签
```

## 定位与边界

- **工作区和快捷面板**：`history`、`devices`、`audit`、`plugins`、`settings`、`quick-panel`。
- **独立浮窗**：`cue`（动作提示和悬停反馈）、`receive-cue`（模拟接收进度）、`stack`（控制条和前后切换）、`stack-cursor`（光标卡片）。对应实现改动会加入录屏目标，LLM 不可用时也一样。
- **浮窗预览数据**由 `unic-desktop-demo` 在内存中提供。Stack 切换只更改模拟选中项。实际插件动作、传输取消、全局快捷键、指针跟随和跨应用粘贴需要单独执行原生验收。
- **失败传输**（`transfer-failure`）：历史工作区只加载一条合成失败记录。固定剧本关闭真实传输浮层并等待 9 秒，重新打开确认底部提示，再移除记录并确认传输入口消失。
- **明确不覆盖的流程**：首次安装向导（`setup`）、系统托盘菜单、原生 OS 权限弹窗、需真实 `unicd` IPC 联动的流程。这类改动必须在 Stage 1 诚实返回 `coverage: "unsupported"` 并跳过录屏，交由 `make desktop-e2e` 承接，**宁可不录，绝不硬录无关画面**。

## 常见故障排查矩阵（新会话 / 新维护者速查）

| 现象 | 排查方式 | 根因与修复方向 |
|---|---|---|
| 评论显示 `🟡 fallback (llm-error)` | `gh run view <run-id> --log \| grep "\[plan\]"` | 检查 CI Secrets `CODEX_API_ENDPOINT` / `CODEX_API_KEY` 是否有效，以及 `plan.mjs` 的 Responses API 返回解析。 |
| 录出的视频与 PR 改动无关 | 检查评论顶部 `page` 与 `steps` 表 | 1) 若改动页面未接入 `unic-desktop-demo`，补充预览页面与样本；2) 若属于未覆盖流程（如 `setup`），在 `plan.mjs` Triage Prompt 中明确列为 `unsupported`。 |
| 某一步标 `❌` 未命中 | 查看 artifact 中的 `plan.json` 与 `tree-*.json` | 确认目标控件是否在初始树中；若是点击后才弹出的弹窗/菜单/卫星窗，检查 Round 2 `-dump-tree-after` 是否触发。 |
| 弹出卫星窗/浮窗被裁切或拍不到 | 检查 `tree-*-after.json` 中 `windows` 数量 | `recorder` 通过 `captureComposite` 拼合所有 `Visible && Kind=="content"` 窗口并按最大帧建画布；确认新窗口是否使用 `mygo` content/flyout 窗口。 |

## 新增桌面页面时的接入清单

仓库的 `TestPreviewPagesStayInSync`（[`cmd/recorder/contract_test.go`](cmd/recorder/contract_test.go)）检查每个 `view.go` 工作区都有预览入口，并确保 `desktopdemo` 与 `plan.mjs` 的完整目标清单一致。新增桌面工作区时：

1. Render the workspace through the production Desktop view. Add synthetic data in `app/desktop/internal/desktopdemo/fixtures/` and implement any new local API routes in `desktopdemo/demoapi` using the production DTOs.
2. Register the opening workspace in `desktopdemo/demo.go` and in the `VALID_PAGES`, triage prompt, and fallback targets in `plan.mjs`.
3. Add a content assertion to `TestDemoProductionWorkspaces`. Its route log must contain zero missing routes.
4. Run the workspace and planner guards with the command below.

```sh
mkdir -p .build/ui-preview/receipt
TMPDIR=/private/tmp UNIC_DEMO_RECEIPT_DIR="$PWD/.build/ui-preview/receipt" \
  go test -race -count=1 ./app/desktop/internal/desktopdemo ./tools/uipreview/cmd/recorder
```

The workspace guard renders the production composition in a software view. It writes a JSON receipt with the registered routes exercised by the guard. Audit includes CPU and memory trends, time-range selection, and resident and on-demand background processes. The plugin marketplace and cloud usage use synthetic catalogue and account data.

## 品味反馈沉淀闭环

1. Owner 在 PR 预览评论中看视频/截图后，留下一句具体的视觉或交互反馈。
2. Agent 将其转化为持久化的回归约束：几何/对比度/多语言布局类沉淀进 `app/desktop/designspec/*.toml`（由 `TestDesignSpecLaws` 守卫）；交互防闪烁/状态回写类沉淀进 `app/desktop/internal/desktopui/*_stability_test.go`。
3. **录屏负责发现新问题，DesignSpec / 单测负责永不复发**。

## 本地一键复现

```sh
# 1. 编译预览宿主与录屏器
mkdir -p .build/ui-preview/bin
go build -tags ui_preview -o .build/ui-preview/bin/unic-desktop-demo ./app/desktop/cmd/unic-desktop-demo
go build -o .build/ui-preview/bin/recorder ./tools/uipreview/cmd/recorder

# 2. 生成 30 天合成数据 & 两阶段编排剧本（含真实无障碍树采样）
node tools/uipreview/seed.mjs --out .build/ui-preview/seed.json
node tools/uipreview/plan.mjs \
  --base origin/main --head HEAD \
  --recorder-bin .build/ui-preview/bin/recorder \
  --demo-bin .build/ui-preview/bin/unic-desktop-demo \
  --seed .build/ui-preview/seed.json \
  --out .build/ui-preview/plan.json

# 3. 录制 2x 截图 + MP4 + GIF（Linux 无头环境前置 xvfb-run -a -s '-screen 0 2560x1600x24' dbus-run-session --）
.build/ui-preview/bin/recorder \
  -demo-bin .build/ui-preview/bin/unic-desktop-demo \
  -seed .build/ui-preview/seed.json \
  -plan .build/ui-preview/plan.json \
  -out .build/ui-preview/out
```

## CI 环境变量与自动清理

| 名称 | 类型 | 说明 |
|---|---|---|
| `CODEX_API_ENDPOINT` | Secret | Responses API 完整地址（与仓库发版工作流一致，配置后直连 `/responses`） |
| `CODEX_API_KEY` / `UI_PREVIEW_LLM_API_KEY` | Secret | LLM API Key（缺失时自动降级为确定性剧本） |
| `UI_PREVIEW_LLM_BASE_URL` / `OPENAI_BASE_URL` / `DEEPSEEK_BASE_URL` | Secret（可选） | 备用 OpenAI 兼容 Base URL |
| `UI_PREVIEW_LLM_MODEL` / `CODEX_MODEL` | Variable（可选） | 指定模型名，使用 `CODEX_API_ENDPOINT` 时默认 `gpt-5.6-luna` |

- **定制假数据实时注入与周度沉淀**：
  - 当 PR 改动涉及 `history`、`quick-panel` 或 `devices` 且基线 [`fixtures/baseline.json`](fixtures/baseline.json) 缺少能复现本次边界场景的样本时，`plan.mjs` Stage 1 会实时生成增量 `seedOverlay`（经 `seed-overlay.mjs` 白名单校验后注入 `seed.json` 顶部），并将 `seed-overlay.json` 随素材提交至 `ui-preview-assets` 分支，同时自动为 PR 打上 `ui-preview:custom-seed` 标签。
  - [`.github/workflows/ui-preview-harvest-seed.yml`](../../.github/workflows/ui-preview-harvest-seed.yml) 每周一（及手动 `workflow_dispatch`）批量扫描带有 `ui-preview:custom-seed` 且已合并的 PR，通过 `harvest-seed.mjs` 将样本去重沉淀到 `fixtures/baseline.json` 的 `edgeCases` 分组、跑完校验后自动开 PR，并将源 PR 标签切换为 `ui-preview:seed-harvested`。
- **素材分支清理**：[`.github/workflows/ui-preview-cleanup.yml`](../../.github/workflows/ui-preview-cleanup.yml) 每周自动清理 `ui-preview-assets` 分支中已关闭/合并超过 30 天的 PR 素材目录并压缩历史（跳过仍带有 `ui-preview:custom-seed` 待收割标签的 PR），防止仓库体积膨胀。
