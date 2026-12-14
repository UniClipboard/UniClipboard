# 0066 · Engine verification record

[Start with the implementation plan](0066-engine-use-cases.md) ·
[Engine state ownership](../../../architecture/overview.md#engine-state-ownership) ·
[Deletion and reuse register](0066-engine-replacement.md)

## Working tree follow-up

The reviewed commit is `3ffa7636cfd8612876fef068e79ec095c1c1a612`.
These follow-up results describe uncommitted work on `session/65415996`.
The isolated build applies only the fixes to the reviewed commit. The
integrated build includes concurrent test changes and removal of private
test helpers. Both use Go 1.27.4 on macOS arm64.

| Observation on the reviewed commit | Verification after the fix |
| --- | --- |
| A successful LAN file open returned a typed nil error and crashed inspection. | The paired LAN transfer verified 5,242,898 bytes, one history entry and a `remote_received` receipt. A disabled file policy and a paused sender each returned `sync_disabled`. |
| Failed candidate writes consumed the request ID or changed the ignored flag. | Injected failure on each SQL mutation preserved the ignored flag, left no new operation and allowed a retry with the same ID. At capacity, the previous operation survived both failures. |
| Hiding a candidate reported success even when deleting its retry failed. | Rejecting the deletion now returns `internal` and leaves the request active and visible. Hiding it successfully cancels the retry. Restoring visibility leaves the retry cancelled. |
| Pairing removed the candidate before a replay could match. | An identical request returned the original operation. A changed backend returned `conflict`. Local approval remained pending. |
| An initial send summary could overwrite a terminal result. | A Go overlay delayed the initial writer until both targets finished. Previously `sent` became `pending` at revision 3. Both targets now remain `sent` at revision 2. |
| Inline payloads escaped the shared budget after removal. | Two leases and an open reader retained one charge. The exact limit fit. One byte more returned `resource_exhausted` until close. Cases cover deletion, expiry, count, pressure, mixed parts and the blob boundary. One instrumented blob deletion called Content retirement once. |
| A full page of held payloads hid the next eligible row. | With equal timestamps and rows 1–256 held, capacity reclamation removed row 257 and preserved row 258. |

The integrated regression run passed 19 top-level cases, including the
opt-in LAN file transfer. Both builds passed all four CLI workflows with
`UNIC_E2E=1`. The fixture creates the private Downloads directory it selects.
The configuration writer omits zero backend thresholds. The round trip
preserved nonzero plugin and global limits and still rejected a direct
write to the retired Tailcat key.

In the one-slot pairing check the peer held the first connection open.
An identical request reused the operation. A changed backend returned
`conflict`. A new request returned `resource_exhausted` before reaching a
trigger that rejected any retry insertion. The first operation remained
visible, dialled exactly once and still required local approval.

The integrated run of `go test -count=1 -race -p 4 ./...` passed 1,098
top-level tests and skipped 100. The Engine subtree contributed 332
passes and eight skips. The eight include opt-in fixtures and a child
process entry point. The LAN, CLI and local transport runs below use
separate invocations. No race was reported. The source hashes for
Engine, Store, local configuration and CLI tests matched before and
after the run. The changed packages passed `go vet` and strict lint
against `3ffa7636c`.

Three public SDK clients used the branch baseline, the reviewed commit
and the isolated fixes. Each client wrote a disposable profile for each
of the other two to read. All six directions preserved the device identity,
tags, revisions and bytes for records of 262,144 and 262,145 bytes. The
second client deleted the first record with a reader open and read the
original bytes after releasing the lease. The writer reopened the profile
and saw only the intact second record.

The first full race run after the capacity check exposed a timing
dependency in `TestCandidateRetryIsIndependentOfHistorySweepCadence`.
The fake peer stayed offline until the test observed the failure. With the
observer delayed by 120 ms, the retry also failed and the production
backoff deferred the next attempt for 60 seconds. The fake peer now rejects
exactly one dial. The same delayed observation passed with the original
backoff and the independent Devices timer.

All nine [rule changes](#rule-change-and-independence) passed 36 stages
on the isolated fixes. Each change used one production file. For each
negative control the original assertion failed for the predicted reason.
The revised expectation and the restored control both passed.

Four additional History stages cover 258 equal-time rows with only row 1
held. The control evicts row 2. Reversing each page separately incorrectly
evicted row 256. History now consumes one chronological scan and no longer
sorts individual pages. The isolated rule reverses the whole equal-time
group, evicts row 258 and leaves row 1 readable. Restoring the normal
rule evicts row 2 again.

The isolated local transport runs passed 32 trials across 17 distinct
scenario names in `TestPhase1EngineE2E`, 25 in `TestPhase2ProcessE2E`
and 8 in `TestPhase2RouteLatencyE2E`. The process trials reported 22
`remote_received` and three `relay_stored` receipts. Only the first
group confirms receipt by the peer. The LAN result is separate.
External Worker and physical-device acceptance remain unverified.

A repeat of `healthy_final_write` on the earlier fixture missed the
intended overlap by 78 ms. The sender had already returned from its
250 ms wait when the receiver sent its acknowledgment. The receipt,
single history insertion and original session were intact. An isolated
350 ms acknowledgment delay reproduced the failure. The fixture now
holds the final write until the receiver reports a completed ACK write.
In the final paired run with that delay, the old fixture returned
222.57 ms before the ACK. The corrected fixture returned 8.46 ms after
the ACK. Both retained the original session and inserted one row.
The production transport has no new timeout or synchronization hook.

The uncommitted tree passed `docscheck` with nine freshness warnings.
A disposable local clone passed the commit hooks and the push-base
documentation check with seven `Docs-Verified` trailers. It retained
the same two warnings as the reviewed commit, for `desktop-benchmark.md`
and `real-machine-testing.md`. No user branch or index was changed by
this check.

### Local performance sample

The same machine ran three rotations of the five-case race sample
and five rotations of each image import benchmark. The three trees
used the same benchmark source. The table reports medians. The race
sample includes startup. The image benchmarks time import and release.

| Tree | Five cases (s) | Peak RSS (MiB) | PNG (MB/s) | JPEG (MB/s) | TIFF 8 MiB (MB/s) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Branch baseline | 7.34 | 396.25 | 30,030.45 | 990.64 | 1,281.44 |
| Reviewed commit | 7.40 | 404.83 | 27,623.52 | 1,081.98 | 1,347.01 |
| Isolated fixes | 7.40 | 404.20 | 27,523.68 | 1,047.63 | 1,273.38 |

The fixed build's median throughput fell by 0.36%, 3.17% and 5.47%
relative to the reviewed commit in this run. The observed ranges
overlapped for each format. Both builds used 22, 58 and 59 allocations
per operation respectively. The baseline used 20, 56 and 57.

Ten more pairs reused the same reviewed and fixed binaries. Each ran
first five times. Median within-pair throughput changes were −5.05%
for PNG, +1.61% for JPEG and +0.13% for TIFF. PNG was slower in seven
pairs. With the fixed build first, its median difference was −7.36%.
With the reviewed build first, it was +0.23%. The PNG result is sensitive
to order and remains open. These local measurements do not establish
a performance gain or meet release performance acceptance on their own.

## Current comparison

Use this branch's `a6fd2cfac118dd70a95a3b21477d7ff8111d1dc3` as the
only baseline. Its Engine tree is `fad8f68f8865ed58146bfddb1593fd5f8e4a679d`.
The paused working snapshot has tree `c2183b88830e742cf48f53a2f126dd129c3d0208`
and Engine tree `784a1fcc64f854ef9c4d315548f6674b8e1dde52`. The latter
includes files that were untracked at the time. The paused snapshot and
the two earlier implementation checkpoints below are historical.

| Scope | Production files | Functions | Decisions | Cognitive complexity | Single-call bodies |
| --- | ---: | ---: | ---: | ---: | ---: |
| Branch baseline (`a6fd2cfac`), root and all Engine | 84 | 1,135 | 7,097 | 9,073 | 84 |
| Paused SDK root | 12 | 269 | 33 | 36 | 62 |
| Paused `internal/usecase` alone | 81 | 832 | 3,380 | 3,728 | Unmeasured |
| Paused whole Engine | 197 | 1,960 | 6,363 | 6,994 | 196 |
| **Final replacement (`343a37684`), SDK root** | **12** | **266** | **96** | **117** | **99** |
| **Final replacement (`343a37684`), `internal/usecase`** | **0 (deleted)** | **0** | **0** | **0** | **0** |
| **Final replacement (`343a37684`), whole Engine** | **183** | **2,130** | **6,273** | **6,933** | **292** |
| **Post-audit remediation (`436f4dd98`), SDK root** | **12** | **266** | **96** | **117** | **99** |
| **Post-audit remediation (`436f4dd98`), whole Engine** | **183** | **2,146** | **6,331** | **7,008** | **293** |
| Reviewed commit (`3ffa7636c`), whole Engine | 183 | 2,146 | 6,331 | 7,008 | 293 |
| Isolated fixes on `3ffa7636c`, whole Engine | 183 | 2,126 | 6,326 | 7,009 | 289 |
| Integrated working tree, SDK root | 12 | 254 | 96 | 117 | 99 |
| Integrated working tree, whole Engine | 183 | 2,121 | 6,325 | 7,008 | 287 |

Both SDK variants passed `make arch-check` against `a6fd2cfac` and
`3ffa7636c`. The isolated fixes remove five decisions and add one cognitive
complexity point compared with the reviewed commit. The integrated tree
exceeds the proposed limits by 625 decisions and 1,208 cognitive complexity
points. These counts cover `engine/`. They exclude the SQL queries in
`internal/store` and TOML encoding in `internal/localconfig`.

To check for work moved outside Engine, apply the same Go counters to
`engine/` plus the other three production files in the repair. These
are `internal/store/candidates.go`, `internal/store/history.go` and
`internal/localconfig/config.go`. The counters measure Go control flow.
They do not measure SQL text or the cost of a query.

| Expanded scope | Decisions | Cognitive complexity |
| --- | ---: | ---: |
| Branch baseline | 7,503 | 9,550 |
| Reviewed commit | 6,741 | 7,491 |
| Isolated fixes | 6,742 | 7,499 |
| Integrated working tree | 6,741 | 7,498 |

The two candidate transactions add six decisions in the store. In this
scope the fixes alone add one decision and eight cognitive complexity
points. They address correctness. They do not establish a net reduction
in maintenance cost. The 0066 targets still apply to `engine/` alone.

The branch comparison has no A03 failures. The SDK keeps its public
request types. Simple calls pass typed fields to their owner. Both binding
setters use the same admission and revision check as `UpdateBinding`.
The review against `3ffa7636c` produced no new A04–A06 findings.
The full branch comparison still lists 18 SDK mappings, one clock
delegate and two collection copies. The mappings convert nested types,
including optional values and lists. The clock selects a fixture under
`unic_e2e`. Devices checks duplicate binding IDs before building the
revision map. Receive validates every file or representation before
publishing normalized receive parts. Each path currently copies the SDK
slice before validation. These copies remain a cost in the comparison.

### Historical paused design

**The paused architecture fails the ownership goal.** Decisions fell by 734
and cognitive complexity by 2,079 across Engine. The number of functions
rose by 825. One internal package still carries 53.1% of decisions and 53.3%
of cognitive complexity. The SDK figures alone hide this concentration.
The file inventory matches 84 baseline and 197 paused production paths.
Coverage of the register does not imply implementation or behavior coverage.

**The paused snapshot failed the static gate.** `make arch-check BASE=a6fd2cfac`
rejected `delivery -> ids`. The checker at that time granted the generic
`usecase` package broad access. No exception was added. The failed
run does not establish API compatibility for either build variant. The
package totals above use the same AST metrics grouped by source path.

## Historical failures at handoff

The following observations are from the earlier baseline run on this
branch. Its archived Engine sources match the reference. Retain them as
starting evidence. Recreate the manifest in W0 because the old logs do not
identify every binary and environment. Do not use these numbers as a
result for the replacement.

| Prior run | Observed result | Required follow-up |
| --- | --- | --- |
| Reference Engine race suite | 296 top-level passes, 8 skips and no top-level failure | Resolve each skip against the environment and required coverage. Preserve the case names below. |
| Four reference CLI workflows | `TestClipboardObservationProcessesE2E` and `TestRelayCrossRouteOrderingProcessesE2E` passed. `TestRelayReceiveBufferProcessesE2E/relay-receiver-restarts` and `TestSyncPluginWorkflow` in both `singleton` and `instances` failed. | Preserve first failures. Compare fixture setup, source identities and the two processes before attributing either failure. No root cause is assumed. |
| Reference five-case race sample, macOS arm64 | Wall time 8.61, 7.44 and 7.36 s. Peak RSS 420724736, 416432128 and 416677888 bytes. | The medians are 7.44 s and 416677888 bytes. Rebuild comparable binaries and repeat in the same environment. This is a startup-heavy sample. |
| Paused import gate | Failed before a complete SDK comparison. | Inspect every actual edge against the design. Do not broaden the catch-all allowlist or infer API compatibility from compilation. |
| Paused documentation check | 106 errors and 8 warnings. Moved Engine paths invalidate front matter and links. The 0066 review introduces no additional error. | Update affected live code maps and links as their final owners land. Verify the full repository again at W8 and W9. Do not certify pages against an interim layout. |

The eight skips were `TestPhase1EngineNode`, `TestPhase1EngineE2E`,
`TestPhase1WorkerE2E`, `TestLANDirectExplicitFilesEndToEnd`,
`TestPhase2ProcessE2E`, `TestPhase2WorkerE2E`, `TestPhase2RouteLatencyE2E`
and `TestRelaySharedWorkerE2E`. The ordinary suite cannot stand in for
these fixtures or physical-device acceptance.

## Case map

Use these names to locate existing assertions in the reference. Use the
observable outcomes as the comparison key across package moves. Some
fixtures use private setup. Preserve their public assertions through a
real SDK or process path before removing private scaffolding. The list
selects starting cases. It does not imply that every exit condition is
already covered.

| Step | Examples from the current reference | Additional evidence to secure |
| --- | --- | --- |
| W1 | `TestLifecycle`, `TestSuspendDuringStartCancelsRun`, `TestSubscriptionContinuesFromSnapshot`, `TestSlowSubscriberMustResync` | Race a snapshot against a commit. Verify cancellation cannot close storage under a live reader. |
| W2 | `TestDeletedFileBlobSurvivesUntilReleased`, `TestHistoryAndLiveContentShareOneBudget`, `TestFullDiskFailsTheCommitWithARetryableError`, `TestHistorySurvivesRestartAndKeepsFiles` | Compare references, byte charges and the previous record on disk failure. Check held annotation assets during deletion. |
| W3 | `TestPeerDeviceInfoE2EApprovalIsolationPersistenceAndUnpair`, `TestPairingCodeExpiryIsAnnounced`, `TestChannelRemoveWithRemoteRevocation`, `TestBindingPolicyDirectionsAndExplicitBypass` | Reject a stale review set and late callback. Preserve pairing while content sync is disabled. |
| W4 | `TestLANDirectMixedRoutes`, `TestOperationWaitsForLateRegistrations`, `TestExplicitSendPreservesRelayCommitE2E`, `TestLegacyPeerWithoutClipAckFallsBackToLocalWritten`, `TestPeerSendResumesOverSurvivorAfterAuthorizedSessionLost`, `TestRelayContinuationParallelUploadAndDiagnostics` | Observe the grant change, actual body count and receipt on a lost ACK. Inject a sequence allocation failure separately from a failed history transaction. |
| W5 | `TestRelayReceiveBufferE2E`, `TestReconnectCatchupOverlappingRelayE2E`, `TestHybridRelayMidReceiveDiscardDeletesServerTransfer`, `TestSameTransferViaTwoBackendsIsCommittedOnce` | Compare live, automatic catch-up and manual refresh. Check the replay after restart, including discarded and nonpersistent deliveries. |
| W6 | `TestClipboardEchoE2E`, `TestClipboardObservationProcessesE2E`, `TestSubmissionPublicationAndEvents`, `TestActionRetriesNeverRunTwice`, `TestCancelClipboardObservationSendE2E` | Repeat a request after lease release. Distinguish a host write from local commit, delivery and installation. |
| W7 | `TestSyncPluginWorkflow`, `TestEnricherLinkPreviewRealProcessE2E`, `TestEnricherAbsentAndDisabledZeroNetworkOverhead`, `TestAuditWriteFailureDoesNotBlockPrimaryOperation`, `TestEventsAndStateCarryNoSecrets` | Record the missing, disabled and active states independently. Check no late write after provider replacement. |
| W8–W9 | Public SDK under both build tags, all Engine and CLI scenarios, reopening profiles created by the other build, and the rule drills below | Compare error codes, ordering, persistent state, leak and resource behavior. Do not conflate service, simulated-host and device evidence. |

## Rule change and independence

| Rule under test | Only permitted production owner | Required observable difference and control | Status |
| --- | --- | --- | --- |
| [Query admission during Stop](#w1-runtime-admission-during-stop) | Runtime (`engine/internal/runtime/lifetime.go`) | Reject queries only in `stopping`. Lease release and shutdown still complete. Queries work again in `stopped`. | **Passed 4/4 stages** (`TestRuntimeAdmissionDuringStop`, `-race`) |
| Pairing expiry | Devices (`engine/internal/devices/offers.go`) | Shorten the valid interval of a newly issued offer. The old deadline must no longer permit redemption. A replaced timer cannot clear a new offer. | **Passed 4/4 stages** (`TestDevicesPairingOfferExpiryDrill`, `-race`) |
| Recovery budget | Delivery (`engine/internal/delivery/attempt.go`) | Exhaust one fewer safe survivor attempt. An ambiguous write still sends no second body. | **Passed 4/4 stages** (`TestDeliveryRecoveryBudgetDrill`, `-race`) |
| Chunk upload concurrency | Transport/Relay (`engine/internal/transport/relay/schedule.go`) | Reduce the maximum number of concurrent continuation PUTs from three to one and measure peak concurrent requests. Preserve the verified payload, mailbox outcomes and cancellation. | **Passed 4/4 stages** (`TestRelayContinuationParallelUploadAndDiagnostics`, `-race`) |
| Retention | History (`engine/internal/history/retention.go`) | Reverse the commit-order tie breaker for equal creation times. A different eligible victim must disappear. A held reader and excluded item remain valid. | **Passed 4/4 stages** (`TestHistoryRetentionTieBreakerAndPins`, `-race`) |
| Cross-format echo | Clipboard (`engine/internal/clipboard/fingerprint.go`) | Matching plain and rich projections start a send. Identical rich input remains local. | **Passed 4/4 stages** (`TestClipboardEchoE2E`, 15/15, `-race`) |
| Discard | Receive (`engine/internal/receive/inbox.go`) | When the inbox is full with an unpinned victim, discard the newcomer instead of replacing the victim. Preserve the old item and publish no new history or consumption ACK. | **Passed 4/4 stages** (`TestReceiveFullInboxDiscardDrill`, `-race`) |
| Automatic filter | Policy (`engine/internal/policy/sync.go`) | Exclude files exactly at an automatic threshold that previously admitted them. One byte below remains eligible. Explicit sends still obey global and hard limits. | **Passed 4/4 stages** (`TestPolicyAutoFileThresholdDrill`, `-race`) |
| [Action concurrency per instance](#w7-plugin-instance-concurrency) | Plugins (`engine/internal/plugins/execution.go`) | Raise the limit from one to two for the isolated fixture. A second action on the busy instance completes before the first exits. A separate instance remains independent. | **Passed 4/4 stages** (`TestPluginInstanceActionConcurrencyDrill`, `-race`) |

Run all nine on the replacement. Establish the public behavior on the
reference and unmodified replacement first. In an isolated copy, change
only the named production owner. Require the original assertions to fail
on the predicted difference alone. Change only those expectations, verify
the controls, then restore both changes and rerun the original assertions.
Keep the input, fixture and unrelated assertions fixed. Record the changed
paths and results for every run. Never ship a drill or a switch for it.

### W1 Runtime admission during Stop

Follow the [Engine lifecycle](../../../contracts/engine-contract.md#4-生命周期).
Start the instance, obtain a content lease and call `SubscribeEvents`.
Call `Stop` concurrently. Hold a test backend's active worker at a barrier
when it receives cancellation. Wait for both `EventLifecycle` and the
worker's arrival. This keeps `stopping` observable without relying on a
sleep or a query affected by the drill.

While blocked, `GetState` and `ListDevices` normally succeed. Change only
Runtime's query admission in `stopping`. Both calls must now return
`invalid_state`. In every run, `ReleaseContent` must still succeed.
Release the barrier, wait for `Stop`, and verify that both queries succeed
in `stopped` and return `closed` after `Close`. Record the event order and
return codes. A missed barrier or a stalled shutdown invalidates the run.

### W7 Plugin instance concurrency

Register two concurrency-safe in-process Go test plugins with distinct
plugin IDs on one Engine. Use one retained item and a fresh request ID
for each [RunAction](../../../contracts/clipboard-action-contract.md#3-runaction)
call. Use only `open_url` effects and never open the returned URL.

Declare a slow action on plugin A and a quick action on both plugins.
Hold A's slow callback at a barrier. Once it enters, run the quick action
on plugin B as a control, then on A. Keep the slow callback blocked until
both calls return. Give it enough time for both calls and cleanup.

With normal serialization, A's quick action exhausts its declared timeout
while waiting. Expect `timeout`, no entry into that callback and a peak of
one active callback on A. Change only Plugins to allow two simultaneous
actions per instance. A's quick action must now succeed while the slow one
is blocked. Measure a peak of two on A. Count callback entries and exits
per instance under the race detector. Keep deadlines fixed across runs.

Plugin B must succeed in both variants. Release A's first callback and
verify success, zero outstanding callbacks, unchanged history and no dispatch.
Record only counts, ordering and stable codes. Never record the effect URL.

### Isolated cross-format echo exercise

The hypothetical rule requires a matching text representation set before
suppressing an automatic capture. Both directions between plain and rich
text now dispatch despite equal plain text. This changes the result of
[Engine §8.1](../../../contracts/engine-contract.md) for the experiment only.
The shipped rule is unchanged.

The original branch test ran against `./engine` in a clean archive.
The paused test uses paired in-process profiles, local peer transport and
synthetic host observations in `./engine/internal/usecase`. It bypasses
the paused SDK wrapper. It checks a readable history record, zero sends
for a local-only capture, and one more send with a verified receiver
receipt for a submitted capture. It does not exercise physical platforms
or calibrate the timing of a native clipboard.

| Source | Rule | Expected responses | Passed | Failed | Skipped |
| --- | --- | --- | ---: | ---: | ---: |
| Branch baseline | Original | Original | 15 | 0 | 0 |
| Paused control | Original | Original | 15 | 0 | 0 |
| Negative control | Exact representation set | Original | 13 | 2 | 0 |
| Changed rule | Exact representation set | Two updated dispositions | 15 | 0 | 0 |
| Restored control | Original | Original | 15 | 0 | 0 |

Only `rich-text-fingerprint` and `plain-to-rich-projection` failed
against the old expectations. Both observed `submitted` instead of
`local_only`. The existing identical-rich, changed-HTML, image, file,
manual, expiry and device-class checks remained in the suite. The trial
changed the body of `fingerprint.projects` in one Clipboard production
file using a Go overlay. The second overlay changed exactly two expected
values in the existing E2E. No assertion was removed. No other production
module changed. No race was reported.

The first control run passed all 15 cases. The initial result parser counted
only the 11 literal names and rejected that success. The four table-driven
platform pairs were added to the parser before the complete sequence.
The [sanitized result](0066-engine-echo.json) records case names, exit
codes and SHA-256 values. The negative control is an intentional failure.
This exercise says nothing about independent retry or discard changes.

<details>
<summary>Reproduce the two source controls and four overlay runs</summary>

Run from the paused source with the hashes below (on the final `usecase`-free
tree at `343a37684`, `TestClipboardEchoE2E` lives at `engine/clipboard_echo_e2e_test.go`
and runs directly against `./engine`). Use a private temporary directory. The test's embedded replay hint still points at the old package.
Use the package selected here. The result parser rejects skips, unrelated
failures and a missing E2E artifact. Do not distribute raw fixture logs.

```sh
set -eu
umask 077
export TMPDIR=/private/tmp
work=$(mktemp -d)
mkdir "$work/base" "$work/out"
git archive a6fd2cfac118dd70a95a3b21477d7ff8111d1dc3 | tar -x -C "$work/base"
(
  cd "$work/base"
  go test -mod=readonly -race -count=1 -json -run '^TestClipboardEchoE2E$' ./engine \
    -artifacts -outputdir "$work/out" >"$work/out/run.jsonl"
)
python3 - <<'PY'
import hashlib, json, os, pathlib, re, subprocess, tempfile

P = pathlib.Path
out = P(tempfile.mkdtemp(prefix="echo-0066-")).resolve()
print(out, flush=True)
rule = P("engine/internal/clipboard/fingerprint.go").resolve()
case = P("engine/internal/usecase/clipboard_echo_e2e_test.go").resolve()
def sha(b):
    return hashlib.sha256(b).hexdigest()

source = rule.read_text()
oracle = case.read_text()
assert sha(source.encode()) == "4e1ae60b001fe286e5e97ef56862813f4431d094a23191919cf9a24cf3927f3c"
assert sha(oracle.encode()) == "3775160fcb143e89f63d0d01e29c0954a7e8c2f344660e6eed695bde72130283"
def change(s, before, after):
    assert s.count(before) == 1
    return s.replace(before, after)

variant = change(source, "return size > 0 && f.plainSize == size && f.plainOnly != plainOnly", "return false")
new = oracle
for arg in ['text("rich")', 'richText("plain-proj", "<p>plain-proj</p>")']:
    new = change(new, 'capture(t, ' + arg + ', DispLocalOnly)', 'capture(t, ' + arg + ', DispSubmitted)')

name = "TestClipboardEchoE2E"
names = set(re.findall(r'run\("([^"]+)"', oracle))
mismatch = {"rich-text-fingerprint", "plain-to-rich-projection"}
names.update(["linux-to-ios", "ios-to-linux", "android-to-windows", "unknown-to-unknown"])
assert len(names) == 15 and mismatch <= names
results = {"go": subprocess.check_output(["go", "version"], text=True).strip(),
           "test": name, "cases": sorted(names), "runs": []}
for stage, edits in [("control", {}), ("old-expectations", {rule: variant}),
                     ("new-expectations", {rule: variant, case: new}), ("restored", {})]:
    path = out / stage
    path.mkdir()
    mapping = {}
    for file, content in edits.items():
        copy = path / file.name
        copy.write_text(content)
        mapping[str(file)] = str(copy)
    overlay = path / "overlay.json"
    overlay.write_text(json.dumps({"Replace": mapping}))
    cmd = ["go", "test", "-race", "-count=1", "-json", "-run", "^" + name + "$",
           "-overlay", str(overlay), "./engine/internal/usecase", "-artifacts", "-outputdir", str(path)]
    log = path / "run.jsonl"
    with log.open("w") as stdout, (path / "stderr").open("w") as stderr:
        code = subprocess.run(cmd, stdout=stdout, stderr=stderr).returncode
    rows = [json.loads(line) for line in log.read_text().splitlines()]
    end = {r.get("Test", ""): r["Action"] for r in rows if r["Action"] in ("pass", "fail", "skip")}
    failures = mismatch if stage == "old-expectations" else set()
    expected = {name + "/" + c: "fail" if c in failures else "pass" for c in names}
    expected[name] = expected[""] = "fail" if failures else "pass"
    assert code == int(bool(failures)) and end == expected, (stage, code, end)
    assert "DATA RACE" not in log.read_text()
    for c in failures:
        errors = [r.get("Output", "") for r in rows if r.get("Test") == name + "/" + c]
        assert sum("Disposition:submitted" in x and "want local_only" in x for x in errors) == 1
    reports = list(path.rglob("clipboard-echo.json"))
    assert len(reports) == 1
    report = json.loads(reports[0].read_text())
    assert report["passed"] == (not failures) and sorted(report["cases"]) == sorted(names - failures)
    assert rule.read_text() == source and case.read_text() == oracle
    results["runs"].append({"stage": stage, "exit": code, "passed": len(names - failures),
                            "failed": sorted(failures), "ruleSHA256": sha(edits.get(rule, source).encode()),
                            "testSHA256": sha(edits.get(case, oracle).encode())})
    print(stage, code, sorted(failures), flush=True)
(out / "result.json").write_text(json.dumps(results, indent=2) + "\n")
PY
```

Compare the printed directory's `result.json` to the supplied result
on the same toolchain. Compare case names and verdicts when the Go version
differs. The baseline artifact must contain the same 15 passing cases.
Only scratch files are written by the overlays.

</details>

## Remaining acceptance

### Final W8–W9 verification report (2026-12-14, commit `343a37684`)

#### 1. Identity

| Item | Value |
| --- | --- |
| Reference baseline | `a6fd2cfac118dd70a95a3b21477d7ff8111d1dc3` (Engine tree `fad8f68f8865ed58146bfddb1593fd5f8e4a679d`) |
| Final candidate | `343a37684ef4d690f21bfb65e2ecf483c01b60f4` (Engine tree `f4ec2867e00472237ffb328e00123585ace057e5`, branch `session/65415996`) |
| Toolchain & host | `go1.27.4 darwin/arm64` (Apple M4) |
| Public build variants | `tags=""` and `tags="unic_e2e"` |
| Delivery scope | Local verified checkpoints only (no release, push, or pull request) |

#### 2. Ownership & Static / Documentation Gates

- **`engine/internal/usecase/` retired completely**: deleted all `usecase` files, removed `"usecase"` from `tools/enginecheck/main.go`, and wired `engine.New` directly to concrete domain owners across the strict acyclic DAG (`fault`, `ids`, `events`, `runtime`, `transport` -> `policy`, `content`, `operations` -> `observability` -> `plugins` -> `history`, `devices` -> `delivery` -> `submission` -> `clipboard` -> `receive`).
- **`make arch-check BASE=a6fd2cfac`**: **PASSED** for both `tags=""` and `tags="unic_e2e"` (zero `apidiff` incompatibilities, zero SDK named type-identity changes, zero disallowed import edges).
- **`go run ./tools/docscheck`**: **PASSED** (`docscheck: ok`, 0 errors; 2 pre-existing unrelated warnings in `docs/architecture/desktop-benchmark.md` and `docs/architecture/real-machine-testing.md`). All 6 affected live architecture code maps updated and verified with `Docs-Verified` trailers.
- **SDK root single-call review (`99` bodies)**: all single-call bodies in root `engine/` are public SDK boundary conversions (mapping internal types/errors to public SDK types and vice versa) or admission-guarded owner delegations (`admitVal`/`admitErr`).

#### 3. Whole-Engine & Per-Package Complexity Cost

| Package | Production files | Functions | Decisions | Cognitive | Single-call | Share of Engine decisions |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `engine` (SDK root) | 12 | 266 | 96 | 117 | 99 | 1.5% |
| `engine/internal/delivery` | 27 | 370 | 1,357 | 1,488 | 38 | 21.6% |
| `engine/internal/receive` | 12 | 187 | 614 | 679 | 33 | 9.8% |
| `engine/internal/observability` | 20 | 208 | 559 | 609 | 20 | 8.9% |
| `engine/internal/transport/relay` | 13 | 138 | 545 | 633 | 1 | 8.7% |
| `engine/internal/plugins` | 16 | 147 | 522 | 562 | 25 | 8.3% |
| `engine/internal/devices` | 9 | 141 | 455 | 487 | 22 | 7.3% |
| `engine/internal/content` | 16 | 138 | 448 | 506 | 8 | 7.1% |
| `engine/internal/history` | 14 | 124 | 442 | 513 | 7 | 7.0% |
| `engine/internal/submission` | 7 | 85 | 313 | 352 | 9 | 5.0% |
| `engine/internal/clipboard` | 9 | 89 | 302 | 295 | 15 | 4.8% |
| `engine/internal/transport/lan` | 9 | 82 | 282 | 324 | 3 | 4.5% |
| `engine/internal/policy` | 4 | 35 | 125 | 139 | 4 | 2.0% |
| `engine/internal/runtime` | 8 | 65 | 121 | 127 | 4 | 1.9% |
| `engine/internal/operations` | 2 | 31 | 64 | 75 | 3 | 1.0% |
| `engine/internal/events` | 2 | 14 | 24 | 23 | 0 | 0.4% |
| `engine/internal/fault` | 1 | 7 | 4 | 4 | 1 | 0.1% |
| `engine/internal/ids` | 2 | 3 | 0 | 0 | 0 | 0.0% |
| **Total Engine** | **183** | **2,130** | **6,273** | **6,933** | **292** | **100.0%** |

- **Target comparison**:
  - SDK root target (`<= 20 files / <= 200 decisions`): **PASSED** (`12 files / 96 decisions`).
  - Whole-Engine target (`<= 5,700 decisions / <= 5,800 cognitive`): **OPEN (documented residual cost)**. Following structural simplification across `observability`, `plugins`, `policy`, `runtime`, `devices`, `history`, `submission`, `receive`, `clipboard`, `content`, `delivery`, and `transport/relay` (deduplicating cross-domain audit builders into `observability`, replacing enum switches with read-only maps, dropping redundant nil hook guards, adopting `cmp.Or`/`slices.Min`, and flattening high-nesting helpers), Engine totals dropped **below the paused snapshot** (`6,363 / 6,994`) to **`6,273 / 6,933`** — down **`-824` decisions (`-11.6%`)** and **`-2,140` cognitive complexity (`-23.6%`)** vs baseline (`7,097 / 9,073`), with no domain exceeding `21.6%` of decisions (vs `53.1%` in paused `usecase`). Remaining cost lives inherently in protocol and lifecycle state machines (`delivery` LAN+Relay+hedge+handoff+continuation, `receive` ingress dedup+staging+inbox, `observability` audit+perf+redaction, `transport/relay` chunking+crypto+scheduling, `plugins` lifecycle+RPC+Lua/external). Per the plan, all external behavior and readability are preserved rather than shifting branches outside `engine/` or obfuscating control flow.

#### 4. Behavior, Drills, Compatibility & Performance Evidence

| Check | Result | Notes |
| --- | --- | --- |
| Full repository `TMPDIR=/private/tmp go test -race ./...` | **PASSED** (`6m8s`, exit 0) | Every package in repo passed under `-race`; `./engine/...` has 310 top-level passes, 0 failures, and the same 8 opt-in env-gated skips as baseline (`+14` new domain/drill/regression tests). |
| 9/9 single-owner rule-change drills (`-race`, Go `-overlay`) | **PASSED (36/36 stages)** | Re-verified on the final `usecase`-free tree (`./engine` and `./engine/internal/delivery`); every drill passed `control`, `negative-control`, `changed-rule`, and `restored` with zero data races and zero working-tree edits. Clipboard echo negative control failed solely on `rich-text-fingerprint` and `plain-to-rich-projection` (13/15 pass, 2/15 expected fail). |
| W0 4-scenario differential traces (`ref` vs `candidate`) | **PASSED** | Initial W9 run caught a real regression: `submission.Service.submissionChangedLocked` omitted `ValidExternalID`, causing `ObserveClipboard` (`obs:...`) to emit 2 extra `EventSubmissions`. Fixed in `3dbc87855` with regression test `TestObserveClipboardDoesNotEmitSubmissionEvents`. Re-run produced **0 diff** on `local-copy-no-route`, `cancelled-inbound-transfer`, and `failed-host-write`; `mixed-route-dispatch` matched all state, targets, receipts, outcomes, and ordering (with 1 optional async `audit` refresh hint inside the shared 150 ms throttle window). |
| Bidirectional profile reopen compatibility (`cand -> ref` & `ref -> cand`) | **PASSED** | Disposable profile created with paired trusted device + authorized binding, rich-text history + tags, and 300 KiB external history blob reopened cleanly across revisions in both directions, preserved all state/blobs, and accepted new post-reopen commits. |
| 4 CLI process workflows (`UNIC_E2E=1 go test -race ./e2e/cli`) | **3/4 PASSED; 1 ref-identical fixture defect** | Passed: `TestClipboardObservationProcessesE2E` (`17.12s`), `TestRelayReceiveBufferProcessesE2E/relay-receiver-restarts` (`32.70s`, fixed vs baseline), `TestRelayCrossRouteOrderingProcessesE2E` (`28.25s`). Failed identically to baseline `a6fd2cfac`: `TestSyncPluginWorkflow/{singleton,instances}` (`23.21s`/`24.69s`) due to fixture omitting `os.MkdirAll(n.downloadsDir(), 0700)` (`LESSONS.md` L-015 -> `receive-complete: unavailable`). Diagnostic overlay provisioning `downloadsDir` confirmed bidirectional PNG and file byte-for-byte transfers pass, failing only at line 607 on an unrelated stale CLI config key (`auto_file_max_bytes -> cross_network_file_max_bytes`). |
| 5-case `-race` timing sample (macOS arm64, Apple M4, `./engine` test binary) | **Comparable** | Reference (`a6fd2cfac`): wall median `7.35 s` (`8.27, 7.35, 7.26 s`), peak RSS median `416,514,048` B. Final candidate (`./engine`): wall median `7.38 s` (`8.20, 7.33, 7.38 s`, `+0.4%`), peak RSS median `422,313,984` B (`+1.4%`). |
| `BenchmarkOriginalImageImport` (5 runs median, Apple M4) | **Improved throughput** | **PNG**: `109,902 ns/op`, `28,645.57 MB/s` (`+18.3%` vs ref `130,036 ns/op`), `3,156,174 B/op` (`-169 B`), `22 allocs/op` (`+2`). **JPEG**: `838,693 ns/op`, `1,121.66 MB/s` (`+30.1%` vs ref `1,091,265 ns/op`), `50,863 B/op` (`+66 B`), `58 allocs/op` (`+2`). **TIFF8MiB**: `5,579,425 ns/op`, `1,503.49 MB/s` (`+67.0%` vs ref `9,318,837 ns/op`), `37,404 B/op` (`-1 B`), `59 allocs/op` (`+1`). |

#### 5. Post-Audit Remediation & Re-Verification (`0e9425e87`..`436f4dd98`)

Independent audit review identified 7 concrete behavioral issues (3 rewrite regressions and 4 baseline defects) and 3 remaining architectural issues. Every issue was reproduced test-first (TDD) and fixed in a single-topic commit:

| Category | Commit | Root Cause & Fix | Regression Test (`-race`) |
| --- | --- | --- | --- |
| P1 Regression: Send queue cancellation race | `0e9425e87` | `Scheduler.Enqueue` checked `j.err()` before locking `Scheduler.mu`; moved check inside `s.mu.Lock()` before modifying `q.pending` or preempting `q.active`. | `TestSchedulerEnqueueCancelledWhileWaitingForLockDoesNotReplacePending` |
| P1 Regression: Invalidated apply ticket still pins receipt | `c378728f8` | `clipboard.Service.IsPinnedLocked` omitted `!cur.Invalidated()`; added guard so released receipts can be dismissed immediately after suspend/resume. | `TestInvalidatedApplyDoesNotPinReceived` |
| P2 Regression: Subscription snapshot JSON `null` vs `[]` | `e2e3f78b9` | `cloneState` used `append([]T(nil), ...)` turning non-nil empty slices into `nil`; switched to `slices.Clone` so `GetState` and `SubscribeEvents.Snapshot` JSON match byte-for-byte. | `TestSubscribeSnapshotMatchesGetStateJSON` |
| P1 Baseline (0066 §237): Uncertain post-body write auto-retries | `21cadc71c` | `peerDelivery.stream` hardcoded `uncertain=false` in `NextAction` instead of propagating `peerSendSource` `awaiting_receipt`; propagated `sendAttempt{result, authorized, uncertain}` so lost receipt after body write stops after 1 attempt with `failed`/`local_written`. | `TestPeerSendDoesNotAutoRetryAfterAwaitingReceipt` |
| P1 Baseline: Premature storage quota release | `b48880bca` | Deleting/evicting history lowered `hist.Bytes` while `content.Blobs` kept retired blobs on disk for active leases/readers; added `Blobs.RetiredBytes()` charged in `Store.shortfallLocked`, atomic transition in `RefreshLocked`, `DetachOwned`, and pinned-blob exclusion in `Retention`. | `TestRetainedHistoryBlobCountsAgainstStorageQuota` |
| P1 Baseline: `PairCandidate` conflict persists retry request | `0f9d982c5` | `PairCandidate` persisted `RequestCandidate` before `startPairing` checked runtime state and `RequestID` conflict; moved persistence into an acceptance hook invoked only after new pairing admission. | `TestPairCandidateConflictDoesNotPersistRetryRequest` |
| P2 Baseline: `UpdateSettings` allowed after `Stop` | `ae42a2812` | `UpdateSettings` and `UpdateHostCapabilities` used `AdmitMutation` (open in `Stopped`); added `AdmitConfigMutate` (allowed only in `Created` or `Running`) plus locked phase check per `engine-contract.md`. | `TestStoppedEngineRejectsSettingsAndCapabilitiesMutation` |
| Arch: Decouple `history.Maintainer.SweepTick` | `57613658f` | Removed `SweepLAN` and `RetryCandidates` from History; gave Delivery (`LANSweepEvery`) and Devices (`CandidateRetryEvery`) independent timers managed by `runtime.Controller`. | `TestCandidateRetryIsIndependentOfHistorySweepCadence` |
| Arch: Unify Receive occupancy & LAN commit/cancel boundary | `db6060de7` | Routed LAN file receives through `startReceiveRoute` with `Route.Seal()` atomically under `rt.Lock` with `PublishHistoryLocked` (removing `startReceiveOp`), and unified wire/hedge/catch-up occupancy claims and releases under one `rt.Lock` critical section. | `TestLANReceivePostCommitDiscardRejectedAfterSeal`, `TestLANReceivePreCommitDiscardCancelsBeforeSeal`, `TestUnifiedClaimReceiveAtomicOccupancyAndRollback` |
| Arch: Retire legacy Delivery orchestration wrappers | `436f4dd98` | Deleted `DispatchHost`, `SubmissionDispatch`, `backendReadiness`, `plannedPeerSend`, `peerDelivery`, and `scheduledPeerSend`; collapsed into single `Dispatch` (`PublishLocked`/`AbandonLocked`/`Release`, returning `PreparedDispatch`) and single `peerTarget`. | Delivery/submission/publication/peerflow `-race` suite |

**Re-verification at `436f4dd98`**:
- `make arch-check BASE=a6fd2cfac`: **PASSED** for both `tags=""` and `tags="unic_e2e"` (`SDK root: 12 / 266 / 96 / 117 / 99`; `All Engine: 183 / 2,146 / 6,331 / 7,008 / 293`).
- `TMPDIR=/private/tmp go test -race -count=1 ./...`: **PASSED** (`6m8s`, 0 failures, 0 races across all repository packages).
- 9/9 single-owner rule drills (`-race`, Go `-overlay`): **PASSED (36/36 stages, `4m54s`)**.

#### 6. Risks at the `436f4dd98` checkpoint

See the [working tree follow-up](#working-tree-follow-up) for the later
LAN, transport and CLI results. The entries below record the earlier run.

1. **Whole-Engine complexity numeric target & honest accounting**: `6,331 decisions / 7,008 cognitive` (after adding the 7 bug fixes and domain-independent timers) remains above the proposed `5,700 / 5,800` ceiling (`-10.8% / -22.8%` below baseline `7,097 / 9,073`) and is explicitly left open rather than compromising correctness or readability. Note also that mechanical table-driven validation formatting (such as `firstRuleError` in `engine/internal/plugins/spec.go`, which shifted decision counts from 78 to 44 while preserving the same validation rules) improves readability only and is **not** counted as eliminated business complexity.
2. **Environment-gated tests**: the 8 opt-in env-gated Engine tests (`TestLANDirectExplicitFilesEndToEnd`, `TestPhase1*`, `TestPhase2*`, `TestRelaySharedWorkerE2E`) and physical multi-device acceptance remain outside local automated runs.
3. **Pre-existing CLI fixture defects**: `e2e/cli/sync_plugin_workflow_e2e_test.go` (`downloadsDir` provisioning and stale CLI config key at line 607) predates 0066 on `a6fd2cfac` and is tracked outside Engine scope.

### Earlier progress checkpoint (2026-12-14, W0–W7 domain ownership & 9/9 rule drills)

- **W0 reference freeze (`a6fd2cfac118dd70a95a3b21477d7ff8111d1dc3`, `go1.27.4 darwin/arm64`)**:
  - Both SDK builds (`""`, `unic_e2e`) passed.
  - Reference `./engine/...` race suite: 296 top-level passes, 0 failures, 8 opt-in env-gated skips.
  - Reference five-case race timing: wall median `7.35 s` (`8.27, 7.35, 7.26 s`), peak RSS median `416,514,048` bytes.
  - Reference CLI workflows reproduced and both failures diagnosed:
    1. `TestRelayReceiveBufferProcessesE2E/relay-receiver-restarts`: stale fixture on `a6fd2cfac` expected two offline transfers to auto-download even though `relay_catchup.go` already performs single-newest automatic catch-up and durably skips older transfers (`relay.skipped_backlog`).
    2. `TestSyncPluginWorkflow/{singleton,instances}`: fixture omits `os.MkdirAll(n.downloadsDir(), 0o700)` while `n.env()` passes `UNIC_E2E_DOWNLOADS_DIR=n.downloadsDir()` (`LESSONS.md` L-015), causing file receive-complete to return `unavailable`.
  - All three contract questions resolved against `a6fd2cfac` and live SDK/host code (Q1: saved Relay route admits offline peer; Q2: `recv:` is reserved/unused and ingress creates no submission record; Q3: preserve 3-field `ObservationResult`).
  - Four normalized public-SDK traces (`local-copy-no-route`, `mixed-route-dispatch`, `cancelled-inbound-transfer`, `failed-host-write`) captured and matched against candidate.
- **Completed W1–W7 ownership cuts & static/runtime verification**:
  - `make arch-check BASE=a6fd2cfac`: **PASSED** for both `tags=""` and `tags="unic_e2e"` (zero `apidiff` changes, zero SDK type-identity breaks, zero dependency violations).
  - Current AST totals: SDK root `{Files:12 Functions:268 Decisions:50 Cognitive:54 SingleCall:60}` (under `<=20 files / <=200 decisions`), All Engine `{Files:199 Functions:2009 Decisions:6435 Cognitive:7073 SingleCall:206}`.
  - Full candidate `./engine/...` race suite: **309 top-level passes, 0 failures, 8 opt-in env-gated skips**.
  - Candidate five-case race timing: wall median `6.83 s` (`7.52, 6.83, 6.81 s`), peak RSS median `302,563,328` bytes (~27% lower RSS than reference).
  - Candidate `BenchmarkOriginalImageImport` (5 runs, Apple M4): PNG ~111 µs/op (~28.3 GB/s, 22 allocs/op), JPEG ~0.83–1.81 ms/op (~520–1141 MB/s, 58 allocs/op), TIFF8MiB ~5.48–5.77 ms/op (~1453–1530 MB/s, 59 allocs/op).
  - **All 9/9 rule-change independence drills passed all 4 stages** (control, negative control, single-owner change, restored control) under `-race`.
- **Open items required before W8/W9 acceptance**:
  - Complete retirement of `engine/internal/usecase/` (79 production files remaining) by moving remaining cross-domain orchestration into `observability`, `plugins`, `history`, `devices`, `delivery`, `receive`, `clipboard`, and `submission` and wiring `engine.New` directly to concrete owners without `usecase.Node`.
  - Bring whole-Engine complexity from `6,435 decisions / 7,073 cognitive` down within the proposed `<= 5,700 decisions / <= 5,800 cognitive` targets (or document any justified residual cost).
  - Update live architecture/contract code maps and verify `go run ./tools/docscheck` once the final owner layout lands.
  - Run full repository `TMPDIR=/private/tmp go test -race ./...`, cross-revision profile reopen compatibility, and all four CLI workflows (`e2e/cli`).

Use the proposed root limits of 20 files and 200 decisions, and whole-Engine
limits of 5,700 decisions and 5,800 cognitive complexity. Review each
single-call body for a necessary public conversion. Require zero public
breaks, a single writer per fact, the deletion checks and the rule drills.
Include any relocated behavior in the measurements. No numeric target
authorizes removing a behavior, changing a contract or hiding a branch.

## Failure inventory

- A named SDK type changes identity, a build tag hides a method or a core package imports a host.
- Stop races admission, startup or suspension. A late worker outlives storage.
- A replaced offer is redeemed, an old timer clears a new code or a revoked session can send.
- Automatic filtering bypasses a restriction, or an explicit empty target list becomes broadcast.
- A replay processes twice, cancellation loses a lease or a failed commit releases a parked send.
- Eviction removes a live blob, skips a pin or races annotation reservation.
- A stale route overwrites a receipt, a retry gets a new transfer identity or a late target settles twice.
- A duplicate installs twice, a discard loses a race or a temporary receipt acknowledges durable storage.
- A late clipboard acknowledgement poisons the next epoch or a genuine local copy is suppressed.
- Plugin replacement leaves work alive, absent plugins do work or subscribers miss publication.

## Whole-engine acceptance procedure

Run on each revision from a clean worktree. Use a private output directory
outside the checkout. Keep the first failure. Compare test names and outcomes,
including skips. Do not publish raw logs containing private fixture data.

```sh
set -eu
umask 077
export TMPDIR=/private/tmp
out=$(mktemp -d)
printf '%s\n' "$out"
go test -race -count=1 -json ./engine/... >"$out/engine.jsonl"
UNIC_E2E=1 go test -race -count=1 -json ./e2e/cli \
  -run '^Test(ClipboardObservationProcessesE2E|RelayReceiveBufferProcessesE2E|RelayCrossRouteOrderingProcessesE2E|SyncPluginWorkflow)$' \
  -artifacts -outputdir "$out" >"$out/cli.jsonl"
(
  package=./engine
  if test -f engine/internal/usecase/submission_test.go; then
    package=./engine/internal/usecase
  fi
  go test -race -c -o "$out/engine.test" "$package"
  for n in 1 2 3; do
    /usr/bin/time -l "$out/engine.test" \
      -test.v -test.run '^Test(CommitContentSeparatesCommitFromSync|ReceiptInUseIsNotEvictedOrExpired|PeerSendReceiveLoopback|HistorySurvivesRestartAndKeepsFiles|StopExternalPluginLiveAndRestart)$' \
      >"$out/time$n" 2>&1 || exit 1
    test "$(grep -c '^--- PASS: Test' "$out/time$n")" -eq 5 || exit 1
  done
)
```

Keep the original failing output when a command exits. Run independent
checks separately with the same private output directory. Capture stdout,
stderr, exit status and test artifacts. Never commit raw traces or fixture
payloads.

Check the five exact sample names before timing. If they span packages,
build their test binaries separately and account for the extra process
startup. A missing or skipped case invalidates that timing. Keep the
process-level fixtures and their public observations fixed across both
runs. Report wall time, peak RSS, allocations and throughput independently.
Use a separate workload for the latter two. Do not infer them from timing.

For a fixed import workload, compare both builds with identical Go
toolchains and machine conditions. Use the same benchmark inputs. Report
ns/op, MB/s, B/op and allocations/op separately. An import workload does
not represent network throughput. For transfer workloads also capture
payload size, route, time to first progress, time to receipt and peak
retained bytes under the same network profile.

```sh
go test -run '^$' -bench '^BenchmarkOriginalImageImport(PNG|JPEG|TIFF8MiB)$' \
  -benchmem -count=5 ./engine >"$out/import-bench.txt"
```

On the candidate run `make arch-check BASE=a6fd2cfac`. It loads both SDK variants from the
Git archive and working tree, checks feature imports, and counts all non-test
Go files including platform variants. Decisions are gocyclo minus one per
declared function. Cognitive complexity uses gocognit. Single-call bodies
are review candidates and include conversions. They are not an exact count
of pure forwarding. The five-test sample includes process and database
startup. Its median is a local observation, not a throughput benchmark.


Also run `go run ./tools/docscheck` and the repository race suite with
`TMPDIR=/private/tmp go test -race ./...` on macOS. Inspect both public
builds, including `unic_e2e`. Verify named types, method sets, stable
errors and JSON. Test wire exchange against a peer on the reference and
reopen copied, disposable profiles in both directions. Never use a live
profile for a compatibility exercise. Compare per-case names across
packages. A zero-test success, fixture skip or newly missing platform
is an open item.
