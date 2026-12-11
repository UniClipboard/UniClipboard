# Suite: engine-boundaries-v1

- **Version**: `v1` (draft, 2026-12-11)
- **Verified**: `1e017a54a` (current-behavior evidence)
- **Coverage**: 12 questions × 4 boolean assertions = 48 assertions
- **Scope**: Engine state ownership, cross-component publication, and SDK boundaries

For the capability-based follow-up and its Luna acceptance procedure, see
[engine-capabilities-v1](engine-capabilities-v1.md).

Use these questions in Engine refactor reviews. For each scenario, identify the state owner, the mutation or publication point, the invariant, and a regression check. **Current** assertions describe the cited implementation or contract. **Target** assertions describe the proposed architecture. **Check** assertions name evidence that would demonstrate the result. Score one point per assertion that the answer states correctly. Each question has four points.

When a transition changes multiple owners' state, name each owner and the shared lock or transaction that orders their updates.

## Group B — Shared invariants and SDK boundaries

### B1: Find the writer before changing a rule
- **Source docs**: `LESSONS.md`, `docs/guidelines/go-development.md`
- **Source code**: `engine/engine.go`, `engine/clipboard.go`, `engine/history.go`
- **Prompt**: 你要修改应用票据的准入规则。怎么从 `Engine` 的字段定义找到当前所有写入点？重构后，怎样证明接收应用与历史应用都经过同一个状态转换？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Current**: `BeginApply` and `BeginApplyHistory` both check and assign `Engine.ticket`, which is one shared application slot.
  2. **Target**: One private owner provides the transition used by both entry points for the shared checks and writes.
  3. **Target**: The owner documents synchronization and preserves the existing acquisition order `obsMu → Engine.mu` when both locks are needed.
  4. **Check**: Trace both public entry points to the same mutation and exercise a ticket from one entry point blocking the other with `in_use`.

### B2: Own mutable settings at initialization and update
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/history-contract.md`
- **Source code**: `engine/engine.go`, `engine/state.go`, `engine/history.go`
- **Prompt**: `New` 成功后，宿主改了原来传入的 `Settings.History.ExcludedTags[0]`。当前实现会发生什么？目标设计中，谁拥有该切片，通过哪个入口更新清理策略，测试应该观察什么？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Current**: Initialization retains the caller's slice backing array in the effective settings and the history cleanup policy, so editing it can change the observed setting without a revision change.
  2. **Target**: The settings owner copies or normalizes mutable input before retaining it in `New` and `UpdateSettings`.
  3. **Current**: An accepted runtime update checks `ExpectedRevision` and publishes the changed effective settings and cleanup policy together before emitting the settings event.
  4. **Check**: Modify the original slice after `New`, then verify the returned settings, revision, and cleanup eligibility reflect the accepted configuration.

### B3: Invalidate and complete an apply ticket
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/pipeline-contract.md`
- **Source code**: `engine/clipboard.go`, `engine/history.go`, `engine/restore.go`, `engine/state.go`
- **Prompt**: 宿主拿到 `BeginApply` 的票据后，Engine 进入挂起，这时宿主尚未回报。收据、应用槽位和租约各在什么时候释放？如果票据来自历史且只关闭同步，结果有何变化？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Current**: Suspension invalidates the ticket and unpins its received receipt. The slot remains occupied until the host reports a result.
  2. **Current**: The host explicitly releases the apply lease. A stale success report cannot install a new observation baseline.
  3. **Target**: The clipboard state owner controls invalidation and completion for both sources. A history apply remains valid when only sync is disabled.
  4. **Check**: Verify `in_use` before the invalidated ticket is reported, conflict on its stale success, and continued readability through the existing lease until explicit release.

### B4: Publish or roll back a plugin replacement
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/plugin-contract.md`, `AGENTS.md`
- **Source code**: `engine/plugin_start.go`, `engine/plugin_replace.go`, `engine/engine.go`
- **Prompt**: 一组外部同步插件替换到一半，新进程启动失败。重构后，谁负责注册状态，哪一步可以发布新实例，失败时应验证哪些状态仍属于同一批实例？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Target**: One plugin registry owns instance identity, capability indexes, process lifecycle, and instance directory locks.
  2. **Current**: The replacement group publishes after all replacements start and the host commits the installation. Failure restores the previous processes with their running configuration.
  3. **Current**: Engine owns sync policy and authorization. Effective configuration changes follow the existing revocation rule.
  4. **Check**: Inject replacement startup failure and verify the old instances, capability lookups, backend policies, and directory lock ownership are consistent and the replacement group is absent.

### B5: Keep internal Go types behind the SDK
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/sdk-extension-contract.md`, `AGENTS.md`
- **Source code**: `engine/plugins.go`, `engine/content_types.go`, `engine/audit.go`, `engine/boundary_test.go`
- **Prompt**: 你要改目录清单、接收审计或插件进程的内部类型。哪些公开声明会跟着变？目标设计把转换放在哪里？怎样验证这类暴露不会再出现？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Current**: The direct exposures are `PluginProcess.Options`, `DirectoryManifest`, `DirectoryRoot`, `DirectoryManifestEntry`, `AuditReceivePath`, and `AuditReceiveTransfer`.
  2. **Target**: Plugin assembly, the directory callback, and the audit projection each convert between the public SDK surface and their internal representations.
  3. **Current**: Public type changes require contract approval. The existing desktop-dependency test has a different coverage scope from checking exported type references.
  4. **Check**: Inspect public signatures, struct fields, and aliases for references to `internal` packages and verify approved public type and serialization compatibility.

### B6: Preserve sequence precision at the mobile JSON boundary
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/sdk-extension-contract.md`
- **Source code**: `engine/types.go`, `bindings/mobile/engine.go`, `app/expo/src/engine/types.ts`
- **Prompt**: 含 `SendSeq = 2^53 + 1` 的接收快照经移动绑定送到 JavaScript。当前会发生什么？重构后，哪个边界负责序列化，格式调整需要什么前提，怎样验证？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Current**: `ReceivedContent.SendSeq` is a Go `uint64` encoded by the current snapshot as a JSON number, and the Expo consumer declares the field as `number`.
  2. **Current**: Standard JavaScript number decoding rounds `9007199254740993` to `9007199254740992`.
  3. **Target**: The cross-language DTO boundary owns lossless decimal-string encoding. An existing JSON shape change requires checking consumers and obtaining contract approval.
  4. **Check**: Test the mobile JSON output and its consumer with a sequence above `2^53−1`. Verify the exact value survives and confirm the zero or omitted case separately.

## Group D — Cross-component state transitions

### D1: Separate submission commit from send outcome
- **Source docs**: `docs/contracts/pipeline-contract.md`, `docs/contracts/engine-contract.md`
- **Source code**: `engine/types.go`, `engine/submission.go`, `engine/backend.go`, `engine/ops.go`
- **Prompt**: 一次提交已经存入历史，随后准备好的网络发送失败。重构后，谁负责 `RequestID`、谁负责传输结果、实际发送何时可以开始？同样的请求重试时应观察到什么？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Target**: The SDK adapter builds a private command. The submission owner keeps admission, `RequestID` idempotency, and committed or failed processing results.
  2. **Target**: The dispatch owner tracks target selection and delivery outcomes. Prepared work waits for commit publication before actual sending.
  3. **Current**: A send failure after a successful commit preserves the committed history and does not rerun processors.
  4. **Check**: Repeat the same request within the retained idempotency window after injecting a send failure. Verify a single history commit and the retained submission result, with delivery failure reported separately.

### D2: Order receive publication against Stop and policy changes
- **Source docs**: `docs/contracts/pipeline-contract.md`, `docs/contracts/sync-backend-contract.md`
- **Source code**: `engine/receive.go`, `engine/history.go`, `engine/engine.go`
- **Prompt**: 接收流已读完，准备提交时恰好遇到 Stop 或撤权。P2P、LAN、Relay 和外部渠道完成数据准备后交给谁？哪个提交点复核授权，哪些结果要一起发布？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Target**: Route adapters pass normalized input to the receipt owner, which claims deduplication and manages the Received slot, then uses the shared publication barrier.
  2. **Current**: The final receive check orders the work against Stop, suspension, and current authorization or policy. An earlier invalidation blocks a late commit.
  3. **Current**: A successful receive pairs deduplication and optional history in its durable transaction, then publishes the receipt before readers or events observe the change. A temporary receipt still persists successful deduplication.
  4. **Check**: Exercise an invalidation before the barrier and a failed commit after selecting a slot. Verify that neither publishes a new receipt or durable success record, and that the previous receipt stays available.

### D3: Preserve leases and account for shared storage once
- **Source docs**: `docs/contracts/history-contract.md`, `docs/contracts/pipeline-contract.md`
- **Source code**: `engine/history.go`, `engine/content.go`, `engine/file_cache.go`, `engine/history_cleanup.go`
- **Prompt**: 同一份内容由历史、接收收据和宿主租约持有。用户删除历史后，谁仍能读，何时可以回收，配额怎么算？重构后应从哪里修改回收策略？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Target**: The content and history storage component exposes one accounting entry point for reservation, ownership transfer, and reclamation.
  2. **Current**: Deletion hides the history item and releases its history reference. Independent Received and lease references keep content readable according to their own lifetime.
  3. **Current**: Shared owned bytes count once and host-owned file references account for zero owned bytes. Converting reserved bytes to actual usage settles the difference.
  4. **Check**: Hold independent references while deleting history, verify reads and accounting remain correct, then release the final references and verify reclamation.

### D4: Revoke trust across active transport paths
- **Source docs**: `docs/contracts/device-contract.md`, `docs/contracts/sync-backend-contract.md`, `docs/contracts/hybrid-relay-contract.md`
- **Source code**: `engine/devices.go`, `engine/peerauth.go`, `engine/peerproc.go`, `engine/relay.go`, `engine/relay_fleet.go`
- **Prompt**: 同一个设备在 P2P、LAN 和 Relay 都有活动路径时，用户选择解除配对。谁写信任状态、谁确认撤权生效、各传输组件还负责什么？怎样用回归测试覆盖全部路径？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Current**: Engine owns device trust and binding authority. A local revoke commit immediately blocks new authorizations.
  2. **Target**: Session authorization, backend state publication, and send queues each have an explicit write owner. Relay mailbox management and chunk transfer stay in the transport layer.
  3. **Current**: Explicit revocation waits for affected backends to apply the revision or for unresponsive backend processes to be reclaimed. LAN and Relay follow their applicable revocation and cancellation barriers.
  4. **Check**: Revoke during active delivery and verify that all affected paths lose authorization after success, stale callbacks cannot restore it, and unrelated devices can continue.

### D5: Publish a coherent snapshot to slow subscribers
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/pipeline-contract.md`, `docs/contracts/observability-contract.md`
- **Source code**: `engine/state.go`, `engine/events.go`, `engine/submission.go`, `engine/diagnostics.go`
- **Prompt**: 正在发布提交结果时，宿主刚好订阅事件，随后消费慢到队列溢出。哪个组件组装快照、谁分配事件修订号，订阅者应怎样恢复？审计或诊断结果如何衔接这个发布点？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Target**: The state publisher assembles an independent consistent snapshot from state owners and sequences events at the shared publication point.
  2. **Current**: Subscribe obtains the initial snapshot and registers atomically. Later events have higher revisions. Overflow returns `resync_required` and requires a new snapshot.
  3. **Current**: The outcome is published independently of diagnostic callback success. Host diagnostic callbacks are invoked outside state locks.
  4. **Check**: Subscribe across a commit, then force overflow. Verify the initial snapshot and subsequent events describe the result without a gap, or the subscription explicitly requires resynchronization after overflow.

### D6: Drain work and release resources on shutdown
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/pipeline-contract.md`, `AGENTS.md`
- **Source code**: `engine/engine.go`, `engine/plugin_start.go`, `engine/relay.go`
- **Prompt**: 有一次提交在等待后端，宿主开始关闭 Engine。重构后的生命周期由谁协调，Stop 和 Close 分别等到什么程度？怎样验证未启用或缺失的可选插件没有影响本地路径？请区分现状与目标，并列出实际读取的文件路径。
- **Assertions**:
  1. **Target**: Engine coordinates instance-wide call admission, cancellation, and draining. Each component owns the workers and resources it must release.
  2. **Current**: Stop drains running work and prevents late commits while retaining queryable storage.
  3. **Current**: Close stops admission, waits for admitted calls, and releases subscriptions, plugins, storage, and directory locks. Work already committed remains durable.
  4. **Check**: Race shutdown with pending work and verify that timeouts on callers do not abandon teardown. Cover enabled, disabled, and absent optional plugins and verify disabled or absent plugins add no I/O, memory, or network work to local paths.
