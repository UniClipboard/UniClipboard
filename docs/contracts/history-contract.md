# 本机历史契约 v0.1

- Engine owns history queries and paging, content leases, updates and deletion, expiry and quotas, received-item mapping, and history application. Desktop uses the local service for history. The CLI provides the `unic history` command group. See [Desktop composition](../architecture/overview.md#live-desktop-composition) and the [history search contract](history-search-contract.md).
- 日期：2026-11-07。
- 依据：[0004](../decisions/proposed/0004-clipboard-pipeline-lua.md)、[Engine 契约](engine-contract.md)、[插件契约](plugin-contract.md)。本文是 Engine 公共契约的历史扩展，公开包仍为 `github.com/uniclipboard/unic/engine`。

## 1. 所有权与记录单位

历史、查询、过期、淘汰和使用流程由 Engine 管理，业务实现放在 `engine/`；SQLite 和文件操作可复用基础设施。宿主不直接读写历史数据库，不自行维护第二份历史或搜索索引。

A durable record represents the final processed content in one local database.
Every genuine local capture, explicit submission, peer receipt or external receipt runs its normal processors.
With `persist=true`, these paths share one history lookup under the writer lock.
A live match updates the existing record. A miss creates a new `HistoryID`.
The lookup precedes the history transaction's eviction plan and publication of the submission or receipt.
Earlier content admission can reclaim space for live data before processing establishes persistence.
Concurrent commits of the same content therefore resolve to the same local ID.
Each device allocates its own IDs.

Compare every representation by MIME, byte length and exact encoded bytes, independent of MIME order.
A change to HTML, plain text or encoded image bytes normally produces different content.
If a trusted paired receipt has both plain text and HTML, a subsequent automatic
plain-only observation identified as its echo prefers that receipt's live history ID. The final processed plain bytes
must still match. Preserve the stored representations and current source metadata.
Fall back to normal matching if the receipt did not persist or its record is gone,
expired or unavailable. An explicit send, a user-initiated observation, a rich observation following a plain receipt,
and two different HTML versions do not qualify for this exception.
Compare immutable files by ordered name, MIME, size and verified bytes.
Never reuse a file's ID for an image representation or vice versa. A preview cannot prove identity.
A deferred directory or host reference without verified bytes remains separate.
A matching file name and size alone cannot establish identity.
The private SHA-256 index excludes origin, source application, time and user metadata.
Keep the index inside the database. Never expose it in IDs, logs, events or errors.

On a match, retain the original parts, creation time, favorite, complete tag set, annotations, assets,
search documents and last successful history use. Update origin, device or plugin, source application,
last occurrence, update time, item revision and collection revision. Clear stale origin fields.
The plain-only echo exception above preserves the current origin and source application.
Use the earlier nonzero expiry and retain any stored processor prohibition on resending.
Keep existing delivery evidence. A new local send can update that evidence.
A repeat emits `clipboard.updated` and skips automatic enrichment.
A new record emits `clipboard.committed` and can trigger enrichment.

Every accepted clipboard transfer keeps its own receipt and the `received` apply kind.
Standalone LAN Direct file delivery creates history without a clipboard receipt or an apply ticket.
A history match cannot turn it into a restore, forward it or suppress ordinary apply eligibility.
Each distinct local copy remains eligible for synchronization.
Observation baselines, unchanged observations, clears, apply echoes, idempotent request retries and
transport replays within their deduplication windows do not update recency.
A `persist=false` occurrence neither inserts nor refreshes an item.
Action results retain their own records. Offline import retains its source and record identity.

### Image groups in history views

After exact matching, a single image or image file may join a group if its
positive pixel width, pixel height and encoded byte length match. The source
must be new to the group. Local capture and explicit submission share one
source. Apple Handoff has its own source, shared across Apple devices.
Paired devices and external channels each have their own source.
Compare arrival times on this device. The interval starts at the first
arrival and ends just before 3,000 ms. Subsequent arrivals do not extend it.
Exact matching continues independently of this interval.

Use available dimensions or a bounded header from bytes already being
stored. Skip grouping if dimensions are unavailable. Never open a file,
decode pixels or re-encode an image for this comparison. Do not scan old
payloads on upgrade. File names and MIME types may differ.

Closing the window alone leaves existing groups intact. An exact repeat
after the window can move that ID into a new group or show it separately.
An external source without a channel ID uses the plugin ID. List and search first
filter live items, then return the first matching member in the requested
order. Apply pagination after grouping. Search counts use the same groups.
Each distinct original keeps its own ID, payload, tags, expiry and quota
usage. A source, type, tag or filename filter can reveal other members.
Fetching or deleting an ID affects only that original. The next matching
member becomes visible if the displayed one disappears.

### Profile upgrades

Before upgrading, stop all processes that use the profile and back up the entire profile directory.
Protect the backup like the live profile. It contains private history and device credentials.
Opening the profile upgrades the database to schema 17. Engines that support only earlier schemas
cannot open it. To keep subsequent history and receipts, use an Engine that supports schema 17.
To run the earlier Engine, stop all profile users and restore the complete pre-upgrade backup
to a separate directory. That snapshot lacks history and receipts recorded after the backup.
Never run both copies of the same device identity at once.

The upgrade preserves existing IDs and initializes the last occurrence from creation time.
Index older snapshots of matching kind and size on demand. If several old records match,
prefer the latest live occurrence and break ties by descending sequence.
Leave older records intact to protect their independent labels and annotations.
Deleted, expired or unavailable payloads cannot supply a live match.
Verify matching disk payloads before publication. An edited cache file with the original name and length cannot stand in for the original bytes.

Payload bytes are immutable. Submit edited content through the normal processing pipeline.
Deleting or expiring a record leaves the system clipboard, previous transfers and user files alone.

## 2. 标识、描述与 API

A `HistoryID` is an opaque string with at least 128 random bits. It identifies a single durable record across occurrences and restarts within one DataDir. Never assign a deleted ID to another record. An unknown, deleted, expired or foreign ID returns `not_found`. ContentID, LeaseID, ReceiptID, OperationID and ApplyToken remain instance-local.

目标公开签名如下，类型在 engine 定义：

具体 DTO 字段类型、可选更新值及错误分类见[SDK 扩展类型契约](sdk-extension-contract.md)。

```go
func (e *Engine) ListHistory(ctx context.Context, req ListHistoryRequest) (HistoryPage, error)
func (e *Engine) GetItem(ctx context.Context, id HistoryID) (HistoryItem, error)
func (e *Engine) RetainHistoryContent(ctx context.Context, id HistoryID) (ContentHandle, error)
func (e *Engine) UpdateItem(ctx context.Context, req UpdateItemRequest) (HistoryItem, error)
func (e *Engine) DeleteItem(ctx context.Context, req DeleteItemRequest) error
func (e *Engine) BeginApplyHistory(ctx context.Context, req ApplyHistoryRequest) (ApplyTicket, error)
```

`HistoryItem` 是无正文的元数据快照：

| 字段 | 语义 |
|---|---|
| ID | HistoryID |
| Revision | 持久化 uint64，创建为 1；每次有效元数据或同步摘要变更递增，CAS 使用此值 |
| Kind | Use `directory_reference` for deferred selections and `directory` for immutable trees. Otherwise files take priority, then images (PNG, JPEG or TIFF), then text. |
| Origin | Latest occurrence. The kind is `local_system`, `apple_handoff`, `remote_device`, `explicit`, `action`, `external` or `migration`. A device receipt supplies DeviceID. An external receipt supplies the backend instance PluginID. |
| SourceApplication | Optional application identity, attribution, and bounded cached PNG; see the [source application contract](source-application-contract.md). |
| CreatedAtMs | First local commit, or the imported creation time. Creation filters continue to use this value. |
| LastSeenAtMs | Most recent persisted occurrence in local Unix milliseconds. Initialize from CreatedAtMs. A local clock rollback cannot decrease this value. Never use the sender clock. |
| LastUsedAtMs | Last successful history application. Receiving, repeating and editing metadata leave this time unchanged. |
| UpdatedAtMs | Latest effective change, including a repeat. Imports preserve their recorded activity time. |
| ExpiresAtMs | 0 为永不过期，否则为绝对 Unix 毫秒时间 |
| Tags | 最多 1000 个，每个最多 64 个 Unicode 字符，须为有效 UTF-8，去重、按 UTF-8 字节顺序返回 |
| Parts | Available, Kind, MIME and Size. Exclude previews, names, paths and transient IDs. |
| TotalBytes | 所有 part 的逻辑字节总和 |
| SyncState | not_requested/pending/sent/partial/failed/interrupted；各后端汇总，不代表远端收到或应用 |
| BackendSyncStates | 按 BackendID 保存本条内容的策略跳过、传输与中断摘要，不含秘密目标 URL/token；跨重启保留 |
| SyncTargets | 按 `(BackendID, TargetKind, TargetID)` 持久化每台目标设备或渠道的送达摘要（状态、回执阶段、传输路径、稳定错误码与更新时间），不含瞬态字节进度、地址、token、文件名或正文；跨重启保留 |

Use `RetainHistoryContent` to obtain file names and part IDs in the content descriptor.
State, lists, events and errors exclude the body. Search hits may include the bounded previews in the [search contract](history-search-contract.md).
A `HistoryItem` describes a durable record and grants no content lease. All results follow the Engine snapshot isolation rules.

Delivery summaries follow [0007](../decisions/proposed/0007-multiple-sync-backends.md).
Type and size exclusions never count as successes. A success combined with a failure or policy skip produces `partial`.
A new record with no send starts at `not_requested`. A repeat without a new summary keeps the previous one.
A scheduled send starts at `pending`. Aggregate its final state by target. If all targets are superseded, report `failed`.
Restart converts pending sends and unfinished `queued` or `sending` targets to `interrupted`. It does not replay them.
`SendHistory` updates only selected targets by `(BackendID, TargetKind, TargetID)`. Aggregate `SyncState` and `BackendSyncStates` over the merged set.
When sends overlap on one item, keep the latest published send for each target and the latest submission disposition for each backend. A submission that fails before a send starts takes its place in that order at publication. This includes a policy change during preparation. A late completion can still update other targets of the older send. Each operation keeps its own results.
History retains the summaries after restart. An operation ID expires under the instance's `OperationTTL`.

## 3. 基础查询与分页

### Favorites

The reserved history tag `favorite` identifies a local favorite. The Desktop search spelling is `#favorite`. Item metadata and explicit tag filters use the stored value `favorite`. The history tag list and search tag catalogue omit this value, including when an imported tag definition uses the same name. The tag uses the existing revision-checked update and visibility rules. Favoriting preserves the history order and other tags. Desktop retains the favorite when it edits ordinary tags. The default cleanup policy protects favorites from automatic deletion.

`ListHistoryRequest{Limit int, Cursor string, Filter HistoryFilter}`；Limit=0 使用 50，合法范围 1..200。`HistoryFilter{Kinds []HistoryKind, Tags []string, OriginKinds []HistoryOriginKind, DeviceID DeviceID, CreatedFromMs int64, CreatedBeforeMs int64}`：各字段之间 AND，同字段 Kinds/OriginKinds 内 OR，Tags 为全部匹配，时间为 `[from, before)`，0 表示不设该边界。DeviceID 只匹配 remote_device 来源；OriginKinds 可含 external。未知枚举、非法时间区间或超出标签限制返回 invalid_argument；重复筛选项规范化去重。

The metadata-list API does not search content or return total counts. Explicit content search, file-name matching, bounded previews, candidate catalogues and batch counts use the separate [history search contract](history-search-contract.md). Hosts must not download all content to implement search.

`HistoryPage{Items []HistoryItem, NextCursor string, HistoryRevision uint64}` uses descending private `(order_ms, seq)`.
Sequence is the immutable insertion order. Imports start at their original creation time.
A normal insert uses the later of its creation time and the current highest order time.
A repeat moves the same sequence to the top, including ties and wall-clock rollback.
The ordering key can advance beyond wall time. Page one pins an upper sequence bound.
Later pages use the composite cursor without offsets or long transactions.

游标绑定 DataDir、当前 InstanceID、规范化 Filter、第一页上界和上页末尾序号。后续请求须带相同 Filter，Limit 可变。畸形或篡改游标报 invalid_argument，变更 Filter 报 conflict，跨实例游标报 resource_expired。游标不得携带正文、路径或秘密；必须校验来源与完整性。

Pages traverse live records within this upper bound. New inserts stay outside the traversal.
An unseen item that moves above the cursor after a repeat can be skipped.
Deleted and expired records disappear. Tag and origin changes can alter membership.
An item already returned cannot appear twice. An empty NextCursor means no later match at read time.
Restart at page one to refresh the complete view.

HistoryRevision 是数据库内持久化的历史集合修订号，每次历史可见变更递增；页面内条目和该修订号在同一读事务取得。它用于检测变更，不用于跨页锁定快照，不与实例 State.Revision 混用。不提供总数以免暗示多页快照一致性。

## 4. 内容读取、更新与删除

GetItem 不分配内容租约。RetainHistoryContent 在单一提交点检查记录存在且未到期，再返回当前实例的 ContentHandle；多个调用各自取得新租约，实例内可复用 ContentID。后续使用已有 ReadContent/LocalFilePath/ReleaseContent。历史持有引用与外部租约分开，ReleaseContent 不删除历史。

History keeps TIFF and JPEG representations in private blobs with their original MIME, byte length, and bytes. Image-only content uses the `image` history kind. Retaining history pins the blob for the lifetime of the content lease and any open reader. Clients read the original bytes through `ReadContent`.

The approved target extends original-byte image history and export to WebP, GIF, HEIC, and HEIF, while user-selected image files retain file kind. It also separates retained original bytes from native clipboard write-back. See the [original clipboard image contract](original-image-contract.md). This target remains pending implementation and native acceptance.

`UpdateItemRequest{ID HistoryID, ExpectedRevision uint64, Tags *[]string, ExpiresAtMs *int64}` requires at least one optional field.
A supplied tag list replaces every tag. An empty list clears them. A zero deadline clears expiry.
A positive deadline must be later than the local clock at commit. Reject negative values.
Each processor expiry duration starts at preparation of that occurrence. On a repeat keep the earlier nonzero deadline.
The management API uses absolute time. Validate the whole request and check the revision before applying it atomically.
Unchanged values succeed without a new revision, an event or reordering.

`DeleteItemRequest{ID HistoryID, ExpectedRevision uint64}`。更新和删除都要求非零 ExpectedRevision；存在但修订不符报 conflict，未知/已删除/已到期报 not_found，不保留永久墓碑。删除不是幂等成功接口；发生超时可重新 GetItem 判断，不承诺跨重启请求去重。context 取消不撤销已提交变更。

删除、过期和容量淘汰在事务提交点立即使条目对 List/Get/Retain/Update/BeginApplyHistory 不可见，并释放历史引用；已取得的租约、读取、发送和应用继续持有内容直至结束，不能因删除而使其失效。活动应用允许删除其历史元数据，应用票据依赖独立内容引用；这不同于锁定的 Received 条目不能 DismissReceived。所有剩余引用释放后才删除物理 blob；Close 中止实例读取和工作，但保留仍属有效历史的资源。

## 5. 历史、接收列表与使用

Received 是实例内、有 TTL 的待应用视图，History 是跨重启的本机记录。接收 commit 可同时建立二者；`ReceivedContent` 新增可空 `HistoryID`，persist=false 时为空。二者独立持有内容引用：DismissReceived/ReceivedTTL/应用后移出列表不删除历史；删除历史不自动 dismiss、撤销或失效已接收内容。历史链接可能返回 not_found，宿主必须容忍。重启不重建 Received，也不自动应用历史。

`ApplyHistoryRequest{HistoryID, ExpectedEpoch, ExpectedSequence}` 经 BeginApplyHistory 取得现有 ApplyTicket，共享 BeginApply 的唯一槽位、宿主能力校验、观察版本竞争和 ReportApplyResult 协议。仅 running/active 可调用；不要求联网、同步启用或仍信任原设备。历史已本地化，撤销配对不删除它。停止/挂起/应用能力撤销会使票据失效；仅同步暂停不使历史应用票据失效。

For [explicit image copy](engine-clipboard-contract.md#82-应用流程), the record remains
a file. The history reader checks the existing private snapshot key when
streaming a keyed file from managed storage. It withholds the final bytes on
a mismatch. Host-managed files retain their source version checks. A successful
copy can advance last use. It creates no record or permission to resend.

历史使用写入的是已提交最终内容，不重新运行处理器、不产生新历史、不自动同步；回读用同一 token 建立基线，已知回声不触发捕获。成功报告产生只读 clipboard.pasted 通知，语义仅为宿主成功使用，不能断言其他应用已经粘贴。Use `SendHistory` to resend the existing record to selected devices. Preserve its processor sync prohibition. Do not rerun processors or insert another record.

剪贴板 Action 只有 `commit_text` 成功时才会写入 `origin=action` 的新历史条目。宿主可对它调用 `BeginApplyHistory`，与普通历史使用一致，不凭时间接近判断回声。其他效果只返回宿主意图，详见 [RunAction 结果落地](clipboard-action-contract.md#3-runaction)。

## 6. 存储、配额与过期

SQLite 存元数据、小正文和 blob 引用；大正文/文件存 `DataDir/history/` 的 Engine 私有目录，不能使用会在启动/关闭时清空的临时接收目录。每个内存表示不大于 256 KiB 时可内联，超过时必须外置；引擎自有的文件（Reader 导入、远端接收）作为自有 blob。目录与引用只在内部可见。

**宿主就地保存的文件不复制进历史**（2026-11-07 决定，取代早先“一律复制为自有快照”的设计）：来源实现可选接口 `PersistentFileSource{PersistentRef() string}` 时，历史只持久化该不透明引用（桌面为绝对路径）以及 commit 时的 Size 与 Version，不拷贝字节、不占历史配额。引用与路径一样是秘密，仅存数据库，不进 DTO、事件、日志或错误。重启后 `RetainHistoryContent` 通过 `Options.ResolveFileRef(ref)` 重建来源；读取时按原规则比对 Size/Version，文件被移动、删除或修改报 source_changed，未提供 resolver 同样如此。这类条目的文件内容因此不保证长期可读，元数据仍保留。不实现 PersistentFileSource 的来源（如无法稳定寻址的移动端 URI）仍回退为复制 blob。就地引用仍计入历史条数上限。历史字节配额统计历史自己存储的内联数据与 blob，就地引用的文件按 0 字节计，HistoryItem.TotalBytes 仍报告逻辑大小。

### Mobile private inbox

Android and iOS own a dedicated private `received` directory for explicit LAN Direct transfers. Only the mobile profile owner opts into reclamation. Completed files and directory trees are retained while any history part references the root or an imported object, reader or lease holds it. After a committed manual deletion, expiry or policy eviction, remove the root when both counts reach zero. Failed reference checks must preserve files. Retry failed removals during maintenance, on explicit cleanup and on startup. Inventory completed roots at exclusive startup before new publications, including leftovers from earlier versions. Explicit cleanup inventories the inbox again, deferring the scan until ongoing publications finish. Skip partial transfers and symlinks.

Storage settings show estimated total usage and separate the app, private LAN inbox, database, cache and other data. When the platform cannot report the app footprint, label the estimate as local data. These measurements do not change quota charges. Confirmed cleanup removes previews, share and diagnostic exports older than 24 hours, and unused inbox roots. It keeps history, active save inputs and saved copies. An error can accompany partial removal; the client invalidates its preview cache and refreshes usage on either outcome. Cleanup retries must not remove a referenced or held root.

Saving a private file reads the checked original directly under a native-only lease. Android opens the input before releasing the lease. The descriptor remains readable even if the last record is deleted. iOS retains the lease until completion or Engine shutdown. Before handing a URL to the picker or Photos, iOS creates a private hard link with the history export name. This keeps the same bytes readable across background Engine shutdown and inbox cleanup. Other sources retain their staged export. Sharing with other applications always stages a separate copy. Native completion or cancellation releases picker inputs. Startup reclaims abandoned save directories older than 24 hours and preserves picker URLs owned by the current process.

### Unified cleanup and storage budgets

`Options.History.MaxBytes` is an optional startup limit for history payloads.
Zero delegates to the effective application storage budget. Negative values are invalid.
`HistoryOptions.MaxItems` and `DefaultTTL` are removed. Count and age are live policy,
not per-record expiry defaults.

`Settings.History` contains `HistoryCleanupSettings`:

| Field | Default | Rule |
|---|---|---|
| AutoCleanup | true | One switch for age/count cleanup and capacity-driven history deletion. |
| RetentionDays | 180 | 0..36500; 0 disables age cleanup. Age uses stored LastSeenAtMs. |
| MaxItems | 0 | 0..1000000; 0 means unlimited eligible records. |
| ExcludedTags | `["favorite"]` | Existing tag validation with exact case-sensitive OR matching. |

Excluded records do not count toward MaxItems. An omitted `history.excluded_tags`
uses the default. An explicit list replaces the default, including an empty list.
Tag updates, policy updates, candidate selection, and deletion serialize under the history mutex.
Cleanup starts at the oldest occurrence and uses the private order and sequence to break ties.
It runs at startup (after the host reconciles clipboard files), on policy changes, after commits,
and every 30 seconds while running. Each pass deletes at most 256 records; large backlogs drain in later passes.
Protect the inserted or refreshed record during its own commit. A repeat adds no record to the count.
Reading and restoring do not reset record age. Policy changes apply to existing records.

Manual deletion and explicit user/processor deadlines remain independent of AutoCleanup and ExcludedTags.
The existing read-time expiry check still applies only to those explicit deadlines.
Automatic age is a maintenance policy, not an ExpiresAtMs value.

All automatic storage reclamation respects AutoCleanup and ExcludedTags.
The application budget counts inline and blob data, owned live content and
managed file payloads and reservations. Persistent host references charge no
payload bytes. The file ledger counts each retained payload once.
If cleanup is off, protected history fills storage, or active holders prevent enough reclamation,
reject admission with resource exhaustion. Do not bypass protection or claim held bytes are freed.
A single item larger than the history byte budget is rejected without deleting old history.

Deleting managed-file history releases every managed-file reference in that record.
Desktop's confirmed clear-history action enumerates the unfiltered local history
before deletion and invokes the existing per-record delete operation for each
snapshot record. It includes favorites and automatic-cleanup exclusions. New
records committed after enumeration starts are outside this action. A failed
delete may leave a partial result; Desktop reports the processed count and
allows a new clear action. Each logical deletion uses the normal history event
and owned-content reclamation path. Source files and user-managed custom receive
directories remain untouched.
There is no independent file-age worker, file-cleanup switch, or payload-only quota eviction.
Cache capacity reclamation selects eligible history with an unheld payload whose other history references are also eligible, and deletes the record.
Shared files survive while any history reference or content/clipboard holder remains.
Records containing multiple managed files are deleted as a whole.
Logical deletion and history revision commit before physical reclamation.
Owned orphan payloads remain charged in the cache ledger until physical deletion succeeds;
release, maintenance, and restart retry reclamation. Never unlink host-managed source/custom files.

commit 须先完成自有 blob 暂存与持久化，再在数据库事务内发布内容引用、历史、淘汰和修订号；数据库提交成功后才发布通知与网络派发。事务失败不删除既有历史，已落盘但未被数据库引用的孤儿 blob 留待安全清理。提交成功后崩溃不会自动恢复待发送工作。不得宣称跨系统剪贴板、数据库与网络原子提交。

For an ordinary clipboard receive, reserve a `Received` slot before committing.
If the inbox has no free or replaceable slot, publish neither history nor success evidence.
A standalone LAN Direct file delivery needs no inbox slot.
Commit the success evidence with the history change. With `persist=false`, commit the evidence alone.
Follow the [pipeline contract](pipeline-contract.md#7-状态转换与资源交接) for publication and reference handoff.
Durable storage alone does not complete reception.

到期定义为当前本机墙钟 >= ExpiresAtMs；跨重启保存绝对时间，进程内定时器只负责唤醒，唤醒后重新比较墙钟。回拨可延后尚未删除条目到期，前拨可提前触发，已删除不会复活。New 返回前清理到期元数据与仅由 Engine 拥有的孤儿资源，运行时每 30 秒扫描且查询/读取/变更时再次判定，禁止在扫描间隙返回已到期条目。物理清理失败可重试，不恢复逻辑记录；错误必须脱敏。

## 7. commit、生命周期与事件恢复

本机有效变化和 explicit 提交先处理/commit，再决定是否发送；同步关闭、无在线目标、插件禁发或无后端不应阻止 persist=true 写历史。baseline/empty/unchanged/写回回声 仍不入历史。远端先通过身份、同步过滤和资源准入，再进入 received/commit；persist=true 入库失败则不建立可应用条目。

Use `CommitContent` or `GetSubmission` to check the local result under the [pipeline contract](pipeline-contract.md). A missing operation ID or a dispatch failure does not imply a missing history row. Never repeat a saved commit with a fresh request ID.

历史 List/Get/Retain 在 created/running/stopped 可用，stopping 仅允许 List/Get 和已有内容读取/释放；closed 返回 closed。Update/Delete 在 created/running 可用，包括 running/suspended；stopped/stopping 返回 invalid_state。Stop 后不再产生定时历史变更，查询仍按当前时间隐藏到期项，物理清理留给下次 New；Close 不删除有效持久历史。BeginApplyHistory 的运行条件见第 5 节。

State 新增 `HistoryRevision`，不嵌入全量历史。历史增删改在持久事务内更新 HistoryRevision，随后更新实例 State.Revision 并发 `history` 事件（Objects 类型 history，ID 为 HistoryID）。流水线另发 committed/updated/deleted/expired 通知，容量淘汰按 deleted；这些事件只含 ID 和稳定原因，不带正文、路径、文件名或原始插件错误。

历史读取/变更与事件注册须统一序列化可见提交点，不允许看到新数据库记录却取得旧 State.HistoryRevision。订阅初始快照含 HistoryRevision，沿用 resync_required；消费者先订阅，再分页加载并消费变更，加载期 HistoryRevision 改变可重载。分页不是快照，持续写入时不保证有限重试可得到全量静态副本，UI 可用历史事件提示刷新。删除事件后 GetItem 返回 not_found 是正常情况。

重启后持久 HistoryRevision 保留，InstanceID/State.Revision 重建，不重放旧历史事件。启动清理产生的结果包含在首个快照中；无持久事件回放或可靠投递承诺。

## 8. 必须补充的契约测试（待实现）

- 稳定 ID 重启可用，旧内容租约/游标失效；不同库和已删除 ID 返回 not_found。
- 同毫秒/时间回拨分页不重复，新插入不进入旧遍历，筛选变更与游标篡改被拒绝，删除/更新遵循实时遍历语义。
- List/Get 无正文、文件名/路径/实例内容句柄；显式租约读取返回准确正文与文件名；就地引用的文件读取时校验 Size/Version。
- Check shared identity across capture and receive, distinct transfers and receipts, retained metadata and assets, expiry, deletion, concurrent commits, restart and eviction order. A request replay must leave recency unchanged.
- CAS 更新/删除竞争、过期竞争、清除期限、无变化更新；正文不可原地改写。
- 删除/过期与读取、租约、发送、应用交错，现有持有者可完成，新请求不可取得已删除历史。
- Received dismiss 不删历史，历史删除不撤销 Received；重启不重建待应用列表。
- 历史应用复用唯一槽位，离线/同步暂停可用，新复制导致确认冲突，回声不入历史、不转发。
- 引用文件持久化前变化、配额预留失败、磁盘满、事务回滚、崩溃后孤儿清理，不能误删源文件或有效历史。
- 条数/字节淘汰、单条超限无破坏、活动引用不虚报可回收空间，Stop/Close 保留持久资源。
- 到期读时不可见、时钟变化、重启清理；history 修订与订阅快照无窗口，溢出可重新查询。
- pending 在重启后变 interrupted，无隐式重发；日志/事件/错误不含正文、地址、票据和路径。


## 离线归档导入（0011，已实现）

`Options.MigrationMode=true` 的 Engine 可以在 `New` 后调用 `ImportHistory`，但不能 `Start`。目标目录沿用全局独占锁。普通会话调用导入返回 `invalid_state`。

`HistoryImportRequest` 包含不透明 `Source`、`RecordID`、`CreatedAtMs`、`UpdatedAtMs`、`Tags` 与 `ContentInput`。来源标识和记录 ID 各为 1..256 字节，时间非负；内容要求与本机支持的标准格式一致，文件必须提供 Reader，不接受外部 Source 引用。内容写入目标自有存储，文件在发布数据库引用前同步落盘；条目、标签关联、来源映射同事务提交。失败不发布映射，可重试。导入不走普通处理、发送、系统剪贴板与容量淘汰流程。

`ImportHistory` 返回 `HistoryImportResult{HistoryID, AlreadyImported}`。`LookupHistoryImport` 查询持久映射；相同来源和记录再次导入返回原 ID，不以正文去重。目标条目被主动删除后仍保留映射，重跑不会复活记录；源后续变更不覆盖已导入内容与标签。`ImportHistoryTags` 在迁移会话中保存无关联名称，`ListHistoryTags` 返回定义与条目关联的并集。

容量下限、旧格式解锁、目录 ZIP 与完成校验见[0011](../decisions/proposed/0011-v1-history-migration.md)。旧密码与旧源目录均不进入 SDK 请求。

存储共享预算压力触发的自有历史淘汰，在删除提交成功后与配额淘汰一样发布每条 ID 的 `clipboard.deleted` 只读通知；删除失败不发。通知仍遵守 observer 有界队列与尽力交付语义。

## Received-file storage classes and restore sends (0016)

Default-cache files use internal `cache:` references in storage. The references never appear in ordinary history responses.
`HistoryPartSummary.Available` and desktop `parts[].available` expose default-cache content availability.
Unified cleanup deletes eligible history metadata and releases its default-cache payloads.
No independent cache policy removes a payload from a retained history record.
Missing or externally altered payloads can still make reads fail with `resource_expired`.
Active holders keep payloads alive. The file cache counts a payload once even when history and Received share it.
Custom received files use persistent external references supplied by `Options.StoreReceivedFile`.
`Options.ResolveFileRef` rebuilds their `FileSource` after restart.
Engine stores and returns the reference unchanged and never treats the reference as a filesystem path.
Hosts obtain a checked reference with `FileReference`; `LocalFilePath` does not expose host references as paths.
History deletion, expiry, and content release must not unlink user-managed files, custom destinations or external sources. Only the [mobile private inbox](#mobile-private-inbox) opts into reclamation.
Imported archive payloads remain under their existing history ownership rules.
A generic history apply stays local. The desktop explicit restore can resend after successful apply through `SyncRestoredHistory`.
Restore resend respects the stored processor sync prohibition and does not rerun processors or create a new record.
The apply token retains the origin device of the restored occurrence. A subsequent repeat can update the history source without changing which peer the restore excludes. Resend still checks the current stored sync restriction.
See [desktop runtime](../architecture/desktop-runtime.md).

## Local headless host

The [local service contract](local-service-contract.md) defines explicit submissions, transient Received reads,
independent Action application and exclusive desktop adapter generations.
A missing clipboard adapter does not restrict Engine import, commit, receive, history reads or export.
Service restart invalidates local sessions and content leases.


## History source analytics (0020)

Successful explicit application uses the selected record's stored origin for the
finite `history_applied.source_kind` property. Local system and explicit origins map
to `local`; remote_device maps to `remote`; external, action and migration retain their
categories. Unknown origins map to `unknown`. The application ticket retains this
classification, so deleting the record after ticket creation does not change it.
No source-device identity or history identifier enters analytics. This does not
observe another application's paste or create an automatic-application event.
See the [observability contract](observability-signals-contract.md#111-product-value-and-daily-admission).

## Directory extension

Directory selection references, preparation, manifests, file-policy grouping, bounds, and acceptance follow the [directory content contract](directory-contract.md). The 0024 execution receipt distinguishes specified behavior from verified implementation.

## v1 tag migration and automatic recovery (issue 2252)

The v1 importer reads encrypted `history_tag` definitions and encrypted
`history_tag_assignment` associations. It reads built-in membership separately
from `search_entry_tag`, restricted to the unlocked keyslot's profile ID.
Custom display names never identify built-ins. Custom names beginning with the
reserved `builtin:` namespace are rejected as unsupported source format.

| v1 reserved tag ID | v2 tag ID | Treatment |
| --- | --- | --- |
| `link` | `builtin:link` | Preserve membership |
| `image` | `builtin:image` | Preserve membership, including image-file membership |
| `directory` | `builtin:folder` | Preserve membership; directory payloads remain ZIP imports |
| `code` | `builtin:code` | Preserve membership; Desktop provides a localized built-in filter |

The importer reads the persisted favorite flag, `clipboard_entry.is_favorited`,
when the source schema provides it. It adds the reserved v2 `favorite` tag
to each live entry with the flag set. The `favorited` search index row is a
derived copy and does not affect the result when the flag exists. A source
without the flag column can still be imported. Any profile-scoped
`favorited` index row in that older schema increments `unsupported_tags`
and reports `partial`.

The importer preserves custom names, multiple associations and unassigned
custom definitions. It does not reconstruct or rebuild the v1 search index.
A missing optional search tag table represents an older format; only available
memberships can be preserved. It never derives built-ins from localized names.
A malformed assignment, an unknown assigned custom ID, a missing definition or
an invalid tag table fails the affected record and increments `tag_failures`.
Definition authentication or decoding failures stop opening the source.
Neither outcome can produce a complete successful migration.

Every real migration run automatically fills safe missing tags and colors.
CLI and Desktop setup both call `Source.Run` with the same defaults. There is
no repair flag or opt-in option. Run the ordinary migration command again:
`unic migrate --source DIR --target DIR --passphrase-stdin --json`.

For mapped records whose revision is still 1, the importer unions missing
source tags through `UpdateItem` with compare-and-swap. It never replaces
content, expiry or existing target tags. It counts changed records in
`tags_repaired`. It preserves edited records and counts missing-tag repairs
it cannot apply in `tag_repairs_skipped`. Deleted records retain their import
mapping and remain deleted. Repeated migration is idempotent, including
interruption after a completed item update. Post-reopen verification reports
remaining `tag_mismatches` separately from content verification.

Any later metadata edit may advance `UpdatedAtMs`. Verification still requires
the original creation time and exact content bytes. It checks the original
activity time only at revision 1. Skipped repairs for missing source tags and
verification failures for deleted mapped records report `partial`. Target-only
tags are preserved. See the [repeatable process receipt](../exec/2252-v1-migration-tags.md).

### v1 tag color preservation

The importer reads `history-tags/layout.v1.json` separately from the encrypted
tag tables. It accepts version 1 with at most 1 MiB, palette names `orange`,
`blue`, `green`, `purple`, `gray`, and six-digit hexadecimal colors. Hexadecimal
values become lowercase. Custom layout IDs resolve through the authenticated
source definition map. Built-in layout IDs use the mapping above. Stale custom
IDs without a surviving definition are ignored. Conflicting colors from custom
IDs that collapse to one v2 name fail color import. An absent file uses v1
built-in defaults: Link blue, Code purple, Image green and Folder gray.

Colors remain host presentation settings. The importer writes them under
`desktop.tag_colors` through the existing configuration manager while holding
the offline target lock. Keys are SHA-256 of the v2 canonical identifier or
custom name. Existing target overrides, including explicit gray, take precedence.
The configuration compare-and-swap rejects concurrent edits.
Every real migration fills missing colors, including mapped sources and earlier
imports that lack a target config file. This is the same default in CLI and
Desktop setup. Existing overrides remain untouched. Repeated migration makes
no further changes. `colors_missing` counts gaps left after a failed color write.

Reports expose `colors_imported`, `colors_preserved`, `colors_missing`,
`colors_verified` and `color_failures`. Verification reopens the persisted
configuration. Missing colors or failures make the migration partial. Invalid
layouts and invalid target config do not overwrite existing settings or block
recoverable history import. Dry runs validate the source layout and never
create target configuration. Desktop projects saved overrides for both built-in
and custom tags. Code's default is purple even without an override.

### v1 preference preservation

The shared Desktop and CLI importer fills unset v2 fields for the display name,
system/light/dark theme, anonymous usage events, and visibility of v1 tags in
the Desktop sidebar. For theme and usage events, fields present in
`desktop-settings.json` take precedence over fields in `settings.json`. The
display name comes from `settings.json`. The usage preference applies only to
`telemetry.analytics.enabled`.

For a source with the persisted favorite flag, `settings.json` supplies
`retention_policy.skip_pinned`. Its v1 default is true. Before importing
history, the importer fills an absent v2 `history.excluded_tags` with
`["favorite"]` when v1 enabled protection or `[]` when v1 disabled it.
An explicit v2 exclusion list takes precedence. The import preserves the
target cleanup switch, retention age, count limit and explicit item expiry.

Sidebar visibility comes from `history-tags/layout.v1.json`. An existing layout
sets visibility for mapped built-in tags and authenticated custom tags. Missing
layouts use the v2 sidebar defaults. Stale source IDs are ignored. For custom
tags collapsed to one name, the tag is visible when any source ID was visible.
Desktop stores both visible and hidden choices in `desktop.tag_sidebar`, keyed
by the same hashes as the color overrides. Tags added in v2 use their normal
defaults until the user changes their visibility.

Explicit v2 values take precedence, including false booleans and values equal
to v2 defaults. Repeating migration fills missing fields and preserves saved
edits. Dry runs only read and validate the source. Reports expose
`preferences_imported` and `preference_failures`. A preference failure yields a
partial result while recoverable history can still be imported.

Shortcut import updates only the shortcut fields in the stored configuration.
Unset fields remain eligible for preference recovery. Reports track imported
and skipped shortcut bindings separately. A shortcut import failure counts as
a preference failure and verification of migrated history still runs.

CLI directory snapshot export follows the [directory export contract](directory-contract.md#cli-snapshot-export). Indexed root containers preserve equal root names, empty directories and independent user-owned copies. Export does not apply a system clipboard ticket. Existing Received/history/content holders remain independent; release each holder before asserting that a temporary materialized view has no owner.

## v1 system credentials and process resilience

The importer reads the v1 credential store without modifying it. Windows uses
Generic Credentials with the keyring-rs `account.service` target. Linux searches
Secret Service attributes `service`, `username` and `target=default` first, then
the legacy `service`/`username` pair. It rejects ambiguous results. macOS uses
the original generic-password service/account lookup. All three readers return
raw bytes, including NUL and non-UTF-8 bytes; they never reinterpret a secret as
text or base64.

Linux completes a locked collection through the standard Secret Service
`Prompt`/`Completed` protocol. The credential service owns the prompt. The
reader subscribes before requesting it, validates the returned item, and
cancels or dismisses the prompt on timeout. `ReadSecretContext` allows a Linux
host to cancel this wait. The Linux default reader bounds credential operations
to 45 seconds. On macOS and Windows, the same context API checks cancellation
before and after the synchronous native call. The OS owns any native prompt;
the caller cannot dismiss it. A dismissed prompt never grants access or completes migration.
Missing, unavailable and denied credentials return fixed platform guidance and
retain `ErrUnlock` identity so the host can offer the old passphrase. These
errors contain no service/account values, source paths or native error strings.

Hosts call `v1migration.ValidateDirectories(source, target)` before creating a
target, persisting a first-run state, probing the target lock, or requesting
credentials. It resolves existing symlinks and missing suffixes without writes.
The importer repeats the same check before opening its offline Engine.

The [resilience acceptance](../../e2e/release/MIGRATION_RESILIENCE.md) runs the
production CLI importer, SIGINT recovery, partial repair, idempotent retries,
reopen verification, two real service restarts, and target ownership rejection.
A separate bounded filesystem supplies real ENOSPC. Freeing its test filler
must permit a complete retry with exact history/mapping counts and SQLite
integrity. Explicit age/count cleanup is disabled in the private test profile;
a deliberately small byte budget exercises the persisted import capacity
floor. This does not override a user's explicit cleanup policy. The receipt
records program/source hashes, process peak RSS, reports and private-data
cleanup. Native credential prompts require separate platform evidence.

## Derived history annotations and assets

Engine owns local-only derived annotations and bounded binary assets produced by enabled `enricher` plugins after commit. Derived annotations never synchronize across devices, never alter committed content or content hashes, and never appear in `ListHistory`, events, logs, errors, or telemetry.

Public Engine methods:
- `GetHistoryAnnotations(ctx, id HistoryID) ([]HistoryAnnotation, error)`: returns persisted annotations for an existing, non-expired item ordered by configured plugin priority (`plugins.order`), allowing hosts to pick the primary slot per annotation type deterministically.
- `OpenHistoryAnnotationAsset(ctx, id HistoryID, pluginID PluginID, annType, assetKey string) (io.ReadCloser, HistoryAnnotationAsset, error)`: streams a persisted binary asset while holding a blob reference against concurrent deletion.
- `EnrichHistory(ctx, req HistoryEnrichRequest) error`: enqueues a high-priority `on_demand` or `manual` enrichment pass for an existing item without blocking on plugin completion.

Storage and bounds:
- Annotations (`history_annotations`), assets (`history_annotation_assets`), and per-plugin status (`history_enrichments`) cascade-delete with `clip_items(seq)`.
- Asset bytes live in Engine's private `DataDir/history/` blob store, participate in orphan cleanup, and count toward `MaxStoredBytes` together with stored annotation JSON bytes.
- Annotation payload JSON is capped at 256 KiB per annotation; aggregate assets per enrichment run are capped at 512 KiB.
- Standard `link_preview.v1` payload requires valid UTF-8 without control characters, optional `canonical_url` (`http://`/`https://`, ≤ 2048 B), `site_name` (≤ 128 runes), `title` (≤ 256 runes), `description` (≤ 512 runes), at least one non-empty `title` or `description`, optional `favicon` asset (PNG/WebP/JPEG, ≤ 64 KiB), and optional `thumbnail` asset (PNG/WebP/JPEG, ≤ 256 KiB).
- Successful annotation, tag, or derived search updates increment `HistoryRevision` and emit the standard content-free `history` event so hosts refresh without polling.
