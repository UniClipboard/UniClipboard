# Engine performance measurements

## Run locally

Use macOS or Linux, the repository Go toolchain, Python 3.10+, Git, tar, ps and BSD or GNU /usr/bin/time. Run from the repository root. Leave the machine idle and use the same power mode for both builds.

```sh
make bench-engine
make bench-engine BENCH_BASE=e637df662 BENCH_CANDIDATE=1ad8fbdcc BENCH_ROUNDS=6
```

The first command measures HEAD. The second replays the Engine rewrite. Both source trees come from Git commits. Uncommitted Engine edits are excluded. The runner uses the current benchmark fixtures for both builds and records their hashes. Use BENCH_OUT to select a new directory. The default is a unique directory under .cache/engine-bench. Never reuse an incomplete directory.

The runner builds independent binaries without race instrumentation, sets GOMAXPROCS to four, discards round zero and alternates version order. Each measurement starts a new process. Three measured rounds are the minimum. Use six to balance the order. The Go overlays are confined to temporary builds. Only the retention binary includes store counters. No benchmark hooks ship in Engine.

## Read a receipt

Verify the directory with `shasum -a 256 -c SHA256SUMS`. Keep it local. Build inputs and profile paths can identify the machine. A failed command leaves partial logs. Only accept a completed run with verified checksums.

- `manifest.json` identifies revisions, platform, toolchain and fixtures. `summary.json` contains sample counts, ranges and medians. `median_change_percent.json` reports 100 × (candidate / base − 1) for paired, nonzero baselines. The runner sets no regression thresholds.
- `commit_ns` measures synchronous CommitContent for unique local text with no targets, using the Engine test network. After ten warm-ups each process contributes 100 calls. P50, P95 and P99 use nearest rank over pooled calls. Keep the per-round JSON to check tail variability. Import, release and persisted-history verification run outside the timer.
- Idle heap, goroutines and RSS are sampled after Start, one second of rest and a GC. Peak RSS covers the full commit test process. Reopen metrics sample an unstarted Engine after six independent startup failures, exclusive profile checks and repeated Close. Each stage uses a fresh profile within one lifecycle process.
- `select_N_allocs` uses 500 iterations with text, HTML and PNG under N bindings. `subscribe_N_allocs` uses the existing 50-iteration subscription benchmark with N devices. Neither measures transfer latency.
- `plan_N_D_sql` counts Store Query and QueryRow calls in history.go for N eligible rows and a shared shortfall of D bytes. Zero exits early, one evicts all candidates and two exceeds available capacity. Each cell drops a warm-up and keeps three samples per round. The ledger tracks live holds. A deterministic cache returns one byte per reclaimable file. Counters add work to both timed builds. The bytes metric reports Go allocations during planning.
- `runtime_mutex_ns` and `publication_mutex_ns` are overlapping cumulative delays from three batches of 20 concurrent commits. The latter includes writer contention. Missing symbols omit the comparison. Inspect `go tool pprof -top -cum candidate/1.mutex` and `candidate/1.block` for attribution. Neither value measures lock hold time.

## Sync latency

```sh
make bench-engine-sync
make bench-engine-sync LAB=e2e/real/lab.local.toml
```

The first command runs a shared-host control with two isolated service profiles and three 1 KiB sends per direction. The second uses the [real-machine harness](../../../e2e/real/README.md) with distinct machine identities. Prepare an authorized inventory with the same suite settings as [local.toml](local.toml). This command builds from the working tree. Run once per clean revision and compare the source and program hashes. Keep the same machines, directions and payloads.

Check the public report, machine count, shared-host flag, planned sample count, hashes, cleanup and SHA256SUMS. Compare receive estimates with clock uncertainty separately from verified times, which include export and verification. Do not attribute either to transport alone. Shared-host runs cannot establish physical-device performance.

## Failure inventory

- A stale overlay, missing test, cached result, unequal build modes or a changed fixture can make different workloads look comparable. Pin commits, build fresh binaries, check sample counts and keep the harness digest.
- A planner can skip work, select protected files, double count held bytes, reorder victims or leak charges on rollback. Exercise real SQLite, force an abort, reopen and release all holds. Count store calls separately from elapsed time.
- Selection can drop formats or select an empty payload. Check size and digest before comparing allocations.
- Failed, duplicate or missing commits can shorten latency. Check committed results and persisted rows. Keep import, release, setup and profiling outside timed commits.
- Lock samples overlap and can disappear after inlining or renaming. Retain raw profiles. Missing attribution is unavailable, never zero.
- Idle and peak memory have different lifetimes. Separate startup, idle and commit processes from contention profiles. A high-water mark includes setup.
- A missing lab, clock skew, partial fanout or a failed verification invalidates claims about physical-device latency. Keep that evidence separate from local runs.
