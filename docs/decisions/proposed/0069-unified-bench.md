# 0069 · Unified performance benchmarks for developers and agents

- Status — Accepted on 2026-12-15, implemented, pending platform and device acceptance.
- Scope — Engine, Service, Desktop and Sync benchmarks under `tools/bench`.
- Landing pages — [Desktop benchmarks](../../architecture/desktop-benchmark.md) and [real-machine testing](../../architecture/real-machine-testing.md).

## Decision

Extend the existing Go `unic-bench` command. Provide one repository entry point, `./bench`, that builds the executable through the Go build cache and runs it directly. A developer or agent must be able to discover a workload, check prerequisites, compare revisions and locate evidence without reading implementation code.

Share scenario discovery, execution planning, source capture, comparison and reporting. Keep measurement methods with the modules that understand the workload. The commands below describe the target interface. Existing commands remain the operational reference until their replacements pass acceptance.

## Why this change

At `c2bfc9c12`, the [Desktop CLI](../../../tools/bench/cmd/unic-bench/main.go) already supports doctor, seed, run, compare and render. The [scenario parser](../../../tools/bench/internal/scenarios/types.go) accepts eleven IDs while the default suite contains six. A track mismatch can leave a requested scenario without samples. The [Engine runner](../../../tools/bench/engine/README.md) compares committed revisions and maintains its own statistics and receipts. Service checks and [multi-machine sync](../../../e2e/real/README.md) have additional entry points.

Calling `run --suite invalid --json` returned no JSON. The built command exited with 2. Invoking it through `go run` returned 1. Agents cannot reliably distinguish invalid input from a failed measurement through this path.

Adding more Make targets would preserve separate discovery and error handling. Replacing every runner would discard tested platform samplers, automation and clock calibration. Extending the existing CLI lets us consolidate the duplicated work and keep those capabilities.

## Command surface

| Target command | Behavior |
|---|---|
| `./bench list --json` | Enumerate every registered scenario, including optional scenarios and default group membership. |
| `./bench plan desktop --json` | Resolve the exact scenarios, datasets, build modes, repetitions, estimated duration, side effects and missing prerequisites without executing workloads. Mark unknown estimates explicitly. |
| `./bench doctor engine --json` | Check only dependencies needed by the selected workload. Return actionable reasons for unavailable capabilities. |
| `./bench run engine.retention --json` | Run one scenario with its defaults. A group such as `engine` selects its documented default set. |
| `./bench compare engine --base origin/main --json` | Freeze the base and current working tree, measure both and compare compatible results. |
| `./bench compare engine --base e637df662 --candidate 1ad8fbdcc` | Measure two explicit commits using the same benchmark fixtures. |
| `./bench affected --base origin/main --json` | Recommend scenarios from changed paths and return the reason for each selection. Do not execute them. |

Retain explicit comparison of two existing reports, deterministic seeding and offline HTML rendering. Keep report comparison distinct from revision comparison. Preserve existing CI calls until their callers migrate.

### Scenario ownership

Maintain one registry for listing, planning, validation and execution. Each entry declares its stable ID, purpose, supported platforms, prerequisites, estimated cost, desktop interaction, network or device needs, metrics and supported comparison modes. The scenario selects its track, dataset, tags and sampling windows. Reject incompatible explicit selections before running. Never silently discard requested work.

| Group | Initial scenario IDs | Existing capabilities to retain |
|---|---|---|
| Engine | `engine.commit`, `engine.retention`, `engine.selection`, `engine.subscription`, `engine.contention`, `engine.lifecycle` | Isolated Go overlays, SQLite fixtures, allocation checks, concurrent commits, pprof and reopen checks |
| Service | `service.idle`, `service.image`, `service.lifecycle`, `service.audit` | Production and probe binaries, paired image transfers, resource budgets and audit workloads |
| Desktop | `desktop.startup`, `desktop.idle`, `desktop.interaction`, `desktop.reclaim`, `desktop.quick-panel` | Native macOS and Windows sampling, VM orchestration, desktop automation and clipboard integrity checks |
| Sync | `sync.local`, `sync.devices` | Isolated service profiles, device identity checks, content verification, calibration and clock bounds |

Expose existing workload variants, including lightweight mode, foreground idle, audit and settings interactions. Map every existing scenario to a selectable workload before retiring an entry point. Keep physical-device runs explicit. Never substitute shared-host results for missing devices.

### Measurement profiles

- `--quick` uses a small sample for development. Report insufficient evidence for unsupported tail or regression claims.
- `standard` is the default. Warm up, collect repeated samples and alternate baseline and candidate order where supported.
- `--soak` extends observation windows for sustained load, resource growth and leak detection.

Each scenario specifies valid sample counts and timing windows. Record the effective settings. Do not shorten a mandatory stabilization period merely to offer a quick run.

## Comparability and evidence

Reuse the [source capture implementation](../../../e2e/real/source.go) where applicable. Resolve Git references once. Capture staged, unstaged and relevant untracked build inputs without changing the checkout. Record commit IDs, input hashes, harness and binary hashes, toolchain, build tags, platform, architecture, scenario settings and execution order. Keep the original failure and partial artifacts when a run stops.

Compare like workloads and measurement definitions. Distinguish production from instrumented builds, platform footprint from RSS, cumulative mutex delay from operation latency, and receive estimates from end-to-end verification time. Preserve units, direction of improvement, sample counts, spread and clock uncertainty. Keep overlapping measurements separate. Reject incompatible pairs before computing a verdict.

Extend the existing [report model](../../../tools/bench/internal/report/schema.go) and [comparison logic](../../../tools/bench/internal/report/compare.go). Reuse relative thresholds and absolute budgets where applicable. Require adequate samples and an applicable decision rule before calling a change a regression. Report unassessed metrics separately. A successful measurement alone provides no performance guarantee.

Write each run to a unique directory. Keep the manifest, detailed JSON, Markdown, offline HTML, raw samples, applicable profiles and checksums together. Use synthetic workloads and private profiles. Exclude clipboard bodies, device addresses, tickets and credentials from reports and diagnostics.

## Agent contract

With `--json`, stdout contains one versioned JSON result, including on failure. Send progress to stderr. Preserve the executable's exit code. Include execution status, comparison verdict when applicable, source identity, selected and skipped scenarios with reasons, findings and artifact paths. Keep raw samples in files. A partial run cannot pass acceptance.

| Exit | Meaning |
|---:|---|
| 0 | Requested operation completed successfully |
| 1 | Execution or verification failed |
| 2 | Invalid request or incompatible options |
| 3 | Confirmed regression under the applicable comparison policy |
| 4 | Required environment or device unavailable |
| 5 | Baseline and candidate evidence incompatible |

For example, a missing device inventory should produce a concise result like this.

```json
{
  "schema_version": 1,
  "status": "unavailable",
  "scenarios": ["sync.devices"],
  "reason": "Missing device inventory",
  "artifacts": {}
}
```

Add a short repository skill at `.agents/skills/unic-bench/SKILL.md`. Teach agents to discover, plan, compare, inspect findings and cite evidence. Keep scenario definitions and path mappings in the tool. For example, history changes suggest retention and commit, delivery changes suggest selection and local sync, and runtime changes suggest contention and lifecycle. Explain unmatched paths and allow explicit additions.

## Implementation order

1. Introduce the executable entry point, registry, `list` and `plan`.
2. Standardize JSON success and failure results, stderr and exit codes.
3. Connect Desktop, Engine, Service and Sync through the existing measurement implementations.
4. Share immutable source snapshots and paired revision execution.
5. Consolidate metrics, statistics, budgets, comparison and report rendering.
6. Expose quick, standard and soak profiles with workload-specific constraints.
7. Add the repository skill and explainable `affected` recommendations.
8. Move remaining shared Python orchestration into the Go runner. Remove duplicate statistics, argument parsing, artifact handling and obsolete launchers after verifying parity. Retain necessary CI shortcuts and platform-specific helpers.

## Acceptance

Exercise the built entry point end to end. Verify discovery against the legacy inventory, plan without launching apps, and run Engine without GUI or lab dependencies. Check structured output and exact exit codes for invalid input, missing prerequisites, interrupted workloads, incompatible evidence and confirmed regressions.

Replay the pinned Engine comparison above. Also compare a dirty working tree and verify its input hashes and unchanged checkout. Compare matching workloads against the previous runners on the same host. Check workload outcomes, sample counts, metric definitions, report links and checksums. Record each platform and device result independently. Keep unexecuted scenarios visible. Archive this decision only after the implemented behavior is documented and verified.
