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

The controller passes the ticket and fixture variables to the child process
through its environment. The `m2d-pair-join.mjs` flow keeps the approval sheet
open in one session. It expands the full fingerprint and compares the digest
of all eight groups with the controller over a private Unix socket. It
rechecks the fingerprint before approval and waits for mutual connection.
The controller never saves the UI snapshot.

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
Metro cache. The demo shell has the same bundle identifier but cannot pair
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
