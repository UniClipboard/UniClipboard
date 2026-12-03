# Mobile Smoothness Benchmark Harness

This harness drives repeatable UI workloads through Maestro and captures native frame-timing and hitch metrics on Android and iOS.

## Design principles

- **Release builds only**: Always benchmark Release builds (Hermes bytecode, no Metro/Dev overhead).
- **Physical devices for baselines**: Simulators and emulators virtualize GPU/ProMotion timing. The runner supports physical devices and emits a warning when run on a simulator/emulator.
- **Warmup + multi-iteration medians**: Every scenario runs 1 unmeasured warmup pass followed by `N` measured iterations (default `3`), reporting median/min/max values.
- **Zero extra package dependencies**: Uses Node.js built-ins, `adb`, `xcrun xctrace`, `maestro`, and optionally `flashlight`.

## Included scenarios (`flows/`)

| Scenario | What it stresses |
|---|---|
| `history-scroll` | Fast vertical inertial scrolling on `FlashList` (cell recycling, image/text layout, deceleration) |
| `tab-and-detail` | Card → Detail push/pop and bottom tab switching (`react-native-screens`, `expo-blur` / `expo-glass-effect`, Reanimated) |
| `settings-subpages` | Settings root scroll + push/pop navigation across Sync, History, Storage, and Network subpages |
| `search-typing` | Opening search, live typing/erasing queries, and list re-filtering (`segmentit` + Engine search) |

> Seed realistic history data (e.g. 200–500 mixed text/image items) before running `history-scroll` and `search-typing` so measurements reflect real workloads.

## Usage

Run from `app/expo`:

### Android (`dumpsys gfxinfo framestats`)

```sh
node e2e/perf/run.mjs \
  --platform android \
  --device <adb-serial> \
  --app android/app/build/outputs/apk/release/app-release.apk \
  --iterations 3
```

### Android with Flashlight (`@perf-profiler/profiler`)

Install Flashlight (`curl https://get.flashlight.dev | bash` or set `FLASHLIGHT_BIN`), then run:

```sh
node e2e/perf/run.mjs \
  --platform android \
  --device <adb-serial> \
  --collector both \
  --iterations 3
```

### iOS physical device (`XCUITest` + `XCTOSSignpostMetric.scrollingAndDecelerationMetric`, recommended)

Maestro 2.x only drives iOS Simulators, and Apple Instruments `Animation Hitches` is only supported on physical iOS devices. For automated physical-iPhone smoothness benchmarks, use the standalone XCUITest runner (connect the iPhone over USB and keep it unlocked):

```sh
node e2e/perf/run-ios-xcuitest.mjs \
  --device <ios-udid> \
  --team <apple-development-team-id> \
  --iterations 3
```

The runner builds `e2e/perf/ios-xcuitest/SmoothnessBench.xcodeproj`, drives the already-installed Release app (`app.uniclipboard.shell`), exports `xcresulttool get test-results metrics` (including Apple's native `Hitch Time Ratio (ms/s)` on physical devices), and writes `receipt.json` + `summary.md`.

### iOS (`xcrun xctrace` — Animation Hitches, manual/attached)

Connect a physical iPhone (recommended; check UDID via `xcrun xctrace list devices`) with a Release build installed:

```sh
node e2e/perf/run.mjs \
  --platform ios \
  --device <ios-udid> \
  --iterations 3
```

### Regression comparison & CI gate

Compare against a saved baseline receipt and fail the process if budgets are exceeded:

```sh
node e2e/perf/run.mjs \
  --platform android \
  --device <adb-serial> \
  --baseline e2e/results/<baseline-run>/receipt.json \
  --strict
```

### Dry run (validate flows and options without a device)

```sh
node e2e/perf/run.mjs --platform android --device DEMO --dry-run
node e2e/perf/run.mjs --platform ios --device DEMO --dry-run
```

## Default smoothness budgets

- **Android (`gfxinfo`)**:
  - `jankyPct <= 5.0%`
  - `p95Ms <= 1.0 × frameBudgetMs` (`16.67ms` @ 60Hz, `8.33ms` @ 120Hz)
  - `p99Ms <= 2.0 × frameBudgetMs`
  - `frozenFrames (frame > 700ms) == 0`
  - Optional Flashlight: `averageFps >= 55.0`
- **iOS (`xctrace Animation Hitches`)**:
  - `hitchTimeRatioMsPerSec <= 5.0 ms/s` (Apple guideline)
  - `maxHitchMs <= 100 ms`

## Outputs

Each run writes to `app/expo/e2e/results/perf-<timestamp>-<platform>-<pid>/`:

- `receipt.json` — full structured metrics, raw per-iteration stats, device info, artifact hash, budget verdicts, and baseline deltas
- `summary.md` — concise Markdown table suitable for PR comments
- Raw captures (`*-gfxinfo.txt`, `*-flashlight.json`, `*.trace`, `*-hitches.xml`) and Maestro logs

## Self-test

Run the parser and evaluator unit tests:

```sh
node --test e2e/perf/parsers.test.mjs
```
