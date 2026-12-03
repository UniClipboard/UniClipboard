# Desktop Sidebar Navigation Allocation and Memory Receipt

Status: software-renderer investigation, optimization, unit/race tests, and `sidebar-navigation` E2E accepted on branch `investigate-sidebar-memory` (PR #2640, closing #2639). Native process `phys_footprint` / `PrivateWorkingSet` A/B benchmarks remain `NOT_RUN` in this receipt.

## 1. Environment and Dependencies

| Field | Value |
| --- | --- |
| Host OS / Arch | `darwin/arm64` (Apple Silicon) |
| Go toolchain | `go1.27.4 darwin/arm64` |
| UI framework | `github.com/egoist/mygo v0.9.2` (identical across all measured revisions) |
| Tracked PR / Issue | PR #2640 / Issue #2639 |

## 2. Measurement Methodology

The diagnostic probe drives the real `app/desktop/internal/desktopui` view (`d.view`) through `mygo`'s software tester (`ui.NewTesterWith`) at `1100 × 900` DIP with `ui.TitleBar{Height: 52, Left: 80}` and synthetic demo data (`newDemo("history", "light")`). No native window, GPU context, or `unicd` service is started.

- **Navigation sequence**: 51 consecutive cycles of `History → Devices → History → Settings → History` (204 clicks total; 51 visits to Devices, 51 to Settings, 102 to History). Every destination is verified after each click, followed by `tt.Advance(1 * time.Second)` so all transitions and springs run to completion.
- **Sampling & aggregation**: Each configuration runs in 3 fresh test processes. Reported figures are medians across the 3 runs.
- **Metrics**:
  - `startup_heap_MiB`: `runtime.MemStats.HeapAlloc` after `runtime.GC()` following initial mount.
  - `cycle_11_heap_MiB` / `cycle_51_heap_MiB`: post-GC `HeapAlloc` after cycle 11 and cycle 51 (checks for monotonic page-retention leaks).
  - `navigation_alloc_MiB`: `TotalAlloc(cycle 51) - TotalAlloc(startup)` (cumulative Go heap allocations during the 51-cycle sequence).
  - `view_builds`: total invocations of the root `d.view(c)` callback.
- **Control overlays**: Diagnostic overlays (`rail-off`, `rail-colors-off`, `rail-geometry-off`, `rail-match-off`, `rail-press-off`, `rail-size-off`) were applied via `go test -overlay` only to isolate individual animation classes in `activity_rail.go`.
- **Harness caveat (`Tester.settle()`)**: `mygo`'s `Tester.Click` calls `settle()`, which loops up to 20 synchronous `runFrame()` calls at `t=0` whenever `requested` is set — including for paint-only `AnimatePose` (`rt.repainting = true`). During `Advance(1s)` (which calls `surfaceFrame()`, matching a real window), paint-only `AnimatePose` executes `repaintFrame()` with **0** `d.view(c)` rebuilds (asserted directly by `TestActivityRailSwitchDoesNotRebuildViewDuringSlide`). Therefore, `rail-off` provides the clean rebuild baseline without the `settle()` harness spin.

## 3. Revision Identity

| Revision | Full SHA | Role |
| --- | --- | --- |
| `aec73b501` | `aec73b5017c1478d78f8fdd00e4ff87f772a2ebf` | Pre-redesign baseline (first parent of PR #2602, before persistent Activity Rail) |
| `e1cdcd886` | `e1cdcd886bfbd05ab700be401b8c6a55b398f167` | Merge of PR #2602 (persistent Activity Rail + unified top chrome bar) |
| `5dbdef272` | `5dbdef2723075698a15b1378fe4e99350aced5fd` | First parent of PR #2625 (previous History detail action bar) |
| `9a0a5dc43` | `9a0a5dc43ba806dd4fa23246d555d102eb807e52` | Merge of PR #2625 (redesigned History detail `ActionDock`) |
| `e155864dc` | `e155864dce51315d69cb093b63ef94348b2bfbe2` | Pre-optimization `main` HEAD investigated |
| `3e7e07105` | `3e7e07105ae956a7ab4eb24c23b39a4a5b6bf841` | Optimization commit 1: P0 (`ActivityRail` paint-only + `ActionDock` fixes) + P1 (hot-path allocs) + P2-1 (workspace transient cleanup) |
| `cddb4eac1` | `cddb4eac14f0f837082bb133d37c7a7d0d2692ad` | Optimization commit 2: P2-2 (unified top-level `SplitView` + `ActivityRail` shell in `view.go`, closes #2639) |

## 4. Measurement Results (51 Cycles, 3-Run Medians)

### 4.1 Baseline, Regression, and Post-Optimization Comparison

| Revision | Mode | Startup Heap (MiB) | Cycle 11 Heap (MiB) | Cycle 51 Heap (MiB) | Navigation Alloc (MiB) | View Builds |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| `aec73b501` (pre-PR #2602) | `default` | 11.170 | 14.364 | 14.350 | 190.496 | 819 |
| `e1cdcd886` (PR #2602 merge) | `default` | 11.314 | 14.609 | 14.627 | 970.016 | 11,325 |
| `e1cdcd886` (PR #2602 merge) | `rail-off` | 11.226 | 14.529 | 14.523 | 181.787 | 717 |
| `5dbdef272` (pre-PR #2625) | `rail-off` | 11.454 | 14.690 | 14.723 | 181.938 | 717 |
| `9a0a5dc43` (PR #2625 merge) | `rail-off` | 12.602 | 15.781 | 15.803 | 473.841 | 2,769 |
| `e155864dc` (pre-fix `main`) | `default` | 12.685 | 16.567 | 16.581 | 1,074.751 | 11,357 |
| `e155864dc` (pre-fix `main`) | `rail-off` | 12.604 | 15.811 | 15.825 | 473.822 | 2,769 |
| `3e7e07105` (P0 + P1 + P2-1) | `p0p1-optimized` | 11.648 | 14.799 | 14.813 | 668.646* | 8,469* |
| `3e7e07105` (P0 + P1 + P2-1) | `rail-off` | 11.629 | 14.831 | 14.833 | 165.324 | 615 |
| `cddb4eac1` (+ P2-2 unified shell) | `rail-off` | **11.642** | **14.835** | **14.831** | **165.361** | **615** |

\* Includes `mygo` `Tester.Click` -> `settle()` 20-iteration synchronous `runFrame()` spin at `t=0` triggered by paint-only `AnimatePose`; `Advance(1s)` (`surfaceFrame()`) performed 0 view rebuilds.

### 4.2 PR #2602 Single-Class Motion Ablations (`e1cdcd886`)

Disabling any single animation class left overlapping `rt.animating` timers active over the 150–220 ms window; only disabling all overlapping full-rebuild animations (`rail-off`) eliminated the rebuild burst:

| Mode (`e1cdcd886`) | Cycle 51 Heap (MiB) | Navigation Alloc (MiB) | View Builds |
| --- | ---: | ---: | ---: |
| `default` | 14.627 | 970.016 | 11,325 |
| `rail-colors-off` | 14.555 | 969.988 | 11,325 |
| `rail-size-off` | 14.630 | 970.008 | 11,325 |
| `rail-press-off` | 14.632 | 960.239 | 11,223 |
| `rail-match-off` | 14.633 | 919.197 | 10,509 |
| `rail-geometry-off` | 14.646 | 915.924 | 10,509 |
| `rail-off` | 14.523 | 181.787 | 717 |

## 5. Root Causes and Applied Changes

1. **No monotonic page-retention leak**: `mygo`'s `rt.prune()` collects unbuilt page `rt.states` on the next frame (cycle 11 vs cycle 51 post-GC heap remained flat at 16.57 vs 16.58 MiB before optimization and 14.84 vs 14.83 MiB after optimization).
2. **P0-1 (`3e7e07105`) — `ActivityRail` paint-only motion** (`app/desktop/internal/desktopkit/activity_rail.go`): Replaced `ElementTransition{Position, Size, Match}`, `Colors: true`, and `AnimateTo("rail-press-scale")` with single persistent selection/indicator elements driven by paint-only `AnimatePose`.
3. **P0-2 (`3e7e07105`) — `ActionDock` phantom spring and blur removal** (`app/desktop/internal/desktopkit/actionbar.go`, `motion.go`): Stopped initializing `lastRowW: 320` on mount (which caused ~19 full-view spring rebuilds on every entry to History); fit `glass-bg` statically at rest and run `SnappyMorphBox` only across actual phase transitions; removed offscreen `Blur: 3`; short-circuited idle `SnappyErrorShake`; deferred `filterDockTargets` to `phase == "pick"`.
4. **P1 (`3e7e07105`) — Per-frame hot-path allocation cleanup**: Moved `tagSheet` slice clone/filter/sort into `k.Sheet` callbacks (`tag_manager.go`); cached `desktopkeys.ActionsForPlatform()` and `shortcutModReplacer` and replaced per-frame command map/closures with a `switch` (`keys.go`, `keyboard_bindings.go`); added lazy `ToolbarIconMenuProps.ItemsFunc` for `sendMenuItems()` (`toolbar.go`, `history.go`); hoisted inline `ui.CubicBezier(...)` calls to package-level singletons.
5. **P2-1 (`3e7e07105`) — Workspace-exit transient cleanup** (`activity_rail.go`, `live_details.go`): Released full-resolution selected history image (`edge == 0`), pairing QR bitmap (`clearPairingQR`), and plugin form/pairing state when leaving a workspace.
6. **P2-2 (`cddb4eac1`, closes #2639) — Unified top-level shell** (`view.go`, `history.go`, `devices.go`, `activity_rail.go`, `settings.go`): Hoisted shared `SplitView` and `ActivityRail` outer chrome into `viewState.renderWorkspaceShell`.

## 6. Verification Receipts and Unmeasured Boundaries

- `go test -race ./app/desktop/internal/desktopkit/...`: **PASS** (including `TestActivityRailSwitchDoesNotRebuildViewDuringSlide`, `TestActionDockIdleMountHasNoPhantomSpringAndPickerMorphs`, `TestSnappyErrorShake`).
- `TMPDIR=/tmp go test -race ./app/desktop/internal/desktopui/...`: **PASS** (full package, including `TestSwitchWorkspaceReleasesTransientState`).
- `make desktop-e2e CASE=sidebar-navigation`: **PASS**.
- `go run ./tools/docscheck` & `golangci-lint v2.15.0`: **PASS** (0 lint issues).
- `go build -o /dev/null ./app/desktop/cmd/unic-desktop` and `windows/amd64` cross-build + NSIS installer packaging: **PASS**.
- **Unmeasured (`NOT_RUN`)**: Native macOS `phys_footprint` / `IOSurface` and Windows `PrivateWorkingSet` A/B runs via `unic-bench` comparing `aec73b501`, `e155864dc`, and `cddb4eac1`.
