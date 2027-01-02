---
paths:
  - bench
  - tools/bench
  - e2e/testderp
  - engine/clipboard_latency_darwin_test.go
  - internal/benchstartup
  - app/desktop/prototype/helper
  - app/desktop/internal/desktophost/roles.go
  - app/desktop/internal/desktophost/automation_e2e.go
  - app/desktop/internal/helper/roles.go
  - app/desktop/internal/helper/roles_native.go
  - app/desktop/cmd/unic-desktop/session_gui.go
  - app/desktop/internal/desktopapp/refresh
  - app/desktop/internal/desktopui/internal/audit
  - app/desktop/internal/i18n/locales.json
  - app/desktop/internal/desktopapp/window
  - app/desktop/internal/resident
  - app/desktop/internal/desktopui/live.go
  - app/desktop/internal/desktopapp/history/session.go
  - app/desktop/internal/desktopapp/history/details.go
  - app/desktop/internal/desktopui/internal/browse
  - app/desktop/internal/desktopapp/history/browse.go
  - app/desktop/internal/desktopapp/history/projection.go
  - app/desktop/internal/desktopui/internal/history
  - Makefile
  - app/service/cmd/unicd/bench_probe.go
  - app/desktop/internal/drophost
  - app/desktop/internal/desktophost/bench_probe.go
  - app/desktop/cmd/unic-desktop/bench_probe_views.go
  - app/desktop/cmd/unic-helper/bench_probe.go
  - app/desktop/cmd/unic-helper/main.go
  - app/desktop/internal/desktopui/bench_probe.go
  - app/desktop/internal/desktopui/internal/wake
  - app/desktop/internal/desktopui/internal/opening
  - app/desktop/internal/desktopui/panel
  - .github/workflows/desktop-benchmark.yml
  - .github/workflows/pr-checks.yml
  - .github/workflows/batch-checks.yml
  - .github/workflows/full-checks.yml
  - .github/workflows/unicd-memory-report.yml
  - tools/ci/unicd_memory_report.py
  - tools/ci/pr_changes.py
---
# Win/Mac 桌面资源 Benchmark

Scheduled and manual `darwin-arm64` benchmarks on protected upstream `main` use a disposable macOS VM. The manual Full checks ARM64 memory job uses a fresh graphical MacBook VM on protected upstream `main` unless `UNIC_MACBOOK=off`. It runs the same service, clipboard and Desktop measurements with unchanged limits. Intel and other platforms retain their hosted runners. Compare results from the same runner environment. Establish a new baseline when switching between hosted hardware and the VM. The separate GitHub-hosted job publishes reports.

The `service-lifecycle-bench` Make target requires a successful Go exit,
a successful log write and the `TestServiceLifecycleResources` pass line.
See the [runner controls](../exec/e2e-consolidation.md#make-pipelines).

仓库在 `tools/bench/` 提供独立、可复跑的双平台（macOS 与 Windows）桌面资源基准测量与回归对比工具链（`unic-bench`）及 Parallels Windows 11 VM 编排脚本，用于量化后台常驻、前台空闲、前台交互、关闭回收、最小化留存与独立 Quick Panel 生命周期的内存、CPU/唤醒、句柄/FD/GDI/USER 与交互就绪时延基线。本工具链仅负责可信度量与归因，不包含任何生产性能优化代码。

## Unified benchmarks

The optional [mobile scenarios](mobile-benchmark.md) use prebuilt Release apps with source receipts. Select one at a time. Mobile observations have no default regression threshold. Only [D5 sync](mobile-benchmark.md#d5-sync-replay) accepts mobile `--soak`. It pairs a separate sender with an isolated native receiver.

The repository entry point builds and executes the Go runner. Use `make bench` to list workloads or `make bench ARGS="plan desktop --json"` to pass CLI arguments. Use `./bench` directly when exit codes matter. Make reports command failures with its own exit status. The dedicated targets cover CI memory checks, Parallels and lifecycle comparisons against a separate checkout. `tools/bench/acceptance.sh` runs the local CLI contract and prints a verification directory. Run the script with jq and shasum available. The Parallels and Pages helpers retain platform and publication duties.

Run `./bench list --json` for stable IDs and default membership. `./bench plan desktop --json` resolves the six default Desktop scenarios without starting an application. Select optional variants by ID. A null estimate means unknown duration.

`--json` writes one versioned result. Progress goes to stderr. Exit codes are 0 for completion, 1 for execution failure, 2 for invalid input, 3 for regression, 4 for missing prerequisites and 5 for incompatible evidence. Use `doctor GROUP` to require the capabilities listed by `plan`.

`./bench run GROUP_OR_ID` executes the planned workloads. Standard runs discard one warm-up and measure three rounds by default. Set `--repetitions N` for at least three measured rounds. `--quick` runs once without an outer warm-up and returns `insufficient_evidence`. Required inner stabilization still applies. `--soak` measures six rounds after warm-up. It extends idle and image observation, panel cycles, audit load and lifecycle trials. Use `plan` to inspect each window and dataset before launch. Inspect `manifest.json` and the per-round `samples.json` under the returned directory. The first error stops the run. Desktop requires a native clipboard sequence check. Engine uses isolated overlays and test processes. Service uses private profiles. Sync defaults to the local control. Only `sync.devices --inventory FILE` selects remote machines.

`./bench compare engine --base origin/main` freezes the base commit and the working tree before measuring. Use `--candidate REV` for committed inputs. Both sides include the same current benchmark and E2E harness, including the signed Helper fixture. The manifest records full commits, tree and harness hashes, toolchain and execution order. Round zero warms up both sides. The next round reverses their order. After all workloads succeed, the runner verifies both trees again before removing them.

Each completed run includes `candidate.json`, per-round evidence, `report.md`, `report.html` and recursive `SHA256SUMS`. Paired runs add `base.json` and `comparison.json`. Compare existing reports with `./bench compare BASE.json CANDIDATE.json --json`. Use `render --in FILE --out FILE.html` offline. Counts exclude warm-up. Pooled percentiles use nearest rank with at least 100 samples and three rounds. Relative thresholds apply to CPU medians above a 0.05% baseline and to footprint or private working set medians with a positive baseline. Unified scenarios accept the existing primary memory, peak memory, CPU, leak slope and latency P95 budgets for applicable metrics. Key a latency budget by its full metric name. Set an explicit per-metric median ceiling with `--budget` and `{"scenarios":{"engine.selection":{"max_median":{"select_1_allocs":40}}}}`. Metrics without an applicable decision rule remain unassessed. The command never treats cumulative mutex delay or clock uncertainty as operation latency.

`./bench affected --base REV --json` compares the working tree with the named commit. It includes tracked changes, both sides of renames and untracked non-ignored paths. Each JSON recommendation cites matching paths and includes purpose, track, dataset and metrics from the catalog. Check the effective plan for profile-specific overrides. The Desktop UI rules select settings, audit and Quick Panel workloads before the general Desktop fallback. Recommendations describe possible impact. Check that the operation and its cost are both covered. See the [benchmark development guide](../guidelines/benchmark-development.md) for coverage gaps. `unmatched` lists paths without a rule. Repeat `--add ID` to extend the selection. The command never runs workloads. See the [agent skill](../../.agents/skills/unic-bench/SKILL.md).

The `engine.retention` probe plans eviction at three shortfalls for 1, 256 and 513 rows. For the rollback and reopen checks, the incoming byte fits the History budget and requires one byte of shared storage. The current writer derives this shortage from the fixture. The benchmark overlay supplies the same two values directly when comparing a revision with the older writer signature.

### Quick Panel and Drop regression thresholds

Compare compatible reports with `./bench compare BASE.json CANDIDATE.json --json`.
Use the top-level `candidate.json` from each standard run. Alternatively run
`./bench compare desktop.quick-panel,desktop.drop --base REV --json`
when both revisions include the Drop frame probe. A single run establishes
a baseline. Quick runs remain exploratory. Comparisons require at least
three measured rounds per side. Equality passes. A regression exits with
code 3 and records the metric, baseline, candidate and threshold in `findings`.

| Measurement | Default permitted increase |
|---|---|
| Quick Panel and Drop latency, including cold and warm opens | 100 ms on pooled medians, or on P95 when both reports have at least 100 samples and P95 values |
| Process footprint and private working set, including peaks | 10% above a positive baseline |
| Process CPU | 20% above a baseline greater than 0.05% |
| Drop visible memory delta | Greater of 4 MiB and 10% of the baseline delta |
| Drop visible CPU delta | Greater of one percentage point and 20% of the baseline delta |
| Drop memory retained after 20 warm cycles | 4 MiB |

Quick Panel also has an absolute slope limit of 1 MiB per cycle.
The three Drop delta rules use medians. They treat a negative baseline
as zero only when computing the ceiling. The minimum allowances cover
small changes near zero where a relative comparison would be unstable.
The existing `--budget` per-metric `max_median` takes precedence.
The separate Windows `desktop.quick-panel-memory` gate keeps its fixed limits.

### Drop radar

Run `./bench run desktop.drop --json` on an idle macOS or Windows desktop.
Use `--quick` for one exploratory round. Keep the clipboard unchanged.
The interactive build uses an empty private profile with no paired devices.
The Helper and service are ready before timing starts.

Each round times one cold launch of the shared Quick Panel process and
20 warm openings. Timing starts before launching the Helper command client
and ends at the radar's first mygo `AfterFrame` callback. It includes IPC
and excludes physical gestures and display scanout. The driver verifies
the visible radar, presses Close and checks that no window remains.
After the cold open, `prewarm` keeps the same process alive without opening
the clipboard view. A process change invalidates the round.

Only the shared process contributes to the three five-second windows.
Subtract standby after the cold dismissal from the first warm opening
to obtain the change in mean CPU (percentage points, one core = 100%)
and median memory (bytes). Subtract the same baseline from the window
immediately after the twentieth warm dismissal to measure retained memory.
These signed differences include process noise and exclude the initial
one-time allocations. They cannot establish a leak or isolate GPU costs.
See `candidate/desktop.drop/1/report.json` for per-round samples.

### Clipboard latency gate

Run `./bench run service.clipboard-latency --json` on a Mac with an active
console session. To compare revisions, use
`./bench compare service.clipboard-latency --base REV --json`.
Both sides use the same [Engine fixture](../../engine/clipboard_latency_darwin_test.go).
One fixed pass sends ten different samples per format. Five start offsets
vary the phase of the two observers. Shortened and extended profiles are
invalid for this gate.

Two paired Engine profiles use the default clipboard adapter timing,
private named macOS pasteboards and a loopback HTTP Relay. The general
pasteboard stays untouched. The test disables direct peer routes and checks
the sender's Relay receipt. It requires a verified native write, an
independent read of the matching generation, byte equality, a separate
destination file and no duplicate or reverse sends. Missing or incomplete
samples fail the run. Each round retains `clipboard-latency.json` with
payload sizes, digests and timing samples.

| Payload | Copy to first request, median | Receive to native write, median |
|---|---:|---:|
| 128 B text | ≤ 30 ms | ≤ 10 ms |
| 1 MiB PNG | ≤ 50 ms | ≤ 10 ms |
| 5 MiB file | ≤ 80 ms | ≤ 10 ms |

The sender timer starts immediately before the source pasteboard write
and stops at the first Relay create request. Each format has one limit
for the full interval. It includes change detection, clipboard processing,
metadata comparison and request preparation.

Receipt events wake the adapter directly. The receiver budget is 10 ms
per format. A separate 10 ms median limit covers the first write to each of the five empty
receiver pasteboards. This catches a repeated wait on empty pasteboards
that the per-format medians can hide. The receiver
timer starts at the receipt event published under the commit lock and
ends when the native write returns. The event timestamp has millisecond
precision. This can add less than 1 ms to the write interval and subtract
the same amount from the transfer interval.

The report also shows request-to-receive and copy-to-verified-readback
time. These include transport, so only the seven client medians determine
the absolute verdict. Ten samples per format do not support a P95 claim.
The fixture uses embedded adapters. It excludes service socket overhead,
source application icon lookup, Internet latency and rendering in a paste
target. The Full checks benchmark job runs this check after the service memory gate
and retains the checksummed evidence on failure.

## 现状

- **Desktop roles and lightweight comparison**:
  - The normal Desktop benchmark tracks four roles: `unicd`, the tray-form Helper, the main GUI, and Quick Panel. Closing the GUI exits its role. Quick Panel starts after a new local copy or an explicit opening and exits after its idle window.
  - The standard benchmark records the installed Helper and launcher separately. The [macOS Helper fixture](../../app/desktop/prototype/helper/README.md) compares signed bundles on a named pasteboard. Report the Helper footprint, the service footprint and their simultaneous total after window retirement. Report a prewarmed panel separately. The `desktop.helper-memory` gate measures the resident Helper. The separate `desktop.idle-memory` gate measures a visible History window.
  - Lightweight headless mode (`unic daemon start`) keeps only `unicd`. Compare `bg-idle-normal (standard)` with `bg-idle-lightweight (standard)` to measure the idle cost of Desktop integration.
- **Benchmark build modes**
  - The shared builder compiles `cmd/unic-desktop` and `cmd/unic-helper` with `unic_split` for installed role verification. Only Helper adds `unic_client`. Its native event loop excludes MyGo and BoardUI. Each command selects its own probe. Only the launcher samples window caches.
  - **Track A (`production`)** uses the native clipboard and stripped release binaries with `-trimpath` and `-ldflags="-s -w"`. Windows adds `-H windowsgui`. This build excludes race detection, automation sockets and benchmark probes.
  - **Track B (`interactive`)** adds `bench_probe` to `unicd` and `desktop_e2e,bench_probe` to the Desktop pair. The [Desktop fixture](../../app/desktop/internal/desktophost/automation_e2e.go) validates `UNIC_DESKTOP_E2E_PROFILE` and uses a directory clipboard. It sets `MYGO_AUTOMATION` to a separate socket for each supported window role. The five-second JSONL probe requires a nonempty `UNIC_BENCH_METRICS_DIR`. Helper reports runtime counters. Only the GUI and Quick Panel sample window caches on the main thread.
  - Track B `bench_probe` 采集 `runtime/metrics`（`heap_alloc`、`heap_inuse`、`heap_sys`、`heap_released`、`stack_inuse`、`num_gc`、`goroutines`）以及桌面 UI 缓存与 `weak.Pointer` 对象存活归因（条目数、detail 缓存、image owner、原图、GPU 纹理存活）。探针严禁监听端口、记录剪贴板/历史正文或调用 `runtime.GC()` / 覆盖 `GOGC` / `GOMEMLIMIT`。
  - The cache probe counts accepted details, viewport IDs and occupied read slots in the application scheduler. It counts distinct bitmap owners from the render binding, visible rows and retained selection. Cancelled reads remain occupied until dispatch.
  - In the interactive runtime JSONL, `cache.view_alive` reports whether the last observed view is still reachable. `cache.live_bitmaps` counts weakly tracked history preview bitmaps across decodes, including replaced previews. After dismissal and the scheduled collection, check for a sample with both a released view and zero live bitmaps. A missing sample cannot establish release. These counters do not measure GPU memory.
  - The original-preview probe emits readiness once per selection within a view. Each warm Quick Panel reopen creates a new view, so selecting the same image emits a fresh event with process-wide monotonic sequence numbers.
- **双平台指标物理口径与事后归因（不可混算）**：
  - **macOS**：headline 指标采用内核 `ri_phys_footprint`（`PhysFootprintBytes`，对齐 Activity Monitor 内存列），同步采样 `RSSBytes`、`LifetimeMaxPhysFootprintBytes`、`cpu_total_ns`、idle/interrupt wakeups、threads、FDs；阶段末采集 `footprint -j` 区域归因与 `top` 交叉校验。
  - **Windows**：headline 指标采用进程独占工作集 `PrivateWorkingSetSize`（`PrivateWorkingSetBytes`，对齐 Task Manager 内存列），同步采样独占提交 `PrivateUsage`（`PrivateCommitBytes`）、总工作集 `WorkingSetSize`（含跨进程共享 DLL/系统页计费，显式标注共享页说明）、句柄数 `Handles`、GDI 对象、USER 对象与可见/前台窗口数；阶段末通过 `VirtualQueryEx` 区分 `PrivateCommit` 与 `Mapped/ImageCommit`（明确 `VirtualQueryEx` 反映虚拟地址提交，不等同物理原生堆或 GPU 显存驻留），并通过 `debug/pe` 与 Mach-O 头部权威识别二进制架构与仿真状态（`emulated=true/false`）。
- **六大核心场景、数据集与收敛/时延模型**：
  - `bg-idle-normal`（`empty`、`standard`）、`bg-idle-lightweight`（`standard`）、`fg-visible-idle`（`empty`、`standard`）、`fg-interactive`（Track B `standard`，含滚动/搜索/选中/原图预览交互与 15s静置）、`fg-close-reclaim`（`standard`，`pre-open-bg` → 5 轮开关 GUI 回收与线性回归泄漏斜率检查 → `post-close-bg` 与 `pre-hide-visible` → `gui-hidden-retained` 最小化/隐藏对比）、`qp-lifecycle`（`standard` Track A & Track B：冷启 → standby → 10/20 轮热开关回收、斜率与句柄/FD/GDI/USER 漂移）。
  - 确定性合成语料固定种子 `20261120`：`empty`（0 条）、`standard`（200 条文本 + 12 张 `2048x1536` PNG + 5 个文件）、`soak`（1000 条文本 + 30 张 `2048x1536` PNG + 10 个文件）；定时配置分 `default`（后台 45s 预热/60s 稳态、前台 10s/30s、QP 热开关 10 轮）与 `soak`（后台 45s/300s、QP 热开关 20 轮），采样周期均为 1s。
  - 针对 `unicd` 冷启动 Go runtime 约 ~30–35s 后回落的特性，编排器在基线/回收场景前等待 `unicd` 渡过启动峰值并收敛，将启动瞬间峰单独记为 `EarlyPeak` 而不污染稳态中位数与 `reclaim_ratio_pct`。
  - 时延拆解记录 `ipc_to_visible_ms`、`ipc_to_search_ready_ms`、`ipc_to_original_ready_ms` 等进程内 IPC/自动化派发至渲染/就绪状态耗时，不声称包含 OS 全局热键驱动或显示器首帧光子延迟。

The standard foreground interaction run requires three selected-original
readiness events. It resolves each image's automation node from its history
key immediately before selection, since preview loads can replace visible rows.

For interactive image scenarios, the [view probe](../../app/desktop/internal/desktopui/internal/browse/bench_probe.go)
requires a bitmap at the original preview level. Decoding can still reduce
its dimensions. The host writes the sequence, width and height. Repainting
the same selection does not advance its sequence. A new panel view reports
a new observation even for the same record.

The offline HTML report groups results into overview and alerts, memory lifecycle, Quick Panel and latency, comparison and budgets when comparison data is present, and OS attribution and scope. An in-page control switches between English and Simplified Chinese without network access.

For Intel macOS in GitHub Actions, `build-intel` builds the runner and the
selected benchmark binaries on `macos-15-intel`. The measurement job unpacks
those same-run binaries and requires them with `--use-prebuilt`. This keeps
compilation outside the 60-minute measurement job while preserving the suite,
sampling windows, and repetitions. Each scenario is announced as it starts,
including each Quick Panel track.

## Cold start with 10,000 history entries

Run the opt-in startup scenario on a signed-in macOS or Windows desktop:

```sh
./bench run --suite fg-startup --track interactive --dataset startup-10k --repetitions 3 --output .build/bench/startup-10k
```

The fixed-seed corpus contains 9,900 text records and 100 PNG records at 512 × 384 pixels. The runner verifies the stored total and the count of each kind before timing. A short, known text record appears beside recent images on the first history page.

Each repetition checks that the isolated profile has no GUI, tray,
Quick Panel or running service. The timer starts before launching Desktop.
It stops when a visible content window's automation tree contains the
known history list item. Its width and height must both exceed one unit.
It must not have the `offscreen` flag. Timing includes automation polling
and excludes display scanout. Windows also
checks the native window after timing. Builds, seeding and cleanup run
outside the timer. File caches can persist between repetitions.

The [tray](../../app/desktop/internal/helper/roles.go) starts two branches.
Service acquisition waits for native readiness. The tray can request
the GUI before that gate opens. The [GUI](../../app/desktop/cmd/unic-desktop/session_gui.go)
waits for the Helper's `start-runtime` reply before opening the history
session. The [timing reader](../../tools/bench/internal/scenarios/startup.go)
checks the order within each branch and requires both service readiness
and a GUI request before history loading. The GUI initialization interval
includes any wait for service startup. Do not add the two branches together.

The launcher interval, the window branch and the final observation interval
sum to the elapsed time for each repetition. The window branch includes the
request, window initialization, status and revision reads, the first page
query, row projection, auxiliary reads and the UI thread update. The last
interval includes automation polling. Use the total for end-to-end latency.
Percentiles summarize each interval independently.

The [history session](../../app/desktop/internal/desktopapp/history/browse.go) records its [startup milestones](../../app/desktop/internal/desktopapp/history/projection.go) only after the main window accepts a nonempty first page. The application timestamp follows row binding and selection. It precedes applying auxiliary metadata to the view.

The `bench_probe` build records milestones in an isolated directory for each repetition. Probe writes contribute to the measured interval. The runner verifies milestone order and binds each milestone to the owned tray or GUI process. A missing or invalid milestone fails the repetition. Release builds do not write milestone files.

The interactive build uses its isolated directory clipboard. Read the raw samples, p50, p95 and maximum in `report.json`, or use `report.md` and `report.html`. Verify the report files against `SHA256SUMS`. The default benchmark suite and scheduled jobs keep their existing scope.

## Headless `unicd` image memory (`unicd-image`, `unicd-image-paired`)

Run the opt-in headless `unicd` image memory scenarios (without building or launching `unic-desktop`):

```sh
./bench run --suite unicd-image,unicd-image-paired --track production --repetitions 3 --output .build/bench/unicd-image
```

Both scenarios run production `unicd` with default Go GC, telemetry disabled, Smart Preview enabled, and Tailcat pointed at an in-process loopback DERP server (`fixture.StartLoopbackDERP` on `127.0.0.1`, never touching external relays or cloud services):

- **`unicd-image`**: Submits six deterministic 1536 × 1536 RGB PNG images via `POST /v1/submissions`, reads each persisted image back through `GET /v1/history/{id}/content?part=0`, verifies its SHA-256 digest, and samples `idle`, `image_load`, `settle_0_30`, and `settle_30_50` (30–50 s post-load recovery; 30–180 s under `--profile soak`). Multi-round runs select the median round by `settle_30_50` primary memory.
- **`unicd-image-paired`**: Starts two isolated `unicd` instances (`unicd-sender` and `unicd-receiver`), pairs and approves both fixture identities over loopback DERP, submits the same six PNG images on `unicd-sender`, verifies the `remote_received` operation receipt on the sender and the history image SHA-256 digest on `unicd-receiver`, and samples `connected_idle`, `send`, `settle_0_30`, and `settle_30_50` for both roles.

Both scenarios remain opt-in and do not alter the default desktop suite (`AllScenarioIDs`) or scheduled workflows.

## Audit Log resource benchmarks

The interactive suite can compare repeated visits to Audit Log with repeated
visits to Settings. Both scenarios start in History, exercise the native main
window, and record `gui` and `unicd` physical memory and CPU separately. Use
the same standard corpus and the same interactive build options for both
scenarios. Measure the Settings scenario on the last revision before Audit Log
and again on the target revision. Then measure the Audit Log scenario on the
target revision. The first comparison measures the change in ordinary
browsing. The second compares the two workloads on the same build.

The [Audit driver](../../tools/bench/internal/scenarios/desktop_workspace.go)
requires a visible, selectable list item under the visible
`Audit trace list`. The row key must have the form `trc_` followed by
24 lowercase hexadecimal characters. The driver sends one downward and one
upward wheel event on each page per visit. After each event it requires
a shared row to move more than one unit in the expected direction or the
first visible node ID to change. The latter establishes a change in
visible rows without measuring the direction.

The standalone service benchmark compares the production daemon before Audit
Log, the target daemon with collection active, and a target daemon built with
the Engine collector bypassed. It submits synthetic clipboard content to the
real local service and records commit latency, process resources, audit query
latency, and audit storage. Run it separately from the Desktop scenarios.

See the [Audit Log benchmark receipt](../exec/0047-audit-resource-benchmark.md)
for commands, results, and measurement limits.

### Fixed native memory checks

On Linux, macOS and Windows run
`./bench run service.capture-memory,service.alloc-memory,service.sync-memory --json`
`./bench run service.text-memory,service.search-memory --json`
and `./bench run service.auto-memory --json`. Full checks select these
for daemon memory changes. Scheduled full checks also run
`./bench run service.sync-soak --json` and `./bench run service.auto-soak --json`
in independent steps so one regression does not suppress the other checks. All limits are
strict. Initial budgets use Windows measurements and require validation on
the other runners. Compare like platforms only. Windows measures private
working set, Linux measures PSS and macOS measures physical footprint.

* `service.text-memory` starts an isolated production daemon with sync
  disabled. Send 60 distinct 16 KiB texts through `unic`, require a
  history ID for every submission and verify exactly 60 rows. The
  elapsed time includes CLI startup and the final list request.
* `service.search-memory` seeds 10,000 ordered SQLite records before
  starting a separate daemon. Use the local API to repeat a common term,
  a unique ID and a miss 12 times. Require a complete index and 20, 1
  and 0 ordered hits respectively. Repeat all 36 queries after 13 seconds
  of inactivity. Record both first-query times and the full series.
  Both history checks use the same PID throughout each workload and
  sample its natural footprint every 500 ms from 30 to 35 seconds after
  verification. All 11 samples must be present and below 24,000,000
  bytes. See `history-memory.jsonl` in each scenario directory.
* `service.capture-memory` reads one image through the native adapter in a
  dedicated process. Windows uses a private window station and 5120 ? 2880
  24-bit DIB. macOS uses a named pasteboard and Linux uses a private X server
  (`xvfb-run`, `Xvfb`, `xauth`), both with a 3840 ? 2160 PNG containing the same 1536px photo as the sync workload on a white background. Check dimensions
  and SHA-256. During the read require sampled process peak below 192 MiB
  (5 ms interval) and Go allocation below 96 MiB. See `capture.json`.
* `service.alloc-memory` takes the worst bytes and allocations per operation
  over three four-operation runs. A 7 MiB receive must stay below 9 MiB
  and 32 allocations, submission JSON below 20 MiB and 512 allocations,
  and QR processing below 4 MiB and 2,048 allocations. Check the 2 MiB
  index operation below 3 MiB and 32 allocations. PNG reads with known
  and unknown lengths must stay below 8 MiB and 16 allocations, and
  16 MiB and 64 allocations respectively. For 1 KiB, 1 MiB plus tag and
  4 MiB plus tag relay downloads require less than 64 KiB, 1.5 MiB and
  5 MiB respectively, each below 256 allocations. These limits allow
  transient HTTP setup costs while guarding against an extra full-size
  buffer on large reads. See `allocation.txt` for B/op and allocs/op.
* `service.sync-memory` runs three batches of six distinct 1536 ? 1536 PNGs
  on the same pair of production daemons. `service.sync-soak` runs 52 batches
  (at least 30 minutes). The sender uses the local submissions API. Verify
  remote receipt and receiver history SHA-256 on every transfer. For each
  PID require peak below 80 MB during transfer (25 ms sampling) and the next
  30 seconds (200 ms sampling), then below 24 MB for five seconds. Each later
  settled median must be less than 8 MB above the first. See `sync-memory.jsonl`.
  Sampling can miss shorter spikes. Native capture and API submission are
  separate experiments.
* `service.auto-memory` and `service.auto-soak` use the same 3 or 52 batches,
  sampling, per-daemon limits and growth rule. They build with `unic_e2e`
  for private clipboard selection. Two external processes hold distinct
  named pasteboards on macOS, Xvfb displays on Linux or noninteractive
  window stations on Windows. The Windows fixture checks the station is
  private before admitting the daemon and its normal child reader.
  The benchmark enables the Desktop adapter on both services. An external
  writer copies each PNG to the sender clipboard. The controller waits for
  new peer history and an empty received queue before probing the peer
  clipboard. Only a matching PNG SHA-256 read from that clipboard counts.
  There is no submissions request, explicit send or manual apply. The
  transfer window includes the external copy and readback. Driver memory
  is excluded. On Windows, `Readers` in the timeline holds private working
  sets in sender and receiver order. Require both child readers in every
  transfer batch and a separate peak below 80 MB for each. They may exit
  after inactivity. The daemon limit includes OS memory charged to the
  clipboard owner while the last image is available for paste.

The [mobile binding case](../../e2e/CASES.md) exercises the shared Android
and iOS observation path with two embedded Engines on a host. It checks
three batches of three unique 1024 ? 1024 PNGs, remote digests, combined
Go heap peak below 80 MB, average allocations including fixture generation
below 64 MiB per image, natural retained heap median below 24 MB after
30 seconds and post-GC object growth below 8 MB from batch one. It does
not measure native app memory, device clipboard access or UI overhead.

**Windows Quick Panel.** On an idle, signed-in Windows amd64 desktop, set
`UNIC_E2E_GUI=1` and run `sh ./bench run desktop.quick-panel-memory --json`.
Reserve the desktop and leave Ctrl+Alt+V free for the temporary tray.
The fixed standard run uses private profiles with 200 texts, 12 images
(2048 × 1536) and five files. It rejects profile overrides. The independent
`desktop.quick-panel` lifecycle comparison remains available on both desktop
benchmark platforms.

| Observation | Required result |
| --- | --- |
| First hidden panel and highest warm hidden median | Each < 40 MiB |
| Highest visible median | < 60 MiB |
| Settled growth across ten warm reopens | < 6 MiB |
| Maximum live decoded bitmaps after dismissal | 0 |
| Warm Ctrl+Alt+V to visible content, nearest-rank P95 of 25 | < 85 ms |

The production run measures only the panel PID. The first opening and ten
reopens each have five private working set observations 200 ms apart after
one second visible and two seconds hidden. Use each window's median.
Growth compares the median of the first three warm hidden windows to the
last three, floored at zero. The first opening has its own absolute check.
The tray, service and time before first use contribute no memory samples.

A separate instrumented run requires a fresh full-resolution preview event
and positive live bitmap count on every opening. The first runtime record
after two seconds hidden must include an explicit count, even after the view
is collected. Missing evidence, a changed PID, visibility mismatch, changed
clipboard or an incomplete run fails the job. No extra GC runs for the gate.

After the production memory windows, a calibration and a warm-up precede
25 global shortcut samples with at least 1.3 seconds hidden. The timer runs
from synthetic keyboard dispatch through the first matching desktop crop.
Both panel fill and text edges must match. Verify the foreground PID and
geometry, and discard all pixel buffers without writing screenshots. This
includes capture overhead and excludes keyboard hardware and display
scanout. The fixed ceiling applies even if a baseline was slower.
See `candidate/desktop.quick-panel-memory/1/report.json` for raw windows,
probe snapshots, executable hashes and latency samples. A missing desktop
or unavailable shortcut cannot yield a passing result.

Select these additional macOS ARM64 scenarios by ID. They each run one complete pass
per source, including the internal warm-up and settling windows. They reject
`--quick`, `--soak` and `--repetitions`. Group defaults stay unchanged.

| ID | Scope | Strict limit per window |
| --- | --- | ---: |
| `service.memory-gate` | Audit, paired image transfer and reconnect, thirteen windows | 80,000,000 bytes active and early recovery, 24,000,000 otherwise |
| `service.audit-memory` | Startup and post-query, two windows | 24,000,000 bytes |
| `service.reconnect` | Offline, post-search and online, three windows | 24,000,000 bytes |
| `desktop.helper-memory` | Resident Helper with a configured shortcut and notifications, no windows | 15,000,000 bytes |
| `desktop.idle-memory` | Visible History GUI, quiet samples | 100,000,000 bytes |

Use `service.image-paired` for separate production and probe diagnostics.
The full check uses only the production pair and evaluates each PID separately.
Run and compare evaluate the candidate's absolute peaks. Equality fails with
exit 3, even when the base is higher. Search P95 and recovery time are
diagnostic. A complete measurement can exceed its limit. Check the manifest
verdict and findings. Incomplete measurements fail and retain partial evidence.
Inspect `candidate/<id>/1/report.json` for native details. Keep the system
clipboard unchanged throughout a measurement.

The [full workflow](../../.github/workflows/full-checks.yml) runs
`Bench memory (macOS ARM64)` for nightly and manual runs, outside [release acceptance](releases.md#ten-merged-prs).
Nightly runs use hosted macOS. Manual runs on protected upstream main use the
disposable MacBook VM described above with a hosted `macos-15` fallback.
Release packaging requests skip this benchmark.
It runs service memory,
clipboard latency, Helper memory and Desktop idle memory in order through
`./bench`. A complete service memory regression
gets one bounded retry because macOS memory runs can vary between
identical virtual machines. The first failed run remains under `first/` in
the artifact. A second regression fails the shared job. Execution failures
that do not produce a complete regression are not retried. Later selected
checks still run after a measurement failure. Each check uploads its own
evidence.

PRs and merge groups run Linux checks only. They produce no macOS
measurements or `pr-test-report-<attempt>`. The default-branch reporter
can still update a unique open PR at the tested head with the run status.
It reports the missing execution report and has no memory table to show.
Use the full workflow artifacts for measured values.

### macOS unicd memory gate

Run `./bench run service.memory-gate --json` on macOS ARM64. The gate builds production `unic`
and `unicd` and starts the daemon on an isolated profile containing 12 audit
segments and 60,000 retained performance samples. It checks the startup
footprint at readiness and once per second for six seconds. It checks that
each of three seven-day Audit Log queries reads a known sample from every
segment. After 30 quiet seconds, it samples the footprint five times, one
second apart.

The same gate runs the paired image scenario with two isolated daemons and a
loopback relay. It verifies delivery of six PNGs, then samples each daemon
from 30 to 50 seconds after the transfer. Every physical footprint sample
in the startup, paired idle, and settled windows must be below 24,000,000
bytes per daemon. Transfer and the first 30 seconds of recovery must each
stay below 80,000,000 bytes per daemon. Equality fails. Lifetime peaks are
diagnostic.

The paired scenario sets `BENCH_HEAP_TIMING=1` on the sender. On macOS,
`heap3225` lines show the Unix timestamp in milliseconds, timer stage
(`reset`, `tick`, `busy` or `trim`), allocated heap bytes, in-use heap bytes,
idle heap bytes still held by Go, GC count and physical footprint in bytes.
The runner writes matching lines and the settled maximum to stderr with
the round number. In JSON mode stdout contains only the result document.
Use their timestamps to compare events with the sampling window. The
`settled max` line reports the sender's maximum sampled footprint in bytes
from 30 to 50 seconds, while `sender_recovery_30_50_mib` records the median
in MiB over the same window. Reading Go
memory statistics can affect timing. The gate still evaluates the external
physical footprint samples.

The reconnect check uses eight production peers and a hub built from the
same source with `unic_e2e` and `bench_probe` in an app bundle layout.
These tags enable a private named pasteboard and five-second Go runtime
samples for the measured hub. The receipt includes heap, stack, GC and
goroutine statistics. The check verifies the system pasteboard
sequence before and after the run. It uses a loopback relay and a local
telemetry endpoint. It seeds the same audit workload plus 4,396 generated
text records and search documents. Three repository Lua examples replace
machine-specific installed plugins. The check verifies that all three are
running. It uses the daemon's own cache, Go runtime and dial settings.

Before either approval, both isolated daemons must show one pending
request with the same nonempty fingerprint. Each daemon approves its
own observed revision and bindings. After approval, each must report the newly
approved peer as connected. An existing connection does not count. The
check waits up to 45 seconds for one hub status with all eight peers
connected before stopping the hub and seven peers. A failure during
daemon startup, pairing, readiness or shutdown records the setup step
without exposing pairing data. After the hub restarts, the check measures
three settled windows on this PID.
Each window starts after 30 seconds of settling. Samples are 250 ms apart.
Every hub footprint sample must be below the same 24,000,000 byte limit.
The check verifies the expected peer count at the start, every five seconds
and at the final sample of each window.

| Window | Connected peers | Samples | Preceding workload |
|---|---:|---:|---|
| `offline` | 1 of 8 | 240 | Cold restart with seven offline peers |
| `after_search` | 1 of 8 | 20 | 36 local API searches alternating 20 hits, one exact ID and no hits |
| `online` | 8 of 8 | 20 | Seven simultaneous peer restarts with a 45 second recovery deadline |

The reconnect receipt includes raw memory and CPU counters, per-window
footprint distributions, mean CPU as a percentage of one core, search
latencies and recovery time from the start of peer launches. The measured
footprint excludes child processes. Budget failures are evaluated after
collection so a regression in one window does not hide later measurements.
Optional macOS region attribution runs after sampling. A 15-second timeout
records a warning if `footprint -j` stalls. On tool failure, the snapshot
labels totals from `proc_pid_rusage` and leaves region categories absent.
The time series and budget checks use the same kernel samples in either case.

GitHub uploads the
`unicd-memory-gate` artifact even on failure. The root, `paired/` and
`reconnect/` reports have their own checksum manifests. The `first/run-*/` and
`retry/run-*/` directories contain the full benchmark and source hashes when
the bounded retry is used.
The service scenario runs without the Desktop UI.

### macOS Helper memory gate

On an authorized, idle macOS ARM64 desktop follow the
[local Helper check](../../app/desktop/prototype/helper/README.md#pr-memory-check).
The runner builds a signed pair with the production Desktop builder. Only
the service uses `unic_e2e` for a named pasteboard. The fixture starts
`unic-helper` in an empty private profile with notifications on and a test
shortcut registered. It verifies the executable, PID, service ownership and
absence of view processes at the boundaries of the workload.

Starting after readiness, the sampler reads `proc_pid_rusage` at 1 Hz.
The first five observations warm up the process. The maximum of the next
20 current Helper physical footprints must stay below 15,000,000 bytes.
The service, RSS and lifetime peak are diagnostic. An incomplete series,
a sample more than half a second off schedule, a process change or a system
clipboard counter change invalidates the measurement. The
`desktop-helper-memory` artifact contains the raw series and checksummed
benchmark report. This window covers idle residency with no UI activity.
It does not measure post-use reclamation or long-term growth.

### Helper UI idle memory checks

For the [Helper UI idle memory rule](desktop-runtime.md#helper-ui-idle-memory),
measure the incremental cost of Cue, the Quick Panel hold progress ring or
any other new or changed host UI interaction. The fixed 15,000,000-byte
macOS ARM64 gate still applies. Passing it alone cannot establish near-zero cost.

1. Compare matched builds on the same host with the same profile, triggers
   and service state. Use a control without the added UI work. Record the
   platform's process memory metric and the variation across idle runs.
   On macOS use the signed Helper's physical footprint.
2. Sample idle memory before the first display. Confirm that the UI appears,
   then repeat activation, dismissal and cancellation. Sample the same
   Helper process after cleanup using the same settling and sampling windows.
   Check for leftover windows, drawing resources and background work.
3. Report the before-use and post-use deltas against the control. Near-zero
   means no reproducible increase beyond control variation and no cumulative
   growth across cycles. Include any affected service or window processes
   so moving the cost cannot count as a saving. Keep the raw samples and
   replay steps. Mark missing evidence as unverified.

For the [signed Cue workload](../../app/desktop/prototype/helper/README.md#reproduce),
use the following acceptance targets.

- Keep the hidden Helper delta within the matched idle variation before and
  after repeated display. Release the native window, drawing resources and
  animation timer on close. Confirm the original Helper PID survives.
- Target less than 16 ms from receipt of `cue.updated` on the Helper event
  stream to the first matching frame submitted by the native renderer.
  Report the first display, later opens and replacement separately. This
  measures application presentation. Physical display scanout is unmeasured.
  Exclude deliberate suppression and transfer completion holds from this
  latency workload. Report missed or unmatched events.
- Do not launch the standalone Cue role when Helper owns the interaction.
  Compare simultaneous Helper, Cue and `unicd` memory at the same phases.
  Count each live PID once. The visible sum should decrease.

### macOS Desktop idle memory gate

Run `./bench run desktop.idle-memory --json` from a signed-in macOS ARM64 desktop.
The check starts the isolated service and verifies its PID before launching
the main window with the standard image-rich corpus. It checks a visible History row and confirms
that the same GUI process still owns all twelve image previews and one selected
original after sampling. The test uses the interactive build and a directory
clipboard. It checks that the system clipboard sequence stays unchanged.

The gate measures the main window process with the kernel physical footprint
counter. It samples once per second for 108 seconds. Idle samples start after
a 24-second warm-up and require 12 seconds without a History paint. The check
requires at least 42 consecutive idle samples, longer than the 30-second
history recovery interval. Each idle sample must be below 100,000,000 bytes.
When a probe reports a new paint, the interval since the previous probe is
treated as active because the probe retains the latest completed paint.
The receipt records the peak during startup and the peak during later paints.
The launch, role, window, build, and runtime diagnostics appear in the JSON receipt.
The batch job uploads the Desktop idle memory receipt and runtime samples
on failure as well as success.

## 不变量

- **生产构建零污染**：默认 `unicd` 与 `unic-desktop` 构建（无 `bench_probe`、`desktop_e2e` tag）绝不包含探针代码、不开启 `automation.sock`、不产生额外 goroutine；跨 OS 编译与 `production-boundary` 测试守住 `desktopdemo` 与核心 `engine/`/`internal/` 无依赖回流。
- **全量隔离与剪贴板无损（F1–F12）**：所有运行使用独立临时 `UNIC_HOME`；桌面默认场景强制 `Sync.Enabled=false`，可选无头场景 `unicd-image` / `unicd-image-paired` 仅连接进程内 `127.0.0.1` 回环 DERP 夹具且屏蔽外部中继与云端地址；禁止触碰或杀掉用户常规剪贴板或既有非本轮创建的 `unic*` 进程（仅按精确 PID 生命周期清理）；Track A 与 Track B 前后校验系统剪贴板序列号不变（`clipboard_unchanged=true`）。
- **Parallels VM 状态自动还原与产物核验**：`tools/bench/vm/run_parallels.py` 通过 `prlctl` 探测 VM 初始状态（如 `suspended`/`stopped`/`running`），仅当脚本主动恢复/启动了 VM 时才在结束/异常退出后恢复原状，避免干扰独立任务；宿主机交叉编译的 Track A/B 二进制须经 SHA-256 与 PE 架构校验后拷贝至 Guest 本地路径运行，最终报告输出至 `.build/bench/` 下的 Git 忽略目录。
- **严谨比较口径**：禁止跨越不同构建轨、不同数据集、不同样本平台或仿真态直接宣布绝对内存回归；`unic-bench compare` 仅对同平台/同配置基线对比相对变化与 `LeakCheck` 斜率阈值，且不在同一基准任务中混入生产代码优化改动。
- **零外链离线 HTML 可视化看板与受控 Pages 发布**：
  - `unic-bench run` 同步生成同目录单文件离线 `report.html` 并纳入 `SHA256SUMS`（`tools/bench/vm/run_parallels.py` 同步回收）；`unic-bench render`（及 `./bench render` / CI `dashboard` 作业）支持单报告与多平台并列看板渲染及 `--compare`/`--budget` 回归可视化，采用纯 Go 标准库 `html/template` + `embed` 内联 SVG/JS 与严格 CSP（`default-src 'none'`），守住双平台口径隔离、`VirtualQueryEx` `ReservedBytes` 独立展示、安全 JSON 转义与纯 DOM 文本渲染。
  - `.github/workflows/desktop-benchmark.yml` 支持 Nightly 定时调度（`schedule: 0 19 * * *` UTC）与手动 `workflow_dispatch`（含 `publish_pages` 布尔开关）；`publish` 作业强制门控 `github.repository == 'UniClipboard/UniClipboard' && github.ref == 'refs/heads/main'` 并授予 `contents: write` 与 `pages: write`。`tools/bench/ci/publish_pages.py` 严格 fail-closed 校验 `--summary-out`（禁止落入 `--pages-dir`）、`--dashboard-html`、`--run-id`、`--run-url`、已有 `manifest.json`（强制 `schema_version == 1` 且包含 `runs` 数组）以及保留归档读取路径反符号链接逃逸，并将变更严格隔离于 `gh-pages` 的 `/bench/` 子树（`index.html`、`history.html`、`manifest.json`、`runs/<run_id>/index.html`，保留最近 30 次），绝不修改根目录版本发布文件；推送阶段将 `publish_pages.py`、`git status --porcelain` / `git diff --cached` 隔离校验与 `git commit && git push` 置于最多 3 次重试循环内，遇非快进拒绝执行 `git fetch origin gh-pages && git reset --hard origin/gh-pages && git clean -fd -- bench` 后基于最新远端重新生成并推送（禁止 `rebase` 与 `--force`），推送成功后调用 `POST /repos/{owner}/{repo}/pages/builds` 触发 Legacy GitHub Pages 构建。

## 代码地图

| 路径 | 职责 |
|---|---|
| `tools/bench/cmd/unic-bench/` | Command dispatch, planning, impact selection, execution and evidence publication |
| `tools/bench/internal/snapshot/` | Git revision export and verified working tree capture |
| `tools/bench/internal/enginebench/` | Per-source probe binaries, overlays and observation parsing |
| `tools/bench/internal/servicebench/` | Service resources, single-arm audit and lifecycle checks, verified sync matrices |
| `tools/bench/internal/fixture/` | 确定性合成语料生成（`empty`/`standard`/`soak`）、临时 `UNIC_HOME` 隔离与 PID 级 daemon 管理 |
| `tools/bench/internal/sampler/` | macOS（`top`/`footprint`）与 Windows（`WorkingSet`/`PrivateWorkingSet`/`PrivateCommit`/`VirtualQueryEx`/Handles/GDI/USER/`debug/pe`）原生采样器及回归统计 |
| `tools/bench/internal/scenarios/` | Workload catalog, legacy suite parsing and native automation |
| `tools/bench/cmd/unic-bench/evidence.go` | Unified receipts, report publication and checksums. The unified HTML is a static table. |
| `tools/bench/internal/report/` | Shared statistics and rendering. Legacy Desktop outputs include `report.json`、`report.md`、零外链单文件离线交互看板 `report.html`、`comparison.json`/`comparison.md` 与 `SHA256SUMS`（`render` 支持单/多报告同屏对比及 `--compare`/`--budget` 可视化，严格守住双平台口径隔离与 XSS 转义） |
| `tools/bench/vm/run_parallels.py`、`test_run_parallels.py` | 宿主机交叉编译（`windows/arm64` 或 `amd64`）、Parallels VM 生命周期管理、Guest 隔离执行、产物回收（含 `report.html`）与单测 |
| `tools/bench/ci/publish_pages.py`、`test_publish_pages.py` | GitHub Pages `/bench/` 目录纯标准库发布工具（`index.html`、`history.html`、`manifest.json`、30 轮归档裁剪与严格路径/XSS/CSP/git 隔离单测） |
| `app/service/cmd/unicd/bench_probe.go` | `//go:build bench_probe` 纯标准库 `runtime/metrics` JSONL 探针（零 UI 依赖） |
| `app/desktop/internal/desktophost/bench_probe.go`, `app/desktop/cmd/unic-helper/bench_probe.go`, `app/desktop/cmd/unic-desktop/bench_probe_views.go`, `app/desktop/internal/desktopui/bench_probe.go`, `app/desktop/internal/desktopui/internal/browse/bench_probe*.go` | Shared runtime counters under `bench_probe` and launcher-only window cache sampling |
| `Makefile`, `.github/workflows/desktop-benchmark.yml`, `.github/workflows/full-checks.yml` | Local CLI shortcut, CI memory checks, Parallels, lifecycle comparison and scheduled or manual cross-platform runs |

## 规格与背景

- 首轮双平台实测基线回执：[Desktop 资源 Benchmark 首轮双平台基线回执](../exec/desktop-resource-benchmark-baseline.md)（macOS ARM64 + Windows 11 ARM64 VM 全量 `9/9 PASS`、归因结论与校验指纹）。
- 桌面运行时与组件契约：[桌面运行时与独立进程](desktop-runtime.md)、[Desktop E2E 契约](../contracts/desktop-e2e-contract.md)。
- 历史专项研究入口（已标记由本工具链取代）：[desktop-image-memory](../../tools/research/desktop-image-memory/README.md)、[quick-panel-memory](../../tools/research/quick-panel-memory/README.md)、[windows-desktop-memory](../../tools/research/windows-desktop-memory/README.md)。

## 缺口

- GitHub Actions 定时任务已在 macOS ARM64、Intel macOS、Windows x64 和 Windows ARM64 四个托管目标上通过，并将结果发布到 GitHub Pages：[2026-11-30 运行](https://github.com/UniClipboard/UniClipboard/actions/runs/46333153859) · [归档报告](https://uniclipboard.github.io/UniClipboard/bench/runs/46333153859/)。这只验证了云端流程，不替代物理 `windows/amd64` 与物理 Intel (`darwin/amd64`) 主机的本地基线；这两项实机验证仍未执行（`NOT_RUN`）。
- 物理全局热键与显示器首帧光子延迟、24 小时睡眠/唤醒及开启远端同步（`sync.enabled=true`）下的长周期网络资源基准仍不在当前场景覆盖范围内（`NOT_RUN`）。
