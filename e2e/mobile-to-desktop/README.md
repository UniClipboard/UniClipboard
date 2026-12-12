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
