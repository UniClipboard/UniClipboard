---
name: unic-bench
description: Use proactively when implementing features, debugging slow operations or resource growth, changing hot paths, startup, storage, rendering, caches, concurrency or sync, and when creating or reviewing benchmark coverage.
---

# Performance checks

Register native scenarios with the owning suite. Declare any new runtime
reads of shared files, cross-language fixtures and built subprocesses in
[the PR ownership manifest](../../../tools/ci/pr_owners.json). Include the
job that runs the workload. Keep unresolved inputs broad. Run
`python3 -B tools/ci/pr_selection_e2e.py` after changing these declarations.
Check the actual execution report for the expected workload and result.

For cache, clipboard or sync memory work, use the [memory comparison procedure](../../../docs/guidelines/memory-benchmark.md) to pair resident memory with delivery timing and correctness checks.

## Before editing

For shared optimizations, trace Linux, macOS and Windows services and the
in-process Android and iOS engines. Share policy across affected hosts.
Isolate and explain differences
required by OS facilities, such as process memory counters. A gate's host
requirements only describe where it runs. Report native results, build-only
checks and missing coverage separately for each affected platform.

For Desktop Helper UI changes, follow the [idle memory checks](../../../docs/architecture/desktop-benchmark.md#helper-ui-idle-memory-checks).
The fixed `desktop.helper-memory` gate alone cannot verify the incremental
cost of a hidden interaction or memory retained after dismissal.

1. Identify the operation, input scale, expected outcome and suspected cost. Start from the symptom even with a clean tree. Skip prose, translations and changes without a plausible runtime effect.
2. Record `BASE=$(git rev-parse HEAD)` and `git status --short`. Keep this SHA across intermediate commits. For branch review use the target merge base. Existing edits are part of a working-tree candidate. Capture a pre-edit run if they affect the operation. Never reset them or attribute their effect to this task.
3. Run `./bench list --json`. Match purpose, dataset, track and metrics against the operation. Inspect the fixture if coverage is unclear. For a performance bug, reproduce the symptom on the original inputs and keep the first evidence. A paired comparison can reconstruct a clean committed baseline later.
4. For a recurring gap, follow the [development guide](../../../docs/guidelines/benchmark-development.md). Prefer reuse, then extend a metric, then extend the workload, then add a scenario. Keep one-off diagnostics temporary.

## After editing

1. Run `./bench affected --base "$BASE" --json`. Check reasons and unmatched paths against task scope. Include symptom-based choices with repeated `--add ID`. Treat broad group matches as candidates. A history write workload cannot establish search latency. Reassess after fixes.
2. Use `./bench plan ID --json` and `./bench doctor ID --json` for the smallest relevant selection. Check effects, platforms and missing prerequisites. Run authorized isolated checks without waiting for a benchmark request. Respect explicit testing limits. Use desktop interaction and physical devices only within existing authorization. Never substitute local sync for unavailable devices.
3. Choose the measurement below. Use a comma-separated selection only for compatible environments. Keep other resource-intensive jobs idle during comparisons.

| Situation | Action |
|---|---|
| History and Go allocations on Linux, macOS and Windows | Run `./bench run service.text-memory,service.search-memory,service.alloc-memory --json` for 60 CLI writes, 10,000-row search and allocation ceilings. |
| Image memory on Linux, macOS and Windows | Run `./bench run service.capture-memory,service.alloc-memory,service.sync-memory --json` and `./bench run service.auto-memory --json` for native automatic sync. Use `service.sync-soak` and `service.auto-soak` for 52 batches each. Linux needs Xvfb and xauth. Check [mobile bindings](../../../e2e/CASES.md) separately for Android and iOS. |
| Native memory limits on macOS ARM64 | Run `./bench run service.memory-gate --json` for the thirteen daemon windows, [`desktop.helper-memory`](../../../app/desktop/prototype/helper/README.md#pr-memory-check) for the resident Helper or `./bench run desktop.idle-memory --json` for authorized visible History checks. Use one fixed pass without profile flags. |
| Focused daemon diagnosis | Select `service.audit-memory` or `service.reconnect` for fixed windows. Use `service.image-paired` for both image tracks. |
| Low risk or initial diagnosis | `./bench run ID --quick --json` for a smoke check |
| Hot path, repeated work, regression or optimization | `./bench compare ID --base "$BASE" --json` with standard repetitions |
| New behavior absent on the base | `./bench run ID --json` to establish the first baseline |
| Sustained growth or leakage | Use `--soak` when the scenario exercises the relevant lifetime and the run fits the task |
| Existing evidence | `./bench compare BASE.json CANDIDATE.json --json` after checking compatibility |

Run native memory checks serially. Keep the clipboard unchanged. Do not stop the user's processes without permission. A fixed check fails at or above its byte limit, even when a baseline used more memory. Inspect the native receipts under `candidate/<id>/1/` after any failure.

## Delivery

Use the executable directly to preserve exit codes. Keep stderr separate. Check `complete`, `skipped`, `verdict`, `findings` and `unassessed`. Preserve the first failure and its partial artifacts. Investigate before retrying. Verify `SHA256SUMS` inside the returned directory with `shasum -a 256 -c SHA256SUMS`.

Report the operation, environment, input hashes, harness identity, settings, counts, spread, applicable rule and outcome. Link the manifest, JSON and HTML. Identify unresolved gaps, missing platforms and any unrelated edits affecting attribution. Keep private profiles and raw diagnostics local. Never infer improvement from a quick, incomplete, incompatible or unassessed result.
