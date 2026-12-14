# 0066 · Engine rewrite implementation plan

**Implementation status — W0–W9 completed on `session/65415996` (commit `343a37684`).**
`engine/internal/usecase/` is retired, all 9 single-owner rule drills and W8–W9
verification checks are recorded in [0066-engine-verification.md](0066-engine-verification.md#final-w8w9-verification-report-2026-12-14-commit-343a37684).
The proposed whole-Engine complexity ceiling (`5,700` decisions / `5,800`
cognitive) remains explicitly open at `6,273 / 6,933` (below the paused snapshot
and `-11.6% / -23.6%` vs baseline) to preserve full contract compatibility and
readability. No release, push, or pull request is part of this delivery.

## Assignment

Replace the internals of the in-process Engine while preserving the SDK,
named Go types, stable errors, observable behavior, wire protocol, storage,
authentication, cryptography and explicit pairing approval. A rule change
must require knowledge of only its owning domain. Reduce the number of
independent decisions and writable states across the entire system.

Read these documents in order.

1. [Decision and state ownership](../decisions/proposed/0066-engine-use-cases.md) defines the model from contracts and observable behavior. Start with the ownership table and the publication rules.
2. [Replacement register](0066-engine-replacement.md) identifies the old objects, branches and workflows to remove. It also records which implementations merit reuse. A candidate for reuse still has to pass its behavior checks.
3. [Verification record and commands](0066-engine-verification.md) gives the current measurements, known failures, required rule changes and isolated echo experiment. The [machine-readable receipt](0066-engine-echo.json) accompanies that experiment.

The public SDK constructs typed owners, converts values and errors, and
exposes the public methods. **No internal module may accept the complete
SDK wiring or acquire all the remaining business rules.** This includes a
renamed `usecase`, a broad interface, a generic executor and an unrestricted
callback registry. Moving a branch to a different receiver earns no credit.

## Start here

| Input | Identity | How to use it |
| --- | --- | --- |
| Stable behavior reference | Commit `a6fd2cfac118dd70a95a3b21477d7ff8111d1dc3` on the current branch at handoff. The Engine tree is `fad8f68f8865ed58146bfddb1593fd5f8e4a679d`. | Freeze this revision as the sole comparison point. Do not import measurements or production code from an earlier 0066 branch. |
| Paused implementation | Local working directory on `session/65415996`. The Engine tree including untracked files is `784a1fcc64f854ef9c4d315548f6674b8e1dde52`. | Use the inventory to recover validated pieces and test fixtures. The paused `usecase` package is rejected as a target architecture. |
| Implementation workspace | One independent working tree for the replacement. | Keep the reference and paused work intact. Integrate each finished business slice on one path. Keep one final delivery. |

The paused tree and these documents are working-directory changes. A
checkout of the reference commit alone lacks them, including the new
architecture checker and the moved tests. Transfer the working snapshot
with untracked task files or use the shared checkout. A tree hash identifies
content. It is insufficient to fetch unpublished files from another clone.

Verify the sources before writing. This example uses a disposable Git index
to include untracked Engine files. It leaves the working index untouched.

```sh
set -eu
base=a6fd2cfac118dd70a95a3b21477d7ff8111d1dc3
git rev-parse --show-toplevel
git status --short --branch
test "$(git rev-parse "$base:engine")" = fad8f68f8865ed58146bfddb1593fd5f8e4a679d
scratch=$(mktemp -d)
(
  export GIT_INDEX_FILE="$scratch/source.index"
  git read-tree "$base"
  git add -A -- engine
  tree=$(git write-tree)
  git rev-parse "$tree:engine"
)
```

If the printed tree differs, identify the intervening changes and refresh
the affected inventory first. Never reset the shared working tree. Capture
the full candidate identity at every comparison, including changes to
fixtures, tools and production code outside `engine/`.

## W0 deliverables

- A reference checkout, a candidate workspace and a manifest with both identities. Use a clean reference process for every comparison. Isolate each profile, database, inbox and ephemeral endpoint.
- A trace for a local copy with no route, a mixed-route dispatch, a cancelled inbound transfer and a failed host write. Capture request replay, history, operations, event order, durable reopen state and released resources. Compare normalized identities and relative order. Preserve distinctions between absent and empty fields, terminal codes and receipt stages. Keep private data out of traces.
- A record of original failures, skips, fixture differences and commands. Start from the [case map](0066-engine-verification.md#case-map). Reuse genuine external assertions when internal fixture names or packages change. Explain any pending disagreement before replacing the affected behavior.
- A reviewed list of which behavior each reused component preserves. Apply the [failure inventory](0066-engine-verification.md#failure-inventory) before writing each slice. Treat the current source as evidence of behavior only where the external contract permits it.

## Implementation sequence

One person owns the integration order. Assign an entire business outcome
to a change, including callers and tests. Multiple people can prepare
independent evidence in parallel. Do not split the same mutable state
between contributors. The [deletion conditions](0066-engine-replacement.md#replacement-order-and-deletion-condition)
apply at every step.

| Step | Work and ownership | Exit evidence |
| --- | --- | --- |
| W0 · Freeze behavior | Capture both SDK builds, public response shapes, durable reopen behavior, event ordering, failure cases and performance on the reference. Compare the paused fixtures with their originals. Resolve the [three contract questions](../decisions/proposed/0066-engine-use-cases.md#contract-questions-that-affect-implementation) from real observations. | A replayable manifest names every case, input revision, toolchain, result, skip and first failure. Explain the two failing process scenarios. Keep the baseline available unchanged. |
| W1 · Runtime and SDK | Give Runtime the generation, admission and shutdown boundary. Make the operation index a passive lookup with separate retention clocks. Register subscriptions with snapshots. Direct completed SDK methods to their owners. | Stop during startup drains. A cancelled waiter cannot abort cleanup. A stopped instance still serves allowed reads. Overflow emits one resync. No general operation setter remains. Run the [Runtime drill](0066-engine-verification.md#w1-runtime-admission-during-stop). |
| W2 · Content and History | Implement one reference and reservation ledger. History owns durable mutations, search, eviction, imports and derived assets. Remove shadow byte credits and outer retention selection. | Delete a record while reading. Fail a commit after reserving space. Verify unchanged old data, accurate release and durable restart. Run the History drill. |
| W3 · Devices and Policy | Separate trusted paths and enabled channels from content permissions. Make a grant valid only for its attempt and connection. Delete peer and backend copies of filter rules. | Require two-sided approval. Reject stale approval and revoked grants. Verify channel leave failure, explicit bypass limits and global disable. Run both Devices and Policy drills. |
| W4 · Delivery and transport | Replace all outgoing orchestration together. Delivery owns registration, queues, route choice, retry budget, receipt, outcome and send hold. Transport reports evidence and owns protocol I/O. Remove each legacy send coordinator and status conversion. | Prove no premature release, no blind body retry, mixed receipts and distinct mailbox outcomes. Preserve a local commit on sequence failure. Run Delivery and Relay drills. |
| W5 · Receive | Converge all ingress on one authenticated installation. Delete per-route commit and discard lifetimes. Retain only protocol-specific framing, staging and proof. | Competing routes publish one item. Verify discard on both sides of commit, restart dedup, temporary receipt without consumption and independent manual catch-up. Run the Receive drill. |
| W6 · Clipboard and Submission | Own the observation epoch, echo evidence, ticket, command result and replay. Delete alternate local commits, action-specific sends and second application flags. | Verify local-only history, simultaneous copies, opt-in cancellation, replay after lease release, failed host write and resend without duplicate content. Repeat the Clipboard drill on the replacement. |
| W7 · Plugins, Events and Observability | Remove access to the central receiver. Restrict plugins to their declared capabilities and invocation lifetime. Finish the revision stream, observer isolation and redacted diagnostics. | Confirm enabled, disabled and missing provider behavior, replacement rollback, bounded observers, no new telemetry exposure and no secret-bearing outputs. Run the [Plugins drill](0066-engine-verification.md#w7-plugin-instance-concurrency). |
| W8 · Prove deletion | Audit production paths, internal interfaces, root type conversions and build-tagged variants. Repeat the [review of authority inside each owner](0066-engine-replacement.md#review-authority-inside-each-owner) across all packages. Update dependency checks and live code maps to the actual implementation. | No `usecase` or equivalent, no unused wrappers, no duplicate writers, no feature switch, no leftover old flow. This is a residual audit. Previous rows must already have deleted replaced code. |
| W9 · Compare and deliver | Run differential public E2E, race, compatibility, resource and performance checks. Reconcile all [nine rule changes](0066-engine-verification.md#rule-change-and-independence) and the complete implementation metrics. | One report lists all evidence, failures, skipped environments, measured differences and unresolved risks. No unexplained external change or unverified ownership claim can be marked accepted. |

### Operating rule for every change

1. Select one observable rule. Write down its input, single writer, irreversible point, failure modes and release obligations. Name the old fields and decisions that will disappear.
2. Establish the original externally observed result with the existing E2E fixture. Where coverage is absent, define the failing end-to-end scenario before production code. Preserve the first failure. Do not add a test solely to preserve a private object.
3. Implement the owner and update callers. Delete its previous path in the same change. If the old and new responsibilities cannot be separated, replace them together. Keep unrelated work intact.
4. Compare the same public observations. Exercise a temporary rule change in isolation and restore it. Record changed production paths separately from test expectations. A second owner needed for one rule means the boundary failed.
5. Record the evidence and create a reviewable, reversible commit for the completed work. Keep normal hooks enabled. Do not wait until W8 to remove a duplicate path. Do not introduce migrations for unreleased work.

### Example of a complete handoff for W4

Trace a peer send from registration through the last content reader.
Select an authorized direct peer with negotiated receipts. Drop the
connection after the last body byte. Expect failure with `local_written`
retained and no automatic second body. With a legacy peer the same write
completes successfully. A verified discard must stay discarded. A durable
Relay result proves storage only.

The reviewer should be able to find the single outcome decision in
Delivery, the transport evidence at the boundary, and no equivalent rule in
History, Operations, diagnostics or the SDK. To verify independent recovery,
change only Delivery's safe survivor budget in an isolated copy. The number
of authorized attempts must change. The uncertain-write case must remain
unchanged. Attach the two traces with private data removed and the list of
deleted branches.

## Acceptance and reporting

The proposed targets are at most 20 root production files, 200 root
decisions, 5,700 Engine decisions and 5,800 Engine cognitive complexity.
Count new helper packages and any behavior moved out of Engine. Report
the largest packages individually. Inspect each forwarding candidate for
a necessary SDK function. Keep all external behavior even if a target is
missed. Explain the remaining cost and leave the target open.

Use this short record for each step. A directory move without a removed
decision or an independent behavior check is incomplete.

| Evidence | Required content |
| --- | --- |
| Identity | Step, owner, reference and candidate commits or trees, Go version, platform, build tags and relevant fixture versions |
| Behavior | Case names, original and candidate observations, negative control, restored control, first failures and reasons for skips |
| Ownership | One writer per fact, outcomes controlled by each receiver, competing events, publication and cleanup, deleted fields and branches, remaining readers and changed production paths |
| Cost | Whole-tree and per-package decisions and cognitive complexity, single-call review, latency, throughput, allocations and peak memory for identical workloads |
| Decision | Passed, failed or unverified per claim, unresolved contract questions, location of reproducible evidence and rollback commit |

A public behavior discrepancy requires evidence and explicit approval
before changing the contract. A normal implementation defect should be
fixed against the contract. Keep protocol, database and SDK compatibility
as independent checks. No release, push or pull request is part of this
handoff.
