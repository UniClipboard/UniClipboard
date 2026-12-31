# Mobile clipboard conflict acceptance

Use a booted disposable simulator or emulator with no Unic shell
installation. This runner uses synthetic content, performs real pairing with
the local daemon, and declines mobile telemetry. It leaves the installed shell
and fixture in the disposable device so a first failure can be inspected.

Prepare isolated Release builds for iOS (`app.uniclipboard.UniClipboard.dev`)
and Android (`app.uniclipboard.android.dev`). Follow the [mobile E2E build instructions](../README.md).
Keep the iOS Share Extension and App Group entitlements in the signed bundle.
Build the desktop-side binaries and fixture from the same source snapshot.
Install `ffmpeg` on the simulator host to include a short MP4 in the iOS
mixed share. Without the encoder the receipt marks the movie as `NOT_RUN`.

```sh
work=$(mktemp -d /private/tmp/unic-conflict.XXXXXX)
mkdir "$work/bin"
go build -trimpath -o "$work/bin/" ./app/service/cmd/unic \
  ./app/service/cmd/unicd ./cmd/unic-relay ./e2e/mobile-to-desktop/derp \
  ./e2e/mobile-sync-conflict/relayprobe

bash app/mobile/e2e/fixtures/android-clipboard/build.sh "$work/android-fixture"

ios_fixture="$work/ClipboardFixture.app"
mkdir "$ios_fixture"
cp app/mobile/e2e/fixtures/ios-clipboard/Info.plist "$ios_fixture/Info.plist"
xcrun --sdk iphonesimulator swiftc -parse-as-library \
  -target "$(uname -m)-apple-ios17.0-simulator" \
  -sdk "$(xcrun --sdk iphonesimulator --show-sdk-path)" \
  app/mobile/e2e/fixtures/ios-clipboard/ClipboardFixture.swift \
  -o "$ios_fixture/ClipboardFixture"
codesign --force --sign - "$ios_fixture"
```

Run the suite once per device. Omit `--case` to run E2E-01 through E2E-03.
Select one case to repeat a specific scenario on a fresh device. Preserve the
first output directory and specify a new directory for each subsequent run.

```sh
python3 -B app/mobile/e2e/conflict/run.py --platform ios --device "$ios_device" \
  --app "$ios_app" --fixture "$ios_fixture" --bin-dir "$work/bin" \
  --derp-bin "$work/bin/derp" --output "$work/ios-run"
python3 -B app/mobile/e2e/conflict/run.py --platform android --device "$android_device" \
  --app "$android_apk" --fixture "$work/android-fixture/ClipboardFixture.apk" \
  --bin-dir "$work/bin" --derp-bin "$work/bin/derp" --output "$work/android-run"
```

Each case keeps its main UI sequence in one mobile test. The controller uses
empty signal files in a private temporary directory to coordinate native
launch, system screenshots and the Relay probe. Closing the CLI can terminate
the foreground app. On iOS the controller starts the source in share mode
before attaching the runner. Starting the fixture without arguments clears
the simulator clipboard. The controller compares the clipboard before and
after launching the source and again after the share. The extension records
the change count before enabling Send and refreshes it at exit. The old copy
must stay manual-only when Unic opens. A later copy with a new change count
is eligible for capture in E2E-03.
The Android clipboard fixture runs separately before and after the main test.

- E2E-01 requires a `relay_stored` sender receipt. The test checks the shared
  text and absence of a paste prompt, waits for the controller to observe a
  new Relay acknowledgement since launch, then checks the sheet again before
  dismissing it. On iOS, check that the source app returns before explicitly
  opening Unic. Verify the received item, the absence of the discarded draft
  and the unchanged clipboard.
- E2E-02 on iOS checks that Send is disabled before the first Unic
  launch. It then pairs two isolated desktops with full fingerprint checks.
  The controller stops Unic before it opens the source fixture. Choose Unic
  in the system share sheet, select, deselect and reselect the first desktop,
  then tap Send. The runner checks both histories before Send, requires the
  remote receipt and checks the exact text only on the selected desktop.
  Process checks at each checkpoint require the source app to be running and
  the containing app to be absent. Done must return to the source app.
  Review the saved history item in Unic without a second send picker.
  For a fresh draft, tap Unic once. Verify that the app opens without a
  confirmation or a send picker. Relaunch and check that the draft is absent
  from history. Neither desktop should receive the draft. Finally, share PNG, JPEG,
  TIFF, WebP, GIF, HEIC, HEIF, HTML, a web link, a ZIP and an optional MP4
  together. Export the exact new history entries and compare their SHA-256
  digests. Require the original image and HTML representations with their
  MIME types. Require plain text for the link. Check the archive and movie
  names against their original bytes. Require `application/octet-stream`
  for these file URLs and verify the unselected desktop.
  With the receipt still visible, send a new ZIP from the selected desktop
  to its paired iOS device. Require the mobile receipt while the containing
  app stays stopped. The transient receive list can be empty after automatic
  clipboard application.
  Use `--case E2E-02` to exercise direct transfer without setting up Relay.
  This run also stops the second desktop and selects both recipients for a
  new text item. Require one remote receipt and one retry action. Reconnect
  the second desktop with the same identity. Verify that the second desktop
  receives nothing until Retry. After Retry, require both receipts, the
  original first history ID and one matching item on the second desktop.
  The full run keeps the private Relay enabled. On Android the existing tile
  sends immediately. After dismissal, both platforms verify the original
  mobile clipboard and the explicit share at the top of desktop history
  after resuming the app.
- E2E-03 requires a `relay_stored` receipt and a new Relay acknowledgement
  after ordinary launch. It checks both history items, their display order
  and the unchanged mobile clipboard.

For E2E-01 and E2E-03 the mobile test opens the remote history item and
matches the source Desktop and the complete synthetic text. The iOS transfer
sheet only lists active and failed transfers. The Relay probe counts all
successful mailbox acknowledgements, so the count alone cannot identify the
delivered item.

The runner leaves the host's system clipboard untouched.
E2E-02 records that clipboard checkpoint as `NOT_RUN` and E2E-04 is outside
this runner. Use the separate cross-route process test to verify E2E-04 with a
directory clipboard fixture.

On macOS, you can also check a private named AppKit pasteboard for E2E-02.
Use the test build of the receiver and pass the probe to the runner. The
runner creates a unique pasteboard name and releases it after the test.

```sh
go build -trimpath -tags unic_e2e -o "$work/bin/unicd" ./app/service/cmd/unicd
xcrun swiftc app/mobile/e2e/conflict/desktop-clipboard.swift -o "$work/desktop-clipboard"
python3 -B app/mobile/e2e/conflict/run.py --platform ios --device "$ios_device" \
  --app "$ios_app" --fixture "$ios_fixture" --bin-dir "$work/bin" \
  --derp-bin "$work/bin/derp" --desktop-clipboard "$work/desktop-clipboard" \
  --case E2E-01 --case E2E-02 --output "$work/ios-relay-and-share"
```

`receipt.json` records tested artifact hashes, source state at test time,
selected device, Relay evidence and per-case outcomes. The output also contains
system screenshots, per-step mobile E2E artifacts and fixture logs. Keep this
directory private. The controller passes flow inputs through the child
environment. The pairing test and controller compare the full fingerprint
in memory. The E2E-03 test resolves the two history cards or rows by ID in a
single native snapshot. The remote item must be above the local item or to
its left on the same row. The test never writes the snapshot to disk.
