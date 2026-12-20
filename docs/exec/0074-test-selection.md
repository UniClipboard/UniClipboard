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

## Scope

A skipped test is unverified. Exit status alone does not establish that an
assertion ran. Runtime dependencies behind helpers or platform-specific
commands can escape static analysis. Manual device acceptance, externally
provided plugins and privileged default-branch reporting require separate
evidence.
