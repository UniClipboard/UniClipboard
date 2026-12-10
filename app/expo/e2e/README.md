# Native mobile E2E

These Maestro flows run the actual shell app. They cover navigation and detail
return, unavailable device actions, local settings, search/empty states, selection
and demo deletion. They produce screenshots and JUnit reports.

Use a disposable, already booted iOS Simulator or Android emulator. The runner
requires an explicit device ID and a real Release Simulator `.app` or `.apk`.
It verifies the isolated application ID and installs that exact artifact before
running flows. It never starts or deletes a device. Flows reset only the shell's
application data. Do not use a device with shell data you want to preserve.

Use Maestro 2.10.0, Xcode for iOS, and Android SDK tools plus `apkanalyzer` for
Android. `MAESTRO_BIN` and `APKANALYZER_BIN` may select installed tools.

Prepare a Release build with the project's normal Expo toolchain. For example,
from `app/expo`:

```sh
npm run prebuild
npx pod-install
xcodebuild -workspace ios/UniClipboardUIShell.xcworkspace \
  -scheme UniClipboardUIShell -configuration Release \
  -destination 'generic/platform=iOS Simulator' \
  -derivedDataPath /tmp/unic-expo-shell CODE_SIGN_IDENTITY=-
```

For Android, from `app/expo`:

```sh
(cd android && ./gradlew assembleRelease -PreactNativeArchitectures=arm64-v8a)
```

Select an already booted phone simulator/emulator, then run:

```sh
node e2e/run.mjs --platform ios --device <simulator-uuid> \
  --app /tmp/unic-expo-shell/Build/Products/Release-iphonesimulator/UniClipboardUIShell.app
node e2e/run.mjs --platform android --device emulator-5554 \
  --app android/app/build/outputs/apk/release/app-release.apk
```

Use `--suite account` with a Release shell build bundled with
`EXPO_PUBLIC_UNIC_RUNTIME=demo`. In English or Simplified Chinese, the flow
captures the collapsed and expanded Danger Zone, visits both confirmation
dialogs, cancels deletion, and checks that reopening the page collapses it.

Use `--suite live` with an Engine-enabled Release build to exercise fresh
Setup, history intake and search, the device page, and diagnostics settings.
This suite clears the test app data before Setup. The iOS diagnostics flow
selects Unic in the system share sheet and verifies that Send To displays the
diagnostic ZIP. Use an ad hoc signed build with App Group entitlements and a
fresh iPhone 17 Pro simulator on iOS 26.3, where the Unic tile is in the second
slot. On iOS, the runner builds
and installs a separate clipboard fixture app on the selected simulator. The
fixture clears the clipboard before Setup and migration and writes distinct
synthetic values for the history flow. Maestro opens the same fixture process
and taps an action for each write. This avoids an XCTest termination wait when
switching between the shell and the fixture. With Auto-push off, Maestro checks
that requesting paste permission leaves history empty. It then checks that
Home offers a read action and adds the next value to history after a tap. With
Auto-push on, Maestro checks that the final value appears in history when the
app returns to the foreground. The flow accepts iOS paste prompts when the
system presents them.
To verify denial and retry, use an isolated simulator with the app's Paste from
Other Apps setting set to Ask. Decline a foreground paste attempt with
Auto-push on and verify that Home offers the read action for the same value.
Tap the action and allow paste. Verify that the value appears in history once.

On Android, the runner uses SDK adb to launch the app and deliver the text through
a targeted share intent. Maestro checks that the shared send sheet opens,
that the empty device state offers no send action, and that closing the sheet
leaves the imported content in history. Maestro checks live history search on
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
uses `run-as` for debuggable builds and app external storage plus intent
overrides for non-debuggable Release APKs.

The runner writes `e2e/results/<run>/receipt.json` on success and failure. It
records artifact/lockfile/flow hashes, the iOS fixture hash when applicable,
the device ID, the tool version, and every stage's status. The same directory contains Maestro logs, screenshots and JUnit reports.
Repeat a run using the same artifact and flow revision. A bundle acceptance report
must always show native UI as `NOT RUN`; the native receipt is the separate proof.

The checked-in flows target a phone in the default grid layout. Also inspect
list/compact layouts, dark mode, all four languages, tablet workspace and iOS
sheet transitions during native acceptance. These additional cases are not yet
automated. No native flow was executed as part of the initial migration.

CLI options and artifact behavior follow the
[Maestro CLI reference](https://docs.maestro.dev/maestro-cli/maestro-cli-commands-and-options)
and [artifact reference](https://docs.maestro.dev/maestro-flows/workspace-management/test-reports-and-artifacts).

For automated smoothness and frame-timing benchmarks (`dumpsys gfxinfo` / Flashlight on Android and `xcrun xctrace` Animation Hitches on iOS), see [perf/README.md](perf/README.md).

## Android background sync memory

Use the same physical device, isolated Release application, history, and
background clipboard mode for each comparison. Complete setup and enable
background sync and its foreground notification. Reboot the phone, unlock to
the system launcher, and leave the app unopened. Keep the display awake and
use the same network and power source throughout.

```sh
node e2e/android-background-memory.mjs --device SERIAL \
  --app-id app.uniclipboard.shell --out /tmp/unic-android-memory-1
```

Run from `app/expo` for three independent reboots. Use a new output directory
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
