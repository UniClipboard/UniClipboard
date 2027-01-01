# 接口契约索引（`docs/contracts/`）

本目录存放 `unic` 的接口、DTO、协议与运行边界的精确规格。修改核心、本地服务、插件协议或各端集成前，请先阅读对应契约；涉及公开契约变更时，须先向用户展示复现证据、受影响条款与变更方案，待确认后再实施。

| Interface or operation | Specification |
|---|---|
| `Engine`, `Nearby`, `SubscribeEvents` | [Public SDK](engine-contract.md) · [Host SDK calls, automatic text, clipboard observation and history resends](engine-contract.md#submission-and-actions) · [Submission, leases and clipboard](engine-clipboard-contract.md) · [Local audit](local-audit-contract.md) |
| `unicd`, `/v1/config`, `unic init` | [Local service](local-service-contract.md) · [Request limits and received records](local-service-contract.md#headless-operations) · [Configuration and initialization](local-service-config-contract.md) |
| Pairing, `/v1/pending`, LAN | [Desktop GET /v1/status and pairing tickets](engine-contract.md#11-桌面宿主) · [Approval snapshots](local-service-contract.md#device-approval) · [LAN requests](local-service-contract.md#scoped-lan-requests) |
| `desktopui`, Cue, Quick Panel, history | [Windows and native notifications](desktop-workspace-contract.md) · [Desktop incoming Cue, file progress and dismissal](desktop-workspace-contract.md#inbound-receive-progress) · [Quick Panel and Stack](desktop-quick-panel-contract.md) · [History and files](desktop-history-contract.md) |
| Desktop settings, audit, pairing and marketplace | [Settings and diagnostics](desktop-settings-contract.md) · [Devices and plugins](desktop-devices-plugins-contract.md) |
| External Go sync instances, credentials, first start and immediate disable | [Desktop instances](desktop-devices-plugins-contract.md#external-sync-instances) · [Start and stop API](local-service-plugins-contract.md#marketplace-and-installation-lifecycle) · [CLI `unic plugin disable` and uninstall](plugin-contract.md#cli-禁用与卸载) |
| Native mobile, App Group, keyboard and Share Extension | [Mobile interactions](mobile-client-contract.md) · [Files and JSON fields for mobile settings and manual Relay credentials](mobile-client-contract.md#settings-persistence-and-relay) · [iOS extensions and sending](ios-extensions-contract.md) |
| `telemetry.enabled`, log ZIP, PostHog, `traceparent` | [Billing safeguards §1.1](observability-contract.md#11-telemetry-billing-safeguards) · [Logs and diagnostics](observability-contract.md) · [Metrics, events and traces](observability-signals-contract.md) · [Metric aggregation, attribute limits and overflow](observability-signals-contract.md#32-聚合丢失与重启) · [Desktop and service resource sampling and reporting windows](observability-signals-contract.md#141-control-aggregation-and-disable-semantics) |
| `release/products.toml`, packaging and publication | [Build identity and joint delivery](release-contract.md) · [Desktop packaging and upgrades](release-desktop-contract.md) · [Android and iOS](release-mobile-contract.md) |

## 核心与流水线

- 接入 [Engine 公共契约](engine-contract.md)时，先查 [Go SDK 签名](engine-contract.md#2-接口总览)、[`New` 创建选项与数据目录](engine-contract.md#31-创建参数)和[宿主回调接口](engine-contract.md#host-callback-types)。运行中断时查[订阅丢失事件后的快照恢复](engine-contract.md#9-状态与事件)和[取消与超时错误码](engine-contract.md#10-错误契约)。
- 排查重复复制或发送时，区分[发送操作与远端回执](engine-clipboard-contract.md#62-提交与操作)、[内容租约、接收和去重记录的保留时间](engine-clipboard-contract.md#7-资源租约与接收列表)、[本地剪贴板观察与防回环](engine-clipboard-contract.md#81-本地观察)和[应用票据](engine-clipboard-contract.md#82-应用流程)。
- [原始剪贴板图片的 MIME 与大小上限](original-image-contract.md#2-formats-and-bounds)覆盖 PNG、JPEG、TIFF、WebP、GIF、HEIC 和 HEIF。另见[平台支持矩阵](original-image-contract.md#4-platform-and-entry-point-matrix)和[原生验收](original-image-contract.md#6-verification-before-capability-claims)。
- [流水线提交契约](pipeline-contract.md)涵盖提交与网络结果、入口状态转换、提交屏障和资源账本。查阅[提交去重与保留 `MaxSubmissions`、`SubmissionTTL`](pipeline-contract.md#4-幂等并发与保留)了解幂等边界。
- [本机历史契约](history-contract.md)说明稳定历史 ID、内容租约、更新和删除。查列表见[基础查询与分页](history-contract.md#3-基础查询与分页)，查过期与配额见[本机历史自动清理、保留天数 `RetentionDays`、数量 `MaxItems` 和排除标签](history-contract.md#unified-cleanup-and-storage-budgets)。
- [History search contract](history-search-contract.md) 说明文本与文件查询、类型过滤和分页。查阅 [`SearchHistory` result limits, terms and preview](history-search-contract.md#limits-and-isolation) 核对请求上限。
- [目录内容](directory-contract.md)涵盖延迟引用、文件策略分组和接收所有权。参见[目录快照清单与文件载荷限制](directory-contract.md#manifest-and-payloads)。
- [来源应用元数据](source-application-contract.md#data-model)规定标识符、图标和长度限制。参见[采集](source-application-contract.md#capture-and-icons)和[隐私边界](source-application-contract.md#persistence-synchronization-and-ownership)。
- [SDK 扩展类型契约](sdk-extension-contract.md)说明[可选值与零值](sdk-extension-contract.md#1-公共边界与表示)、[提交与 Action DTO](sdk-extension-contract.md#2-提交与-action-dto)和[历史 DTO](sdk-extension-contract.md#3-历史-dto)。接入插件时查 [Go 与 Lua 插件装配、配置所有权和 `PluginOrder`](sdk-extension-contract.md#4-插件装配与配置所有权)。排查启动失败时，对照 [Engine `api.Code` 与插件 RPC 错误分类](sdk-extension-contract.md#5-统一错误分类)。

## 同步、身份与协议

- [设备与后端关联契约](device-contract.md)区分[发现、配对和关联授权](device-contract.md#3-发现配对与关联授权)、[局域网审批](device-contract.md#scoped-lan-approval)和[撤销所有路径](device-contract.md#5-权限与撤销)。
- [身份协议](identity-protocol.md)说明设备身份与配对认证。握手字段见 [P2P 身份证明的 Hello、`context_binding` 与 nonce](identity-protocol.md#4-p2p-身份证明peer_sessions)，重连见[运行时代际](identity-protocol.md#45-authenticated-runtime-generation)。
- [同步后端业务契约](sync-backend-contract.md)包含[进程外同步后端初始化与启动 RPC](sync-backend-contract.md#1-职责与生命周期)、[状态快照与撤销屏障](sync-backend-contract.md#2-状态快照修订与撤销)、[设备信息能力协商与 JSON 载荷](sync-backend-contract.md#peer-device-information)和[候选设备介绍 `sync_host.introduce` 与会话批准](sync-backend-contract.md#3-hello配对与连接授权)。
- 同步传输见[接收准入](sync-backend-contract.md#5-接收准入流与交付)、[跨网络文件权限](sync-backend-contract.md#global-file-permission-0016)和[重连时的剪贴板补传控制帧与候选 ID](sync-backend-contract.md#clipboard-catch-up-on-reconnect)。
- 外部后端接入见[当前管理操作与并发限制](sync-integration-contract.md#current-instance-management)、[表单和确认步骤](plugin-rpc-contract.md#management-profile)与 [SyncClipboard 服务端行为](sync-integration-contract.md#7-syncclipboard-server-profile)。扩展设计见[目标生命周期](sync-integration-contract.md#42-lifecycle-and-side-effects)。
- [混合中转同步契约](hybrid-relay-contract.md)说明分块信封、预签名 S3 传输、凭据与配额准入、P2P 回退、分块续传及先回执后清理的顺序。信箱读写权限见 [Relay Owner Auth 的请求头、时间戳与 nonce](hybrid-relay-contract.md#32-接收方请求鉴权owner-auth)。
- 文件发不出去时，先核对[跨网文件大小和图片限制](engine-clipboard-contract.md#sync-settings-and-file-ownership)，再查[中转密文配额、分片大小、上传并发与过期](hybrid-relay-contract.md#6-默认配置与资源硬边界)。
- [后端迁移契约](backend-migration-contract.md)：全新设备/传输身份初始化、私有目录/锁、恢复边界与显式装配入口。

## 插件与 Action

- 接入 [Go 和 Lua 插件](sdk-extension-contract.md#go-and-lua-plugin-options)时，先确认装配顺序，再核对[插件 ID 和能力声明](plugin-contract.md#1-标识能力与入口)与[实例生命周期](plugin-contract.md#2-生命周期与失败)。
- 实现同步插件时，按部署方式选择 [Go 后端接口](plugin-contract.md#go-backend-interfaces)。管理操作见[单实例任务、全局并发与截止时间](sync-integration-contract.md#current-instance-management)。
- 处理器见 [Processor stage and `plugins.order`](plugin-contract.md#processor-stage-and-pluginsorder) 及 [Processor 策略标签、`AddTag` 和 `RemoveTag`](plugin-contract.md#processor-标签与过期策略)。返回操作结果见 [ActionContext 与结果方法](plugin-contract.md#actioncontext-与结果方法)。
- 安装和运行插件时，查阅[市场目录下载大小与条目数](plugin-contract.md#marketplace-catalog)和[历史内容异步丰富与必需标签](plugin-contract.md#asynchronous-history-enricher)。
- [插件 RPC 核心协议](plugin-rpc-contract.md)定义[帧头与标识符](plugin-rpc-contract.md#1-通道帧与标识)、[子进程握手与流量限制](plugin-rpc-contract.md#2-握手描述与限制)、[嵌套调用、超时与取消](plugin-rpc-contract.md#3-调用反向调用与取消)和[外部渠道的 `backend.submit` 和 `backend.report`](plugin-rpc-contract.md#4a-外部渠道与身份方法)。
- [插件设置 Schema 契约](plugin-settings-contract.md)包含[配置大小和字段限制](plugin-settings-contract.md#1-格式与支持范围)、UI 提示、Go 生成、校验、默认值与秘密字段。
- [Action 契约](clipboard-action-contract.md)涵盖 `ListActions`、`RunAction` 和 `origin=action` 历史条目。参见[Action 声明、Action ID、Go 和 Lua 的输入类型 `Accepts`、placements、effect 与 timeout_ms](clipboard-action-contract.md#2-声明与列表)。
- 宿主执行动作时，查阅 [Action 写入新历史条目的条件](history-contract.md#5-历史接收列表与使用)和 [Go ActionContext 的结果方法](plugin-contract.md#4-处理上下文)。
- [Lua 运行时契约](lua-runtime-contract.md)说明上游版本锁定、增强 VM、白名单及[脚本编译、指令、调用栈与内存预算](lua-runtime-contract.md#2-执行与资源预算)。

## 本地服务与外部访问

- [本地服务契约](local-service-contract.md)说明 `unicd` 的私有 socket、Desktop 禁调 `unic`、无头提交、适配器会话、桌面更新、服务生命周期与离线日志归档。订阅 `/v1/events` 前查阅[本地事件订阅、SSE 通知队列与心跳](local-service-contract.md#local-event-delivery)。
  - 命令行临时服务的[租约数量](local-service-contract.md#usage-leases)、[启动和退出时限](local-service-contract.md#launcher-rules)及[发送前等待连接、轮询操作结果](local-service-contract.md#operation-observation)。
  - 桌面宿主的[适配器会话与命令上限](local-service-contract.md#adapter-session)及[守护进程无法写入时的面板本地写入协议](local-service-contract.md#explicit-application-without-a-native-daemon-adapter)。
  - [外部剪贴板 API 契约](external-clipboard-api-contract.md)定义 `/ext/v1` 的[监听地址、令牌轮换与跨域请求](external-clipboard-api-contract.md#external-clipboard-api)、[写入大小与幂等键](external-clipboard-api-contract.md#clipboard-writes)和[事件订阅与心跳](external-clipboard-api-contract.md#clipboard-events)。
  - [本地服务配置与 CLI 初始化契约](local-service-config-contract.md)：`/v1/history/search*`、`GET/PUT /v1/config` 偏好与存储/中转投影、目录提交取消、显式 CLI 迁移初始化（`cli-migration.json`、exit 6 `migration_required`、`unic init`/`migrate`）。
  - [本地服务插件、同步后端与 Action Cue 契约](local-service-plugins-contract.md)：`/v1/plugins*` 设置/市场/安装/启停/回滚、`/v1/sync-backends`、历史批注与 `/v1/cue*` Action Cue 槽位。
  - [本地审计日志与性能契约](local-audit-contract.md)规定 `/v1/audit` 的[导出流时限与清空](local-audit-contract.md#export-and-clear)、[保留天数与采样缓存](local-audit-contract.md#queries-and-retention)及[进程注册和性能图采样](local-audit-contract.md#local-audit-performance)。

## 桌面窗口与快捷面板

- 桌面窗口的[侧栏和抽屉断点](desktop-workspace-contract.md#adaptive-layout)、[悬停和切换动画](desktop-workspace-contract.md#desktop-motion)、[发送通知](desktop-workspace-contract.md#outbound-send-notices)与[复制反馈卡片](desktop-workspace-contract.md#copy-feedback)。
- 浏览桌面历史时，查[窄窗口工具栏与搜索](desktop-history-contract.md#history-toolbar-and-detail-views)、[滚动预取与缓存释放](desktop-history-contract.md#history-detail-prefetch)及[缩略图和文件预览限制](desktop-history-contract.md#history-previews)。
- 使用历史条目时，查[命令行还原与发送等待](desktop-history-contract.md#restore)、[桌面再次发送](desktop-history-contract.md#send-from-desktop-history)及[接收文件清理边界](desktop-history-contract.md#cleanup-invariants)。
- 桌面配置见[中转和大小单位](desktop-settings-contract.md#settings)、[标签颜色与修订号](desktop-settings-contract.md#saved-configuration-and-revisions)及[审计工作区与进程登记](desktop-settings-contract.md#audit-workspace)。加载状态见[附近设备列表](desktop-devices-plugins-contract.md#device-management)和[在线插件市场](desktop-devices-plugins-contract.md#online-plugin-marketplace)。
- [Native BoardUI component contract](boardui-native-contract.md)：生产展示层归属、源组件边界、调用方持有状态与原生验收边界。
- [Desktop Quick Panel contract](desktop-quick-panel-contract.md)说明焦点与自动粘贴边界。参见[桌面 Quick Panel 文本合并提交与 Cue](desktop-quick-panel-contract.md#text-merge-submission)。
  - 打开面板时，查[激活入口](desktop-quick-panel-contract.md#public-entry-admission-and-activation)、[Windows 保留焦点与键盘输入](desktop-quick-panel-contract.md#windows-keep-focus)、[长按检测](desktop-quick-panel-contract.md#hold-shortcuts)及[全局快捷键注册与默认时长](desktop-quick-panel-contract.md#native-shortcut-registration)。
  - 使用面板时，查[粘贴后重新打开](desktop-quick-panel-contract.md#preview-and-placement)与[悬浮堆栈队列和光标跟随](desktop-quick-panel-contract.md#floating-stack-desktopstack)。
- [Desktop E2E contract](desktop-e2e-contract.md)：桌面端端到端测试与验证契约。

## 移动端与扩展

- 手机端交互见[导航布局和刷新反馈](mobile-client-contract.md#navigation-and-layout)、[历史文件和目录预览](mobile-client-contract.md#history-and-devices)、[订阅刷新和图片缓存](mobile-client-contract.md#events-and-refresh)及[前台采集和写入剪贴板](mobile-client-contract.md#foreground-capture-and-application)。
- iOS 应用与扩展共用存储时，查[后台发送与引擎释放](ios-extensions-contract.md#app-group-ownership-and-background-sends)、[键盘置顶项](ios-extensions-contract.md#keyboard-extension)、[扩展等待局域网和观察发送进度](ios-extensions-contract.md#shared-extension-sender)及[分享暂存数量与文字大小](ios-extensions-contract.md#staging-and-delivery)。

## 诊断与发布

- 诊断日志见[本机轮转、远程批量发送与退出时限](observability-contract.md#71-资源上限)、[离线 ZIP](observability-contract.md#12-offline-local-log-export)和[支持报告的内容、大小与请求时限](observability-contract.md#report-contents-and-delivery)。
- PostHog 分开规定[产品埋点队列与传输限制](observability-signals-contract.md#102-sdk-resource-and-transport-bounds)和[崩溃上报脱敏与限频](observability-signals-contract.md#17-error-tracking-and-crash-reporting-exception)。
- 桌面发布见[增量索引与安装包配额](release-contract.md#numbered-desktop-updater-and-delivery)、[下载超时与重试](release-desktop-contract.md#native-application-updates)及[发布说明](release-contract.md#stable-release-notes)。
- 移动发布见 [TestFlight 上传重试](release-mobile-contract.md#testflight-upload-and-retry)、[应用商店发布说明长度](release-mobile-contract.md#app-store-promotion)、[上架后重试](release-mobile-contract.md#promotion-retries)及 [F-Droid 提交](release-mobile-contract.md#f-droid-submission)。
