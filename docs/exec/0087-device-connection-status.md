# 0087 Device connection status execution plan

2027-01-02 · [Proposal](../decisions/proposed/0087-device-connection-status.md) · [#3503](https://github.com/UniClipboard/UniClipboard/issues/3503)

Baseline `083cd365d54378b633d4a33ec5ec3e50b04abd7e` already had local edits
to the proposal, ledger and plan. P0 sets expectations, P1 covers A and B,
and P2 replays the original report. The expanded scope brought C and D list
and summary work forward. P3 and P4 retain broader acceptance and archival.

## Evidence

Evidence lives under `.artifacts/0087-device-connection-status/`.

- P0 added [11 cases](../../app/ios/Tests/device-status.json). `baseline.log` preserves failures for disabled global sync, LAN-only policy and missing connection data. Swift and Go read bindings in both orders. Session tests cover self, duplicate IDs, external channels, late callbacks, read failure and recovery.
- P1 reused existing snapshots and events across iOS, keyboard, Share and desktop. Two-path aggregation measured 30.36 ns/op and 0 B/op on M1 Pro. Native read counts remain unmeasured.
- Four clients use avatar badges and short labels. Layout is F0 with no property IDs. `badges/` contains synthetic iOS row previews and offscreen desktop renders. The Windows checks predate the final layout.
- Android ARM64 passed five checks for long names, summary, refresh stability and light and dark routes. Concurrent instrumentation interrupted `android-ui2.log`. See `android-ui3.log` for the serial rerun. The x86_64 pixel gate remains `NOT_RUN`.
- HarmonyOS passed all 11 cases in both orders with Node stripping types from `Engine.ets`. A separate check of `Devices.ets` kept trusted peers manageable during LAN requests and pending binding review, excluded them from summary counts and restored counts after approval. Native compilation and UI checks remain `NOT_RUN` without the SDK.
- `go.log` captured intermittent pause-menu and quick-panel long-text failures. See `replay-base.log` and `replay.log` for baseline and candidate reruns. `badges/go2.log` reproduced the intermittent baseline pause failure. `pause.log` passed five focused runs and `replay.log` passed the desktop UI package. The cause remains open.
- `go-final.log` covers seven desktop packages. `race.log` covers session, device page and main window race checks. `owners.log` covers 53 selection checks. `map-final/reconnect.png` shows two of four remote devices online at 760 × 600.
- Python 3.9 lacked `Counter.total()` in `run/`. Python 3.13 reached the auto-copy assertion on iOS 26.5 in `run313/`. The Release simulator build in `source-ci.json` passed. `run-ci/` stopped at the same `settings-auto-apply` assertion (`expect.toBeChecked`) on iPhone 18 Pro with iOS 27.2. Later pixel assertions did not run. The cause remains open and both simulators were shut down.

### P2 isolated checks

Windows and an iPhone simulator were authorized. Pairing, disconnection and recovery remain `NOT_RUN`.

- The Windows AMD64 worktree applied a 17-file patch (SHA256 `6a715e59054f0e5e4168a44123cd37eaee94465587674bf8a5bd491fbf4d8bf0`) to the same baseline. Six tests passed for fixtures, recovery, path states, refresh, map rendering and reconnect. Aggregation measured 18.14 ns/op and 0 B/op. The service and CLI built. The service stayed stopped. See `.artifacts/0087-p2/` on Windows for logs, hashes and renders.
- iPhone 16 Pro on iOS 26.5 passed Release build, first launch, unpaired list and keyboard trial observations. Auto-copy on receipt remained enabled after `p2/setup/`. Both automatic switches were then verified off. Simulated trial observations cannot confirm Full Access.
- `p2/RailProbe.swift` exercised `KeyboardRailView`, `RailItemButton` and `KeyboardConnection` in UIKit. Two installs passed accessibility and dot checks through online, offline, error, unknown, degraded, paused, connecting, unpaired and online. `p2/pixels.txt` counted 88 green pixels at each end and zero elsewhere, using green above red by 45 and blue by 35. See `p2/rail/` and `p2/rail-replay/`. This host used neither the system keyboard nor Windows.
- Windows had only a personal desktop. SSH authentication failed after host fingerprint verification. Host clipboard sharing was enabled on the simulator, so clipboard transfer was skipped. No system or SSH settings changed. The simulator was shut down. Arrange an isolated desktop and secure pairing channel before replay and verify physical hardware separately.

```sh
out="$PWD/.artifacts/0087-device-connection-status"
mkdir -p "$out"
xcrun swiftc app/ios/Host/DeviceConnection.swift app/ios/Tests/DeviceConnectionTests.swift -o "$out/swift-status" && "$out/swift-status"
TMPDIR=/private/tmp go test -race -count=1 ./app/desktop/internal/desktopapp/devices ./app/desktop/internal/desktopui/internal/devices -run 'Test(ConnectionRecovery|SharedDeviceStatus|DeviceAggregateStatus|DeviceMapPathStates|DeviceMapPathRefresh)'
TMPDIR=/private/tmp go test ./app/desktop/internal/desktopui/internal/devices -run '^$' -bench '^BenchmarkDeviceConnection$' -benchmem
uv run --no-project --python 3.13 python -B tools/ci/pr_selection_e2e.py
```

## Inputs and expectations

- [x] Record baseline edits and compare [current precedence](../architecture/identity-and-trust.md#device-connection-refresh) with the proposal. Use enabled paths for mixed states and preserve public contracts.
- [x] Inspect authorization, global switches, policy, connection fields and defaults in iOS and desktop snapshots. Distinguish failure, empty results and explicit disconnection.
- [ ] Extend shared fixtures to all clients, counts and path descriptions. Include self, pending, duplicate, missing, reversed and paused-but-connected cases. Keep baseline failures and register dynamic readers in [CI ownership](../../tools/ci/pr_owners.json). Run `python3 -B tools/ci/pr_selection_e2e.py`.

Each input has one expected state. Preserve send eligibility and delivery confirmation independently.

## Client work

Prioritize A and B for replay. C and D can reuse the same inputs independently.

| Client | Scope | Required checks |
|---|---|---|
| A · iOS | Devices, ExtensionDevice, keyboard session, actions, history and rail | No stale green after failure, degradation, history load or keyboard switch. An online peer cannot make another target green. Preserve retry rules. |
| B · Windows, macOS, Linux | Binding status, map, path details, summary and targets | WAN survives LAN loss. Pausing the last enabled path shows paused. Invalidate stale counts on service loss. |
| C · Android | SectionRepository, SectionState, DeviceStatus, DevicesPage, sorting and first pairing | Preserve connecting and unknown. Exclude paused paths from online. Keep approval independent. |
| D · HarmonyOS | Engine, Devices, Components and Preferences | Count a peer once with two paths. Exclude unknown, paused and pending from offline. Preserve management during review. |

Local display state is unmodeled F1 with no property IDs. Skip TLC. Exercise
late online callbacks after failure and history after disconnection in both
orders. Reclassify before changing arbitration or delivery. Avoid polling,
compare snapshot reads and inspect unmatched paths from `./bench affected --base <base> --json`.

## Verification

Run from the root. Use Python 3.13 for the [iPhone pixel gate](../../app/ios/README.md#iphone-pixel-gate).

```sh
TMPDIR=/private/tmp go test -count=1 -v ./app/desktop/internal/desktopui/internal/devices -run '^TestDeviceAggregateStatus(DetailedStates)?$'
TMPDIR=/private/tmp go test -count=1 -v ./app/desktop/internal/desktopui -run '^Test(DeviceMapReconnectShortcut|DeviceReconnectImmediate|TrustedDeviceShowsConnectionAndCrossNetworkLimit)$'
(cd app/android && sh gradlew testReleaseUnitTest)
```

| Goal | Environment and suite | Status |
|---|---|---|
| Consistent counts and labels through recovery | E3, extend [desktop](../../app/desktop/e2e/README.md) on three isolated systems | 18 baseline Go checks passed. Native replay `NOT_RUN`. |
| Consistent list, summary and targets | E3, extend [iOS](../../app/ios/README.md), [Android](../../app/android/README.md#原生回归测试) and [HarmonyOS](../../e2e/mobile/README.md#harmonyos-scenes) on dedicated devices | iOS pixel suite failed. Target acceptance `NOT_RUN`. |
| #3503 disconnect, recovery and delivery | E4, manual physical iPhone and Windows replay | `NOT_RUN` |

Check selectors in the [catalog](../../e2e/CASES.md). The runner builds,
limits time, cleans up and reports. The scenario owns assertions, the driver
observes native state and the lab binds authorized exclusive devices. Check
small windows, verbose translations, accessibility and control stability.

### Two-device replay

Run this manual procedure twice from clean profiles under the
[device permission rules](../guidelines/e2e-development.md). The
[cross-platform suite](../../e2e/mobile-to-desktop/README.md) uses a simulator
and a Windows VM. It cannot observe the physical system keyboard alongside
the native Windows card. There is no automated selector for this exception.
Manual timing may miss transient mismatches. Capture both screens throughout
each run and preserve the first failure. Use synthetic history and protect
personal installations and clipboards.

1. Pair only these devices. Verify keyboard Full Access. Record build hashes, OS versions, path switches and clock skew. Observe the global dot, Windows target, desktop card and path details together.
2. Start with LAN alone. Enable WAN and disconnect LAN. Exit the Windows client and isolated service. Confirm termination. Reload history and reopen the keyboard.
3. Restart Windows. Allow 60 seconds per stage, recording snapshot and UI timestamps. A missing snapshot leaves a transport or environment gap. Preserve the first mismatch after an updated snapshot.
4. With relay disabled in the isolated profiles, send a fresh synthetic text item from the keyboard to Windows. Within 60 seconds verify a new matching history entry on Windows and delivery confirmation on the sender. Repeat from Windows to iPhone with a distinct item. Compare locally and record only direction, elapsed time and pass or fail. A missing or mismatched receipt fails the run even if both indicators are green.
5. Restore the environment. Keep redacted recordings, first failures, replay instructions, revisions and cleanup results in separate run directories under `.artifacts/0087-device-connection-status/`. Exclude addresses, pairing credentials and clipboard contents. Have an independent verifier repeat the candidate run.

| Stage | Keyboard and Windows target | iPhone on Windows |
|---|---|---|
| LAN only | One online, target online | Online via LAN |
| WAN connected, LAN down | One online, target online | Online with LAN disconnected |
| Service stopped and iPhone received disconnection | No green after reload or reopening | No display required while stopped |
| Reconnected | One online again | Same peer online |

## Completion

- [ ] Reassess #3503 after A, B and E4. Keep it open and investigate propagation if snapshots diverge.
- [ ] After A through D pass, reconcile architecture and contracts, obtain independent verification, run `go run ./tools/docscheck`, record verification and archive 0087. Keep the proposal open while incomplete.
- [ ] Attach current screenshots to the PR and obtain human visual approval before merging.

```text
Docs-Verified: docs/architecture/identity-and-trust.md
```
