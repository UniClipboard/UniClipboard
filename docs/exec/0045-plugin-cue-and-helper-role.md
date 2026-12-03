# 执行计划：0045 可插拔 Cue 轻提示、宿主意图 Action 与 `unic-helper` 角色

- 状态：P0–P4 工程实现与自动化测试已完成；P5 真机/VM 原生图形会话验收已完成 N02（Windows 11 ARM64）、N03（Linux X11 无托盘）、N04（Linux Wayland `niri 25.11` 无托盘）、N05（升级与轻量模式）全部通过，N01（macOS 27.0 arm64）完成不抢焦点、`Space` 热键注册、`--cue-trigger` 打开浏览器与自动过期零残留验证（解锁桌面下的真实物理 `Space` 触发与悬停待人工复核）。
- 日期：2026-12-03
- 决策：[0045 · Pluggable Action Cue, Host-Intent Actions, and `unic-helper` Role](../decisions/proposed/0045-plugin-cue-and-helper-role.md)
- 原型：[`prototype/cue.html`](../../prototype/cue.html)
- 代码基线：`a4bbc463f46d8741b3e6572de4faabeb74f0506a`（分支 `design/plugin-action-prompt`）
- 阶段提交回执：
  - **P0**：`f80cd40` — 冻结 4 份公共契约并落地 `desktop.cue` 配置与越界校验（`go test -race ./internal/localconfig/...`、`docscheck` 通过）。
  - **P1**：`f2e3feb41` — 落地插件 SDK / RPC / Lua / Engine 静态校验、零唤醒 Cue 匹配、`open_url` 宿主意图与内置 `builtin.openurl`（`plugin` / `pluginproc` / `luaplugin` / `builtinopenurl` / `engine` `-race` 全通过）。
  - **P2**：`395302c50` — 落地 `unicd` 纯内存单槽位 Cue、TTL 与悬停 keepalive、`cue.updated`/`cue.cleared` 无正文事件、`/v1/cue*` 路由与原子触发并发防重（`localconfig` / `localapi` / `app/service` `-race` 与 `make build-headless` 全通过）。
  - **P3**：`b3f88dc12` — 完成 `unic-tray` → `unic-helper` / `desktopprocess.Helper` 重命名、旧版 `tray` 残留清理（`RetireLegacyTray`）与可选系统托盘降级（`app/desktop/...` 测试与标准/split 构建全通过）。
  - **P4**：`54118fcf0` — 落地短命 `unic-desktop --cue`（BoardUI Floating Pill、`Panel: true` + `ShowInactive()`）、`--cue-trigger`、`unic-helper` 临时 `Space` 热键动态注册与立即注销、`desktopui` `open_url` 历史菜单执行、Cue 设置项与内置 `builtin.openurl` 开关（`app/desktop/...` 测试与 `unic-helper` 依赖边界检查全通过）。
- 落地目标：[Action 契约](../contracts/clipboard-action-contract.md)、[插件契约](../contracts/plugin-contract.md)、[插件 RPC 契约](../contracts/plugin-rpc-contract.md)、[本机服务契约](../contracts/local-service-contract.md)、[流水线与本机历史](../architecture/pipeline.md)、[桌面运行时架构](../architecture/desktop-runtime.md)
- 授权与证据边界：本文档为分阶段实施与验收计划，不代表任何功能或真机原生验收已完成；无头进程测试仅证明协议与状态机，不替代真实图形会话（不抢焦点、热键动态注销、无托盘 Linux、默认浏览器拉起）的原生验收。

> The receipts below describe the builds under test at the time. The follow-up integration uses the current single-binary Desktop distribution. The legacy tray and Helper share the same profile lock. The previous split-build and native results apply to their recorded builds.

## Follow-up integration verification

- The production headless acceptance runs two paired service processes. It checks that a received URL produces a Cue for an available history item, that consumption returns one open intent, and that a retry neither consumes another Cue nor creates another history item.
- The Desktop process acceptance runs with a nonvisual host. The separate two-build upgrade fixture checks retirement of a verified legacy tray, acquisition of the same lock inode by Helper, and retention of unrelated or unverified processes.
- The Engine and affected packages run their existing race checks on macOS ARM64. The single-binary Desktop and the two headless executables build for macOS, Linux, and Windows ARM64.
- Native pointer pass-through, foreground focus, and physical shortcut delivery for the follow-up build remain pending. The earlier native receipts below identify their own builds.

---

## 1. 目标与核心不变量

在不破坏既有 Go/Lua 插件兼容性、不向 `unic` / `unicd` 引入任何 UI 或图形会话依赖的前提下，完成：
1. 可插拔的 `cue` 轻提示插件契约（`placement = "cue"`、`[actions.cue]` 零唤醒声明式匹配、`effect = "open_url"` 受控宿主意图）与内置插件 `builtin.openurl`。
2. `unicd` 侧纯内存、不含正文的 Cue 单槽位协调与本地 HTTP/事件协议。
3. 桌面后台角色 `unic-tray` 重命名为 `unic-helper`，将系统托盘图标降级为可选子能力，兼容无托盘 Linux 桌面。
4. 按需拉起、用完即退出的短命 mygo 进程 `unic-desktop --cue`（屏幕中下方 Floating Pill 胶囊），以及 Cue 存活期临时 `Space` 热键与公开命令 `unic-desktop --cue-trigger`。

核心不变量：
1. **单向依赖不变**：Desktop → `unicd`；`unicd` 绝不拉起 GUI 进程，不调用系统浏览器，[Engine 边界测试](../../engine/boundary_test.go) 保持零 UI 传递依赖。
2. **零静默打开**：`open_url` 仅在显式用户触发 `RunAction` 时产生；自动 `captured`/`received` 阶段与 CLI 默认行为均绝不静默打开 URL。
3. **隐私边界**：`CueSlot`、`/v1/events`（`cue.updated` / `cue.cleared`）、日志与可观测指标绝不携带剪贴板正文或 URL；`ActionResult.Effect.URL` 仅存在于触发请求的同步响应体中。
4. **未命中零开销**：不满足 `origins`、`accepts`、`required_tags` 或 `Persist=false`（含 `builtin.security` 拦截与去重接收）的条目，绝不唤醒任何插件进程或 Lua VM。
5. **临时热键零残留**：`desktop.cue.shortcut`（默认 `Space`）仅在 Cue 可见期间由 `unic-helper` 动态注册；在超时、触发、关闭、`cue.cleared` 或 `unic-helper` 退出的所有路径上必须立即反注册，平时绝不拦截空格键。
6. **Cue 零常驻占用**：`unic-desktop --cue` 非活跃时无后台进程、无隐藏窗口、无 GPU 上下文。

---

## 2. 分阶段实施路线（P0 → P5）

每个阶段均可独立提交、独立跑通 `go test -race ./...` 与对应边界验证，降低跨模块返工风险。

### P0 · 契约冻结与配置模型

**目标**：先冻结公共契约字段与配置 Schema，避免实现期口径漂移。

| 涉及路径 | 改动内容 |
|---|---|
| `docs/contracts/clipboard-action-contract.md` | 增补 `placement = "cue"`、`ActionCueSpec`、`icon`、`effect`（`commit_text` / `open_url`）、`OpenURL` 校验规则、无新历史语义与隐私约束。 |
| `docs/contracts/plugin-contract.md` | 增补 `builtin.openurl` 保留 ID、清单 `[[actions]]` 新字段及向后兼容规则。 |
| `docs/contracts/plugin-rpc-contract.md` | 增补 `ActionSpec` 新字段与 `plugin.run_action` 的 `open_url` 响应载荷格式。 |
| `docs/contracts/local-service-contract.md` | 增补 `GET /v1/cue`、`POST /v1/cue/{cue_id}/dismiss`、`POST /v1/cue/trigger` 与事件 `cue.updated` / `cue.cleared`。 |
| `internal/localconfig/config.go`, `config_test.go` | 新增 `Desktop.Cue` 配置结构：`enabled`（默认 `true`）、`duration_ms`（默认 `5000`，范围 `2000..15000`）、`shortcut`（默认 `"Space"`，`""` 表示禁用）；完善 TOML 解析、默认值与越界校验单测。 |

**阶段门禁**：`go test -race ./internal/localconfig/...` 与 `go run ./tools/docscheck` 通过。

---

### P1 · 插件 SDK、RPC、Lua、Engine 与 `builtin.openurl`

**目标**：在核心层完整落地可插拔 Cue 契约与 `open_url` 宿主意图，支持内置 Go、外部 Go RPC 与 Lua 三种插件形态。

| 涉及路径 | 改动内容 |
|---|---|
| `plugin/plugin.go`, `plugin/serve.go` | 1) 扩展 `ActionSpec`（`Icon`、`Effect`、`Cue *ActionCueSpec`）与常量 `ActionPlacementCue`、`ActionEffectCommitText`、`ActionEffectOpenURL`；2) 扩展 `ActionContext` 新增 `OpenURL(string) error`；3) 在 `plugin.Serve` 中按 `effect` 校验并转发结果。 |
| `plugin/rpc/messages.go`, `plugin/rpc/rpc_test.go`, `internal/pluginproc/` | 扩展握手 `ActionSpec` 与 `plugin.run_action` 响应体（携带 `effect` 与 `url`）；保持旧版本/省略字段向后兼容；补齐 RPC 编解码与互操作单测。 |
| `internal/luaplugin/luaplugin.go` | 解析 Lua 表中 `icon`、`effect`、`cue = {origins=..., required_tags=..., priority=...}`；为 `run_action(ctx)` 注入 `ctx:open_url(url)`；补齐 Lua 沙箱单测。 |
| `engine/plugins.go`, `engine/action.go`, `engine/types.go`, `engine/pipeline.go` | 1) 实现 `ActionSpec` 静态校验（`bar`/`cue` 必填配对、`origins` 排除 `action`、`icon` 词表、`open_url` 时 `post_actions` 仅允许省略/`none`/`notify`）；2) 扩展 `ActionResult` 新增 `Effect *ActionEffect`；3) `open_url` 执行路径：校验 UTF-8、长度 ≤ 8 KiB、无控制字符/空白、严格 `http://`/`https://` 且 host 非空；不写入历史记录、不记录 URL 日志；4) 实现零唤醒内存匹配辅助方法 `MatchCueActions(item, tags)`：仅匹配已持久化条目，按 `Priority` 降序 → `plugins.order` → `Key` 排序并截断至最多 3 项；5) 仅在匹配时发射不含正文的 Cue 匹配结果回调/事件。 |
| `internal/plugins/builtinopenurl/` | 新增内置插件 `builtin.openurl`：从前 64 KiB 文本提取首个合法 `http(s)://` URL 调用 `OpenURL`；声明 `placements = ["cue", "history.item_menu"]`、`effect = "open_url"`、`cue = {origins: ["remote_device"], required_tags: ["builtin:link"], priority: 100}`；补齐提取边界单测（多链接、带括号/标点结尾、非 http scheme 忽略）。 |
| `engine/action_test.go`, `engine/plugins_test.go`, `engine/plugins_proc_test.go`, `engine/lua_test.go`, `engine/boundary_test.go` | 覆盖全部静态校验、零唤醒、安全拦截（`Persist=false`）、`open_url` 合法/非法 URL、双调用拒绝、不建历史、外部 Go 子进程与 Lua 端到端测试。 |

**阶段门禁**：`go test -race ./plugin/... ./internal/luaplugin/... ./internal/plugins/builtinopenurl/... ./engine/...` 全通过。

---

### P2 · `unicd` 无头 Cue 单槽位、事件流与本地 API

**目标**：让 `unicd` 成为 Cue 状态的唯一事实源，同时保持 100% UI-free。

| 涉及路径 | 改动内容 |
|---|---|
| `internal/localapi/cue.go`, `internal/localapi/api.go` | 定义 `CueSlot`、`CueActionItem`、`CueTriggerRequest`、`CueTriggerResponse`、`ActionEffect` DTO 及客户端方法（`Cue`、`DismissCue`、`TriggerCue`）。 |
| `app/service/internal/host/node.go`, `app/service/internal/host/cue.go`, `app/service/internal/host/events.go` | 1) 默认装配 `builtin.openurl`（支持配置关闭与设置页管理）；2) 维护内存单槽位 `CueSlot` 与 TTL 定时器（尊重 `desktop.cue.enabled` 与 `duration_ms`）；3) 新命中原子替换槽位并广播 `cue.updated`；超时/关闭/消费清空槽位并广播 `cue.cleared`；4) 实现原子消费触发逻辑：校验可选 `cue_id` 防误触旧槽位，未传 `action_key` 取 `Actions[0]`，并发触发保证至多执行一次 `RunAction`；5) 复核事件与日志不含 URL/正文。 |
| `app/service/internal/server/server.go`, `app/service/internal/server/api_test.go` | 注册 `GET /v1/cue`、`POST /v1/cue/{cue_id}/dismiss`、`POST /v1/cue/trigger`（开启 `DisallowUnknownFields` 与请求体上限）；补齐并发竞争与过期边界测试。 |
| `app/service/cmd/unic/` | `unic action run` 适配 `ActionResult.Effect`：默认打印受控意图信息而不静默拉起浏览器（保留无头安全边界）。 |

**阶段门禁**：`go test -race ./internal/localapi/... ./app/service/...` 全通过；`make build-headless` 通过且确认无 UI 依赖。

---

### P3 · `unic-tray` → `unic-helper` 重命名与无托盘降级

**目标**：先完成后台会话代理的角色更名与无托盘解耦，确保基础设施稳定后再接入 Cue。

| 涉及路径 | 改动内容 |
|---|---|
| `app/desktop/cmd/unic-tray/` → `app/desktop/cmd/unic-helper/` | 迁移并重命名独立无窗口后台可执行文件（命令名、日志前缀、telemetry role 标识均切至 `unic-helper` / `helper`）。 |
| `app/desktop/internal/desktopprocess/` | 1) `RoleTray ("tray")` → `RoleHelper ("helper")`，可执行文件名与安装清单 SHA-256 切换为 `unic-helper`；2) 新增升级过渡清理逻辑：首次启动时安全回收旧版本残留的 `tray` 锁与进程。 |
| `app/desktop/cmd/unic-desktop/` | 更新角色启动、IPC 路由、进程名与设置页引用；系统托盘图标初始化封装为**可选子模块**——当 `desktop.tray == false` 或 Linux 桌面无 StatusNotifierItem / AppIndicator 宿主时，记录非致命日志并继续正常运行事件订阅与快捷键。 |
| `Makefile`, `.github/workflows/`, 打包脚本与 `app/desktop/e2e/` | 同步构建目标、split-build 产物名、CI 与既有进程 E2E 测试中的 `unic-tray` / `tray` 引用。 |

**阶段门禁**：`go test -race ./app/desktop/...` 全通过；三平台交叉构建（macOS / Windows / Linux）通过；隔离进程 E2E 验证无托盘环境下 `unic-helper` 正常启动并回收旧 `tray` 残留。

---

### P4 · 按需短命 `unic-desktop --cue`、`--cue-trigger` 与临时 `Space` 热键

**目标**：交付完整桌面端 Cue 交互闭环，视觉与动效严格对齐 [`prototype/cue.html`](../../prototype/cue.html)。

| 涉及路径 | 改动内容 |
|---|---|
| `app/desktop/internal/cue/`（新建） | 1) `Cue` 控制器与状态机（倒计时、悬停暂停、活跃期就地刷新、关闭/消费退出）；2) 基于 BoardUI 语义 token 的 mygo Floating Pill 渲染（44 DIP 高、全圆角胶囊、蓝色 Accent 主按钮 + 快捷键徽章 + 细分割线 + 最多 2 个幽灵次要按钮 + 外圈 SVG/矢量环形倒计时关闭按钮，仅展示动作标题）；3) 屏幕中下方定位与**不抢占前台焦点**的原生窗口属性适配（macOS `NSWindowStyleMaskNonactivatingPanel` / Windows `WS_EX_NOACTIVATE` + `SW_SHOWNOACTIVATE` / Linux X11 & Wayland 浮层适配）；4) 图形会话内的安全 `open_url` 执行器（再次防线校验 `http(s)://` 后调用 OS 默认浏览器）。 |
| `app/desktop/cmd/unic-desktop/main.go`, `roles.go`, `roles_native.go` | 1) 新增公开入口 `--cue`（单实例 profile 锁 + 私有 IPC 刷新，超时/点击/关闭/`cue.cleared` 后立刻退出进程）；2) 新增公开触发入口 `--cue-trigger`（调用 `POST /v1/cue/trigger`，无活跃槽位空操作退出，有返回 `open_url` 则在当前图形会话打开浏览器）；3) 主窗口与历史右键菜单同步支持 `ActionResult.Effect`（在历史菜单点 `builtin.openurl` 同样打开浏览器）。 |
| `app/desktop/cmd/unic-helper/`（含动态热键管理） | 1) 订阅 `unicd` `/v1/events` 的 `cue.updated` 与 `cue.cleared`；2) 收到 `cue.updated` 时按需拉起或通过 IPC 刷新 `unic-desktop --cue`，并**临时注册** `desktop.cue.shortcut`（默认 `Space`）；3) 收到 `cue.cleared`、触发完成、超时或退出时**立即反注册**临时热键（带 `defer` 与进程退出兜底，杜绝残留拦截空格键）；4) 动态注册失败（如 Wayland 无权限）时静默降级为鼠标点击 + `--cue-trigger`。 |
| `app/desktop/internal/desktopui/settings.go` | 在设置页补充 Cue 开关、持续时长与快捷键配置项，复用既有 revision-checked 配置保存；在插件页展示内置 `builtin.openurl` 并支持用户开关。 |

**阶段门禁**：
- `go test -race ./...` 全绿；
- 隔离进程 E2E（含假 URL opener 与非视觉桩）覆盖：按需拉起 → 活跃期覆盖刷新 → 点击主/次动作 → 快捷键触发 → 并发防重 → 超时退出零残留进程 → `--cue-trigger` 无活跃槽位空操作。

---

### P5 · 真机原生验收与活文档落地

**目标**：完成跨平台真实图形会话验证，并将已验证结论落地至活文档与契约。

#### 真机原生验收矩阵（须实测记录回执，不可用无头桩替代）

| 编号 | 平台 / 会话 | 验收场景 | 实测结果（2026-12-03） |
|---|---|---|---|
| N01 | macOS（macOS 27.0 arm64） | 弹出 Cue 且不抢焦点、`Space` 注册/触发默认浏览器、退出后释放、自动过期零残留、悬停暂停、关闭插件不弹出。 | **部分通过**：隔离实测 `unic-helper` 启动、`NSWindowStyleMaskNonactivatingPanel` 不抢前台焦点（`lsappinfo front` 未变更）、Carbon `Space` 热键无报错注册、`unic-desktop --cue-trigger` 调用 `open` 并退出 Cue、2000ms 自动过期零残留进程均通过；因宿主处于 `loginwindow` 且 Parallels macOS VM 锁屏，解锁桌面下的物理 `Space` 键触发与悬停暂停待解锁后复核。 |
| N02 | Windows 11（Parallels Windows 11 26200 ARM64 交互桌面） | 双节点真实 `builtin.tailcat` 配对同步 URL → `WS_EX_NOACTIVATE` 不抢外部 WinForms `TextBox` 焦点 → `SendInput` `Space` 拉起真实 Microsoft Edge 并命中本地 HTTP 回调且 Cue 退出 → 立即释放 `Space` 在编辑器输入空格 → 200% DPI 悬停 3.2s 越过 2.5s TTL 存活 → 点击主按钮拉起 Edge 并退出 → 热重载关闭 `builtin.openurl` 不再弹出。 | **PASS (8/8)** |
| N03 | Linux X11（Fedora 44 ARM64 VM，`Xvfb :97 +extension XTEST`，无系统托盘） | 无托盘 `unic-helper` 正常运行 → 双节点 `builtin.tailcat` 同步 URL → Cue 弹出在 `(539,708,202x44)` 且不抢外部 PyGTK3 `Gtk.TextView` 焦点 → `XTest` `Space` 触发 `xdg-open` 并退出 Cue（空格不落入编辑器）→ 立即释放 `Space` 编辑器收到 `' '` → 指针悬停 `(640,730)` 3.2s 越过 2.5s TTL 存活 → 热重载关闭 `builtin.openurl` 不再弹出。 | **PASS (7/7)** |
| N04 | Linux Wayland（Fedora 44 ARM64 VM，嵌套 `kwin_wayland --virtual` + `niri 25.11`，无托盘） | 无托盘、无 GlobalShortcuts portal 环境下 `unic-helper` 降级日志并照常拉起 `unic-desktop --role cue` → `unic-desktop --cue-trigger` 触发 `xdg-open` 并退出 Cue → 空闲 `--cue-trigger` 干净空操作 → 2000ms 自动过期零残留进程。 | **PASS (5/5)** |
| N05 | 升级与轻量模式（macOS 27.0 arm64） | 残留旧版 `tray.lock` + `tray.addr` 时启动 `unic-helper` 自动回收且无锁冲突；`unic-helper --mode lightweight --background` 退出后进程清单仅剩 `unicd`（零 `unic-desktop` / `unic-helper`）。 | **PASS (2/2)** |

#### 真机/VM 验收暴露并同步修复的问题
1. `app/desktop/internal/cue/view.go`：修复首帧渲染 `boardui: unknown color token border` panic（改用 `k.Color("border-button-default")`），并合并 pill 容器与子按钮的 `Hovered()` 状态，修复悬停在主/次/关闭按钮上时不暂停倒计时的问题。
2. `app/desktop/internal/cue/window.go`：修复收到 `sig.Clear` 或 TTL 到期时仅 `cancel(); return` 而未调用 `win.Close(); mygo.App.Quit()` 导致进程不退出的问题；修复点击按钮/关闭时提前 `cancel()` 抢先杀死 `TriggerCue` + `OpenExternalURL` 协程的问题；将 50ms 轮询中的 `win.Invalidate()` 改为异步合并调度，避免 Wayland 软件 EGL 下阻塞同步 `mygo.RunOnMain`。
3. `app/desktop/internal/cue/controller.go`：悬停期间按 `max(500ms, total/2)` 周期性续期 `KeepAliveCue`（仍受 `unicd` 30s 硬上限约束），避免悬停超过单次 `duration_ms` 被 `unicd` 提前清槽。
4. `app/service/internal/host/cue.go`：`onCueMatch` 实时检查 `cfg.PluginEnabled(pluginID)`，使配置热重载关闭 `builtin.openurl` 立即生效而无需重启 `unicd`。
5. `app/desktop/cmd/unic-helper/cue_helper.go`：将 Cue 窗口拉起/清理置于异步热键注册/反注册之前，避免无 GlobalShortcuts portal 的 Wayland 桌面因 D-Bus 探测阻塞 Cue 弹出与关闭。

#### 活文档与归档收口
- 按实测结果更新：`docs/architecture/pipeline.md`、`docs/architecture/desktop-runtime.md`、`docs/architecture/overview.md` 及对应契约页，补齐 `Docs-Verified` 尾注并运行 `go run ./tools/docscheck`。
- 全部真机验收通过后，经 `/maintain-docs` 流程将 `0045` 归档至 `docs/decisions/archive/`。

---

## 3. 风险点与前置排查项

1. **悬停暂停与 `unicd` TTL 同步**：用户在 Cue 上悬停超过 `duration_ms`（如 6 秒）再点击时，`unicd` 侧槽位若已按原 `expires_at_ms` 过期会导致触发失败。P2/P4 实现时增加轻量续期（或悬停时 `Cue` 向 `unicd` 发送单次 bounded keepalive，总时长上限 30s），离开后按剩余时间继续倒计时。
2. **macOS / Windows 动态注册单键 `Space` 的权限与输入法边界**：
   - `mygo` 现有全局热键底层是否支持无修饰键的 `Space` 动态注册与即时注销，需在 P4 动手前先用最小探针验证；若平台 API 限制无修饰单键（如 macOS Carbon `RegisterEventHotKey` vs `CGEventTap`），需明确实现路径与权限降级表现。
3. **`unic-tray` 重命名波及面**：涉及 `desktopprocess` 清单校验、升级替换旧进程、Makefile 与 CI workflow，单独放在 **P3** 做独立可验证里程碑，不与 Cue UI 逻辑混在同一个提交里。
