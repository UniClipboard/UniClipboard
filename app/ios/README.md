# Unic for iOS

[Unic.xcodeproj](Unic.xcodeproj) builds the SwiftUI application, Keyboard,
Share and Live Activity. The project links the in-process Go Engine through
the [Swift host](Host/EngineHost.swift) and [mobile binding](../../bindings/mobile).
It needs the repository's Swift sources and generated UnicCore framework.
It does not require JavaScript, Metro, Expo prebuild or CocoaPods.

## Development builds

Run from the repository root on macOS. Use Xcode, the Go toolchain specified
by `bindings/go.mod`, Python 3.11 or newer and an installed iOS Simulator
runtime. Select an isolated, booted simulator from `xcrun simctl list devices`.
Set `UDID` to its UUID. The archived development app and the Swift development build share the same identity.
An in-place install retains the previous profile.

```sh
UNIC_MOBILE_RELEASE_PLATFORM=ios UNIC_MOBILE_VARIANT=test ./bindings/scripts/build-mobile.sh
export DERIVED="$(mktemp -d /private/tmp/unic-ios.XXXXXXXX)"
xcodebuild -project app/ios/Unic.xcodeproj -scheme Unic -configuration Release \
  -destination "platform=iOS Simulator,id=$UDID" -derivedDataPath "$DERIVED" \
  SDK_STAT_CACHE_DIR="$DERIVED/stat" COMPILATION_CACHE_CAS_PATH="$DERIVED/cas" \
  ONLY_ACTIVE_ARCH=YES CODE_SIGN_IDENTITY=- build
export APP="$DERIVED/Build/Products/Release-iphonesimulator/Unic.app"
xcrun simctl install "$UDID" "$APP"
xcrun simctl launch "$UDID" app.uniclipboard.UniClipboard.dev
```

After building the framework you can also open the project in Xcode.
Rebuild the binding when Go sources or binding inputs change. The app and
extensions use one app-embedded dynamic framework. Keyboard and Share lease
the same App Group profile when available. The application owns [extensions](Extensions), [intents](Intents) and
the native [clipboard host](Host/IOSClipboard.swift). Use `make run-ios` to
build and run the development app from the repository root.

## Presentation

Use the native app for all development and release builds.
At 600 points the workspace shows the filter rail and adaptive grid.
A selected record opens in a sheet until the grid and detail fit side by side.
Rotation keeps the selected record. On iPad at 600 points and wider, the
root header centers the three text tabs. The clipboard title names the current
filter. Add stays at the lower left. Search and selection own their own header.
Narrow windows and iPhone keep the bottom icon bar.
The native app compiles the shared mobile JSON namespaces into localized
string tables with [translations.py](Config/translations.py). The app uses
the same UIKit search and More controls, the original brand vector and
the [Lucide icon license](Unic/Lucide-LICENSE.txt). The icon paths come from
the pinned mobile dependency. The app and Share target use the same pixel
avatar renderer. Keep global quick actions outside the page header.

Compare the same live profile or the same synthetic input on an isolated
simulator. Record the runtime, locale, model, build, theme and worktree
digest. Compare settled states and inspect the recording for sheet, search,
keyboard and long-press transitions. A screenshot alone cannot certify
gesture behavior.

The development icon shows a calico pixel cat on mint green. Check the
following before a physical development installation.

1. Verify the app ID is `app.uniclipboard.UniClipboard.dev`. The three
   extensions append `.Share`, `.Keyboard` and `.LiveActivity`.
2. Verify both the signature and profile of the app and keyboard contain
   `com.apple.developer.networking.multicast`. The app, Share and Keyboard
   must all have `group.app.uniclipboard.UniClipboard.dev`. Keep these
   entitlements if the signing team cannot provision them. Stop installation.
3. Verify the signed bundle and Mach-O minimum OS for each target. The
   app, Keyboard and Share require 16.4. Live Activity requires 17.0.

## Simulator acceptance

Use a new disposable simulator with synthetic data. The first history run needs a clean installation. The live and external suites
reset the development installation. The external suite needs a free loopback port 17420. Use a checkout and temporary output on
a volume accessible to Simulator recording services. Install the [mobile
runner](../../e2e/mobile/README.md) prerequisites first. Set `EXPO_APP` to a
previously archived development Release build of the Expo iOS client only for the upgrade check.
Record the build source before compiling. Use the same unchanged checkout for the suites.
The gestures and tablet suites record their own videos.

```sh
(cd e2e/mobile && bun install --frozen-lockfile)
node e2e/mobile/check.mjs
evidence="$PWD/.artifacts/ios-native/$(date +%Y%m%d-%H%M%S)"
mkdir -p "$evidence"
run_native_flow() {
  node e2e/mobile/run-flow.mjs --platform ios --device "$UDID" \
    --flow "app/mobile/e2e/flows/ios-native-$1.mjs" --output "$evidence/$2"
}
node e2e/mobile/source.mjs > "$evidence/source.json"
for suite in native gestures external; do
  node app/mobile/e2e/run.mjs --platform ios --device "$UDID" --app "$APP" \
    --suite "$suite" --build-source "$evidence/source.json" --output "$evidence/$suite"
done
# Use a portrait iPad or iPad mini simulator. This suite rotates it.
node app/mobile/e2e/run.mjs --platform ios --device "$PAD" --app "$APP" \
  --suite tablet --build-source "$evidence/source.json" --output "$evidence/tablet"

# Reset only the disposable installation between scenarios.
xcrun simctl uninstall "$UDID" app.uniclipboard.UniClipboard.dev
xcrun simctl install "$UDID" "$EXPO_APP"
UNIC_UPGRADE_PHASE=expo run_native_flow upgrade expo
# Keep the same installation and profile for this step.
xcrun simctl install "$UDID" "$APP"
UNIC_UPGRADE_PHASE=swift run_native_flow upgrade swift
```

Check each receipt and screenshot. The history flow visits onboarding,
pairing input and preferences, saves synthetic clipboard text through the
global add menu, resumes the app, restarts, checks an empty query result
and opens the matching detail. It checks Send To, close, search dismissal,
long press and selection. Run on the same simulator with English or
Simplified Chinese and compare the screenshots and videos.
The upgrade flow uses the previous app to disable detection and enable
automatic application. It checks both switches and completed setup after
replacement. The live suite owns paste permission, scanner cancellation,
diagnostic sharing and native history intake. The external suite checks authenticated clipboard access, suspension,
stream closure and restart. The Go Engine retains the authority to validate device fingerprints, revisions and explicit approval.

### Image file copy

Use a fresh signed development installation on a disposable iPhone simulator
with clipboard sharing disabled. Start in grid mode with an empty profile.
Supply a small synthetic JPEG. The flow stages the file with a generic MIME,
opens detail, checks the success label after native PNG read-back and resumes the app.
A second card fails acceptance. Check the binding receipt separately for
the original bytes and absence of a send operation.

```sh
IOS_HISTORY_JPEG=/absolute/path/to/fixture.jpg node e2e/mobile/run-flow.mjs \
  --platform ios --device "$UDID" --flow app/mobile/e2e/flows/ios-file-copy.mjs \
  --output "$evidence/file-copy"
go -C bindings run ./e2e/image-capture
```

### History response workload

Use the same isolated iPhone after the gestures suite. Set
`IOS_HISTORY_PNG` to the absolute path of a synthetic landscape PNG
(2400 × 1600, under 32 MiB). Use the same image, build configuration,
simulator and motion settings on both revisions. Start with a new output
directory. The [flow](../mobile/e2e/flows/ios-history-render.mjs) stages
the file through Share and uses the native driver.

```sh
export IOS_HISTORY_PNG
export IOS_RESPONSE_LOG="$evidence/response.jsonl"
shasum -a 256 "$IOS_HISTORY_PNG" > "$evidence/response-input.sha256"
node e2e/mobile/run-flow.mjs --platform ios --device "$UDID" \
  --flow app/mobile/e2e/flows/ios-history-render.mjs --record-video \
  --output "$evidence/response"
```

For each of eight opens, subtract `tap` from `detail` in the same row.
These are simulator uptime milliseconds through SwiftUI appearance.
Report the median and range alongside the raw events. The final row must
contain `double`, one `copy` and one `copied` without `open`, `detail` or `detailImage`.
Review the recording for press feedback and input after dismissal. Compare
both zoom screenshots for the same content at different scales. A missing
sample, failed flow or unavailable image invalidates the run.

### iPhone pixel gate

Use the [development build prerequisites](#development-builds) and a clean,
booted portrait iPhone simulator. Use default text size, system colors and full
motion. The gate resets the development installation and imports synthetic
text and an image. Keep the checkout and temporary directory on a volume writable by the
Simulator recording service. Never use a personal or paired profile.

```sh
(cd e2e/mobile && bun install --frozen-lockfile)
python3 -m pip install Pillow==12.1.1
evidence="$PWD/.artifacts/ios-pixels/$(date +%Y%m%d-%H%M%S)"
mkdir -p "$evidence"
node e2e/mobile/source.mjs > "$evidence/source.json"
UNIC_MOBILE_RELEASE_PLATFORM=ios UNIC_MOBILE_VARIANT=test ./bindings/scripts/build-mobile.sh
xcodebuild -project app/ios/Unic.xcodeproj -scheme Unic -configuration Release \
  -destination "platform=iOS Simulator,id=$UDID" -derivedDataPath "$evidence/build" \
  SWIFT_ACTIVE_COMPILATION_CONDITIONS=UNIC_UI_GATE ONLY_ACTIVE_ARCH=YES CODE_SIGN_IDENTITY=- build
APP="$evidence/build/Build/Products/Release-iphonesimulator/Unic.app"
node app/mobile/e2e/run.mjs --suite pixels --platform ios --device "$UDID" \
  --app "$APP" --build-source "$evidence/source.json" --output "$evidence/run"
python3 e2e/mobile/ios_pixels.py "$evidence/run"
```

#### How the gate works

The [laws](../../e2e/mobile/ios_gate/laws.py) compare observations independently
of screen names. The [scenarios](../../e2e/mobile/ios_gate/scenarios.py) bind
controls, events and allowed changes. The [sample bank](../../e2e/mobile/ios_gate/counterexamples.tsv)
describes failures. Each mutation must fail its own law on captured input.

| Invariant | Observable evidence |
| --- | --- |
| Visual continuity | Mounted regions remain present, including the decoded image. A blank page fails. |
| State authenticity | Compare the first and subsequent switch values with confirmed preferences and Engine data. Check the visible tint after a change. |
| Refresh isolation | Read the live Engine ten times per route. Compare availability and native snapshots before, during and after the sequence. |
| Update locality | During a local edit only the input and its explicit dependents may repaint. Restoring the value must restore the page. |
| Interaction idempotency | Reselect each tab through the UI. Repeat selection five times in process and check for redundant state reads. |
| Motion continuity | Measure the selection capsule's presentation layer across each ordered root pair and reverse an in-flight selection. Require intermediate positions and arrival. |
| Geometry stability | Require stable pixel bounds, reachable tab targets of at least 44 pt and aligned controls across appearances. |
| Visual identity continuity | Keep the mounted marker token and watch transfer observer starts and thumbnail task starts across equivalent reads. |

The [external flow](../mobile/e2e/flows/ios-pixels.mjs) captures native 2x or
3x screenshots two seconds after input. Screen comparisons omit the top 64 pt
for system status. The [in-process scenes](Tests/PixelScenes.swift) use a
separate launch after seeding. They record app-window snapshots, semantic
regions and motion samples. Only simulator builds with `UNIC_UI_GATE` contain
these probes. The runner restores the original appearance.

Apply update locality to every interaction on every page, including extensions.
Identify the input and the smallest set of dependent outputs. Check unrelated
content, availability and geometry before input, while work is pending, and
after completion. For reversible edits, check the reverse operation too.
Treat navigation, whole-form submission and identity changes as transitions.
Do not count a source scan as a replay.

The [source audit](../../e2e/mobile/ios_gate/interactions.swift) inventories
SwiftUI controls, gestures and UIKit action registrations in `interactions.json`. Review any new shared lock and
its reason in [coverage.py](../../e2e/mobile/ios_gate/coverage.py). The native
runner drives real switch bindings in External Access, Keyboard, Sync,
History and Developer Options. It reads each value back and holds the write
for a pending frame in each direction. Keyboard and External Access also
receive two edits in one main actor turn. Verify both persisted values,
restore them in reverse order and compare the entire window. The
External Access master switch may also update the measured service status
after the write. Separate fixtures compare quota refresh and report status
before, during and after a simulated request. They verify rendering only.
Keep the simulator on loopback. Do not grant consent,
approve devices or upload reports to obtain evidence. Record missing runtime
coverage separately.

The runner records every delivered display-link callback during entry and
exit, including the first appearance of the three tabs. Each strip contains
96 × 208 samples in rows of eight. Match the tiles in order to the timestamps
and presentation-layer rectangles in `observations.json`. Look for a blank
sample, a disappearing destination or a jump. UIKit moves a snapshot during
a matched zoom, so use intermediate images for that transition. For sheets,
use presentation rectangles for motion. A window snapshot alone can show
the final layout before the compositor finishes moving the sheet.

The diagnostics scene holds the first Engine result while capturing two
full-size images. Only the loading row may change on confirmation. A guessed
start or stop action fails even when disabled. The external driver taps a
text card, opens word selection and returns through both back buttons twice.
Keep the [input receipts](../mobile/e2e/flows/ios-detail-return.mjs) and
screenshots with the native samples. Display-link sampling can miss frames
under load and does not measure application FPS.

The tolerance is one 8-bit level per channel for compositing. Within marked
dark glass controls, samples with all channels below 96 in both frames can vary
by three levels. One pixel beyond the applicable limit fails. The in-process
scenes use one reference date for relative ages so a minute boundary cannot
change the detail label during a refresh. The card's measured clock rectangle
is exempt and its trailing edge must remain fixed. The first full-size draw
can change glass rounding without an Engine read. Keep `Clipboard-initial.png`
with the launch trace and take the refresh baseline 80 ms later.

#### Extend coverage

A new settings destination inherits the refresh scenario through
`Destination.allCases`. Keep the destination marker mounted. A new root must
participate in the external flow, declared roles and full motion circuit.
Place a `PixelAnchor` on a shared component inside the simulator compilation
guard. Use a stable fixture key unique in the mounted scene. Every marked
region inherits presence, identity, availability and geometry checks. For
stateful controls supply a confirmed value and declare any dependent repaint
region. Give overlays and custom interactions an explicit stimulus.
The [preflight](../../e2e/mobile/ios_gate/coverage.py) detects changes to the
existing SwiftUI sheet, popover, full-screen cover and navigation destination
bindings. Register the expected parent and each destination in the same file.
Add a destination marker and exercise the actual binding in
[PixelScenes](Tests/PixelScenes.swift). The verifier requires 22 visits for
21 direct presentations in each appearance. Text and image details share
one binding. Each visit must start on its parent, mount the destination,
survive ten reads, dismiss and restore the parent. Retain the exit image
with the four refresh images. The first read pauses after the Engine
returns and before the app applies its result. Check that in-flight image
and the mounted regions against the baseline and the applied result. Custom overlays and dynamically assembled
navigation require separate coverage.

The driver sets SwiftUI bindings directly. It uses synthetic review and
account identities, a local nearby snapshot and an in-memory return to the
welcome stage. It never approves a peer, deletes an account or submits a
report. A 640-point workspace selects the narrow tablet detail branch in
the phone window. Verify actual iPad geometry with the tablet suite.

When a defect escapes, identify the violated law, missing observation and
smallest reusable correction. Add an accepted control and a rejected mutation.
Only introduce a law for a distinct failure mechanism.

Keep `receipt.json`, `pixels.json`, `interactions.json`, `ios-pixels-*`, `scenes-*` and any
difference masks together. The last command checks the saved evidence again.
Sampling cannot exclude every one-frame defect. Probe identity describes
mounted subtrees and the counted work only. A pass does not cover all
trigger gestures, every business value, real devices, iPad layouts or Reduce Motion.

## Acceptance boundaries

Simulator flows exercise the live Engine. Use an archived development build
for the upgrade comparison. A simulator pass cannot establish physical
clipboard prompts, signed extension behavior, account deletion, cross-device
delivery, visual equality or App Store readiness. Retain first failures and
record untested cases separately.

## Production builds

The [candidate workflow](../../.github/workflows/release-ios.yml) builds
`Unic.xcodeproj` directly. A plain Release configuration remains a development
build. The signed archive uses the release-only override produced below.

```sh
python3 -B tools/release/mobile.py config | python3 -B app/ios/Config/distribution.py > "$DERIVED/Distribution.xcconfig"
```

Distribution requires four provisioning profiles and
the production identifiers from `release/products.toml`. Keep the Keychain
group and both production App Groups. The shared profile lives under
`group.<bundleID>.incoming-share` in `Library/Application Support/unic-v2`.
The second group supports legacy discovery. The Share Extension can send
directly to selected trusted devices. Its open-app action releases the
profile before requesting activation and leaves the draft unpublished.
