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
