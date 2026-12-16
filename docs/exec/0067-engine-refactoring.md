# 0067 execution plan — Engine refactoring

- Status — All nine implementation steps are committed locally. Unchecked items identify remaining acceptance coverage.
- Review baseline — `dd6f1bba46403329d2e23af04751cb705ebc63a4` on `engine-public-contracts`, 2026-12-15.
- Scope — Follow-up work on Engine internals after the public data contracts were consolidated. This plan leaves the completed 0067 decision and the public contracts intact.
- Primary outcome — Receive can install content without importing Submission or reaching through Delivery to manage shared connections. A change to a common history commit rule belongs in History.

## Execution rules

Work in order. Keep the Engine runnable after each step. Record the starting commit before editing Engine code. If it differs from the review baseline, recheck the affected call paths and record the difference. Use that starting commit for the cumulative architecture check. Record each step's parent separately for before/after measurements.

Use the [ownership map](../architecture/overview.md#engine-state-ownership), [pipeline](../architecture/pipeline.md), [Engine contract](../contracts/engine-contract.md), [commit rules](../contracts/pipeline-contract.md), [history contract](../contracts/history-contract.md) and [sync backend contract](../contracts/sync-backend-contract.md) as acceptance criteria. Preserve SDK signatures, named types, wire formats, persisted data and host behavior. If a public change becomes necessary, stop that change and present a reproduction, affected clauses and proposed behavior for approval.

Before each step, identify failure modes and run the relevant existing end-to-end scenario on the parent. Where coverage is missing, add the smallest reproducible end-to-end scenario before changing production code. Reuse existing owners first. Do not introduce a general workflow framework, callback registry, migration path or parallel implementation. Keep the first failure and its artifacts. Diagnose it before a bounded rerun. A skipped case remains unverified.

## Ordered work

### 1. Remove unused internal declarations

- [x] Search the full repository, including tests, build tags, interface assertions and generated consumers. Recheck these six candidates.

| Location under `engine/internal/` | Candidate | Existing path to verify |
| --- | --- | --- |
| `delivery/service.go` | `Service.SetInbound` | `NewService` receives `cfg.Inbound` |
| `delivery/relay_fleet.go` | `RelayFleet.ConfigureHooks` | `NewRelayFleet` receives `cfg.Hooks` |
| `clipboard/service.go` | `Service.SetReceipts` | `NewService` receives `cfg.Receipts` |
| `clipboard/service.go` | `Service.CurrentWrite` | Check state readers and interface users |
| `history/retention.go` | `DefaultCleanup` | `policy.DefaultHistoryCleanup` |
| `events/stream.go` | `ErrTooManySubscriptions` | Subscription admission returns `CodeResourceExhausted` |

- [x] Delete only confirmed unused declarations. Record any surviving consumer. Build both configurations and verify a node can start, subscribe, receive and close. Check subscription exhaustion still returns the same public error.

### 2. Remove the redundant subscription snapshot copy

- [x] In `engine/engine.go`, read the immutable Engine instance ID directly when constructing `Subscription`. Keep snapshot capture and reader registration atomic under the publication lock.
- [x] Keep `cloneState` in `engine/types.go` for every public snapshot read. Preserve per-reader event object isolation and overflow recovery.
- [x] Compare subscription creation separately from the first public snapshot read. Confirm the internal ID lookup invokes no clone. Mutate one returned snapshot, read again and verify independent nested values. Publish during subscription and verify no missing revision.

### 3. Batch device and binding reads

- [x] Trace `devices.Service.ListDevices` into `internal/store/devices.go`. Replace the per-device binding query with ordered batch reads in one consistent read transaction. Close the first cursor before the second query. Keep single-device lookup independent.
- [x] Preserve device and binding order, revoked-device filtering, empty binding representation, compatibility and live link projection. Reuse existing scanners. Keep the event registration boundary intact.
- [ ] Compare 0, 1, 10 and 100 devices, including multiple bindings and devices without bindings. Count only device and binding SELECTs. Reduce the current 1 + N pattern to at most two. Compare projected SDK results, concurrent changes and publication lock duration.

### 4. Reuse selected-part metadata during dispatch

- [x] In `delivery/service.go` and `delivery/send_set.go`, derive `PolicyParts(set.Parts)` once per nonempty selected set in `offerBackend`. Reuse it for automatic limits, cross-network checks and total limits.
- [x] Preserve early exits, check order and error dispositions. Keep the original input projection separate from each backend's selected set. Retain policy rechecks before publication and transfer. Do not cache across backends or submissions.
- [ ] Compare automatic and explicit sends below, at and above the thresholds. Include mixed files, directories, original images and two backends selecting different parts. Record projections per selected set and allocations per submission. Verify disabled or absent plugins add no work.

### 5. Specialize the operation index

- [x] In `operations/index.go` and `operations/types.go`, confirm all production users share `api.RequestID`, `api.OperationID`, `SubmissionEntry` and `Operation`. Remove redundant type parameters from the index, its helpers and callers. Adapt existing generic fixtures to the production types.
- [x] Keep distinct pairing, send and receive records behind the existing record behavior. Keep the index passive. Preserve unpublished sends, independent retention clocks, active capacity and request collision checks.
- [ ] Replay identical and conflicting requests. Expire the result first, then repeat with the operation expiring first. Fill capacity with active records and verify no active eviction. Verify pairing cannot persist a change after capacity admission fails. Record returned IDs, phases and error codes using synthetic fixtures.

### 6. Consolidate history commit and post-commit work

- [x] Trace `submission/service.go`, `submission/pipeline.go`, `receive/install.go` and `receive/landirect.go` into `history/prepare.go` and `history/records.go`. Record the lock order, transaction contents, content ownership and event order for each path before moving code.
- [x] Start with a local persisted submission. Move shared history preparation, retention, commit and history event construction into existing History owners. Use history inputs without importing Submission or Receive. Then switch ordinary receive and LAN Direct. Remove forwarding methods once both callers use History.
- [x] Consolidate eviction accounting, enrichment and committed notifications where ordering agrees. Keep external callbacks outside publication locks. Preserve the audit position, cue eligibility and dispatch or receipt publication in the owning path.

| Path | Required outcome |
| --- | --- |
| Local persist | Publish history and the submission result consistently before any backend starts. A later dispatch failure leaves the local record intact. |
| Ordinary persistent receive | Select the receipt slot before commit. Commit history, evictions, revision, deduplication and applicable sequence together. Install the receipt only after success. Preserve blob ownership transfer. |
| Temporary receive | Commit deduplication and applicable sequence without creating history, enrichment or a history event. |
| LAN Direct | Recheck route, policy and trust before commit. Reject a nonpersistent import. Preserve file references and seal the successful route. |

- [ ] Inject cancellation before and after commit, storage failure and capacity pressure. Verify rollback preserves the previous receipt. Compare ordered event traces and final database state. Each successful insert triggers common effects once. Failed inserts trigger none.

### 7. Separate content processing from local submission

- [x] Trace `submission.ProcessedContent`, `ProcessContent`, `ImportContentUnadmitted`, cue evaluation and the remaining `receive.Service.sub` calls. Reuse plugin processing and content import capabilities. Keep dispatch preparation, send sequence and reconnect state with their actual owners.
- [x] Share only the fields required by capture and receive. Preserve processor order, origin, policy defaults, audit records, cancellation and exactly one release of each working reference. Keep host clipboard writes and echo suppression in Clipboard.
- [x] Remove `SetSubmission`, the receive-side service field and its configuration once no caller needs them. Verify Receive has no direct Submission import or equivalent forwarding adapter. Check transitive paths through Clipboard separately.
- [ ] Exercise local capture, explicit submission, plugin action, remote receipt and LAN import with plugins enabled, disabled and absent. Compare persistence, tags, cue suppression, audit order and lease release. Verify a received clipboard write does not trigger a new send.

### 8. Move shared connection management to Transport

- [x] Inventory every Receive use of Delivery, including `relay_service.go`, `hedge.go`, `peer_recv.go` and `landirect.go`. Classify each use as a transport fact, authorization decision, receipt outcome or outbound retry decision.
- [x] Start with a relay receive and acknowledgement through the existing `transport/relay` fleet. Then move peer link access, competing route notices and shared LAN access to their existing owners. Keep transport resource lifetime and stale mailbox checks together.
- [x] Delivery retains target selection, scheduling, retries and final send results. Receive decides installation and acknowledgement meaning. Devices and Policy retain trust and authorization rules. Remove `SetDelivery` and access to the full Delivery service when the last use disappears. Do not hide the same dependency behind a matching interface.
- [ ] Exercise direct delivery, relay fallback, simultaneous arrivals, mailbox replacement, revocation, cancellation and LAN transfer. Verify one installation per transfer, no stale acknowledgement, preserved final outcomes and no duplicate retry after confirmation. Retain the distinction between remote receipt and host clipboard application.

### 9. Simplify lifecycle coordination

- [x] Map each `runtime.ControllerHooks` field in `runtime/controller.go` to its owner, lock requirements and shutdown phase in `engine/engine.go`. Use the current 33 function fields as an inventory only.
- [x] Group related transitions within Transport, History, Clipboard and Plugins. Keep cross-owner ordering explicit in Runtime. Preserve admission closure, generation invalidation, cancellation, commit draining, worker waits, storage closure and profile lock release. Remove obsolete hooks and assembly closures.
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

- [x] Run `make arch-check BASE="$BASE"` against the recorded implementation base. Compare separately with the target merge base for a full branch review. Fix new A03 findings. Explain retained A04–A06 mappings, delegates and copies separately from existing findings.
- [ ] Run `TMPDIR=/private/tmp go test -race -count=1 ./...` and `UNIC_E2E=1 go test -count=1 -v ./e2e/cli`. Review skipped and gated scenarios separately.
- [x] Demonstrate that a history retention rule, a transport route change and a lifecycle cleanup change each have one primary owner. Compare the actual call paths and files touched. Count complexity, reliability, performance and maintenance outcomes separately.
- [x] Update living architecture pages as ownership changes land. Follow the [verification workflow](../architecture/README.md#verification), record `Docs-Verified` and run `go run ./tools/docscheck`. Mark each step complete only with its receipt.

## Step receipts

Each entry identifies the parent of the implementing commit. An unchecked composite item still lacks one or more measurements or scenarios.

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

### Step 9 (parent `3e065d6f9`)

Runtime takes the existing owners directly. Only the sync setting read, offer timer stop and content close remain individual function fields. These operations occur at distinct points. The same 27 Engine cases and four Runtime cases passed with the race detector on the parent and candidate. They include suspension during startup, a late processor result, waiting and running sends, LAN transfer, expiry, observer shutdown, stopped queries, repeated close and profile reuse. A stopped Engine rejects another Start. Resumption and reopening a profile are separate scenarios.

| Phase | Ordering and ownership |
| --- | --- |
| Start | Check peer generation support and sync policy under the runtime lock. Start enrichment, reconcile LAN, sync peers and reconcile relay after unlocking. Publish lifecycle and schedule History, LAN and Devices timers under lock. Notify plugins outside the lock. |
| Suspend | Invalidate Clipboard applications and observations, defer Receive catch-up and publish runtime state under lock. Retire the generation, reset echoes and stop LAN under lock. Cancel, drain commits, stop relay and stop enrichment outside it. Emit cancelled applications after unlocking. |
| Stop | Close mutation admission, invalidate applications and publish lifecycle. Retire the run and wait for workers before stopping offers, inbox and periodic timers under lock. Sync peers outside the lock before publishing stopped state. |
| Close | Notify plugins, drain calls and take the plugin change lock. Close events, retire inbox state and stop timers under the runtime lock. Stop sampling, close plugins and content, remove staging, then close the recorder and store. Detach closed plugins and release their directories under lock. Release the profile last. |

### Results and limitations

- **Ownership.** A retention change shared by local submissions, ordinary receipts and LAN imports goes through `history/prepare.go` and the retention rules in History. Shared path selection lives in `transport/links.go` for both send audit and inbound evidence. A change in sweep cancellation belongs to `history/cleanup_service.go`. Runtime owns when to stop the sweep.
- **Complexity.** For the implementation base and the final tree, enginecheck counted 193 → 197 Engine files, 2,042 → 2,035 functions, 6,383 → 6,371 decisions and 7,076 → 7,065 cognitive points. The SDK root alone increased from 88 to 96 decisions and 109 to 113 points. Relay admission and the settings snapshot now sit at that boundary. The metrics include this cost.
- **Compatibility.** Both tags passed against `dd6f1bba4`. No new A03–A06 findings. The only retained finding was A05 for `perfBootElapsed`. The production delegate keeps fixture clock controls in the `unic_e2e` build. The full branch check against the local `origin/main` merge base `4d08513ec` exited 2 at `SubmitRequest`. The pre-0067 checker on the pre-0067 tree reproduced the same difference. This work leaves the earlier contract rewrite unchanged.
- **Coverage limits.** The scenarios do not establish every threshold and plugin combination, all expiry permutations with recorded IDs, every fault point around commit, same-origin mailbox replacement or every lifecycle transition during each workload. No claim is made about time spent holding the publication lock.

### Subscription measurements

Go 1.27.4 on Apple M4, darwin/arm64. Each cell shows median allocations, median bytes and the range of three 100-iteration sample means in microseconds. The pre-change run used the same benchmark via a Go overlay.

| Devices | Before step 2 | After step 2 | After step 3 |
| ---: | ---: | ---: | ---: |
| 0 | 78 / 12,484 / 18.0–24.2 | 74 / 12,261 / 20.6–31.1 | 88 / 13,314 / 22.9–24.1 |
| 1 | 149 / 15,498 / 40.1–83.0 | 143 / 15,063 / 38.3–70.3 | 159 / 15,907 / 46.9–54.8 |
| 10 | 978 / 59,901 / 211.6–218.4 | 967 / 56,543 / 208.7–213.3 | 554 / 43,174 / 115.3–131.5 |
| 100 | 9,229 / 491,348 / 1735.7–2005.1 | 9,158 / 457,785 / 1805.8–1905.2 | 4,426 / 298,151 / 458.0–527.4 |

### Local test receipts

Counts cover top-level tests in the named race runs, excluding subtests and packages without tests. Each listed command exited 0. SHA-256 prefixes identify the original JSON streams, which stay outside the repository. The final source digest covers the step 9 Go diff against its parent using `git diff --no-color HEAD -- engine` before committing.

| Step | Candidate or source digest | Passed / failed / skipped | JSON SHA-256 prefix |
| --- | --- | --- | --- |
| 1 | `c54b05854852f038` | 3 / 0 / 0 | `351d98994d321339` |
| 2 | `fb821df807a8436c` | 7 / 0 / 0 | `3e92e4f4eb7b38a7` |
| 3 | `691823cc511f6bf2` | 29 / 0 / 0 | `86d423a708215749` |
| 4 | `18eced106da7fe88` | 8 / 0 / 0 | `11227b8016487699` |
| 5 | `016ba31e181a17d7` | 6 / 0 / 0 | `f6fa7a56e0f47f21` |
| 6 | `a170a81c3f6f9f01` | 13 / 0 / 0 | `be0f17cfad31e369` |
| 7 | `def8c601729749e0` | 29 / 0 / 0 | `5ee0028ea4e32edb` |
| 8 | `3e065d6f93449570` | 13 / 0 / 0 | `bf03e062bb139acf` |
| 8 | `3e065d6f93449570` | 37 / 0 / 0 | `fe2efbc5dcf50a83` |
| 9 | `677fd8058a37b9a0` | 27 / 0 / 0 | `5cff77c3a44d639f` |
| 9 | `677fd8058a37b9a0` | 4 / 0 / 0 | `be10d6eea6183627` |

### Cross-checks

The final race-enabled `TestPhase1EngineE2E` run passed in 62.2 seconds with its own fresh result file. Phase 1 worker integration requires a separate worker fixture. The two LAN scenarios ran with opt-in enabled in the step 9 selection.

The initial CLI run retained failures. A bounded comparison used the unmodified `dd6f1bba4` sources and the candidate. The eight script cases ran with `-parallel 2`. The lifecycle and logging cases used the same scenario IDs. The archive lacked Git metadata for the observability harness, so that baseline was measured in a detached worktree at the same commit.

| CLI group | Reproduction on both trees |
| --- | --- |
| `TestCLI` | `plugin-sensitive-blocks-sync`, `service-replaced-mid-submit`, `clipboard-source-metadata`, `send-skips-offline-target`, `directory-receive-race`, `file-size-policy` and `warm-send` failed at the same script assertions. |
| `TestCLI/cold-start-send-response-lost` | The first candidate run reached line 26 after the send had exited. In the comparison both trees reached line 30 and matched the history pattern twice. The initial timing difference remains unexplained. |
| `TestServiceLifecycle` | C02, C03 and C27 failed at lines 381, 402 and 805 on both trees. |
| `TestObservability` | The local retention assertion failed at line 238 on both trees. |

The plugin installation case also failed at line 404 on both trees. The temporary service analytics case timed out at line 758 on both trees. The comparisons establish reproducibility of these failures. They do not establish a green CLI suite or resolve the underlying issues.

### Repository gate

The full race run (`go test -race -count=1 -timeout 20m -json ./...`) exited 1. It recorded 1,099 passed, 100 skipped and one failed top-level test. All Engine packages passed. The root Engine package recorded 297 passes and eight opt-in skips. Worker, route-latency and separate Phase 2 fixtures remain outside this result.

Two macOS benchmark checks waited over six minutes on their own `/usr/bin/footprint` children. Those two probes were terminated. `TestDarwinSelfSampleAndAttributionParsing` then failed on missing attribution and `TestCLIDoctorJSON` returned with fallback diagnostics. Neither check provides complete native attribution evidence. No benchmark code or thresholds changed.

The CLI process reached Go's ten-minute timeout during `TestRelayReceiveBufferProcessesE2E`. The first run was retained. The interrupted test and the 24 remaining top-level tests resumed with `-timeout 20m`. Both the interrupted test and `TestRelayCrossRouteOrderingProcessesE2E` passed on continuation.

The continuation reproduced four more failures on both `dd6f1bba4` and the candidate. `TestSendFaults/target-fails-mid-body` returned exit 0 instead of 4 at line 51. The sync byte counter, partial-body and multipart assertions timed out at lines 194 and 466 of `sync_observability_e2e_test.go` and line 99 of `sync_payload_observability_e2e_test.go`.

`TestSyncObservabilityResources` initially lacked `UNIC_SYNC_BASELINE_DAEMON`. A separate run used the prescribed unmodified `edad4381` daemon and matching candidate build flags. That daemon rejected the harness keys `telemetry.traces` and `telemetry.traces.enabled` before measurement. The harness consumed the exit in its startup check and blocked waiting for it again during cleanup. The blocked runner was stopped. The comparison produced no usable resource data.

Both CLI commands exited 1. Their 62 distinct top-level results comprise 43 passes, 10 failures and nine skips. Nine failing groups also failed before step 1. The resource comparison was blocked by the historical fixture. External worker, native clipboard and separately gated tests are outside this evidence. The repository and CLI gates remain open.

| Run | Top-level passed / failed / skipped | JSON SHA-256 prefix |
| --- | --- | --- |
| Repository race | 1099 / 1 / 100 | `109a3a52030eb5cc` |
| CLI before timeout | 26 / 5 / 6 | `c8407c472bcaa53c` |
| CLI continuation | 17 / 5 / 3 | `0193915877c37dda` |
| Final cross-process relay | 1 / 0 / 0 | `b2587910b494b63a` |
