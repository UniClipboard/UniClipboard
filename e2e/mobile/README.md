# Mobile E2E

The native iOS app and Android Expo app use [e2e](https://github.com/e2e-inc/e2e) 0.26.1 and
`@e2e-dev/mobile` 0.13.1. The CLI and the project MCP server share
[e2e.config.ts](e2e.config.ts). The runner uses one worker, explicit
locators, no model calls and no test retries. Desktop tests keep their own
drivers.

## Run from the repository root

Use Node from `app/.nvmrc`, Bun 1.4.2, Python 3.11+, Go from
`go.mod` and the [native prerequisites](../../app/mobile/e2e/README.md).
Use disposable devices with synthetic content. Setup resets application data.
These commands require an already booted device and an isolated Release build
of `app.uniclipboard.UniClipboard.dev` on iOS or `app.uniclipboard.android.dev` on Android. The iOS controller installs the clipboard fixture.

```sh
(cd e2e/mobile && bun install --frozen-lockfile)
node e2e/mobile/check.mjs
node app/mobile/e2e/run.mjs --platform ios --device "$UDID" --app "$APP" --suite v1
node app/mobile/e2e/run.mjs --platform android --device "$SERIAL" --app "$APK" --suite v1
```

Use absolute build paths. The `test:ios` and `test:android` package scripts
forward `--device` and `--app` to the same controller for `v1`.

| Entry | What it checks |
| --- | --- |
| [`--suite pixels`](../../app/ios/README.md#iphone-pixel-gate) | Native iPhone tabs, settings, direct presentations and returns with same-run pixel comparisons in both appearances |
| `--suite native` | Runs live, v1 and legacy mobile SQLite acceptance in sequence with one installed build |
| `--suite v1` | Encrypted vault, incorrect passphrase recovery, partial import, clean start and cold launch after removing the source |
| `--suite migration` | Legacy mobile SQLite import, missing attachment repair and restart |
| `--suite live` | Engine setup, history intake, search, send, pairing cancellation, settings and diagnostics |
| `--suite shell`, `--suite account` | Navigation, selection and account controls in the demo build |
| `--suite transfer-demo` | Archived iOS demo receive progress, send retry, cancellation, copy and list layout |
| [Transfer UX](../../app/mobile/e2e/transfer-ux/README.md), [conflicts](../../app/mobile/e2e/conflict/README.md) | Real peers, transfer feedback, cancellation, retry and conflict resolution |
| [Mobile to desktop](../mobile-to-desktop/README.md), [iOS latency](../ios-sync-latency/README.md) | Fingerprint verification, explicit approval, payload delivery and timing |
| [Performance](../../app/mobile/e2e/perf/README.md) | Native frame measurements around the same mobile driver |

The v1 suite builds [v1fixturegen](cmd/v1fixturegen/main.go) from the checkout.
Each test launches with its own source, data and cache directories. On Android
use a Google APIs emulator with the built-in `su` tool. The controller verifies
the isolated shell UID and uses that UID to stream private fixtures and read
back the database. It leaves adbd unchanged. Play Store images lack this tool.
On iOS it uses private temporary directories on the simulator host. The
verifier checks setup state, source integrity, record counts (5, 4, 0), tags
and attachment bytes after closing the app. The test removes its temporary
directories.

## Codex MCP

[Project configuration](../../.codex/config.toml) registers
`unic_mobile_e2e` over stdio. Start Codex at the repository root after
installing dependencies and installing the shell on a disposable device.

```sh
E2E_PLATFORM=ios E2E_DEVICE="$UDID" codex
# Or use Android in a separate session.
E2E_PLATFORM=android E2E_DEVICE="$SERIAL" codex
```

Check registration with `codex mcp get unic_mobile_e2e`. Restart an existing
client to load the project settings. Call `open_session` with the configured
target, inspect `tools`, use `call` with the session ID and tool `observe`,
then `close_session`. Do not run MCP and a suite on the same device at once.
The preflight checks module imports, CLI discovery and MCP initialization
without launching a device. To exercise the installed app over stdio, run
`node e2e/mobile/check.mjs --session` with the two device variables set.
Launch the installed shell on the selected device first. The initial MCP
snapshot reads the running app and does not launch it. To isolate the device
driver from other worktrees, export `AGENT_DEVICE_STATE_DIR="$(mktemp -d)"`
before starting the client and use the same directory for the CLI probe.
An interactive session may expose screen contents.
Use synthetic data only and keep raw observations private.

## Evidence

The controller writes a timestamped directory under `app/mobile/e2e/results/`.
Its receipt identifies the app artifact, exact flow hashes and the test source.
Source identities record the Git commit and a digest of tracked changes and
nonignored untracked files. A clean checkout has a null worktree digest.
Capture the build source at build time with `node e2e/mobile/source.mjs` from the
repository root. Save its JSON outside the checkout and pass it to the suite with
`--build-source FILE`. Without a build source receipt, only the artifact bytes
and test source are identified.
Each flow has its own receipt, sanitized JSON, JUnit XML and selected screenshots.
The same flow can record its attempt with `--record-video`. The runner saves
the local MP4 beside the flow receipt on both passing and failing attempts when
the driver produces a complete recording. A successful test with a missing
requested video fails evidence collection and keeps the test result in the report.
CI automatically keeps failed-attempt video for opted-in synthetic flows.
A passing run discards its recording unless you requested it explicitly.
The runner checks the MP4 header, size and hash before publishing it.

Use [the suite controller](../../app/mobile/e2e/README.md#builds-and-suites) to
install a known demo artifact and capture feature evidence. If the matching build
and fixtures are already installed, run a single flow directly:

```sh
node e2e/mobile/run-flow.mjs --platform ios --device "$UDID" \
  --flow app/mobile/e2e/flows/search.mjs --output "$FRESH_EVIDENCE_DIR" --record-video
```

The driver records the whole simulator or emulator screen. Use disposable
devices and synthetic data. An Expo flow can opt in with
`export const recordVideo = true` after confirming that its whole attempt is
safe to share. First-run setup, navigation, search, selection, account and the iOS transfer demo
opt in. Pairing and Relay setup with secrets and v1 passphrase entry
cannot opt in. Review the recorded frames before attaching the video to a PR.

Reports keep statuses, durations, an allowlist of error codes, known phases and
repository-relative failure locations. The receipt records the device connection
state and detects new Android crashes and ANRs when the exit records are available.
The controller discards raw screen trees, device IDs and messages. It withholds screenshots
for pairing and relay setup. An app session can end when the CLI exits.
Keep transient interactions and approval checks inside a single flow.
The runner requires a fresh output directory and checks every expected case.
Keep first failures and inspect the failed stage before rerunning. Use the
controller for fixtures that need a second process or specific launch options.
Never include pairing tickets, raw hierarchies or clipboard contents in logs.

## Diagnose a failed flow

Read the flow's `report.json` and `trace.md` first. Preparation timings cover
boot, the iOS runner and opening the app when the driver reports them.
Steps include elapsed time, assertion read counts, polling time and accessible
node counts when available. Zero reads means the poll recorded no samples.
An absent count means that the driver supplied no measurement. A failed
first-run visibility check also probes the screen tree without printing it.
Each run-level error has its own JUnit case, separate from test failures.
The controller collects screenshots and video before validating the JUnit count.

The wrapper enables failure traces outside private and v1 flows. It publishes
a typed summary and discards the raw trace, step arguments and UI text.
Use the CLI directly on a fresh disposable simulator for private inspection.
Only use the following example with an installed, unconfigured test shell,
an empty pasteboard and no real accounts or secrets. Keep raw output local.

```sh
cd e2e/mobile
export E2E_PLATFORM=ios E2E_DEVICE="$UDID" E2E_TELEMETRY_DISABLED=1
export UNIC_FLOW="$(realpath ../../app/mobile/e2e/flows/live-setup.mjs)"
mkdir -p results
export UNIC_OUTPUT="$(mktemp -d "$PWD/results/step-XXXXXX")"
node_modules/.bin/e2e run --step --trace on --video retain-on-failure
```

At the interactive prompt, use `s` to inspect the current screen.
Without a terminal use `node_modules/.bin/e2e run --step next` and then
`node_modules/.bin/e2e run --step rest` from the same directory.
Use `--step stop` to end a paused run. After it exits, use the MCP session
probe above to observe the installed shell. CI never waits for a human.

## HarmonyOS

Use Python 3.11 or newer, the repository Go version, a C compiler and an Apple Silicon Mac. Build the [development HAP](../../app/harmonyos/README.md#build-on-apple-silicon) from the same checkout. Run the following commands from the repository root. The first one needs no emulator.

```sh
python3 -B e2e/mobile/harmony_peer.py
python3 -B e2e/mobile/harmony.py --port "$PORT"
```

Use a dedicated API 24 phone emulator with Chinese system language, 1080 x 2340 at 480 dpi, a working network connection, clipboard sharing disabled, and no installed development bundle. The driver requires hdc on PATH. It binds only to the selected local emulator port. It installs the signed HAP, starts one real Engine at a time in an isolated host directory, and removes its installation on exit. It uses the normal short code service. The macOS peer operates on Engine content without changing the Mac clipboard. Keep the emulator exclusive and unlocked. The runner checks the screen lock and wakes the disposable display before installation. On a slow emulator use `hdc -t "$target" shell power-shell timeout -o 600000` during the run and restore the original timeout with `hdc -t "$target" shell power-shell timeout -r` on exit. No manual approvals of unknown peers are allowed.

The host replay blocks an actual export on a full pipe. It checks that cancel,
suspend and close complete before the reader goes away. It also verifies that a
retired invitation cannot start a rendezvous request.

The driver reads temporary UI hierarchies to compare pairing fingerprints. It never writes invitation values to reports. It checks rejection and refusal of an obsolete approval. While the peer withholds approval, it checks that one tap leaves the reviewed fingerprint in the waiting sheet, including after a return from the home screen. It then checks connection after mutual approval, text paste, a return transfer, reopening the application, image paste, and original-byte PNG and file returns. The runner records a HAP digest, host library digest, timing from ability launch through detection of the page title, one process PSS sample and screenshots in a new ignored `.artifacts/harmonyos/run-*` directory. The launch measurement includes UI observation time. A simulator result cannot establish physical LAN, background or power behavior.

## HarmonyOS diagnostic reports

Use the [HarmonyOS lab](#harmonyos) and the [development toolchain](../../app/harmonyos/README.md#build-on-apple-silicon).
Keep the emulator exclusive, unlocked and free of the development bundle.
Run `python3 -B e2e/mobile/harmony_reports.py --port "$PORT"` from the root.
The runner builds a temporary HAP. A Go overlay replaces the report origin
with a loopback fixture. The runner checks the packaged library before installation.
The bottom sheet opens with a summary without an ID. Dismiss and reopen it,
confirm and check the synthetic ID. Reopen the sheet and expand previous reports
below the preview. Select the saved ID, cancel deletion, then confirm deletion. Inspect the
screenshots and result in `.artifacts/harmony-reports/run-*/`. The lab does
not contact production or test the deployed service, recipient or system clipboard.
See the [protocol checks](../../formal/diagnostic-reports/README.md) for DR01–DR05.

## HarmonyOS scenes

Use Python 3.11 or later with Pillow for screenshot inspection. Build and sign both [HarmonyOS packages](../../app/harmonyos/README.md#demo-and-scene-capture) first. Use an unlocked, disposable Chinese API 24 arm64 emulator without the demo bundle installed. From the repository root run the suite with a dedicated emulator port.

```sh
python3 -B e2e/mobile/harmony_scenes.py --port "$PORT"
```

The suite verifies package separation, exercises catalog navigation and launches every applicable Expo scene by its own ID. Each case requires visible UI landmarks and a continuous background across the status bar on the 480 dpi phone profiles. The runner checks empty states and approval exclusions separately. It writes the exact images, HAP and source digests, observation results and cleanup status to `.artifacts/harmony-demo/scenes-*/`. Review the PNGs for layout and compare them with the iOS views. Demo results cannot establish native synchronization. Replay the live suite independently.

Run the interaction replay at 1080 × 2340 and 480 dpi with the default font size and light appearance. It exercises native sheet drag, nested Back, swipe without opening details, a 21st synthetic record across the page boundary, tab return, paused send controls, explicit recipients, the clipboard entry and onboarding swipes. Use fresh Demo installs for dark appearance and larger font checks. Validate the review scope, action positions and navigation with the system font scale enabled. Keep the device and data set fixed for performance comparisons. A recording's frame sampling rate cannot establish presentation FPS.

### HarmonyOS nearby pairing

The live and Demo replays verify that Add Device keeps the Devices tab under
one sheet. Stop, reopen and both code panes exercise window teardown and
return. The live replay continues through actual code pairing. The Demo
`devices-empty` case shows scanning. The `devices` case uses Expo's nearby
samples to check both choices, the full fingerprint, unchanged sheet and
action bounds after a vote, dismissal without a duplicate request and one-tap
rejection. Use `--record-approvals` for the additional `nearby-review.mp4`.
Only synthetic labels and fingerprints may appear in the recording. These
checks do not establish discovery between two physical LAN peers.

### HarmonyOS history motion

Run `python3 -B e2e/mobile/harmony_scenes.py --port "$PORT" --record-history` on the same 1080 × 2340 lab. Install neither package manually before the suite. The runner checks the default two-column grid, native menu choice, regular and compact row heights, layout persistence after restart, scroll collapse, tap expansion, horizontal tab drag and the five add actions. It checks that selecting two records disables single-item copy and send. The list must still support the existing swipe, nested return and automatic append of record 21. The recorder captures only the shared Demo scene. The two MP4 files have adjacent timing reports.

### HarmonyOS search

Use the standard 1080 × 2340 phone lab. Configure the system software keyboard in advance with the owner's consent. The verified setup uses the basic Chinese 26-key layout. The runner does not accept keyboard terms. Keep the keyboard visible when the search input gains focus.

The default scene replay opens search on the shared home seed. It checks keyboard clearance, link and time menus, a multi-term query, four simultaneous filters, empty results, separate clearing actions, detail return and short and long pulls. It also checks that closing a list search restores the last visible item. The live replay searches for the returned text after restart and opens the original record. The host-only flow checks a match beyond the initial text preview and first result page, calendar bounds, tag intersections and a read-only second page.

### HarmonyOS content and settings

Use the same keyboard, fresh install and 480 dpi lab as the search replay.
Run the following command to include five display recordings. The same
assertions run without capture by default.

```sh
python3 -B e2e/mobile/harmony_scenes.py --port "$PORT" --record-management
```

The home scene selects a range, changes granularity, joins noncontiguous
text, edits the output, dismisses Send and checks the source. It reorders
and hides shortcuts, checks the result after restart, opens hidden actions
through complete menus and restores defaults. The devices scene opens
the full fingerprint, pauses and resumes one binding, changes a local name
and reopens the sheet. Settings checks nested return, retention limits and
the secondary pages. The MP4 files retain real display sampling intervals.

The live replay checks retention and device name persistence across process
restarts. After comparing the returned media it opens the system chooser
for text, a PNG and a document. It cancels without selecting a destination
and checks that the three records remain selected. No receiving application
or external delivery is exercised.

### HarmonyOS record surfaces

The standard scene replay includes detail and long-press preview for text, links, images, documents and directories in the shared home scene. It checks the native menu, tag editor, pin and star state, partial and complete return gestures, inline delete expiry, preview-to-detail transition and dismissal to the original list. A directory must offer no copy action. The regular list also exposes More by swipe. Opening Send and then returning must keep detail open. Use the normal scene replay without simultaneous video capture for these screenshots. The live replay checks text and PNG clipboard operations via the detail toolbar and compares file and image bytes on return.

### HarmonyOS approval motion

Use the same disposable 480 dpi lab as the scene suite. Use a portrait phone with at least 560 vp of usable height. Install FFmpeg on the host for optional recordings.

```sh
python3 -B e2e/mobile/harmony_scenes.py --port "$PORT" --record-approvals
```

The scene suite uses only the isolated Demo package. The two LAN scenarios and a code pairing each approve with one tap. A second prompt fails the case. The driver checks the same sheet, device name, title, dismiss action, primary control and footer bounds. For new and trusted LAN peers it checks both rejection before approval and cancellation after approval. Each takes one tap. The request disappears and a trusted peer keeps its cross-network path. Closing the waiting view after a local code approval keeps the pairing. The detailed view retains the fingerprint. No peer connection is made. A directly opened waiting state also checks the detailed height. A layout mismatch fails the run.

Recording samples the emulator display continuously with hdc and snapshot_display. Each MP4 preserves wall-clock timing at 30 output frames per second without motion interpolation. The adjacent JSON records actual frame intervals. Approval clips must retain visible sheet edges and an undimmed header. Rejection and cancellation clips must return to the undimmed page without a second overlay. Each tar archive retains only the controlled emulator frames. Never record the live pairing suite. Run emulator suites serially.
