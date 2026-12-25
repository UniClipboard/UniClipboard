# Mobile-to-Desktop simulator and VM E2E

Run the baseline mobile-to-Desktop synchronization suite against a booted disposable iOS Simulator, a running disposable Android Emulator, and an existing Parallels Windows 11 ARM64 VM using unmodified production Desktop binaries and a controller-owned local DERP server.

## Requirements

- macOS with Go, Python 3.10+, Node.js, Bun, Xcode (`xcrun simctl`), Android SDK (`adb`), and Parallels (`prlctl`).
- A booted disposable iOS Simulator and a running disposable Android Emulator.
- A running Parallels Windows 11 ARM64 VM with Parallels Tools, Shared Network, an active interactive desktop session, and `\\Mac\Home` reachable.
- Release Simulator `.app` and Release Android `.apk` built from the same source snapshot (see [the Expo E2E guide](../../app/expo/e2e/README.md)).

Install the [mobile E2E dependencies](../mobile/README.md) from the repository root
with `(cd e2e/mobile && bun install --frozen-lockfile)`. Check the runner with
`node e2e/mobile/run-flow.mjs --version`.

## Run

Set the machine-specific values and run from the repository root with a new output directory:

```sh
vm_id='<Parallels Windows 11 ARM64 VM UUID or name>'
host_ip='<macOS Parallels bridge IPv4>'
guest_ip='<Windows VM IPv4 on the same bridge>'
ios_device='<booted disposable iOS Simulator UUID>'
android_device='<running disposable Android Emulator serial>'
ios_app='<path to UniClipboardUIShell.app>'
android_app='<path to app-release.apk>'
out_dir='.build/mobile-to-desktop/run-01'

python3 e2e/mobile-to-desktop/run.py \
  --vm "$vm_id" \
  --host-ip "$host_ip" \
  --guest-ip "$guest_ip" \
  --ios-device "$ios_device" \
  --android-device "$android_device" \
  --ios-app "$ios_app" \
  --android-app "$android_app" \
  --output "$out_dir"

(cd "$out_dir" && shasum -a 256 -c SHA256SUMS)
```

## Outputs

- `manifest.json`: redacted run identity, build mode, deadlines, preflight, per-case verdicts, UIA visibility, hashes, and cleanup status.
- `cases.csv`: per-case summary table (`ios-text`, `ios-png`, `android-text`, `android-png`).
- `<pair>-to-windows/`: per-step mobile E2E artifacts and Windows Desktop screenshots.
- `SHA256SUMS`: checksums of all retained public evidence.

A successful case can still have a failed run. Check the manifest status
and cleanup fields before accepting a run. The runner uninstalls each
shell it installed, including after a failed launch. On a verified iOS
simulator, if the terminate command cannot start or exceeds 30 seconds,
the runner still attempts uninstall with a 60-second deadline. The run
fails with `ios_terminate_failed` even when `ios_app_uninstalled` is
true. An earlier launch error stays in the manifest. A failed Windows
stop, uninstall, local DERP shutdown timeout or private directory removal
fails the run. A timeout requires a bounded wait after killing the child.
`--keep-private` explicitly retains private staging.

The controller passes the ticket and fixture variables to the child process
through its environment. The `m2d-pair-join.mjs` flow keeps the approval sheet
open in one session. It expands the full fingerprint and compares the digest
of all eight groups with the controller over a private Unix socket. It
rechecks the fingerprint before approval and waits for mutual connection.
The controller never saves the UI snapshot.

## Supervised Nearby pairing over LAN Direct

**Warning** — Use an authorized disposable iOS Simulator and Windows 11 VM.
This case reinstalls the test app, changes both clipboards and captures
the test windows. Obtain separate permission for staging the build and
interacting with both desktops. Hold the Windows reservation. Disable
Simulator pasteboard sync and Parallels clipboard sharing. Require a
shared multicast link. Do not change network policy to force discovery.

Use the baseline setup above and a native release Simulator build from
the candidate. Use a fresh output directory under the shared macOS home.

```sh
out_dir="$HOME/.cache/unic-nearby-01"
python3 -B e2e/mobile-to-desktop/run.py --nearby --pairs ios --delivery-kind text \
  --vm "$vm_id" --host-ip "$host_ip" --guest-ip "$guest_ip" \
  --ios-device "$ios_device" --ios-app "$ios_app" --output "$out_dir" \
  --pairing-timeout 120
(cd "$out_dir" && shasum -a 256 -c SHA256SUMS)
```

1. At the prompt, open Nearby on both apps. Check the temporary labels
   on both sides. Select the matching Windows label on iOS. Compare both
   full fingerprints. Stop on a mismatch or ambiguous label.
2. Wait for the controller to observe the fresh request. Approve LAN Direct
   only on Windows. Keep iOS pending until the controller observes the
   Windows vote. Then approve LAN Direct only on iOS. Return to Clipboard
   in both apps. The controller never requests a ticket or votes.
3. Check `manifest.json`. Require `fresh_request`, `one_vote_pending`,
   `lan_only` and `lan_after_receipt` under `nearby`. The reviewed peer must
   have a single connected, authorized `engine:lan` binding with sync enabled
   before and after delivery. Check `ios-text` for one matching history item
   within 45 seconds of the clipboard action, identical exported bytes
   and no duplicate for at least five seconds. Require successful cleanup.

Keep the first failure. Repeat with fresh state and a new directory.
Record the operator's label and fingerprint checks separately without
saving either value. Check screenshots for private data before sharing.
This E4 case leaves installed Windows builds and physical WLAN behavior
unverified. Record those separately.

## iOS clipboard to Windows Paint

This opt-in suite starts with a fresh history. It uses the iOS clipboard
fixture, the mobile Read and Send To controls, Desktop automatic
receive and a real Paint window. It does not use the history export as Paint
input. The baseline text and PNG suites are unchanged.

**Warning** — Use only a disposable simulator and Windows 11 ARM64 VM. This
test replaces clipboard data, reinstalls test apps and sends keyboard input.
Hold the required DevLoop reservation for the authorized interactive desktop.
Disable automatic pasteboard sync in Simulator and shared clipboard in
Parallels. Close Paint and unrelated apps. Dismiss any first-run Paint dialogs
before the test. Leave the desktop unlocked and idle. Do not copy anything
during the test. Use a new output directory under the macOS home directory.

Build the [iOS Simulator release shell](../../app/expo/e2e/README.md#builds-and-suites)
from the candidate source with `EXPO_PUBLIC_UNIC_RUNTIME=native` and a clean
Metro cache. Both iOS builds use `app.uniclipboard.UniClipboard.dev`. The demo shell cannot pair
with Windows. Prepare the mobile runner as above. From the
repository root, build the existing clipboard fixture and run the case with
the same VM, bridge and simulator variables as the baseline suite.

```sh
set -eu
work=$(mktemp -d "$HOME/.unic-paint.XXXXXX")
export AGENT_DEVICE_STATE_DIR="$(mktemp -d)"
fixture="$work/ClipboardFixture.app"
mkdir "$fixture"
src=app/expo/e2e/fixtures/ios-clipboard
cp "$src/Info.plist" "$fixture/Info.plist"
xcrun --sdk iphonesimulator swiftc -parse-as-library \
  -target "$(uname -m)-apple-ios17.0-simulator" \
  -sdk "$(xcrun --sdk iphonesimulator --show-sdk-path)" \
  "$src/ClipboardFixture.swift" -o "$fixture/ClipboardFixture"
codesign --force --sign - "$fixture"

python3 e2e/mobile-to-desktop/run.py --pairs ios \
  --vm "$vm_id" --host-ip "$host_ip" --guest-ip "$guest_ip" \
  --ios-device "$ios_device" --ios-app "$ios_app" \
  --paint-ios-fixture "$fixture" --output "$work/results"
(cd "$work/results" && shasum -a 256 -c SHA256SUMS)
```

The default case is TIFF. To run the complete matrix, add this argument to
the command above. Choose a subset to isolate a failed case.

```sh
--paint-formats tiff jpeg gif heic webp heif png
```

Use a fresh driver state directory per run when the checkout is temporary.
After verifying isolation, the suite writes and verifies the permission text
on the disposable simulator, then clears it and verifies the empty readback
before onboarding. A PNG alone can also produce an empty text readback.
Look for `preflight.ios_clipboard_cleared` in the manifest. The permission flow
handles Settings opening at the root, the Apps list or the shell's detail page.
It grants Paste from Other Apps before pairing. The permission sample must stay
out of history.
The shell reads each new image and sends it from its quick action. The
Swift fixture checks the advertised type and source bytes on the pasteboard.
Windows must retain exactly one original from the paired sender with the
expected MIME and SHA-256 for each case.

The Windows probe requires a new clipboard sequence and CF_DIBV5. It opens
a white PNG of the expected size, checks foreground focus and sequence before
each shortcut, pastes once, deselects and saves. After two stable nonblank
file hashes, it exports the result. The controller compares dimensions and
the SHA-256 of all decoded RGBA pixels.

TIFF and PNG use fresh randomized opaque pixels. The other cases use the
[mobile JPEG](../../app/expo/e2e/fixtures/android-clipboard/images/source.jpg)
and [Engine originals](../../engine/testdata/original-image-v2/README.md).
Their fixed 64 × 64 RGBA8 hashes were computed from the source with
`imagecodec.DecodeFull` and an unpremultiplied NRGBA raster. GIF and WebP
use frame one. HEIC and HEIF share the same image payload, so the example
separates them with WebP. Review changes to these digests as codec changes.
Never regenerate them from the Paint output.

Review `manifest.json` and `ios-to-windows/<format>/` for the source,
`ios-clipboard.json`, mobile evidence, Desktop capture and `paint-saved.png`.
TIFF also includes `reference.png`. Export or key dispatch alone cannot pass.
Retain the first failed run. Inspect the case stage and guest Paint stage
before running again in a new directory. Inspect all screenshots for private
data before sharing them.

## Windows clipboard to iOS Safari

Use the same isolated Parallels VM and a fresh disposable English iOS Simulator
with Safari and no accounts. Disable both clipboard bridges as
for Paint. This run replaces the guest clipboard, opens a loopback-only rich text
editor in Safari and inspects the actual pasted image. Never run it on a personal simulator.
Use a new output directory for every attempt.

```sh
python3 e2e/mobile-to-desktop/run.py --pairs ios \
  --vm "$vm_id" --host-ip "$host_ip" --guest-ip "$guest_ip" \
  --ios-device "$ios_device" --ios-app "$ios_app" \
  --safari-formats webp --output "$work/safari"
(cd "$work/safari" && shasum -a 256 -c SHA256SUMS)
```

The Windows fixture offers the original bytes under the registered MIME type.
It verifies the clipboard generation and reads the bytes back. Only the
running desktop adapter can forward this observation. The isolated Windows
profile enables automatic send for this direction. The mobile app keeps
automatic application off so that the explicit history copy is exercised.

The runner requires one new iOS image representation with matching MIME,
length and SHA-256. It opens the detail page, uses Copy, opens Safari and selects
Paste in the editor. Only a trusted paste input event triggers canvas export.
The page receives no source pixels or expected hashes. The result must match the
expected dimensions and RGBA8 digest. Check `windows-to-ios/webp/` for the
original, mobile receipt, screenshots and `safari-pasted.png`. Destroy the
disposable simulator after collecting results.

## Physical Mac and Android

Run the supervised `lan-paste` case with a private Mac desktop profile and
a separately installed native Android application on a physical USB device.
This E4 case exercises the general Mac pasteboard and the phone clipboard.
WAN stays available. This case does not measure physical isolation. No emulator, named pasteboard or directory board can stand in.

**Warning** — Get permission for both system clipboards and the exact devices
first. Save anything needed from the clipboards. The Android clipboard can be
lost. Pause unrelated clipboard clients and use only synthetic inputs. Keep
the devices unlocked and the native app on unfiltered History. Keep all
other clipboard activity idle until both private clients have stopped. A
new copy can be sent to the paired device even after the runner exits. Hold the
resource reservation through cleanup. Only the owner handles OS prompts.

1. Use an empty, private Mac home with an `e2e-owner` file containing exactly
   `desktop-e2e`. Set `UNIC_HOME` and `UNIC_SOCK="$UNIC_HOME/unic.sock"`.
   Disable Tailcat, Relay, telemetry and login launch. Enable audit, automatic
   send and automatic apply. Build the desktop pair and daemon without test
   tags. Do not use the application in the daily profile.
2. Follow the [native build guide](../../app/expo/e2e/README.md) in a private
   checkout. Use the native release runtime and a dedicated
   `app.uniclipboard.android.dev.<suffix>` application ID. Use a fresh test identity.
   Enable automatic capture, send and apply. Record whether the user enabled
   the Android foreground service. Keep the service enabled for the stable
   link control. Repeat with it disabled as a separate lifecycle case.
3. Pair only these two instances using LAN discovery. Compare all eight
   fingerprint groups on both devices before approving LAN only on each.
   Verify one connected peer and no pending request. An isolated pairing UI
   may be stopped before relaunching the same test home with the regular
   desktop binaries. Confirm the real daemon owns the private socket.
4. Select Android 12 or newer with no existing clipboard fixture package.
   The fixture install below must be a new install. Bind the private paths
   and device only in the lab. Use a different output directory per attempt.

```sh
go build -o "$BIN/unicd" ./app/service/cmd/unicd
go run ./app/desktop/build -out "$BIN"
swiftc e2e/mobile-to-desktop/MacPaste.swift -o "$LAB/MacPaste"
bash app/expo/e2e/fixtures/android-clipboard/build.sh "$LAB/fixture"
adb -s "$ANDROID_DEVICE" install "$LAB/fixture/ClipboardFixture.apk"
# Start the private pair as above, then run from the repository root.
python3 -B e2e/mobile-to-desktop/run.py lan-paste --authorized \
  --device "$ANDROID_DEVICE" --package "$TEST_PACKAGE" --home "$UNIC_HOME" \
  --bin "$BIN" --driver "$LAB/MacPaste" --output "$OUT"
(cd "$OUT" && shasum -a 256 -c SHA256SUMS)
```

The controller checks a fresh text marker in each direction, a generated PNG
on Android and the original-image fixture on Mac. It checks new visible Android
cards and Mac history and operation deltas for each transfer. Android uses
the editor's platform Paste command and checks the received content. AppKit
pastes into a rich text view. The receiver compares text or decoded image
pixels. A Mac receive also requires one new generation, one stored commit and
one successful apply. The final observation lasts at least 60 seconds.
Check all four rows, LAN routes and the final verdict in `manifest.json`.
Keep the first failure. A successful manual Send To cannot clear a failed
automatic send.

Keep file sync off in the isolated profiles for these text and image
runs. Other foreground apps can change the system clipboard between
cases. Avoid unrelated copies during the run. Stop and inspect any
unexpected generation before resuming. A failed case can already have
a delivery receipt for unrelated content.

Add `--write-counts` on Android builds with aggregate AppOps history.
Calibrate with two independent copies using the editor first. Each must
add one allowed `WRITE_CLIPBOARD` access for the editor and none for the
isolated app. The runner checks the two package deltas per delivery and
through the final observation. Require one access by the writer and zero
by its peer. A denied write adds no allowed access. These are Android
authorization counts. Confirm the actual content using Paste separately.
Do not export AppOps dumps. Omit the flag on incompatible systems and
record the missing counts.

### Android cold start

Run the physical command above with `--cold-start` and the current Android
fixture. Disable the foreground service. Use a private profile and keep
automatic capture, send and apply on. Expect two Android text copies of
identical bytes. The first is a normal copy. The second occurs while the
Android application is stopped. Each must reach AppKit Paste once. Then
copy fresh text on the Mac and require one successful Android Paste.
This checks that a verified remote write also survives a cold start
without an echo. After each paste the driver stops the private package, checks that
the UI and sync processes disappeared, waits for a disconnect, then starts
both processes from the same profile without copying. The independent
editor checks the Android copy timestamp before and after this restart.
Only equality goes into the receipt. Require the same LAN peer, no extra
Android cards and no additional Mac operations, rows or pasteboard writes.
Use the default 30-minute [operation retention](../../docs/contracts/engine-contract.md).
An old completed Mac operation may expire during observation. The report
counts those removals separately. Fail on a missing newer operation, a new
or changed operation, any history difference or a clipboard generation change.
Keep the 60-second final observation. Repeat with a fresh output directory
and a new synthetic marker. This case leaves the test app in the foreground
for the lab to restore settings and remove the grant.

### Android write denial

Run the same command with a fresh output path and `--write-control` only when
the owner authorizes changing the isolated test UID's clipboard write mode.
The runner requires a non-shared test UID with an initial foreground write
rule. A package-level ignore alone left writes enabled on the physical phone.
The driver sends three distinct text markers. It pastes the first marker
again during denial, checks a fresh OS rejection, restores the UID rule in
a finally block and pastes the third marker after recovery. Check all three
rows, `rejection_observed`, `uid_restored` and the 60-second observation.
After any external interruption, inspect `adb -s "$ANDROID_DEVICE" shell cmd
appops get --uid "$TEST_PACKAGE" WRITE_CLIPBOARD` and restore the recorded
foreground mode if necessary. Never use a daily package for this test.

### Cleanup

On every exit, restore the test settings and remove both test grants.
Quit the private clients and uninstall only the newly installed fixture.
Restore the original clipboard where possible. Keep newer content if the
last test generation or digest no longer matches. Relaunch any previously
running daily apps from a clean environment. Verify that the private socket
stays closed. Record cleanup separately. Keep only sanitized reports and
digests.

### Individual delivery cases

Pass `--delivery-kind text` or `--delivery-kind png` with the same authorized
devices and inputs to isolate one baseline delivery per pair. Omit the flag
for both. Paint and Safari use their own format lists. Each Paint case
checks the original export, native paste, saved dimensions and pixels,
then rechecks the same history item after the duplicate window. The sample
uses this same PNG case. A basic PNG delivery does not certify a paste.
