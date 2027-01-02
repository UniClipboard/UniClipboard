# Reproduce a memory and sync comparison

For mobile transfer cost follow [D5 sync replay](../architecture/mobile-benchmark.md#d5-sync-replay). Compare idle, observed sync peak and recovery within each receiver lifetime and network path. Verify the remote payloads before interpreting growth.

For Android foreground package PSS use the [private AVD procedure](../architecture/mobile-benchmark.md#android-home-and-interaction-replay). Measure D1 and D2 separately. Keep the UI and sync breakdown. The physical background limit applies only to its own PSS minus SwapPSS workload.

For iOS simulator welcome memory (D0), empty history (D1) and 500 mixed items (D2), follow the [isolated mobile replay](../architecture/mobile-benchmark.md). D1 and D2 also measure process restart and same-process resume. Report simulator host footprint and RSS separately from physical device measurements.

Use this procedure when changing shared Go allocations, database caches, native clipboard ownership or transport startup. The primary question is how much memory stays resident after the **same verified work**, and what happens to delivery time. Run each platform separately. Use the [registered runner and limits](../architecture/desktop-benchmark.md#fixed-native-memory-checks).

## 1. Freeze the inputs

Run from the repository root in Bash (Git Bash on Windows). Use a short writable temporary directory for Windows socket tests. Choose a quiet host and run one workload at a time. Record power mode, CPU load, background builds, simulator or device model, OS, architecture, Go runtime settings, SQLite driver, build tags and dependency revisions. Do not terminate other applications or touch a personal clipboard.

```bash
set -eu
BASE=$(git rev-parse HEAD)  # before editing, or set to a specific control commit
mkdir -p .artifacts
out=$(mktemp -d .artifacts/memory-XXXXXXXX)
echo "$out"
git status --short >"$out/status.txt"
git rev-parse "$BASE" >"$out/base.txt"
go version >"$out/go.txt"
go env GOOS GOARCH CGO_ENABLED >>"$out/go.txt"
bash ./bench list --json >"$out/list.json"
```

Keep `BASE` across commits. For branch review use the merge base with the target. To isolate one change, keep all other optimizations identical. For example, use the commit containing only the transport update as the control for a cache change. Compare the previous transport separately. If the control has local edits, capture a standard `run` **before** editing. Never reset the checkout to manufacture a baseline.

## 2. Measure correctness, memory and time together

After editing, run the following commands in the same shell. Inspect the recommended paths, including `unmatched`. Check that the plan describes the intended fixture and the doctor reports the prerequisites. On Linux install Xvfb and xauth for private clipboard access. A remote device or an interactive desktop needs its own authorization.

```bash
ids=service.auto-memory,sync.local,service.text-memory,service.search-memory,service.alloc-memory
bash ./bench affected --base "$BASE" --add service.auto-memory --add sync.local --add service.text-memory --add service.search-memory --add service.alloc-memory --json >"$out/affected.json"
bash ./bench plan "$ids" --json >"$out/plan.json"
bash ./bench doctor "$ids" --json >"$out/doctor.json"
```

Run the comparisons separately so that a failed memory budget stays visible. Use a fresh output directory for each attempt. Each command records its own exit status. Inspect nonzero results before any retry.

```bash
for id in service.auto-memory sync.local service.text-memory service.search-memory service.alloc-memory; do
  rc=0
  bash ./bench compare "$id" --base "$BASE" --output "$out/$id" --json \
    >"$out/$id.json" 2>"$out/$id.stderr" || rc=$?
  echo "$rc" >"$out/$id.exit"
  printf '%s exit %s\n' "$id" "$rc"
done
```

For a dirty control, run `bash ./bench run "$id" --output "$out/$id" --json` once per version in separate evidence directories. Use `bash ./bench compare "$before/candidate.json" "$after/candidate.json" --json` with the two actual run directories. Check input revisions and hashes, matching harness, settings, host, dataset and sample counts. Reject incompatible reports. Keep failed runs and their partial receipts.

| Question | Evidence and checks |
|---|---|
| What stays resident after an image burst? | In `service.auto-memory`, verify three batches of six distinct 1536 × 1536 PNGs with peer clipboard SHA-256 checks. Keep the daemons alive between batches. Report each daemon's maximum during send, 0–30 s and 30–35 s, plus growth of settled medians. Check Windows child readers separately. |
| Does delivery slow down? | In `sync.local`, inspect both directions for verified 1 KiB text, exactly one delivery per sample and no missing measurements. Exclude warm-up. For PNGs use the span from the first to last `send` sample of each cycle in `sync-memory.jsonl`. This includes copy, wait and readback. |
| Where did memory change? | Run `service.capture-memory`, `service.alloc-memory` and `service.sync-memory` separately to isolate native capture, allocations and API submission. Use `service.auto-soak` or `service.sync-soak` for 52 batches if investigating growth. |

For a noisy timing result, repeat independent runs in A B B A then B A A B order. Use the same first batch from each fresh pair for cold comparisons. For warm comparisons use the same later cycles. Report the median, range and individual outliers. Keep busy-host runs separate. Follow the [sample requirements](../architecture/desktop-benchmark.md#unified-benchmarks) before reporting percentiles.

## 3. Attribute the cost

Run the same benchmark source on both versions. Build each package serially. Use separate processes for memory samples so that prior cases cannot leave caches behind.

```bash
go test -p 1 -count=1 -run '^Test(IndexBlobRequiresCompleteUTF8|ReadPNGPartSizeHint|ReadChunkBody)$' \
  -bench '^Benchmark(IndexBlob|ReadPNGPart|DownloadGrantedChunk)$' -benchmem -benchtime=400ms \
  ./engine/internal/history ./internal/clipboardintegration ./internal/relayclient >"$out/alloc.txt"
go test -count=1 -run '^TestHistorySearchCache$' ./internal/store >"$out/cache.txt"
for rows in 1200 10000; do
  for round in 1 2 3; do
    go test -count=1 -run '^$' -bench "^BenchmarkHistorySearchAfterIdle$/^${rows}$" \
      -benchtime=1x ./internal/store >"$out/search-$rows-$round.txt"
  done
done
```

- Inspect actual `Benchmark` lines. A successful command with no matching cases provides no evidence. If a benchmark is new, use a disposable checkout with only compatible test files copied from the candidate. Record those files and their hashes. If the underlying API differs, report the new baseline separately.
- The index benchmark checks the full 2 MiB string. The relay benchmark verifies bytes at 1 KiB and at 1 MiB and 4 MiB plus the authentication tag. Recheck small-message timing with `-bench '^BenchmarkDownloadGrantedChunk$/^1024$' -benchtime=1s` for eight interleaved rounds per arm. The PNG benchmark compares unknown and exact size hints on identical encoded-length input. Report ns/op and B/op separately from resident bytes.
- The store benchmark seeds deterministic history, checks misses and the newest 20 ordered hits, waits 12 seconds and records the first and eight warm searches. The warm metric is their mean within one run. It explicitly releases free Go heap pages at both memory checkpoints to isolate caches. Use the labeled memory basis only on supported hosts. Never compare these numbers directly with naturally settled daemons or silently substitute RSS for PSS.
For a standalone check on Windows, macOS or Linux, run the three fixed gates without profile flags.

```bash
bash ./bench run service.text-memory,service.search-memory,service.alloc-memory --output "$out/history-alloc" --json
```

Inspect `history-memory.jsonl` for 60 verified 16 KiB CLI writes or two passes of 36 ordered queries over 10,000 records separated by 13 seconds. Check every sample in the 30–35 second window. The per-daemon ceiling is strictly below 24 MB (24,000,000 bytes). Inspect `allocation.txt` for three four-operation runs of each of nine cases. The [per-operation budgets](../architecture/desktop-benchmark.md#fixed-native-memory-checks) apply to worst-case B/op and allocs/op. Keep these separate from process footprint. A baseline without the new Go benchmarks cannot supply complete allocation evidence. Use a standalone run to establish its successor.

## 4. Mobile and stability checks

```bash
go -C bindings test -count=1 -v ./mobile -run '^TestTwoEnginesPairApproveAndSync$'
UNIC_MOBILE_MEMORY=1 go -C bindings test -count=1 -v ./mobile -run '^TestTwoEnginesPairApproveAndSync$'
```

A host run exercises two embedded Engines. For Android and iOS run the same case through the platform test runner on an authorized isolated emulator, simulator or device. Set the environment variable **inside** that runtime. Record the actual OS, architecture and SQLite build tags. Verify `ImageMemory` and all three `memory cycle=` lines. Repeat in reverse order on a fresh instance if results differ. Close only the temporary instances you created.

Keep the ordinary pairing and unpairing case separate from the nine-image workload. The [mobile limits](../architecture/desktop-benchmark.md#fixed-native-memory-checks) cover retained Go heap pages, post-GC live objects and allocations per image. Measure whole-app footprint independently. Exercise approval, suspend/resume, relay fallback and revocation using the [owning cases](../../e2e/CASES.md) when those paths are affected. Mark untested native platforms, forced routes and real proxies as **NOT_RUN**.

## 5. Make the decision reproducible

From each returned run directory verify `SHA256SUMS` with `sha256sum -c SHA256SUMS` or `shasum -a 256 -c SHA256SUMS`. Check `complete`, `skipped`, `verdict`, `findings` and `unassessed`. Keep the first failure, reason for retry and cleanup status. Absolute limits still apply if the control already failed. Block acceptance on incorrect delivery or an unexplained stability regression. Mark noisy or missing evidence inconclusive.

Use one row per host, process and lifecycle window. Use decimal MB for process memory and exact bytes for thresholds. Never sum peaks taken at different times. Link the manifest, machine-readable results and offline report. Keep private diagnostics local.

| Revision pair and harness | Host and workload | Metric and basis | Control → candidate | Count and spread | Correctness and verdict | Evidence and gaps |
|---|---|---|---|---|---|---|
| SHAs and input hashes | OS, architecture, fixture, phase | unit, PID role, GC policy | raw values and delta | rounds, range, load | checks, failures, decision | paths, missing coverage |
