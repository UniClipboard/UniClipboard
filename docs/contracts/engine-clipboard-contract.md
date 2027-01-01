# Engine content, delivery and clipboard contract

> The [Engine contract](engine-contract.md#1-边界与通用约定) governs lifecycle, ownership, cancellation and error handling.
> The host owns the system clipboard and permissions. Keep addresses, credentials and content out of logs, events and errors.
> Local commit, dispatch, remote receipt and an OS clipboard write are separate outcomes.

| Task | Rules |
|---|---|
| `ContentInput`, `CommitContent`, `SendHistory` | [Inputs](#61-输入与描述) · [Explicit submission of leased content and `ReceiptStage`](#62-提交与操作) · [Reconnect catch-up](#clipboard-catch-up-on-reconnect) · [Selection](#63-device-selection-and-temporary-transfer) |
| `LeaseID`, `ListReceived`, restart | [Leases](#7-资源租约与接收列表) · [Receive admission](#receive-admission-and-temporary-startup-cleanup) |
| `ObserveClipboard`, `BeginApply`, `ReportApplyResult` | [Observation](#81-本地观察) · [Application](#82-应用流程) · [Image conversion](#derived-png) · [Automatic application](#automatic-application) |
| File ownership, LAN Direct, outbound policy | [Sync settings](#sync-settings-and-file-ownership) · [LAN Direct](#lan-direct-transfers) · [Transport policy](#developer-outbound-transport-policy) |

## 6. 内容模型与发送

### 6.1 输入与描述

`ContentInput` contains `Representations[]` and `Files[]`. Each representation supplies a MIME type, a declared `Size`, and an `io.Reader`. Each file supplies a display `Name`, a MIME type that defaults to `application/octet-stream`, a declared `Size`, and exactly one of `Reader` or `Source`. Engine copies the stream from `Reader`. A `Source` implements `FileSource{Open(ctx) (io.ReadCloser, FileMeta, error)}`. Its `FileMeta{Size, Version}` uses an opaque version value supplied by the host. Engine returns `invalid_argument` when a file supplies both sources or neither source. The caller owns the reader and does not modify or read it concurrently during import. Engine does not retain the reader. The API does not accept paths.

引用文件导入时通过 `Open` 校验大小，不读取内容，不计入 `MaxStoredBytes`。开始传输和 `ReadContent` 时再次打开。大小或 `Version` 改变、文件消失或无权访问时返回 `source_changed`，不重试或补发。其他普通打开错误映射为 `unavailable`，不转发宿主错误文本。只要租约、操作或读取句柄仍引用该文件，宿主就必须保持文件可打开。

- Text and HTML require valid UTF-8. PNG and JPEG require valid image configuration headers. TIFF requires a valid header and first directory offset. WebP, GIF, HEIC, and HEIF require bounded streaming container-structure validation without pixel decoding. Engine streams the six non-PNG image formats into private files and preserves the original MIME and bytes. A content item can contain one representation per MIME type. Duplicate formats and empty content return `invalid_argument`. Different representations are alternatives for the same content.
- 目录通过 `api.DirectorySource` 导入延迟引用。导入时不遍历目录，发送前按[目录契约](directory-contract.md#selection-and-preparation)准备快照。普通文件名只用于展示和安全落盘，去除目录分隔符、`.`、`..` 等路径语义。同名文件使用不同的 `PartID`。
- A regular file may contain zero bytes. A nonempty set of zero-byte files is content and must follow the same receive, history and export path as other files. Empty representations and a snapshot without parts remain invalid.
- Import reads exactly the declared size and requires end of stream. Short reads, extra bytes and read errors fail. The caps are 128 MiB per JPEG, TIFF, WebP, GIF, HEIC, or HEIF representation, 64 MiB per other representation, 4 GiB of owned payload and 4096 parts. A file with a persistent source reference can exceed the owned-byte limit because local history stores only the reference. Transfer admission applies its own file and protocol limits.
- The Images policy applies to PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF. Clipboard writes require the host to declare support for the representation's MIME type. JPEG and TIFF use `original_images` paired transport. WebP, GIF, HEIC, and HEIF require `original_images_v2`. Legacy plugin backends and plugin-facing format and part lists omit these original representations. The built-in image export action can read them through the same content lease.
- The [original clipboard image contract](original-image-contract.md) specifies container validation, file/image distinction, and native capture and write-back boundaries. Container validation checks structure and declared MIME without decoding pixels.
- Import 返回 `ContentHandle{Content: ContentDescriptor, LeaseID}`。Descriptor 包含 ID、各 part 的 PartID、Kind（representation/file）、MIME、Name、Size、是否引用（Referenced）和总大小；不含字节、路径和 hash。
- 文件与表示可同时导入/传输；自动应用沿用桌面“文件优先”规则。宿主不支持的表示可跳过；无任何可应用表示时报告 unsupported，不假装成功。

### 6.2 提交与操作

宿主显式提交已持有租约的剪贴板内容后，按目标检查发送回执。接收方写入本机剪贴板还需单独[申请和完成应用票据](#82-应用流程)。

Use `CommitContent` as the sole SDK entry for explicit submission of leased content. Engine sets the origin to `explicit`. Use `ObserveClipboard` for clipboard changes.

- A submission with no eligible targets returns `no_targets` without a send
  operation. A retained automatic text item can remain eligible for a later
  [reconnect catch-up request](#clipboard-catch-up-on-reconnect).
- Engine holds its own content reference on admission. The caller can release its lease after the call. A new explicit request can send identical content again. A local commit can succeed without creating an operation. Only `queued` supplies an `OperationID`. Inspect `BackendResults` for individual decisions and `SyncError` for an aggregate dispatch failure.
- `Operation` 含 ID、RequestID、Kind、可选 HistoryID（关联持久历史条目）、CreatedAtMs、UpdatedAtMs、Phase、Targets、Outcome、Error。发送 Targets 中每项有 BackendID、TargetKind、TargetID、PeerID、State、可选 ReceiptStage（`local_written`/`remote_received`/`remote_discarded`）、可选内存态 Progress（`BytesSent`/`TotalBytes`/`PartIndex`/`PartCount`，不写 SQLite 且不含文件名/路径）与结构化错误；State 为 `queued`/`sending`/`sent`/`discarded`/`failed`/`superseded`。运行中总 Phase 为 queued/sending，全部目标终止后为 completed；Outcome 为 success/partial/failed/superseded，只有全部 sent 才为 success，全部 superseded 才为 superseded，sent 和其他终态（含 discarded）混合为 partial，其余为 failed。
- Each peer-session backend keeps one active and one waiting send per device. A newer send replaces the waiting send when its priority is equal or higher. Explicit sends have higher priority. An automatic send submitted behind a waiting explicit send completes that target as `superseded`. A new explicit send requests cancellation of an active automatic send to the same device. Cancellation closes the target as `superseded` when it wins. A verified sent or discarded result that wins keeps its receipt. Cancellation leaves other targets and the local history record independent.
- Cancelling a submission removes its pending peer targets and signals its active peer transfers. An unfinished target that cancellation stops ends as `failed` with code `cancelled`. Terminal targets retain their receipts.
- `ReceiptStage=remote_received` confirms the remote Engine validated and
  committed the content. `ReceiptStage=local_written` confirms a local
  transport write. The host reports clipboard application separately.
  Interrupted operations retain their original result when the session
  reconnects. Progress updates coalesce at 200 ms through `EventOperations`.
  State transitions and terminal results publish immediately.
- A receiver size-limit rejection keeps the target state `discarded` and receipt stage `remote_discarded`, with target `Error.Code=limit_exceeded`. The operation outcome remains `failed` when no target succeeds. Generic discards from older peers have no target error. Android send surfaces show the structured reason when present and use an accurate generic fallback otherwise.
- 入站 `peer_sessions` 传输同样由内存态 `Operation`（`Kind=receive`、`Phase=receiving` → `completed`）跟踪：`Operation.Receive` 携带 `BackendID`、`PeerID`、`State`（`receiving`/`committed`/`discarded`/`failed`）、`ContentKind`、`FileCount` 与 `ReceiveProgress`（`BytesReceived`/`TotalBytes`/`PartIndex`/`PartCount`，不写 SQLite 且不含文件名/路径/正文）。调用 `DiscardReceive(ctx, id)` 可中止在途接收：立即停止写盘、清理未发布暂存与预留、将操作转为 `discarded` 并向后端返回 `outcome=discarded`（未知 ID 返回 `not_found`，非接收操作返回 `invalid_argument`，已提交完成返回 `conflict`，已放弃幂等成功）。
- Commit, join and pair requests require a `RequestID`. Within the instance, a matching retained request reuses its result or operation. Different parameters return `conflict`. Engine checks identity before lease validity. Store only irreversible digests of sensitive inputs for identity checks. Exclude those inputs from public results. Use a new ID for new work after retention expires.
- 其他方法除明确声明幂等外，不提供隐式重试；context 超时不能被解释为“操作一定未提交”。

### Clipboard catch-up on reconnect

The built-in peer backend can negotiate a metadata query after authenticated
reconnection. A request can start a new automatic, single-target send for
the peer's latest retained eligible text. The send reuses the original local
history item and source sequence. Transfer completion follows the ordinary
receipt contract. Reconnection preserves the existing operation outcome
and provides no offline delivery guarantee.

The receive and history result is independent of clipboard application.
Automatic application requires a known clipboard observation checkpoint
from the interrupted session, an unchanged observation epoch and sequence,
and no intervening competing content. The host still checks the system
clipboard before writing. If observation evidence is unavailable or the
clipboard has changed, the receipt stays available for manual use under
the normal retention policy. `AutoApplySuperseded` also excludes these
receipts from automatic selection. See the
[backend exchange](sync-backend-contract.md#clipboard-catch-up-on-reconnect)
and [local audit](local-audit-contract.md#reconnect-catch-up-evidence).

### 6.3 Device selection and temporary transfer

- For new requests, `CommitRequest.DeviceIDs` limits a send to named paired devices. `nil` selects all devices. Empty, unknown, pending, revoked or repeated selections return `invalid_argument`. Selection is part of request idempotency; changing it under the same RequestID returns `conflict`. Only peer-session backends dispatch selected sends. An offline peer can still queue work through a relay. A backend with no eligible target or route reports `no_targets`.
- `CommitRequest.LocalOnly` skips dispatch for this request and returns
  `not_requested` without a send operation. Local processing and history
  policies apply. The request must omit both target selections. Changing
  `LocalOnly` under the same request ID returns `conflict`.
- `SendHistory(ctx, SendHistoryRequest)` sends an existing record to a nonempty
  selection of paired devices. It preserves the record's processor sync
  prohibition and applies normal explicit send policies, including directory
  snapshot preparation. It does not rerun processors or create a record.
  The committed result carries the original `HistoryID`. `SyncDisposition` and
  `OperationID` retain their submission meanings. Operation progress updates
  the original record's sync summary. Request ID reuse is scoped to the same
  history ID and normalized device and backend selections.
- Recommitting a retained history lease through `CommitContent` runs processors
  again. Omitting both target selections allows all enabled backends,
  including external groups, subject to sync policy. To restrict a resend
  to paired devices, pass their IDs to `SendHistory`.
- `AdmitTransfer(ctx, TransferOffer) (*TransferInbox, error)` admits content from a peer without a unic device identity. Admission precedes payload reads. Engine must be running; sync, backend policy, duplicate detection and storage admission apply. The caller writes received files beneath the private `TransferInbox.Dir`, then calls exactly one of `Complete(TransferContent)` or `Abort()`. Completion enters the received pipeline, including processors, deduplication, quota, history and the received list. Origin is `external`, PluginID is `unic.transfer`, PeerID is empty and ChannelID is `transfer`. This peer creates no device, stored channel or trust relationship. Public signatures expose neither tailcat nor internal types. The host owns the transfer protocol. See the [headless architecture](../architecture/headless.md#command-surface-and-temporary-transfer).

## 7. 资源租约与接收列表

实例内的 ID 都带有实例前缀，以便区分旧实例（resource_expired）与未知（not_found）。ContentID 标识资源，LeaseID 表示一个持有者。Import 和 Retain 每次创建新的 LeaseID；ReadContent 必须使用有效租约，读取句柄另持有内部引用直至 Close。文件清理不能使已打开的读取句柄中途失效；实例 Close 会中止读取，调用者仍应 Close 读取句柄。

ReleaseContent 按 LeaseID 幂等，释放已知且已释放的租约成功；未知 ID 报 not_found，旧实例 ID 报 resource_expired。不能用 ContentID 模拟引用计数，避免重复释放扣减其他调用者引用。释放最后一个外部引用不影响仍在进行的传输。

`Options.Resources` 使用 [`api.ResourcePolicy`](../../engine/api/settings.go)。零值字段采用以下默认值。

| 字段 | 默认值 | 规则 |
|---|---|---|
| MaxStoredBytes | 8 GiB | 核心内容的逻辑字节总额，导入和接收均占用；必须至少容纳 Settings 的 MaxTotalBytes |
| MaxReceived | 32 | 接收列表条目上限，必须 > 0 |
| ReceivedTTL | 30 分钟 | 从收到完整内容起计时；不是可靠投递承诺 |
| MaxOperations | 1024 | 同时保留的操作上限；未终止操作不得驱逐 |
| OperationTTL | 30 分钟 | 终态后最多保留时间；容量压力可提前驱逐最早终态操作及其 RequestID |
| MaxSubmissions / SubmissionTTL | 1024 / 30 分钟 | 提交记录独立于发送操作，从处理完成时计时 |
| MaxSyncDedupEntries / SyncDedupTTL | 100000 / 7 天 | 跨重启保留已提交的接收去重记录 |
| MaxSyncBackends | 8 | 同时启用的同步后端插件数，最多 32 个 |
| MaxSubscriptions | 16 | 超出报 resource_exhausted |
| EventBuffer | 128 | 每订阅队列容量，必须 > 0 |

- 导入先按声明总大小预留配额，失败释放；接收在完整分配前检查。配额不足只清理已过期或可驱逐资源；不能删除租约、读取句柄或在途传输持有的资源。仍不足则失败；入站读完丢弃并保持协议流同步。
- `ReceivedContent{ReceiptID, Content, PeerID, ReceivedAtMs, ExpiresAtMs, ApplyState}`。完整接收且验证成功、经同步过滤后非空才入列表，列表持有内部引用；部分文件和失败接收不得暴露。
- `ReceivedContent.DeliveryMode` is `catchup` for transfers first admitted from a Relay pending-mailbox query and `live` for the other receive paths. `SendSeq` is the authenticated sender's optional dispatch sequence. Zero identifies an unsequenced send. `SendIntent`, when present, is `automatic`, `explicit` or `share`. A system share keeps the same priority as an explicit send. `AutoApplySuperseded` reports that a receipt is ineligible for automatic application. A matching return of the current local copy can set this flag even without a send sequence. The receipt keeps its normal position in the arrival-ordered list.
- 接收列表满时驱逐最早条目；到期或 DismissReceived 移除列表引用。正在应用的条目不能驱逐，容量被全部占用时丢弃新接收并报告资源不足。
- RetainContent 将仍有效的 ContentID 转为宿主持有租约；列表移除不影响该租约。若已清理返回 resource_expired。DismissReceived 对不存在条目幂等成功。
- [应用收到的文件](#82-应用流程)时，宿主通过 `BeginApply` 核对观察版本并取得唯一在途票据。写入后用实际回读内容建立防回环基线。文件租约须保留到宿主确认剪贴板内容已被替换。
- `ReadContent` 不导出路径。`LocalFilePath(ctx, lease, part)` 仅为核心拥有的文件返回绝对路径，对宿主引用的文件返回 `unsupported`。路径仅在租约有效期间可用，不进入 DTO、事件或日志。宿主可以直接使用该路径，也可以自行物化并负责清理。
- 资源、接收列表、操作和租约不承诺跨进程恢复。`Close` 使租约失效，桌面应先结束剪贴板适配。后续启动只能按[临时目录清理规则](#receive-admission-and-temporary-startup-cleanup)回收自有资源。
- State 和列表不保证永久保留终态记录；被移除对象的查询返回 not_found/resource_expired，消费者不得据此判断是否曾成功。

## 8. 剪贴板观察、应用与防回环

### 8.1 本地观察

`Observation{Epoch, Sequence, Mode, LeaseID, AppliedToken, CopyID, LocalOnly, UserInitiated, CancelOnContext}`. The host starts a fresh opaque `Epoch` when observation begins or resumes. The first observation uses `Mode=baseline` and `Sequence=1`. Subsequent observations use `Mode=change` and strictly increasing sequences. Stop the previous observer before starting a new epoch.

- A baseline only records the current clipboard. Use an empty `LeaseID` for an empty clipboard. Restart and resume establish a new baseline before observing changes.
- `CopyID` is optional, scoped to the epoch, and limited to 128 bytes. Supply it only when a native clipboard snapshot can be associated with a stable copy identity. A different nonempty ID admits an identical copy unless it carries the current verified write marker and matches the image below. With a new sequence, a repeated identical native snapshot shares in-flight work under the same `LocalOnly` policy or returns `unchanged` after completion. An in-flight policy mismatch returns `conflict`. Without an ID, Engine compares the normalized content key. An unchanged observation without an ID preserves the known baseline identity.
- Native hosts can supply a local `CopyID` of the form `unic-image-write:<marker>:<generation>`. The generation identifies the native snapshot. The marker is a fresh random label for one write. Only a verified successful apply can associate the marker with a bounded image fingerprint. Keep one association until another apply, an independent observation, or a baseline reset replaces it. It has no time window. Never transmit or log the marker.
- Track file names and byte lengths locally, together with the native copy generation. Image observation uses format and encoded length. PNG import retains dimensions from normal validation and the existing chunk types and CRCs for the header, palette, transparency, color profile, animation and image data. Read only chunk metadata, skip the encoded bodies and cap inspection at 1,024 chunks. Never open a file, sniff a file header, hash an image payload or decode pixels for echo comparison. Transfer integrity and clipboard write verification remain independent.
- A verified image write and its current local marker can identify a rewrite. Require compatible image metadata. A single image file with a recognized extension and matching byte length up to 16 MiB or one image with an auxiliary absolute image path can also match. Never open paths supplied as text. Extra files, captions, HTML and conflicting PNG metadata follow ordinary admission. A re-encode with different image chunk CRCs can send again. Explicit image observations bypass the comparison. Sequence replay remains idempotent.
- File or image metadata alone cannot suppress an independent copy or veto a returning receipt. Use a verified generation or write marker to establish origin. A third-party application that preserves the marker and all available metadata can make an unmarked intention indistinguishable from a rewrite. A host without a reliable generation can miss changes with identical metadata.
- `Observation.AppleHandoff` marks a macOS Universal Clipboard change. It participates in request replay identity and pending capture policy. It does not authenticate a device, change targets or disable automatic forwarding. A Mac can forward a marked change to Windows under the normal clipboard policy. Explicit observations still bypass peer matching.
- For marked automatic images and files, compare complete snapshot keys already verified by history staging on both sides. Require a prior paired receipt within the window with a still authorized, sync-enabled binding at the same revision. Check at the original admission time and only while the observation remains current. A match suppresses automatic dispatch. A missing key, later receipt, equal dimensions or matching byte count alone cannot do so. This check does not veto a returning binary write.
- Compare the current capture with a bounded in-memory window of at most 128 text and binary receipt fingerprints. Only authenticated, committed receipts from trusted paired peers qualify. External channels and temporary transfers do not populate the window. A fingerprint can match for three seconds. Capture never waits for a future receipt.
- For text, reserve the local fingerprint at observation admission, before history persistence and dispatch. If an exact match returns while that copy is current, preserve the receipt and its normal history policy. Set `AutoApplySuperseded` to prevent an automatic write. Manual application remains available. A failed capture releases the reservation and signals a receipt change. A later independent clipboard change replaces the local fingerprint. Rereading the same generation preserves it without extending the window. Independent copies that cross in flight can each send once.
- Compare text by its UTF-8 lengths and exact bytes across all plain-text and HTML representations. When one side contains only `text/plain` and the other contains both `text/plain` and `text/html`, matching the `text/plain` UTF-8 length and exact bytes also counts as an echo; when both sides carry `text/html`, all representations must match. A missing comparison or unmatched fingerprint leaves the capture eligible for normal dispatch.
- A receipt-first match keeps automatic capture local. Its plain-only projection can reuse the paired rich receipt's live [history item](history-contract.md#1-所有权与记录单位) while preserving its formats and source. With a reliable `CopyID`, a matching receipt can suppress each representation once, including the plain projection of a rich item. A new independent generation can therefore resend identical bytes. A verified write retires receipts that preceded that write for later generations. Without a reliable generation, an identical unmarked copy may be indistinguishable from an echo during the window. Explicit sends, Actions and other automatic input sources bypass this comparison.
- A host may set `UserInitiated=true` on a change observation triggered by an explicit clipboard read. It bypasses the recent peer comparison and can submit the current baseline if the comparison previously kept it local. Ordinary history and sync rules apply. The mobile binding accepts this field as `user_initiated`.
- `LocalOnly=true` is valid on a change without `AppliedToken`. Use it for a readable snapshot whose attribution remains uncertain after an attempted write. Engine runs ordinary capture processing and history policy and skips all dispatch. A nonempty snapshot without a reliable `CopyID` can be retained even when its content matches the baseline. Later trustworthy changes can enter normal dispatch.
- `CancelOnContext=true` links the caller's context to work newly admitted by that observation. The host keeps the context alive while its send remains active, including after `ObserveClipboard` returns. A repeated or merged observation does not acquire another observation's work. Cancelling stops unfinished preparation or delivery. The existing observation policy still determines deduplication, history origin, and sync eligibility. A committed local record and verified terminal receipts remain available.
- `ObservationResult{Disposition, OperationID, HistoryID}` identifies the result. Dispositions are `baseline`, `unchanged`, `empty`, `echo`, `submitted`, `local_only`, `preparing`, `disabled`, `no_targets`, and `too_large`. A persisted capture returns its `HistoryID`. A `local_only` result never has an `OperationID`.
- 同 epoch 的重复 Sequence 与相同参数幂等返回原结果（仅保证最近一次，比较先于租约有效性检查）；更旧序号或重复序号但内容不同报 conflict。序号跳跃允许，但不能据此推导丢失内容。
- `disabled` and `no_targets` still advance the observation baseline. Engine does not replay an observation when settings or connectivity change. An invalid observation or a failed import does not advance the baseline.
- 去重标识内部沿用 wire 规范；文件同名同大小可能被视为相同，不宣称文件字节校验。显式发送不受这项观察去重限制。

### 8.2 应用流程

1. 宿主调用 `BeginApply(ctx, req)`，在 `api.ApplyRequest` 中传入 `ReceiptID`、`ExpectedEpoch` 和 `ExpectedSequence`。自动写入设置 `Automatic=true` 以检查对端发送顺序。SDK 检查条目、同步策略、能力与当前观察版本，成功返回 `api.ApplyTicket`。版本不符报 `conflict`，禁止用过期请求覆盖较新的本地复制。
2. 同一宿主实例只能有一个未完成 ticket；并发 BeginApply 报 in_use。ticket 持有独立租约，锁住接收条目不被驱逐；宿主始终串行化应用和观察分发。
3. 宿主在平台线程写入内容；若平台支持变更计数/来源标记，须检查写入和回读之间是否出现其他复制。无法确认来源的回读不得标记为本次远端应用。
4. 宿主用 `ReportApplyResult(ctx, result)` 提交 `api.ApplyResult`。只有核实写入后才能报告 `applied`。用票据 `Token`、实际回读的 `BaselineLeaseID`、`Epoch` 和新 `Sequence` 确认写入，可附带核实后的 `CopyID`。Engine 原子更新基线并结束票据。调用返回后可释放回读租约。
5. failed/deferred 不推进成功基线；错误只传稳定 code，不传平台原始错误。所有结果结束 ticket 并解锁条目；再次应用必须重新 BeginApply。ticket 租约仍由宿主显式释放，文件继续在剪贴板时必须保留。

### Derived PNG

`HostCapabilities.DerivePNGFrom` is an optional list of source MIME types
for local clipboard rendering. The effective set excludes native writes and
requires available application, enabled images and a writable PNG format.
Both received and history tickets prefer native writes. For one eligible
image representation without a native write, `ApplyTicket.DerivePNG`
authorizes a local PNG snapshot. Its lease and content ID refer to the
original. Restore sync uses this original lease. Receipt supersession uses
the same eligibility decision. Omitted capability and ticket fields disable
derivation.

`ApplyHistoryRequest.AsImage` authorizes a separate local copy from a single
regular file. The host must support writing PNG. Combining this request with
`UserRestore` returns `invalid_argument`. The ticket sets `DerivePNG` and keeps
the original file lease. The host must verify the encoded source and the
resulting PNG before reporting success. Engine requires a single PNG
representation in the read-back lease. This token cannot authorize
`SyncRestoredHistory`. Ordinary restores and receipt eligibility are unchanged.

The approved image write-back target requires matching MIME and original bytes in a native clipboard read-back before a host declares byte-preserving `WriteFormats` support. The native macOS Board passed this check for WebP, GIF, HEIC, and HEIF on an isolated named pasteboard. Other native routes have not completed this acceptance. Unsupported formats preserve received/history content and original export; see the [original clipboard image contract](original-image-contract.md).

### Automatic application

Automatic callers set `BeginApply.Automatic=true`. For a receipt with a
nonzero send sequence, Engine returns `conflict` if a newer receipt from the
same device is available and applicable, or if a higher sequence from that
device has already been applied automatically. A successful automatic
`ReportApplyResult` advances the device high-water mark for this Engine
instance. Unpairing clears it. Manual callers omit `Automatic` and can still
apply the older receipt under the ordinary policy and observation checks.

ReportApplyResult 对同 token、相同结果幂等；不同结果或过期代次报 conflict。ticket 未完成期间，宿主可携带 AppliedToken 报告确认属于本次写入的观察，SDK 返回 echo 且不广播；其他本地变化正常处理，并使旧 ticket 的成功确认冲突。宿主不可仅因“时间接近”就给变化附 token。

挂起、停止、拒绝相应能力或接收策略关闭时，未完成 ticket 失效，已给宿主的租约仍需释放。ticket 不设置隐式超时；宿主必须在退出应用流程时报告 failed/deferred，避免长期占用应用槽位。已实际写入但确认冲突时，不擅自回滚系统剪贴板，宿主重新读取并提交真实观察。

Keep the write and read-back window short. Attribute the result to this ticket using evidence from the platform write and the current snapshot. An observed generation or transferable marker alone does not prove write ownership. If a completed write cannot be attributed, close the ticket with `deferred` or `failed`, then preserve any readable ambiguous snapshot as a local-only change. Process a verified new copy normally. Native acceptance must exercise competing writes and same-content copies.

For a clipboard write and send, write once, read back the clipboard, establish the new baseline and call `CommitContent` once with the readback lease if one exists. The clipboard write and network dispatch are independent. Report write, commit and dispatch failures separately. Never retry a saved item with a fresh request ID.

## Sync settings and file ownership

`SyncSettings.CrossNetworkFileMaxBytes` defaults to 100 MiB. It accepts 0 to 100 MiB. Zero disables file batches on the cross-network sync path, including zero-byte files and empty directory batches. The limit counts the combined bytes of all files in a batch. The Engine enforces it before automatic backend dispatch, before built-in peer payload sends, and at cross-network peer and Relay receive admission.
An oversized automatic copy retains its local history under the existing history policy, records `large_file_auto_sync_blocked`, and skips every backend. Ordinary peer-session sends return `limit_exceeded` above the same threshold. Explicit external-channel submits use the channel's capabilities and limits. Directory preparation has its own shared file-batch check.
The 64 MiB representation guard, 128 MiB original-image guard and 4 GiB total protocol guard continue to apply. Local source references use the local import rules. Temporary transfers use separate limits in the [local service contract](local-service-contract.md).
`SyncRestoredHistory` requires the last successful history apply token and a retained content lease.
The method consumes the token's resend permission once, preserves stored processor policy, and creates no duplicate history.
When the restored history item originated from a `remote_device` peer, `SyncRestoredHistory` excludes that origin device from peer-session and offline Relay dispatch so restoring a received item never bounces it back to its sender; explicit `SendHistory` still allows targeting that device.
The method returns `api.RestoreSyncResult` instead of `engine.RestoreSyncResult`.
After a successful local apply, a sync failure sets `SyncError` to a redacted
`*api.SyncError` snapshot. It preserves the JSON fields `code`, `message`,
`retryable` and `retry_after_ms` without an error chain. The method still
returns Engine errors as `*engine.Error`.
`Options.CacheDir` is an app-private directory selected by the host for Engine-owned payloads.
`Options.StoreReceivedFile` is an optional host callback, separate from private-cache storage.
When the callback is nil, Engine reserves and retains files in its private cache.
When the callback is present, Engine passes `ReceivedFile{Name, MIME, Size, Reader}` and adopts the returned `PersistentFileSource`.
The callback must consume exactly Size bytes synchronously, honor context cancellation, and return a readable source with the declared size.
The reader remains Engine-owned and is valid only during the callback.
The persistent reference must be non-empty, at most 65536 bytes, and must not use the reserved `cache:` prefix.
Engine validates the source without holding state, history, or content locks.
Callback errors and panics produce stable errors without forwarding host text, references, or paths.
A failed callback cannot publish history, Received, or fallback cache content.
Files that the host already created remain host-owned, including after a later receive commit fails.
For a sequenced peer delivery with `send_intent=share`, a host with this callback also receives
a separate copy of the single processed image when persistence is permitted.
The host consumes the encoded bytes before receipt publication. Its source is
validated but never replaces the image representation or backs its history.
The same callback failure rules apply. Automatic clipboard images and normal
history sends never request this copy.

The `StoreReceivedFile` callback conveys no destination path or URI to Engine. It grants no authority to delete host files.
`FileReference` explicitly returns a persistent host reference after validating the leased source.
Engine does not interpret that value; a host can resolve it as a URI, handle, or path.
`LocalFilePath` returns `unsupported` for host-managed sources.
`ReconcileClipboardFiles` establishes default-cache clipboard pins before deferred startup cleanup.
`GetFileCacheState` exposes only IDs, byte counts, completion times, availability, and held flags.
Cache deletion authority never follows a custom file reference.
See [desktop runtime](../architecture/desktop-runtime.md) for the CLI, configuration revision, and complete deletion boundary.

### LAN Direct transfers

`SyncSettings.LanDirect.Enabled` defaults to true. It controls both the LAN path for ordinary clipboard sends and the separate file path for explicit sends that exceed ordinary limits. An explicit file or history send with a nonempty device selection can use the separate file path when the file batch exceeds the cross-network byte limit, the content exceeds the ordinary wire part limit, or ordinary directory preparation returns `limit_exceeded`. Set `CommitRequest.DeviceIDs` or `SendHistoryRequest.DeviceIDs` to select devices. Automatic copies, actions and sync-on-restore use their existing dispatch policies and ordinary content limits.

When no backend filter is supplied, a selected device with an independent LAN binding uses its own device queue. The Engine captures the binding ID and authorization revision and resolves the current primary for that grant at execution. A fresh or history submission can send without a plugin, introduction or open pairing window. Each target must negotiate [independent file control](identity-protocol.md#independent-file-control-v1). Failure to establish this path cannot select a second backend. Missing support yields `unsupported`. An unreachable route yields `lan_unreachable`. The ordinary clipboard stream stays available under its own policy.

Only an independent LAN grant can authorize this transfer. A selected device without that grant returns `permission_denied`. An explicit plugin filter excludes the host-owned LAN path and returns `unsupported` for a transfer that requires it. An older peer can still exchange ordinary content through a separately authorized cross-network route. No plugin session carries LAN offers, queries, receipts or file bytes.

Global sync, LAN Direct, file policy and binding sync must permit the operation. The receiver also checks the binding's file-receive direction. The Engine closes LAN control on stop, suspension or disablement. Revocation ends sessions for the revoked grant. Addresses and credentials remain in memory and outside the public device and operation APIs.

`Options.LANDirectDestination` supplies the host-owned inbox for explicit oversized file and directory receives. The host returns an absolute directory and adopts completed roots as `PersistentFileSource` references. These receives require the callback. Ordinary LAN clipboard receives use the ordinary destination and admission rules. The Engine checks remaining disk space and receive authorization before publication. When the host supplies a filesystem identity, the Engine checks it before each publication. Desktop keeps completed roots in the user-managed inbox. On Android and iOS the mobile binding owns the private `received` directory. It reclaims completed roots after the last history reference and live holder are gone, following the [mobile inbox policy](history-contract.md#mobile-private-inbox). Both destinations use external references without copying file bytes into the managed budget.

The Engine reports `transport_route: "lan_direct"` on send targets and receive operations that use LAN Direct. Both sides use the existing operation progress and cancellation APIs. For a LAN Direct file target, `progress.bytes_sent` reflects the receiver's last reported cumulative verified bytes. The first pull after revalidation includes checkpoint data. A successful receipt completes progress at the total. The file sender reports `remote_received` only after `lan_complete` on an authenticated control connection. The receiver sends it after the files verify and publish, and local history and deduplication commit. If the sender loses the result on LAN, it can query the original transfer ID over a new authenticated LAN control connection. On an independent file stream, a matching [continuation](sync-backend-contract.md#file-control) can authorize one new offer before publication. An unavailable result leaves delivery unconfirmed. Retrying the same history item for the same peer first resolves the pending transfer under its original grant. Restart alone does not resend it. A later history failure prevents a success receipt. User-managed files remain in place. Private mobile files without references are eligible for cleanup.

For ordinary clipboard content, each selected device has one target and uses the existing per-peer queue. The Engine can admit an eligible device with an active approved LAN session while its Tailcat binding reports disconnected. Global, backend, binding and content policies still apply. Ordinary files retain the ordinary receive destination. On an authenticated independent LAN stream, the receiver ignores its configured cross-network file limit, including zero. The 100 MiB ordinary batch ceiling, per-file and total limits, directory checks, file permission and storage admission still apply. The existing clipboard pipeline governs receiver deduplication, send order, history and clipboard application. The operation uses `local_written`, `remote_received` and `remote_discarded` according to the verified result. A local write alone cannot confirm delivery. See the [LAN Direct wire contract](sync-backend-contract.md#lan-direct-control-and-data) and [route contract](hybrid-relay-contract.md#41-逐目标路由判定).

### Developer outbound transport policy

`SyncSettings.TransportPolicy` (`{Enabled, P2P, Cloud, LanDirect}`) optionally restricts outbound data-plane routes from the local device without blocking inbound receives or tearing down Tailcat control-plane sessions (which remain needed for peer signaling, LAN endpoint introduction, and Relay profile updates). Defaults are `Enabled: false, P2P: true, Cloud: true, LanDirect: true`.

- When `Enabled` is `false`, standard routing applies (`LanDirect.Enabled`, `Relay.Enabled`, and automatic P2P/Relay fallback).
- When `Enabled` is `true`, at least one of `P2P`, `Cloud`, or `LanDirect` must be `true`; otherwise `UpdateSettings` returns `invalid_argument`.
- Outbound sends only use enabled channels: disabling `P2P` prevents P2P stream, hedge, P2P-first continuation, P2P reconnect catch-up, and compatibility fallback to P2P (forcing Cloud Relay even when a direct Tailcat session is live if `Cloud` is enabled); disabling `Cloud` suppresses offline Relay planning, hedge/continuation, and session-loss fallback to Relay; disabling `LanDirect` skips LAN Direct clipboard routing and explicit LAN file dispatch. `Cloud` still requires `SyncSettings.Relay.Enabled` and valid Relay admission.

## Receive admission and temporary startup cleanup

All receive adapters provide the exact byte size of every part before admission.
Admission rejects a total that differs from the sum of the part sizes.
Representations must contain at least one byte. Regular files may contain zero bytes.
External-channel adapters derive part sizes from the supplied data before entering the shared admission path.

After acquiring the profile lock, New removes plain directories named `unic-recv` or prefixed `unic-content-` inside InboxDir.
The scan preserves other entries and does not follow symbolic links during recursive deletion.
Cleanup failure prevents startup. Retained file-cache payloads remain governed by their ledger and history holders.
Dismissing Received or closing Engine does not delete a payload still referenced by history.
