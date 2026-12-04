# 0045 · Audit Log resource benchmark

This receipt measures the local service and native Desktop page navigation.
See the [benchmark architecture](../architecture/desktop-benchmark.md#audit-log-resource-benchmarks)
and the [0045 performance criteria](../decisions/proposed/0045-clipboard-lifecycle-audit-log.md#performance-acceptance).

## Service results

The host was a physical Apple M4 Mac mini with 24 GiB of memory, macOS 27.0
(26A5416b), and Go 1.27.4. The service arms used production build flags.
The audit-disabled arm used a Go overlay to set
`engine.AuditOptions.Disabled` on the target source. The three daemon
build settings matched. The runner rotated the arm order in each of three
rounds and ran one isolated daemon at a time.

Each arm warmed for 10 seconds, sampled idle for 8 seconds, committed 400
unique 1 KiB text submissions at approximately 20 per second, and sampled
8 seconds of recovery. The runner observed 3,284 resource samples. Median
sample intervals across the phases ranged from 99.81 to 100.42 ms. The
longest interval was 171.52 ms. Every arm committed all 400 distinct
history entries. Each enabled arm returned all 400 complete audit traces
with zero event drops.

Resource values are medians across rounds. The peak row is the median of
the three observed active peaks. Submission percentiles pool 1,200
submissions per arm. CPU percentages use one logical core as 100%.

| Metric | Pre-Audit | Current, collection bypassed | Current, collection active |
| --- | ---: | ---: | ---: |
| Idle physical footprint | 15.84 MiB | 16.11 MiB | 18.44 MiB |
| Active median physical footprint | 23.39 MiB | 23.77 MiB | 28.17 MiB |
| Active peak physical footprint | 25.86 MiB | 26.20 MiB | 31.53 MiB |
| Recovery physical footprint | 25.86 MiB | 26.20 MiB | 31.53 MiB |
| Active CPU time per 400 submissions | 1.133 s | 1.275 s | 1.946 s |
| Active CPU per submission | 2.83 ms | 3.19 ms | 4.87 ms |
| Active average CPU | 5.66% | 6.38% | 9.73% |
| Idle average CPU | 0.0647% | 0.0656% | 0.0840% |
| Submit p50 / p95 / p99 | 2.57 / 12.61 / 26.53 ms | 2.48 / 11.34 / 23.67 ms | 2.88 / 15.90 / 32.93 ms |

Compared with the same-source bypass, collection raised the observed active
peak by 4.95–5.69 MiB and CPU time by 30.47–78.98% across the three matched
rounds. Submit p95 changed by +5.07, +13.06, and −6.96 ms. The
shared host ran other development workloads during sampling. The results
characterize this local run. The short idle window and unpaired local
submissions cover a subset of the 0045 performance criteria.

After recovery, 150 audit first-page requests had 3.47 ms p95 latency.
The 150 detail requests had 1.88 ms p95 latency. The combined SQLite files
occupied 4.69–4.75 MiB after load and 0.762–0.770 MiB after shutdown.
These sizes are snapshots of the 400-trace fixture.

The first run used an audit-disabled binary without `-trimpath`. The
artifacts retain its completed and cancelled arms in
`service-build-mismatch`. The table uses the matched rerun. The runner now
checks embedded Go build settings before starting the daemons.

## Desktop method

The interactive build ran the native main window at 1100 × 560 DIPs. Each arm
seeded the same 217-entry standard corpus and waited for History data. It
then warmed for 60 seconds and sampled 10 seconds of History idle. The driver
made 41 round trips between History and the destination. Each visit included
one downward and one upward wheel event. The driver checked the active
workspace and visible row displacement. It collected 30 seconds of recovery
on History and used the last 10 seconds for the recovery median.

Desktop samples report the kernel physical footprint for the GUI and
`unicd` separately. The 100 ms target interval applies to the idle,
interaction and recovery phases. The latency includes app-scoped input,
automation transport and polling until the native window tree shows visible
page data. A warm visit can display cached data during a refresh. The
window-content PNG is captured after measured activity and recovery.

The initial desktop execution stopped on an automation dispatch timeout
and failures in observing the selected Settings button. The first errors and
raw samples remain in `desktop-initial`. The driver now clicks the visible
button through the window's input path and recognizes the state reported by
the pinned mygo runtime. A two-cycle diagnostic run verified the changed
driver in the Audit Log arm and the pre-Audit Settings arm.

## Desktop results

Each arm completed 82 verified page changes and 164 verified wheel
movements. Each result includes a resource trace for both processes.
Footprint values are in MiB. The phase peak uses the maximum
`primary_memory_bytes` sample during the interaction. The sampler also
records the process lifetime peak, which includes launch.

| Process and metric | Pre-Audit Settings ↔ History | Current Settings ↔ History | Current Audit Log ↔ History |
| --- | ---: | ---: | ---: |
| GUI before interaction, median | 119.39 | 119.58 | 119.45 |
| GUI during interaction, median | 124.74 | 125.19 | 140.39 |
| GUI during interaction, sampled peak | 131.33 | 140.83 | 144.88 |
| GUI recovery tail, median | 125.30 | 125.35 | 140.25 |
| GUI interaction CPU time | 10.91 s | 12.00 s | 15.44 s |
| `unicd` before interaction, median | 18.02 | 20.84 | 20.77 |
| `unicd` during interaction, median | 18.47 | 21.38 | 24.34 |
| `unicd` during interaction, sampled peak | 18.97 | 22.83 | 24.80 |
| `unicd` recovery tail, median | 19.06 | 22.83 | 24.80 |
| `unicd` interaction CPU time | 1.35 s | 1.28 s | 1.36 s |

Ordinary Settings and History navigation on the target used 0.45 MiB more
GUI memory and 2.91 MiB more daemon memory during interaction than the
pre-Audit build. In the same target build, the Audit Log interaction used
15.20 MiB more median GUI memory than the Settings interaction. The recovery
tail differed by 14.91 MiB. In the earlier Audit Log arm, the corresponding
increases were 7.48 and 7.36 MiB. Its interaction CPU time was 12.03 s.
The last 20 cycles of the repeat run ended between 140.13 and 140.74 MiB
for the GUI. The fitted slope was approximately +0.006 MiB per cycle.
The 30-second recovery retained a higher footprint. The run characterizes
short-term retention and leaves long-duration growth open.

The target Audit Log repeat showed visible content in 62.82 ms on the
first visit. For the 40 warm visits, p50 was 17.11 ms and p95 was
34.20 ms. The 164 scroll actions reached their verified displacement
in 18.31 ms at p95. The three arms recorded 225–240 active resource
samples each. Their longest intervals were approximately 107–111 ms.
The workload covers first-page browsing. Trace selection, pagination,
concurrent peer traffic, and other operating systems remain outside
this run.

Both Audit Log attempts completed the interaction scenario. The overall
runner also flagged the separate general-pasteboard sequence check on both
attempts. The isolated benchmark profile used a directory clipboard.
The operating system logged pasteboard activity before the measured page
switches in the repeated arm. A separate 41-cycle run read the
pasteboard sequence at phase boundaries and after each operation.
Its sequence stayed at 1562 from profile setup through teardown. That
run reproduced the higher GUI recovery footprint at 139.89 MiB.
The diagnostic samples are excluded from the performance table.
The artifact retains both timed runs and the diagnostic.

## Reproduce

Run from the repository root on a logged-in macOS session. Use separate
directories for the baseline, target, and each output. Use the same Go
toolchain for both revisions. For this run, the baseline was `263a55098`.
The target was `b072c1753` with the runtime patch included in the artifact.

```sh
run=$(mktemp -d /private/tmp/unic-audit-bench.XXXXXX)
git worktree add --detach "$run/baseline" 263a55098
git worktree add --detach "$run/current" b072c1753
git -C "$run/current" apply /absolute/path/to/current-runtime.patch
cp -R tools/bench/. "$run/current/tools/bench/"

for arm in baseline current; do
  mkdir -p "$run/$arm-production" "$run/$arm-interactive"
  (
    cd "$run/$arm"
    go build -trimpath -buildvcs=false -ldflags='-s -w' \
      -o "$run/$arm-production/unic" ./app/service/cmd/unic
    go build -trimpath -buildvcs=false -ldflags='-s -w' \
      -o "$run/$arm-production/unicd" ./app/service/cmd/unicd
    go build -trimpath -buildvcs=false -ldflags='-s -w' -tags bench_probe \
      -o "$run/$arm-interactive/unicd" ./app/service/cmd/unicd
    go build -trimpath -buildvcs=false -ldflags='-s -w' -tags desktop_e2e,bench_probe \
      -o "$run/$arm-interactive/unic-desktop" ./app/desktop/cmd/unic-desktop
  )
  cp "$run/$arm-production/unic" "$run/$arm-interactive/unic"
done

python3 tools/bench/cmd/unic-audit-service-bench/control_overlay.py \
  "$run/current" "$run/control"
(
  cd "$run/current"
  go build -trimpath -buildvcs=false -ldflags='-s -w' \
    -overlay "$run/control/overlay.json" -o "$run/unicd-audit-off" ./app/service/cmd/unicd
  go build -o "$run/unic-audit-service-bench" ./tools/bench/cmd/unic-audit-service-bench
  go build -o "$run/unic-bench-driver" ./tools/bench/cmd/unic-bench
)
"$run/unic-audit-service-bench" \
  --baseline-bin "$run/baseline-production" --current-bin "$run/current-production" \
  --audit-off "$run/unicd-audit-off" --output "$run/service" \
  --rounds 3 --warmup 10s --idle 8s --submissions 400 --rate 20 --recovery 8s

run_workspace() {
  binaries="$run/$1-interactive"
  (
    cd "$run/$1"
    "$run/unic-bench-driver" run \
      --suite "$2" --track interactive --dataset standard --repetitions 1 \
      --unic "$binaries/unic" --unicd-probe "$binaries/unicd" \
      --desktop-e2e "$binaries/unic-desktop" --output "$run/$3"
  )
}

run_workspace current fg-audit-interactive current-audit
run_workspace baseline fg-settings-interactive baseline-settings
run_workspace current fg-settings-interactive current-settings
```

Use `shasum -a 256 -c SHA256SUMS` from the result directory to check the
data files. The benchmark runs in its own profile and disables sync and
telemetry. The Desktop build uses an isolated directory clipboard and the
existing mygo automation socket with a native macOS window.

The resource results use the runtime snapshot taken before concurrent
worktree edits. The raw service and Desktop reports, runtime patch, source
identities, fixture manifests, window-content PNG, and summary scripts
are included in the result archive. The benchmark patch records the
runner changes. Regenerate the Desktop resource curve and summary from
the extracted directory.

```sh
uv run --no-project --with matplotlib==3.11.2 python summarize_desktop.py .
```

Docs-Verified: docs/architecture/desktop-benchmark.md
