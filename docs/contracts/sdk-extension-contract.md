# SDK 扩展类型与错误契约

> The host supplies `builtin.tailcat` as an in-process `api.PluginInstance`.
> Only external instances need an executable, digest and RPC handshake.
> Both forms follow the same device authorization and backend rules.

| Topic | Types and behavior |
|---|---|
| Submissions, actions and history | [Submission and action DTOs](#2-提交与-action-dto) · [History DTOs](#3-历史-dto) · [Pipeline](pipeline-contract.md) · [Actions](clipboard-action-contract.md) · [History](history-contract.md) |
| Devices, candidates, pairing and bindings | [Public types](../../engine/api/devices.go) · [Device contract](device-contract.md) |
| `engine.Options`, `LuaPluginSpec`, `PluginOrder` | [Plugin configuration and ownership](#4-插件装配与配置所有权) · [Installation and lifecycle](plugin-contract.md) |
| `api.Code`, plugin RPC | [Error categories](#5-统一错误分类) |

## 1. 公共边界与表示

The declarations below use unqualified names for readability. Import shared types
and enum values directly from [`engine/api`](engine-contract.md#public-data-contracts).
Use `engine` for the runtime, validation, resource handles and public errors.

公开签名、字段、导出泛型参数不得暴露 internal、SQLite、tailcat、mygo 或 VM 类型。独立的 `plugin` SDK 不依赖 Engine。

新枚举使用各自的命名 string 类型，不能复用网络 Operation 的 Phase 或入参 Origin。ID 均不透明。插件实现标识与配置实例标识分离，同一外部 Go 同步实现可有多个实例。后端策略、结果和设备关联按[运行时实例 ID](engine-contract.md#configured-sync-backend-instances)定位。

nil 指针表示字段尚无值/不适用，不能用零枚举猜测状态；非空字段必须是已定义枚举，不能传空字符串。切片、映射、指针及嵌套 Config 全部深拷贝。Go SDK 不强制经过 JSON；对外新增 JSON 适配使用 snake_case，uint64 修订/序号按十进制字符串编码，时间为 Unix 毫秒 int64；RPC 仍按自身 Schema 编码字节/时间，不复用 SDK JSON 标签。桌面 API 与公开 SDK 同批更新，不保留旧形状兼容适配。

## 2. 提交与 Action DTO

```go
type PluginID = api.PluginID
type ItemID string
type HistoryID string
type SubmissionPhase string
type SyncDisposition string
type BackendDisposition = api.BackendDisposition

type CommitRequest struct {
    CancelOnContext bool
    RequestID RequestID
    LeaseID LeaseID
    WritebackGuard *WritebackGuard
    BackendIDs []PluginID
    DeviceIDs []DeviceID
    LocalOnly bool
    SuppressCue bool
}
type AutomaticTextRequest struct {
    RequestID RequestID
    Text string
}
type SubmissionResult struct {
    Stage string
    RequestID RequestID
    Phase SubmissionPhase
    ItemID ItemID
    HistoryID HistoryID
    SyncDisposition SyncDisposition
    OperationID OperationID
    BackendResults []BackendSubmissionResult
    SyncError *Error
    Error *Error
}
type BackendSubmissionResult struct {
    BackendID PluginID
    Disposition BackendDisposition
    Error *Error
}
type ActionSpec struct {
    TimeoutMS int64 // zero: 10s, maximum: 300000ms
    ID string
    Title string
    Icon string
    Accepts []string
    Effect string // commit_text (default), open_url, notify, export_file
    Placements []string // required non-empty unique subset of {history.item_menu, history.context_menu, history.toolbar, history.actionbar_more, quick_panel, cue}
    PostActions []string // effect-dependent; see the Action contract §2 ("none" exclusive)
    Cue *plugin.ActionCueSpec // required iff Placements contains "cue"
}
type ActionInfo struct {
    Key string // pluginID/actionID
    PluginID PluginID
    ID string
    Title string
    Icon string
    Accepts []string
    Effect string
    Placements []string
    PostActions []string
    Cue *plugin.ActionCueSpec
}
type RunActionRequest struct {
    CancelOnContext bool
    RequestID RequestID
    Key string
    HistoryID HistoryID
}
type ActionResult struct {
    Effect *ActionEffect // api.ActionEffect: validated non-history host intent
    RequestID RequestID
    ItemID ItemID
    HistoryID HistoryID
    Phase SubmissionPhase
    SyncDisposition SyncDisposition
    OperationID OperationID
    BackendResults []BackendSubmissionResult
    SyncError *Error
}
```

SubmissionPhase 为 processing/committed/failed；SyncDisposition 与 BackendDisposition 的不同取值及聚合遵循提交契约和 0007。BackendResults 按 BackendID 排序且不重复。processing/failed 时 SyncDisposition 为空，OperationID/HistoryID 为空；failed 必有 Error。committed 时 Error=nil；仅同步 failed 有 SyncError，只有 queued 有 OperationID。HistoryID 仅成功持久化时非空，不能以其空值判断是否 committed。

ActionInfo/ActionSpec field limits follow the [plugin contract §1](plugin-contract.md#1-标识能力与入口) and [Action contract §2](clipboard-action-contract.md#2-声明与列表). Go Actions accept text/image/files; Lua input remains text-only. Only `commit_text` commits a new text history item. `open_url`, `notify` and `export_file` return a validated `ActionResult.Effect` (`api.ActionEffect`) without creating history or triggering sync; `ItemID` and `HistoryID` remain empty. `RunAction` failures return `engine.Error` without creating an item. Successful results have `Phase=committed`, including non-history intents; this phase does not imply a history commit. See the [Action contract](clipboard-action-contract.md).

For both target lists, preserve omitted or null as nil and reject explicit
`[]` and duplicates. JSON adapters must preserve this distinction. Omit both
lists for `LocalOnly`. See [request identity](pipeline-contract.md#4-幂等并发与保留)
for ordering and replay. `SuppressCue` skips Action Cue matching.
`WritebackGuard` is reserved. A non-nil guard returns `unsupported`.

`ObservationResult` exposes `Disposition`, `OperationID` and `HistoryID` as defined in the [Engine contract](engine-contract.md). `State.HistoryRevision` is a `uint64`. `ReceiptID` identifies a receipt. Multiple receipts can share a durable `HistoryID`. A temporary receipt has no history ID. State does not embed submission or history tables.

既有 ActiveApply 保留 ContentID，新增 `Kind ApplyKind`（received/history）、`HistoryID HistoryID`，已有 ReceiptID 改为按 Kind 可空。只有对应源 ID 非空；历史删除后仍可保留关联 ID。ApplyTicket 的 Token/ContentID/LeaseID 不变，不在 State 中加入租约。ReportApplyResult 的 ErrorCode 沿用稳定码输入，不接收原始平台错误文本。

发送 TargetStatus 的目标结构如下；ApplyKind 和 SyncTargetKind 都是独立命名 string 类型。TargetKind 为 device/repository，TargetID 是不透明 string：device 时等于 DeviceID 的字符串，repository 时为实例内稳定仓库标识，禁止用 URL/凭据作 ID。目标展示直接使用 TargetKind/TargetID，PeerID 冗余字段在接口修订时移除。没有新增 canceled 目标枚举，取消仍以 failed + cancelled/suspended 等稳定错误表达。

```go
type ApplyKind string
type SyncTargetKind = api.SyncTargetKind
type ReceiptStage string // "", "local_written", "remote_received", "remote_discarded"
type TransferProgress struct {
    BytesSent  int64
    TotalBytes int64
    PartIndex  int
    PartCount  int
}
type TargetStatus struct {
    BackendID    PluginID
    TargetKind   SyncTargetKind
    TargetID     string
    PeerID       DeviceID
    State        TargetState // queued, sending, sent, discarded, failed, superseded
    ReceiptStage ReceiptStage
    Progress     *TransferProgress
    Error        *Error
}
type ReceiveState string // receiving, committed, discarded, failed
type ReceiveProgress struct {
    BytesReceived int64
    TotalBytes    int64
    PartIndex     int
    PartCount     int
}
type ReceiveOperation struct {
    BackendID   PluginID
    PeerID      DeviceID
    State       ReceiveState
    ContentKind string
    FileCount   int
    Progress    ReceiveProgress
}
```

## 3. 历史 DTO

```go
type HistoryKind string
type HistoryOriginKind string
type HistorySyncState string
type HistoryOrigin struct {
    Kind HistoryOriginKind
    DeviceID DeviceID
    PluginID PluginID
}
type HistoryPartSummary struct {
    Available bool
    Kind PartKind
    MIME string
    Size int64
}
type HistoryBackendSyncState struct {
    BackendID PluginID
    State HistorySyncState
    Disposition BackendDisposition
    ErrorCode Code
}
type HistoryTargetSyncState struct {
    BackendID PluginID
    TargetKind SyncTargetKind
    TargetID string
    PeerID DeviceID
    State TargetState
    ReceiptStage ReceiptStage
    TransportRoute TransportRoute
    ErrorCode Code
    UpdatedAtMs int64
}
type HistoryItem struct {
    ID HistoryID
    Revision uint64
    Kind HistoryKind
    Origin HistoryOrigin
    SourceApplication *sourceapp.Application
    CreatedAtMs int64
    UpdatedAtMs int64
    LastSeenAtMs int64
    LastUsedAtMs int64
    ExpiresAtMs int64
    Tags []string
    Parts []HistoryPartSummary
    TotalBytes int64
    SyncState HistorySyncState
    BackendSyncStates []HistoryBackendSyncState
    SyncTargets []HistoryTargetSyncState
}
type HistoryFilter struct {
    Kinds []HistoryKind
    Tags []string
    OriginKinds []HistoryOriginKind
    DeviceID DeviceID
    CreatedFromMs int64
    CreatedBeforeMs int64
}
type ListHistoryRequest struct {
    Limit int
    Cursor string
    Filter HistoryFilter
}
type HistoryPage struct {
    Items []HistoryItem
    NextCursor string
    HistoryRevision uint64
}
type UpdateItemRequest struct {
    ID HistoryID
    ExpectedRevision uint64
    Tags *[]string
    ExpiresAtMs *int64
}
type DeleteItemRequest struct {
    ID HistoryID
    ExpectedRevision uint64
}
type ApplyHistoryRequest struct {
    HistoryID HistoryID
    ExpectedEpoch string
    ExpectedSequence uint64
}
type HistoryOptions struct {
    MaxBytes int64
}
```

HistoryKind accepts text/image/files/directory/directory_reference. HistoryOriginKind accepts local_system/remote_device/explicit/action/external/migration. HistorySyncState accepts not_requested/pending/sent/partial/failed/interrupted. Only remote_device carries DeviceID. Action and external origins carry PluginID. Apply and forwarding rules use the actual entry path independently of the latest public origin. PartKind uses representation/file. Summaries exclude names, part IDs, paths and payloads.

`BackendSyncStates` contains one entry per reported backend in BackendID order.
`State` summarizes actual targets. `Disposition` records the latest decision for that backend. `ErrorCode` carries only a stable error category.
`SyncTargets` is unique and sorted by `(BackendID, TargetKind, TargetID)`.
It retains delivery state, `ReceiptStage`, `TransportRoute` and stable errors across restart. It excludes secrets and transient byte progress.
`SendHistory` merges results by target. Restart marks pending sends and queued or sending targets as interrupted. It does not replay queued work.
A blocked send, an absent backend or a receipt without forwarding may have only a `not_requested` aggregate.
Removing a plugin does not erase stored summaries.

UpdateItem 的 nil Tags 表示不变，非 nil 且空切片表示清空；nil ExpiresAtMs 表示不变，指向 0 表示移除期限。Created 时间边界不得为负，两个非零边界须 from < before；0 是无边界。其余上限、排序、游标与 CAS 错误按历史契约。

HistoryOptions.MaxBytes supplies an optional startup limit for history payloads. Zero delegates to the effective application storage budget. Negative values are invalid.
Live cleanup fields belong to Settings.History: AutoCleanup, RetentionDays, MaxItems, and ExcludedTags.
MaxItems=0 is unlimited. Settings.Storage.MaxBytes controls the shared managed payload budget, defaulting to 4 GiB.
See the [history contract](history-contract.md) for tag matching, storage pressure, and deletion ownership.
Resources retain MaxSubmissions/SubmissionTTL and MaxSyncDedupEntries/SyncDedupTTL with defaults of 1024/30 minutes and 100000/7 days.

## 4. 插件装配与配置所有权

### Go and Lua plugin options

Hosts configure plugins through [`engine.Options`](../../engine/options.go).
Without plugins, Engine runs locally. Release hosts explicitly register `builtin.tailcat`.

| Option | Type | Host input |
|---|---|---|
| `Plugins` | `[]api.PluginInstance` | Each [Go instance](../../engine/api/plugins.go) supplies either an in-process `Plugin` or an external `Process`. |
| `LuaPlugins` | `[]api.LuaPluginSpec` | Read the script and pass its source as a Go `string` in [`LuaPluginSpec.Source`](../../engine/api/actions.go), up to 256 KiB. |
| `PluginOrder` | `[]string` | List all or some instance IDs. Unlisted instances come first. |
| `Resources.MaxSyncBackends` | `int` | Limit concurrently enabled backends to 1–32. Zero selects the default of 8. |

Engine loads three groups, preserving the order of each source slice.

1. Go instances from `Plugins` omitted from `PluginOrder`.
2. Lua instances from `LuaPlugins` omitted from `PluginOrder`.
3. Listed instances in `PluginOrder` order.

For Go instances `example.a`, `example.b` and Lua instance `example.c`,
`PluginOrder: []string{"example.a"}` yields `example.b`, `example.c`, `example.a`.

Processors run `guard` before `annotate`. `PluginOrder` controls only the
[order within a stage](plugin-contract.md#processor-stage-and-pluginsorder).
Load order does not serialize delivery across targets.

实例 ID 必须唯一。`Disabled` 实例保留 ID 并校验描述，但不启动进程。`OnError` 支持 `continue`（默认）和 `block_sync`。Lua 插件不能声明 `sync_backend`。脚本重载与配置替换分别通过 `ReloadLuaPlugin`、`ConfigureLuaPlugin` 在回调边界生效，见 [Lua 运行时](lua-runtime-contract.md#4-失败与热替换)和[设置 API](plugin-settings-contract.md#4-runtime-configuration)。

[`Settings.BackendPolicies`](../../engine/api/settings.go) 按后端实例 ID 保存标准同步策略，类型为 `map[api.PluginID]api.BackendSyncPolicy`。桌面 TOML 的 `.sync` 映射到该表。启动时仅接受已启用的同步后端 ID。缺少的键默认允许 `Text`、`Images`、`Files`，`AutoFileMaxBytes` 为 0。显式全 false 保留。自动文件阈值范围为 0 到 4 GiB。

完整 `Settings` 零值使用默认设置。关闭全局同步时从 `DefaultSettings()` 开始，将 `Sync.Enabled` 设为 false。`UpdateSettings` 按修订号替换完整配置，缺省的后端策略恢复默认值。装配、启用和顺序由宿主管理。日志和公开 State 不包含程序路径、源码或插件专属配置。

Config 限于 JSON 对象，最大编码 64KiB、嵌套深度32；数字保留 json.Number（以 `encoding/json` 定义为准），拒绝 NaN/Inf、重复键、未知 Go 对象/指针、循环结构及不能无损往返的数值。核心先做结构/限额校验，再由插件 Init 按完整允许键集合递归校验专属配置；未知键返回 invalid_config，不可静默忽略。SDK 提供严格解码辅助，Go 模板必须启用未知字段拒绝；Lua Init 使用同等严格的配置工具。无需在安装阶段执行插件来校验专属键，清单默认配置也不能证明某个任意键受支持。

启动任一 Init 拒绝即启动失败；热替换候选拒绝则保留旧实例。配置/校验错误只返回稳定类别及公开插件 ID，不能回显错误值、源码或嵌套配置秘密。普通插件 Config 不得出现用来替代 Engine 标准同步策略的授权字段。

## 5. 统一错误分类

For plugin initialization and callback failures, check which boundary reported the error. The `on_error` policy applies to processors. See [Action failures](clipboard-action-contract.md#4-失败与幂等) for errors returned to a caller of `RunAction`.

Engine 调用方用 `errors.As` 取得 `*engine.Error`，按 [公开的 `api.Code`](../../engine/api/errors.go) 分支。插件进程使用独立的 [RPC 错误码](../../plugin/rpc/messages.go)，其中包含 `invalid_config` 和 `plugin_panic`。父端将未知 RPC 错误码视为协议错误。

| 场景 | 所在层的 code / 结果 | 处理与重试边界 |
|---|---|---|
| DTO/枚举/UTF-8/大小声明/装配形状非法 | invalid_argument | 接纳前拒绝；不缓存提交，不泄漏输入 |
| 插件拒绝无效配置 | RPC `invalid_config` | Engine 创建时 `Init` 失败返回 `invalid_argument`，即时启动时 `Init` 失败返回 `unavailable` |
| Spec 版本/API/协议不匹配，非法帧或越权 RPC | protocol_mismatch | 拒绝会话并回收；身份不符用 identity_mismatch |
| Lua 源码语法或插件表结构非法 | `invalid_argument` | 启动或重载失败，不转发语法诊断片段 |
| Go 回调 panic | RPC `plugin_panic` | SDK 恢复并脱敏，处理回滚 patch，按 on_error 继续或禁发 |
| Lua 常规抛错或无法细分的插件内部失败 | internal | 回滚 patch，丢弃失败状态；不能重放当前提交 |
| 墙钟超时 / 工作取消 | timeout / cancelled | 回滚未采纳 patch；挂起取消的工作可用 suspended，Stop 用 cancelled |
| 指令/原生工作/逻辑分配或有界槽位耗尽 | resource_exhausted | 释放所有预留，Lua 丢弃状态；不是精确 RSS 保证 |
| 用户/协议内容大小超限 | limit_exceeded | 与存储/队列容量不足区分；合法入站按后端规则 drain |
| 数据库/磁盘 I/O 错误、插件进程退出 | unavailable | SQLite busy 超时用 timeout；可识别的容量耗尽用 resource_exhausted；不转发底层错误 |
| 历史 CAS/幂等参数/游标过滤不符 | conflict | 查新快照或换请求；同键失败缓存不重跑 |
| 历史已删/到期或请求结果已驱逐 | not_found | 不能把配对码 expired 用于历史到期 |
| 旧实例游标/票据/租约 | resource_expired | 新实例重新取得，不重建旧授权 |
| 应用槽被占用 | in_use | 宿主稍后重试；平台能力/权限用 unsupported/permission_denied |
| Action 的 Key 未知 / 来源类型不符 | not_found / unsupported | 不调用插件，不创建条目 |
| Action 未按声明的 `Effect` 恰好调用一次[对应的结果方法](clipboard-action-contract.md#3-runaction)，或结果非法 | invalid_argument（超限 limit_exceeded） | 不适用 on_error，不创建条目 |
| No backend, no targets or policy exclusion | `SyncDisposition` after commit | `CommitContent` returns a successful local result without an operation |
| 自动文件阈值跳过 | BackendDisposition=auto_file_too_large | 策略结果，不新增同名 Error.Code |

处理器失败通常由 on_error 消化，不能把 callback 错误无条件设为 SubmissionResult.Error。只有 commit 前不可恢复终态才 Phase=failed；commit 后网络错误进 SyncError/目标状态，历史已保存不能被改为失败。

Retryable 只表达未来条件可能改善；已接纳失败使用原键返回原结果，不能因 Retryable=true 自动创建新请求。timeout/cancelled 可能是调用者停止等待，须按原 RequestID 查询；不向 SDK Error 附带第三方 cause，只有宿主本次 context 错误保留标准取消/超时 cause。

## 6. 校验

验证零值与显式空值、未知枚举、深拷贝、错误分类和事件隐私。RPC 与公开 DTO 转换还要验证大整数与可选字段。分别验收本地 HTTP `/v1` 适配与 SDK 接口，跨设备行为保留双设备验证。

## Directory SDK extension

`DirectorySource.ReadDirectory` returns an operation-local `DirectoryListing` with bounded entries and a verification callback. Import a zero-size directory source through `FileInput.Source`; Engine assigns its private reference MIME. `MimeDirectory` identifies the structured manifest. `HistoryDirectory` and `HistoryDirectoryReference` distinguish immutable snapshots and deferred sources. The [directory contract](directory-contract.md) defines these representations and their resource bounds. `CommitRequest.CancelOnContext` opts into explicit cancellation; the default preserves admitted work across caller timeouts.

Go Actors receive `plugin.ActionSource` alongside `ActionContext`. Its
`Parts() []plugin.ActionPart` metadata and `OpenPart(context.Context, int)` reader
are scoped to the selected source and active invocation. See the
[Action contract](clipboard-action-contract.md#go-action-source-content).
