# 流水线提交契约 v0.1

- 状态：已实现并有测试（提交结果与网络结果分离、请求幂等、提交屏障、Received/跨后端去重与资源账本；见[执行计划](../exec/0004-clipboard-pipeline-lua.md) P1–P3、P8）；插件主动变换见[Action 契约](clipboard-action-contract.md)，RPC 核心帧见[RPC 核心协议](plugin-rpc-contract.md)，后端业务 DTO 见[同步后端契约](sync-backend-contract.md)，Lua 预算见[运行时契约](lua-runtime-contract.md)。
- 日期：2026-11-07。
- The [SDK extension contract](sdk-extension-contract.md) defines Go types, optional values, targets and error categories.
- Related contracts: [Engine](engine-contract.md), [history](history-contract.md) and [plugins](plugin-contract.md).

`CommitContent` and `GetSubmission` expose the local commit result and per-backend dispositions. Persisted content receives a history ID. The bounded submission table tracks request results within the running Engine. Durable history and in-memory submission lookup have separate recovery boundaries. The [pipeline architecture](../architecture/pipeline.md) describes processing, dispatch and resource ownership.

## 1. 将 commit 与发送结果分开

一次提交可能已完成处理和历史入库，却因策略、无目标或无后端没有发送。SDK 必须明确返回这两个结果，不能让宿主根据一个发送错误推断“没有入库”，更不能因此自动重跑处理器。

The SDK separates explicit submission, automatic capture and result lookup.

```go
func (e *Engine) CommitContent(ctx context.Context, req api.CommitRequest) (SubmissionResult, error)
func (e *Engine) CommitAutomaticText(ctx context.Context, req api.AutomaticTextRequest) (SubmissionResult, error)
func (e *Engine) GetSubmission(ctx context.Context, id api.RequestID) (SubmissionResult, error)
```

`CommitContent` accepts an `api.CommitRequest` with a `RequestID` and a content
`LeaseID`. Engine sets origin `explicit`. Clipboard capture uses the clipboard
observation protocol. Remote receipt has a separate admission path. Both use
the shared pipeline. Only `RunAction` produces origin `action`.
`DeviceIDs` restricts delivery to selected paired devices. `BackendIDs` selects a subset of enabled backends under
[0007](../decisions/proposed/0007-multiple-sync-backends.md). Configuration and
processors control processing, persistence and dispatch.

`AutomaticTextRequest{RequestID, Text}` accepts one nonempty UTF-8 plain-text
value from a host capture source outside the system clipboard. The host owns
source authorization and opt-in. Engine imports the text within its ordinary
content limits, runs the captured pipeline with origin `local_system`, and
returns the submission result. Dispatch requires global and automatic sync
and uses the existing backend text and target authorization policies. Local
processing and persistence apply when no dispatch takes place.

Clipboard epochs, sequence, baseline and application tickets are independent
of this call. The call cannot select targets or carry source-private data.
The mobile binding accepts `request_id` and `text` in its request JSON
and returns the same submission result.

`SubmissionResult` 是无正文的独立快照：

| 字段 | 语义 |
|---|---|
| RequestID | 本次提交的调用标识，不包含正文或秘密 |
| Phase | processing/committed/failed；CommitContent 成功返回时必为 committed，GetSubmission 可观察其余状态 |
| ItemID | 实例内不透明处理对象 ID，接纳请求时分配；与 HistoryID、ContentID 分开 |
| HistoryID | 仅成功 persist=true 的 commit 非空，跨重启稳定 |
| SyncDisposition | not_requested/disabled/no_backend/no_targets/policy_filtered/queued/failed；processing 或 failed 阶段为空 |
| OperationID | 仅 queued 非空，引用原有发送 Operation；后续发送进度在 GetOperation 获取 |
| BackendResults | 各后端独立的 BackendID/Disposition/Error；含类型过滤与 auto_file_too_large，聚合规则见 0007 |
| SyncError | 仅 SyncDisposition=failed 非空，为稳定脱敏 Error |
| Error | 仅 Phase=failed 非空，表示 commit 前的终态错误 |

此结果不携带可直接读正文的句柄或应用票据，persist=false 也不能依靠 ItemID 重新获取已回收资源。HistoryID 可能在结果缓存保留期内已被删除/到期，再查历史返回 not_found 属于正常情况。

GetSubmission 的 RequestID 只用于当前实例，不是跨重启恢复凭证；未知或已回收返回 not_found。重启不恢复 processing、缓存错误或未决网络派发；历史按自身契约保留。

## 2. 接纳、处理与 commit 的原子边界

1. 先校验请求形状、RequestID 保留命名空间与幂等键；同键重试优先于租约和运行条件检查。
2. 新请求要求 running/active，允许无后端和同步关闭。检查原始内容租约、导入限制和有界请求表容量，取得内部内容引用并创建 processing 记录。此前失败不接纳请求，不产生缓存或处理副作用。
3. After admission, the Engine context runs captured processors, stages and accepts patches in order, and prepares final resources. Caller cancellation normally stops waiting. A request can opt into cancellation of its admitted work. Stop or suspension cancels uncommitted work, caches a failed result, and prevents a later commit.
4. persist=true 时，按历史契约原子提交历史、必要淘汰、历史修订与资源引用；同时将提交结果变为 committed。persist=false 时以同一可见提交边界接受最终不可变 Item/Policy，并保留操作期资源。commit 前任何终态失败都为 failed，不产生 committed 通知、历史或发送。
5. commit 时决定同步是否请求并预留必要操作/调度状态；网络派发只能在 commit 成功后开始。结果、历史与发送任务的对外可见性统一序列化，不允许查询到“同一请求未提交”却已看到发送。

处理器失败按 continue/block_sync 回滚该处理器 patch，本身不必导致 Phase=failed；仍可能成功 commit。自由文本错误、stderr、正文和源文件路径不能进入 SubmissionResult。

commit 成功后不再把网络调度失败作为 CommitContent 的 error 返回；以 SyncDisposition/SyncError 或已创建 Operation 的终态表示。调用者可在 CommitContent 等待中收到 context 超时，此时必须用原 RequestID 查询/重试，不能推断工作失败。提交前后同时发生 Stop 或配置更新时，通过同一序列化提交点确定谁先生效。

Hosts can opt into work cancellation with `CancelOnContext` on explicit commits,
history sends, and new [clipboard observations](engine-clipboard-contract.md#81-本地观察).
The host context can cancel admitted preparation or unfinished dispatch after
the call returns. A pending peer target leaves its queue without waiting for
the active target. A cancelled send cannot roll back a committed local item or
replace a verified terminal receipt.

## 3. 同步决策

`CommitRequest.LocalOnly` uses the ordinary local processing and persistence
path and bypasses backend dispatch. The committed result has
`SyncDisposition=not_requested`, no operation ID, and no backend results.
Both `BackendIDs` and `DeviceIDs` must be nil, including when the caller would
otherwise pass an empty slice. The flag defaults to false and participates in
request idempotency.

在 commit 可见提交点，按[0007](../decisions/proposed/0007-multiple-sync-backends.md) 执行：先检查全局 sync.enabled 和条目 Policy，再为选定且启用的后端独立过滤类型、判断自动文件阈值、校验授权/限额并建立目标任务。captured 自动提交受阈值约束，explicit 手动提交只跳过阈值；不能越过类型开关或全局授权。原始导入/处理限制仍在 commit 前校验。

各后端结果保存在 BackendResults，任一有任务则聚合 queued，返回一个涵盖实际目标的 OperationID；没有任务时 disabled/not_requested/no_backend/failed/no_targets/policy_filtered 的优先级按 0007。实际目标键是 (BackendID, TargetKind, TargetID)，其他后端的失败/跳过不得冒充某目标发送成功。历史保存过滤前的最终内容，同一提交只处理和 commit 一次。

首次派发决策不因后来联网或放宽策略而自动补发。开始每个目标传输前再次校验；普通类型/阈值/限额更新只影响之后开始的工作，全局关闭、挂起及撤销信任立即取消在途内容工作。queued 只表示任务建立；P2P sent 的确认范围取决于协商能力：未协商 `clip_ack` 时仅为本地写完（`local_written`），协商后可按回执报告远端接收（`remote_received`）或丢弃（`remote_discarded`）。接收确认不等于写入 OS 剪贴板或完成粘贴；repository 目标完成仅表示对象写入，不表示其他设备已收到或应用。通知不承担派发。

## 4. 幂等、并发与保留

Submission validates the request shape before looking up the request ID.
For each of `BackendIDs` and `DeviceIDs`, nil leaves selection unrestricted.
An explicit empty list, duplicate ID or selection with `LocalOnly` returns
`invalid_argument`. Submission takes one private copy of each supplied list
and sorts it before computing identity.

The fingerprint covers the original lease ID, explicit origin, both normalized
selections, `LocalOnly` and `SuppressCue`. It excludes `CancelOnContext`.
A different fingerprint under a retained ID returns `conflict`. A match
reuses the existing work before checking the lease or current targets.
Only new work requires current target validation. Unknown backend or device
IDs fail with `invalid_argument` before processing, history or dispatch.

`RunAction` shares the namespace and uses its action key and history ID.
`SendHistory` identifies the original record and normalized selections.
Reusing a retained ID across methods returns `conflict`.

Automatic text capture shares the submission ID namespace. Its idempotency
key includes the original text and the submission method. Use an opaque ID
that excludes the text and source-private data. Repeating an accepted ID with
the same text reuses the retained result or operation. Reusing an ID for a
different request returns `conflict`. Deduplication applies within the
current Engine instance and its normal result retention window.

同键并发只接纳一次，其他调用等待或查询同一结果；不会并发执行两遍插件。processing 返回给 GetSubmission；CommitContent 等待终态。重复识别早于租约校验，因此调用者释放原租约后仍可取得原结果。外部文件变化也不得导致已提交请求重跑。

已接纳请求的终态成功和失败都缓存。相同键重试失败仍返回原错误，不再处理；成功重试只读取原提交结果。插件可能产生无法回滚的外部副作用，幂等只保证 Engine 在保留期内不重复调用，不能提供外部事务保证。

创建选项 ResourcePolicy 新增 MaxSubmissions（默认 1024，>0）与 SubmissionTTL（默认 30 分钟，>0），独立于操作表。processing 不淘汰；终态从完成时计 TTL，容量压力可提前淘汰最旧终态记录。无可淘汰槽位则接纳前 resource_exhausted。查询和重试不延长保留期，驱逐不删除历史或中止发送。

Results and operations expire independently. If the operation expires first,
`GetOperation` returns `not_found` and the retained commit remains valid.
If the result expires first, `GetSubmission` returns `not_found`. While the
operation remains, a matching retry returns `committed`, `queued` and the
original operation ID without reconstructing the full result. Once both
expire, deduplication ends. Never use a fresh ID to retry a local save.

RequestID 禁止宿主使用 `obs:` 与 `recv:` 前缀，它们由 Engine 保留。观察键是实例/epoch/sequence，接收请求键保留但当前不生成：接收幂等由下述跨后端去重键承担，不建 submission 记录。它不同于 0007 定义的跨后端成功接收去重键；后者必须结合已认证来源、TransferID 与 ViewHash 并按有界持久记录处理，不能只信任对端 wire ID。

## 5. Clipboard adapter and observation

The host maps a committed result to the [local adapter response](local-service-contract.md#adapter-session).
Only queued work triggers the clipboard `sent` notification. The notification
does not confirm remote receipt. Observation uses its own admission and
disposition rules.

`ObservationResult` reports `Disposition`, `OperationID` and `HistoryID`. Baseline, empty, unchanged and echo observations create no submission. An eligible change still runs processing and local commit when sync is disabled or no backend or target is available. A persisted capture returns its history ID.

commit 后的观察处置映射：queued→submitted，disabled/not_requested→disabled，no_targets→no_targets，no_backend→新增 local_only，policy_filtered→disabled，failed/limit_exceeded→too_large，其余 failed→新增 sync_failed。commit 已完成的处置均推进原始观察基线，不因网络失败重报；处理器不改正文，提交内容即观察内容；宿主应用历史或 Action 结果后的基线由 apply token 协议确认，不能假定已写系统剪贴板。

commit 前失败不推进基线，但已接纳失败的同一 epoch/sequence 仍命中失败缓存。需要主动重试时宿主使用新的、更大 sequence 与有效租约；不得把旧 sequence 改参数重报。尚未接纳的失败可用同一请求重试。观察重复窗口至少覆盖当前 epoch 最近一次已接纳结果（含失败），独立于普通 submission 表 TTL；新 epoch 和 Stop/挂起使其按观察协议失效。

没有 Observe 能力的显式提交仍可处理与入库；处理器只标注，不改正文，SDK 不需要宿主写回任何内容。需要变换正文的功能是用户主动触发的 Action，见[Action 契约](clipboard-action-contract.md)。

## 6. 接收、生命周期与资源

接收必须先通过对应后端的来源认证/信任、全局及该后端同步策略、跨后端去重与配额准入，再以收到的完整资源运行 received 处理。首版不转发；commit 后才创建 Received 视图和允许 BeginApply。persist=false 仍可接收应用，Received 独立持有资源。持久化失败不返回一个假装可用的接收条目；清理半成品并以无正文的 receive.failed 通知结束，不增加 wire ACK。

提交器从接纳到 commit/失败持有原始和暂存内容；成功后历史、Received、Operation 分别取得自己的引用，再释放处理引用。任一失败、取消或崩溃恢复均遵循历史资源清理范围，不能删除用户源文件。submission 元数据缓存本身不长期持有正文；persist=false 且无操作/应用/租约持有后即可回收内容，结果缓存仍可查询。

GetSubmission 在 created/running/stopping/stopped 可查询；closed 返回 closed。新 CommitContent 只在 running/active 接纳，重复终态在其他未关闭生命周期也可查询返回；processing 的重试仍可等待已有工作。Stop/挂起取消未 commit 工作并写入终态失败，已 commit 的历史保持，已创建网络任务按原契约终止。Close 等工作回收后才释放数据库和目录锁。

State 不包含整张 submission 表。新增 `submissions` 事件，仅用 Objects 引用公开 RequestID，接纳与终态各产生修订；消费者用 GetSubmission 查询，事件溢出沿用 resync_required。宿主应保留自己发起的 RequestID，GetSubmission 的查询保留期是恢复范围，不提供全量任务重放。历史与 submission 同批 commit 的事件不能让消费者观察到半提交状态。

## 7. 状态转换与资源交接

本节的阶段是内部调度状态，不新增公开 Phase、生命周期枚举或恢复承诺。公开 submission 仍只有 processing/committed/failed；接收准入和应用各有自己的状态，不能将一次网络接收、一次 commit 和一次应用合成一个成功标记。

### 7.1 三类入口

| 入口 | 接纳前 | 接纳后的处理输入 | commit 后 |
|---|---|---|---|
| 自动捕获 | 校验观察 epoch/sequence、能力与内容；baseline/empty/unchanged/echo 直接结束，无 submission | 有效变化取得处理引用，保留内部观察位置，执行 captured | 历史可选；按后端决策同步；仅仍匹配的观察位置更新成功基线 |
| 显式提交 | 先查 RequestID，再校验运行条件、原租约和容量 | 取得独立处理引用，执行 captured；Origin 不允许调用方任意指定 | 历史可选；按 explicit 决策同步 |
| 远端接收 | 认证、策略、去重占位、receive_id 与字节预留；完整流及原始 hash 校验后再过滤 | 取得完整且交付策略允许的输入，执行 received（只标注）；内部标记 remote ingress 不可被插件改掉 | 同时发布 Received、可选历史和成功去重记录；不创建转发；应用只经 BeginApply |

捕获/显式提交的接纳是第 2 节建立 processing 的时点；接收的 receive_open 只是资源准入，不表示已有 submission 或已执行 received。完整内容校验/过滤成功后进入接收处理与提交，使用接收状态和去重记录，不创建可由 GetSubmission 查询的 submission 记录（见第 4 节）；先前失败仅结束 receive，不伪造提交记录。观察请求使用内部命名空间；接收不经普通宿主提交入口。

```mermaid
stateDiagram-v2
    [*] --> Checking
    Checking --> End: 基线/回声/拒绝/重复结果
    Checking --> Processing: 接纳有效输入
    Processing --> Preparing: 处理结束并验证最终结果
    Processing --> Failed: 取消或不可恢复错误
    Preparing --> Committed: 资源就绪且通过提交屏障
    Preparing --> Failed: 准备失败或屏障先撤销
    Committed --> End: 引用交给历史/任务/接收视图
    Failed --> End: 缓存失败并清理工作引用
    End --> [*]
```

Processing 内每个处理器使用独立 patch；成功才替换工作版本，失败释放其临时资源并按 continue/block_sync 继续。原输入引用始终保留到准备结束，不能让回滚依赖已释放内容。深度达到上限时跳过处理器，但仍经过 Preparing/提交屏障与同步策略。

Preparing 校验最终内容、Policy、宿主可写表示，并准备 blob/文件快照、配额和有界发布对象。persist=true 对引擎自有内容完成自有快照；宿主就地保存的文件（PersistentFileSource）只记录引用，不复制，后续发送/读取按原文件版本校验规则进行，文件消失或变化报 source_changed（见历史契约 §6）。请求接纳不冻结宿主源文件。

### 7.2 提交屏障与取消顺序

Engine 用统一提交协调器排列 commit、Stop/挂起和相关配置/撤销的生效顺序。处理器、文件复制、RPC 与等待宿主不得占用该协调器；进入提交屏障前已准备好资源。持久事务本身也有 context/忙等待边界，不能用无界 SQLite 等待阻止生命周期收敛。不得持普通业务锁等待插件或后端 ACK。

1. 屏障先核实工作代次仍有效。Stop/挂起先于提交屏障生效则失败并禁止迟到提交；本机任务遇到 sync.enabled=false 仍可 commit，只改变同步决策。远端接收遇到全局关闭、后端禁用或信任撤销先行生效，则取消接收，不能先存历史再声称接收被拒绝。
2. 接收在此处再次按当前后端策略判断。Preparing 后若策略变化使最终输入选择不再相同，放弃本次提交并结束为 discarded，释放占位；不发布已不合策略的结果，也不在同一次 receive 内重跑 received。插件外部副作用不能回滚。策略变化发生在进入处理器前时可按新策略过滤一次再执行。
3. 接收必须预留 Received 槽位或确定可淘汰且未锁定的条目，再进入持久事务；满表且无法腾位则失败，不发布历史/成功去重。预留的空槽对普通查询不可见；并发接收、TTL、Dismiss 和 BeginApply 不得抢走已预留槽位或锁定其淘汰候选。提交失败撤销预留，不能把淘汰候选先不可逆移除再假称回滚。
4. 持久事务包含可选历史及其淘汰/修订、接收成功去重记录。persist=false 接收仍需提交去重记录；失败同样不发布 Received。本机 persist=false 且无持久变更使用内存提交点。数据库提交成功即不可逆，不因随后观察到取消改写为 failed。
5. 在开放查询和投递事件前，发布对应 submission 终态、Received、操作引用和修订。此段仅安装已准备对象，不调用插件/宿主，不执行仍可能正常失败的资源分配。查询经过同一屏障，不能穿过数据库已提交而实例状态尚未发布的窗口。进程崩溃按持久恢复边界处理，不能宣称内存对象与 SQLite 是跨重启事务。

commit 先行成功则后来的 Stop/挂起保持 committed，取消其后续网络任务；取消不能回滚历史。同步任务预留失败可形成 committed + 同步失败。提交通知失败不改变任何已发布状态。

接收成功去重占位在所有校验、处理与提交阶段保持独占；相同键的其他后端遇到占位直接丢弃本次重复输入，不挂起等待另一次处理，也不提升为成功记录。首次失败释放占位，之后新到达的完整传输可重试，但此前被丢弃的副本不会自动恢复。commit 原子转为有界持久成功记录后，即使 persist=false 或历史后来删除，也不立即允许该键再次处理；按 0007 的容量/时间窗口淘汰后不再承诺去重。

The Relay receiver requires proof that a local history transaction committed the clipboard payload before it confirms consumption. That transaction records the history commit alongside its deduplication key. A temporary receipt can publish `Received` and persist its deduplication record under `persist=false`. The Relay retains its temporary copy until expiry unless a separate cancellation removes it. See the [Relay receive contract](hybrid-relay-contract.md#45-relay-receive-buffer-and-consumption).

Local and remote commits use the same [history identity rules](history-contract.md#1-所有权与记录单位).
Resolve the processed content under the history writer lock before selecting evictions for this transaction. Live content admission may already have reclaimed space.
With persistence enabled, the transaction inserts or refreshes one record. On receive it also records successful transfer evidence atomically.
Use the resolved HistoryID in receipts, send operations, audit and history notifications that carry a history reference.
A clipboard receipt keeps the `received` apply kind and its ordinary apply policy. Standalone LAN Direct file delivery has no clipboard receipt.
A distinct local copy can still dispatch. A recognized request retry or transport replay within its retention window cannot refresh recency.

### 7.3 引用与配额账本

“转交”指先取得后继独立引用，再释放前驱引用；共享引用不重复计算同一内容对象的逻辑字节。字节预留转为实际计费时结清差额，不能同时把完整预留和已接收字节各计一次。Received 槽位、流位、租约位是独立资源，不能用字节额度替代。

| 资源/持有者 | 取得时点 | 结束/转交 |
|---|---|---|
| 宿主原始 Lease | 导入/显式保留成功 | 宿主 ReleaseContent；提交器接纳后有自己的引用，不依赖宿主继续持有 |
| 接收去重占位、字节预留 | receive_open 准入成功 | 未消费 10 秒到期、流失败、取消/丢弃即释放；成功转去重记录与实际内容计费 |
| 接收流/半成品 | receive 根调用内打开 part | END 回收活跃流位；根调用到 commit/失败前仍持有完整内容及校验所需资源 |
| 原输入、工作版本与处理器暂存 | 请求接纳及逐个处理器执行 | patch 失败立即丢弃暂存；成功替换工作版本；提交/失败统一释放处理引用 |
| 自有快照/未发布 blob | Preparing 时先预留再复制 | 成功交给内容对象/持久引用；失败归还预留，私有孤儿按安全清理处理，不删除宿主文件 |
| Received 槽位预留/淘汰候选 | 提交屏障内、持久事务前 | 成功转 Received，失败原样释放；不留下可见半条目 |
| History 引用 | 历史事务提交并发布 | 删除/到期/淘汰只释放历史引用；活动读取/发送/应用继续持有 |
| Received 引用 | 接收 commit 发布 | Dismiss/TTL/成功应用移出视图时释放；被应用锁定时遵循原协议，不提前淘汰 |
| Operation/目标引用 | commit 创建实际目标任务 | 各目标 sent/failed/replaced/canceled 后释放自己的引用；其他目标仍可继续 |
| ApplyTicket 租约、读取引用 | BeginApply/BeginApplyHistory 或 ReadContent 成功 | 报告结果结束应用槽；租约由宿主显式释放，读取引用到 reader.Close；两者不能互相替代 |
| Submission 缓存 | 接纳成功 | 只保留无正文结果，TTL/容量驱逐不触碰上述独立引用 |

根调用取消先封禁新句柄/流与迟到 patch，再取消子工作，待实际读写返回后归还对应流位/预留；不能先释放缓冲/文件再让尚未退出的写入继续使用。重复清理路径必须由一次性所有权交接保证只减计一次。需要因协议失步关闭连接时，关闭与 wait 遵循后端契约，不以丢弃内容引用代替网络回收。

### 7.4 Use、End 与恢复

For a peer-session dispatch, Engine reserves a durable `send_seq` before
starting transport work. Retries and alternate routes of the same dispatch
reuse it. An explicit resend or restore dispatch reserves a new sequence.
Durable allocation errors end synchronization with `failed` and preserve
the local commit. Received ordering and the delivery mode affect automatic
clipboard application. They leave receive admission, persistence policy,
deduplication, and manual application independent.

应用不重新进入 captured/received，不再 commit 或同步。应用成功、失败或 deferred 只影响对应票据/视图；既有历史与同步结果保持。系统真实粘贴不可观测，不能把网络 sent、receive completed 或写入系统剪贴板当作用户已粘贴。

End 不是整个 Item 的单一终态：历史删除、Received 移除、目标结束和租约释放各自终结。只有全部引用释放后内容才可回收；删除历史并不取消既有独立任务。receive.completed 表示本机接收 commit 成功，应用结果另循应用协议，不代表远端 ACK。

进程重启保留有效历史与成功去重记录；清理未发布孤儿和半成品，不恢复 submission/Received/Operation/票据，不自动重放发送或处理器。persist=false 接收可能只剩成功去重记录而无可恢复内容，这是有界去重语义，不能据此承诺可靠离线投递。持久提交后、事件前崩溃通过历史查询恢复，不能依赖通知补做 commit。

#### Clipboard catch-up on reconnect

The built-in peer backend tracks one local clipboard candidate containing
exactly one automatic `text/plain` representation. The local pipeline must
allow automatic sync and persistence. Engine allocates the source sequence
before target admission. The history transaction stores the candidate ID,
sequence, and the bindings authorized for automatic text at that point.
Candidate selection requires a surviving history item and current global,
backend, and binding authorization. A newer candidate supersedes the prior
one. An expired or removed candidate yields an empty offer. Engine keeps the
candidate metadata through restart under the ordinary history retention
rules. Received, local-only and explicit content remains outside candidate
selection. When such a commit refreshes the candidate record, it clears the
association with that record and keeps the previous sequence as a lower bound.

The receiver compares the offered sequence with the newest successful
sequence from the authenticated sender. A successful independent LAN receive
records the same source sequence and view as the built-in cross-network
route. A reconnect cannot replay text already committed through LAN.
Only the built-in cross-network backend can supply a catch-up request ID.
A catch-up body must match the
requested candidate and sequence. Ordinary delivery attempts use their wire
transfer ID and authenticated content-view identity. The logical receive
claim also serializes eligible automatic text by source and sequence across
different wire transfer IDs. An overlapping normal transfer and catch-up
attempt therefore publish one receive. A separate catch-up dispatch uses
a new transfer ID while preserving the logical source sequence and the
standard receipt contract. A later source sequence can supersede a pending
catch-up.

The catch-up receive uses the ordinary receive, processing, and history
commit path. An automatic write requires the local observation checkpoint
and the existing host clipboard checks. Missing or changed evidence keeps
the receipt available for manual application. See the
[Engine contract](engine-clipboard-contract.md#clipboard-catch-up-on-reconnect) and
[backend exchange](sync-backend-contract.md#clipboard-catch-up-on-reconnect).

## 8. 待实现的验收用例

- Replay concurrent requests, reversed selections and retries after lease release or backend disconnection. Require one processing pass, one commit and at most one dispatch. Changed identity must conflict.
- persist=true/false × 全局允许/禁止 × 多后端策略/阈值 × 有目标/无目标/无后端，结果字段与所有权一致，单次处理/commit 和目标资源引用正确。
- commit 前校验、插件、落盘、数据库失败均不发送；已接纳失败缓存，未接纳失败可重试。
- commit 成功后操作容量不足、后端故障、限额变化，以独立同步失败表示，不回滚历史或重跑处理器。
- 调用者超时后查回同一结果；Stop/挂起与 commit 竞争、迟到 patch、并发读取结果没有半提交。
- 观察 commit 后同步失败仍推进基线；commit 前失败不推进，旧序号命中失败，新序号可主动重试。
- submission/operation 独立驱逐、processing 不淘汰、满表接纳前失败；缓存不泄露或无限持有正文。
- 远端不转发，接收 commit 失败不创建 Received，接收通知不承诺远端可靠投递。
- Received 满表/锁定/并发 TTL 与槽位预留竞争，失败不留下历史或成功去重记录，候选淘汰不提前生效。
- 接收全阶段遇到全局关闭/后端禁用/撤销，以及插件期间类型策略改变；屏障先后决定成功或丢弃，不重跑 received。
- 双后端同键占位竞争、首份失败与后续新传输、persist=false 重启去重；过滤视图不同仍独立处理。
- 各阶段故障注入后核对引用、逻辑字节预留、槽位、流位及句柄账本，重复取消不双重释放，迟到写入不使用已回收资源。
- 数据库提交后/实例发布前/事件投递前崩溃恢复，仅历史和成功去重记录恢复，未决工作不重放。

## Automatic and restore dispatch (0016)

Clipboard-origin commits still persist when `sync.automatic=false`; dispatch returns `not_requested`.
Explicit commits, Actions, and explicit restore sends do not depend on this automatic-send switch.
The global `sync.files` restriction combines with backend file permission. A blocked file batch does not fall back to its text representation.
A successful restore resend dispatches leased existing content. It does not call the normal commit entry point.
The host deduplicates restore requests for 30 minutes within one daemon instance.
See [desktop runtime](../architecture/desktop-runtime.md).

## Local headless host

The [local service contract](local-service-contract.md) defines explicit submissions, transient Received reads,
independent Action application and exclusive desktop adapter generations.
A missing clipboard adapter does not restrict Engine import, commit, receive, history reads or export.
Service restart invalidates local sessions and content leases.

## Directory extension

Directory selection references, preparation, manifests, file-policy grouping, bounds, and acceptance follow the [directory content contract](directory-contract.md). The 0024 execution receipt distinguishes specified behavior from verified implementation.
