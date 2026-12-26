# 桌面应用

> **Before any Helper change**, read the [Helper UI memory rule](../../docs/architecture/desktop-runtime.md#helper-ui-idle-memory).
> This includes `cmd/unic-helper`, `internal/helper`, `internal/resident`,
> `internal/cuehelper`, `internal/cuenative`, `internal/quickpanel` and shared dependencies.
> Cue, the Quick Panel hold progress ring and other host UI interactions
> must add near-zero resident memory while hidden. For UI changes, verify
> [idle memory before first display and after repeated use](../../docs/architecture/desktop-benchmark.md#helper-ui-idle-memory-checks).
> Include any UI cost moved to a window process or `unicd`.

先读 [README](README.md)。本目录是 `engine` 的桌面宿主，Go 代码里的约束：

- `internal/` 下的包只供桌面端使用；核心（根上的 `engine`、`internal/`）不能 import 本目录，`go test ./engine` 会检查。
- 命令：`go build -o unic ./app/service/cmd/unic && go build -o unicd ./app/service/cmd/unicd`；第二个本地节点 `UNIC_HOME=/tmp/unicA ./unicd`。
- HTTP `/v1` 的响应形状是对外约定（CLI、GUI、`curl --unix-socket`），改动须同步客户端与契约；按根目录约定，发布前不保留兼容分支。普通状态不含票据，审批强制携带指纹与修订，见[身份与信任](../../docs/architecture/identity-and-trust.md)。
- 事件和日志不得携带剪贴板内容；`Info` 只写 `text` / `image` / `N files` 这类种类。
- 剪贴板适配（`../../internal/clipboardintegration/clipboard.go`）遵循契约第 8 节的观察/应用协议，改动前先读它。

- Build the graphical program with `go run ./app/desktop/build -out dist`. The service and CLI belong to `app/service/`.

- Quick-panel system interaction follows the [Desktop contract](../../docs/contracts/desktop-quick-panel-contract.md). Keep OS target identity and synthetic input in the Desktop host; service and Engine must not own them.

- Use `make desktop-e2e` as the canonical Desktop acceptance entry. Add declarative cases and regenerate the [catalogue](e2e/CASES.md); follow the [evidence contract](../../docs/contracts/desktop-e2e-contract.md). Native-window recordings do not establish OS focus or cross-application paste.

- Follow the [Desktop E2E runtime rules](e2e/README.md#runtime-budget) when adding or changing cases or CI shard assignments. Measure affected cases in the hosted ten-PR batch and review any case that reaches the review threshold.

## UI 稳定性约定（适用于全部桌面页面：历史、设备管理、设置、插件及弹窗）

- **局部变更不得引起整页刷新或无关组件闪灰**：用户触发单次局部写操作（如切换设备同步策略/路径开关、切换设置项、收藏/打标签/复制等）时，不得让同页无关按钮、开关或工具栏出现视觉重绘/闪灰。
- **分离防重入与视觉忙碌态**：写操作并发互斥必须在动作入口立即检查 `l.busy`（`mutate` 内部已拦截），但**严禁**将控件的视觉 `Disabled`、`Opacity` 或「正在处理…」瞬态提示直接绑定到瞬时 `l.busy`；视觉禁用与忙碌提示必须经过延迟阈值（`l.showBusy()`、`showForegroundLoading()`，`120ms`）再生效，避免本地毫秒级 RPC 引起 1 帧整页闪灰或状态胶囊抖宽。
- **写操作结果就地回写，禁止丢弃返回值等待整页重拉**：本地写接口（如 `SetBindingSync`、`UpdateChannel`、`RenamePeer`、`SaveConfig` 等）返回最新状态时，必须在 `mutate` 清除 `l.busy` 前就地回写到本地视图状态（开关与策略类切换应支持即时更新与失败回滚），再由后台刷新对账；严禁丢弃写接口返回值而依赖全量 `loadHistory`/`Status` 刷新，避免出现「忙碌态已结束但界面仍显示旧值」的空窗帧或 Switch 滑块来回弹跳。
- **禁止在 `busy` / `loading` 期间卸载控件**：工具栏按钮、标签移除按钮、卡片快捷操作等在忙碌期间必须保持占位，仅通过 `Disabled` 或回调拦截禁交互，严禁用 `if !busy` 跳过渲染，避免即时模式 Flex/居中布局横向跳动。
- **悬停反馈禁止引起布局重排与页面抖动（Hover Layout Stability）**：指针悬停触发的详情提示、摘要气泡或状态说明**严禁**插入普通文档流（如在 `ui.Column`/`ui.Row` 中条件追加节点撑高卡片并将下方刻度、指标卡片或整页向下推挤）；悬停详情必须渲染在脱离文档流的浮动浮层（`ui.Overlay` + `AttachTo` + `PassThrough()` + `Role(ui.RoleTooltip)`）或固定高度预留槽位中，确保悬停前后全页非浮层控件/区域/文本 `Bounds` 零位移、目标与浮层外严格零像素漂移，且移开光标后完全恢复初始帧像素。
- **状态变更禁止插入条件行撑高布局（State-Transition Zero Height Shift）**：严禁在列表行、侧栏条目、详情头部或卡片流中通过条件渲染插入平时不可见的新行（如仅在异常、版本落后或提醒态才出现的提示行），导致单个条目高度异于兄弟行或整体页面高度跳变并将下方区块推挤下移；状态提醒必须通过行内胶囊/徽章、固定高度槽位、已有控件态变或脱离文档流的浮层/弹窗呈现，确保状态切换前后容器高度与下游控件纵坐标零位移（由 `laws.toml` `[state_stability]` 与 `interactions.toml` `[[state_interactions]]` 的 `TestDesignSpecStateStability` 强制门禁）。
- **内容缓存按内容变化失效，不按元数据 `Revision` 失效**：仅当条目的 `Kind`、`TotalBytes`、`Parts` 变化或旧缓存处于错误态时才调用 `dropDetail` 清理 `l.details`；收藏、标签、同步状态等元数据变更不得清空已加载预览或重复拉取 `/content`。
- **回归验证**：在任何桌面页面新增或修改交互写操作、开关、策略切换或工具栏控件时，需在单元测试中用 `ui.Tester` 逐帧校验：快路径（`< 120ms`）无关控件像素与 `Disabled` 零闪烁、控件 `Bounds` 零位移、写完成后无旧值空窗帧、并发点击仍被 `l.busy` 拦截，以及元数据变更不触发多余内容请求（参考 `internal/desktopui/copy_stability_test.go` 与 `internal/desktopui/devices_stability_test.go`）。
- **声明式设计规范门禁（`app/desktop/designspec/`）**：桌面端所有已注册页面（含 `audit:perf`）、底部悬浮 Cue 胶囊（`cues.toml`：Action Cue、Receive Progress、Morph 过渡与 Floating Stack Cue）与交互稳定性契约（含 `laws.toml` `[hover]` 全局悬停零位移定律、`[state_stability]` 状态切换零增高定律、`[popup_stability]` 右键菜单滚动关闭与防原点瞬移定律，以及 `interactions.toml` 对应契约）由 `app/desktop/designspec/*.toml` 统一声明，并通过 `TestDesignSpecLaws` / `TestDesignSpecCue*` / `TestDesignSpecInteractions` / `TestDesignSpecHoverSweep` / `TestDesignSpecStateStability` / `TestDesignSpecPopupStability` 在常规 `go test` 与合并后每 10 个 PR 的全矩阵 CI 中强制校验（覆盖亮/暗双主题、俄语膨胀文案、窄窗、44 DIP 胶囊几何与圆角、内区 `ΔRGB ≤ 2`、WCAG 对比度、图标占比与兄弟尺寸一致性、`zero_pixel_diff_outside`、`<120ms` 防闪灰、悬停零布局位移与移开像素全恢复，以及滚动/重建时右键菜单零 `(0,0)` 瞬移与容器外零像素泄漏）。新增底部 Cue 时须复用 `cue.PaletteFor` 与 `cue.PillHeight`、挂载 `RoleToolbar` 并在 `cues.toml` 注册；将新的视觉/动效反例沉淀为门禁规则时遵循 [`unic-ui-gate`](../../.agents/skills/unic-ui-gate/SKILL.md) 流程。**严禁**在修改业务 UI 时未经审批放宽 `app/desktop/designspec/*.toml` 的容差、删除语种/视口/锚点或跳过 `TestDesignSpec*` 测试。
- **AI UI 自动录屏预览（`tools/uipreview/`）与 PR 描述视觉证据**：Dispatch `.github/workflows/ui-preview.yml` manually to capture 2x screenshots and MP4/GIF previews.新增桌面工作区页面或排查录屏异常时，遵循 [`tools/uipreview/README.md`](../../tools/uipreview/README.md) 维护手册，并确保 `TestPreviewPagesStayInSync` 守卫测试通过。凡涉及桌面 UI 或交互变更的 PR，须遵循 [PR 视觉证据规则](../../.agents/rules/pre-pr-ui-evidence.md)，使用 `gh pr create --attach` 或 `gh pr edit --attach` 在 **PR 描述**中附带截图或视频以供人工 Gate 4 视觉验收。
