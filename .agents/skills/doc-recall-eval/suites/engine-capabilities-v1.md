# Suite: engine-capabilities-v1

- **Version**: `v1` (frozen for evaluation)
- **Verified**: `8c12d7d08` (pre-refactor source reference)
- **Model**: `codex/gpt-6-luna` (fresh read-only context per question)
- **Coverage**: 12 questions × 4 boolean assertions = 48 assertions
- **Status**: Prepared before implementation. Red and Green are pending.

This suite measures whether a reader can locate a capability, find the code
that changes its state, and explain how that change is ordered with other
capabilities. **Target** assertions describe the intended ownership. **Invariant**
assertions apply to both revisions. **Check** assertions ask for a concrete
regression scenario and its expected result.

## Luna acceptance procedure

1. After the refactor is ready, pin two read-only source snapshots. Use
   `8c12d7d08` for Red and the exact candidate commit for Green. Record both SHAs,
   the resolved Luna model identifier, and the same tool and reasoning settings.
2. Give Luna one prompt per fresh context. Provide source and living docs from
   the selected snapshot. Keep this suite, its answer key, prior replies, and
   the refactor plan outside the evaluation environment. Use the same prompts
   for both snapshots. A prompt asks for the implementation in the supplied
   snapshot, so Luna can report a split writer or absent boundary with evidence.
3. Score each assertion 0 or 1 against this frozen rubric. A correct claim
   needs a source or contract reference. A Target point also needs the code
   entry point that implements the boundary. Record missing or contradictory
   evidence per assertion. Use the same fixed evidence rules for both snapshots.
4. Compare the Red and Green scores by question, and report remaining ownership
   gaps and any Invariant regression. Record proposed checks separately from
   checks actually executed. Mark an implemented capability as accepted when
   Green locates its write owner, preserves its invariants, and the applicable
   regression checks pass. Keep the prompts and rubric fixed between Red and
   Green.

## Group C — Find the capability owner

### C1: Pairing offer, code and stale expiry
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/architecture/identity-and-trust.md`
- **Source code**: `engine/pairing.go`, `engine/peerauth.go`, `engine/state.go`
- **Prompt**: 旧配对码的到期回调晚到了，新码已经显示。随后用户点取消，另一台设备也正用这个票据完成握手。请找出本地票据、到期状态和会合服务客户端各由谁管理，指出替换和撤回时实际写状态的位置，解释迟到回调与兑换如何处理。给一个能检验新码存续和票据一次性使用的回归检查。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. One pairing-offer owner controls the live offer and code expiry. The rendezvous client selection is a pairing dependency, scoped separately from trust writes.
  2. **Target**. Successful code creation replaces the offer and arms the current expiry. Cancel and successful redemption reach a shared local withdrawal transition.
  3. **Invariant**. Expiry is guarded by the current generation. Backend-scoped proof validation and one-use consumption are ordered under the same state lock. Remote consumption happens after local withdrawal.
  4. **Check**. Create a replacement, exercise the old expiry callback, and then attempt to redeem the replacement twice. The stale callback leaves the replacement active and only one redemption succeeds.

### C2: Candidate retry and device approval
- **Source docs**: `docs/contracts/device-contract.md`, `docs/architecture/identity-and-trust.md`
- **Source code**: `engine/candidates.go`, `engine/pairing.go`, `engine/devices.go`, `internal/store/devices.go`
- **Prompt**: 用户对一个介绍来的离线候选设备点了配对。过一会儿它上线，后台重试连上了。请指出候选请求、重试退避和设备信任各由谁写，说明状态何时从候选变成设备记录、何时获得授权，并给出这条路径的回归检查。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. Candidate onboarding owns the requested-device retry schedule and exposes a single backoff transition. Its rules can be changed without editing pairing-offer expiry or device approval.
  2. **Invariant**. An introduction records a candidate. An explicit request can start or retry a dial. A successful handshake creates or updates a pending device or binding.
  3. **Invariant**. Connection, proof and retry completion confer no trust. Changing trusted or authorized state requires the explicit approval path and its applicable fingerprint and revision checks.
  4. **Check**. Request pairing while the candidate is offline, bring it online, verify retry reaches pending without granting sync authorization, then verify an explicit valid approval grants it.

### C3: Shared online Relay send limit
- **Source docs**: `docs/contracts/hybrid-relay-contract.md`, `docs/architecture/pipeline.md`
- **Source code**: `engine/hedge_send.go`, `engine/relay_continuation.go`, `engine/relay.go`, `engine/content.go`
- **Prompt**: 一台设备同时启动小内容的在线 Relay 兜底和大内容的分块续传。你只想修改它们共用的在线并发上限。请找到两个入口、当前限制和唯一应该修改的准入规则，说明取消或失败后谁归还槽位与内容引用，并给出验证方案。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. The Relay send capability owns the online send counter and its shared admission rule. Hedge and continuation enter through the same limiter.
  2. **Invariant**. The shared online limit is four. The answer identifies the limit and the place that enforces it in the supplied snapshot.
  3. **Invariant**. An admitted send retains its content while using the slot. Completion, cancellation and failure release the reference and slot exactly once. A denied attempt acquires neither.
  4. **Check**. Fill the shared slots using both paths, verify the next send is denied, then cancel one admitted send and verify another can start without leaking references.

### C4: Narrow runtime dependencies from public Options
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/sdk-extension-contract.md`, `docs/architecture/overview.md`
- **Source code**: `engine/options.go`, `engine/engine.go`, `engine/relay.go`, `engine/relay_fleet.go`, `engine/directory.go`, `engine/file_cache.go`, `engine/diagnostics.go`, `engine/trace.go`
- **Prompt**: 你只想更换 Relay 的凭据提供者。现在 Relay、接收文件和诊断分别从哪里获得依赖？请追踪 `RelayAuth`、`StoreReceivedFile` 或 `StoreReceivedDirectory`、`Diagnostics` 或 `Tracer` 三类配置从 SDK 构造入口到使用点的路径，并说明怎样检验旧调用方仍可工作。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. `New` projects public `Options` into narrow dependencies used by the corresponding capabilities. Relay auth, host file storage and diagnostic sinks have separate consumers.
  2. **Invariant**. The answer follows the supplied Relay auth, host storage and diagnostic dependencies to their actual use sites and identifies any remaining reads of the broad options bag.
  3. **Invariant**. The existing SDK constructor, public Go option types and JSON shape remain compatible. Capability-level dependency projection is private.
  4. **Check**. Build existing Go callers and run the mobile binding checks. Verify that injecting one capability's dependency reaches its intended consumer while omitted optional dependencies preserve the existing defaults and cause no extra I/O.

## Group B — Cross-capability invariants

### B1: Apply once across two sources
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/pipeline-contract.md`, `docs/architecture/pipeline.md`
- **Source code**: `engine/clipboard.go`, `engine/history.go`, `engine/receive.go`
- **Prompt**: 自动应用一条收据正在等待宿主写入时，用户又申请把历史项应用到剪贴板。随后 Engine 挂起，旧宿主回报写入成功。请指出两个入口共用哪些状态、哪一步释放收据和槽位、谁释放内容租约，并给出一次回归检查。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. Received and history applications use one clipboard-owned slot and the same version-checked issuance transition. The host performs the OS write.
  2. **Invariant**. Clipboard admission serializes observation and application before taking the Engine state lock. The second source receives `in_use` while the slot is occupied.
  3. **Invariant**. Suspension invalidates the ticket and releases the received pin. The slot stays occupied until the outcome is reported. The host releases its lease explicitly.
  4. **Check**. Race the two sources, suspend the winner, and report old success. Verify conflict and no new baseline, then verify the leased content remains readable until release.

### B2: Callback refresh and revocation acknowledgment
- **Source docs**: `docs/contracts/device-contract.md`, `docs/contracts/sync-backend-contract.md`, `docs/architecture/identity-and-trust.md`
- **Source code**: `engine/devices.go`, `engine/peerauth.go`, `engine/peerproc.go`, `engine/landirect.go`, `engine/relay.go`
- **Prompt**: 用户解除配对后，旧连接还有活动传输，一个后端回调也请求刷新。请找出谁写信任状态、谁持有已确认的后端修订、两种刷新各等到哪一步，以及如何证明迟到回调不会恢复权限。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. Device trust owns persistent binding and revoke changes. Peer publication owns confirmed backend revisions and its refresh scheduler. Session authority owns issued grants and pruning.
  2. **Invariant**. Callback refresh is coalesced and does not wait inline for the backend that issued the callback. Explicit revocation keeps a synchronous barrier.
  3. **Invariant**. Local revocation blocks new authorization. Explicit revocation waits for affected backend confirmation or process reclamation, and applies cancellation to affected paths.
  4. **Check**. Revoke during active P2P, LAN and Relay work, deliver a stale callback, and verify it neither restores grants nor publishes a successful late receive. Verify an unrelated device can continue.

### B3: Stop, Close and the last commit
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/pipeline-contract.md`, `docs/architecture/overview.md`
- **Source code**: `engine/engine.go`, `engine/lifecycle.go`, `engine/receive.go`, `engine/submission.go`, `engine/events.go`
- **Prompt**: 一次接收在准备提交，一次插件调用已经进入 Engine，宿主先调用 `Stop`，随后给 `Close` 一个很短的超时。请指出谁负责准入和后台任务排空，最后一次允许提交由哪个屏障决定，以及这两个方法分别留下或释放哪些资源。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. Lifecycle owns instance admission, cancellation and draining. Each capability owns release of its resources and workers.
  2. **Invariant**. The commit barrier and final state check order work against Stop or suspension. Work invalidated before the last check cannot commit after the barrier.
  3. **Invariant**. Stop leaves storage queryable. Close stops admission, drains admitted calls, and releases subscriptions, plugins, storage and the data directory lock. Caller timeout does not cancel teardown.
  4. **Check**. Block work before publication, stop it, and time out the first Close call. Verify no late commit or new admission, then wait again and verify resource release.

## Group D — Follow the transaction across capabilities

### D1: Publish submission before releasing dispatch
- **Source docs**: `docs/contracts/pipeline-contract.md`, `docs/architecture/pipeline.md`
- **Source code**: `engine/submission.go`, `engine/submission_registry.go`, `engine/backend.go`, `engine/ops.go`
- **Prompt**: 一次本地提交已经开始处理，发送目标也已选好。历史发布后第一个网络发送失败，宿主用同一个 `RequestID` 重试。请指出处理结果、发送进度和发送放行各自在哪里写，说明重试能看到什么，并给出验证发布顺序的测试。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. Submission owns request matching and processing or commit results. Dispatch and operation tracking own actual target delivery outcomes.
  2. **Invariant**. Prepared targets wait while commit and result publication run. The history change, submission result and associated operation reference become visible before prepared sends start.
  3. **Invariant**. A failure after publication leaves committed history intact. Retrying within the idempotency window returns the retained submission result without processing or committing again.
  4. **Check**. Block publication or pause a backend at dispatch, observe that network work waits, then inject a send failure and retry. Verify one history record and a separate failed delivery outcome.

### D2: Receive through competing routes and catch-up
- **Source docs**: `docs/contracts/pipeline-contract.md`, `docs/contracts/sync-backend-contract.md`, `docs/architecture/pipeline.md`
- **Source code**: `engine/peerrecv.go`, `engine/landirect_clip.go`, `engine/relay.go`, `engine/receive.go`, `engine/reconnect_catchup.go`, `engine/reconnect_catchup_state.go`
- **Prompt**: 同一条剪贴板内容在重连后通过两条可用路径抵达，接收方刚复制了一段新内容。请指出哪个组件分配去重声明和收据、在哪一步复核授权并发布、谁判定可否覆盖接收方的新剪贴板。给出能同时验证去重和保留本地剪贴板的检查。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. Route adapters supply authenticated input to shared receive admission. The receive owner claims deduplication and the receipt slot. The catch-up capability owns requests and clipboard checkpoints.
  2. **Invariant**. The final receive commit rechecks applicable authorization and policy with the publication barrier held. Durable successful deduplication and optional history precede exposure of the receipt.
  3. **Invariant**. Automatic catch-up application requires an unchanged local clipboard checkpoint. A changed checkpoint defers automatic application without suppressing an otherwise valid receive.
  4. **Check**. Race compatible routes with the same sender, transfer ID and content view while advancing the local checkpoint. Verify one successful receipt and dedup outcome, and that the new clipboard remains untouched.

### D3: History deletion, leases and shared quota
- **Source docs**: `docs/contracts/history-contract.md`, `docs/contracts/pipeline-contract.md`, `docs/architecture/pipeline.md`
- **Source code**: `engine/content.go`, `engine/history.go`, `engine/file_cache.go`, `engine/history_cleanup.go`
- **Prompt**: 历史、接收收据和宿主租约正在引用同一份内容。删除历史后，宿主仍要读取它，同时有一个新导入需要预留存储。请指出谁写历史清理策略、谁计共享配额、什么时候真正回收，并给出能验证引用和配额的检查。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. History owns eligibility and durable deletion. The content storage capability owns live references and the shared quota calculation across reservations, history and managed cached bytes.
  2. **Invariant**. Deletion hides history and releases its ownership. Independent leases and receipts preserve readability for their own lifetimes. Shared bytes are charged according to ownership, with host-owned referenced files contributing no owned-file charge.
  3. **Invariant**. Reservation, settlement and final reclamation have identifiable state transitions. The last retained reference allows the associated owned payload to be reclaimed.
  4. **Check**. Hold a lease and receipt across history deletion, verify reads and accounting, then release both and verify managed storage can be reclaimed.

### D4: Publish a plugin replacement consistently
- **Source docs**: `docs/contracts/plugin-contract.md`, `docs/contracts/engine-contract.md`, `docs/architecture/pipeline.md`
- **Source code**: `engine/plugin_registry.go`, `engine/plugin_start.go`, `engine/plugin_replace.go`, `engine/state.go`, `engine/plugin_perf.go`
- **Prompt**: 一组外部插件热替换时，有一个进程没启动或宿主拒绝提交安装。请写出运行实例、能力索引、目录锁和生效设置各由谁拥有，什么时候读者可以看到新版，以及插件性能采样依赖哪些实例。给出一项可以发现半发布的回归检查。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. The plugin registry owns live instances, capability indexes and per-instance directory locks. Engine coordinates matching settings and event publication when they change.
  2. **Invariant**. Group replacement prepares all replacements and completes the installation commit before publishing them. Failure restores the previous live configuration or reports recovery failure.
  3. **Target**. Performance sampling consumes plugin and host process information as its own capability. It does not decide plugin activation or replacement.
  4. **Check**. Inject replacement startup or installation-commit failure. Verify readers never see a partially published replacement group, and restored instances can serve the registered capabilities.

### D5: Operation state, subscription and audit notification
- **Source docs**: `docs/contracts/engine-contract.md`, `docs/contracts/local-audit-contract.md`, `docs/architecture/observability.md`
- **Source code**: `engine/ops.go`, `engine/state.go`, `engine/events.go`, `engine/audit.go`, `engine/diagnostics.go`
- **Prompt**: 配对和同步操作同时更新，订阅者来不及消费，审计记录也在高频写入。请找出谁写操作结果、谁分配快照和事件的修订、审计变更通知在哪限频。说明订阅者怎么恢复，并给出验证审计回调失败也不影响业务结果的检查。请依据当前快照中的仓库源码与活文档作答，列出实际读取的路径和关键行。
- **Assertions**:
  1. **Target**. The operation table tracks shared operation status. Snapshot and event publication owns the observable revision and subscription registration boundary.
  2. **Invariant**. The initial snapshot and subscription registration are atomic. Later events have higher revisions. Overflow returns `resync_required` and requires a new snapshot.
  3. **Target**. Audit notification throttling has one owner on the audit adapter or publication path. It keeps the existing 150 ms gate and stays independent of the durable business result.
  4. **Check**. Force a slow subscription and an audit write or notification failure during an operation. Verify resynchronization and that the business outcome still succeeds or fails on its own merits.
