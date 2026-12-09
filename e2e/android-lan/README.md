# Physical Android to Mac LAN acceptance

This interactive harness checks three 500 MiB Android-to-Mac file transfers: a baseline transfer, a return from Android Sharesheet, and an access point roam while the share UI is open. An operator pairs the devices, selects the file and recipient, changes access points, and exports diagnostics. The harness checks the device, installs only the isolated Android test package, hashes the Android source and Mac received bytes, and summarizes the sender's transfer record. It can use an isolated same-source Mac CLI service, an isolated macOS Desktop bundle, or the already installed Mac Desktop as receiver.

## Before the run

1. Build the signed **test** APK from this checkout. Its Android package must be `app.uniclipboard.shell`. Do not use an APK with package `app.uniclipboard.android`. The harness checks the package and signature before it calls `adb install -r`.
2. For the isolated CLI receiver mode, build `unic` and `unicd` from the same checkout into one directory. For example:

   ```sh
   mkdir -p .build/android-lan/bin
   go build -o .build/android-lan/bin/unic ./app/service/cmd/unic
   go build -o .build/android-lan/bin/unicd ./app/service/cmd/unicd
   ```

3. For the isolated Desktop receiver mode, prepare a separately identified and signed `.app` bundle containing same-source `unic`, `unicd`, and `unic-desktop` in `Contents/MacOS`. Its `Info.plist` must declare `_unic._udp` in `NSBonjourServices` and provide `NSLocalNetworkUsageDescription`. Use a bundle ID different from `app.uniclipboard.desktop`. The harness verifies the signature, program versions, source revision, Tailcat fork revision `976b30935f50`, bundle ID, and all three program hashes before launch.
4. For the installed receiver mode, start `/Applications/UniClipboard.app`. The harness requires its own running `desktop` daemon in the default Mac profile. This mode may add up to three synthetic 500 MiB files to the **normal Desktop history**. It does not remove them. An older installed Desktop checks compatibility with the changed Android app; it cannot verify new Mac-side endpoint discovery code.
5. Have Python 3.10+, `adb`, Android SDK `aapt` and `apksigner` available. Leave at least 1.5 GiB free on both the phone and Mac for three synthetic source files. The Mac also needs room for received history and, in isolated mode, the test profile.
6. Connect one authorized physical Android device. The default serial is `7bac761b` and default expected model is `23127PN0CC`. Change **both** options when testing another device. The harness checks the serial, online state, model, ABI, API level, and clock at runtime.
7. Turn **Background Sync** off in the test app. Keep it off for every round. This matches the reported scenario: the Engine may suspend while the app is outside the foreground and must recover when the app returns.
8. Use a new output directory. In isolated modes, the harness creates a separate Mac profile in `/private/tmp`, sets both `UNIC_HOME` and a short `UNIC_SOCK` for every Mac command, and checks the daemon's reported directory. In installed mode, it clears profile overrides from the child command environment and verifies the running Desktop daemon, its executable, and the default profile. It never runs `pm clear`, uninstalls an app, or addresses the production Android package. It preserves test app data when installing a newer test APK.

## Run with a same-source isolated Mac receiver

```sh
python3 e2e/android-lan/run.py \
  --serial 7bac761b \
  --expected-model 23127PN0CC \
  --apk app/expo/android/app/build/outputs/apk/release/app-release.apk \
  --bin-dir .build/android-lan/bin \
  --output .build/android-lan/run-01
```

The script prints the isolated Mac profile and a command to show a pairing code. Pair `app.uniclipboard.shell` with that Mac profile. Compare fingerprints and approve on both devices. The script requires exactly one connected device in the new Mac profile.

## Run with an isolated macOS Desktop bundle

```sh
python3 e2e/android-lan/run.py \
  --serial 7bac761b \
  --expected-model 23127PN0CC \
  --apk app/expo/android/app/build/outputs/apk/release/app-release.apk \
  --isolated-desktop-bundle .build/android-lan/UniClipboard-LAN-Verification-AppleSigned.app \
  --output .build/android-lan/desktop-run-01
```

The harness initializes a new profile with the fixed device name `LAN Verification Mac`. It sets that profile's file cache limit to 2 GiB so the three 500 MiB receiver files can coexist. By default, it launches the bundle through LaunchServices in normal mode, then verifies the GUI process first. It also verifies the helper process, the `desktop` service mode, the profile, and the service PID's `unicd --desktop-owned` executable inside the same bundle. The name distinguishes this receiver from an already paired Mac on the phone. Pair and approve the test app with this new Mac identity. A macOS Local Network prompt may appear for the separate bundle identity. Approve it before transfers.

For a controlled shell-origin launch of the same Desktop bundle, add `--isolated-desktop-cli-launch` and choose a new output directory:

```sh
python3 e2e/android-lan/run.py \
  --serial 7bac761b \
  --expected-model 23127PN0CC \
  --apk app/expo/android/app/build/outputs/apk/release/app-release.apk \
  --isolated-desktop-bundle .build/android-lan/UniClipboard-LAN-Verification-AppleSigned.app \
  --isolated-desktop-cli-launch \
  --output .build/android-lan/desktop-cli-run-01
```

This option executes the bundle's `unic-desktop` main binary from the invoking shell. The same GUI, helper, Desktop-owned daemon, profile, and bundle-path checks still apply. The receipt records `mac_receiver_launch_method` as `cli` or `launch_services`. [Apple's local network privacy guidance](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy) gives command-line tools and their child processes a macOS local network exception. A pass in this mode verifies the transfer path under that launch method; check LaunchServices mode separately for normal app authorization. The option is valid only with `--isolated-desktop-bundle`.

The harness sends `quit` to the verified test helper through its private role IPC during cleanup. It waits for that helper's Desktop-owned service to stop. It does not call `daemon stop` on a Desktop-owned service, use `osascript quit`, kill a Desktop PID, or change `/Applications/UniClipboard.app` or its default profile. It retains the isolated profile and synthetic files for review. If startup ends before the harness can verify a private role, cleanup is marked unconfirmed rather than reported as complete.

## Run with the installed Mac Desktop

```sh
python3 e2e/android-lan/run.py \
  --serial 7bac761b \
  --expected-model 23127PN0CC \
  --apk app/expo/android/app/build/outputs/apk/release/app-release.apk \
  --installed-desktop \
  --output .build/android-lan/installed-run-01
```

The script checks the installed `unic` and `unicd` versions and hashes. It requires a running daemon with `mode=desktop`, the expected executable, and the default production profile. It neither starts nor stops that daemon. Pair the Android test package with the installed Desktop and approve the matching fingerprints. The script selects one newly connected test device. For a rerun with a previously paired test device, enter its exact device ID when prompted. The ID remains only in process memory and is not written to the receipt.

For **each** round:

1. The script generates a deterministic 500 MiB file, pushes it to Android Download, and compares its Mac and Android SHA-256 values.
2. In the test app, open **Settings → Diagnostics** and start detailed capture. It lasts ten minutes. Start it again before each round. The script pauses while you do this.
3. Follow the scenario printed by the script. Select only the paired test Mac as recipient. For the access point round, move the phone between access points on the same LAN while the Android share UI is open. The script does not collect SSID, BSSID, or IP data. Your confirmation is the only evidence of the manual access point action.
4. After Android reports completion, press Enter. The script waits for exactly one new 500 MiB remote file from the selected test device in the chosen Mac history and hashes the stored file part.
5. Export the test app's diagnostic bundle and enter the ZIP path when prompted. The script reads it in place. It requires one outgoing 500 MiB `sync.transfer` record from this round, `succeeded`, `remote_received`, complete path samples, and a matching package ID. It does not retain the ZIP.

The run passes only if all three rounds have identical Android source and Mac received hashes, `remote_received`, 500 MiB transferred, and direct path at the start, end, and every recorded sample. DERP, peer relay, unknown, missing samples, or ambiguous evidence fail the run. The application HTTP Relay route is not interpreted as a Tailcat DERP path. Passing with an older installed Desktop establishes that this Android build can transfer directly to that installed version; run isolated same-source mode to cover the new Mac-side code as well.

In isolated CLI mode, the script stops only the standalone daemon it started. In isolated Desktop bundle mode, it quits only its verified private helper and checks that its service stopped. It leaves the isolated profile and synthetic Download files for review. In installed mode, it also leaves the synthetic files in normal Desktop history. It does not delete phone data, remove history, or change Desktop configuration. Remove test artifacts manually after review.

## Evidence

The output directory contains:

- `receipt.json`: whitelist-only harness and build hashes, Mac receiver mode and launch method, isolated bundle ID and three program hashes when applicable, verified Desktop service mode and role PIDs, device model/API/ABI, each round's source, phone, receiver and diagnostics SHA-256, byte counts, sender receipt stage, path sample counts, verdict, cleanup result, and a stable failure code when applicable. It contains no device ID, device address, pairing ticket, filename from received user content, or content body.
- `fixtures/round-*.bin`: deterministic synthetic source files. The generator is identified in the receipt. They are not copied from user content.
- `SHA256SUMS`: checksums for the receipt and synthetic fixtures.

Verify the retained artifact from the output directory:

```sh
(cd .build/android-lan/run-01 && shasum -a 256 -c SHA256SUMS)
```

The script never accepts a reused output directory. A failed or interrupted run writes a failed receipt with the evidence collected up to that point. Keep the original failure receipt; start a new output directory for another attempt.
