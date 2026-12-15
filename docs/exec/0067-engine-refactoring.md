# 0067 execution plan — Engine refactoring

- Status — In progress. See the step receipts below for verified scope and remaining checks.
- Review baseline — `dd6f1bba46403329d2e23af04751cb705ebc63a4` on `engine-public-contracts`, 2026-12-15.
- Scope — Follow-up work on Engine internals after the public data contracts were consolidated. This plan leaves the completed 0067 decision and the public contracts intact.
- Primary outcome — Receive can install content without importing Submission or reaching through Delivery to manage shared connections. A change to a common history commit rule belongs in History.

## Execution rules

Work in order. Keep the Engine runnable after each step. Record the starting commit before editing Engine code. If it differs from the review baseline, recheck the affected call paths and record the difference. Use that starting commit for the cumulative architecture check. Record each step's parent separately for before/after measurements.

Use the [ownership map](../architecture/overview.md#engine-state-ownership), [pipeline](../architecture/pipeline.md), [Engine contract](../contracts/engine-contract.md), [commit rules](../contracts/pipeline-contract.md), [history contract](../contracts/history-contract.md) and [sync backend contract](../contracts/sync-backend-contract.md) as acceptance criteria. Preserve SDK signatures, named types, wire formats, persisted data and host behavior. If a public change becomes necessary, stop that change and present a reproduction, affected clauses and proposed behavior for approval.

Before each step, identify failure modes and run the relevant existing end-to-end scenario on the parent. Where coverage is missing, add the smallest reproducible end-to-end scenario before changing production code. Reuse existing owners first. Do not introduce a general workflow framework, callback registry, migration path or parallel implementation. Keep the first failure and its artifacts. Diagnose it before a bounded rerun. A skipped case remains unverified.

## Ordered work

### 1. Remove unused internal declarations

- [ ] Search the full repository, including tests, build tags, interface assertions and generated consumers. Recheck these six candidates.

| Location under `engine/internal/` | Candidate | Existing path to verify |
| --- | --- | --- |
| `delivery/service.go` | `Service.SetInbound` | `NewService` receives `cfg.Inbound` |
| `delivery/relay_fleet.go` | `RelayFleet.ConfigureHooks` | `NewRelayFleet` receives `cfg.Hooks` |
| `clipboard/service.go` | `Service.SetReceipts` | `NewService` receives `cfg.Receipts` |
| `clipboard/service.go` | `Service.CurrentWrite` | Check state readers and interface users |
| `history/retention.go` | `DefaultCleanup` | `policy.DefaultHistoryCleanup` |
| `events/stream.go` | `ErrTooManySubscriptions` | Subscription admission returns `CodeResourceExhausted` |

- [ ] Delete only confirmed unused declarations. Record any surviving consumer. Build both configurations and verify a node can start, subscribe, receive and close. Check subscription exhaustion still returns the same public error.

### 2. Remove the redundant subscription snapshot copy

- [ ] In `engine/engine.go`, read the immutable Engine instance ID directly when constructing `Subscription`. Keep snapshot capture and reader registration atomic under the publication lock.
- [ ] Keep `cloneState` in `engine/types.go` for every public snapshot read. Preserve per-reader event object isolation and overflow recovery.
- [ ] Compare subscription creation separately from the first public snapshot read. Confirm the internal ID lookup invokes no clone. Mutate one returned snapshot, read again and verify independent nested values. Publish during subscription and verify no missing revision.

### 3. Batch device and binding reads

- [ ] Trace `devices.Service.ListDevices` into `internal/store/devices.go`. Replace the per-device binding query with ordered batch reads in one consistent read transaction. Close the first cursor before the second query. Keep single-device lookup independent.
- [ ] Preserve device and binding order, revoked-device filtering, empty binding representation, compatibility and live link projection. Reuse existing scanners. Keep the event registration boundary intact.
- [ ] Compare 0, 1, 10 and 100 devices, including multiple bindings and devices without bindings. Count only device and binding SELECTs. Reduce the current 1 + N pattern to at most two. Compare projected SDK results, concurrent changes and publication lock duration.

### 4. Reuse selected-part metadata during dispatch

- [ ] In `delivery/service.go` and `delivery/send_set.go`, derive `PolicyParts(set.Parts)` once per nonempty selected set in `offerBackend`. Reuse it for automatic limits, cross-network checks and total limits.
- [ ] Preserve early exits, check order and error dispositions. Keep the original input projection separate from each backend's selected set. Retain policy rechecks before publication and transfer. Do not cache across backends or submissions.
- [ ] Compare automatic and explicit sends below, at and above the thresholds. Include mixed files, directories, original images and two backends selecting different parts. Record projections per selected set and allocations per submission. Verify disabled or absent plugins add no work.

### 5. Specialize the operation index

- [ ] In `operations/index.go` and `operations/types.go`, confirm all production users share `api.RequestID`, `api.OperationID`, `SubmissionEntry` and `Operation`. Remove redundant type parameters from the index, its helpers and callers. Adapt existing generic fixtures to the production types.
- [ ] Keep distinct pairing, send and receive records behind the existing record behavior. Keep the index passive. Preserve unpublished sends, independent retention clocks, active capacity and request collision checks.
- [ ] Replay identical and conflicting requests. Expire the result first, then repeat with the operation expiring first. Fill capacity with active records and verify no active eviction. Verify pairing cannot persist a change after capacity admission fails. Record returned IDs, phases and error codes using synthetic fixtures.

### 6. Consolidate history commit and post-commit work

- [ ] Trace `submission/service.go`, `submission/pipeline.go`, `receive/install.go` and `receive/landirect.go` into `history/prepare.go` and `history/records.go`. Record the lock order, transaction contents, content ownership and event order for each path before moving code.
- [ ] Start with a local persisted submission. Move shared history preparation, retention, commit and history event construction into existing History owners. Use history inputs without importing Submission or Receive. Then switch ordinary receive and LAN Direct. Remove forwarding methods once both callers use History.
- [ ] Consolidate eviction accounting, enrichment and committed notifications where ordering agrees. Keep external callbacks outside publication locks. Preserve the audit position, cue eligibility and dispatch or receipt publication in the owning path.

| Path | Required outcome |
| --- | --- |
| Local persist | Publish history and the submission result consistently before any backend starts. A later dispatch failure leaves the local record intact. |
| Ordinary persistent receive | Select the receipt slot before commit. Commit history, evictions, revision, deduplication and applicable sequence together. Install the receipt only after success. Preserve blob ownership transfer. |
| Temporary receive | Commit deduplication and applicable sequence without creating history, enrichment or a history event. |
| LAN Direct | Recheck route, policy and trust before commit. Reject a nonpersistent import. Preserve file references and seal the successful route. |

- [ ] Inject cancellation before and after commit, storage failure and capacity pressure. Verify rollback preserves the previous receipt. Compare ordered event traces and final database state. Each successful insert triggers common effects once. Failed inserts trigger none.

### 7. Separate content processing from local submission

- [ ] Trace `submission.ProcessedContent`, `ProcessContent`, `ImportContentUnadmitted`, cue evaluation and the remaining `receive.Service.sub` calls. Reuse plugin processing and content import capabilities. Keep dispatch preparation, send sequence and reconnect state with their actual owners.
- [ ] Share only the fields required by capture and receive. Preserve processor order, origin, policy defaults, audit records, cancellation and exactly one release of each working reference. Keep host clipboard writes and echo suppression in Clipboard.
- [ ] Remove `SetSubmission`, the receive-side service field and its configuration once no caller needs them. Verify Receive has no direct Submission import or equivalent forwarding adapter. Check transitive paths through Clipboard separately.
- [ ] Exercise local capture, explicit submission, plugin action, remote receipt and LAN import with plugins enabled, disabled and absent. Compare persistence, tags, cue suppression, audit order and lease release. Verify a received clipboard write does not trigger a new send.

### 8. Move shared connection management to Transport

- [ ] Inventory every Receive use of Delivery, including `relay_service.go`, `hedge.go`, `peer_recv.go` and `landirect.go`. Classify each use as a transport fact, authorization decision, receipt outcome or outbound retry decision.
- [ ] Start with a relay receive and acknowledgement through the existing `transport/relay` fleet. Then move peer link access, competing route notices and shared LAN access to their existing owners. Keep transport resource lifetime and stale mailbox checks together.
- [ ] Delivery retains target selection, scheduling, retries and final send results. Receive decides installation and acknowledgement meaning. Devices and Policy retain trust and authorization rules. Remove `SetDelivery` and access to the full Delivery service when the last use disappears. Do not hide the same dependency behind a matching interface.
- [ ] Exercise direct delivery, relay fallback, simultaneous arrivals, mailbox replacement, revocation, cancellation and LAN transfer. Verify one installation per transfer, no stale acknowledgement, preserved final outcomes and no duplicate retry after confirmation. Retain the distinction between remote receipt and host clipboard application.

### 9. Simplify lifecycle coordination

- [ ] Map each `runtime.ControllerHooks` field in `runtime/controller.go` to its owner, lock requirements and shutdown phase in `engine/engine.go`. Use the current 33 function fields as an inventory only.
- [ ] Group related transitions within Transport, History, Clipboard and Plugins. Keep cross-owner ordering explicit in Runtime. Preserve admission closure, generation invalidation, cancellation, commit draining, worker waits, storage closure and profile lock release. Remove obsolete hooks and assembly closures.
- [ ] Run pause, suspend/resume, stop/start and close separately during processing, transfer and commit. Verify pause keeps sessions, suspension retires the running generation, stopped queries work, repeated close returns the same result and another Engine can reopen the profile after close. Check failed startup releases acquired resources.

## Reproduction and evidence

Run from the repository root on macOS. Set `BASE` once before the first Engine edit. Retain the value across steps. Use a fresh output directory for each run. The relay fixture creates its own result file and refuses an existing path.

```sh
export TMPDIR=/private/tmp
BASE=$(git rev-parse HEAD)
OUT=$(mktemp -d "$TMPDIR/engine-0067.XXXXXX")
printf '%s\n' "$BASE" > "$OUT/base"
go version > "$OUT/go-version"
git status --short > "$OUT/worktree"
go build ./engine/...
go build -tags unic_e2e ./engine/...
go test -race -count=1 -json ./engine/... > "$OUT/engine.jsonl"
UNIC_0042_E2E_RESULTS="$OUT/relay-results" go test -race -count=1 -json ./engine -run '^TestPhase1EngineE2E$' > "$OUT/relay.jsonl"
```

Run the following on a host with a private LAN interface for steps 6–9. Confirm the named tests executed in the JSON output.

```sh
UNIC_LAN_E2E=1 go test -race -count=1 -json ./engine -run '^TestLANDirect(FilePolicy|ExplicitFiles)EndToEnd$' > "$OUT/lan.jsonl"
```

Use existing scenarios as starting points. Supplement missing coverage before implementation. A passing package alone does not establish every acceptance condition.

| Steps | Existing checks in `engine/` |
| --- | --- |
| 1–3 | `TestDeviceContractSnapshotsE2E`, `TestSnapshotsAreIndependent`, `TestSubscriptionContinuesFromSnapshot`, `TestSlowSubscriberMustResync` |
| 4–5 | `TestPolicyAutoFileThresholdDrill`, `TestSamePeerOnTwoBackendsKeepsTargetsApart`, `TestOperationWaitsForLateRegistrations` |
| 6–7 | `TestSubmissionPublicationAndEvents`, `TestSubmissionPublishesBeforeBackendStarts`, `TestFailedReceivePreservesPreviousReceipt`, `TestClipboardEchoE2E` |
| 8–9 | `TestConcurrentDuplicateArrivalsAcrossBackends`, `TestRelayReceiveBufferE2E`, `TestSuspendDropsConnectionsAndResumeReconnects`, `TestStopExternalPluginLiveAndRestart` |

For performance comparisons, use identical synthetic inputs, Go version, build flags and hardware. Measure without the race detector. Record the measurement command, sample count, allocations, bytes per operation and latency distribution. Separate SQL counts, lock duration and allocation counts. Do not infer speedups from removed lines or static checks.

For each step, attach a sanitized receipt with parent and candidate SHA or diff digest, changed owners, removed dependencies, scenario inputs, command exit codes, pass/fail/skip counts and artifact checksums. Use synthetic identifiers. Exclude addresses, tickets, credentials and clipboard bodies. Record outstanding cases explicitly. Revert only the isolated step if an invariant fails. Preserve the failing evidence and resolve the failure before advancing.

## Completion gate

- [ ] Run `make arch-check BASE="$BASE"` against the recorded implementation base. Compare separately with the target merge base for a full branch review. Fix new A03 findings. Explain retained A04–A06 mappings, delegates and copies separately from existing findings.
- [ ] Run `TMPDIR=/private/tmp go test -race -count=1 ./...` and `UNIC_E2E=1 go test -count=1 -v ./e2e/cli`. Review skipped and gated scenarios separately.
- [ ] Demonstrate that a history retention rule, a transport route change and a lifecycle cleanup change each have one primary owner. Compare the actual call paths and files touched. Count complexity, reliability, performance and maintenance outcomes separately.
- [ ] Update living architecture pages as ownership changes land. Follow the [verification workflow](../architecture/README.md#verification), record `Docs-Verified` and run `go run ./tools/docscheck`. Mark each step complete only with its receipt.

## Step receipts

Each entry identifies the parent of the implementing commit. Checkboxes above describe the target. Use the receipts for actual coverage.

### Step 1 (parent `dd6f1bba4`)

All six candidates had only declarations in repository Go files. Removed them and the unused policy import. Both Engine builds passed. Lifecycle, ClipboardEchoE2E and SubscriptionCloseAndLimits passed with the race detector, including the seventeenth subscription and slot reuse.

### Step 2 (parent `c54b05854`)

The Engine now supplies its immutable ID directly. Seven race-enabled subscription and device checks passed. The pre-change benchmark fixture measures subscribe and close without the first public Snapshot. Run `go test ./engine -run "^$" -bench BenchmarkSubscribeDevices -benchtime=100x -count=3`. With 100 devices the median changed from 9,229 to 9,158 allocations and from 491,348 to 457,785 bytes per operation. Median time was 1.75 vs 1.89 ms. No latency improvement claimed.

### Step 3 (parent `fb821df80`)

Device and binding reads now share a transaction. The list path executes one SELECT for zero devices and two otherwise by inspection. The store and Engine race checks matching Device, Binding, Subscribe, Subscription, Snapshot or TrustSurvivesRestart passed. The same 100-device benchmark recorded 4,426 allocations, 298,151 bytes and 0.467 ms per operation (medians). Lock duration was not measured separately.

### Step 4 (parent `691823cc5`)

One selected-set projection now serves all three ordered limit checks. Eight race-enabled backend, policy and operation checks passed. A local one-backend submit probe (3 x 100 calls) showed 203–211 allocations before and 191–552 after under concurrent load. It cannot establish a net allocation or latency improvement.

### Step 5 (parent `18eced106`)

Removed the four type parameters and updated the existing fixtures to the production ID and projection types. The operation index, capacity, retained failures, independent expiry, late registration and approval checks passed with the race detector on parent and candidate. The unic_e2e build passed.

### Step 6 (parent `016ba31e1`)

History now owns preparation, retention, normalized tags, change events, enrichment and committed observers. The callers retain the commit barrier, history visibility and writer locks, then the runtime lock. Temporary receive still skips the writer and LAN Direct audits after eviction accounting. Thirteen race-enabled checks passed before and after, including both private-LAN cases, pressure, discard, publication, cue suppression and temporary ownership.

### Step 7 (parent `a170a81c3`)

Receive no longer imports Submission or uses SetSubmission. It uses the shared plugin pipeline, Content and History. Clipboard still depends on Submission for local observations and restored sends. Moved existing processor fixtures with the implementation. Pipeline, Cue, Action, echo, temporary receipt, failed receive and both LAN Direct checks passed under the race detector before and after.

### Step 8 (parent `def8c6017`)

Receive uses transport links for path evidence, acknowledgements and hedge notices, Devices for session authority and the originating LAN coordinator for policy checks. Relay owns fleet replacement and stale mailbox admission. Delivery keeps retries and results. The first dependency check caught a reverse edge to Devices. Moving the receive source contract to Devices and injecting the relay settings snapshot fixed it. The checker now rejects direct Receive imports of Delivery and Submission on the candidate. Checker tests, both build tags, internal race checks and 13 race-enabled Engine scenarios passed, including fallback, duplicate arrivals, revocation, discard, real process introductions and both LAN cases. Same-origin stale mailbox rejection was inspected, without a dedicated fault injection.
