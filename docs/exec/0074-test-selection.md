# PR test selection evidence

[PR #3365](https://github.com/UniClipboard/UniClipboard/pull/3365)
keeps the [current job gates](../architecture/releases.md#pr-check-trigger-boundaries)
during the comparison. An implementation commit alone cannot establish
that a narrower list is safe.

## Baseline and discovery

[Hosted run 50583060824](https://github.com/UniClipboard/UniClipboard/actions/runs/50583060824)
tested head `0a2d79d5c1ae8df07d2595810ba5911921c257be` on
`3c02ab57be80ab7ea786ede177f1b7bcb6411148`. The merge preview was
`a02dbae0aa487c2e85df6abb6d3e6f1b9a1b7dcf`, tree
`191e36c981bd2e36c1469b90853f3c5074e2bd1e`. Attempt 1 completed with
eight receipts, 1,166 passes, 141 explicit skips and no missing results.
The root job accounted for 185 packages and 1,096 top-level Go tests.
Both UI shards, both law themes, the other design tests and 11 Desktop
smoke cases matched their plans. The theme runs count separately. The
report records job outcomes for the remaining suites.

## Replay

Use a clean checkout, the Go version in `go.mod`, Python 3 and Git.
Run these commands at the repository root.

```sh
python3 -B tools/ci/pr_checks_e2e.py
python3 -B tools/ci/pr_impact_e2e.py
python3 -B tools/ci/pr_selection_e2e.py
python3 -B tools/ci/pr_evidence_e2e.py
python3 -B tools/ci/pr_audit_e2e.py
```

The first replay uses disposable merge previews and an offline Go module.
The second compares production and test inputs with independent test binary
dependencies. On the initial graph, Linux amd64 had 1,632 compiler inputs
and Darwin arm64 had 1,630. Both matched 99 test binaries. Linux discovery
on the Mac used cross-target listing only. Hosted execution uses Linux.

The ownership replay uses the real repository in a disposable local clone.
It exercises added sources, tests, resources and executable consumers.
Invalid declarations and resolvable undeclared inputs require full execution
and a failed report. The report replay uses real race tests, then damages
the evidence. See `.build/pr-checks-e2e.json` and
`.artifacts/0074/<revision>/`. Keep private logs out of shared reports.

## Paired execution before dispatch

[Run 50584910862](https://github.com/UniClipboard/UniClipboard/actions/runs/50584910862)
tested head `92290fa4c427e276a40b5e9ebe53c92993dea600`, base
`3c02ab57be80ab7ea786ede177f1b7bcb6411148`, merge preview
`8be2ce004c4efdad15adefc9cecca4cb9c80b469`, tree
`e075703928d0652744a21f711dde16d9bf4ceaf4`. Both jobs used Linux amd64,
Go 1.27.4, cgo, race instrumentation and `-count=1` in attempt 1. The
selector edit kept the broad list authoritative. The parallel job used
the same source with representative inputs for Desktop views and translation
assets, the Swift validation fixture, the Link Preview plugin and recorder
tests. The full job still covered every actual change.

| Job | Packages | Passed | Skipped | Failed | Test command seconds |
|---|---:|---:|---:|---:|---:|
| Broad | 185 | 961 | 135 | 0 | 493.52 |
| Proposed subset | 52 | 696 | 133 | 0 | 610.69 |

All 829 retained test statuses and every retained package status agreed.
The other 133 packages were outside the selected build and runtime
dependencies and conservative opaque readers. They contributed 265 passes
and two skips. Both logs end with the Engine package. This single pair on
separate runners shows no time saving and cannot explain the difference.

An additional replay applied the current Linux inventory to the previous
100 first-parent path sets ending at the base. It found a Desktop component
input that reaches the Desktop executable. The [Desktop smoke contract](../contracts/desktop-e2e-contract.md)
explicitly excludes that component-only PR from smoke. Keep the prior
scope when a process consumer and its job policy differ. This replay is
not an execution of historical PRs.

The hosted verifier passed all nine receipts. The eight primary shards
reported 1,166 passes, 141 explicit skips and zero missing outcomes. The
completed dependencies spanned 914 seconds, including 5,965 aggregate runner
seconds and 392 aggregate queue seconds across parallel jobs. This evidence
precedes the dispatch change. It covers the checked target and inputs only.

## Fault controls

At `92290fa4c`, a disposable preview changed the Swift validation fixture
to an invalid object. The narrow list deliberately omitted `plugin/settings`.
All four recorder tests passed. A separate run of both packages failed at
`TestSharedVectors`. The report rejected the green subset and identified
the excluded package. See the retained `missed-consumer/report.json` under
the revision directory after running the ownership replay.

The evidence replay also checks a partial retry. It accepts an unchanged
completed dependency and rejects a newly cancelled dependency or one
without a receipt for its latest execution. A pass-to-skip change in a
paired test is a difference.

## Rollout controls

The isolated audit replay starts a separate Go module without a candidate
list. The full run detects a real failed `TestSharedVectors` while the
limited run passes. The report identifies the missing consumer. An offline
Actions response fixture then checks the history gate after this failure,
a stale run, a missing run, a failed full audit and a fresh success.
The selection replay checks that missing validation and a previous adverse
result retain the original race scope. The executor replay uses a corrupted
subset, runs both original packages and still rejects the plan.

## Independent hosted check

[Run 50587352441](https://github.com/UniClipboard/UniClipboard/actions/runs/50587352441)
tested head `93d2e24104b307933163c2c0771e9386f033c373` on the same base.
The merge preview was `c846eeff44cd776eac8ec5e414a38955e4ed9e82`, tree
`fd7deb7b5da3ef1e25e1f0066ee311df1018c7ae`. The independent job listed
185 packages without consuming the plan. Its package and test outcomes
matched the primary run. The representative subset reproduced all 829
outcomes for 52 packages. No excluded package failed. All ten receipts
matched in attempt 1. The primary totals were 1,166 passes, 141 explicit
skips and zero failures. The broad job took 494.65 seconds, the subset
634.91 seconds and the independent run 643.34 seconds. Both comparisons
show fewer packages. Neither demonstrates a speedup.

## A failure outside the representative subset

[Run 50589217674](https://github.com/UniClipboard/UniClipboard/actions/runs/50589217674)
tested head `9e3254d4c` in preview `89e088e0829274911669919f001143494eb481e5`.
The primary job failed at
`TestPanelClipboardReadFailureKeepsHoldAndReleaseRetriesOnClose`.
The independent job passed that same test. The 52-package sample excluded
`internal/clipboardintegration`. The report rejected the run and identified
the excluded failure and the independent difference. The PR itself kept
full coverage.

The test observed an HTTP request on the server before the client received
the failure and queued the release. Delaying the error response by 80 ms
in a local Go overlay reproduced the failure three times in three attempts.
The test now waits for the panel's existing clipboard ownership check to
clear before closing. The two-second deadline and retry and write assertions
remain in place. Ten delayed runs and thirty normal runs passed under
`-race`. The product code did not change.

[Run 50591142658](https://github.com/UniClipboard/UniClipboard/actions/runs/50591142658)
tested the fix at `5c2c8a006` in preview `563d1dfdfa0884e7712a75345e025ee7c1353f73`.
The panel test passed in both independent executions of all 185 packages.
The primary run took 640.95 seconds. The independent run took 646.24 seconds.
The 52-package comparison took 527.91 seconds and matched all 829 retained
outcomes. The ten receipts showed 1,166 primary passes, 141 skips and no
failed or missing results. Times varied across runners and revisions.
An offline replay of the four report archives checked comment creation,
updates and rejection of stale, duplicate and mismatched runs.

## Review and deployment

Three negative controls failed before the review fixes. First, the planner
identified new job consumers of a shared resource but left their jobs off.
The corrected replay checks the headless job and both Desktop smoke and
UI shards. Second, a 28-day-old sample retried after a new audit escaped
the history check. The reader now examines the complete rerun window and
all pages. The replay checks a late retry, a failure on the second page,
a selector comparison and a new successful audit. Only a strict subset
eligible for activation invokes the history reader. Third, a new Go file
in the test inventory tool initially qualified for package reduction.
The replay requires full coverage, a paired comparison and an independent
audit for new files in this directory.

A disposable checkout of `5c2c8a006` added a parent test that opened
`plugins/examples/settingsdemo/cmd/schema/main.go`. Changing only this file
failed the parent test under `-race`. The original scanner treated all
descendants as local files and the L0 plan omitted that test. The scanner
now checks the nearest enclosing Go package. The same preview requires
L3 and reports the undeclared read. Declaring the dependency selects the
parent test at L0. The ownership replay also checks a directory read
against a declared tree.

Inspect the latest `Verify PR test evidence` summary and the matching
`pr-test-report-<attempt>` artifact. Check the run, attempt, head and
merge preview before comparing results. A skipped test has no assertion
result. A missing expected outcome fails verification. Keep the original
selection with `PR_CHECKS_FULL=true` when investigating a suspected miss.

The scheduled default-branch audit and the trusted PR comment are pending
until the workflow changes are on the default branch. A preview cannot
establish either result. Keep narrowing suspended without that validation.

## Scope

A skipped test is unverified. Exit status alone does not establish that an
assertion ran. Runtime dependencies behind helpers or platform-specific
commands can escape static analysis. Manual device acceptance, externally
provided plugins and privileged default-branch reporting require separate
evidence.

## Follow-up paired rollout

Start from `3b7c7584d` on `ee86f36da`. The fixed first-parent sample
contains 46 empty core scopes, 47 root scopes and seven Desktop scopes.
Four shrink with verified history. Their 114 saved package selections
were offset by one Desktop move that added 141. The current graph gives
9,003 baseline and 9,030 verified selections across the sample.

Extend the existing PR selection replay and evidence runner at E1. Use
a disposable Git index to reconstruct representative changes ending on
the exact CI tree. Keep the real PR broad. Run the previous and proposed
lists with the same race driver and compare them with the independent
root audit. Each stage requires complete packages, identical retained
outcomes including skips, no excluded failures and unchanged separate
suites before dispatch changes. Record command and job durations separately.
Use the checkout and hosted Linux runner as the lab. No devices are needed.

| Stage | Action and negative control | Owner and evidence |
|---|---|---|
| 1 | Restore the Desktop scope for a verified source move. Reject deletion alone, changed constraints, outside readers and missing history. | Extend the ownership replay with the move in #3328. Compare root and Desktop. |
| 2 | Keep proven companion text and the existing component exception from vetoing selection. Keep fixtures, unresolved inputs and independent jobs. | Compare #3337, #3321, #3299, #3276, #3362 and #3292 against their prior scopes. |
| 3 | Resolve Engine runtime inputs. Unknown readers, new commands and changed consumers must retain coverage. | Reuse the graph, process and evidence replays. Compare an unrelated change and a positive Engine dependency. |

### Stage 1. Confined Desktop source moves

[Run 50604193109](https://github.com/UniClipboard/UniClipboard/actions/runs/50604193109)
used head `8dc72437f`, base `ee86f36da` and tree
`8cfb47ad011a4d889661b3f791c79b3ccacdb324` on attempt 1.
The #3328 move kept 44 of 185 packages. All 180 passes and nine skips
matched. No excluded package failed. The full run and independent audit
agreed on 961 passes and 135 skips. No other job or case changed.

| List | Command seconds | Job seconds | Queued seconds |
|---|---:|---:|---:|
| Original root | 654.12 | 701 | 7 |
| Complete Desktop | 60.26 | 111 | 21 |
| Independent root | 451.36 | 497 | 5 |

The full workflow took 1085 seconds including queueing.
The two root jobs illustrate runner variation. The single pair measures
the core job only. The ownership replay kept root coverage for a deletion,
an outside runtime reader and missing validation. A stricter check on modes
and source directives reproduced the identical 44-package list before
activation.

### Stage 2. Companion text and Desktop components

Use each recorded first-parent diff for this comparison. Reconstructing
a parent from old file contents incorrectly included later changes to
`//go:build` in four files for #3321. The experiment therefore takes both
the file set and metadata from that historical pair. It runs the two
package lists on the current merge tree. It does not rerun an old release.
Keep the normal selector active during measurement. Include the two
changed isolated cases in addition to the current smoke list. Require
`TestAuditTransportPathRecording` in the #3299 plan.

[Run 50606187891](https://github.com/UniClipboard/UniClipboard/actions/runs/50606187891)
stopped before comparison. A second source for the smoke output broke
the declared workflow bindings. The reporter correctly rejected the
missing plan. Produce the extra case list in the existing classifier
and preserve its exact binding check. The docs job also required an
updated merge preview after the F-Droid release change on main.

[Run 50606691282](https://github.com/UniClipboard/UniClipboard/actions/runs/50606691282)
used head `b6c921a75`, base `bae0a6e56` and tree
`ea5d16c0b2bbc1bbdf6dc24d24449c4d45e4429c` on attempt 1.
The root and independent jobs agreed on all 185 packages. All six
pairs matched on retained cases and skips. No excluded package failed.
The 13 smoke cases included both extras. The delivery assertion passed.
The report counted 1,168 passes, 141 skips, zero failures and zero missing.
The workflow elapsed time was 1,065 seconds. The jobs ran concurrently.
Rows sharing a starting list use one original measurement on this tree.

| Diff | Packages | Retained pass / skip | Command seconds | Job seconds | Queue seconds |
|---|---|---|---|---|---|
| #3337 | 185 → 39 | 611 / 132 | 646.41 → 552.79 | 692 → 597 | 8 → 214 |
| #3321 | 185 → 72 | 734 / 134 | 646.41 → 611.83 | 692 → 663 | 8 → 219 |
| #3299 | 185 → 85 | 789 / 134 | 646.41 → 484.06 | 692 → 539 | 8 → 316 |
| #3276 | 185 → 43 | 633 / 132 | 646.41 → 592.06 | 692 → 636 | 8 → 285 |
| #3362 | 44 → 24 | 150 / 9 | 88.53 → 57.52 | 127 → 107 | 192 → 271 |
| #3292 | 44 → 20 | 132 / 9 | 88.53 → 79.14 | 127 → 116 | 192 → 8 |

The independent root command took 474.48 seconds. The faster subset
jobs alone do not establish a latency improvement for whole PRs.
Replaying the fixed sample under verified history yielded ten L0 plans
and 8,344 package selections with the #3328 move on the current tree.
Using the historical parent of that move instead gave 8,485 selections.
That earlier tree lacks the current Desktop build test owner. The planner
kept root coverage. All other job scopes matched in both replays.

### Stage 3. Engine runtime evidence

Compare #3337 and #3276 with and without the extra Engine retention.
Repeat #3321 and #3299 as positive controls. Require Engine on both
sides for these changes. Keep the real PR full and check all runtime
groups in the independent audit. Preserve the old execution policy
until every pair and the independent job agree.

Source review found 83 unresolved sites in 33 files. Of these, 80 use
file APIs. Three start commands, including the public dependency check
and two test binary launches. Review also covered the plugin helper in
TestMain, the Link Preview build and the environment-gated worker files.
Four real Engine tests opened all three declared groups locally.
Removing the image tree, plugin schema or Lua examples in turn exposed
four, one and four unaccounted reads. No private test log is published.

[Run 50608986310](https://github.com/UniClipboard/UniClipboard/actions/runs/50608986310)
used head `8aa67f23d`, base `bae0a6e56` and tree
`93c586b3a15b6de5aa66561c874b486212f1de41` on attempt 1.
All four starting lists matched the corresponding Stage 2 package and
test lists. This run executed each side separately. All retained outcomes
matched the original list and the broad run. No excluded package failed.

| Diff | Packages | Retained pass / skip | Command seconds | Job seconds | Queue seconds |
|---|---|---|---|---|---|
| #3337 | 39 → 38 | 302 / 101 | 538.75 → 173.90 | 583 → 218 | 6 → 293 |
| #3276 | 43 → 42 | 324 / 101 | 445.59 → 213.52 | 495 → 264 | 6 → 7 |
| #3321 | 72 → 72 | 734 / 134 | 474.28 → 614.73 | 527 → 659 | 266 → 8 |
| #3299 | 85 → 85 | 789 / 134 | 463.67 → 590.21 | 499 → 631 | 302 → 7 |

The two Quick Panel changes omitted only Engine. Its 309 passes and
31 skips matched the full execution on both original lists. Both positive
controls retained Engine. Their identical lists took 27–30% longer on the
second set of runners. Each pair is one measurement.

The primary and independent root commands took 643.68 and 588.07 seconds.
Both recorded 961 passes and 135 skips across 185 packages. The independent
job opened all three declared Engine input groups with zero unexpected
repository reads. The report verified 18 receipts including 13 Desktop
smoke cases. It counted 1,168 passes, 141 skips, zero failures and zero
missing results. Replaying the receipts with missing, incomplete or
unexpected Engine read evidence failed verification in all three cases.
The original evidence passed before and after those controls.

The workflow took 1,262 seconds including the temporary comparison jobs.
[The starting run](https://github.com/UniClipboard/UniClipboard/actions/runs/50593968719)
took 1,001 seconds. The last test job in both runs was Desktop smoke.
The comparison jobs competed for runners. The workflow times do not
measure a typical incremental PR. Remove all temporary comparison jobs,
fixed historical revisions and forced smoke cases after acceptance.
Keep the regular selector comparison and the independent audit.

### Final replay of the same 100 changes

Use the 100 first-parent diffs ending at `ee86f36da` with the current
Linux amd64 cgo graph. Replay both available and unavailable validation.
The final selectors reproduced every measured candidate list, including
the two unchanged Engine controls. The other 93 changes kept their prior
core package lists. All 100 retained their other job scopes.

| Selection policy | Core package selections | Top-level Go test selections |
|---|---:|---:|
| Before the three stages, verified history | 9,030 | 53,392 |
| After all stages, verified history and #3328 reconstructed on the current tree | 8,342 | 50,642 |
| After all stages, verified history and the actual #3328 parent | 8,483 | 51,549 |

Of the 54 changes with core checks, ten now use L0, up from four.
The reconstructed move adds one L1 case. The other 43 keep root or
broad checks. The 46 changes without core checks still skip that job.
Unavailable validation selects 9,144 packages across the sample.
These are planned counts. The hosted comparisons above executed 11 pairs
for seven changes. Stage 1 returns #3328 to its original Desktop boundary,
which already excluded Engine. The Stage 3 review removes Engine from
the two Quick Panel examples, saving 680 planned top-level test executions.

### Workflow timing after activation

[Run 50611566424](https://github.com/UniClipboard/UniClipboard/actions/runs/50611566424)
used head `d0861e32b`, base `bae0a6e56` and tree
`648c2bcbfc9cad750cc670787595671c6dd9124d` on attempt 1. Compare it
with [run 50593968719](https://github.com/UniClipboard/UniClipboard/actions/runs/50593968719)
on `3b7c7584d` before the three stages. Both used the regular workflow.
Both changed the selector and therefore ran the full root list. All ten
planned shards and their actual package, test and Desktop case outcomes
agreed. Each recorded 1,166 passes, 141 skips and zero failures or missing
results. The activated independent audit observed all three Engine groups
and zero undeclared repository reads.

| Measurement in seconds | Before | Activated |
|---|---:|---:|
| Root command | 494.48 | 641.24 |
| Root job including setup | 550 | 690 |
| Root queue | 19 | 8 |
| Independent command | 640.82 | 618.22 |
| Entire PR checks workflow | 1,001 | 952 |

The last job before reporting changed from Desktop smoke to the macOS
memory checks. The root job took 140 seconds longer even as the workflow
finished 49 seconds earlier. Runner timing and the base revision changed.
This pair cannot establish a general PR latency reduction. Use the
same-tree measurements above for individual package-selection changes.
