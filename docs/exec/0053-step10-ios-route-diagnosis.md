# 0053 step 10: iOS Keyboard and Shortcuts route diagnosis

- Status: controlled Keyboard HEIC, Shortcuts HEIF file input, and real Photos HEIC through Shortcuts passed. The paste-alert lock case and synthetic `public.heif` clipboard conversion remain open; real Photos HEIF is untested. The first native failures and exact build identity are preserved in [step 9](0053-step9-ios-extensions.md). No production source change has passed the gate below. The [machine receipt](0053-step10-ios-route-diagnosis.json) records the later native results.
- Scope: Keyboard HEIC capture, Keyboard Engine lock release, and Shortcuts encoded-image input. The approved [original-image contract](../contracts/original-image-contract.md) remains unchanged.

## Failure inventory before implementation

1. The app or extension is installed without the intended App Group entitlement, so the tested processes use different stores or cannot open Engine.
2. A fixture publishes a custom MIME key that iOS Shortcuts does not recognize as a standard UTI; the fixture's own read-back differs from the consumer's offered type.
3. A paste permission prompt or asynchronous clipboard callback reads the previous representation, skips the new change count, or records a duplicate previous image.
4. `IOSClipboard.read` finds no usable offer, chooses the wrong MIME, sees a changed version, or returns a typed failure before staging.
5. `stageEncoded` or Engine observation rejects the selected HEIC bytes, advances a failed version, or leaves a staged lease without a matching history row.
6. Keyboard view exit does not call `stop`, the queued close cannot run before suspension, or Engine close returns without releasing the shared lock.
7. Shortcuts reports `busy` because a visible or hidden Keyboard Engine still owns the shared lock. A controlled process termination can mask this defect.
8. Shortcuts does not convert a standard HEIF clipboard offer to `IntentFile` before `perform`, or its AppIntent parameter excludes an otherwise usable file input.
9. A proposed workaround changes the selected MIME or bytes, degrades an image to File, or calls an unadvertised PNG conversion.
10. A native run passes a later retry while its first failure, source hash, installed binary, permission state, or process ownership remains unrecorded.
11. A HEIF test file exists in an app sandbox but the app does not expose its Documents directory to the iOS Files provider, so Shortcuts cannot select it.

## Acceptance gate

Use only the isolated iOS Simulator identified in the step 9 receipt. Keep its first failure artifacts. Before each capture, confirm the fixture's source and pasteboard read-back SHA-256 and record the pasteboard change count. Verify that Keyboard HEIC adds exactly one new `kind=image` row with `image/heic` and identical source, history-part, and stored-blob hashes. Switch to the system keyboard and verify that the extension's Engine lock is released without terminating its process. Then run `Get Clipboard -> Sync to Unic` with native `public.heic` and verify the same byte equality without `busy`. Compare native `public.heif` through Shortcuts' `View Content Graph` and `Get File -> Sync to Unic`; report the two entry points separately. Record `PASS`, `FAIL`, or `NOT_RUN` for each route, along with binary hashes and screenshots.

## Native observations

The read-only E2E first produced two red runs on the existing signed build. A
new valid HEIC and a new valid GIF each had equal source and fixture read-back
SHA-256 values. With the Unic keyboard visible, neither added a history row in
35 seconds. After the test selected the system keyboard, a nonblocking
`flock` probe still reported `HELD` after 10 seconds. The first HEIC receipt is
`/private/tmp/unic2738-ios-keyboard-diagnostic/run-20261207T051901867835Z/receipt.json`;
the GIF receipt is
`/private/tmp/unic2738-ios-keyboard-diagnostic/run-20261207T052148396405Z/receipt.json`.
Each run retains its first screenshots and process sample. The original failure
is not overwritten by the later controlled runs.

A temporary diagnostic build logged Keyboard view callbacks and Engine close
stages. The first signed Keyboard executable SHA-256 was
`c41b746f5e23e61c2d2c684651a9df60b68ae26b9f57a8d64e689a991e479e47`.
Installing it replaced the original App Group container. The diagnostic run
therefore used a new isolated App Group Engine database initialized by the Go
Engine host. This run does not verify the main app onboarding or database
migration path.

After the iOS paste permission prompt was explicitly allowed, a valid
30,962-byte HEIC offer produced history sequence 1 with `kind=image`,
`image/heic`, and an encoded representation. The fixture source and stored blob
both had SHA-256
`ce6f5228e0c123414425e7f46cccfd4a945e0288e93308f0b915cf921bb0bea4`.
This establishes that the Keyboard route can import that HEIC offer without
reencoding it. It does not erase the first red capture result or prove that
unattended paste permission is available.

A second temporary build added read-only lifecycle notification logging. Its
signed Keyboard executable SHA-256 was
`b1cbbe02f9301af0989091d7cc235c6bbb3578a714f78aa371314bb46941e6e8`.
The log at
`/private/tmp/unic2738-ios-keyboard-diagnostic/step10-lifecycle-notification-probe.log`
has SHA-256
`e3891bf372e0e2a1a5e15d9640601b953159496b4c10c327c7f8b7d7519fe518`.
On a normal system-keyboard switch in the Settings search field, UIKit called
`viewWillDisappear`, the queued `stop` ran, and `MobileEngine.close` succeeded
within four milliseconds. The system keyboard was visible and a separate
nonblocking `flock` probe reported `FREE`. In a separate transition while the
paste permission alert covered the Keyboard, neither the view-exit callback nor
the observed app/scene notifications appeared before the extension stopped
making progress. The lock remained held. The current evidence identifies a
permission-alert lifecycle boundary; it does not establish a safe source fix
for extension suspension without a callback.

Shortcuts' `Get Clipboard -> View Content Graph` showed an empty item for the
synthetic `public.heif` clipboard offer. Its screenshot is
`/private/tmp/unic2738-ios-keyboard-diagnostic/shortcut-content-graph-second-result.png`.
The earlier `public.heic` Shortcuts success remains valid only after controlled
Keyboard lock release. The custom MIME and native HEIF `Content` prompts happen
before `SyncContentToUnicIntent.perform()`; a failure in that conversion cannot
be attributed to the Engine importer.

The first `Select File -> Sync to Unic` control was `NOT_RUN`: the iOS file
picker showed an empty `On My iPhone` location even though the HEIF existed in
the Files app's private Documents directory. The fixture app had not exposed
its own Documents directory. The fixture now declares `UIFileSharingEnabled`
and `LSSupportsOpeningDocumentsInPlace`, as required by
[Apple's local file sharing guidance](https://developer.apple.com/documentation/fileprovider#Share-files-locally).
The signed fixture binary SHA-256 was
`86acfabab2d47bcb3081b777d927ba3e7d61f6e93f86ac021d47484b7172e638`;
its Info.plist SHA-256 was
`cd5b318fa2d197ea8ebb9ff9a07e2e71eda9184a5aaf0162c5b4dbeab9b9b1aa`.
After reinstalling this fixture, `On My iPhone` displayed its Documents
folder. Selecting `issue2738-still.heif` invoked `Sync to Unic`, which reported
local storage and no paired device. Engine history sequence 4 has `kind=image`,
`origin_kind=explicit`, `rep`, `image/heif`, and 496 bytes. The file source, part version, and stored
blob all have SHA-256
`4ab29d3bba5b9d57071be43cf83f0cc836caef29ba4519ea8bc5db52cdd10178`.
The success screenshot is
`/private/tmp/unic2738-ios-files-fixture/after-select.png` (SHA-256
`89bc76c53fcd5dc43364152fdba967863b7d19230a7598b6b59dc41c23916a86`).
This controls the AppIntent and Engine import path for HEIF file input. It
does not make `Get Clipboard` produce an `IntentFile` from `public.heif`.

A follow-up real-source control imported a 30,962-byte HEIC file into Photos
on the same isolated simulator, used Photos' Copy action, and ran a new
`Get Clipboard -> Sync to Unic` shortcut once. Shortcuts did not ask for
`Content`; the AppIntent reported local storage. The Engine history advanced
from sequence 4 to sequence 5 with `kind=image`, `origin_kind=explicit`,
`part_kind=rep`, `mime=image/heic`, and 30,962 bytes. The original Photos
source, history part, and stored blob had the same SHA-256:
`ce6f5228e0c123414425e7f46cccfd4a945e0288e93308f0b915cf921bb0bea4`.
The follow-up receipt at
`/private/tmp/unic2738-ios-real-source-20261207/receipt.json` records the
installed main executable and first-run screenshot hashes.
The clipboard offer's type order, change count, and bytes were not
independently read back; this control proves the AppIntent import result,
not the exact Photos pasteboard offer. No new paste permission choice occurred.

A decodable HEIF file generated with `heif-enc` was rejected by
`simctl addmedia` with `File type unsupported`. Photos therefore never
received that HEIF file. Real Photos HEIF `Get Clipboard` remains `NOT_RUN`;
the synthetic `public.heif` failure above is a separate result.

## Reproduce the HEIF file control

1. Build and install the `ios-clipboard` fixture on an isolated iOS Simulator
   with the committed `Info.plist`. Keep the signed fixture executable and
   `Info.plist` hashes in the run receipt.
2. Use `simctl get_app_container <device-id> <fixture-bundle-id> data` to find
   the fixture container. Copy
   [`issue2738-still.heif`](../../app/expo/e2e/fixtures/ios-clipboard/issue2738-still.heif)
   into its `Documents` directory. Require 496 bytes and SHA-256
   `4ab29d3bba5b9d57071be43cf83f0cc836caef29ba4519ea8bc5db52cdd10178`.
3. In Shortcuts, create `Select File -> Sync to Unic`. Select the file under
   `On My iPhone > Clipboard Fixture`. Record the action result and a screenshot.
4. Read the isolated App Group Engine history and stored blob. Require one new
   `kind=image` row with `origin_kind=explicit`, `part_kind=rep`,
   `mime=image/heif`, and source, part-version, and blob SHA-256 equality.

The machine receipt records the actual simulator, executable, plist, source,
history, and screenshot identities for this run. This control tests the file
entry point; use the clipboard route separately to test Shortcuts conversion.

## Verification boundary

The controlled HEIC capture used an Engine database initialized by a Go host
after diagnostic app installation replaced the prior App Group container. The
Keyboard and Shortcuts actions ran in the iOS Simulator against that shared
database. Main-app first-run setup, physical iPhone permission behavior,
Keyboard HEIF/PNG/JPEG/TIFF limit terminals, and all remaining Shortcuts image
formats are `NOT_RUN` in this step. The temporary source instrumentation was
removed after the logs were captured. No production behavior changed.
