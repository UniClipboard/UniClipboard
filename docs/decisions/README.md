# 设计决策与文档生命周期

文档分三类，职责不重叠：

| 类别 | 位置 | 回答 | 性质 |
|---|---|---|---|
| 架构（活文档） | [`docs/architecture/`](../architecture/README.md) | 系统现在是什么样、有哪些不变量、代码在哪 | 唯一事实源，随代码维护 |
| 契约 | [`docs/contracts/`](../contracts/) | 接口、DTO、协议的精确规格 | 规范性，随代码维护 |
| 决策 | `docs/decisions/` | 当时为什么这么定 | `proposed/` 进行中；`archive/` 只读历史 |

**代码、`AGENTS.md`、README、契约、各端文档只引用架构与契约，不引用 `archive/` 里的决策**（`docs/decisions/` 内的决策之间可以互相引用）（`go run ./tools/docscheck` 会拦截）。后来者读完架构页就能动手，决策只在考古时才读。

## 生命周期

1. **提案**：新决策写在 `proposed/`，编号递增，状态“草案”或“已采纳，待实现”，并登记到下面的台账。
2. **实施**：进度记在 `docs/exec/`，不写进决策。
3. **落地（关口）**：实现完成并有验证后，把结论合并进活文档——现状与不变量写入 `docs/architecture/<主题>.md`，接口细节写入 `docs/contracts/`，全局硬规则写入 `AGENTS.md` 的“约定”。对照代码核实，不照抄决策。
4. **归档**：决策移到 `archive/`，状态改为“已归档”，补一行 `- 落地：` 链到上一步的活文档；被推翻或取消的部分在开头标明。归档后只读。
5. **推翻**：行为变了就直接改活文档；只有取舍被推翻时才新开决策，新决策落地时把旧决策标为 superseded。

没有落地到活文档的决策不得归档。由 agent 操作这套流程的方法见 `.claude/skills/maintain-docs/`（`/maintain-docs`）。

## 台账

“目标页”是落地后承接它的活文档（`—` 表示尚未规划）。状态：`proposed` 未落地；`archive` 已落地归档。

| 编号 | 决策 | 状态 | 目标页 |
|---|---|---|---|
| 0001 | [配对码](archive/0001-pairing-code.md) | archive | [identity-and-trust](../architecture/identity-and-trust.md) |
| 0002 | [配置文件](proposed/0002-config-file.md) | proposed | desktop-runtime |
| 0003 | [Engine SDK](proposed/0003-engine-sdk.md) | proposed | engine |
| 0004 | [剪贴板流水线 + 插件](proposed/0004-clipboard-pipeline-lua.md) | proposed (pipeline, history, GitHub installation, and Lua replacement implemented; native acceptance remains open) | [pipeline](../architecture/pipeline.md), [plugin contract](../contracts/plugin-contract.md) |
| 0005 | [monorepo 布局](archive/0005-monorepo-layout.md) | archive | [overview](../architecture/overview.md) |
| 0006 | [macOS SwiftUI 客户端](archive/0006-macos-swiftui-client.md) | archive（已取消；界面选型由 0013 承接，原型待定） | [overview](../architecture/overview.md) |
| 0007 | [多同步后端](proposed/0007-multiple-sync-backends.md) | proposed | sync-backends |
| 0008 | [设备身份与后端关联](archive/0008-device-identity-and-backend-bindings.md) | archive | [identity-and-trust](../architecture/identity-and-trust.md) |
| 0009 | [外部渠道](proposed/0009-external-channels.md) | proposed (external-channel RPC, SyncClipboard integration and Desktop WeType pairing implemented) | [identity and trust](../architecture/identity-and-trust.md#external-provider-pairing), [sync backend contract](../contracts/sync-backend-contract.md) |
| 0010 | [插件设置 Schema](proposed/0010-plugin-settings-schema.md) | proposed | plugins |
| 0011 | [v1 历史迁移](proposed/0011-v1-history-migration.md) | proposed | — |
| 0012 | [设备介绍](archive/0012-device-introductions.md) | archive | [identity-and-trust](../architecture/identity-and-trust.md) |
| 0013 | [One native BoardUI presentation](proposed/0013-mygo-uikit.md) | proposed (accepted; former three-skin choice superseded; production/native acceptance tracked separately) | [overview](../architecture/overview.md#native-boardui-presentation), [native BoardUI contract](../contracts/boardui-native-contract.md) |
| 0014 | [OTLP 可观测性](proposed/0014-client-observability-otlp.md) | proposed (logs, metrics and sampled submission traces implemented; see the [trace receipt](../exec/observability-traces.md)) | [observability](../architecture/observability.md) |
| 0015 | [纯 CLI 与桌面集成](proposed/0015-headless-cli-and-desktop-integration.md) | proposed (runtime implemented; native acceptance pending) | [headless](../architecture/headless.md) |
| 0016 | [Sync and file settings](proposed/0016-sync-and-file-settings.md) | proposed (sync/quota implemented; separate file cleanup superseded by 0017) | [desktop-runtime](../architecture/desktop-runtime.md), pipeline |
| 0017 | [Automatic history cleanup](proposed/0017-history-auto-cleanup.md) | proposed (implemented; CLI accepted; native visual acceptance pending) | [pipeline](../architecture/pipeline.md), [history contract](../contracts/history-contract.md), [desktop-runtime](../architecture/desktop-runtime.md) |
| 0018 | [Independent product builds and releases](proposed/0018-independent-product-build-and-release.md) | proposed (CLI and Desktop delivery and mobile candidate workflows implemented; Stable and Store gates tracked per build) | [releases](../architecture/releases.md), [release contract](../contracts/release-contract.md) |
| 0019 | [PostHog Cloud integration](archive/0019-posthog-integration.md) | archive | observability, observability-contract |
| 0020 | [Tailcat sync observability](proposed/0020-tailcat-sync-observability.md) | proposed (core implemented; local process/incoming real-stack accepted; Client status blocked upstream; acceptance gaps recorded) | [observability](../architecture/observability.md), [observability contract](../contracts/observability-contract.md) |
| 0021 | [On-demand CLI service lifecycle](archive/0021-cli-on-demand-service-lifecycle.md) | archive (core landed; remaining acceptance gaps recorded in headless gaps) | [headless](../architecture/headless.md), [local service contract](../contracts/local-service-contract.md), [observability contract](../contracts/observability-contract.md) |
| 0022 | [User-intent CLI and temporary transfer](archive/0022-user-intent-cli-and-temporary-transfer.md) | archive (CLI and host accepted; GUI follow-up recorded in headless gaps) | [headless](../architecture/headless.md), [local service contract](../contracts/local-service-contract.md), [Engine contract](../contracts/engine-contract.md) |
| 0023 | [CLI lifecycle acceptance follow-up](proposed/0023-cli-lifecycle-acceptance-followup.md) | proposed (draft) | [headless](../architecture/headless.md) |
| 0024 | [Directory copy and explicit send](proposed/0024-directory-copy-and-send.md) | proposed (implemented; local process acceptance passed; native/real-device acceptance pending) | [pipeline](../architecture/pipeline.md), [desktop-runtime](../architecture/desktop-runtime.md), [Engine contract](../contracts/engine-contract.md), [history contract](../contracts/history-contract.md) |
| 0025 | [Desktop package identity and replacement](proposed/0025-desktop-package-identity-and-replacement.md) | proposed (runtime and packaging implemented; isolated Windows ARM64 v1 replacement recorded; remaining checks are format-specific) | [release contract](../contracts/release-contract.md), [releases](../architecture/releases.md) |
| 0026 | [Desktop first-install setup and v1 migration](proposed/0026-first-install-setup.md) | proposed (implemented; software-view and macOS native recordings passed; remaining native acceptance pending) | [desktop-runtime](../architecture/desktop-runtime.md), [overview](../architecture/overview.md#live-desktop-composition) |
| 0027 | [Wenshushu temporary-share Action](proposed/0027-wenshushu-share-action.md) | proposed (host and plugin implemented; process/live provider E2E passed; native UI and packaged release pending) | [Action contract](../contracts/clipboard-action-contract.md), [plugin contract](../contracts/plugin-contract.md), [RPC contract](../contracts/plugin-rpc-contract.md) |
| 0028 | [Desktop online plugin marketplace](proposed/0028-desktop-plugin-marketplace.md) | proposed (registry, verified installation, and BoardUI marketplace implemented; eligible Go plugins support live updates; native interaction acceptance remains open) | [plugin contract](../contracts/plugin-contract.md), [local service contract](../contracts/local-service-contract.md), [desktop-runtime](../architecture/desktop-runtime.md) |
| 0029 | [Extensible sync backend integration](proposed/0029-extensible-sync-backend-integration.md) | proposed (independent plugin text/image slice implemented; remaining design pending) | [sync integration contract](../contracts/sync-integration-contract.md), sync-backends, plugins |
| 0030 | [Plugin display text i18n](proposed/0030-plugin-display-i18n.md) | proposed (implemented; native visual acceptance pending) | [plugin contract](../contracts/plugin-contract.md), [settings contract](../contracts/plugin-settings-contract.md), [local service contract](../contracts/local-service-contract.md), [desktop-runtime](../architecture/desktop-runtime.md) |
| 0031 | [移动端集成 Engine：进程内绑定、Expo 原生宿主与迁移接入](proposed/0031-mobile-engine-integration.md) | proposed (mobile Engine integration and simulator CI implemented; [iPhone acceptance](../exec/0031-mobile-m2-receipt.md#ios-physical-device-acceptance) covers selected scenarios; two-device sync and Store rollout remain open) | [overview](../architecture/overview.md), [Engine contract](../contracts/engine-contract.md), [history contract](../contracts/history-contract.md) |
| 0032 | [异步历史富化能力（Enricher）与链接预览首个闭环](proposed/0032-async-history-enrichment-and-link-preview.md) | proposed (initial in-repository link preview implemented; independent plugin distribution remains open) | [plugin contract](../contracts/plugin-contract.md), [history search contract](../contracts/history-search-contract.md), [history contract](../contracts/history-contract.md), [pipeline](../architecture/pipeline.md) |
| 0033 | [Standalone Quick Panel](proposed/0033-standalone-quick-panel.md) | proposed (implemented; isolated/native E2E & N01–N03 + N04 real `NSPasteboard` passed; [execution plan](../exec/0033-standalone-quick-panel.md)) | [headless](../architecture/headless.md), [Desktop runtime](../architecture/desktop-runtime.md), [Quick Panel contract](../contracts/desktop-quick-panel-contract.md), [local service contract](../contracts/local-service-contract.md) |
| 0034 | [同步发送进度上报与对端接收完成回执](proposed/0034-sync-transfer-progress-and-receipt-ack.md) | proposed (accepted) | [pipeline](../architecture/pipeline.md), [sync backend contract](../contracts/sync-backend-contract.md), [RPC contract](../contracts/plugin-rpc-contract.md), [Engine contract](../contracts/engine-contract.md), [local service contract](../contracts/local-service-contract.md) |
| 0035 | [iOS 键盘扩展实时同步：自动捕获外发与激活期接收](proposed/0035-ios-keyboard-live-sync.md) | proposed (accepted; [probe receipt](../exec/0035-ios-keyboard-live-sync-probe.md) passed on physical iPhone 16 Pro) | [overview](../architecture/overview.md), [Engine contract](../contracts/engine-contract.md), [history contract](../contracts/history-contract.md), [releases](../architecture/releases.md) |
| 0036 | [混合同步传输：P2P 优先、E2EE 临时 HTTP 中转与分块接力续传](proposed/0036-hybrid-e2ee-relay-and-p2p-handoff.md) | proposed (Phase 0–2 implemented including Level 3 P2P handoff & reverse fallback; Phase 3 hosted rollout & real-device mobile acceptance pending) | [pipeline](../architecture/pipeline.md), [identity-and-trust](../architecture/identity-and-trust.md), [hybrid relay contract](../contracts/hybrid-relay-contract.md), [sync backend contract](../contracts/sync-backend-contract.md), [Engine contract](../contracts/engine-contract.md) |
| 0037 | [Resource and Mobile Power Telemetry](proposed/0037-resource-and-power-telemetry.md) | proposed (implemented; engineering acceptance passed; RV6/RV7, Linux native Desktop GUI, and Windows runtime remain NOT_RUN) | [observability](../architecture/observability.md), [observability contract](../contracts/observability-contract.md), [local service contract](../contracts/local-service-contract.md) |
| 0038 | [Authenticated runtime generation for reconnects](archive/0038-authenticated-runtime-generation.md) | archive | [identity protocol](../contracts/identity-protocol.md#authenticated-runtime-generation), [identity and trust](../architecture/identity-and-trust.md#automatic-peer-reconnection), [pipeline](../architecture/pipeline.md) |
| 0039 | [Pairing fingerprint visualization](proposed/0039-pairing-fingerprint-visualization.md) | proposed (draft) | [identity and trust](../architecture/identity-and-trust.md), [identity protocol](../contracts/identity-protocol.md) |
| 0040 | [Hybrid handoff and receipt latency](proposed/0040-hybrid-handoff-and-receipt-latency.md) | proposed (implemented; core `-race` tests passed, real-machine timing acceptance pending) | [pipeline](../architecture/pipeline.md), [hybrid relay contract](../contracts/hybrid-relay-contract.md), [observability contract](../contracts/observability-contract.md) |
| 0041 | [Peer device information after pairing](archive/0041-peer-device-information.md) | archive | [identity and trust](../architecture/identity-and-trust.md#peer-device-information), [device contract](../contracts/device-contract.md#peer-device-information) |
| 0042 | [Bounded P2P and Relay hedging](proposed/0042-bounded-p2p-relay-hedging.md) | proposed (Phase 1 implemented with local process acceptance and quota release; Phase 2 continuation implemented) | [pipeline](../architecture/pipeline.md), [hybrid Relay contract](../contracts/hybrid-relay-contract.md), [sync backend contract](../contracts/sync-backend-contract.md), [observability contract](../contracts/observability-contract.md) |
| 0043 | [Quick Panel interaction latency and reliability telemetry](proposed/0043-quick-panel-telemetry.md) | proposed ([receipt](../exec/0043-quick-panel-telemetry.md)) | [observability](../architecture/observability.md), [observability contract](../contracts/observability-contract.md), [local service contract](../contracts/local-service-contract.md), [Quick Panel contract](../contracts/desktop-quick-panel-contract.md) |
| 0044 | [客户端错误追踪与崩溃上报（PostHog Error Tracking）](proposed/0044-posthog-error-tracking.md) | proposed (accepted) | [observability](../architecture/observability.md), [observability contract](../contracts/observability-contract.md), [local service contract](../contracts/local-service-contract.md) |
| 0045 | [Action Cue, Host Quick Open, Extensible Action Contract, and `unic-helper` Role](proposed/0045-plugin-cue-and-helper-role.md) | proposed (redesigned; awaiting re-implementation) | [Action contract](../contracts/clipboard-action-contract.md), [local service contract](../contracts/local-service-contract.md), [Desktop runtime](../architecture/desktop-runtime.md), [pipeline](../architecture/pipeline.md) |
| 0046 | [Mobile sync conflict priority and ordering](archive/0046-mobile-sync-conflict-priority-and-ordering.md) | archive | [pipeline](../architecture/pipeline.md), [overview](../architecture/overview.md), [pipeline contract](../contracts/pipeline-contract.md), [Engine contract](../contracts/engine-contract.md), [hybrid relay contract](../contracts/hybrid-relay-contract.md), [sync backend contract](../contracts/sync-backend-contract.md) |
| 0047 | [Local audit log and clipboard lifecycle tracing](proposed/0047-clipboard-lifecycle-audit-log.md) | accepted, performance acceptance open | [pipeline](../architecture/pipeline.md), [desktop-runtime](../architecture/desktop-runtime.md), [Engine contract](../contracts/engine-contract.md), [local service contract](../contracts/local-service-contract.md) |
| 0048 | [Multi-Node Official Relay, Cross-Origin Routing, and Quota Leases](proposed/0048-multi-node-relay-and-quota-lease.md) | proposed (draft) | [hybrid relay contract](../contracts/hybrid-relay-contract.md), [pipeline](../architecture/pipeline.md) |
| 0049 | [Combined Self-Hosted Relay Deployment and Tailcat Enrollment](proposed/0049-self-hosted-relay-tailcat.md) | accepted, implementation in progress | [hybrid relay contract](../contracts/hybrid-relay-contract.md), [identity and trust](../architecture/identity-and-trust.md), [desktop runtime](../architecture/desktop-runtime.md) |
