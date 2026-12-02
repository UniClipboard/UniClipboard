# Mobile-to-Desktop simulator E2E design

Status: Proposed. This document defines the first mobile-to-Desktop example for the real-endpoint sync suite. It complements [the Phase 1 Relay hedging acceptance](0042-bounded-p2p-relay-hedging.md) and addresses the two-device mobile sync acceptance gap tracked in [decision 0031](../decisions/proposed/0031-mobile-engine-integration.md).

## First example

Run two independent pairs in sequence: iOS Simulator to Windows Desktop, then Android Emulator to Windows Desktop. Use a fresh Desktop profile for each pair. Run the native UniClipboard app with its embedded Go Engine on each mobile endpoint. Run the **unmodified production** native Desktop binary and its owned `unicd` (without `-tags desktop_e2e`) in an existing disposable Parallels Windows 11 ARM64 VM.

Use the same source snapshot for mobile binaries, mobile bindings, and Desktop binaries. To avoid repeating full Xcode/Gradle builds on every run, the runner may accept pre-built Release mobile artifacts (`.app` / `.apk`) when their embedded or recorded source revision and hashes match the active snapshot.

The four required cases are iOS short text, iOS small PNG, Android short text, and Android small PNG. Each case starts from the mobile app and ends with one new entry in the Desktop history. Use manual **Send To** as the first example. Automatic clipboard sync, background delivery, and Desktop system clipboard application have their own later cases.

## Reuse and setup

| Layer | Reuse and boundary |
| --- | --- |
| Run control | Use the source snapshot, artifact identity, Parallels transport, ownership, and receipt conventions from [the real-machine harness](../architecture/real-machine-testing.md). Add one opt-in `mobile-to-desktop` entry alongside `e2e/real`. Keep the scenario independent of the CLI peer worker protocol. |
| Local DERP | Start a controller-owned local DERP server on the host bridge address reachable by the iOS Simulator, Android Emulator, and Windows VM. Do not depend on public DERP nodes for baseline runs. **Prerequisite**: production `tcnet` does not yet expose custom DERP configuration; add a controlled custom-DERP configuration path and verify TLS trust across all three guests (noting that Android Release APKs on API 24+ do not trust user-installed CAs by default) before implementing the baseline. |
| Mobile driver | Use the native build, explicit disposable simulator/emulator selection, and Maestro conventions from [the Expo E2E runner](../../app/expo/e2e/README.md). Add flows for initial sync/relay settings, pairing, and Send To. Use the iOS clipboard fixture for text and native Photos import for PNG. Use the Android share intent fixtures for text and PNG. |
| Desktop driver | Start the production Desktop executable and its owned `unicd` with a task-owned profile inside the disposable Windows VM. Because `-tags desktop_e2e` is not used, isolate the clipboard at the VM boundary (disable Parallels host-guest clipboard sharing for the run, plus disable automatic sync and automatic clipboard writes in the test profile). Verify that the probe CLI targets the private socket of the Desktop-owned service, read history through `unic recv list` and `unic history export`, and verify native Desktop UI visibility via Windows UI Automation (UIA) and window screenshots. |

1. Verify the selected disposable iOS simulator, Android emulator, and Windows VM before installing or starting test apps. Require a task-owned simulator/emulator state or app container, disabled host-guest clipboard sharing on the Windows VM, and a task-owned Desktop profile. Use a private directory for staged binaries and fixtures. Verify the source revision, native Engine availability, Windows ARM64 architecture, local DERP reachability, and deployed binary hashes.
2. Start the production Desktop app and its private service. Verify that both processes use the expected profile. Disable automatic sync and automatic system clipboard writes for both Desktop and mobile test profiles (applying mobile settings via the native settings flow or controlled initial profile state). Enable device sync in both directions to allow explicit sends and receipts. Disable HTTP Relay for the initial four cases.
3. Use the native mobile pairing form and a fresh Desktop ticket. Use the production pairing flow: transfer the long `unic-pair:` ticket reliably (avoiding Maestro `inputText` truncation and accounting for clipboard paste permissions and `unic-pair:` auto-ignore rules), read both full fingerprints programmatically (via stable `testID`s on both onboarding and regular pairing approval sheets), verify an exact match in the controller, and approve both requests. Keep tickets and addresses in memory or private temporary storage. Wait for the authenticated peer session before submitting content. Record the peer-session route when the endpoints expose it. Local DERP satisfies this test; record direct connectivity only when independently observed.
4. Repeat setup for Android with a new Desktop profile. A connectivity, local-DERP trust, or native build error fails preflight and identifies the affected pair.

## Delivery assertions

1. Generate a run-specific UTF-8 text fixture and a deterministic lossless PNG with a different pixel pattern per case. Record the fixture sizes and hashes before submission.
2. Import through the mobile system entry point. Confirm the expected local item in the native history or send sheet. Select the paired Desktop device and trigger Send To once. Capture the send operation ID or receipt when available. Preserve the original outcome if the action times out.
3. Wait for a new entry from the paired sender in the Desktop receive list. Export that entry through the Desktop-owned service. Verify the MIME type and bytes. For PNG, verify the known dimensions and RGBA pixel hash. If the import path normalizes PNG encoding, verify the original pixel hash at both ends and compare the desktop export byte hash with the mobile Engine payload hash. Establish a concrete readback path for that mobile payload (noting that non-debuggable Android Release APKs cannot use `run-as` to read private app storage) before accepting a normalized PNG case.
4. Verify that the same send adds exactly one entry and that the entry is visible in the native Desktop history window (checked via Windows UIA and retained screenshot, not CLI export alone). Check again after a bounded duplicate observation window. Configure pairing, delivery, and duplicate-observation deadlines before the run (recommended defaults: 60 s pairing, 45 s delivery, 5 s duplicate window) and record them in the manifest. Use controller-monotonic timestamps for Send To through verified receiver export. Report the duration as observed end-to-end verification time.

The first example passes when all four cases pass, both actual apps are identified, UI visibility and byte exports both succeed, and cleanup succeeds. A sender state such as queued or sent is evidence of local progress. The receiver export, UI visibility check, and history count determine delivery success.

## Relay follow-up for #2571

Run this matrix after the four baseline cases work. Keep the same mobile action, Desktop verification, and report format. Use the real isolated Worker fixture from [the paired Engine and Worker acceptance](0042-bounded-p2p-relay-hedging.md#paired-engine-and-worker-acceptance), with a synthetic account and a fresh ledger per case. Verify both endpoints negotiate the required capabilities and can reach the intended Worker before fault injection.

Because production binaries must not carry fault-injection hooks or transport dial overrides, this matrix uses a dedicated **test-only instrumented build** (explicitly distinct from the baseline production binaries and recorded in `manifest.json`) that attaches controlled fault barriers and fixture CA/origin routing while preserving real authorization, transport, TLS verification, receiver commits, and ledger operations.

| Scenario | Barrier and expected outcome |
| --- | --- |
| Relay completes a stalled P2P delivery | With the authenticated session still online, stop the P2P body after the receiver accepts the header. Require a verified receiver commit through Relay and an authenticated receipt. Require one history entry, one settlement for the committed ciphertext, and no outstanding hold. |
| P2P completes while Relay is reserved | Hold the uncommitted Relay upload until the Worker shows a positive reservation. Allow P2P to complete and wait for cleanup. Require one history entry, full release of the reservation, zero settled bytes, and zero outstanding hold. |

Run each scenario with text and PNG on both mobile platforms. Align the test-only barriers with `TestPhase1WorkerE2E` (`relay_first` and `cancel_reservation`). Verify test-CA trust (including Android network security config for the instrumented APK) and Worker reachability from all three guests before adding the fault cases. If a guest runtime cannot attach or observe a required barrier, record that case as blocked rather than weakening the condition; a broad network drop cannot establish the online-stall condition.

## Replay and evidence

Provide one documented command that selects the two mobile instances, the Windows guest, source or pre-built artifact revisions, local DERP/Worker settings, and a new output directory. Record the command with machine-specific values expressed as input names. Retain a redacted `manifest.json`, per-case rows, scoped mobile and desktop screenshots, and `SHA256SUMS`. Record build mode (production vs. instrumented), setup and cleanup results, platform versions, build identity, configured deadlines, receipt and route availability, source and exported hashes, history deltas, and Worker accounting for the Relay cases. Preserve the first failure and record any bounded retries separately.

Remove the run-owned apps, profiles, workers, local DERP state, and temporary credentials. Because `simctl addmedia` writes into the shared iOS Simulator Photos library and persists across app uninstall, use a disposable/reset simulator or explicitly clear added Photos fixtures so repeated runs cannot select stale images. Verify cleanup without touching unrelated simulator or VM state, and restore prior Parallels clipboard-sharing state if changed.

Label the result native simulator and VM acceptance. Production Relay usage, physical-device behavior, mobile background policy, and device-to-device network performance need their own acceptance runs.
