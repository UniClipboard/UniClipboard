# 0073 · Diff-based PR checks

- 状态：已归档（2026-12-19）
- 落地：[PR check trigger boundaries](../../architecture/releases.md#pr-check-trigger-boundaries), [Repository overview](../../architecture/overview.md), [Memory checks](../../architecture/desktop-benchmark.md#fixed-native-memory-checks)
- Scope — Job selection inside [PR checks](../../../.github/workflows/pr-checks.yml) and the diff reader shared with [package acceptance](../../../.github/workflows/package-acceptance.yml).
- Accepted on 2026-12-19.

The [selection audit](../../exec/0073-pr-checks.md) records the comparisons
and the replay command for both classifiers. Review added the preview
recorder to Desktop race because its test reads Desktop sources without
importing them. Detection also checks the generated Desktop catalogue when
smoke is selected. The original package counts and CLI example below
describe the baseline.

## Decision

Use the complete PR diff to select jobs. Within each job, use only the
changes that affect its inputs to select scope. Keep one planner in
[`tools/ci/pr_changes.py`](../../../tools/ci/pr_changes.py). Keep the workflow
responsible for event identity, permissions, scheduling and checking results.
Run checks against the exact candidate tree. Recalculate the plan on every
event, including edits to the PR description. The [docs failure on #3357](https://github.com/UniClipboard/UniClipboard/actions/runs/50457774395/job/155690115265)
depended on missing verification trailers in the PR body.

For example, changing a Desktop view and its architecture page should select
the Desktop Go packages and still validate the documentation. Adding one
Engine file should restore the root package set. Changing the font installer
alone should exercise all three jobs that use it.

## Evidence and objective

At `9a2e3b6237d1397ba021bb318ffc0e5ec9cc06e5` the workflow already classifies
the merge preview. The direct PR race shortcut tests **every** path for the
Desktop prefix. The classifier also ignores all of `tools/ci/` for Go tests
and omits `.golangci-strict.yml` from its lint inputs. The package workflow
alone compares the original PR and preview path sets.

Replaying the classifier at that revision on the last 100 first-parent
changes gave 60 without Go race, 38 with root race and two with Desktop
race. Six of the 38 changed only Desktop files and an existing architecture
page. The original PR and logged preview path sets agreed for all six
(#3208, #3263, #3290, #3328, #3335 and #3354). This estimates eligibility
under one policy revision. Only the three runs below are used for timing.

The three matches after the current Desktop shortcut landed in #3293 had
these final-head results. Times are seconds from attempt 1. Job time uses
start to completion. Workflow time uses creation to last update.

| PR and run | Go race | Workflow | Last job to finish |
|---|---:|---:|---|
| [#3328](https://github.com/UniClipboard/UniClipboard/actions/runs/50081930995/attempts/1) | 753 | 840 | Desktop E2E smoke (2) |
| [#3335](https://github.com/UniClipboard/UniClipboard/actions/runs/50162210411/attempts/1) | 592 | 701 | Bench memory (macOS ARM64) |
| [#3354](https://github.com/UniClipboard/UniClipboard/actions/runs/50452438287/attempts/1) | 672 | 998 | Desktop E2E smoke (2) |

The first objective is to reduce unrelated runner work while covering every
consumer. The 2,017 race seconds include necessary tests. None of these
three runs ended on the race job. Measure elapsed time separately.

## Bind the diff to the candidate

Use the existing full checkout. Verify the checked-out SHA against the event.
Keep the [GitHub PR merge commit and PR head](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request)
distinct. Record the event, base, head where applicable, candidate, tree,
workflow run and attempt. A matching path list cannot authorize reuse of
another run. For #3354 the preview and squash had the same four changed
paths, but #3355 advanced the base before the squash.

| Event | Comparison | Execution |
|---|---|---|
| Direct PR | Verify preview `M` has parents `B` and `H` matching the event base and PR head. Compare `git diff B...H` with `git diff B M`. | Run against `M`. Strict lint uses `B`. Always run repository docs against the event's PR body and tip. |
| PR targeting a queue | Same two comparisons. Read the target branch rules as today. | Keep preflight, including the schema check when Go tests are selected. Preserve lint, docs, CodeQL and memory conditions. Defer integration to the group. |
| [Merge group](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#merge_group) | Verify ancestry and compare the group base to its head. | Plan the whole group. Keep repository docs and the applicable docs-site, Linux metadata and release calls. Disable direct PR shortcuts. |
| Push to main | Compare `before` to the pushed SHA when available. | Preserve the push trigger and run all core checks on a missing base. |
| Manual dispatch | No diff required. | Preserve all core checks. Keep dedicated manual and nightly workflows separate. |

Read [Git raw diffs](https://git-scm.com/docs/git-diff) with
`--raw -z --no-abbrev --no-renames --no-ext-diff --ignore-submodules=none`.
Use exact repository-relative paths, modes, statuses and object IDs. A move
contributes both the deleted source and the added destination. Compare the
two PR **sets**. Separately compare the rename-aware original file count
with the event count, as package acceptance does. Counts alone cannot prove
coverage. For example, [#3328](https://github.com/UniClipboard/UniClipboard/pull/3328)
had six logical files and seven paths after expanding the move from
`desktopui/image.go` to `desktopkit/app_icon.go`.

- A wrong checkout, invalid parents, invalid group ancestry or unreadable branch rules fail detection. A wider plan cannot fix a wrong revision or execution mode.
- Incomplete or divergent evidence disables narrowing. Run every applicable core check, all CodeQL languages where enabled and all platform targets in an invoked package workflow. Preserve additional isolated Desktop cases from the union of both path sets. If a missing path set prevents enumerating required cases, fail PR detection. Keep the package workflow's all-platform fallback independent.
- A proven empty PR diff still runs detection and repository docs. An unknown diff must never become a successful empty plan.

## Select work by consumer

Collect all matching consumers for each change. Take the union of jobs,
languages and case IDs. For race use the widest requested scope (`off`, `desktop`, `root`).
For DesignSpec use `off`, `smoke` or `full`. Apply an exception only after
examining the complete diff. Keep strict lint's changed-line diagnostics.
Run whole selected packages and scenarios, including their unchanged tests.

| Input or condition | Proposed effect inside PR checks |
|---|---|
| Only repository prose or release metadata | Keep detection and repository docs. Preserve the standalone release checks for matching metadata. |
| Desktop plus edits to existing architecture pages | Allow Desktop race on direct integration PRs. Keep the original paths for all other checks. |
| Shared runtime, service or Engine | Keep root lint and race. Preserve the current headless, Desktop, DesignSpec and memory consumers and their transport exclusions. A shared input overrides Desktop narrowing. |
| Changed isolated Desktop case | Keep both smoke shards and add the case exactly once. Reuse the [runner's catalogue](../../../app/desktop/e2e/run.py) to resolve eligibility and remove duplicate header parsing from the planner. Validate removals against the remaining registry. Exclude guest and LAN cases. |
| [Plugin installation fixture](../../../e2e/cli/plugin_install_e2e_test.go) | Select production headless E2E for the mirror fallback case. The ordinary race run skips it without `UNIC_E2E=1`. A fixture alone has no service memory impact. |
| `.golangci-strict.yml` | Select Lint, including strict configuration loading, even with no Go source change. |
| `tools/ci/install-cjk-fonts.sh` | Select root race, both Desktop UI race shards and full DesignSpec. Each invokes the installer. This dependency alone adds no memory or process tests. |
| Root-module Go files outside the prefix list, such as `cmd/unic-relay/main.go` | Include root lint and race. Identify module ownership on both sides. Keep nested modules such as `bindings/` with their owners. |
| Root `go.mod` or `go.sum`, Makefile, PR workflow or planner changes | Select broad core coverage. Keep the package workflow's own planner trigger. |
| Unclassified build or runtime input | Select broad core coverage and show the unmatched input. Give known external inputs explicit owners. Avoid a blanket exemption for scripts, Markdown or data files. |

**Race proof.** Require a nonempty Desktop test selection. In both diffs,
every path outside `app/desktop/` must be an in-place text modification
of an existing regular `docs/architecture/*.md` file at that depth with
unchanged mode. Use `--numstat -z` to reject binary edits. An added,
deleted, moved or symlinked page disqualifies the exception. Moves inside
Desktop still count both paths. Keep `go mod verify` and the `desktopui`
exclusion. In the existing Go job, use `go list -race` on the candidate
to check imports, test imports and external test imports for consumers
outside Desktop. Widen to root if one appears. Record the effective scope
and fail on an incomplete listing.
At the baseline, Linux amd64 with cgo and race enabled lists 187 root
packages, 44 under Desktop and no such outside importer. Excluding
`desktopui` leaves 186 versus 43 package arguments. These counts do not
measure test duration or detect file reads by scripts.

**Independent conditions.** Evaluate the [desktopkit smoke exception](../../contracts/desktop-e2e-contract.md#entry-and-catalogue)
on the unfiltered diff. A companion architecture page keeps smoke enabled.
Compute UI, DesignSpec and memory selections from the original consumer
rules. A new fixture-only edge to headless must not imply service memory.
Preserve the Helper measurement whenever either memory check runs.
Keep CodeQL's current source-language mapping and all-language fallback,
including workflow YAML. [#3295](https://github.com/UniClipboard/UniClipboard/issues/3295)
also suggests recognizing reference-only edits. [#3287](https://github.com/UniClipboard/UniClipboard/pull/3287)
changed a pinned revision to a moving branch. Equal YAML keys do not prove
equivalent behavior. Leave scan reductions out of this decision.

## Execution and evidence

Keep `Detect affected checks` as the single planning job. Emit the existing
Actions outputs and a human-readable summary from the same validated plan.
Show the revision tuple, comparison counts, fallback reason, each selected
or skipped job, scope and matching input. For #3354 the summary would show
`race=desktop` for the view and locale changes, `docs=run` for the PR,
`smoke=run` for the view and `designspec=full` for UI and i18n.
Use escaped paths and bounded identifiers. Keep patch text and PR bodies
out of the summary. Reject missing outputs, invalid combinations and
empty selected matrices before dispatch. Derive `test` and
`desktop_race_only` from the race scope. Keep one-way dependencies from
the plan to Actions outputs and job conditions.

Keep the workflow name and path for [DevLoop](../../../.github/devloop.yml),
[Daily Alpha](../../../tools/release/prepare_release.py) and the
[memory reporter](../../../.github/workflows/unicd-memory-report.yml).
Extend the existing `Test` result check to cover the planned race and
DesignSpec jobs even when only DesignSpec is selected. Check each direct
dependency's result against its planned state under `always()`. Keep
individual job results. A matrix result alone cannot prove shard membership.
At [delivery review](../../guidelines/devloop.md#pr-and-merge-rules), compare
the plan with the actual job and shard names for the candidate and attempt.
Require every selected job to succeed. A skip needs an explicit unselected
reason. Retain the first failure. Reject missing and cancelled work.

Keep independent Mobile, Nix, packaging, UI preview, React Doctor, docs-site,
Linux metadata and release triggers. They can run alongside PR checks.
The plan cannot start or attest to a standalone workflow that did not fire.
Preserve current branch rules, permissions, UI evidence and approval gates.
Use no privileged checkout of PR code. Compare changes to the planner and
workflow against the base rules during independent review. The candidate's
own report cannot serve as independent approval.

## Alternatives and acceptance

GitHub [path filters](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/trigger-a-workflow#git-diff-comparisons)
can omit matches in large diffs. Keep the PR entry unfiltered. A diff
against the previous push loses earlier changes in the same PR.
[Nx affected](https://nx.dev/docs/features/ci-features/affected) demonstrates
selection by task inputs and dependents. Reuse that principle with Git,
Go and the existing Python classifier. A second build graph would still
need explicit ownership of fixtures, scripts and native inputs.

1. Replay the [existing CLI and workflow selection checks](../../../tools/ci/pr_changes_test.py) on the baseline. Compare the proposed plan in the same detection job without letting it skip work. Preserve a machine-readable comparison with source identities and reasons.
2. Exercise the matrix below through the CLI, Actions outputs and actual selected jobs. Confirm the selected shards and their receipts. Compare the same candidate with broader coverage before enabling a reduction.
3. Enable coverage fixes first. Enable the Desktop race exception only after every plan difference is explained and no required consumer is missing. Revert the narrowing rule on any unexplained omission. Keep the completeness checks.
4. Use the [existing PR audit](../../architecture/releases.md#pr-check-trigger-boundaries) to compare like changes. Report runner seconds by OS, workflow elapsed time, start delays, cancellations and retries separately. Never count an entire narrowed job as saved time.

| Replay | Required observation |
|---|---|
| #3354, then the same inputs plus `engine/options.go` | Desktop then root race. Both retain docs, UI, full DesignSpec, smoke and Desktop memory. The mixed change also selects headless and service memory. |
| Desktopkit Go component alone, then with an architecture edit | Both use Desktop race. Only the first can omit smoke. |
| Strict lint configuration, font installer, plugin installation fixture and relay command individually | Each exercises the consumers listed above. No reliance on a second source edit. |
| Cross-directory rename, missing preview path with equal file count, failed diff, or an affected file late in a large diff | Both endpoints count. Any incomplete comparison prevents narrowing. Never drop changed isolated cases. |
| PR body edit, base advance, merge group and manual run | Recheck docs on edits. Recompute on a new tree. Neither group nor manual execution inherits direct PR exceptions. |
| Skipped selected shard, missing output or cancelled run | No successful coverage receipt. |

### Reproduce one selection

Use a full checkout of `fec358aaae147f9acf5837f23cf0721304322c15` (#3362).
This example falls outside the 100-change sample. Its two-parent merge
has the [checked preview's tree](https://github.com/UniClipboard/UniClipboard/actions/runs/50485009971/job/155775032026).
Read case metadata from that checkout.

```sh
python3 -B tools/ci/pr_changes.py --pull-request --base HEAD^1 --head HEAD
make desktop-e2e-list SUITE=smoke INCLUDE_CASES=history-delete-selection SHARD=1/2
make desktop-e2e-list SUITE=smoke INCLUDE_CASES=history-delete-selection SHARD=2/2
```

The baseline reports 15 paths and `desktop_race_only=false`. The proposed
rule changes that flag to `true`. Both plans must retain full DesignSpec,
both UI shards, Desktop memory and `history-delete-selection` alongside
the 11 smoke cases. The two lists must be disjoint. Listing proves selection
only. Actual execution requires both shard receipts.
