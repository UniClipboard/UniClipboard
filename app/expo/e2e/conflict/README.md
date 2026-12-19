# Mobile clipboard conflict acceptance

Use a booted disposable simulator or emulator with no Unic shell
installation. This runner uses synthetic text, performs real pairing with
the local daemon, and declines mobile telemetry. It leaves the installed shell
and fixture in the disposable device so a first failure can be inspected.

Prepare isolated Release builds for iOS (`app.uniclipboard.UniClipboard.dev`)
and Android (`app.uniclipboard.shell`). Follow the [mobile E2E build instructions](../README.md).
Keep the iOS Share Extension and App Group entitlements in the signed bundle.
Build the desktop-side binaries and fixture from the same source snapshot.

```sh
work=$(mktemp -d /private/tmp/unic-conflict.XXXXXX)
mkdir "$work/bin"
go build -trimpath -o "$work/bin/" ./app/service/cmd/unic \
  ./app/service/cmd/unicd ./cmd/unic-relay ./e2e/mobile-to-desktop/derp \
  ./e2e/mobile-sync-conflict/relayprobe

bash app/expo/e2e/fixtures/android-clipboard/build.sh "$work/android-fixture"

ios_fixture="$work/ClipboardFixture.app"
mkdir "$ios_fixture"
cp app/expo/e2e/fixtures/ios-clipboard/Info.plist "$ios_fixture/Info.plist"
xcrun --sdk iphonesimulator swiftc -parse-as-library \
  -target "$(uname -m)-apple-ios17.0-simulator" \
  -sdk "$(xcrun --sdk iphonesimulator --show-sdk-path)" \
  app/expo/e2e/fixtures/ios-clipboard/ClipboardFixture.swift \
  -o "$ios_fixture/ClipboardFixture"
codesign --force --sign - "$ios_fixture"
```

Run the suite once per device. Omit `--case` to run E2E-01 through E2E-03.
Select one case to repeat a specific scenario on a fresh device. Preserve the
first output directory and specify a new directory for each subsequent run.

```sh
python3 -B app/expo/e2e/conflict/run.py --platform ios --device "$ios_device" \
  --app "$ios_app" --fixture "$ios_fixture" --bin-dir "$work/bin" \
  --derp-bin "$work/bin/derp" --output "$work/ios-run"
python3 -B app/expo/e2e/conflict/run.py --platform android --device "$android_device" \
  --app "$android_apk" --fixture "$work/android-fixture/ClipboardFixture.apk" \
  --bin-dir "$work/bin" --derp-bin "$work/bin/derp" --output "$work/android-run"
```

Each case keeps its main UI sequence in one mobile test. The controller uses
empty signal files in a private temporary directory to coordinate native
launch, system screenshots and the Relay probe. Closing the CLI can terminate
the foreground app. The Android clipboard fixture runs separately before and
after the main test.

- E2E-01 requires a `relay_stored` sender receipt. The test checks the shared
  text and absence of a paste prompt, waits for the controller to observe a
  new Relay acknowledgement since launch, then checks the sheet again before
  dismissing it. It verifies the received item and the unchanged clipboard.
- E2E-02 taps the paired Desktop tile once and waits for its sent state. After
  dismissal, the controller checks that the old mobile copy remains on the
  mobile clipboard and the explicit share stays first in Desktop history
  after the app resumes.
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

`receipt.json` records tested artifact hashes, source state at test time,
selected device, Relay evidence and per-case outcomes. The output also contains
system screenshots, per-step mobile E2E artifacts and fixture logs. Keep this
directory private. The controller passes flow inputs through the child
environment. The pairing test and controller compare the full fingerprint
in memory. The E2E-03 test resolves the two history cards or rows by ID in a
single native snapshot. The remote item must be above the local item or to
its left on the same row. The test never writes the snapshot to disk.
