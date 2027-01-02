# Engine 公共契约 v0.1

<a id="63-device-selection-and-temporary-transfer"></a>
<a id="sync-settings-and-file-ownership"></a>
<a id="lan-direct-transfers"></a>

See [device selection and temporary transfer](engine-clipboard-contract.md#63-device-selection-and-temporary-transfer),
[sync settings and file ownership](engine-clipboard-contract.md#sync-settings-and-file-ownership)
and [LAN Direct transfers](engine-clipboard-contract.md#lan-direct-transfers).

> The [device contract](device-contract.md) and [identity architecture](../architecture/identity-and-trust.md) govern device identity, approval, pairing and per-instance bindings. Use them for device and pairing DTOs. A device list presents one row per device with its bindings. Export pairing material only through the explicit export operation.

- Scope: the public Go packages `github.com/uniclipboard/unic/engine` and `github.com/uniclipboard/unic/engine/api` and their host-facing semantics. The [mobile binding](../architecture/overview.md#mobile-clients-and-in-process-engine) embeds the same Engine in the Swift iOS host and the Android sync process.

本文中的“必须”是实现和契约测试要求。“宿主”指调用 SDK 的平台集成层，不是 GUI。SDK 不直接访问系统剪贴板，不创建 UI，不提供后台常驻保证。

| Task | Reference |
|---|---|
| `engine/api`, signatures and lifecycle | [Public types](#public-data-contracts) · [API overview](#2-接口总览) · [Lifecycle](#4-生命周期) |
| `Options`, `DataDir`, `Resources` | [Creation options](#31-创建参数) · [Diagnostic callbacks](#logs-与-metrics-诊断扩展) |
| Go host implementations | [Interfaces and DirectorySource.ReadDirectory](#host-callback-types) · [Directory references](sdk-extension-contract.md#directory-sdk-extension) |
| Go SDK parameters and return types | [Device lists and approval](#pairing-device-lists-and-approval-requests) · [History and Actions](#history-queries-and-action-requests) · [Clipboard and subscriptions](#clipboard-observation-writes-and-subscriptions) |
| Pairing, devices, LAN, Nearby | [Device approval](#5-配对与设备) · [LAN authorization](#scoped-lan-decisions) · [Nearby window](#nearby-pairing) |
| `CommitContent`, `SendHistory`, `BeginApply` | [Content, leases and clipboard](engine-clipboard-contract.md) · [History](history-contract.md) |
| `SubscribeEvents`, state recovery and errors | [Events and snapshots](#9-状态与事件) · [Errors](#10-错误契约) |
| `SetAuditEnabled`, sampling and retention | [Engine local audit](local-audit-contract.md#local-audit) |
| Multiple backends and `Options.RelayAuth` | [Backend instances](#configured-sync-backend-instances) · [Relay credentials](#dynamic-relay-admission-credentials-optionsrelayauth) |

## 1. 边界与通用约定

1. 公开签名只能使用标准库和公开 engine 类型，不暴露 internal、SQLite、tailcat、mygo 类型。Engine 默认拥有身份、数据库、网络与内容资源；宿主负责权限、剪贴板、主线程、通知及配置文件。
2. 每个成功返回的 DTO 都是独立快照；调用者修改切片或字节不得改变核心状态。输入在方法返回后可由调用者复用；流的例外见资源章节。
3. ID 是区分大小写的不透明字符串，禁止从中推导地址、路径或时间。DeviceID 与 0004 扩展的 HistoryID 跨进程稳定；InstanceID 每次 New 更新；其余 ID 仅在所属实例有效。旧实例 ID 的请求返回 `resource_expired`。
4. 时间统一 Unix 毫秒，仅供显示；截止时间内部使用单调时钟。序号是实例内 uint64，0 表示尚无变化；跨语言序列化为十进制字符串，防止数值精度丢失。
5. 方法允许并发调用。状态变更在明确提交点原子生效；核心不在持锁期间调用宿主代码。SDK 不指定 UI 线程。
6. By default, a caller's context controls its call and direct I/O. Admitted work continues after cancellation unless a request opts into work cancellation. Cancellation preserves committed history, trust decisions and successfully imported resources.
7. 普通查询和事件不含设备地址、票据、剪贴板正文、文件内容或绝对路径。内容只能显式读取，地址和配对码只能显式获取。日志和错误必须脱敏，包括第三方错误。审计记录遵守[剪贴板正文、路径和凭据的排除规则](local-audit-contract.md#local-audit-log)。
8. The built-in peer-session wire uses version 1. When both peers negotiate `clip_ack`, the receiver acknowledges verified Engine receive commit (or clean discard); wire v1 still does not provide remote OS clipboard/paste acknowledgments, resumable transfers or reliable offline delivery. See the [history contract](history-contract.md) for local queries and [sync backend contract](sync-backend-contract.md#transfer-progress-reporting-and-remote-receipt-ack-0034).

### Public data contracts

Import `github.com/uniclipboard/unic/engine/api` for shared data types and constants.
The hosts use the local import name `engineapi` to distinguish it from the local service API.
For example, pass an `engineapi.HistoryID` to an `engine.Engine` method and
compare its public error code with `engineapi.CodeNotFound`.

`engine/api` defines `PluginID`, `TransportKind`, `SyncTargetKind`,
`BackendDisposition`, `SyncBackendInfo`, `TransferPart`, `TransferOffer`,
`TransferRepresentation`, `TransferFile` and `TransferContent`.

It also defines these device contracts.

- Device state and classification include `Device`, `DeviceBinding`, `DeviceInfo`,
  `DeviceKind`, `DeviceOS`, `Connection`, `SyncCompatibility` and `SyncCompatibilityStatus`.
- Binding policy uses `SyncDirection` and `BindingSyncPolicy`.
- Discovery and channels use `Candidate`, `Introducer`, `Channel` and `Peer`.
- Device, binding, channel and pairing requests include `BindingRequest`, `ApproveDeviceRequest`, `LANDecision`, `AddChannelRequest`, `PairCandidateRequest`, `JoinRequest` and `JoinTicketRequest`.
- Pairing uses `PairingCode`, `PairingCodeState` and `SensitiveTicket`.

The other shared contracts are grouped by their owning files in [`engine/api`](../../engine/api).

| Files | Public data |
| --- | --- |
| `ids.go`, `errors.go` | Device, operation, request, history, item, receipt, content, part and lease IDs, and error codes |
| `runtime.go`, `settings.go` | Instance ID, self, lifecycle, network state, host capabilities, relay authentication interfaces, events, object references, limits, sync, retention and storage policies |
| [`nearby.go`](../../engine/api/nearby.go) | Foreground pairing window, peer selection handles and [Nearby actions](#nearby-pairing) |
| `operations.go`, `clipboard.go` | Commit, submission, automatic text and send requests, operation phases, progress, receipts, observation and apply data |
| `content.go`, `history.go` | Content and file inputs, source interfaces, directory listings, stored directories, LAN Direct destinations, descriptors, handles, received content, annotations, history requests, items, search results and pages |
| `plugins.go`, [`management.go`](../../engine/api/management.go) | Go plugin instances, process descriptors, options, management commands and snapshots |
| `actions.go` | Action and Cue metadata, requests, effects and Lua plugin declarations |
| `observability.go` | Diagnostic categories, product events, tracer interface, trace values, audit options, queries, summaries, capture reports and performance snapshots |

Shared types and their constants are exported only by `engine/api`.
This is a source-breaking change. Callers must import the contract package
and qualify both type names and enum values with it. For example:

```go
import (
    "context"

    "github.com/uniclipboard/unic/engine"
    "github.com/uniclipboard/unic/engine/api"
)

func backends(ctx context.Context, e *engine.Engine) ([]api.SyncBackendInfo, error) {
    return e.ListSyncBackends(ctx)
}
```

#### Host callback types

See the [diagnostic callback](#logs-与-metrics-诊断扩展) for records sent to the host and the [Go method signatures](#2-接口总览) for requests sent to Engine.

Reflection reports `github.com/uniclipboard/unic/engine/api` for these types.
Removing a forwarding alias preserves the existing identity. Moving a defined
type such as `ContentInput` changes its package identity. Update method
signatures and host implementations to use the same contract package.
For example, `DirectorySource.ReadDirectory` returns `api.DirectoryListing`.
Hosts implement `api.Tracer`, `api.RelayAuthProvider` and, when supported,
`api.OfficialRelayAuthProvider`. The LAN Direct callback returns
`api.LANDirectDestination`. The SDK wraps its adoption function to translate
host errors and preserve optional file capabilities. The SDK keeps
`engine.ContentReader` for lease-backed reads.

Use the defining packages for the former SDK aliases.

- Import `github.com/uniclipboard/unic/sourceapp` for `sourceapp.Application`.
- Import `github.com/uniclipboard/unic/engine/api/directory` for
  `directory.Manifest`, `directory.Root` and `directory.Entry`. The package defines `directory.MIME`. The manifest
  retains its `Validate` method. The host receives `api.ReceivedDirectory`
  and may open its files only within the storage callback.
- Use `api.AuditReceivePath` and `api.AuditReceiveTransfer` for receive evidence.
  Trace details use `api.AuditTraceDetail`, `api.AuditStep` and `api.AuditStepMeta`.

Moving the manifest and receive evidence changes their Go package identities.

Field order, JSON tags, enum values, method sets and wire formats stay unchanged.

`api.Settings` defines the configuration fields. The distinct `engine.Settings`
type keeps its original reflection identity and `Validate` method. Validation
returns public errors. The runtime normalizes its own policy data and redacts
relay credentials before returning settings. Error objects, resource handles
with lifecycle methods, subscriptions and host adapters stay in `engine`.
Sharing a declaration does not transfer ownership of mutable data. Services
copy retained inputs and produce independent snapshots for each caller.

`DefaultBindingSyncPolicy` and `NormalizeDeviceInfo` remain in `engine`.
See [device ownership](device-contract.md#1-概念与所有权) for snapshot and input lifetimes.

`ListSyncBackends` returns a caller-owned snapshot sorted by instance ID.
A successful empty result is a non-nil slice. `BackendSubmissionResult`
remains in `engine` to expose only public errors. `engine.TransferInbox`
owns the host-facing completion and abort methods. After `Complete` returns,
the caller can reuse every `TransferRepresentation.Data` buffer.

### Multiple sync backends

Engine applies global sync settings, backend instance enablement and each backend's `Settings.BackendPolicies` for text, images, files and automatic file size. Backend results, targets and resource ownership are independent. Disabling global sync cancels backend content work, including explicit sends. History, processing and Actions remain available. See the [pipeline architecture](../architecture/pipeline.md#sync-settings-and-file-ownership) and [backend contract](sync-backend-contract.md) for the current policy and peer-session interfaces.

### External channels

[0009](../decisions/proposed/0009-external-channels.md) 的数据模型与接收路径已实现：`Channel` DTO（无地址/指纹/远端上下文）、`AddChannel / ListChannels / GetChannel / RenameChannel / SetChannelEnabled / SetChannelAutoApply / RemoveChannel`（均带 ExpectedRevision 做 CAS，变化发 `ObjectRef{Type:"channel"}` 与 `EventDevices`）和混排的 `ListPeers`（`Peer{Kind: device|channel}`）。发送目标类型 `group`，一次发送一条目标状态；提交时只把已启用渠道交给后端，后端登记未启用渠道返回 invalid_argument。接收经 `plugin.Receiver` 进入与设备相同的准入、received 流水线、历史与去重，来源为 `external`，`ReceivedContent` 带 `ChannelID`（`PeerID` 为空）与到达时的 `AutoApply`；引擎不写剪贴板，宿主据 `AutoApply` 决定。`RemoveChannel`：后端未声明 `remote_revocation` 时只删本地；声明时（须实现 `plugin.ChannelLeaver`）先停用、请求退出，成功才删除，失败保留并标记 `remove_failed`。


`PairChannel` delegates provider pairing to the selected external-channel
backend. A confirmed provider group is passed to `AddChannel`. An empty code
explicitly resumes the group's existing provider pairing. The result omits
the code and private group context. Existing channels preserve their settings.

`ContentInput.FileImagePNG` optionally carries the clipboard-supplied image
alternative of a single selected file. Engine copies the bytes under its
content quota when an eligible backend declares image file projection. The alternative
does not appear as a content part or in history. See the
[external-channel contract](sync-backend-contract.md#6a-外部渠道-profile0009进程外-rpc-子集已实现).

`WantsClipboardFileImage` reports current demand for the optional alternative
from an eligible automatic clipboard observation.

`ReplaceExternalPlugins` replaces active external Go Action-only plugins or
external-channel object-store backends of one implementation. The replacement
keeps the same capability class. The Engine closes each old process before
starting a replacement in its private directory. It publishes the group only
after all replacements start and the host commits the installation. A failure
restarts the previous processes with their running configurations. The Engine
preserves channel authorization for unchanged effective configuration and
applies the existing revocation rule for changes in one transaction.

### Persistent history

Engine owns the persistent history and processing pipeline. Hosts use the SDK for history and processing. The [history contract](history-contract.md) defines stable history IDs, queries, leases, updates, deletion, retention, received-item mapping, application and event recovery. Startup cleanup preserves retained history. Local tags and expiry stay outside the wire protocol.

### Submission and Actions

Use `CommitContent` for leased content, `CommitAutomaticText` for authorized host capture outside the clipboard and `ObserveClipboard` for actual system clipboard observations.

- To resend a history item to selected devices, call `SendHistory` with a nonempty `DeviceIDs` list. An empty list returns `invalid_argument`. This path skips processors and reuses the existing record.
- For a device-only resend to every eligible paired device, enumerate their IDs and call `SendHistory`. If none qualify, skip the send.
- To submit history content as a new commit, call `RetainHistoryForSend`, pass the lease to `CommitContent` and release it afterward. This reruns processors and applies current persistence and sync policies. With both `DeviceIDs` and `BackendIDs` nil, all enabled backends are eligible, **including external channels with group targets**.

See [request identity and result retention](pipeline-contract.md) before retrying a submission. Check the commit result for saved history even when sync is disabled or no backend or target is available.

Processors can annotate content. The host calls `ListActions` and runs a selected Action with `RunAction`. Only a successful `commit_text` creates a new history entry with origin `action`. The host can apply that entry through `BeginApplyHistory`. Other effects return a validated host intent. See [Action results](clipboard-action-contract.md#3-runaction) and the [RPC core protocol](plugin-rpc-contract.md).

三类入口的状态转换、Stop/策略与 commit 的序列化屏障、Received 槽位与成功去重记录的发布、引用/配额交接及重启边界见[流水线契约 §7](pipeline-contract.md#7-状态转换与资源交接)。公开 submission Phase 不增加内部准备状态；接收完成、应用和历史删除不能混作一个终态。

### Backend assembly and identity initialization

按[装配契约](backend-migration-contract.md) 生成并持久化 Engine 设备身份与各实例独立传输身份；不导入旧 tc.*，不保留旧地址或配对记录。Engine 持有全局设备/信任与关联；插件持有传输凭据，不能取得设备私钥。移除公开 Network 并显式装配程序，零后端为本机模式，默认 tailcat 由桌面发行清单提供。

### Lua runtime

The [Lua runtime contract](lua-runtime-contract.md) defines the enhanced VM, allowlist, execution, compilation and allocation budgets, and failure handling. `internal/luavm` implements the runtime budget checks. The VM accounts for logical work and allocations. Runtime internals stay outside the public SDK.

### SDK extension types and errors

The [SDK extension contract](sdk-extension-contract.md) defines the history, submission and Action DTOs and optional values. For Go and Lua plugins, check [instance order and backend limits](sdk-extension-contract.md#4-插件装配与配置所有权). When initialization fails, compare [Engine error codes and plugin RPC errors](sdk-extension-contract.md#5-统一错误分类).

### Plugins and sync backends

The [sync backend contract](sync-backend-contract.md) governs the implemented peer-session state snapshot, approvals, session tokens, send authorization, receive admission and revocation barrier. Revocation must reach the backend before Engine reports success.

The [plugin contract](plugin-contract.md) covers Go and Lua registration, built-ins, external Go processes and GitHub installation. The host explicitly assembles default sync through `builtin.tailcat`. Engine owns plugin lifecycle, processing, commit and operation state. Engine also owns device approval, trust and sync policy. Running with zero backends still provides local history.

### Logs 与 Metrics 诊断扩展

`Options.Diagnostics` 接受 `func(context.Context, api.DiagnosticRecord)`。公开类型、枚举、统计边界和调用约束见[诊断接口](observability-signals-contract.md#2-engine-诊断接口)。结构化日志由 `Options.Logger` 接收。

诊断仅传递阶段、结果、后端大类、内容大类、稳定 Code 和耗时。Engine 在业务锁外调用，宿主必须非阻塞接纳。诊断失败和回调 panic 不改变业务结果。公开签名不依赖 OTel 或 internal 类型，不暴露内容、路径或身份。The diagnostic hook adds no tracing, sampling or propagation fields. Distributed and pipeline tracing uses the separate optional `Options.Tracer` hook (`StartSpan`, `InheritTrace`, `TraceParent`) with standard-library and public Engine types only; see [sampled distributed, pipeline and mobile traces](observability-signals-contract.md#13-sampled-distributed-pipeline-and-mobile-traces).

### 1.5 Product event observation

`Options.ProductEvents func(context.Context, ProductEvent)` is an optional finite-field product-action hook.
`ProductEvent` contains `Name`, `Product`, `Result`, `Code`, `ContentKind` and `ActionCategory`; it has no identity, business IDs, content or arbitrary properties.
Engine emits authoritative Action/send/trust/apply completions once at their existing idempotency boundaries.
The host owns enablement, analytics identity, SDK queues and delivery.
The callback runs outside the Engine state mutex (`e.mu`); lifecycle/commit guards may remain held. It must return immediately, must not call Engine methods or wait for lifecycle work, and must not retain the caller context. Panic does not change business results.
`ApplyHistoryRequest.UserRestore` distinguishes explicit history restoration from Action application; the host sets it from the operation purpose, independently of sync settings.
Names, finite values and exact emission semantics are defined in [the observability contract](observability-signals-contract.md#10-posthog-product-events).

## 2. 接口总览

Selected public Go signatures follow. The feature contracts specify their DTOs. Context arguments must be non-nil. The SDK owns the `Subscription` and `ContentReader` handles.

### Lifecycle, settings and network changes

```go
func New(ctx context.Context, opts Options) (*Engine, error)

func (e *Engine) Start(ctx context.Context) error
func (e *Engine) Stop(ctx context.Context) error
func (e *Engine) Close(ctx context.Context) error
func (e *Engine) SetRuntimeState(ctx context.Context, state api.RuntimeState) error
func (e *Engine) NotifyNetworkChanged(ctx context.Context) error
func (e *Engine) RefreshConnections(ctx context.Context, deviceID string) ([]api.Device, error)
func (e *Engine) RefreshRelay(ctx context.Context) error
func (e *Engine) GetState(ctx context.Context) (State, error)
func (e *Engine) GetCapabilities(ctx context.Context) (api.Capabilities, error)
func (e *Engine) UpdateHostCapabilities(ctx context.Context, caps api.HostCapabilities) error
func (e *Engine) UpdateSettings(ctx context.Context, req UpdateSettingsRequest) (SettingsState, error)
```

### Pairing, device lists and approval requests

See [device approval](#5-配对与设备) for the binding and fingerprint checks required before calling these methods.

```go
func (e *Engine) CreatePairingCode(ctx context.Context) (api.PairingCode, error)
func (e *Engine) GetPairingCode(ctx context.Context) (api.PairingCode, bool, error)
func (e *Engine) CancelPairingCode(ctx context.Context) error
func (e *Engine) ExportPairingTicket(ctx context.Context) (api.SensitiveTicket, error)
func (e *Engine) JoinByCode(ctx context.Context, req api.JoinRequest) (api.OperationID, error)
func (e *Engine) JoinByTicket(ctx context.Context, req api.JoinTicketRequest) (api.OperationID, error)
func (e *Engine) ListDevices(ctx context.Context) ([]api.Device, error)
func (e *Engine) ListPeers(ctx context.Context) ([]api.Peer, error)
func (e *Engine) ApproveDevice(ctx context.Context, req api.ApproveDeviceRequest) (api.Device, error)
func (e *Engine) ReconnectDevice(ctx context.Context, id string, expectedRevision int64) (api.Device, error)
func (e *Engine) UnpairDevice(ctx context.Context, req api.UnpairDeviceRequest) error
func (e *Engine) CreatePairingCodeVia(ctx context.Context, backend api.PluginID) (api.PairingCode, error)
func (e *Engine) ExportPairingTicketVia(ctx context.Context, backend api.PluginID) (api.SensitiveTicket, error)
func (e *Engine) ListCandidates(ctx context.Context) ([]api.Candidate, error)
func (e *Engine) PairCandidate(ctx context.Context, req api.PairCandidateRequest) (api.OperationID, error)
func (e *Engine) IgnoreCandidate(ctx context.Context, deviceID string, ignored bool) error
func (e *Engine) Nearby(ctx context.Context, req api.NearbyRequest) (api.NearbyState, error)
func (e *Engine) DecideLAN(ctx context.Context, req api.LANDecision) error
```

### Content leases, sends and receipts

Use the [host callback types](#host-callback-types) when reading a directory. Track [delivery results](engine-clipboard-contract.md#62-提交与操作) separately from clipboard writes.

```go
func (e *Engine) ImportContent(ctx context.Context, in api.ContentInput) (api.ContentHandle, error)
func (e *Engine) RetainContent(ctx context.Context, id api.ContentID) (api.ContentHandle, error)
func (e *Engine) ReadContent(ctx context.Context, lease api.LeaseID, part api.PartID) (*ContentReader, error)
func (e *Engine) LocalFilePath(ctx context.Context, lease api.LeaseID, part api.PartID) (string, error)
func (e *Engine) FileReference(ctx context.Context, lease api.LeaseID, part api.PartID) (string, error)
func (e *Engine) ReleaseContent(ctx context.Context, lease api.LeaseID) error
func (e *Engine) CommitContent(ctx context.Context, req api.CommitRequest) (SubmissionResult, error)
func (e *Engine) CommitAutomaticText(ctx context.Context, req api.AutomaticTextRequest) (SubmissionResult, error)
func (e *Engine) GetSubmission(ctx context.Context, id api.RequestID) (SubmissionResult, error)
func (e *Engine) SendHistory(ctx context.Context, req api.SendHistoryRequest) (SubmissionResult, error)
func (e *Engine) GetOperation(ctx context.Context, id api.OperationID) (Operation, error)
func (e *Engine) ListOperations(ctx context.Context) ([]Operation, error)
func (e *Engine) DiscardReceive(ctx context.Context, id api.OperationID) error
func (e *Engine) ListReceived(ctx context.Context) ([]api.ReceivedContent, error)
func (e *Engine) DismissReceived(ctx context.Context, id api.ReceiptID) error
```

### History queries and Action requests

```go
func (e *Engine) ListHistory(ctx context.Context, req api.ListHistoryRequest) (api.HistoryPage, error)
func (e *Engine) SearchHistory(ctx context.Context, req api.HistorySearchRequest) (api.HistorySearchPage, error)
func (e *Engine) BeginApplyHistory(ctx context.Context, req api.ApplyHistoryRequest) (api.ApplyTicket, error)
func (e *Engine) ListActions(ctx context.Context) ([]api.ActionInfo, error)
func (e *Engine) RunAction(ctx context.Context, req api.RunActionRequest) (ActionResult, error)
```

### Clipboard observation, writes and subscriptions

```go
func (e *Engine) ObserveClipboard(ctx context.Context, o api.Observation) (api.ObservationResult, error)
func (e *Engine) BeginApply(ctx context.Context, req api.ApplyRequest) (api.ApplyTicket, error)
func (e *Engine) ReportApplyResult(ctx context.Context, r api.ApplyResult) error
func (e *Engine) SubscribeEvents(ctx context.Context) (*Subscription, error)

func (s *Subscription) Snapshot() State
func (s *Subscription) Next(ctx context.Context) (api.Event, error)
func (s *Subscription) Close() error
```

`ContentReader` implements `io.ReadCloser` and returns bytes for the selected part. See the [history API](history-contract.md#2-标识描述与-api) for the full history interface and DTOs.

## 3. 创建、配置与运行条件

### 3.1 创建参数

| [Options](../../engine/options.go) 字段 | 约束 |
|---|---|
| DataDir | 必填的本地私有目录，保存身份和 `unic.db`。持有 `unic.lock` 独占锁，冲突报 `in_use` |
| InboxDir | 默认 `DataDir/inbox`。只清理[自有临时目录](engine-clipboard-contract.md#receive-admission-and-temporary-startup-cleanup) |
| CacheDir | Engine manages this private directory, defaulting to `DataDir/inbox/file-cache`. Hosts choose receive paths through [file storage callbacks](engine-clipboard-contract.md#sync-settings-and-file-ownership). |
| Settings | 全零值使用 `DefaultSettings()`，否则提交完整有效配置。SDK 不读环境变量或 TOML |
| HostCapabilities | 初始平台能力与当前可用状态，默认所有剪贴板能力关闭 |
| `LocalDeviceInfo` | Optional host-reported category and operating system for the [peer device information exchange](device-contract.md#peer-device-information). Missing or unrecognized values become `unknown`. |
| Resources | Zero-valued `api.ResourcePolicy` fields use the [resource defaults](engine-clipboard-contract.md#7-资源租约与接收列表). |
| Logger | 可选 `*slog.Logger`，默认静默。日志必须脱敏，接收器不得阻塞核心 |

目录和端点 URL 是本地配置，不是内容 DTO。New 可创建目录、打开存储并初始化身份，但不访问网络；失败释放已获得的锁和资源。身份读取失败不得悄悄生成新身份。
首次创建时从主机名选取[默认设备名](../../engine/internal/devices/identity.go)，不可用时用设备 ID 前缀生成。`device.default_name` 保存后不随主机名更新。

### 3.2 Settings

`Settings` includes the device name, rendezvous URL, transfer limits, global `Sync`, `BackendPolicies`, history cleanup and file-cache settings. Global `Sync` controls enablement, automatic and restore sends, file and directory policy, and introductions. Backend policies contain the per-backend text, image and file switches and automatic file threshold. An empty device name uses the saved default name chosen at creation.

`UpdateSettingsRequest{ExpectedRevision, Value}` 替换完整配置，修订不匹配报 `conflict`；验证失败无字段生效。返回 `SettingsState{Revision, Value}`。名称仅影响之后的握手；端点仅影响之后的新配对码请求；大小限制在新传输开始时取快照。在途传输不追溯。同步开关过滤规则沿用 0002。

`DataDir`、`InboxDir`、`CacheDir` 和 `Resources` 只在 `New` 设置。`Options.History` 见[历史契约](history-contract.md)。桌面修改 `storage.inbox` 需重启。文件加载错误由宿主处理，不向 SDK 状态转发底层错误。

`RuntimeState` defaults to `active`. Switching to `suspended` blocks new network operations and closes listeners and sessions. Returning to `active` restarts listening and reconnection. A fresh automatic clipboard change with no available route can wait for a previously connected independent LAN peer to authenticate under its original grant. The [foreground deadline](sync-backend-contract.md#ordinary-clipboard-on-lan) is shared across copies and ends 1.5 seconds after activation at the latest. No suspended send resumes. `Sync.Enabled=false` closes the independent LAN listener and its sessions. Cross-network sessions can stay open. Local commits can still succeed with `SyncDisposition=disabled`. On retained sessions the Engine discards new incoming content after reading it and rechecks sync before application. Pausing sync cannot undo a completed transfer.

`NotifyNetworkChanged` requests network re-evaluation. It resets reconnect backoff for offline devices and schedules a bounded application-layer liveness probe for connected sessions. A failed probe can close a half-open session. The existing identity remains in use. A subsequent authenticated session can independently start the negotiated catch-up exchange.

`RefreshConnections(ctx, deviceID)` 由用户显式触发，对目标设备（`deviceID` 为空表示全部已信任设备）执行有界连接检测：对已连会话测量应用层往返延迟与传输路径分类（`direct` / `derp` / `peer_relay` / `unknown`，不含原始端点或地址），对离线设备立即重置退避重拨，更新 `DeviceBinding` 的 `Connection` / `ConnectionPath` / `LatencyMs` / `LastCheckedMs` 并发布 `EventDevices`。该操作按需执行，不引入后台周期性主动探测。

`RefreshRelay(ctx)` requests a mailbox query on the active Relay receiver. The query can claim all eligible, complete, unexpired transfers, including older transfers skipped by automatic catch-up. It wakes the event-stream reconnect loop if it is in backoff and keeps any established stream open. The call returns without waiting for network I/O or receive completion. A receiver that is disabled, suspended, or otherwise inactive queues no network work. Standard Engine errors apply to a canceled context or a closing or closed Engine. The normal receive pipeline publishes events for subsequent content commits. See the [Relay receive contract](hybrid-relay-contract.md#45-relay-receive-buffer-and-consumption).

### 3.3 能力模型

`HostCapabilities` 包含 `ReadFormats`、`WriteFormats`（MIME 集合）、`ReadFiles`、`WriteFiles`，以及观察与应用状态 `available | permission_required | unavailable | unsupported`。能力描述宿主当前能做什么，不代表远端支持什么。

`Capabilities` returns the host declarations, the core formats, their effective intersection, and reasons why configuration or suspension makes a capability unavailable. The core supports `text/plain`, `text/html`, `image/png`, `image/tiff`, `image/jpeg`, `image/webp`, `image/gif`, `image/heic`, `image/heif`, and regular files. Unknown formats return `unsupported`. Capability changes preserve trust and received content. They do not trigger system clipboard reads or writes.

The [original clipboard image contract](original-image-contract.md) defines the WebP/GIF/HEIC/HEIF format set and per-route read/write capability rules. These formats are in `CoreFormats`; the native macOS Board declares both read and write support after its named-pasteboard byte-equality check. Windows and Linux declare read support after their isolated native clipboard checks; their write declarations remain PNG-only. The desktop and mobile hosts can independently declare local PNG derivation under section 8. Mobile uses native PNG for images when the host can apply.

Host format and file declarations describe system clipboard integration. They do not restrict `ImportContent`,
explicit commit, received-content admission, history reads or export. `CoreFormats` describes supported representations;
the core also supports regular files. A headless host declares no clipboard formats or file abilities and sets
Observe/Apply to `unavailable`. Import and explicit commit do not require an observation epoch.

## 4. 生命周期

```text
created ─Start─> starting ─成功─> running ─Stop─> stopping ─完成─> stopped
   │                └─失败─> stopping ─回收完成─> stopped              │
   └─Stop─> stopped                                                 │
created / stopped ─Close─> closed <────停止并释放完成───────────────────┘
```

- Start 仅允许 created；成功表示本地服务已启动，远端连接仍可能全部离线。重复调用报 `invalid_state`。在 starting 时 Stop 可取消启动。
- Start 期间使用调用 context 完成启动；成功后实例不依赖这个 context。启动失败必须收敛到 stopped；context 到期时若尚未回收则仍处于 stopping。
- Stop 一旦提交就持续回收，取消调用只停止等待；超时后保持 stopping，后续 Stop 可继续等待。Stop 不关闭数据库、不释放有效内容租约，允许查询和释放。
- Close 同样可取消等待；提交后拒绝新工作，最终关闭存储并释放锁。完成前不得返回成功，不得关闭仍被工作任务使用的资源。完成后仅 Stop/Close 幂等成功，其余方法报 `closed`。
- 停止后不能再次 Start；重新运行创建新实例。挂起/恢复使用 SetRuntimeState，生命周期仍为 running。
- created 允许状态/配置/能力/订阅、设备列表、内容导入读取释放。网络、观察、提交和应用要求 running；stopped 仅允许查询、内容读取释放、订阅和关闭。stopping 只允许查询、释放、Stop/Close。
- suspended 时允许查询、配置、内容导入读取释放及离线信任管理；网络配对、内容提交返回 `suspended`。停止或挂起使未完成发送失败，不保留待恢复的发送队列。
- SDK 必须跟踪全部后台任务。Stop 完成后无网络/发送任务；Close 完成后无 SDK 工作任务，不再调用日志接收器。

## 5. 配对与设备

| DTO | 必需字段/语义 |
|---|---|
| `Device` | Stable device identity, fingerprint, trust, revision and current bindings. |
| `DeviceBinding` | One device path through a backend instance. Carries authorization, sync state, connection and revision. |
| `PairingCode` | Sensitive `Code` (`NNN-NNN`) and `ExpiresAtMs`. Returned only by explicit calls. |
| `JoinRequest` / `JoinTicketRequest` | Caller request ID, optional backend selection and a code or ticket. Pairing material stays out of the operation projection. |
| `ApproveDeviceRequest` | Device ID, device revision, expected fingerprint, complete pending binding ID/revision set and optional [pairing scope](device-contract.md#unified-device-pairing). |

- CreatePairingCode 成功才替换旧码；失败保留旧码。配对码修改串行化；Cancel 返回时本地已失效，远端 consume 是尽力操作，不影响本地安全。有效期、token、指纹和限速分类见[身份与信任](../architecture/identity-and-trust.md)。
- GetState 仅显示 `PairingCodeState{Active, ExpiresAtMs}`，不包含码本身。GetPairingCode 过期时返回 exists=false。
- `JoinByCode` and `JoinByTicket` return a pairing operation ID. A successful result can still require approval. Query the device and its bindings for the current trust and connection state.
- The code and ticket identify a pairing attempt. Each side must approve the peer. `ApproveDevice` atomically checks the fingerprint, device revision and pending path revisions before persisting trust and authorizing the reviewed paths.
- `ReconnectDevice` requires a trusted device and its current positive revision. It advances the device revision once and retires its direct sessions. Enabled paths reconnect under the existing grants and policy. A stale revision or untrusted device returns `conflict`. The returned device confirms the reset request, not connectivity. Transfers can be interrupted. Renaming or clearing an alias also refreshes sessions because it advances the same revision.
- `UnpairDevice` records a revoked device and removes its bindings. The revocation barrier invalidates affected sessions before success. A later pairing attempt requires new approval. Previously received local history remains available.
- `CreatePairingCodeVia` / `ExportPairingTicketVia` issue a code/ticket for a selected peer-sessions instance. Ticket `be` identifies the implementation. The receiver selects a compatible local instance through `JoinRequest.BackendID` or `JoinTicketRequest.BackendID`. Methods without `Via` select the default Tailcat instance.
- 设备介绍（[身份与信任](../architecture/identity-and-trust.md)）：`ListCandidates` 返回已配对设备推荐的候选（`Candidate{DeviceID, BackendID, Name, Introducers, LastSeenMs, Ignored, Requested, RequestedUntilMs}`，名称未经验证，不含地址与指纹）。`PairCandidate` 返回 pairing 类 OperationID，立即尝试一次并在 24 小时内退避重试，仍须对方批准、双方核对指纹；`IgnoreCandidate` 隐藏/恢复。候选变化发 `ObjectRef{Type:"candidate"}` 与 `EventDevices`。设置 `sync.introductions`（默认开）关闭时不接受介绍也不发送介绍。介绍只是建议，不授信。
- 身份不一致、协议版本不兼容均失败，不覆盖原有 Peer 身份；失败可能已产生对方待审批项，不能声称跨设备事务回滚。

Paired device queries include the optional `Device.Info` field (`device_info` in JSON). Its [DeviceInfo](device-contract.md#peer-device-information) value contains `kind` and `os`. Mobile `ListDevices` preserves the same shape. The field may be absent immediately after approval, or indefinitely with an older peer or unsupported backend. Read the device again on `EventDevices` to obtain an accepted update.

Trusted `Device` results also include `SyncCompatibility` (`sync_compatibility` in JSON). It contains `local_version`, optional `peer_version`, optional `peer_version_observed_ms` in Unix milliseconds, optional `peer_version_cached`, and `status`. A valid report that omitted the version yields `update_peer` and includes the acceptance time. Omit `peer_version` when the report omitted it or when no valid report has arrived. Omit the timestamp when no valid report has arrived and the cache flag when false. Pending devices and external channels omit the result. `ListDevices`, `GetDevice`, and the mobile `ListDevices` binding preserve the same comparison. Refresh on `EventDevices`. See the [device compatibility rules](device-contract.md#peer-sync-compatibility).

## 9. 状态与事件

For Go subscribers, use the [subscription methods](#clipboard-observation-writes-and-subscriptions) and check [overflow, cancellation and timeout errors](#10-错误契约). The [HTTP event stream](local-service-contract.md#local-event-delivery) has a separate recovery policy.

[State](../../engine/types.go) 在同一提交点捕获 `InstanceID`、`Revision`、`Lifecycle`、`Runtime`、`Self`、`Settings`、`Capabilities`、`Devices`、`PairingCode`、`Operations`、`Received`、`HistoryRevision` 和可选的 `ActiveApply`。
通过 `Devices` 的信任状态与关联读取待批准项。`PairingCode` 只给出激活状态和到期时间。历史列表按 `HistoryRevision` 重新查询，内容租约须显式获取。

- 每个对外可观察变更递增 Revision，并生成一个 Event；一次原子变更可包含多个对象引用。`Event{InstanceID, Revision, AtMs, Kind, Objects}`，Objects 为类型与 ID，消费者查询详情。
- [EventKind](../../engine/api/runtime.go) 包括 `lifecycle`、`runtime`、`settings`、`capabilities`、`pairing_code`、`operations`、`submissions`、`received`、`apply`、`history`、`devices`、`audit`、`resource_warning`。事件只提示刷新，任务状态以查询为准。
- `GetState` 与 `SubscribeEvents` 的初始快照读取可由调用方取消。引擎关闭时也会取消等待和底层设备、历史修订查询。
- SubscribeEvents 在同一提交点注册并复制初始 State；Snapshot 返回该快照，Next 只返回 revision 大于该快照的变化，避免查询与订阅间隙。传入 context 仅控制创建订阅；后续由订阅 Close 管理生命周期。
- 队列溢出后原子丢弃该订阅积压，标记失步；Next 必须返回一次 `resync_required` 并终止订阅。消费者新建订阅，读取新 Snapshot；不提供旧事件重放。通知不能阻塞核心。
- 每个 Subscription 只允许一个并发 Next，违反报 in_use；Close 幂等并唤醒 Next，后续返回 io.EOF。Engine Close 也结束所有订阅。Stop 后仍可订阅/查询直至 Close。
- 配对码到期、列表到期等变更必须主动更新状态，不能只靠 GUI 自行推断。相同实例内完整连续订阅的 Revision 可用于检测遗漏，跨实例禁止比较。

## 10. 错误契约

`Error{Code, Message, Retryable, RetryAfterMs}` 可用 errors.As 识别；Message 已脱敏、可展示但不能用于程序分支。取消与超时同时支持 errors.Is(context.Canceled/DeadlineExceeded)。Retryable 仅表示将来条件可能改善，不授权自动重复非幂等操作。

| code | 场景 |
|---|---|
| invalid_argument | DTO、格式、大小声明、UTF-8 等无效 |
| invalid_state / closed | 生命周期不允许 / 实例关闭 |
| in_use / conflict | 目录或应用/读取者被占用 / 版本、幂等参数或代次不匹配 |
| not_found / resource_expired | 对象未知或已驱逐 / 旧实例资源或租约已失效 |
| unsupported / permission_denied | 平台或核心不支持 / 当前系统拒绝权限 |
| sync_disabled / suspended / no_targets | 当前策略禁用 / 宿主挂起 / 无在线发送目标 |
| limit_exceeded / resource_exhausted | 协议或用户大小限制 / 磁盘及有界队列配额不足 |
| unavailable | 外部服务、网络或存储暂不可用 |
| timeout | 操作超时，可用 `errors.Is(err, context.DeadlineExceeded)` 判断调用上下文超时 |
| cancelled | 操作取消，可用 `errors.Is(err, context.Canceled)` 判断调用上下文取消 |
| identity_mismatch / protocol_mismatch | 设备身份或 wire 版本不符 |
| incomplete / invalid / expired / rate_limited | 配对码分类（桌面 HTTP 可映射为旧带连字符形式） |
| resync_required | 订阅溢出，必须重新订阅 |
| source_changed | 引用的文件已被修改或不存在 |
| internal | 无法安全细分的内部错误 |

本地已知失效与过期资源可返回 resource_expired；无法区分“从未存在”和“已清理”时允许 not_found。错误中的对象标识仅可使用公开 ID，不包含秘密或文件路径。必要内部诊断另用不含用户内容的关联 ID。

## 11. 桌面宿主

`unicd` owns Engine, reloads configuration, polls the native clipboard and
serializes writes. After each write it reads back the clipboard and updates
the baseline. A clipboard write-and-send calls `CommitContent` once.
Sending a history item to selected devices calls `SendHistory`. Use file paths
only during the [lease](engine-clipboard-contract.md#7-资源租约与接收列表).
Events carry status hints without clipboard content.

The [local service](local-service-contract.md#scope) issues pairing tickets only on explicit request.

| Request | Device address | Issues a ticket | Response |
|---|---|---|---|
| `GET /v1/status` | No | No | Device status without addresses or tickets |
| `POST /v1/pairing-ticket` | No separate field | Yes | `ticket` with `Cache-Control: no-store` |

[Approval requests](local-service-contract.md#device-approval) must use the fingerprint, device revision and complete binding snapshot reviewed by the user.

## 12. 契约验收清单

每项需要测试结果支撑；文档完成不代表实现已通过。历史扩展另须通过[历史契约测试清单](history-contract.md#8-必须补充的契约测试待实现)。

- 生命周期：重复 Start、启动失败回收、Start/Stop 竞争、Stop 超时后继续等待、Close 唤醒订阅并释放目录锁。
- 并发与数据隔离：DTO 修改不影响核心、流取消清理、Settings CAS 冲突、同目录重复实例失败。
- 信任：码仅发现、双方指纹一致、过期审批冲突、介绍不授信、Unpair 后旧会话失效、重启保留身份与拒绝记录。
- 发送：RequestID 幂等与冲突、离线不排队、每设备替换待发、部分成功、网络挂起失败、sent 不冒充远端应用。
- 资源：读取和传输期间释放租约、重复释放、配额预留回滚、列表过期/驱逐、应用锁定条目、重启只清理自有资源。
- 引用的文件：导入后被修改、截断、删除，发送与读取以 source_changed 失败；引用不占存储配额；Open 的权限错误被分类。
- 剪贴板：启动/恢复基线、远端格式补全、防重复显式发送、写入失败、新本地复制穿插、过期 token、系统来源不明时不吞变化。
- 事件：订阅初始快照无窗口、序号连续、队列满必报 resync_required、慢消费者不阻塞、关闭结束等待。
- 配置与隐私：沿用 0002 的热加载及过滤语义，超限读完丢弃，事件/错误/日志不泄露地址、票据和正文。
- 完成桌面构建、`go test -race ./...` 和双节点文本/HTML/PNG/文件回归；移动端编译与真机不属于本阶段验收。

## 13. 版本与后续修订

The SDK, local service API and peer wire have separate version boundaries. The [mobile binding](../architecture/overview.md#mobile-clients-and-in-process-engine) adapts the same SDK semantics through a platform-specific interface. Update the corresponding contract and verification when a public boundary changes.

## 本机旧历史迁移

[0011](../decisions/proposed/0011-v1-history-migration.md) 的独立 CLI 使用 `Options.MigrationMode` 获取目标目录锁并离线导入。`ImportHistory`、`LookupHistoryImport`、`ImportHistoryTags` 与 `ListHistoryTags` 的契约见[本机历史契约](history-contract.md)。该模式禁止 Start，不启动网络或插件，不应用剪贴板。

## Unified automatic cleanup

`Settings.History` exposes live `HistoryCleanupSettings{AutoCleanup, RetentionDays, MaxItems, ExcludedTags}`.
`Settings.Storage.MaxBytes` controls the combined managed storage budget. Zero selects the 4 GiB default. Explicit values range from 1 GiB to 8 GiB. The resource policy still bounds managed storage.
History payloads, live owned content, managed files and their pending reservations share the budget. Host-owned file references charge no payload bytes, including private mobile LAN files. The mobile storage overview separately estimates disk usage. SDK options can still impose a stricter history limit or resource policy. A persisted v1 import capacity floor can increase the effective budget. SQLite file and journal overhead are outside payload accounting.
Settings snapshots deep-copy the excluded-tag slice. UpdateSettings validates the whole policy and applies it with revision checking.
Age and count deletion and capacity reclamation share history deletion and tag exclusion rules.
See the [history contract](history-contract.md) and [desktop runtime](../architecture/desktop-runtime.md).

## Local headless host

The [local service contract](local-service-contract.md) defines explicit submissions, transient Received reads,
independent Action application and exclusive desktop adapter generations.
A missing clipboard adapter does not restrict Engine import, commit, receive, history reads or export.
Service restart invalidates local sessions and content leases.

## Product result classification (0020)

`ProductEvent.SourceKind` is a finite category: `local`, `remote`, `external`,
`action`, `migration`, or `unknown`. Explicit history application freezes this
category from the selected stored origin in its application ticket. It emits one
`history_applied` event only after an accepted successful application result.
Successful remote-device receipt application emits `remote_content_applied` instead.
History application never emits that receipt event. Duplicate reports emit neither
again. These callbacks preserve the existing outside-state-lock and panic-isolation
rules. The service owns daily admission, persistence and operational volume.
See the [observability contract](observability-signals-contract.md#11-tailcat-sync-diagnostics-0020).

## Explicit history search

Engine owns `SearchHistory`, `ListHistorySearchCandidates` and `CountHistorySearches`.
They use typed queries and a derived projection in the same history database.
SearchHistory is an explicit bounded content read; ordinary metadata lists and events remain content-free.
Matching, source selectors, tag all/any mode, cursor rules, read isolation, limits and incomplete-index behavior are defined in the [history search contract](history-search-contract.md).
The public entry points are in `engine/history.go`, query DTOs are in `engine/api/history.go`, and query execution is in `engine/internal/history/query.go`.

## Directory extension

Directory selection references, preparation, manifests, file-policy grouping, bounds, and acceptance follow the [directory content contract](directory-contract.md). The 0024 execution receipt distinguishes specified behavior from verified implementation.

## Source application metadata

Clipboard content and history preserve optional source application identity and cached PNG icons.
See the [source application contract](source-application-contract.md) for capture attribution, resource bounds, and transport semantics.

## Go Action input streams

Go Actions may accept text, image and file history items and return a new text
item. The Engine retains source content while the invocation is active and
revokes readers when it ends. `ActionSpec.TimeoutMS` selects a deadline up to
300000ms; zero preserves 10 seconds. `RunActionRequest.CancelOnContext` opts into
cancelling admitted Action work when its caller context ends. The default keeps
admitted work running. See the [Action contract](clipboard-action-contract.md#go-action-source-content)
for indexed source access, idempotency and external-effect boundaries.

## Configured sync backend instances

Pass `[]api.PluginInstance` to `engine.Options.Plugins` and
`ReplaceExternalPlugins`. Pass a single `api.PluginInstance` to
`StartExternalPlugin`. Set exactly one of `Plugin` and `Process`.
For an external executable use `api.PluginProcess` and
`api.PluginProcessOptions`. The runtime applies timeout and restart
defaults to its own copy. The RPC handshake and executable checks are unchanged.

`api.PluginInstance.ID` is the local runtime instance ID. Empty uses the implementation ID as the singleton convenience. A distinct ID is supported for external Go `sync_backend` instances. `api.PluginProcess.Spec.ID` remains the implementation identity verified by the process handshake. Lua and ordinary processor/observer instances cannot acquire this capability or use runtime aliases.

Engine keys standard policies, private directories, locks, authority, operations, receive provenance and restart selection by runtime instance ID. Program identity is sticky for the lifetime of that instance. Reassigning an existing instance to another implementation returns `conflict`; create another instance instead. Engine atomically records private configuration identity before starting a backend. A changed Go backend configuration revokes that instance's old device bindings and external channels on the next service start. Device trust and other instances remain intact. This conservative rule also applies to non-secret settings because the portable Schema does not classify transport/account context. No private configuration value or digest is projected publicly.

`ListSyncBackends(ctx)` returns assembled instance IDs, implementation IDs, transport kinds, device-pairing support, external-channel classification and local runtime state (`running`, `restarting`, `unavailable`, `suspended`, `stopped`). Runtime state does not imply remote connectivity. Disabled instances are not assembled. No transport address, credential, process token or absolute path appears in this projection.

`JoinRequest.BackendID` and `JoinTicketRequest.BackendID` select a local compatible instance and participate in request idempotency. The selected implementation must match the ticket descriptor. Omission uses only an exact singleton ID match; no alias guessing or Tailcat fallback occurs. The issuer checks its own issuing instance when redeeming PairProof. RPC frames, identity proofs, peer metadata and ticket envelopes use protocol version 1. No previous ticket-shape compatibility is provided.


### Live external plugin start


`StartExternalPlugin` admits an inactive external Go Action-only instance or
external-channel object-store backend while the Engine is running. The Engine
verifies and starts the candidate child process, calls the host's persistence
callback, then publishes its Action or backend registration. The callback
may read or update settings and must return without waiting for service
shutdown or another plugin startup. Callbacks from a candidate backend have no
channel access before publication. A failed request publishes no runtime.
Existing plugin instances and the host lifecycle remain in place.

## Dynamic relay admission credentials (`Options.RelayAuth`)

`Options.RelayAuth` supplies an optional `RelayAuthProvider` (`AccessKey(origin string) (key string, allow bool)`, `OnUnauthorized(ctx context.Context, origin, rejectedKey string) bool`) so the host runtime can supply live credentials (Cloud-managed device credentials or current manual/env keys) and admission decisions to Engine without writing Cloud secrets into `config.toml` or `engine.Settings`. Engine attaches the provider to the active control-plane and SSE `relayclient.Client` bound to that exact canonical origin while leaving the client's snapshot `AccessKey` empty (never passing `X-Unic-Relay-Key` to presigned object-storage URLs). `AccessKey` must be non-blocking and makes one atomic admission/credential decision per request and SSE dial: returning `(key, true)` with `key != ""` presents that host-resolved credential (Cloud-managed or live manual/env fallback, **only** at an explicitly configured origin or the fixed default official origin when falling back to static keys), returning `("", true)` permits an unauthenticated send without `X-Unic-Relay-Key` on a key-free self-hosted origin without falling back to a client-creation static snapshot, and returning `("", false)` blocks control-plane and SSE sends whenever global sync or relay is disabled, the target no longer matches the current configured origin, or a protected/stale Cloud-advertised origin has no usable bound credential (including when a running credential expires during a Cloud outage even if static fallback exists for the default origin). Callers without `Options.RelayAuth` retain direct `AccessKey` snapshot behavior. Pre-expiry in-flight requests retain their previously granted authorization unless they hit HTTP `401`, in which case `OnUnauthorized` runs and any retry permitted by a `true` return must re-check `AccessKey` cleanly (without falling back to static or unauthenticated sends if `allow == false`). `Engine.NotifyRelayAuthChanged()` wakes a backed-off relay catch-up/SSE loop immediately after the host acquires or rotates credentials outside `config.toml`.

A host can implement `OfficialRelayAuthProvider` on the same object to supply the expiring official directory. `RelayDirectory(ctx, false)` uses a cached snapshot. `RelayDirectory(ctx, true)` can refresh Cloud discovery before a new Relay delivery. `EnsureRelayOrigin` prepares an origin-bound credential. `EnsureDrainingRelayOrigin` can renew a known former mailbox's access for in-flight work. Engine still checks `AccessKey` at the send site. An explicit Relay URL keeps the single-origin behavior. The [official Relay fleet contract](hybrid-relay-contract.md#official-relay-fleet) defines the wire and retention rules.


## Scoped LAN decisions

Hosts that can show an automatic LAN-only review opt in via `HostCapabilities.AutoLANReview` (`auto_lan_review_v1`), initially or with `UpdateHostCapabilities`. Default false. Hosts own platform permission and foreground lifecycle. A proven [automatic request](device-contract.md#automatic-requests-for-existing-peers) does not require a Nearby window. Read `Device.LANRequestAutomatic` alongside the live request ID and revisions. Withdrawing capability stops active invitations. It preserves existing LAN sessions and unexpired durable decisions for a later opt-in. Cancel while the request is live. After local finalization the ID is stale and cancellation conflicts. Remove the LAN binding to revoke a local grant. Refresh device state after any decision.

`api.LANInstance` identifies the built-in `engine:lan` binding. It is not a plugin ID.

`Engine.DecideLAN(ctx, api.LANDecision) error` accepts allow, reject and cancel on the live request. [One-sided recovery](device-contract.md#one-sided-lan-restore) starts automatically. A trusted device with LANRequestRestore, LANRequestAutomatic and a nonempty LANRequestID but zero LANRequestExpiresMS has a durable waiting card. Only reject is valid for that ID. A fresh live request replaces it. Rearm using action `rearm`, local Device.LANRearmID as RequestID and only Approval.ID and ExpectedRevision. This permits a future review without approving it. Do not auto-open the approval sheet for restoration.

`Device.LANRequestRestore` marks the restore subset of `LANRequestAutomatic`. Use the LAN binding ID and revision even when that binding is already authorized. The optional `LANRearmID` is a local single-use comparison token, never a grant. See the [device contract](device-contract.md#scoped-lan-approval) for selection, conflict and cancellation rules. A successful call records local input. Only a fresh proof and matching readiness unlock the independent transfer session. The explicit-hint service fixture is built with `unic_e2e`. For manual review, use an explicit foreground selection or a proven inbound contact in an open window.

### Nearby pairing

`Engine.Nearby(ctx, api.NearbyRequest) (api.NearbyState, error)` controls one window per Engine. It requires an active network run, global sync and an eligible LAN listener. Outbound selection also requires outbound LAN policy. The host owns platform permission and closes the window on dismissal. No call uses the six-digit pairing service.

| Action | Input | Effect |
|---|---|---|
| `open` | No window or handle | Replace the previous review, start a two-minute window and return its opaque ID and absolute Unix millisecond expiry. The label can be empty during startup. |
| `status` | `Window` | Read the current state and eligible rows. A row carries a temporary instance, a display label and an opaque selection handle. |
| `select` | `api.NearbyRequest{Action: "select", Window: state.Window, Handle: row.Handle}` | Recheck ambiguity and freshness and start one asynchronous proof. A retired window or selection fails with conflict. |
| `close` | `Window` | Stop first-contact discovery and incomplete approval. An established connection keeps its network lifetime. |

A stale window cannot affect its replacement. Status values are `scanning`, `ready`, `duplicate`, `connecting`, `review`, `connected`, `denied`, `expired`, `failed` and `closed`. In `review`, use the proven peer ID to read the pending device and its LAN request. Wait for publication if necessary. Only `connected` confirms active bilateral readiness. During review, the local deadline or an authenticated [peer expiry notice](device-contract.md#scoped-lan-approval) ends the request with `expired`. A disconnect alone before the local deadline reports `failed`. The original local window deadline remains unchanged. A missing usable link or failed discovery startup can also produce `denied`. The endpoint never exports a socket address. Suspension, LAN interface replacement or disabling sync or LAN retires the network generation. A WAN-only notification preserves the current LAN link.

When the host permits network activity, enabled LAN grants allow paired-only reconnection outside a window. Keep the listener and low-frequency anonymous responder while grants remain. Browse for unresolved devices when outbound LAN is enabled. Try the current generation’s verified listener first. Recheck identity and grant on every connection. Never open a pairing window, start Tailcat or request permission for this operation. The host remains responsible for platform permission and runtime state.
