# Agent Instructions

unic synchronizes clipboard content across devices. The Go core uses tailcat and SQLite. Desktop uses native mygo with one BoardUI presentation across Windows, macOS and Linux. Native host integration remains OS-owned. See [README.md](README.md).

## 仓库结构

monorepo：平台无关的 Go 核心在根（`engine/` 是公开 SDK，`internal/` 是实现），各端应用在 `app/<平台>/`，每个应用有自己的 `README.md` 与 `AGENTS.md`。依赖单向：应用依赖核心，核心不依赖应用。布局与依赖边界见[仓库总览](docs/architecture/overview.md)。

## 命令

| 任务 | 命令 |
|---|---|
| 测试（核心 + 桌面） | `go test -race ./...` |
| 构建桌面端 | `go build -o unic-desktop ./app/desktop/cmd/unic-desktop` |
| 构建无头版 | `make build-headless` |
| 第二个本地节点 | `UNIC_HOME=/tmp/unicA ./unicd` |
| 文档检查（链接、归档引用、架构页校验与过期） | `go run ./tools/docscheck`（`make docs-check`） |
| CLI 服务生命周期（临时 unicd 自动启停，真实多进程） | `make service-lifecycle-e2e`；回执见 [0021 计划](docs/exec/0021-cli-on-demand-service-lifecycle.md) |
| 用户文档站（`docs-site/`，Fumadocs，中文先行） | `cd docs-site && bun install && bun run check:docs && bun run build` |
| CLI 端到端（真实 unic/unicd 多进程） | `UNIC_E2E=1 go test ./e2e/cli -v`；用例清单见 [e2e/cli/CASES.md](e2e/cli/CASES.md) |

## 文档目录

文档分三类（生命周期与台账见 [docs/decisions/README.md](docs/decisions/README.md)）：

- **架构（活文档）** [`docs/architecture/`](docs/architecture/README.md)：系统现状、不变量、代码地图。动手前先读与任务相关的页面；它是唯一的叙述性事实源。
- 已落地的页面：[仓库布局与依赖边界](docs/architecture/overview.md)、[流水线与本机历史](docs/architecture/pipeline.md)、[设备身份、信任与配对](docs/architecture/identity-and-trust.md)。
- **契约** `docs/contracts/`：接口与协议的精确规格（见下）。
- **决策** `docs/decisions/`：只回答“为什么”。`archive/` 里的已落地决策只读，**不得引用**；`proposed/` 里是进行中的决策，尚未落地的主题暂时需要读它。

文档规则：

- 改了行为，就在同一次改动里更新对应的架构页或契约，按[架构页校验流程](docs/architecture/README.md#verification)记录 `Docs-Verified` 尾注，并运行 `go run ./tools/docscheck`。
- Before pushing a branch or opening a pull request, follow the [documentation preflight](CONTRIBUTING.md#submit-a-change). Stop if it fails.
- 每次创建 PR（`gh pr create` 或新建 Draft PR）前，必须先触发 [docs-site-reviewer](.agents/agents/docs-site-reviewer.md) 子代理扫描 `docs-site/` 对外文档一致性（功能行为、操作流程、截图、术语与中英文镜像），按 [pre-pr-docs-site-check](.agents/rules/pre-pr-docs-site-check.md) 处置后再提 PR。
- 决策实现完成后必须“落地”再归档：结论合并进架构页/契约/本文件“约定”，再移入 `archive/`。流程用 `/maintain-docs`。
- 代码注释、README、各端 AGENTS.md 只链接架构页与契约，不链接 `archive/`。新决策写进 `docs/decisions/proposed/`，按编号命名并登记到台账。
- 开发闭环编排：Lody Agent Roles 维护了 `Coordinator`、`Planner`、`Implementer`、`Verifier` 四个角色，完整 S/M/L 通道、交接单、门禁与熔断见 [dev-loop](.agents/skills/dev-loop/SKILL.md)。

### 进行中的决策（`docs/decisions/proposed/`，落地后移出本表）

| 编号 | 主题 | 摘要 |
|---|---|---|
| [0002](docs/decisions/proposed/0002-config-file.md) | 配置文件：TOML + 保存即生效 | `$UNIC_HOME/config.toml`，监听目录+防抖热加载；坏配置保留上一份有效值；`unic config` 查看；`inbox` 需重启 |
| [0003](docs/decisions/proposed/0003-engine-sdk.md) | 独立 Engine：统一接口与契约 | 公开 Go SDK，宿主负责剪贴板与系统集成；定义生命周期、内容所有权、事件与错误；先落地契约并迁移桌面，移动端验证后续进行 |
| [0004](docs/decisions/proposed/0004-clipboard-pipeline-lua.md) | 剪贴板处理流水线 + Go / Lua 插件 | Implemented, including GitHub installation. Native acceptance is pending.；Capture→Processing→Commit→Sync→Use→End；captured/received 可干预（仅标注，不改正文；改写内容走用户触发的 Action），其余事件只读；同步支持 builtin/外部 Go 插件，默认 builtin.tailcat 位于 `internal/plugins/tailcat/`，随宿主编译；设备身份/信任/关联按 0008 统一管理，无旧 tailcat 兼容；Go 常驻进程/RPC（预编译优先，--build 兜底）+ 增强 gopher-lua 沙箱（`internal/luavm`，预算/白名单已实现）；统一接口与模板见插件契约；本地历史库，标签/过期不同步；历史归 Engine 管理，历史与流水线业务实现放 `engine/` |
| [0007](docs/decisions/proposed/0007-multiple-sync-backends.md) | 多同步后端与分层策略 | 已采纳并实现；全局开关、实例启用、每后端类型/自动文件阈值；多后端结果/资源隔离与有界跨后端去重；默认只交付 tailcat，WebDAV 对象协议另定 |
| [0009](docs/decisions/proposed/0009-external-channels.md) | 外部渠道：无 unic 身份证明的第三方对端 | 草案；不是设备、不写 `devices` 表、无指纹；目标为组；与设备混排展示；默认自动写剪贴板并标 `external:` 来源；移除仅本地生效，后端声明 `remote_revocation`；接入形态待定（首个对象微信输入法）；数据模型与接收路径已实现（`engine/channels.go`），桌面 `/v1/channels` |
| [0010](docs/decisions/proposed/0010-plugin-settings-schema.md) | 插件设置 Schema 与表单生成 | JSON Schema 子集 + UI 提示；Go 配置定义生成静态 schema，各 shell 生成原生表单；The service API, manifest, RPC digest, installer and mygo form are implemented. |
| [0011](docs/decisions/proposed/0011-v1-history-migration.md) | v1 本机历史迁移 | `unic migrate` 子命令（无独立程序），随 `unic` 覆盖三平台；只读解锁旧数据，离线导入文本/图片/文件/标签；支持新目录与追加合并、幂等续跑和重开校验；验收见执行计划 |
| [0013](docs/decisions/proposed/0013-mygo-uikit.md) | Native BoardUI Desktop presentation | One source-bound BoardUI visual system; public controls in `app/desktop/boardui`, application compositions in `internal/desktopkit`; the former three-skin solution is superseded. Production and native acceptance limits are recorded separately. |
| [0014](docs/decisions/proposed/0014-client-observability-otlp.md) | 客户端可观测性：OTLP 与动态日志等级 | Logs, metrics and sampled traces are implemented; process acceptance and remaining limits are recorded;本机/远程等级独立，有界非阻塞、秘密白名单；current upload defaults are defined in the [observability architecture](docs/architecture/observability.md) |
| [0015](docs/decisions/proposed/0015-headless-cli-and-desktop-integration.md) | 纯 CLI、无头服务与独立桌面集成 | Runtime implemented; UI-free CLI/service, exclusive desktop adapter and separate distributions; native acceptance pending. See [execution receipt](docs/exec/0015-headless-cli-and-desktop-integration.md) |
| [0016](docs/decisions/proposed/0016-sync-and-file-settings.md) | Sync and file settings | Sync and quota CLI/TOML implemented; 100 MB default file limit; custom received files remain user-managed; separate file cleanup superseded by 0017 |
| [0017](docs/decisions/proposed/0017-history-auto-cleanup.md) | Automatic history cleanup | Unified age/count cleanup, tag exclusions, and managed-file/history deletion implemented; per-device cache quota retained; separate file-cleanup settings removed; 16 CLI E2E cases passed; native visual acceptance pending |
| [0018](docs/decisions/proposed/0018-independent-product-build-and-release.md) | Independent product builds and releases | Android, iOS, CLI and Desktop have independent versions. CLI and Desktop delivery and mobile Store candidate workflows are implemented. Stable and Store gates apply per build. See the [release architecture](docs/architecture/releases.md). |
| [0020](docs/decisions/proposed/0020-tailcat-sync-observability.md) | Tailcat sync observability | Connection/session/recovery metrics, payload measurements and remote-content value are implemented; incoming real-stack direct/DERP accepted. Public Client status is blocked upstream; remaining acceptance is recorded. Actual paste tracking is excluded; see [execution plan](docs/exec/0020-tailcat-sync-observability.md). |
| [0023](docs/decisions/proposed/0023-cli-lifecycle-acceptance-followup.md) | CLI lifecycle acceptance follow-up | Draft: other-platform process runs (C36), file release barrier after send deadline, C03 race investigation |
| [0024](docs/decisions/proposed/0024-directory-copy-and-send.md) | Directory copy and explicit send | Implemented; local and macOS/Linux CLI acceptance recorded; native clipboard/paste acceptance pending. One-shot directory transfer; automatic sync defaults off; explicit send prepares snapshots; mixed selections follow directory policy. |
| [0025](docs/decisions/proposed/0025-desktop-package-identity-and-replacement.md) | Desktop package identity and replacement | Same-channel v2 replaces v1. Alpha and Stable share an installation identity. Development has a separate identity, bundled CLI files are private, and package managers own updates. Isolated Windows ARM64 v1 replacement is recorded. |
| [0026](docs/decisions/proposed/0026-first-install-setup.md) | Desktop first-install setup | Implemented with the shared native Desktop composition and prototype/setup.html; presentation now uses BoardUI. Software-view and macOS native complete/partial recordings passed; actual credential prompts and remaining native scenarios/platforms are pending. Slogan: “让每一次复制更有用”. |
| [0027](docs/decisions/proposed/0027-wenshushu-share-action.md) | Wenshushu temporary-share Action | Host and independent plugin implemented; process/live provider E2E passed. Repository: `UniClipboard/unic-plugin-wenshushu`; plugin ID: `unic.wenshushu`. Native UI and packaged releases pending. |
| [0028](docs/decisions/proposed/0028-desktop-plugin-marketplace.md) | Desktop online plugin marketplace | Implemented with a static registry, a local cache, a bundled fallback, and the verified GitHub installer. Eligible Go plugins support live updates. |
| [0029](docs/decisions/proposed/0029-extensible-sync-backend-integration.md) | Extensible sync backend integration | Initial independent SyncClipboard text and image slice implemented. Generic management, file streaming, and Engine-owned one-hop forwarding remain pending. |
| [0030](docs/decisions/proposed/0030-plugin-display-i18n.md) | Plugin display text i18n | Implemented; optional manifest `name`/`summary` and `[i18n.<lang>]`, Schema `x-unic-ui.i18n`; Desktop resolves by UI language with default fallback. Action titles and marketplace entries stay single-language. Native visual acceptance pending. |
| [0031](docs/decisions/proposed/0031-mobile-engine-integration.md) | 移动端集成 Engine：进程内绑定、Expo 原生宿主与迁移接入 | Mobile Engine integration and simulator CI are implemented. The [iPhone receipt](docs/exec/0031-mobile-m2-receipt.md#ios-physical-device-acceptance) covers selected physical-device scenarios. Two-device sync and Store rollout remain open. |
| [0032](docs/decisions/proposed/0032-async-history-enrichment-and-link-preview.md) | Asynchronous history enrichment and Smart Preview | Built-in Smart Preview (`builtin.preview`) supports Desktop link, verification code, color, JSON, QR code, and Lite video container metadata (`video_preview.v1`) previews. Preview capability remains open to external `enricher` plugins. OCR remains open. |
| [0033](docs/decisions/proposed/0033-standalone-quick-panel.md) | Standalone Quick Panel | Implemented (`unic-desktop --quick-panel`, `/v1/desktop/panel-apply/*`, macOS on-demand opt-in, Wayland auto-paste via `zwp_virtual_keyboard_v1` / `RemoteDesktop` portal, isolated process/native E2E, 3-OS cross-builds, and checked-in real-VM E2E suite under `app/desktop/e2e/testdata/standalone-quick-panel-real/`); real-VM acceptance passed for N01 (`kwin_wayland` Copy/lease + `niri` auto-paste), N02 (Fedora native X11 `Xvfb` + `Openbox`), N03 (Parallels Windows 11 ARM64), and N04 real `NSPasteboard` 10/10 (Parallels macOS 26.5); interactive KDE/GNOME portal consent and macOS VM Accessibility cross-app paste remain pending. See [execution plan](docs/exec/0033-standalone-quick-panel.md). |
| [0034](docs/decisions/proposed/0034-sync-transfer-progress-and-receipt-ack.md) | 同步发送进度上报与对端接收完成回执 | 已采纳；`peer_sessions` 新增可选节流 `sync_host.send_progress` 子调用与 `SendResult.receipt_stage`，wire v1 通过 `Hello.caps=["clip_ack"]` 协商 `clip_ack` 接收提交回执（默认 30s 超时、无远端应用确认），Engine 新增 `TargetDiscarded` / `Operation.HistoryID` / `TargetStatus.Progress` / `ListOperations` 与本地服务 `GET /v1/operations` 活跃查询及 Desktop UI 进度展示。 |
| [0035](docs/decisions/proposed/0035-ios-keyboard-live-sync.md) | iOS 键盘扩展实时同步：自动捕获外发与激活期接收 | 已采纳，待实现；修订 0031 扩展边界，通过共享动态框架 `UnicCoreRuntime.framework` 与 App Group `DataDir` 分时互斥锁（主 App 退后台释放，前台双活降级快照）在键盘激活期间运行 Engine + `builtin.tailcat`，默认开启文本/图片自动捕获外发、建连补发、实时接收刷列表并自动写系统剪贴板及持久化跨进程防回环；真机探针见 [0035 探针回执](docs/exec/0035-ios-keyboard-live-sync-probe.md)。 |
| [0036](docs/decisions/proposed/0036-hybrid-e2ee-relay-and-p2p-handoff.md) | 混合同步传输：P2P 优先、E2EE 临时 HTTP 中转与分块接力续传 | Phase 0、Phase 1 与 Phase 2 均已实现（`internal/relaycrypto`、确定性向量、`internal/relayserver`、`cmd/unic-relay`、`internal/relayclient`、`wire.RelayProfile`/`RelayHandoffOffer`/`Ack`/`RelayChunkData`、`engine` 混合 0 等待回退、共享 `TransferAssembly`、Level 3 大载荷 P2P 中途恢复位图结算与断线反向回落、`OperationReceive`/`DiscardReceive`、TOML/桌面/移动端适配，与 Tailcat DERP 节点解耦）；Phase 3（官方托管上线与移动端后台真机实测）待实施。 |
| [0037](docs/decisions/proposed/0037-resource-and-power-telemetry.md) | Resource and mobile power telemetry | Implemented (engineering acceptance passed including offline Linux ARM64 container `unicd` ~60s export; `RV6`/`RV7`, Linux native Desktop GUI, and Windows runtime remain `NOT_RUN`; see [execution receipt](docs/exec/0037-resource-and-power-telemetry.md)); adds bounded CPU, OS memory footprint, Go heap, macOS wakeups, Linux/Android voluntary context switches, Android UID network/background-mode/thermal metrics, iOS MetricKit 24h summaries (`B1`), and Android-only >=10 min unplugged system battery drain rate (`A1` sets iOS `battery_probe_status="unsupported"`) under existing metrics switches with `C1` backpressure discard. |
| [0039](docs/decisions/proposed/0039-pairing-fingerprint-visualization.md) | Pairing fingerprint visualization | Draft. Six pixel-cat features help users spot mismatches. QR and text verification compare the complete fingerprint. |
| [0040](docs/decisions/proposed/0040-hybrid-handoff-and-receipt-latency.md) | Hybrid handoff and receipt latency | Implemented (core `-race` tests passed; real-machine timing acceptance pending). Qualifies P2P with verified chunk progress (`CapRelayChunkAck` / `relay_chunk_ack`) before switching an active Relay transfer and queues the receive receipt before Relay cleanup. |
| [0042](docs/decisions/proposed/0042-bounded-p2p-relay-hedging.md) | Bounded P2P and Relay hedging | Phase 1 implements bounded Relay hedging for short text and small images and releases unused Relay quota. Local process acceptance passed. Phase 2 implements P2P-to-Relay continuation from verified chunks. |
| [0043](docs/decisions/proposed/0043-quick-panel-telemetry.md) | Quick Panel interaction latency and reliability telemetry | Implemented through the sole `unicd` OTLP exporter. Real-process OTLP/HTTP acceptance passed. Native focus and display timing remain open. See the [execution receipt](docs/exec/0043-quick-panel-telemetry.md). |
| [0044](docs/decisions/proposed/0044-posthog-error-tracking.md) | 客户端错误追踪与崩溃上报（PostHog Error Tracking） | 核心/桌面/移动端 Go 桥接已实现（复用既有 PostHog 通道与开关、脱敏 `$exception`、`debug.SetCrashOutput` 落盘与下次启动补报、桌面 `POST /v1/diagnostics/exception`、Expo JS 桥接）；iOS MetricKit `MXDiagnosticPayload` 与 PostHog Cloud 托管回读待验证。 |
| [0045](docs/decisions/proposed/0045-plugin-cue-and-helper-role.md) | Action Cue, Host Quick Open, Extensible Action Contract, and `unic-helper` Role | Redesigned (previous prototype superseded). Separates host-owned Quick Open (`desktop.quick_open.*`, no `builtin.open` plugin) from an extensible Action Cue contract (zero-wake RE2/MIME/size/tag matching, `local_system` anti-spam gate, and `commit_text` / `open_url` / `notify` effects) while retaining `unic-helper` and the Floating Pill Cue UI. |
| [0047](docs/decisions/proposed/0047-multi-node-relay-and-quota-lease.md) | Multi-Node Official Relay, Cross-Origin Routing, and Quota Leases | Draft. Replaces single-Relay full-snapshot authority handoff with Cloud-as-Ledger + per-node bounded Quota Leases, on-demand credential caching, and official `trusted_relay_origins` cross-origin routing for multi-domain official Relay nodes. |

### 接口契约（`docs/contracts/`）

- [Native BoardUI component contract](docs/contracts/boardui-native-contract.md): production presentation ownership, source identity, caller-owned state, native primitives and acceptance boundaries.

- [Sync integration contract](docs/contracts/sync-integration-contract.md): target contract with the initial SyncClipboard text and image slice implemented; generic management, file streaming and explicit forwarding remain pending.

- [Directory content contract](docs/contracts/directory-contract.md): deferred directory references, explicit snapshots, portable manifests, file-policy grouping, resource bounds, receive ownership and platform acceptance limits.

- [设备与后端关联契约](docs/contracts/device-contract.md)：统一设备、身份验证、候选/配对、实例关联审批、设备列表与全路径撤销；已实现并有测试；对象存储路径与 macOS 界面未做，密码学协议见 [identity-protocol](docs/contracts/identity-protocol.md)。

- [Engine 公共契约](docs/contracts/engine-contract.md)：Engine 接口、DTO、生命周期、信任、内容租约、发送与应用语义、事件恢复及错误码。修改核心、桌面适配或未来平台绑定前必须阅读，并同步维护契约与测试。

- [History search contract](docs/contracts/history-search-contract.md): Engine-owned text/file search, typed filters, explicit previews, catalogue paging, exact counts and resource bounds.

- [本机历史契约](docs/contracts/history-contract.md)：稳定历史 ID、查询分页、内容租约、更新/删除、过期与配额、接收列表映射及历史应用；已实现（Engine 历史 API、桌面 `/v1/history`、`unic history`）。

- [流水线提交契约](docs/contracts/pipeline-contract.md)：提交结果与网络结果分离、请求幂等、旧 SubmitContent 门面、三类入口状态转换、提交屏障、Received/去重发布与资源账本；已实现并有测试。

- [Action 契约](docs/contracts/clipboard-action-contract.md)：插件声明、用户主动触发的内容变换（ListActions/RunAction），结果为 origin=action 的新历史条目并经 BeginApplyHistory 应用；取代已取消的自动写回；The Engine and Desktop expose Actions from enabled plugins. The text tools example lives in `plugins/examples/texttools`.

- [插件契约](docs/contracts/plugin-contract.md)：Go/Lua 标识、注册、生命周期、配置、顺序、上下文与最小模板、GitHub 仓库安装；builtin.tailcat 后端边界。Go/Lua 注册、外部进程、builtin.tailcat、桌面配置与本地 Lua 目录（`unic plugin list/enable/disable`）已实现；GitHub installation is available in §8.

- [插件设置 Schema 契约](docs/contracts/plugin-settings-contract.md)：字段约束、控件映射、Go 生成、校验/默认值与秘密字段；The settings API and production mygo renderer share the portable Schema.

- [插件 RPC 核心协议](docs/contracts/plugin-rpc-contract.md)：二进制帧、握手、核心方法、取消、patch、流控和机器可读 Schema/互操作向量；peer_sessions 后端方法已实现并经真实子进程端到端验证；后端业务 DTO 见下项。

- [同步后端业务契约](docs/contracts/sync-backend-contract.md)：状态快照/撤销屏障、连接审批、短期传输授权、接收准入与完成 DTO；peer_sessions 已实现并有端到端测试；对象存储 DTO 未做。

- [后端迁移契约](docs/contracts/backend-migration-contract.md)：全新设备/传输身份初始化、私有目录/锁、恢复边界、Network 移除（不兼容旧身份/地址）、显式程序装配与测试入口；已实现；真机双设备实测未做。

- [Lua 运行时契约](docs/contracts/lua-runtime-contract.md)：固定上游版本、取消实测、增强 VM 方案、白名单、资源预算与失败状态；四项上游探针通过，增强 VM、沙箱与 Engine 接入已实现（`internal/luavm`、`internal/luaplugin`），差距见契约状态行。

- [SDK 扩展类型契约](docs/contracts/sdk-extension-contract.md)：历史/提交/Action DTO、插件及 Lua 装配、可选值/零值、严格配置和错误映射；已落在 `engine/` 与 `plugin/`。

- [可观测性契约](docs/contracts/observability-contract.md): Engine diagnostics, logs, metrics, sampled traces, configuration and lifecycle bounds. See the [0014 receipt](docs/exec/0014-client-observability-otlp.md) and [trace receipt](docs/exec/observability-traces.md).

- [混合中转同步契约](docs/contracts/hybrid-relay-contract.md)：Phase 0–2 已实现（0036），中转数据面已切至 Direct-to-S3 预签名对象存储直传（对齐 `UniClipboard/relay` Hyper Relay API v2）；包含零知识 E2EE 分块信封与确定性向量、预签名直传/直下与 SSRF/凭据剥离约束、官方中转本地凭据/账号余额准入与异步入账契约（传输请求链对 `uc-cloud` 零调用、`POST /_internal/projection`、`POST /api/relay/v2/quota/settle` 与兼容/回滚约束）、P2P 在线优先与 0 等待回退调度、对齐 0034 进度/回执/`Hello.Caps`/`DiscardReceive`，以及 Level 3 大载荷 P2P 中途恢复位图结算、分块接力续传、0040 探测验证（`CapRelayChunkAck` / `relay_chunk_ack`）与先回执后清理约束及断线反向回落。

### 原型

- [`prototype/gui.html`](prototype/gui.html)：GUI 交互原型（浏览器直接打开）。

## 约定

### Host and plugin responsibilities

- The host owns operating-system clipboard access, local content and history, authorization, sync policy, resource limits, and plugin lifecycle. Keep shared content preparation in the host. Expose it through the existing plugin contract where possible.
- Each plugin owns its provider protocol, provider credentials and private state, supported content formats, and provider-specific conversions and errors. Keep provider SDKs and provider-specific behavior inside the plugin.
- Use plugin IDs for identity, configuration lookup, and routing. Select behavior in shared host and Engine flows through declared capabilities. When the existing contract cannot express the required shared behavior, propose a reusable capability with defined defaults and limits. Follow the public-contract change process before extending it.
- Perform optional content work only when an enabled plugin declares the capability and an eligible operation needs it. A missing or disabled optional plugin must leave ordinary clipboard capture, history, and other backends free of that plugin's extra file reads, decoding, memory charges, and network calls.
- Verify the feature end to end with the plugin enabled. Also verify ordinary host behavior with the plugin absent and with it installed but disabled.

- When an end-to-end test fails, keep the first failure artifact and set a time or run limit before retrying. If the failure recurs, compare the runs and investigate the cause. If all retries pass, record the original failure, the retry results, and the unresolved cause. Hold delivery when the failure affects the behavior under change or its relevance is unclear. If evidence shows the failure is unrelated, track it separately and continue the task.

- Follow a defect across layers until you identify its cause. If the implementation violates an existing public contract, fix it and verify the behavior end to end. If the fix requires changing a public contract, present the reproduction evidence, the affected contract clause, and the proposed behavior. Wait for the user's decision before changing the contract or implementing the new behavior. This applies to all public contracts, including sync behavior, the Engine public API, and plugin protocols.

- When a user asks to see an image in a Lody conversation, use `lody_upload_images` to display it inline. Report it as sent after the upload succeeds. Delivery passes when the user can see the image without clicking. Record visual acceptance only when the user explicitly approves the content.

- Desktop uses mygo with the public native BoardUI controls and application-only `desktopkit` composition. Main GUI, setup, Quick Panel and demos use the same visual scheme. The old three-skin Kit and skin selector are removed. Native OS chrome, modifiers, tray/system menus and clipboard integration remain host responsibilities. Fresh profiles show first-install setup and optional offline v1 migration. Completed setup and established v2 profiles open history directly; recurring passphrase-unlock flows remain removed. See [live desktop composition](docs/architecture/overview.md#live-desktop-composition).
- 核心不得依赖 `app/*`；宿主专属代码留在对应应用，公开 Engine 的传递依赖边界由 `engine/boundary_test.go` 检查。
- 设备地址与配对票据都是秘密：不要写进日志、事件或错误信息。
- 通过配对码进来的设备永远需要用户批准；不要为了方便绕过。
- The built-in peer-session wire stays at version 1. Pair devices again after upgrading them to v2. Use the documented migration to retain v1 history. See the [v1 migration boundary](docs/architecture/releases.md#v1-upgrade-notice-and-migration).

- Release programs: `unic` and `unicd` must have no transitive UI dependency. `unic-desktop` owns graphical integration. See [headless architecture](docs/architecture/headless.md).
- Desktop runtime must never invoke `unic` to perform a Desktop operation. Use shared Go packages for in-process logic and the local service protocol for `unicd` operations. See [Desktop runtime dependencies](docs/contracts/local-service-contract.md#desktop-runtime-dependencies).

- Service and Desktop telemetry defaults enabled. The config.toml master and per-signal switches can disable it. Mobile uploads require a saved opt-in. Ship only the ingestion-only project token. Analytics uses an independent random profile identifier. See the [observability architecture](docs/architecture/observability.md).
- Before changing telemetry, read the [telemetry billing safeguards](docs/contracts/observability-contract.md#11-telemetry-billing-safeguards). Require a verified hard cap on aggregate billable usage and spend before releasing or enabling billable telemetry changes.

- Mobile presentation lives in `app/expo` as one shared Expo application embedding the Go Engine in-process via `bindings/mobile` and `app/expo/modules/unic-engine` (with an explicit `"unavailable"` shell fallback when the native module is absent in JS-only runs). The sibling `app/ios` and `app/android` directories contain platform guidance only. See [app/expo](app/expo/README.md) and [0031 receipt](docs/exec/0031-mobile-engine-integration.md).

- Desktop UI translations (`app/desktop/internal/i18n/locales.json`) must use each locale's standard terminology and phrasing, following the platform style guides (Apple and Microsoft) for that region. Do not translate the Chinese source literally. Keep one consistent term per concept within each language.
