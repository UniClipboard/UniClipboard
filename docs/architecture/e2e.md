---
paths:
  - e2e/run.py
  - e2e/runner.py
  - e2e/scenarios.py
  - engine/delivery_route_matrix_e2e_test.go
  - app/mobile/e2e/android-original-image.py
  - app/mobile/e2e/android-shizuku-original-image.py
  - app/mobile/e2e/android_image.py
  - app/mobile/e2e/issue2738-ios-original-image.py
  - e2e/mobile/android-native.sh
  - e2e/mobile/ios_pixels.py
  - e2e/mobile/ios_gate
  - app/ios/Tests/PixelScenes.swift
  - app/mobile/e2e/flows/ios-pixels.mjs
  - app/mobile/e2e/flows/ios-detail-return.mjs
  - e2e/mobile/android_ui_gate.py
  - e2e/mobile/delivery.py
  - e2e/make-pipelines.sh
  - e2e/mobile-to-desktop/run.py
  - e2e/mobile-to-desktop/android_album.py
  - e2e/mobile-to-desktop/desktop_guest.ps1
  - e2e/mobile-to-desktop/lan_invite.py
  - e2e/mobile-to-desktop/invite_windows.py
  - e2e/mobile/driver.py
  - e2e/mobile/lab.py
  - tools/directorye2e/run.py
  - e2e/samples
  - .agents/skills/unic-e2e
  - docs/guidelines/e2e-development.md
---
# E2E responsibilities

Read the [ten rules](../guidelines/e2e-development.md#before-editing-e2e-tests)
and the [sample for the owning suite](../../e2e/samples/README.md) before editing.
These four responsibilities apply even when a native suite implements several
in one file. Use the smallest change that preserves the existing boundary.

| Owner | What belongs here | What stays elsewhere |
|---|---|---|
| Runner | Select exact cases, prepare the build, acquire resources, execute with deadlines, clean up on every exit and publish evidence | Product expectations and platform gestures |
| Scenario | Name the action, input, endpoint roles, expected outcome and forbidden effects with a bounded observation | Machine names, installation and transport commands |
| Driver | Perform platform or application operations and return observations, including native failure details safe for evidence | Business verdict and resource allocation |
| Lab | Bind roles to eligible devices, profiles, topology and fixtures at execution | Assertions and scheduling policy |

## Current implementation

The [shared entry](../../e2e/run.py) selects a case, a batch of distinct IDs
or an ordered native group. The owning runner retains build, operation,
timeout and teardown control. The launcher checks selection or native receipts
and emits a per-attempt summary. The [catalog](../../e2e/CASES.md) remains the
discovery entry for the full corpus.

The [content and route matrix](../../e2e/CASES.md#delivery-route-matrix)
is the shared acceptance check for built-in peer delivery. The Engine suite
checks each advertised core format against standalone rows, verifies the
first route and final receipt, and reads every part back from receiver
history. File batches, directory snapshots and mixed content use the same
checks. The shared runner requires a complete row on every path. A focused
Go selector supports diagnosis without marking the full group as passed.

The [dual LAN group](../../e2e/README.md#dual-lan) runs the existing Engine
approval, file transfer, nearby and invitation tests on one authorized host.
The invitation runner owns its case list and receipts. Formal verification
and pre-push schedule only local protocol regressions alongside the models.
The matrix can audit the saved invitation receipt without opening LAN sockets.

The [Make runners](../../Makefile) that stream Go test output through
`tee` require successful test and log-writer exits before checking the
selected pass lines. The [offline control](../../e2e/make-pipelines.sh)
exercises those process boundaries. The native suite still owns each
product assertion. The passive path fixture uses the system temporary
directory for service sockets. Choose a short `TMPDIR` on hosts with
long paths. Forced DERP stays available until the services stop and flush
their metrics. Only the direct case cuts the relay before a final send.

The [directory runner](../../tools/directorye2e/run.py) delegates selection
to Go. It requires at least one started script, a terminal result for each
script and successful parent and package results. A required skip yields
`NOT_RUN` and exit 2. The default batch records the opt-in LAN script
separately when the host has no LAN opt-in. Replay uses the original selector.
The CLI testscript runner waits up to five seconds for each terminated
daemon and background command to confirm exit. It finishes cleaning up
the other children and reports any failure alongside the script result.
The private cleanup field describes removal of the runner's temporary
directory. Check the script result separately for process cleanup.

For example, the [CLI scenario](../../e2e/cli/testdata/content-formats.txtar)
uses alpha and beta. The [CLI runner and commands](../../e2e/cli/e2e_test.go)
bind those roles to isolated service profiles and directory clipboards.
A missing HTML representation must fail even if text arrives.

Conflict, Transfer UX and cross-app delivery call the [mobile driver](../../e2e/mobile/driver.py).
It validates virtual devices and checks Flow receipts against the requested
device, platform and Flow path. Ticket pairing compares the complete fingerprint,
waits for native confirmation and rechecks the pending request before the
suite approves it. Each suite still decides when its peer is ready.

In [supervised Nearby pairing](../../e2e/mobile-to-desktop/README.md#supervised-nearby-pairing-over-lan-direct),
the operator compares the fingerprints and approves LAN Direct in each app.
The controller checks the pending request before and after the Windows vote.
It checks the reviewed identity and a single connected LAN binding before
sending and after the duplicate observation window. The Windows driver
skips ticket creation for this case.

The [mobile lab](../../e2e/mobile/lab.py) binds selected virtual devices to
their builds. Conflict and Transfer UX share local DERP readiness and
private desktop profiles. Their own runners set relay and pacing overrides.
The Windows bridge has a separate DERP address and shutdown checks.

The [Android photo picker](../../e2e/mobile-to-desktop/android_album.py)
drives one system selection on an empty emulator. Windows requires an empty
guest clipboard and a private receive folder. The resume variant observes
suspension before reopening the picker. The Windows receiver checks one new
file and the exact export, and the sender must have a remote receipt. After
shutdown the driver waits for the sender to report the peer offline before
checking the saved-only action with a second photo. The
separate Desktop `image-previews` case drives Windows actions through the
software renderer and an isolated directory clipboard. The CLI
`copy-file-image` case covers paired service processes and rejected inputs.
Neither local case establishes native Windows paste.

For the Paint sample, the lab supplies a disposable simulator and VM. The
[cross-app runner](../../e2e/mobile-to-desktop/run.py) coordinates the mobile
flow and [Windows operations](../../e2e/mobile-to-desktop/desktop_guest.ps1).
It records the case verdict separately from shutdown, uninstall and private
staging cleanup. When iOS termination times out, the runner still attempts
uninstall on the verified simulator. It records termination failure separately
from uninstall success. A failed cleanup prevents run acceptance.
The scenario compares the original bytes and the pixels saved by Paint and
checks the receiver history delta. Preserve the consumer endpoint whenever
drivers change. A database receipt alone cannot establish a successful paste.

The same runner owns [supervised physical LAN paste](../../e2e/mobile-to-desktop/README.md#physical-mac-and-android).
A separate Android activity handles the platform paste command. A separate
AppKit process pastes into a text view. The runner compares text or pixels,
checks history and operation changes and watches for late activity. The
opt-in write control verifies an Android OS rejection and recovery against
the same LAN grant. The lab owns pairing, system access and restoration.

## Invariants

- Share the core scenario between individual and batch execution. Keep distinct
  acceptance boundaries for Engine, service, native UI and external consumers.
- Reuse existing capabilities. Introduce no universal device interface, second
  scheduler, mirrored case registry or permanent parallel controller.
- Check permission and exclusive access for each participant before running.
  A lab describes requirements. A matching device grants no permission.
- Require explicit pairing approval. Never publish device addresses, tickets,
  credentials or clipboard bodies. Keep private reports local.
- Follow the [evidence standard](../guidelines/e2e-development.md#review-and-retain).
  Require actual execution, expected positive and negative observations, required
  artifacts and cleanup. Preserve first failures and identify unexecuted claims.
  Keep the native receipt alongside the summary.

## Code map and gaps

Use the [sample map](../../e2e/samples/README.md) for selectors, drivers, labs
and replay. [Real testing](real-machine-testing.md) owns coordinated host runs.
Legacy scripts still mix responsibilities. The samples do not replace CI, infer
hardware coverage or certify all legacy cleanup paths. Follow the
[implementation plan](../exec/e2e-consolidation.md) before any wider conversion.

## Native selection and evidence

The [iPhone pixel gate](../../app/ios/README.md#iphone-pixel-gate) combines
external taps and native screenshots with [simulator-only scenes](../../app/ios/Tests/PixelScenes.swift).
The mobile runner restores the original appearance. The [verifier](../../e2e/mobile/ios_pixels.py)
uses [eight laws](../../e2e/mobile/ios_gate/laws.py) to check both appearances,
root and settings routes, motion samples and mounted regions. Each historical
[mutation](../../e2e/mobile/ios_gate/counterexamples.tsv) must fail its own law.
The [preflight](../../e2e/mobile/ios_gate/coverage.py) inventories direct
presentations outside the enumerated router. On macOS it also inventories
SwiftUI inputs across the app and extensions and checks shared lock scopes.
The simulator records a pending frame before each registered preference write,
then captures completion and restoration. The verifier rejects changes outside
the control and its measured dependent output. For Keyboard and External Access,
it also checks two edits delivered before either write completes. The runner
verifies the newer port draft after the first save and restores the original
port. With the service off on loopback, it rejects one read permission
save and verifies that the next successful write leaves the error visible.
It reads both permissions back before and after restoration. Synthetic account and report requests exercise the wait message without
using live accounts or sending data. Static inventory does not
establish runtime coverage. Both themes must supply runtime
evidence for every registered binding, including the expected parent before
entry and after dismissal. Text and image details share a navigation binding.
The phone runner forces the narrow workspace branch for the tablet sheet.
The [display samples](../../e2e/mobile/ios_gate/transitions.py) start before
navigation. They cover first appearance, dismissal and the interval while a
diagnostic read is pending. The [input replay](../../app/mobile/e2e/flows/ios-detail-return.mjs)
also returns from word selection through detail to history twice per theme.
The iOS clipboard and inbox fixtures set automatic sending with a single
350 ms press on the switch when needed. They check the resulting state
before proceeding. Brief simulated touches can reach the native switch
without triggering its binding under load.

The [Android runner](../../e2e/mobile/android-native.sh) uses a disposable emulator
and synthetic Compose scenes. The [pixel gate](../../app/android/README.md#android-pixel-gate)
compares frames within a run. Its [receipt verifier](../../e2e/mobile/android_ui_gate.py)
checks route and theme coverage and linked interaction tests before the minified
share probe. The mobile release gate requires this acceptance for the selected source.
Ordinary PRs run workflow tests without starting an emulator.

The [shared runner](../../e2e/runner.py) uses the same private attempt
directory and revision check for single selections and batches. Go JSON
must include successful package, parent and selected child results. Each
CLI script also needs its own passing manifest. Desktop runs a repeated
`--case` selection in one snapshot. Its owner checks native results and
publishes the final manifest after private cleanup and report generation.
The caller verifies that the exact set passed on the selected revision.
Mobile Flow receipts bind the selected device, platform, Flow file digest,
driver lockfile and Git revision. The iOS and Android image harnesses use the same virtual-device
check before the first fixture operation. The [Android image driver](../../app/mobile/e2e/android_image.py)
owns the shared format list, ADB operations and independent SQLite read.
The mobile suite checks the Android package manager and focused window before
installation. Each Android emulator Flow and foreground image run repeats the
check. An unhealthy emulator blocks execution. Cleanup still verifies device identity.
Both foreground image harnesses verify fixture readback before checking Engine storage.
Android requires a fresh receipt for the requested URI and ordered MIME types,
including when the expected result is no new history item.
Run image intake only on disposable devices. These controllers leave
clipboard and history state on the device. The shared runner checks
removal of its own local scratch directory.

The [shared entry](../../e2e/run.py) reads the native inventories and
the [suite selectors](../../e2e/scenarios.py). It dispatches
one selection to one owner. Discovery and prerequisite checks never
allocate resources or execute scenarios. Restricted selections require `--lab-ready`
before device interaction. The caller verifies permission and holds the
resource lock. The flag only records that confirmation. The
[Windows invitation driver](../../e2e/mobile-to-desktop/invite_windows.py)
also requires `UNIC_E2E_GUI=1` and excludes concurrent invitation runs
in the same desktop session. The sample map contains ordinary selections.
Real sync follows the supplied lab plan. Its narrow pairwise selection
requires one verified delivery in each direction. The iOS latency
selection checks the simulator plan and receipts in the requested order.
