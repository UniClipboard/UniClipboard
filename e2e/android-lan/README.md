# Physical Android to Mac LAN acceptance

This interactive harness checks three 500 MiB Android-to-Mac file transfers: a baseline transfer, a return from Android Sharesheet, and an access point roam while the share UI is open. A person pairs the devices, selects the file and recipient, changes access points, and exports diagnostics. The harness checks the device, installs only the isolated test package, creates a fresh Mac profile, hashes the Android source and Mac received bytes, and summarizes the sender's transfer record.

## Before the run

1. Build the signed **test** APK from this checkout. Its Android package must be `app.uniclipboard.shell`. Do not use an APK with package `app.uniclipboard.android`. The harness checks the package and signature before it calls `adb install -r`.
2. Build `unic` and `unicd` from the same checkout into one directory. For example:

   ```sh
   mkdir -p .build/android-lan/bin
   go build -o .build/android-lan/bin/unic ./app/service/cmd/unic
   go build -o .build/android-lan/bin/unicd ./app/service/cmd/unicd
   ```

3. Have Python 3.10+, `adb`, Android SDK `aapt` and `apksigner` available. Leave at least 1.5 GiB free on both the phone and Mac for three synthetic source files. The Mac also needs room for received history and the test profile.
4. Connect one authorized physical Android device. The default serial is `7bac761b` and default expected model is `23127PN0CC`. Change **both** options when testing another device. The harness checks the serial, online state, model, ABI, API level, and clock at runtime.
5. Turn **Background Sync** off in the test app. Keep it off for every round. This matches the reported scenario: the Engine may suspend while the app is outside the foreground and must recover when the app returns.
6. Use a new output directory. The harness creates a separate Mac profile in `/private/tmp`, sets both `UNIC_HOME` and `UNIC_SOCK` for every Mac command, and checks the daemon's reported directory. It never runs `pm clear`, uninstalls an app, or addresses the production Android package. It preserves test app data when installing a newer test APK.

## Run

```sh
python3 e2e/android-lan/run.py \
  --serial 7bac761b \
  --expected-model 23127PN0CC \
  --apk app/expo/android/app/build/outputs/apk/release/app-release.apk \
  --bin-dir .build/android-lan/bin \
  --output .build/android-lan/run-01
```

The script prints the isolated Mac profile and a command to show a pairing code. Pair `app.uniclipboard.shell` with that Mac profile. Compare fingerprints and approve on both devices. The script requires exactly one connected device in the new Mac profile.

For **each** round:

1. The script generates a deterministic 500 MiB file, pushes it to Android Download, and compares its Mac and Android SHA-256 values.
2. In the test app, open **Settings → Diagnostics** and start detailed capture. It lasts ten minutes. Start it again before each round. The script pauses while you do this.
3. Follow the scenario printed by the script. Select only the paired test Mac as recipient. For the access point round, move the phone between access points on the same LAN while the Android share UI is open. The script does not collect SSID, BSSID, or IP data. Your confirmation is the only evidence of the manual access point action.
4. After Android reports completion, press Enter. The script waits for exactly one new 500 MiB remote file in the isolated Mac history and hashes the stored file part.
5. Export the test app's diagnostic bundle and enter the ZIP path when prompted. The script reads it in place. It requires one outgoing 500 MiB `sync.transfer` record from this round, `succeeded`, `remote_received`, complete path samples, and a matching package ID. It does not retain the ZIP.

The run passes only if all three rounds have identical Android source and Mac received hashes, `remote_received`, 500 MiB transferred, and direct path at the start, end, and every recorded sample. DERP, peer relay, unknown, missing samples, or ambiguous evidence fail the run. The application HTTP Relay route is not interpreted as a Tailcat DERP path.

The script stops only the daemon it started in the isolated profile. It leaves the profile and synthetic Download files for review. It does not delete phone data or touch the production Mac profile. Remove those test artifacts manually after review.

## Evidence

The output directory contains:

- `receipt.json`: whitelist-only build hashes, device model/API/ABI, each round's source, phone, receiver and diagnostics SHA-256, byte counts, sender receipt stage, path sample counts, verdict, and a stable failure code when applicable. It contains no device address, pairing ticket, filename from received user content, or content body.
- `fixtures/round-*.bin`: deterministic synthetic source files. The generator is identified in the receipt. They are not copied from user content.
- `SHA256SUMS`: checksums for the receipt and synthetic fixtures.

Verify the retained artifact from the output directory:

```sh
(cd .build/android-lan/run-01 && shasum -a 256 -c SHA256SUMS)
```

The script never accepts a reused output directory. A failed or interrupted run writes a failed receipt with the evidence collected up to that point. Keep the original failure receipt; start a new output directory for another attempt.
