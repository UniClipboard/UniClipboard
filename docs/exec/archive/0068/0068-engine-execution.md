# 0068 execution plan — Engine submission, delivery and publication

- Status — Archived on 2026-12-15 after implementation. CLI acceptance remains open. Checkboxes track implementation separately from exit evidence.
- Reviewed source — `engine-public-contracts` at `e637df662bf228b2e091495181b2fbbcd1ee0cf2` on 2026-12-15.
- Scope — Decision 0068. Go SDK source compatibility is outside the design constraints. Preserve local service messages, mobile JSON, plugin RPC, peer wire formats, persisted data and user-visible outcomes.
- Outcome — One explicit commit path, one owner for each policy decision and less work under the runtime lock. Each stage leaves a runnable Engine and its callers.

## Execution rules

1. Record the actual starting SHA in `BASE` before editing Engine code. If it differs from the review SHA, refresh the caller inventory and reproduce the baseline. Record each stage's parent SHA separately. Compare the whole change against the original base and each performance change against its parent.
2. Execute stages 1 through 8 in order. Start with the smallest complete host-to-Engine scenario. List failure modes first. Run or extend existing end-to-end scenarios before changing production code. Keep the first failure, diagnose it and limit reruns. A skip remains unverified.
3. Reuse the [0067 acceptance inventory](../../0067-engine-refactoring.md). Carry its outstanding request cases into stage 1, file cases into 3, persistence cases into 4–5, device reads into 6, plugin and transport cases into 7 and shutdown cases into 8. Previous implementation status does not establish acceptance.
4. Update live contracts and architecture with each behavior change. Record the verified pages with `Docs-Verified`. The user approved the SDK removal in this plan. Present any additional protocol or behavior change separately.
5. Prefer deleting a path over wrapping it. Introduce no compatibility SDK, migration, parallel writer, global cache, generic workflow engine or event bus. Keep host dependencies out of Engine.

## 1. Unify explicit submissions

**Baseline evidence.** Start an Engine with a fresh short data directory, default settings and no backend. Import one synthetic text representation. Call `SubmitContent` with explicit origin, then `GetSubmission` and `CommitContent` with the same request ID and lease. Use a fresh ID per row. The review observed the following results.

| Backend selection | Old submit error | Retained result | Commit replay |
| --- | --- | --- | --- |
| Omitted | sync_disabled | no_backend, history saved | Same history ID |
| Empty non-nil slice | sync_disabled | no_backend, history saved | invalid_argument |
| Two unconfigured IDs in descending order | sync_disabled | no_backend, history saved | conflict |

The [pipeline contract, sections 4 and 5](../../../contracts/pipeline-contract.md) requires normalized identity and maps the old no-backend result to `unsupported`. The last case demonstrates divergent admission with invalid targets. Verify order independence separately with two configured backends. Preserve the existing local service outcome for no backend. The obsolete SDK error mapping disappears with the method.

- [x] Trace `engine/engine.go`, `engine/types.go`, `engine/transfers.go`, `engine/api/operations.go`, `engine/internal/submission/{service,identity}.go` and `engine/internal/operations/types.go`. Make `CommitContent(api.CommitRequest)` the sole explicit leased-content entry. Return `SubmissionResult` and a commit error. Keep per-backend outcomes, sync errors and optional operation IDs separate.
- [x] Let Submission take ownership of each target slice once. Reject explicit empty lists, duplicates and selections on local-only requests. Sort before fingerprinting. Check retained identity before validating current target availability for new work. Preserve opt-in cancellation, lease ownership, result expiration and operation capacity. Keep the internal fields needed for actions, observation and restore.
- [x] Update `internal/clipboardintegration/{interface,clipboard,remote}.go` and `app/service/internal/host/adapter.go` together. Keep the existing `submit` request and operation-ID response on the socket. Describe its fields in the [local service contract](../../../contracts/local-service-contract.md). Keep that message type in the local protocol layer. Validate explicit origin and session lease ownership before calling CommitContent. Share the host outcome mapping between local and remote clipboard paths. Do not invoke both paths for one write.
- [x] Preserve write, readback, rebase and one submission in that order. Emit the existing sent notification only for queued work. Keep local success for paused, filtered, unrequested, no-backend and no-target outcomes. Propagate real commit and dispatch failures. Never retry with a fresh request ID after a local save.
- [x] Remove the public method and request, `inSubmitRequest`, the legacy-only `submit` branch and `LegacyErr`. Remove the target-check flag if only one behavior remains. Keep observation admission distinct. Update Engine tests in `submission_test.go`, `send_test.go`, `pipeline_test.go`, `landirect_e2e_test.go` and `relay_shared_worker_e2e_test.go`. Search all build tags and generated consumers again.
- [x] Update [Engine](../../../contracts/engine-contract.md), [pipeline](../../../contracts/pipeline-contract.md) and [SDK extension](../../../contracts/sdk-extension-contract.md) rules where affected. In `tools/enginecheck`, account for exactly the approved removals when comparing the old baseline. Verify an unrelated removed method or changed named type still fails. Never reset the base to hide an incompatible change.

**Exit evidence.** Compare direct SDK, local clipboard, remote adapter and mobile binding receipts. Replay reversed valid selections after a backend disconnects. Require one history row, one processor execution and at most one dispatch per accepted request. A changed lease or selection conflicts. Invalid requests create no history or work. Check result-first and operation-first expiry, capacity exhaustion, cancellation and history resend without reinsertion. Verify no old SDK callers remain.

## 2. Delete redundant conversions and helpers

- [x] Replace `delivery.containsOriginalImage` with `SendSet.ContainsOriginalImage`. Use `ContentParts(...).Select(...)` in the history blob test with the same original-image policy. Remove both send-set builders.
- [x] Consolidate the identical fault copies in Delivery, Submission and Operations in the existing fault package. Preserve nil, retry metadata, cancellation causes and independent mutable results. Keep public error redaction.
- [x] Check `observability.Service.Perf` against all tags and interface method sets before deletion. Move package-local test helpers `SetPluginSnapshot`, `SetProbePID` and `Inbox.Scheduled` to test files if still test-only. Retain cross-package resource and transfer probes until equivalent observable evidence exists.

**Exit evidence.** Record removed declarations and their former callers. Run image, blob, plugin performance and receipt expiry scenarios. Mutating one returned error must leave retained results unchanged. Report remaining mappings by ownership requirement.

## 3. Separate delivery planning from execution

- [x] Trace `delivery/{service,send_set,send_op,peer_send}.go` and `policy/sync.go`. Extract immutable part facts once per distinct content representation. Recompute them for converted image files. Reuse selections within a submission. Preserve directory grouping and hashes.
- [x] Let Policy decide eligible parts and limits. Let Delivery select backends, target subsets, permitted routes and disposition reasons before scheduling work. Reuse existing send sets and dispatch state. Keep connection attempts, progress, cancellation and acknowledgements in execution.
- [x] Preserve publication-time policy checks and authorization at transfer start. A relaxed policy cannot enlarge prepared work. Global pause, suspension and revocation still cancel affected work.

**Exit evidence.** Compare automatic and explicit sends below, at and above limits. Include two backends with different filters, device overrides, mixed files, original images, LAN Direct, relay fallback and a disabled backend. Record selected parts, hashes, outcomes, projections per set and allocations per submission for one and many targets. Require no extra work for absent optional plugins.

## 4. Batch history reclamation reads

- [x] Trace `history/retention.go` and `internal/store/history.go`. Count statements per page for owned bytes, held blobs, cache references and protected files. Preserve the cheap candidate scan and early exit when no reclamation is needed.
- [x] Batch only the facts needed by the current bounded page. Preserve creation-time and sequence ordering, expiry, excluded tags and shared-file accounting across pages. Recheck live holds through Content. Keep single-removal reservation retries distinct from all-or-nothing commit planning.
- [x] Keep the current lock order through this stage. Commit inserts, deduplication and evictions together. Transfer held charges before lowering history totals. Keep user-managed files outside deletion.

**Exit evidence.** Compare SQL counts for one row, a full page and multiple pages with pinned first-page entries, tied timestamps and repeated references. Require fewer repeated queries under pressure, no added ordinary-path reads, identical victims and zero leaked charges after final release. Inject transaction failure and verify rollback after reopen.

## 5. Shorten runtime lock ownership during publication

- [x] Trace `submission.publishSubmission`, `receive.installReceive`, LAN installation, `history.Records.BeginPublication` and runtime shutdown. Record the order of the commit barrier, history visibility, history writer, runtime and content locks. Record the existing early writer release on receive. Check inverse acquisition before moving work.
- [x] Move pure preparation and bounded reads outside the runtime lock where the writer or a checked revision keeps them valid. Recheck authorization, running generation, slot availability, policy, capacity and live holds at their existing decision points. Discard stale preparation before mutation. Keep required database writes protected until equivalent visibility is proven.
- [x] Keep local commit success independent of failed dispatch. Keep receipt installation, echo suppression and confirmation ordered. A failed or discarded receive must preserve the previous receipt. Publish history and operation changes once. Defer external notifications until locks are released where ordering permits.

**Exit evidence.** Race local commit, duplicate P2P and relay arrival, revocation, Stop and cancellation on each side of commit. Inject a slow writer and storage failure. Compare event revisions, final database state, receipts and surviving leases. Record runtime lock wait and hold time separately from commit p95/p99. Reject changes that expose a partial commit, acknowledge discarded content or introduce a lock inversion.

## 6. Reduce snapshot construction and copying

- [x] Trace `engine/engine.go`, `engine/types.go`, `operations/{index,types}.go`, `devices/service.go` and `events/stream.go`. Identify the owner of each target slice, progress pointer, error and received descriptor. Eliminate intermediate copies only when the source is already owned.
- [x] Capture consistent owned state and register the reader at one revision. Move sorting and public conversion outside the runtime lock only after detachment. Preserve oldest-first state, newest-first operation lists, tie ordering, hidden unpublished operations and independent repeated snapshots.
- [x] Preserve subscription limits, overflow recovery and Close behavior. Avoid a second long-lived state cache. Retain the existing batched device and binding reads.

**Exit evidence.** Compare 0, 1, 10 and 100 devices with zero and multiple bindings. Count device and binding SELECTs separately, at most two per full snapshot. Compare allocations, lock duration and JSON for equivalent states. Mutate returned nested values, publish during subscription, overflow a reader and resubscribe. Require no lost change between snapshot and first event.

## 7. Route generic decisions through verified capabilities

- [x] Classify each backend identity check in Delivery, Receive, History, Devices and Plugins. Record which checks enforce built-in trust, protocol negotiation, catch-up identity or diagnostics. Retain those constraints.
- [x] Use existing verified capabilities for generic original-image selection, external channels and file-to-image conversion. Resolve capability evidence at the trusted adapter. Keep host policy and per-peer negotiation authoritative. Reject unsupported adapter combinations before scheduling. Keep per-peer negotiation at execution to preserve target failures and upgrade hints. Do not expand plugin privileges or add a protocol field as part of this stage.
- [x] Remove duplicated provider checks only after comparing both send and receive decisions. Confirm the old peer fallback and original-image upgrade outcome. Keep explicit pairing approval and binding revocation intact.

**Exit evidence.** Exercise enabled, disabled and absent plugins, older and current peers, inaccurate capability claims, actions, cue suppression and automatic clipboard echo prevention. Compare selected parts, authorization outcomes, tags, audit order, and plugin starts, I/O and network calls. Missing and disabled plugins must add no optional work to ordinary paths.

## 8. Simplify assembly and lifecycle coordination

- [x] Map `assembleEngine`, `runtime.ControllerHooks`, `SetSuppressEcho`, `SetClipboard` and device callbacks. Label each dependency as a decision, an ordered state change or a notification. Remove a callback only when an existing owner can perform the work without a new cycle or a wider lock scope.
- [x] Let each module manage its timers and workers. Keep Runtime responsible for admission, generation retirement, cancellation, commit draining and shutdown order. Keep required synchronous decisions synchronous. Preserve plugin change locking, store closure, directory release and final profile unlock.
- [x] Exercise failures opening the inbox, database, history, identity, plugin and cache. Check profile exclusion, release, reopen and repeated Close. Keep the untested points below explicit.

**Exit evidence.** Exercise pause, suspension, resume, Stop, restart and Close during processing, commit and transfer. Pause keeps sessions. Suspension retires stale work. Stopped queries still work. Check relay replacement, active assembly cancellation, timer and worker cleanup, and reopening the same profile. Compare idle memory after quiescence and repeat the full host flow from stage 1.

## Implementation record

The stages share one uncommitted base. The local run directory is `.cache/0068/run/e637df662bf228b2e091495181b2fbbcd1ee0cf2/`. Changes were applied in sequence without intermediate commits. The patches there are working snapshots, not eight independently measured revisions.

| Stage | Implementation and evidence | Limits |
| --- | --- | --- |
| 1 | Removed the separate public submission method, request mapping and legacy error field. Clipboard callers share a result projection. The service validates the socket lease and origin. | A new mixed selection containing a pending device fails before processing. An existing action replays after plugin removal. Both cases failed before the admission fix and passed afterward. |
| 2 | Reused the send set image check and fault clone. Moved performance fixtures out of production. Inbox tests inspect their own timer. | Public error translation and caller-owned snapshots remain necessary. |
| 3 | Source facts are shared within one dispatch. Filtered views keep parts and facts aligned. Converted images have their own metadata. LAN, relay, directory and image scenarios ran with the race detector. | An isolated automatic-send selection probe measured 31 → 27 allocations for one binding and 465 → 430 for 32 bindings. It excludes scheduling, storage and network activity. |
| 4 | The paired SQLite probe measured 6 → 3, 1,281 → 3 and 2,568 → 9 planner queries for 1, 256 and 513 eligible records under shared pressure. A no-pressure run without count or age limits issued zero queries. | The one-row median rose from 152 to 168 µs. Grouped queries have fixed cost. The 256 and 513 row medians fell from 129.68 to 4.93 ms and 464.20 to 8.79 ms. These are planner times, not commit latencies. |
| 5 | Moved only the count query under writer protection ahead of the runtime lock. Kept capacity and live authorization checks at publication. Receive releases the writer before releasing visibility. | Collected contention profiles for concurrent commits. They do not isolate runtime lock hold time or establish a latency improvement. |
| 6 | Detached operations before sorting and conversion. Reader registration stays atomic with capture. The SDK retains a pointer to the owned initial state to keep the subscription comparable. | The 0/1/10/100 device benchmark with 0–2 bindings per device measured unchanged median allocations (86/157/552/4,425) across three paired samples per size. The timed loop subscribes and closes without reading Snapshot. No latency improvement claimed. |
| 7 | Delivery uses trusted adapter capabilities for channels and originals. Receive, catch-up and history keep protocol identity checks. Devices keeps pairing authority. Plugin registration protects reserved identities. | Passed focused plugin, channel and original image scenarios. No per-plugin I/O counter comparison. |
| 8 | Clipboard supplies peer state during construction. Echo checks are synchronous. Paste notifications go directly to the observer chain. Devices stops both pairing timers after Runtime drains workers. | The six startup failures allowed immediate reopen and consistent repeated Close. No fault was injected into every allocation, cleanup or close call. |

The stage 4 receipt in `.cache/0068/04/e637df662bf228b2e091495181b2fbbcd1ee0cf2/` includes the overlay, raw timings, profiles and replay instructions. Each fixture ran three times with one warm-up and three measured samples per run. The probe checked rollback after reopen, held blobs, tied timestamps, repeated references, protected files and final release.

### Scope of the measurements

- The selection probe in `selection.sh` builds the same backend view and then applies per-device restrictions to three synthetic representations. Both builds selected two parts with identical size and hash. Each of three samples used a warm-up and 500 iterations. Explicit requests without LAN eligibility now defer the initial projection until a backend can use it.
- The contention probe in `compare.sh` alternates baseline and candidate binaries. It uses four Go scheduler threads and three runs of 20 concurrent commits per process, with one warm-up pair and six measured pairs. Median cumulative sampled mutex delay attributed to Runtime unlock fell from 437 to 160 ms per process. Delay attributed to the whole submission publication call increased from 700 to 833 ms. The latter includes writer contention. The counts overlap and must not be added. These measurements preceded the final target and action admission fixes. The fixtures have no explicit targets or actions. Keep the final authorization barrier. Do not infer an end-to-end speedup.
- The lifecycle probe in `lifecycle.go` uses fresh temporary profiles, real database files and a processor that fails initialization. Each attempt checks that the failed constructor returns no Engine. Remove the fault, reopen, verify profile exclusion, close twice and reopen. After the last reopen, three fresh processes per build reported median live Go heap of 795,568 → 797,832 bytes and 10 goroutines on both builds. The Engine was open without network startup. The probe excludes native memory, resident set size and long-running sessions.
- The final architecture comparison counted 2,035 → 2,023 Engine functions, 269 → 264 single-call functions, 6,371 → 6,372 decisions and 7,065 → 7,073 cognitive complexity points. The SDK lost one method. No A03–A06 finding was printed for either build tag set. The socket projection, request identity, retained mutable values and public error translation serve distinct ownership or protocol requirements. The aggregate complexity metrics do not establish an overall simplification.

### Verification record

- The first headless run detected source edits during execution. Preserve it as a failed run. Two subsequent runs with stable sources passed external API, production headless, reconnect and sync compatibility checks. The last run followed the admission fixes. All 23 files in its artifact directory passed checksum verification. The final repository race run passed 93 packages with tests. The separately enabled LAN Direct file transfer passed with a remote receive receipt. The standalone mobile binding passed local commit and profile reopen. Native desktop and mobile UI, OS clipboard and update artifacts were not verified.
- Initial CLI acceptance exhausted the Go package timeout during the relay receive buffer scenario. The continuation starts at that scenario with a separate timeout. Four script assertions now check the current plugin table, file location and history row counts. All four passed together. The first cold-start baseline run stopped earlier because the background process had already exited. The interrupted relay receiver restart scenario passed on continuation.
- Baseline runs also failed offline sends (`warm-send`, `send-skips-offline-target`), directory apply, source metadata restore, service lifecycle C02/C03/C27, local log retention, GitHub plugin pruning, temporary restart identity and mid-body send failure. These cases remain open. No change to the product or expected behavior was made to conceal those failures.
- The admission review reproduced processing of a pending target and failure to replay a stopped action. The fixes reject untrusted selections before processing and resolve actions only after request matching. The two cases passed with the race detector, including changed-key conflict and new-request rejection.

The two CLI invocations covered 62 distinct top-level groups. 43 passed, 10 failed and 9 skipped. Nine failing groups also had failures at the original base. The remaining group requires the historical resource fixture described below. The four corrected script reruns are recorded separately and do not replace the original outcomes.

The historical resource comparison requires a daemon at `edad4381`. The standard run lacked the corresponding environment variable. A separate preflight built that revision with the race detector and `unic_e2e`. Its daemon rejected the harness trace settings. A temporary harness overlay omitted the trace settings for that daemon only. It then failed to open the database. Cleanup waited for an already consumed process exit and the isolated comparison was terminated. No result from that comparison is valid.

A supplemental comparison against the merge commit `e637df662` passed all existing limits for 0, 1 and 8 peers. Both daemons used `-race -tags unic_e2e`. A local overlay changed only the recorded baseline SHA in the measurement report. The setup and limits were unchanged. Each cell is a single candidate-minus-base difference, not a trend.

| Peers | CPU seconds over 11 seconds | Goroutines | Live Go heap bytes | RSS KiB |
| --- | ---: | ---: | ---: | ---: |
| 0 | −0.02 | 0 | +128,256 | −176 |
| 1 | −0.05 | −3 | −335,760 | −31,200 |
| 8 | −0.01 | 0 | +72,008 | −35,200 |

The sync byte counter, partial-body and multipart checks timed out on both trees at `sync_observability_e2e_test.go` lines 194 and 466 and `sync_payload_observability_e2e_test.go` line 99. The mid-body fault case returned exit 0 instead of 4 on both trees. The current CLI gate remains open even where the baseline reproduces the failure.

The local run directory contains `receipt.json` with the working file hashes and individual run outcomes. The comparison scripts, logs and local evidence remain outside version control. The checker suite and strict lint passed. Documentation validation reported nine stale-page warnings. Include these trailers when committing the reviewed pages and preparing a PR.

```text
Docs-Verified: docs/architecture/overview.md
Docs-Verified: docs/architecture/pipeline.md
```

## Verification and handoff

Use the following commands from the repository root on macOS. Capture `BASE` once before implementation and reuse its value across shells. Run the relevant scenarios at each stage and all applicable gates on the final tree. Check build tags and environment switches before interpreting a pass.

```sh
export TMPDIR=/private/tmp
BASE=$(git rev-parse HEAD)
git status --short --branch
```

| Scope | Command |
| --- | --- |
| Submission and persistence | `go test -race -count=1 -v ./engine -run 'Test(LocalOnlyWithoutPeerBackend|CommitPersistsHistoryWithoutTargets|FailedDatabaseWriteFailsTheCommitAndLeavesNoDebris|ConcurrentCommitsKeepTheLimitAndNeverDuplicate)$'` |
| Delivery and resource pressure | `go test -race -count=1 -v ./engine -run 'Test(PolicyAutoFileThresholdDrill|LANDirectFilePolicyEndToEnd|OriginalTIFFDirectAndRelayE2E|HistoryRetentionTieBreakerAndPins|SameTransferViaTwoBackendsIsCommittedOnce)$'` |
| Snapshot and lifecycle | `go test -race -count=1 -v ./engine -run 'Test(SubscribeSnapshotMatchesGetStateJSON|SubscriptionContinuesFromSnapshot|SlowSubscriberMustResync|SubscriptionCloseAndLimits|ClipboardEchoE2E|Lifecycle|DataDirIsExclusiveAndFreedByClose)$'` |
| SDK and dependency boundaries | `make arch-check BASE="$BASE"` and `go -C tools/enginecheck test -count=1 -v ./...` when changing the checker |
| Host acceptance | `make headless-e2e` and `UNIC_E2E=1 go test -count=1 -v ./e2e/cli` |
| Mobile binding and profile reopen | `go -C bindings run ./e2e/local-commit` |
| Full Go suite and documentation | `go test -race -count=1 ./...` and `go run ./tools/docscheck` |

These commands cover existing scenarios. Add missing end-to-end cases before the corresponding implementation. A binding run does not verify a native mobile app. Report platform-specific and gated cases separately.

For each stage, retain a reproducible receipt under `.cache/0068/<stage>/<sha>/`. Copy the headless manifest and checksums from `.cache/0015-acceptance/` before another run overwrites them. Record source SHA, parent, dirty state, build tags, toolchain, OS, fixture sizes, commands, exit status, skipped cases and the first failure. Use synthetic inputs. Exclude clipboard bodies, addresses, secrets and personal paths.

Compare identical workloads and build modes on the same host. Separate race-enabled correctness runs from performance runs. Record warm-up, sample count, median and spread across at least three runs. Report p95/p99 only with sufficient observations. Keep raw timings, SQL counts, allocation profiles and lock profiles. Explain regressions before proceeding. If an optimization cannot show a benefit, remove its added complexity and record the finding.

For each stage report complexity removed, measured cost, invariant checks and ongoing maintenance separately. Review new A03 errors and explain retained A04–A06 findings. Close a stage only after recording evidence or listing the exact remaining gap. Revert a failed stage as one coherent change including its callers and contracts. Do not retain a fallback path. After final verification, update the live ownership map and contracts, then archive the decision through the repository documentation process.
