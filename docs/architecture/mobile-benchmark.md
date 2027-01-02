---
paths:
  - tools/bench/cmd/unic-bench/press.go
  - tools/bench/cmd/unic-bench/press_run.go
  - tools/bench/cmd/unic-bench/energy.go
  - tools/bench/cmd/unic-bench/compare.go
  - e2e/mobile/d5
  - e2e/ios-sync-latency/lab/d5.go
  - e2e/ios-sync-latency/lab/main.go
  - e2e/mobile-to-desktop/derp/main.go
  - tools/bench/internal/mobilebench
  - tools/bench/build-ios-welcome.sh
  - tools/bench/build-android-home.sh
  - app/mobile/e2e/perf
  - app/mobile/e2e/fixtures/perf
  - app/mobile/e2e/flows/ios-native-history.mjs
---
# Mobile startup, memory, interactions and sync benchmarks

`mobile.ios.welcome-memory` measures the host process of a Release development
app after a restart on the first onboarding slide. D0 has no account or history.
The result describes this simulator and page only. It cannot establish physical
device usage, launch latency, sync cost or steady-state history memory.

`mobile.ios.home-empty` (D1) and `mobile.ios.home-history` (D2) extend the
[native history flow](../../app/mobile/e2e/flows/ios-native-history.mjs).
Both finish onboarding without pairing and decline telemetry. D1 requires
the empty history message. D2 requires 400 texts and 100 PNGs. Both measure
a process restart, memory at 30–35 seconds and a return from the background.
These are E3 observations with F0 risk and no affected model properties.

## Build and replay

Use an idle Apple silicon Mac on AC power with nominal thermal state, Xcode,
the iOS 26.5 simulator runtime, Go, Node 22.23.4, Bun 1.4.2 and CocoaPods. Use the same network
and display settings throughout. Disable Simulator clipboard sharing. The
runner checks that `defaults read com.apple.iphonesimulator PasteboardAutomaticSync`
returns `0` before creating a simulator and on both sides of sampling. Run one
benchmark at a time. The lab creates an iPhone 16 Pro and accepts no existing
device ID. `UNIC_IOS_LAB=create` explicitly authorizes creation and deletion.
Leave the device untouched. The runner requests Simplified Chinese.

From the runner checkout, choose the product commits independently of the
harness. These examples reproduce the first SwiftUI control and Expo baseline.
Use trusted clean local clones and fresh, separate build directories. The
helper runs each revision's binding build and Xcode project. Expo also needs
its npm dependencies, prebuild and pods. Keep the generated `.app.json`
beside the app. The local receipt binds the commit and Release executable
digest. It is developer build evidence, not a signed store attestation.

```bash
set -eu
id=mobile.ios.welcome-memory
new=65f57eb1f9101e8b1ad5d5af7ae0d8c8ad5a4413
old=ios/v3.9.0-build.272
lab=$(mktemp -d /private/tmp/welcome.XXXXXXXX)
out="$PWD/.artifacts/mobile-performance"
mkdir -p "$out"
(cd e2e/mobile && bun install --frozen-lockfile)
git clone --local --no-checkout . "$lab/new"
git -C "$lab/new" checkout --detach "$new"
git clone --local --no-checkout . "$lab/old"
git -C "$lab/old" checkout --detach "$old"
bash tools/bench/build-ios-welcome.sh "$lab/new" "$lab/native"
bash tools/bench/build-ios-welcome.sh "$lab/old" "$lab/expo"
```

Existing control builds can be reused with their adjacent receipts. Set `lab`
to the same private parent directory. Run from the candidate harness checkout.

```bash
export UNIC_IOS_LAB=create
export UNIC_IOS_APP="$lab/native/Build/Products/Release-iphonesimulator/Unic.app"
export UNIC_IOS_BASE_APP="$UNIC_IOS_APP"
./bench list --json
./bench plan "$id" --json
./bench doctor "$id" --json
./bench run "$id" --quick --candidate "$new" --output "$out" --json
./bench compare "$id" --base "$new" --candidate "$new" --output "$out" --json
export UNIC_IOS_BASE_APP="$lab/expo/Build/Products/Release-iphonesimulator/UniClipboardUIShell.app"
./bench compare "$id" --base "$old" --candidate "$new" --output "$out" --json
```

The candidate defaults to committed `HEAD`. Missing or mismatched build
receipts block measurement. The [unified runner](desktop-benchmark.md#unified-benchmarks)
freezes the current flow and sampler for both products. Standard discards
round zero and reverses side order each round. Use `--repetitions 8` for a
longer comparison. Quick runs one exploratory round. Soak and mixed selections
are unsupported. The self-pair shows noise before comparing revisions.

## Home replay

Use the same `lab`, `out`, `new`, `old`, `UNIC_IOS_LAB` and `UNIC_IOS_APP`
as above. Reuse only builds whose receipts match. Run from the repository
root. Keep both products on the same machine and use the same Node version.

```bash
set -eu
node --test app/mobile/e2e/fixtures/perf/history.test.mjs
go test ./tools/bench/...
for mode in quick self paired; do
  for id in mobile.ios.home-empty mobile.ios.home-history; do
    export UNIC_IOS_BASE_APP="$UNIC_IOS_APP"
    case "$mode" in
      quick)
        ./bench plan "$id" --json
        ./bench doctor "$id" --json
        ./bench run "$id" --quick --candidate "$new" --output "$out" --json ;;
      self)
        ./bench compare "$id" --base "$new" --candidate "$new" --output "$out" --json ;;
      paired)
        export UNIC_IOS_BASE_APP="$lab/expo/Build/Products/Release-iphonesimulator/UniClipboardUIShell.app"
        ./bench compare "$id" --base "$old" --candidate "$new" --output "$out" --json ;;
    esac
  done
done
```

Each installation starts on the welcome page. The driver verifies that page,
performs setup, observes empty history and terminates the app. The
[fixture](../../app/mobile/e2e/fixtures/perf/history.mjs) requires an empty
App Group database and cold image preview directory before launch. It writes
synthetic inline representations directly to the existing history tables.
This bypasses normal import, search indexing and sync. It measures reading
and displaying these rows only. Each group of five rows contains a distinct
128 by 128 PNG at offset two. The seed, timestamps and IDs are fixed.
The fixture reads every row in descending order, checks counts and part
sizes and hashes the ID, kind, time, MIME type, size and bytes. The runner
checks the pinned SHA-256 before launch and again after resume. Generated
previews may accumulate during that launch.

The monotonic clock starts immediately before each `simctl launch` call.
Poll until a foreground accessibility observation shows a closed Add menu
and the expected history. Record visible time only on that first match.
Earlier incomplete or stale observations cannot stop the clock. The
checkpoint fails if no match arrives within the polling window.
D2 requires the leading cards 499, 498
and 497 in order. A screen image, welcome controls, an alert or a truncated
tree cannot prove readiness. The driver taps Add and requires enabled
camera, file and clipboard actions before recording interactive time.
It closes the menu and confirms the original home within 25 seconds of
launch. No clipboard action is invoked. These times include command startup,
accessibility polling, input and confirmation. They are upper bounds on
observed readiness and cannot establish first frame time.

After the restart, the sampler reads footprint and RSS once per second
from 30 through 35 seconds. Each counter contributes one median per round.
The driver verifies home again, presses the system Home button, waits one
second and polls the XCTest runner for `runningBackground` or
`runningBackgroundSuspended` on the bound device and bundle. A foreground
observation can be transitional. Allow up to ten reads within 15 seconds
without another button press. Missing runner state, an exited app or an
unavailable snapshot cannot prove backgrounding. Check `background_state`
and `background_observations` in the raw flow. Foregrounding must return the original PID.
The executable and process start tick must match through the second menu
interaction. This checks a short background transition without requiring
the process to be suspended.

## Android home and interaction replay

Use an idle Apple silicon Mac on AC power with nominal thermals. Install JDK
17, Node 22.23.4 or newer with `node:sqlite`, Python 3.11+,
the [Android build dependencies](../../app/android/README.md),
Android command-line tools, platform tools, emulator and
`system-images;android-35;google_apis;arm64-v8a`. Set `ANDROID_HOME`,
`JAVA_HOME` and `UNIC_PYTHON` to the SDK, JDK and Python executable.
Use a fresh local clone. The build helper checks for a clean tree, builds
the arm64 Go binding and Dev Release APK, and records its source and digest.
Keep both files together. Use the runner checkout for all commands.

```bash
set -eu
export PATH="$(dirname "$UNIC_PYTHON"):$JAVA_HOME/bin:$ANDROID_HOME/emulator:$ANDROID_HOME/platform-tools:$ANDROID_HOME/build-tools/36.0.0:$ANDROID_HOME/cmdline-tools/latest/bin:$PATH"
python3 -c 'import tomllib'
out="$PWD/.artifacts/mobile-performance"
mkdir -p "$out"
lab=$(mktemp -d /private/tmp/unic-mobile.XXXXXXXX)
rev=94c4dce8f8bfd57741ffa60337a52a9bbe378f7b
git clone --local --no-checkout . "$lab/src"
git -C "$lab/src" checkout --detach "$rev"
bash tools/bench/build-android-home.sh "$lab/src" "$lab/dev.apk"
export UNIC_ANDROID_LAB=create UNIC_ANDROID_APK="$lab/dev.apk"
export UNIC_ANDROID_BASE_APK="$UNIC_ANDROID_APK"
node --test app/mobile/e2e/perf/parsers.test.mjs app/mobile/e2e/fixtures/perf/history.test.mjs
go test ./tools/bench/...
for scenario in home-empty home-history history-scroll tab-and-detail settings-subpages search-typing; do
  id=mobile.android.$scenario
  ./bench plan "$id" --json
  ./bench doctor "$id" --json
  ./bench run "$id" --quick --candidate "$rev" --output "$out" --json
  ./bench compare "$id" --base "$rev" --candidate "$rev" --output "$out" --json
done
```

The Android lab creates a private headless Pixel 6 AVD without the host
clipboard UI or snapshots. It binds the assigned console port to the new
AVD name, waits for boot and destroys that instance on exit. Each round
requires an absent development package. The driver verifies the installed
APK digest, skips pairing, declines telemetry, completes setup and observes
empty history. It stops the app, edits an isolated database copy using
the same D1 or D2 fixture, and checks the manifest before restart and after
stopping. Device file operations use the app UID. Keep this AVD exclusive.
Headless mode avoids the GUI clipboard bridge. The lab does not read host
clipboard contents or certify clipboard integrity on Android.

`home-empty` and `home-history` start the clock when `am start -W` returns.
Read `raw/round.json` for six samples at 30 through 35 seconds. Each must
finish before the next second. Check Home before and after the window and
window focus, PIDs and start ticks around each reading. Require the UI,
`:sync` and every other package process. Match each `dumpsys meminfo -s`
header. Sum TOTAL PSS in KiB per sample, then take the median of the six
sums and divide by 1024. Report UI and service medians separately. Other
processes remain individually identifiable in the raw samples.

The [background gate](../../app/mobile/e2e/README.md#android-background-sync-memory)
still requires a dedicated phone, three independent reboots, five samples
per phase and a median of at most 69 MiB for each phase. It subtracts
SwapPSS before summing. A foreground AVD result cannot verify that gate.

## Interaction evidence

Install Python 3 for XML parsing. Use the same four action names with `mobile.ios.` and the iOS build and
replay commands above. Only run a paired comparison after a valid Quick
and self-pair. The [standalone harness](../../app/mobile/e2e/perf/README.md)
retains its own defaults. The unified runner imports the selected flow
once per round and owns all warmups and alternation. Each action uses D2.
Check the ordered checkpoints in `raw/round.json` and the final home.

| Action | Required observations |
| --- | --- |
| `history-scroll` | Six swipes remove the leading records and reveal older ones. Six reverse swipes restore the head. |
| `tab-and-detail` | Three visits to text 499 with detail controls, back to history, Devices, Settings and history. |
| `settings-subpages` | Open Sync, History, Storage and Network in turn. Verify each destination and return to Settings, then history. |
| `search-typing` | Three cycles of 123 matching only text 123 and 998 matching zero with the empty view. Close search and verify the unfiltered head. |

Android resets UI `gfxinfo` before the action and reads `framestats` for
the same PID. `Stats since` must advance at reset and stay unchanged
through the flow. Verify positive rendered and profile counts, janky count
divided by rendered count as a percentage and the system 50th percentile
in ms. Each is one observation per round. iOS requests Animation Hitches
for the attached simulator process and requires frame and hitch tables.
Recording including attachment must finish the flow within 110 seconds.
Resolve XML cell references before checking the PID and duration for each row.
Divide total hitch milliseconds by elapsed flow seconds. These windows
include observer and gesture time. The iOS 26.5 simulator can report that
Hitches is unsupported. A completed UI flow alone then supplies diagnostic
evidence only. Record the metric as NOT_RUN. Never infer zero hitches from
a missing table or compare the two platforms' rates. The command exits
with an error and no metric on failure. Check `completed`, `steps` and
`checkpoints` first. An incomplete flow is an action failure. A complete
flow with `unsupported: true` means the instrument was unavailable. Other
failures at `animation-hitches` need trace or parser investigation.
Check `trace.phase`, attachment, exit code and error flags in `round.json`.
For well-formed exports the driver keeps XML with cell references, PID
and durations in `raw`. Replay a table with
`python3 app/mobile/e2e/perf/animation.py "$schema" "$pid" < "$dir/$round/raw/$schema.xml"`
using its file stem, `trace.pid` and the round path from `manifest.json`.
The private trace and free-form recorder output can contain device data
and are excluded from the evidence.

## D5 sync replay

`mobile.ios.sync` and `mobile.android.sync` extend the
[latency lab](../../e2e/ios-sync-latency/lab/d5.go) and the
[nine-image binding check](../../bindings/mobile/image_memory_test.go).
E4 covers an independent macOS Engine sender process and a native mobile
receiver. F0, no model properties or product behavior changes. Each round
starts with private empty profiles. The lab joins by ticket, observes pending
peers and explicitly approves both identities with their revisions and
fingerprints. It closes the setup receiver before launching the installed
app on that profile. Only the running app can receive the nine sends.
Automatic sync, LAN Direct, cloud relay and telemetry are off. No host
clipboard action is needed.

Use the [Mac prerequisites](#build-and-replay) and [AVD setup](#android-home-and-interaction-replay).
Reserve exclusive access and keep simulator pasteboard sharing off. Use a
disposable clean checkout. The Android helper's `d5` argument temporarily
injects a private DERP map reader into the **test build** and restores its
source on exit. This APK carries `d5-local-derp-v1` in its receipt and is
only accepted for D5. The iOS app uses the existing map environment variable.
Keep each adjacent build receipt. For an independent replay reuse these
verified binaries or build fresh ones. Run from the clean candidate harness
commit. Retain `git rev-parse HEAD` and the manifest's `harness_sha256`.
The product `rev` does not pin the runner, E2E helpers or scripts.
Android requires `su` and foreground `HomeActivity` at each read. The AVD
uses `adb reverse` for the map and relay TCP ports even on direct attempts.

For Android D5 the fresh app also needs the native first-run preference.
`mobile-setup.json` alone leaves `HomeActivity` showing the animated welcome
page. Before launch the driver writes `guide-complete` to the private
`home-layout` preferences as the app UID. It requires the D1 empty history
checkpoint before measuring. The foreground history can then render incoming
previews during the nine sends. Check `AndroidHome` in every `raw/sync.json`.
Replay rejects absent or non-D1 checkpoints. Use the original harness for
older runs and keep them separate from measurements on the history page.

```bash
set -eu
rev=3b6eb2ea4f59c01d3295accea289c5e93ae755e8
out="$PWD/.artifacts/mobile-performance"
mkdir -p "$out"
lab=$(mktemp -d /private/tmp/mobile-d5.XXXXXXXX)
git clone --local --no-checkout . "$lab/src"
git -C "$lab/src" checkout --detach "$rev"
bash tools/bench/build-ios-welcome.sh "$lab/src" "$lab/ios"
bash tools/bench/build-android-home.sh "$lab/src" "$lab/dev.apk" d5
export UNIC_IOS_LAB=create UNIC_ANDROID_LAB=create UNIC_D5_PATH=derp
export UNIC_IOS_APP="$lab/ios/Build/Products/Release-iphonesimulator/Unic.app"
export UNIC_ANDROID_APK="$lab/dev.apk"
export UNIC_ANDROID_BASE_APK="$UNIC_ANDROID_APK" UNIC_IOS_BASE_APP="$UNIC_IOS_APP"
for id in mobile.ios.sync mobile.android.sync; do
  ./bench plan "$id" --json
  ./bench doctor "$id" --json
  ./bench run "$id" --quick --candidate "$rev" --output "$out" --json
  ./bench compare "$id" --base "$rev" --candidate "$rev" --output "$out" --json
  ./bench run "$id" --soak --candidate "$rev" --output "$out" --json
done
```

Run serially. Standard pairs alternate order with one warmup and three
measured rounds per side. Soak has one warmup and six measured rounds.
For cross-version comparisons the sender and tools come from the candidate
snapshot for both sides. Set each base binary and revision explicitly.
Use `UNIC_D5_PATH=direct` for a separate attempt on a network supporting
direct UDP. A requested path alone establishes nothing. The default disables
direct UDP on the sender and uses an isolated local Tailcat DERP. For each
PNG require one operation-specific audit result, `p2p`, `sent`, the expected
target and `remote_received`. Cross-check the selected path against the
private relay's forwarded byte counter from commit through completion.
Require zero for direct and at least 3 MiB for DERP (incompressible PNG).
Reject unknown, inconsistent, mixed or unsupported paths. This is evidence
of the observed path with a conservative traffic check, not packet tracing.
Local DERP does not measure Internet or cloud relay latency.

The [shared generator](../../e2e/mobile/d5/png.go) uses PCG seeds 2–10 and
1024×1024 PNGs. Send three batches of three sequential images. Stop the app,
then inspect its database and payloads. Require nine separate remote rows,
one PNG each, from the paired sender. Hash each actual payload in ascending
sequence and hash the nine lowercase hex digests with a newline after each.
Reject any extra, duplicate, reordered or changed image. Raw `sync.json`
stores peer digests, counters and timings. Discard private lab profiles.

| Observation | Definition per round |
|---|---|
| `delivery_ms` | Sum of nine sender monotonic `CommitContent` start to successful operation observation intervals. Poll every 40 ms. Excludes input generation, import and audit lookup. No cross-device wall-clock subtraction. The 30 s send context also covers import, relay reads and audit. Reject batches over 90 s. The round context expires after six minutes. |
| CPU | Receiver CPU seconds divided by measured elapsed seconds × 100, one core = 100%. iOS uses host process cumulative CPU. Android sums user and system ticks at verified 100 Hz for every package process, including UI and `:sync`. |
| Windows | The controller uses one monotonic origin and shared boundary samples. Idle starts on connection and includes any remaining startup work. Observe ≥5 s, then alternate each batch (including import, IPC, polling, audit and final counter read) with ≥3/10/35 s recovery for Quick/standard/soak. `*_window_ms` sums actual read-end intervals per phase. |
| Sampling | Wait 500 ms after each read, with a final read on batch completion. Allow 200 ms scheduling slack. Each read must take under 500 ms on iOS or 4 s on AVD. Reject missing samples, changed PID, process start, process set or decreasing CPU counters. Android reads are sequential and perturb the workload. |
| Memory | iOS host `phys_footprint` for the app process. Android foreground total PSS across the package, without subtracting SwapPSS. Sum before converting to MiB. Baseline and recovered use medians of up to five final reads of idle and last recovery. Observed peak is the maximum across sync samples, including boundaries. `growth_mib` is last minus first recovery median within one process lifetime. |

Soak measures repeated recovery within each nine-image round. It cannot
establish multi-hour leak freedom. Each round has a fresh pair. Keep Go heap,
physical device memory and the Android background gate separate. From the
returned `dir` run `./bench verify-d5 "$dir"` for Quick, standard or soak
and the [common checks](#all-scenarios). The verifier checks checksums,
schedule, distinct endpoints, raw observations, samples and aggregate reports.
Keep the original directory name and paired reports together. Checksums
detect drift and do not authenticate the operator.

### Controlled physical energy

E5 is **NOT_RUN** without explicit permission, a dedicated physical phone,
an isolated sender and a calibrated external power meter measuring the
entire device supply with no charging or parallel USB power. Never convert
CPU, simulator readings or elapsed time into battery consumption.

1. Run `./bench energy-d5 export "$lab/images"` into a new private directory.
   Use a dedicated development-signed receiver with private container export
   and an isolated headless sender built from the same product revision.
   Set `UNIC_HOME` to a fresh private sender directory. Run `unic daemon
   start --no-clipboard` and `unic config set audit.enabled true`.
   Pair explicitly, verify both identities, start with empty history, disable
   automatic sync, use a fixed network path and foreground screen, then
   allow the phone to reach nominal temperature.
2. For each trial create a fresh private directory `trial`. In `controls.txt`
   record model, OS, meter and calibration, supply, battery state, brightness,
   radio, signal, ambient and thermal state and app build. Exclude device IDs.
   Use the same controls, alternate builds and obtain at least three complete
   trials per build. Keep the original instrument export privately.
3. Trigger one 90 s meter capture. Record 30 s idle, then at 30 s explicitly
   send `01.png` through `09.png` as original PNG representations in order,
   waiting for each remote receipt. With the phone named `D5Receiver`
   as the only authorized peer, run the following at the 30 s marker.

   ```bash
   for image in "$lab"/images/0[1-9].png; do
     unic send --to D5Receiver --png "$image" >/dev/null || exit 1
   done
   ```

   Finish before 60 s. Leave the final
   30 s for recovery. Reject late sends, path changes, thermal transitions,
   charging, missing records or any unverified controls. Export `meter.csv`
   with header `start_ms,phase,mean_uw` and 900 successive 100 ms interval
   means in integer µW from the instrument. Start at 0, label each 300 rows
   `idle`, `sync`, `recovery`. Require 1–100,000,000 µW. Never interpolate gaps.
4. In `energy.json` record `Platform` (`ios` or `android`), `Device`
   (`physical`), `Source` (`external-meter-10hz`), `Route` (`direct` or
   `derp`), and true `Approved`, `Isolated`, `Nominal`, `NoCharging`.
   Use lowercase SHA-256 hex for `BuildSHA256`, `TraceSHA256` (CSV),
   `ControlsSHA256`, `Sender` and `Receiver` (peer identities). Populate
   `History` from actual remote records in order with `Origin` and payload
   `SHA256`. Populate `Transfers` from the nine sender results with `Target`,
   `Status` (`sent`), `Receipt` (`remote_received`), `Route` (`p2p`) and
   `Path` from the audit. Independently check the path on the lab network.
   The two peer digests must differ. Each origin, target and path must
   match `Sender`, `Receiver` and `Route`, respectively.

   Stop both apps after measurement (`unic daemon stop` on the sender).
   Use the authorized lab's container export to copy the receiver's
   `unic.db`, any WAL and `history/` into a private snapshot outside the
   trial directory. On iOS use the App Group's `Library/Application Support/unic-v2`
   and on Android use the app's `files/unic-v2`. Set `receiver` to that
   absolute directory and `segment` to the trial's sole sender
   `audit-segments/seg_*.sqlite` with any WAL alongside. Use a fresh
   sender for each trial. Reject split or inaccessible snapshots.
   Record the scalar fields above in `controls.json` after checking each
   assertion, including the independently verified endpoint hashes and
   actual installed build digest. Generate the two arrays and file digests
   without copying raw databases into the report.

   ```bash
   set -eu
   go run ./e2e/ios-sync-latency/lab d5-history "$receiver" >"$trial/history.json"
   go run ./e2e/ios-sync-latency/lab d5-audit "$segment" >"$trial/transfers.json"
   (cd "$trial" && jq --slurpfile history history.json --slurpfile events transfers.json \
     --arg trace "$(shasum -a 256 meter.csv | cut -d' ' -f1)" \
     --arg controls "$(shasum -a 256 controls.txt | cut -d' ' -f1)" \
     '. + {History:$history[0], Transfers:$events[0], TraceSHA256:$trace, ControlsSHA256:$controls}' \
     controls.json >energy.json)
   ```
5. Run `./bench energy-d5 verify "$trial"` and inspect the original trace
   and controls independently. The tool validates the supplied assertions,
   digests and sample grid, then integrates each 30 s window in joules.
   `BuildSHA256` is format checked. The controls file must be nonempty
   and match its digest. Manually check hardware, build provenance, controls
   across trials, calibration, timing alignment, operation-to-image mapping,
   alternating order and trial count. Report whole-device energy separately from
   simulator reports. Restore lab settings, stop the sender and remove
   test pairings and profiles.

## Evidence

For iOS home restart and resume inspect `raw/flow.json` for the pinned manifest, positive
ordered `visible_ns`, `interactive_ns`, `restored_ns` for both phases,
`background`, `verified` and `stopped`. Divide nanoseconds by 1,000,000 for
milliseconds. In `raw/memory.jsonl` require six consecutive targets, the
launch PID and start tick, positive counters and completion no more than
250 ms late. Average the two middle values after sorting each counter
and divide by 1,048,576. Check `samples.json`, then recompute measured
round medians and ranges excluding round zero. Reject missing samples,
changed manifest, wrong page, failed action or incomplete cleanup.

### Welcome observations

The driver prepares a separate observer session on the fresh simulator.
Both products share a bundle ID. Before each subsequent round the lab removes
the previous installation so no round upgrades or downgrades an existing
profile. Each round installs the selected app, checks its executable, verifies
a separate diagnostic welcome launch and terminates it. Both launches use
`zh-Hans` with locale `zh_CN`. Time zero is the return of the second `simctl launch`.
Outside the 5–20 second window, observe-only accessibility snapshots must
show the foreground development bundle, first slide title and both enabled
welcome controls without activation or an alert. Video stays off. Darwin
`proc_pid_rusage` supplies footprint and resident bytes with the process
start tick. Each read must finish within 250 ms of its target. A changed PID
or start tick, a missing counter, an invalid page or failed cleanup stops
publication. Retain the first run directory and stderr before investigating.

Use the returned `artifacts.directory` as `dir`. Check `complete`, `mobile.cleaned`,
the expected order and empty `skipped` in `manifest.json`. Inspect
`raw/flow.json` in each round for build, process, timing and termination.
For every `raw/memory.jsonl`, verify targets 5, 6, 7 and 20 in order. Sort
the first three byte values per counter and take the middle value. Keep the
fourth separately. Divide by 1,048,576 to match `samples.json`. Each launch
contributes one observation per metric. Compare the median and range of
measured rounds with `report.md` or `report.html`.

### All scenarios

Set `dir` to the returned `artifacts.directory`. Check `complete`,
`mobile.cleaned` and empty `skipped` in `manifest.json`. Only paired
runs have `base.json`.

```bash
(cd "$dir" && shasum -a 256 -c SHA256SUMS)
if test -f "$dir/base.json"; then ./bench compare "$dir/base.json" "$dir/candidate.json" --json; fi
go test ./tools/bench/...
```

Offline comparisons require both sides of the same paired run. Verify
checksums before use. Quick returns `insufficient_evidence`. Standard pairs
report `unassessed` without a regression threshold. RSS is diagnostic only.

## Offline press export

Use `./bench press` for internal review. It never contacts a store or device.
Help exits 0, malformed arguments exit 2 and rejected evidence exits 5.
Keep private inputs under `.artifacts/mobile-performance/assets/` in separate
directories per build. Use trusted [release candidates](../contracts/release-mobile-contract.md#mobile-candidates).
Verify the workflow run, attempt, source commit and checksums before import.
For Expo `ios/v3.9.0-build.272`, match `UniClipboard.ipa` against the signed
candidate job's `candidate.json`. For SwiftUI use the corresponding Release
device archive export from the iOS workflow. Record candidate status separately
from publication. Never strip an architecture, rezip a simulator app or treat
uncompressed ZIP entries as installed bytes. For Android use `candidate.json`
and the matching direct arm64 APK, the ABI-specific receipt for other APKs,
or `aab-candidate.json` and the Play bundle. Keep each file's original name.

Set `old`, `new`, `apk1`, `apk2` to the four receipt paths and `run` to a
complete paired `run-*` directory. Omit absent groups. Use a single receipt
for an unmatched version. Repeat `--run` for other independent pairs.

```bash
set -eu
./bench compare "$run/base.json" "$run/candidate.json" --json
dir=$(./bench press --size "$old,$new" --size "$apk1,$apk2" --run "$run")
(cd "$dir" && shasum -a 256 -c SHA256SUMS)
cat "$dir/简报.md"
go test -count=1 ./tools/bench/...
```

For a device estimate, keep the private source export at
`$old.delivery.source` alongside `$old.delivery.json` (repeat for the other
receipt). Transcribe a single device and OS row, omit missing fields and
use positive integer bytes. Record the original unit and conversion with
the source. Use decimal MB × 1,000,000 or MiB × 1,048,576. Have a second
reader check the row and rounding. The tool verifies file digests and scope,
not the transcription or vendor signature. Use only model names, no device
identifiers. Example fields with synthetic placeholders follow.

```json
{
  "source": "app-store-connect",
  "source_sha256": "<sha256 of private export>",
  "package_sha256": "<artifact.sha256>",
  "device": "iPhone16,1",
  "os": "iOS 26.5",
  "install_bytes": 12345678,
  "download_bytes": 7654321
}
```

IPA estimates accept `app-store-connect` or `app-thinning`. AAB estimates
accept `play-console` or `bundletool` (download only for bundletool).
Direct APKs have no Play estimate. Require the same format, ABI, source,
model and OS for differences. Raw file sizes always refer to one intact
artifact per build. Missing estimates stay NOT_RUN.

Each invocation creates `.artifacts/mobile-performance/export-*/press/`.
Read `简报.md` with `evidence.json`. Match receipt and package digests or
the original `SHA256SUMS` digest and run IDs. Check every round including
warmup against `samples.json`. The exporter replays memory and timing,
uses the verified `round.json` observations for interactions, pools measured
rounds and repeats the offline comparison. It rejects Quick, self-pairs,
incomplete runs, checksum failures and mismatched reports. Inspect the
original frame tables separately when auditing the native instrument.
Repeat the command and compare both exports' checksums. Keep unfavorable
changes and ranges. Unassessed simulator observations establish no product
improvement or physical-device performance. Review locally before sharing.
