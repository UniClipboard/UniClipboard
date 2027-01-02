# Mobile Smoothness Benchmark Harness

For iOS simulator restart, resume and memory, use the [isolated home replay](../../../../docs/architecture/mobile-benchmark.md#home-replay).
`./bench` owns simulator creation, build selection, warmup and alternating rounds.

This harness drives repeatable UI workloads through the shared [mobile E2E runner](../../../../e2e/mobile/README.md) and captures native frame-timing and hitch metrics on Android and iOS.

## Prerequisites

Follow the [mobile setup](../README.md#setup) to install the locked E2E
dependencies and run the preflight. Use Node.js 22.23.4 and an isolated
Release build with synthetic history on a dedicated test device. Complete
setup and start on the Clipboard tab in grid view. Use English or Simplified
Chinese for the localized tab and search controls.

Pass exactly one `--device` with the full, case-sensitive ID. The harness
never chooses a device from the available targets. It accepts the following
targets for `perf/flows` only.

- Android requires the exact serial of an authorized, fully booted test phone
  or emulator. The harness checks the serial reported by ADB on a phone.
  Every ADB command targets the requested serial.
- iOS requires the hardware UDID of an available, trusted iPhone or iPad,
  or the UUID of a booted iOS Simulator. Use the hardware UDID shown by
  Xcode, not a device name or a CoreDevice identifier. Keep the device
  unlocked and enable Developer Mode. Configure XCTest signing in Xcode.
  Set `AGENT_DEVICE_IOS_TEAM_ID` if the driver needs an explicit signing team.

The shared device check defaults to virtual devices for live tests, v1
migration and MCP. Physical performance runs use the driver's exact ID
binding. Use physical devices for release baselines. Compare emulator or
simulator runs only with the same virtual device configuration.

The harness optionally installs the exact artifact supplied with `--app`
and records its SHA-256. Omit `--app` to measure an existing installation.
The harness checks the artifact ID before installation. The flow runner
receives `APP_ID=app.uniclipboard.UniClipboard.dev` on iOS and
`APP_ID=app.uniclipboard.android.dev` on Android. It drives the installed
app. Flashlight inherits the same environment and `ANDROID_SERIAL` from
`--device`. Set `FLASHLIGHT_BIN` only to override the executable on `PATH`.

Each scenario runs one warmup followed by `N` measured iterations (default
`3`). With `--collector both`, each measured iteration drives the flow
separately for `gfxinfo` and Flashlight. Keep the starting state repeatable.
The run fails if `gfxinfo` reports no rendered frames or no jank percentage,
or if Flashlight reports no frame rate. Inspect the raw captures in the
output directory before repeating a failed measurement.

## Included scenarios (`flows/`)

| Scenario | What it stresses |
|---|---|
| `history-scroll` | Fast vertical scrolling, cell reuse, image and text layout, deceleration |
| `tab-and-detail` | Opening and closing a detail view and switching between tabs |
| `settings-subpages` | Settings root scroll + push/pop navigation across Sync, History, Storage, and Network subpages |
| `search-typing` | Opening search, live typing/erasing queries, and list re-filtering (Engine search) |

> Seed 200–500 synthetic text and image items before running `history-scroll` and `search-typing` so measurements reflect real workloads.

## Usage

For isolated D2 interaction measurements use the [unified mobile replay](../../../../docs/architecture/mobile-benchmark.md#interaction-evidence).
`./bench` owns the schedule and invokes one flow per round through `round.mjs`.
The standalone commands below retain their original scheduling and budgets.
Keep unsupported simulator traces out of comparisons.

Run from `app/mobile`:

### Android (`dumpsys gfxinfo framestats`)

Set `ANDROID_TEST_SERIAL` to the exact phone serial for this example.
For an emulator, substitute its explicit serial, such as `emulator-5554`.

```sh
node e2e/perf/run.mjs \
  --platform android \
  --device "$ANDROID_TEST_SERIAL" \
  --app ../expo/android/app/build/outputs/apk/release/app-release.apk \
  --iterations 3
```

### Android with Flashlight (`@perf-profiler/profiler`)

Install Flashlight and make its CLI available to the harness.

```sh
node e2e/perf/run.mjs \
  --platform android \
  --device emulator-5554 \
  --collector both \
  --iterations 3
```

### iOS physical device (`XCUITest` + `XCTOSSignpostMetric.scrollingAndDecelerationMetric`, recommended)

For an independent native measurement, connect an unlocked test iPhone over USB and use the standalone XCUITest runner.

```sh
node e2e/perf/run-ios-xcuitest.mjs \
  --device <ios-udid> \
  --team <apple-development-team-id> \
  --iterations 3
```

The runner builds `e2e/perf/ios-xcuitest/SmoothnessBench.xcodeproj`, drives the already-installed Release app (`app.uniclipboard.UniClipboard.dev`), exports `xcresulttool get test-results metrics` (including Apple's native `Hitch Time Ratio (ms/s)` on physical devices), and writes `receipt.json` + `summary.md`.

### iOS (`xcrun xctrace` with Animation Hitches)

Set `IOS_TEST_UDID` to the exact hardware UDID. The harness uses
`devicectl` for physical devices and `simctl` for simulators. Supply a
provisioned device build with `--app` to install it before the benchmark.
With a supplied build, Instruments attaches by `CFBundleExecutable`.
For a preinstalled build, the expected executable is `Unic`.
The target must support Animation Hitches and export a hitch table.
A simulator may lack this template.

```sh
node e2e/perf/run.mjs \
  --platform ios \
  --device "$IOS_TEST_UDID" \
  --iterations 3
```

### Regression comparison & CI gate

Compare against a saved baseline receipt and fail the process if budgets are exceeded:

```sh
node e2e/perf/run.mjs \
  --platform android \
  --device emulator-5554 \
  --baseline e2e/results/<baseline-run>/receipt.json \
  --strict
```

### Dry run (validate flows and options without a device)

This loads each selected module and checks its exports and target platform.
It skips device discovery, installation, UI interaction and metric collection.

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

Each run writes to `app/mobile/e2e/results/perf-<timestamp>-<platform>-<pid>/`:

- `receipt.json` — full structured metrics, raw per-iteration stats, device info, artifact hash, budget verdicts, and baseline deltas
- `summary.md` — concise Markdown table suitable for PR comments
- Raw captures (`*-gfxinfo.txt`, `*-flashlight.json`, `*.trace`, `*-hitches.xml`)
- Separate E2E directories for each warmup and collector run. Follow `stages[].output` in the benchmark receipt to find the flow receipt, `junit.xml` and screenshots. The harness omits raw driver output and records a SHA-256 digest of the device ID.

## Self-test

Run the parser and evaluator unit tests:

```sh
node --test e2e/perf/parsers.test.mjs
```
