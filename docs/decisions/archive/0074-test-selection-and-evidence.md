# 0074 · Test discovery, dependency selection and execution evidence

- 状态：已归档（2026-12-20）
- 落地：[PR checks](../../architecture/releases.md#pr-check-trigger-boundaries), [Repository overview](../../architecture/overview.md), [Memory checks](../../architecture/desktop-benchmark.md#fixed-native-memory-checks)
- Accepted on 2026-12-20 for PR #3365.

## Context and choice

The [PR planner](../../architecture/releases.md#pr-check-trigger-boundaries)
already verifies both PR path sets and keeps a job plan. A green job can
still omit a package or a scenario. A directory boundary can include many
unaffected packages. Import reachability alone misses a recorder that reads
Desktop source, a Go test that loads a Swift resource and a child process
launched by an acceptance test.

Keep the existing planner, Go toolchain and native suite owners. Compute
Go impact from compiler inputs. Record only the additional relationships
that discovery cannot infer. Keep job selection separate from package
selection. Reuse the existing [E2E entry points](../../architecture/e2e.md).
A second case catalogue would introduce another source of drift.
Neither import analysis nor matching manifests proves that a new behavior
has an adequate assertion. Review that claim separately.

## Ordered implementation and acceptance

### 1. Inventory and evidence before optimization

Discover the active root Go module and top-level tests for the actual
race target. Enumerate UI shards and Desktop smoke from the owning suites.
Keep the current execution scope. Capture Go JSON events and native
manifests, including failure and cleanup. Compare expected and observed
identities independently of the job exit code. A package with no tests,
a skipped test, a deferred job and missing evidence have different meanings.

Produce a local and Actions summary plus machine-readable evidence. Show
base, head, preview, tree, run, attempt, changed paths, reasons, fallback,
planned and observed work, failures, skips, retries, timing and unverified
claims. Retain the first failure. Keep raw private logs out of public output.
Update one PR comment from trusted default-branch code. Use the current
head and validated counts. Never execute code from an artifact or give a PR
checkout comment permissions.

Accept when a real run accounts for the selected packages and smoke cases.
A missing package, case, shard, wrong revision, duplicate or cancelled
execution must stay visible and fail required verification. A partial rerun
can reuse only a completed dependency from the same run and candidate.
Keep job-level evidence explicit where a suite lacks individual receipts.

### 2. Calculate impact without changing dispatch

Read production, internal test, external test, native and embedded inputs
from Go. Follow reverse production imports transitively. A test import adds
the importing test package. Test-only edits select their owner. Track old
and new paths and widen on any unresolved deletion, move, module change or
build constraint. Keep the dedicated UI execution separate.

Accept after comparing the proposed package sets with independent Go test
dependency listings on the same target. Exercise new packages, production
and test imports, embeds, deletion, moves and incomplete graphs. Preserve
the existing execution list throughout this stage.

### 3. Bind runtime inputs to owners

Attach file and process dependencies to real packages, build targets and
existing suites. Reuse native case IDs. Include the preview recorder,
SettingsSchema resources, fixtures and binaries launched by smoke and
headless tests. Validate declarations against the checkout. Keep dynamic
and platform-specific dependencies conservative.

Accept when resource-only and binary-only edits reach their consumers.
Reject missing resources, nonexistent owners, stale declarations and
unregistered cases. An opaque dependency must keep a safe broader scope.

### 4. Enforce ownership

Document the author workflow in AGENTS.md and the E2E and benchmark skills.
Run independent inventory validation for every PR. Detect new unregistered
tests, orphaned cases and undeclared cross-package reads or process inputs
where static inspection can resolve them. Report source locations and the
owner to repair. Keep uncertain inputs visible. Never grant a skip because
a declaration or test disappeared.

Accept after end-to-end negative controls show that invalid ownership both
prevents narrowing and blocks a green result. A new discoverable Go source
or test needs no manual directory entry. An affected behavior without a
known acceptance assertion needs explicit review.

### 5. Prove the difference before switching

Keep the established selection authoritative. Compare uncached executions
of the proposed and broader lists on one candidate, toolchain and target.
Exercise representative strict subsets even when a planner change forces
the PR itself to full coverage. Compare per-package and per-test terminal
states, skipped tests and shard membership. Preserve both sets and the
reason for every exclusion. Verify actual jobs against the original plan.
Separate runner time, elapsed time and queue delay. Claim no savings from
counts alone.

Accept only with zero unexplained omissions, no lost required consumer,
no failed or missing required evidence and passing fault controls. A
difference in failure outcomes requires investigation. Record the compared
revisions, results and residual limits before changing dispatch.

### 6. Enable only proven reductions

Apply the approved subset only to verified direct PRs. Keep every other
job at least as broad as before. Use package impact at L0, the known
module boundary at L1, the whole relevant suite at L2 and all applicable
PR checks at L3 for unknown global inputs, selector changes or inconsistent
diffs. Invalid checkout identity or a missing mandatory path set must stop
detection. Never allow an empty or corrupt list to imply success.

Accept after replaying each fallback, the full override, queue and manual
events, and verifying that the executed list equals the effective plan.
Restore broad execution immediately on unexplained divergence.

### 7. Verify independently after rollout

Run the full eligible inventory independently of the incremental selector
on samples, nightly, before releases and on demand. Keep device authorization
and existing platform workflows intact. Compare against the proposed set
on the same candidate when possible. Preserve any failure outside that set
as a possible omission. Distinguish nondeterminism from a confirmed miss.
Suspend narrowing on adverse or unavailable verification until the applicable
policy has fresh validation.

Accept when a deliberately omitted failing test is caught by the independent
run, the report identifies it and subsequent selection stays broad until
revalidation. Verify the full path without using the incremental output.
Record hosted features that only activate on the default branch as pending
until observed there.

## Boundaries

The initial optimization covers the root Go race job. Keep native, Mobile,
packaging, release, CodeQL, memory, UI, E2E and manual approval gates with
their current owners. Never infer physical device coverage from a Go result.
Use the [documentation verification process](../../architecture/README.md#verification)
and keep execution progress and acceptance evidence separate from this decision.
