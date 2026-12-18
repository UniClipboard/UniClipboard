# Engine performance measurements

## Run locally

Use macOS or Linux, the repository Go toolchain, Git, ps and BSD or GNU /usr/bin/time. Run from the repository root. Leave the machine idle and use the same power mode for both builds.

```sh
./bench doctor engine --json
./bench run engine --json
./bench compare engine --base e637df662 --candidate 1ad8fbdcc --repetitions 6 --json
```

The default candidate is the frozen working tree. Pass `--candidate HEAD` to exclude uncommitted product edits. Both builds use the same current benchmark fixtures. Use `--output DIR` to choose the parent of a unique run directory. The equivalent Make shortcut for a committed run is `make bench ARGS="run engine --candidate HEAD"`.

The runner builds independent binaries without race instrumentation, sets GOMAXPROCS to four, discards round zero and alternates version order. Each measurement starts a new process. Standard measurements require at least three rounds. The exploratory `--quick` profile runs one round without an outer warm-up and suppresses percentile and regression claims. Use six to balance the order. The Go overlays are confined to temporary builds. Only the retention binary includes store counters. No benchmark hooks ship in Engine.

## Read a receipt

Verify the directory with `shasum -a 256 -c SHA256SUMS`. Keep it local. Build inputs and profile paths can identify the machine. A failed command leaves partial logs. Only accept a completed run with verified checksums.

- `manifest.json` records input hashes, environment, planned workloads and order. Per-side `candidate.json` and `base.json` contain counts, ranges and medians. `comparison.json` records percent changes for nonzero baselines. Engine metrics have no implicit thresholds. Inspect `report.md` or open `report.html` offline.
- `commit_ns` measures synchronous CommitContent for unique local text with no targets, using the Engine test network. After ten warm-ups each process contributes 100 calls. P50, P95 and P99 use nearest rank over pooled calls. Keep the per-round JSON to check tail variability. Import, release and persisted-history verification run outside the timer.
- Idle heap, goroutines and RSS are sampled after Start, one second of rest and a GC. Peak RSS covers the full commit test process. Reopen metrics sample an unstarted Engine after six independent startup failures, exclusive profile checks and repeated Close. Each stage uses a fresh profile within one lifecycle process.
- `select_N_allocs` uses 500 iterations with text, HTML and PNG under N bindings. `subscribe_N_allocs` uses the existing 50-iteration subscription benchmark with N devices. Neither measures transfer latency.
- `plan_N_D_sql` counts Store Query and QueryRow calls in history.go for N eligible rows and a shared shortfall of D bytes. Zero exits early, one evicts all candidates and two exceeds available capacity. Each cell drops a warm-up and keeps three samples per round. The ledger tracks live holds. A deterministic cache returns one byte per reclaimable file. Counters add work to both timed builds. The bytes metric reports Go allocations during planning.
- `runtime_mutex_ns` and `publication_mutex_ns` are overlapping cumulative delays from three batches of 20 concurrent commits. The latter includes writer contention. The measurement fails when both symbols are absent. A mismatched metric set or incomplete rounds make the comparison incompatible. Inspect `go tool pprof -top -cum candidate/engine.contention/1/contention.mutex` and `candidate/engine.contention/1/contention.block` for attribution. Neither value measures lock hold time.

## Sync latency

```sh
./bench run sync.local --json
./bench run sync.devices --inventory e2e/real/lab.local.toml --json
```

The first command runs a shared-host control with two isolated service profiles and three measured 1 KiB sends per direction after warm-up. The second uses the [real-machine harness](../../../e2e/real/README.md) with distinct machine identities. Prepare an authorized inventory with the same suite settings as [local.toml](local.toml). This command builds from the working tree. Use one paired comparison to verify device continuity across revisions. The outer runner controls repetitions. Keep the same machines, directions and payloads.

`sync.local` supplies a private loopback DERP map and relay for each round. Keep measurements separate from earlier runs using the default relay map. On failure inspect `candidate/sync.local/<round>/sync/public/manifest.json` for the pairing stage and cleanup result.

Check the public report, machine count, shared-host flag, planned sample count, hashes, cleanup and SHA256SUMS. Compare receive estimates with clock uncertainty separately from verified times, which include export and verification. Do not attribute either to transport alone. Shared-host runs cannot establish physical-device performance.

## Failure inventory

- A stale overlay, missing test, cached result, unequal build modes or a changed fixture can make different workloads look comparable. Pin commits, build fresh binaries, check sample counts and keep the harness digest.
- A planner can skip work, select protected files, double count held bytes, reorder victims or leak charges on rollback. Exercise real SQLite, force an abort, reopen and release all holds. Count store calls separately from elapsed time.
- Selection can drop formats or select an empty payload. Check size and digest before comparing allocations.
- Failed, duplicate or missing commits can shorten latency. Check committed results and persisted rows. Keep import, release, setup and profiling outside timed commits.
- Lock samples overlap and can disappear after inlining or renaming. Retain raw profiles. Missing attribution is unavailable, never zero.
- Idle and peak memory have different lifetimes. Separate startup, idle and commit processes from contention profiles. A high-water mark includes setup.
- A missing lab, clock skew, partial fanout or a failed verification invalidates claims about physical-device latency. Keep that evidence separate from local runs.
