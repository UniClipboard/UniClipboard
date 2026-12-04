# Mobile clipboard conflict acceptance

Use a booted disposable simulator or emulator with no UniClipboard shell
installation. This runner uses synthetic text, performs real pairing with
the local daemon, and declines mobile telemetry. It leaves the installed shell
and fixture in the disposable device so a first failure can be inspected.

Prepare Release builds of the isolated `app.uniclipboard.shell` variant for
both simulators. Follow the [mobile E2E build instructions](../README.md).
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

E2E-01 requires a `relay_stored` sender receipt and a Relay acknowledgement
with the share sheet open. It checks the mobile system clipboard and local
history after dismissal. E2E-02 checks the explicit text in Desktop history
after the old mobile copy remains in the system clipboard and the app resumes.
E2E-03 checks both local and remote history plus the system clipboard after an
ordinary launch. The runner leaves the host's system clipboard untouched.
E2E-02 records that clipboard checkpoint as `NOT_RUN` and E2E-04 is outside
this runner. Use the separate cross-route process test to verify E2E-04 with a
directory clipboard fixture.

`receipt.json` records tested artifact hashes, source state at test time,
selected device, Relay evidence and per-case outcomes. The output also contains
system screenshots, Maestro logs and fixture logs. Keep the directory private
because pairing traces can contain temporary credentials.
