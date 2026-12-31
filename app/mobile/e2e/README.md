# Native mobile E2E

The E2E modules in `flows/*.mjs` exercise the installed shell app. They cover navigation and detail
return, unavailable device actions, local settings, search/empty states, selection
and demo deletion. They produce per-flow evidence.

Use a disposable, already booted iOS Simulator or Android emulator. The runner
requires an explicit device ID and a real Release Simulator `.app` or `.apk`.
It verifies the isolated application ID and installs that exact artifact before
running flows. It never starts or deletes a device. Flows reset only the shell's
application data. Do not use a device with shell data you want to preserve.

The Android preflight checks package manager responsiveness, window focus,
the keyguard and system error dialogs. Only a missing focus during startup
gets a short wait. Inspect the health summary in the receipt if execution stops.
The runner never dismisses a dialog or retries a failed business action.
Android waits for the clean setup control in the active driver session
before recording and checks it again in the live flow. Image deletion
requires stationary bounds and a visible confirmation. Each tap uses a fresh locator's native bounds once. The driver refuses to start a confirmation tap after the three-second window.
The flow retains failure video and screenshots across both restarts.

On iOS the fixture writes a fresh launch nonce to its sandbox after seeding.
The driver requires that nonce and exact simulator pasteboard readback.
A missing marker, unavailable readback or wrong sample fails the scenario.
The marker contains no clipboard data.
The Android `v1` suite clears only the disposable shell profile once before
the three cases. This removes legacy Expo databases left by `migration`.
The cold restart within each case keeps its migrated data.

For foreground image intake, rebuild and install the
[clipboard fixture](fixtures/android-clipboard/build.sh) on the selected
disposable emulator. Run `live-setup` first. Each write must produce a fresh
private receipt after clipboard readback. The separate 12-second Engine
history check starts after the shell returns to the foreground.
An unconfirmed write also fails the wrong-MIME case.

## Setup

Use Node.js 22.23.4 from `app/.nvmrc`, Bun 1.4.2 and Python 3.11+
(CI uses 3.13). Run these commands from the repository root before
running either mobile harness.

```sh
(cd e2e/mobile && bun install --frozen-lockfile)
node e2e/mobile/check.mjs
node e2e/mobile/run-flow.mjs --version
```

The [mobile runner](../../../e2e/mobile/README.md) uses `@e2e-dev/mobile`
and its pinned `agent-device` dependency. The preflight reads the project
MCP registration with Python's `tomllib` and checks the MCP handshake and
tool list without opening a device session. No model credentials are needed.

- On macOS, select Xcode with the matching iOS Simulator SDK and runtime.
  Use `DEVELOPER_DIR` to select a specific Xcode installation. The driver
  builds its XCTest runner on first use. Allow writes to its cache.
- On Android, set `ANDROID_HOME` to the SDK directory and put `adb` and
  `apkanalyzer` on `PATH`. Set `APKANALYZER_BIN` to override the latter.
  The driver ships snapshot and input helper APKs. Allow installation on
  the disposable emulator.
- For migration, install `sqlite3` and `tar`. On macOS use
  `export PATH="$(brew --prefix sqlite)/bin:$PATH"`. The system CLI can
  reject read-only WAL databases without sidecar files. The harness sets
  the iOS launch overrides and Android fixture paths for each case.

## Builds and suites

Build the [native iOS app](../../ios/README.md#development-builds) from the repository root.
Use an isolated iOS simulator. The shared test runner requires Node and Bun.
The application itself only uses Xcode and the Go binding.

```sh
UNIC_MOBILE_RELEASE_PLATFORM=ios ./bindings/scripts/build-mobile.sh
xcodebuild -project app/ios/Unic.xcodeproj -scheme Unic -configuration Release \
  -destination 'generic/platform=iOS Simulator' \
  -derivedDataPath /tmp/unic-ios CODE_SIGN_IDENTITY=-
```

For Android, from `app/expo`:

```sh
(cd android && ./gradlew assembleRelease -PreactNativeArchitectures=arm64-v8a)
```

From `app/mobile` select a disposable, already booted simulator or emulator.

```sh
node e2e/run.mjs --platform ios --device <simulator-uuid> \
  --suite native --app /tmp/unic-ios/Build/Products/Release-iphonesimulator/Unic.app
node e2e/run.mjs --platform android --device emulator-5554 \
  --app ../expo/android/app/build/outputs/apk/release/app-release.apk
```

Clear the Metro cache when changing the runtime (use `--reset-cache` with
`expo export:embed`). The Android CI demo build uses its own temporary directory
for Metro's transform cache. Set `EXPO_PUBLIC_UNIC_RUNTIME=demo` at bundle time
for the default `shell` suite and for `--suite account`. In English or Simplified
Chinese, the account flow
captures the collapsed and expanded Danger Zone, visits both confirmation
dialogs, cancels deletion, and checks that reopening the page collapses it.

Run one demo feature on an already booted emulator and capture PR evidence in
the same run:

```sh
node e2e/run.mjs --platform android --device emulator-5554 --app /path/to/demo.apk \
  --suite shell --flow search --record-video
```

The iOS runner defaults to `native` and requires the Swift product. Use
`gestures` for iPhone or `tablet` for iPad. Only the historical `shell`, `account`
and `transfer-demo` comparisons use an explicitly supplied archived demo binary.
The standalone upgrade flow installs the old app first to preserve user preferences.
Select `shell`, `search`, `selection` or `developer-transport` within the shell suite.
The default demo seed starts with custom routing off and all three channels selected.
Run `--suite shell --flow developer-transport --record-video` to check switch
positions as the route changes, including the longest three-channel summary.
The flow checks the unrelated switch immediately after a tap. It compares the
smoothness row bounds and pixels before and after switching from Cloud and LAN
to Cloud alone. It also verifies last-channel protection and restores the default
policy.

The account and iOS transfer demo suites each run one feature flow.
Omit `--record-video` to keep video only on failure for opted-in flows.
The assertions and screenshots run in either mode.
With recording enabled, each flow also writes `video.mp4` and records its relative
path and SHA-256 in the flow receipt. Use media from the affected platforms in the
[PR visual evidence workflow](../../../.agents/rules/pre-pr-ui-evidence.md).

Historical comparison requires an archived iOS demo binary for `--suite transfer-demo`. The flow retries
the seeded failed send, verifies a new operation, and cancels the two active
transfers. It also checks automatic sheet dismissal, the receiving placeholder,
the copy action and list progress. Run [Transfer UX](transfer-ux/README.md)
with a real peer to verify delivery and recovery after a failed send.

Leave the demo override unset for `live`, `v1` and `migration`.
Use `--suite native` to run all three suites with one installed build.
On iOS, the controller builds and installs the clipboard fixture. The fixture flow
starts it with `simctl` and checks the simulator pasteboard before returning to Unic.
Use [`--suite v1`](../../../e2e/mobile/README.md) for encrypted vault migration,
partial recovery and clean installation. Use `--suite migration` for SQLite.
Use `--suite live` with an Engine-enabled Release build to exercise fresh
Setup, history intake and search, the device page, and diagnostics settings.
This suite clears the test app data before Setup. The iOS controller reinstalls
the test shell when present, clears the clipboard, and prepares the XCTest runner before
the framework opens the shell. Android warms the snapshot helper with
`open --foreground` before recording. The first assertion uses the prepared
session on both platforms. The iOS diagnostics flow finds the named Unic share
cell and uses the share sheet's screen position to tap its icon. It verifies
that Send To displays the diagnostic ZIP. Use an ad hoc
signed build with App Group entitlements. The harness builds and
installs a separate clipboard fixture app on the selected simulator. The
fixture clears the clipboard before Setup and migration and writes distinct
synthetic values for the history flow. With Auto-push off, the flow requests paste access and selects
Allow under Paste from Other Apps in the disposable simulator's Settings. It
checks that granting access leaves history empty. It then checks that
Home offers a read action and adds the next value to history after a tap. With
Auto-push on, the flow checks that the final value appears in history when the
app returns to the foreground. The flow accepts iOS paste prompts when the
system presents them.
To verify denial and retry, use an isolated simulator with the app's Paste from
Other Apps setting set to Ask. Decline a foreground paste attempt with
Auto-push on and verify that Home offers the read action for the same value.
Tap the action and allow paste. Verify that the value appears in history once.

On Android, the runner uses SDK adb to launch the app and deliver the text through
a targeted share intent. The flow checks that the shared send sheet opens,
that the empty device state offers no send action, and that closing the sheet
leaves the imported content in history. The flow checks live history search on
both platforms and verifies the same empty device state when opening Send To
from the saved entry. The Android live suite also shares a synthetic PNG into
the Engine. It deletes the image through the history menu and the text through selection.
It checks that the image deletion preserves the text and that deleted records
stay absent after the app restarts.

Use `--suite migration` with an Engine-enabled build to exercise automatic
offline history migration from legacy mobile Expo SQLite (`uniclipboard.db`
schema v5 in WAL mode, plus attachments under `payloads/`, `clipboards/`, and
`cache/temp_files/`). The runner generates synthetic fixtures with
`e2e/fixtures/legacy-mobile/generate.py`, verifies source DB read-only
integrity (SHA-256 unchanged), exercises partial import → attachment repair →
idempotent completion → entering History, and confirms cold restart bypasses
Setup while retaining migrated records. On iOS it covers both App Group
(`Databases/uniclipboard.db` + extensionless `payloads/`) and zero-override
sandbox default discovery (`Documents/SQLite/uniclipboard.db`). On Android it
uses the verified app UID on a disposable Google APIs emulator to stage the
default private paths. Both Debug and Release exercise discovery without
intent overrides. The runner checks eight rows before repair and nine after.

### Android device sheet

在 `app/mobile` 下用已启动的专用 Pixel 7 模拟器和演示版 APK 运行。将 `ANDROID_SERIAL` 设为该模拟器的序列号，`DEMO_APK` 指向构建好的 APK，`BUILD_SOURCE` 指向构建时保存的 `node ../../e2e/mobile/source.mjs` 输出。启用 Android 过渡动画，保留完整竖屏录像。分析需要 FFmpeg。

```sh
output="$PWD/../../.artifacts/ui-evidence/android-device-sheet/$(date +%Y%m%d-%H%M%S)"
mkdir -p "$(dirname "$output")"
node e2e/run.mjs --suite shell --flow shell --platform android --device "$ANDROID_SERIAL" \
  --app "$DEMO_APK" --build-source "$BUILD_SOURCE" --record-video --output "$output"
node ../expo/scripts/designspec/run.mjs --device-sheet-video "$output/shell/video.mp4" --json > "$output/gate.json"
```

`shell` 连续打开同一台已配对设备五次，每次检查重命名框后返回设备列表。CI 保留 `shell/video.mp4` 和 `device-sheet.json`。本地可单独重复最后一条命令回放录像。
门禁逐帧跟踪居中的拖拽把手，以 600 像素高归一化。面板进入上半屏时背景应已变暗，入场至停稳期间把手不得向下回跳超过 2 个归一化像素或短暂消失。打开次数不符、录像缺失或解码失败也会阻断。常规 `npm run verify` 检查详情弹层的固定高度并运行判定器测试，Android 模拟器任务单独验收实际录像。

### Android pairing scanner

Run the Android `live` suite on a disposable emulator with the development
Release APK. The controller starts `android-pair-scan` with an empty camera
preview after live setup. Leave background sync off. The flow reads only
the Engine runtime through the development shell's bound service. It checks
for active networking before scanning, for two seconds during scanning and
after cancellation. Pressing Home during a second scan must suspend networking
within ten seconds. The flow does not require a camera or a paired peer.

### iOS pairing scanner

The iOS `live` suite opens the scanner from Devices, Add Device and code
entry. Each scan must keep the framing hint and Cancel button visible for
two seconds without input. Cancel must return to Devices. Closing Add Device
normally must leave the scanner closed.

For focused replay, install the native Release development build on a
disposable simulator and complete `live-setup`. Run from the repository root
with a fresh output directory.

```sh
SIMCTL_CHILD_UNIC_E2E_EMPTY_SCANNER=1 xcrun simctl launch --terminate-running-process \
  "$UDID" app.uniclipboard.UniClipboard.dev
node e2e/mobile/run-flow.mjs --platform ios --device "$UDID" \
  --flow app/mobile/e2e/flows/ios-pair-scan.mjs --record-video --output "$OUTPUT"
```

Only the development app on Simulator accepts the empty preview flag.
It uses the native scanner presentation, overlay and cancellation path
without camera access. On an authorized iPhone, repeat the three actions
facing a blank surface. Then scan a valid pairing QR code and verify that
the app still requires fingerprint approval.

## Execution and evidence

The suite harness verifies and installs the supplied artifact. It passes
`APP_ID=app.uniclipboard.UniClipboard.dev` on iOS and
`APP_ID=app.uniclipboard.android.dev` on Android in the child environment. It invokes
`node e2e/mobile/run-flow.mjs` from the repository by absolute path with
`--platform`, `--device`, `--flow` and `--output`. The flow runner controls
the installed app. Each invocation has a separate output directory.
CI gives the device driver a job-local `AGENT_DEVICE_STATE_DIR`. Use a separate
state directory when running suites locally alongside another worktree.
Keep fixture values in the child environment and use synthetic data only.

The suite writes `e2e/results/<run>/receipt.json` on success and failure.
It records artifact, npm and Bun lockfile hashes, flow hashes, the iOS fixture hash
when applicable, the device ID hash, the E2E version, and stage results and durations.
It also records the test source and the build source supplied with `--build-source`.
Each flow stage links to its directory with `receipt.json`, `junit.xml` and
screenshots. Inspect that directory for failures. The harness omits raw
driver output because it can include screen content.

The ten-PR batch, scheduled checks and manual checks run the mobile preflight,
Android demo shell and Engine-enabled native suites on iOS and Android.
Lightweight PR checks do not start a simulator or emulator. CI uploads receipts, sanitized
JSON and JUnit reports, selected PNGs, sanitized failure traces and validated failure videos from opted-in synthetic flows. See [failure diagnostics](../../../e2e/mobile/README.md#diagnose-a-failed-flow). Preserve the first
failure before repeating a run with the same artifact and test source.
Bundle checks alone leave native UI acceptance at `NOT RUN`.

The checked-in flows target a phone in the default grid layout. Also inspect
list and compact layouts, dark mode, all supported languages, tablet workspace
and iOS sheet transitions during native acceptance.

## Original-image clipboard intake

Install the isolated iOS shell and the [clipboard fixture](conflict/README.md)
on a dedicated simulator. Complete setup before running this command from
the repository root. Use a new output directory.

```sh
python3 -B app/mobile/e2e/issue2738-ios-original-image.py \
  --device "$ios_device" --output "$work/original-image"
```

The controller runs `flows/issue2738-ios-image.mjs` once per image format.
Each format has a separate output directory. The controller verifies the
fixture readback hash, then checks the MIME type, size and SHA-256 of the
new Engine history item. Keep `receipt.json` and first failure evidence private.

## Performance

For automated smoothness and frame-timing benchmarks (`dumpsys gfxinfo` / Flashlight on Android and `xcrun xctrace` Animation Hitches on iOS), see [perf/README.md](perf/README.md).

## Android background sync memory

Use the same physical device, isolated Release application, history, and
background clipboard mode for each comparison. Complete setup and enable
background sync and its foreground notification. Reboot the phone, unlock to
the system launcher, and leave the app unopened. Keep the display awake and
use the same network and power source throughout.

```sh
node e2e/android-background-memory.mjs --device SERIAL \
  --app-id app.uniclipboard.android.dev --out /tmp/unic-android-memory-1
```

Run from `app/mobile` for three independent reboots. Use a new output directory
each time. The runner verifies the `HEADLESS_RECOVERY` foreground service and
its native Engine startup log. It measures five samples, opens the app,
presses normal Home, and measures five more samples after a 60-second wait. It sums resident PSS across
the package processes by subtracting SwapPSS from each process's total PSS.
Each phase must have a median at or below 69 MiB. The foreground service
record, service PID, display state, power sources, and default network must
match throughout.

`--phase boot` captures only the unopened app. `--phase home` requires an
already-running foreground service and exercises the Home phase only. Use the
full run for startup and Home acceptance on an emulator or physical device.
The runner writes `receipt.json`, `samples.csv`, and raw PSS summaries in the
output directory. It uses the installed build and leaves installation, reboot,
application settings, and permissions to the operator.

### Selecting scenarios

Use `node app/mobile/e2e/run.mjs --list` from the repository root. The
`native` batch keeps live history, v1 and SQLite migration in order.
Partial import, repair and restart share one installation. They remain
steps of migration. Shell, search and selection are individually selectable.
The receipt records the requested and completed groups. A failed Android
history image cleanup fails the suite even if the Flow passed.

Use `--list` on the Conflict, Transfer UX and Android original-image
controllers to discover their case IDs without accessing a device.
Conflict E2E-02 has partial coverage. E2E-04 remains unavailable.

Use `--output NEW_DIR` to write the suite receipt and native artifacts
directly under a private attempt. Its parent must already exist. Both
successful and failed runs retain their evidence. Omit the flag for the
default timestamped directory.

## External access

Use a disposable, unpaired Google APIs emulator in headless mode without host
clipboard integration or an iOS Simulator with pasteboard sharing disabled.
Use a fresh development build. The suite clears only its isolated development
profile. Reserve loopback port 17420 and keep other HTTP servers off that port.
The Android driver forwards a temporary host port and removes it on exit.
The suite installs a random fixture credential in the disposable profile.
Never use a real token or a profile with existing data. Capture only the
settings page with the token hidden. Run twice with new output directories.

```sh
node e2e/run.mjs --suite external --platform "$PLATFORM" --device "$DEVICE" \
  --app "$APP" --output "$OUT"
```

The native case checks the default closed port, unauthenticated denial,
authenticated access, system write and part read, suspension, return to
foreground and disabled restart. A denied OS clipboard operation leaves
native system acceptance open. Do not change system permissions for this test.
Use the [binding case](../../../bindings/e2e/external-access/main.go) for
deterministic listener failure, stream revocation and interrupted upload checks.
