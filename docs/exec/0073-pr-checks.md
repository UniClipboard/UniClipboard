# PR check selection audit

This audit records the checks before enabling Desktop race for changes
that also edit architecture pages on [draft PR #3365](https://github.com/UniClipboard/UniClipboard/pull/3365).
See the [trigger rules](../architecture/releases.md#pr-check-trigger-boundaries)
for the current behavior.

## Selection replay

The classifier at `fec358aaae147f9acf5837f23cf0721304322c15` matches
both the initial PR base `51a40813e177465751621af6054da6ae24762424`
and the updated base `c5328ffe974dad2dd4e4c3c36d961177565e983b`.
For the 100 first-parent changes ending at `9a2e3b6237d1397ba021bb318ffc0e5ec9cc06e5`,
77 selections matched and 17 widened. New coverage applied to the
planner in #3274, root benchmark Go files in #3209 and 15 changes to
`pool`, `devloop` or `tools/issuebus/`. The latter inputs had no separate
owner in the classifier. The remaining six changed only the race package
scope. The replay kept all previous jobs, extra cases and CodeQL languages.
These first-parent comparisons measure the policy on historical changes.
They do not reproduce the original event payloads.

## Historical PRs

A separate replay compared the original PR paths and counts with six
reconstructed preview trees and the matching two-parent merge tree for
#3362. Only the race scope changed in each comparison. The first six PRs
also appear in the history sample. The replay used the original job logs
and receipts without rerunning those jobs.

A second pass used the 14 actual GitHub preview commits for the seven
PRs below, #3364 and #3366 through #3371. It verified the checkout tree
and both parents from the detection logs. The pinned classifier matched
all 193 recorded outputs. The first three runs predate the race flag.
The coverage revision matched the pinned selections in all 14 previews.
The proposed rule changed only the race flag for the seven PRs below.
The other seven kept their selections. Count the table entries only once.

The saved metadata for #3364 gave a different base from the logged
preview. The comparison used its actual first parent. Substituting
the saved base stopped detection before it wrote any output. The
original event payload was unavailable.

For the seven runs in the table, the audit matched the checkout and jobs.
It enumerated the Linux amd64 packages with cgo and race enabled and
compared the entire root list with the job log. It checked both smoke manifests against each tree's
catalogue and timing data. The 14 archives contain 78 passing case receipts.
The two shards were disjoint in each run. #3362 included
`history-delete-selection` once. The seven runs passed 117 of 118 selected
jobs. The [#3362 docs job](https://github.com/UniClipboard/UniClipboard/actions/runs/50485009971/job/155775032125)
required a verification trailer for `desktop-runtime.md` in the PR body.
The commit contained it. The PR body did not.

Times are seconds. Ubuntu and macOS sum job durations for PR checks only.
Elapsed covers creation to last update. Race delay covers creation to the
start of Go race. Package counts exclude the separate UI shards and include
packages with no test files. The Desktop selection includes the recorder.

| PR and attempt | Root | Desktop | Cases | Ubuntu | macOS | Elapsed | Race delay |
|---|---:|---:|---:|---:|---:|---:|---:|
| [#3208](https://github.com/UniClipboard/UniClipboard/actions/runs/49261290940/attempts/1) | 149 | 38 | 11 | 3672 | 363 | 785 | 53 |
| [#3263](https://github.com/UniClipboard/UniClipboard/actions/runs/49604191706/attempts/1) | 174 | 38 | 11 | 4324 | 347 | 981 | 31 |
| [#3290](https://github.com/UniClipboard/UniClipboard/actions/runs/49789878270/attempts/1) | 174 | 38 | 11 | 4535 | 384 | 771 | 20 |
| [#3328](https://github.com/UniClipboard/UniClipboard/actions/runs/50081930995/attempts/1) | 177 | 38 | 11 | 4460 | 434 | 840 | 43 |
| [#3335](https://github.com/UniClipboard/UniClipboard/actions/runs/50162210411/attempts/1) | 177 | 38 | 11 | 4572 | 354 | 701 | 50 |
| [#3354](https://github.com/UniClipboard/UniClipboard/actions/runs/50452438287/attempts/1) | 186 | 44 | 11 | 4541 | 446 | 998 | 81 |
| [#3362](https://github.com/UniClipboard/UniClipboard/actions/runs/50485009971/attempts/1) | 186 | 44 | 12 | 4578 | 403 | 985 | 28 |

All rows use attempt 1. Two earlier #3208 runs were cancelled
([first](https://github.com/UniClipboard/UniClipboard/actions/runs/49259234489)
and [second](https://github.com/UniClipboard/UniClipboard/actions/runs/49260815830)).
The table excludes those runs. Historical memory job definitions differ.
These timings do not measure savings.

## Rollout on the draft

| PR checks | Head | Ubuntu | macOS | Elapsed | Race delay | Outcome |
|---|---|---:|---:|---:|---:|---|
| [Initial comparison](https://github.com/UniClipboard/UniClipboard/actions/runs/50489915609/attempts/1) | `09491c7a0f3e` | 5385 | 801 | 894 | 40 | Rejected |
| [Recorder correction](https://github.com/UniClipboard/UniClipboard/actions/runs/50491861617/attempts/1) | `5566f8939642` | 4494 | 866 | 904 | 49 | Rejected |
| [Recorder comparison](https://github.com/UniClipboard/UniClipboard/actions/runs/50493785774/attempts/1) | `56fa80228b81` | 4954 | 832 | 964 | 46 | Passed |
| [Fixture comparison](https://github.com/UniClipboard/UniClipboard/actions/runs/50495534512/attempts/1) | `038a8db15bfe` | 4581 | 813 | 1046 | 262 | Passed |
| [Coverage first](https://github.com/UniClipboard/UniClipboard/actions/runs/50497724401/attempts/1) | `de768830b5a6` | 4874 | 825 | 1116 | 162 | Passed |
| [Stale base](https://github.com/UniClipboard/UniClipboard/actions/runs/50503173075/attempts/1) | `1508cac6f1bf` | 63 | 0 | 43 | Skipped | Rejected |
| [Updated base](https://github.com/UniClipboard/UniClipboard/actions/runs/50504685081/attempts/1) | `97094ee992b0` | 5466 | 791 | 1030 | 49 | Passed |

The base classifier scheduled the first four runs. The sender reached
43,501,440 bytes during the first service check. The strict limit was
32,000,000 bytes. A separate review found a missing package. In an isolated copy,
adding a Desktop page failed the recorder's `TestPreviewPagesStayInSync`.
The next comparison included the recorder but failed the root Engine test
`TestHybridRelay0040DuplicateProbeAckAbandonsProbe`. The retained log tail
omitted the assertion and the second phase did not start. The failing test name came from the
archived JSON. A focused local run passed. The causes of the two
hosted failures remain unresolved. Product code and budgets stayed unchanged.

The next two runs added a failure summary with test names and source
locations. They ran both race scopes on the same preview within each run.
Both matched all 14 shared classifier outputs. The fixture comparison
added triggers for the local DERP server, Text Tools, Loopback, macOS
settings data and source capture. The `pr-checks-plan-1` and `race-comparison-1` artifacts identify
the revisions and the uncached phases.

| Passing run | Preview | Packaging |
|---|---|---|
| Recorder | `8e886ef9d610cee2ade29f41f3fb392b8cd89902` | [8 jobs](https://github.com/UniClipboard/UniClipboard/actions/runs/50493785687) |
| Fixtures | `8999fbb7446c1f8c78419e4d72cd207912a2f9b9` | [8 jobs](https://github.com/UniClipboard/UniClipboard/actions/runs/50495534474) |
| Coverage first | `2406a5756d011537e22985b4e8c9119d163c9c1e` | [8 jobs](https://github.com/UniClipboard/UniClipboard/actions/runs/50497724404/attempts/2) |
| Updated base | `e0d35bcba7e43ce3a9183781649f86841459de2e` | [8 jobs](https://github.com/UniClipboard/UniClipboard/actions/runs/50504685046/attempts/1) |

Each uncached comparison ran 186 root packages and retained 44 in the
Desktop selection. The retained set had 28 packages with passing tests and
16 with no tests. All 409 passing and nine skipped test results matched
their root counterparts. The coverage revision enabled the additional checks
and kept root race for mixed changes. Both that revision and the updated
draft yielded 83 unchanged and 17 wider selections. All seven preview selections
matched.

Each passing run completed all 19 selected PR jobs, including both shards
with 11 unique smoke cases in total. The four skips were queue schema
preflight and three merge-group calls for docs-site, Linux metadata and
release. Each PR check run used attempt 1. The draft changed
the workflow itself and required broad coverage throughout. The queue,
manual and push scenarios used local event fixtures.

One run on `1508cac6f1bf` stopped before integration tests. The event
base was `51a40813e177`. The first parent of preview
`9601923b6cb4bfe667b26efc35dce460eb81d5e7` was `c5328ffe974d`.
The planner rejected the mismatched parents. The docs check also
detected stale source snapshots in `overview.md` and `releases.md`.
Thirteen downstream jobs were skipped. The [separate package workflow](https://github.com/UniClipboard/UniClipboard/actions/runs/50503173070/attempts/1)
selected every target. All eight jobs passed. Replaying the stale event
produced no PR outputs. Updating the draft from the new base produced a
different preview with the identical tree
`c3a25cb7dac3cc01b357af2081c81447cd53c4a7`. Both checks passed
without relaxing either guard.

The [first coverage packaging attempt](https://github.com/UniClipboard/UniClipboard/actions/runs/50497724404/attempts/1)
passed seven jobs. The macOS Intel job could not resolve `nodejs.org`
during `actions/setup-node@v6`. Packaging did not start on that runner.
The second attempt ran the full workflow on the same revision. Its eight
job IDs and seven artifacts were checked separately from the first attempt.

## Single-file comparison against main

The three classifiers used the same 1,633 single-file trees. In this sample
the candidate retained every job selected by the original main classifier.
It added coverage for 121 inputs. The table counts files that select
each check. A single input can select several checks.

| Check | Original main | Candidate | Added |
|---|---:|---:|---:|
| Lint and Go race, each | 1,561 | 1,633 | 72 |
| Desktop smoke | 1,273 | 1,304 | 31 |
| Desktop UI race | 1,375 | 1,391 | 16 |
| Production headless | 854 | 858 | 4 |
| Service memory | 918 | 920 | 2 |
| Desktop idle memory | 1,439 | 1,442 | 3 |
| Full DesignSpec | 465 | 465 | 0 |

The two successful uncached comparisons and the updated draft had
identical Git modes and object IDs for all 1,633 inputs, `go.mod` and
`go.sum`. The comparison excludes files read only at runtime.

The 72 new race inputs include 64 under `tools/bench`, six under
`tools/uipreview`, one relay command and one i18n checker. Every
previously selected race input kept its original package scope.
All CodeQL language sets matched. These figures describe selection.
They do not count executed tests or estimate time saved.

## Checks before enabling the mixed rule

- A purpose-only case edit can leave the generated Desktop catalogue stale. The smoke runner still listed the selected cases. The new detection step accepted the original catalogue and rejected a stale one on each of the seven historical trees and the draft tree. The repository docs step accepted the original PR description, rejected an invalid verification trailer and accepted the restored description. This replay used a local copy of the event.
- For a Linux amd64 target with cgo and race enabled, `go list` reported 187 packages including the separate UI package. Each of the 1,633 source, test and embedded files had its own two-parent preview. Only the mode of that file changed. The coverage and proposed classifiers ran separately on the same trees based on `1508cac6f1bf`. Both selected root race for 1,038 files and Desktop race for 595. All job scopes matched. The inventory does not discover arbitrary runtime file reads.
- The 76 local workflow cases differed in four places. The component and page, Desktop and page, PR edit and advanced base cases switched to Desktop race. No other job scope changed. All nine package selection cases matched.
- On the updated draft, the Linux race test list contained 199 top-level UI tests. The two ordinary job filters selected 73 and 118 disjoint names. Both jobs passed. The logs do not give a separate receipt per ordinary test. The remaining eight names belonged to DesignSpec. Light and dark each logged 612 passing combinations. The third shard covered the other seven DesignSpec tests.
- Running the workflow's package step in a temporary checkout with an extra package kept 44 packages when the extra package had no Desktop import. A production import, test import and external test import each restored the complete list of 187 package arguments including the temporary importer. Removing the recorder or supplying an unreadable package stopped selection.
- Replaying #3354 with one additional Engine edit restored root race, headless acceptance and service memory. Repository docs, UI race, full DesignSpec, smoke and Desktop memory stayed selected. The Desktop component shortcut only skipped smoke when the component changed alone.

## Repeat the #3362 comparison

Start with a disposable full checkout of the revision that introduced
this report. Keep its revision in `policy` and read the cases from #3362.
The separate script in the copy uses the new policy on the original
two-parent merge.

```sh
policy=$(git rev-parse HEAD)
git switch --detach fec358aaae147f9acf5837f23cf0721304322c15
git show "${policy}:tools/ci/pr_changes.py" > tools/ci/candidate.py
python3 -B tools/ci/pr_changes.py --pull-request --base HEAD^1 --head HEAD
python3 -B tools/ci/candidate.py --pull-request --base HEAD^1 --head HEAD \
  --pr-head "$(git rev-parse HEAD^2)" --changed-files 15
make -s desktop-e2e-list SUITE=smoke INCLUDE_CASES=history-delete-selection SHARD=1/2
make -s desktop-e2e-list SUITE=smoke INCLUDE_CASES=history-delete-selection SHARD=2/2
```

Compare common outputs. Only `desktop_race_only` changes from `false` to
`true`. Each shard lists six cases. The second includes
`history-delete-selection`. Use the historical artifacts to verify execution.
