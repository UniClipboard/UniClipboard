# Develop a benchmark

Use the [unic-bench skill](../../.agents/skills/unic-bench/SKILL.md) to decide when to measure. See the [runner architecture](../architecture/desktop-benchmark.md#unified-benchmarks) for profiles, compatibility and verdicts.

For cache, clipboard or sync memory work, use the [memory comparison procedure](memory-benchmark.md) to pair resident memory with delivery timing and correctness checks.

## Decide what is missing

Write one measurable question. Specify the operation, lifecycle state, dataset, timed boundaries, unit, direction, correctness oracle and failures that invalidate a sample. Examples include a stale cache hit, an incomplete result, a missing process, a failed cleanup or a different clock domain. Define these before writing an isolated fixture.

| Evidence needed | Smallest change |
|---|---|
| Existing operation, scale and metric | Reuse the registered workload |
| Same operation and scale, missing observation | Extend the owning collector and validate the additional observation |
| Same operation, materially different scale or state | Add a deterministic workload variant and distinguish its dataset in reports |
| Distinct operation or lifetime with recurring regression risk | Add a selectable scenario |
| One investigation with no lasting use | Use temporary diagnostics outside the product and remove them after diagnosis |

For example, a change to history search may recommend commit and retention. Neither times a search. For a new search feature, seed deterministic rows outside the timed window, query through the real API, measure through result materialization and verify ordered IDs against expected matches. Include both hits and misses. Separate cold and warm requests. If the old revision lacks search, record the first standard result without a delta. This is a design example, not a registered workload.

## Implement the smallest complete path

1. Start with an existing end-to-end fixture. Prefer external timers and OS sampling. For internal attribution, reuse Go benchmarks, pprof, test overlays or an existing probe build. Verify that the intended binary actually produced samples. Keep production and instrumented measurements separate. Avoid permanent hot-path counters. Follow the repository approval rule before changing a public contract.
2. Register a stable group and ID in [Catalog](../../tools/bench/internal/scenarios/catalog.go). Specify purpose, track, dataset, metrics, prerequisites, side effects and default membership. Keep expensive or device-dependent work explicit. Update [profile planning](../../tools/bench/cmd/unic-bench/profiles.go) when windows differ. Make the actual workload match the plan.
3. Trace [execution](../../tools/bench/cmd/unic-bench/measure.go) into the owning package. Engine uses [isolated builds](../../tools/bench/internal/enginebench/run.go) and [parsers](../../tools/bench/internal/enginebench/metrics.go). Service and Sync use [servicebench](../../tools/bench/internal/servicebench/run.go). Desktop uses the [native runner](../../tools/bench/internal/scenarios/runner.go). Check dispatch, binary selection and prerequisites. A catalog entry alone does not implement a workload.
4. Exercise the real path with synthetic data and private profiles. Verify results and expected counts before accepting samples. Fail on a missing metric, skipped operation or incomplete cleanup. Keep artifacts under the supplied round directory. Exclude clipboard bodies, addresses and credentials. Return [sample.Metric](../../tools/bench/internal/sample/metric.go) with a stable name, unit and direction. For example, a lower-is-better duration can use `sample.Metric{Name: "query_ms", Unit: "ms", Value: elapsed.Seconds() * 1000}`.
5. Reuse source capture, warm-up, alternating order, statistics, rendering and checksums. Avoid separate launchers and custom report formats. Keep metrics unassessed until a justified rule exists. If a definition changes, ensure old evidence fails compatibility checks.
6. Update [affected](../../tools/bench/cmd/unic-bench/affected.go) for relevant product paths. Verify that the new ID appears even when optional. Keep remote runs explicit. Document the workload in its owning architecture page.

## Verify through the built command

Set `ID` to the actual registered ID and `BASE` to the recorded starting commit. The example below uses an existing local workload. Use a new output directory on every attempt.

```sh
set -eu
ID=engine.selection
BASE=$(git rev-parse HEAD)
mkdir -p .cache/bench
out=$(mktemp -d "$PWD/.cache/bench/author-XXXXXXXX")
echo "$out"
./bench list --json >"$out/list.json"
jq -e --arg id "$ID" 'any(.scenarios[]; .id == $id)' "$out/list.json"
./bench affected --base "$BASE" --json >"$out/affected.json"
./bench plan "$ID" --json >"$out/plan.json"
./bench doctor "$ID" --json >"$out/doctor.json"
./bench run "$ID" --quick --json >"$out/run.json" 2>"$out/run.stderr"
jq -e --arg id "$ID" '.complete and (.completed | index($id) != null) and .verdict == "insufficient_evidence"' "$out/run.json"
dir=$(jq -r .artifacts.directory "$out/run.json")
(cd "$dir" && shasum -a 256 -c SHA256SUMS)
```

For automatic recommendation checks use a real matching change or an isolated Git fixture. Check the reason without `--add`. Inspect unmatched paths. Verify the measured operation, sample counts, units and direction in the JSON and the offline report. Complete a standard comparison against a compatible baseline or a standard initial run for a new feature. Run [CLI acceptance](../../tools/bench/acceptance.sh) when changing shared behavior. Keep first failures and unexecuted platforms visible.
