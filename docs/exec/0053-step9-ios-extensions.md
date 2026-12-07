# 0053 step 9: iOS Simulator Keyboard and Shortcuts acceptance

- Date: 2026-12-07.
- Source worktree: `inspect-issue-2738`; the source HEAD at the start of this run was `39dfc2647d32d10525b39dc3c1e4c3df04599dc4`. The signed binary hashes below, rather than a later HEAD, identify the tested build.
- Isolated device: `Unic 2738 iOS Native 20261207`, iOS 26.3 Simulator, UDID `C1E50402-B1A7-4AD2-961A-2845CE0775B7`. This run reused the isolated Simulator from the earlier issue #2738 acceptance. No physical device or unrelated Simulator was used.
- App: `app.uniclipboard.shell`; fixture: `app.uniclipboard.e2e.clipboard`. The Debug Simulator app was rebuilt, then the main app, Keyboard, and Share extension were re-signed with the App Group entitlement `group.app.uniclipboard.shell.incoming-share` for this isolated device.
- Machine receipt: [0053-step9-ios-extensions.json](0053-step9-ios-extensions.json). The earlier main-app acceptance remains in [step 7](0053-step7-ios-native.md).

After native acceptance, `npm run verify` passed and wrote `app/expo/dist/verification/report.json` with `status=passed` and SHA-256 `05a07bf154d232ad899686ff87da09e83f51e92457286c38ca4cdbb92b1ab97e`. This checks the JS/TS bundle and generated project integration; the native results below come from the Simulator run.

## Native results

| Route or condition | Result | Evidence and limit |
| --- | --- | --- |
| Keyboard Extension installation and Full Access | PASS | The Unic keyboard appeared in the system keyboard switcher, displayed its own history UI, and obtained pasteboard permission. The extension shared the App Group Engine store. |
| Keyboard GIF and WebP capture | PASS | Synthetic single-representation `image/gif` and `image/webp` offers created Engine sequences 10 and 11. Each row has `kind=image`, `rep`, the source MIME, and stored bytes with the source SHA-256. |
| Keyboard HEIC capture | FAIL | Both `image/heic` and `public.heic` had matching source and fixture pasteboard read-back SHA-256, but neither produced a HEIC history row. The first failure is preserved. Sequence 12 was a duplicate prior WebP, not HEIC. The precise failure stage is not logged. |
| Keyboard HEIF, PNG, JPEG, TIFF and error terminals | NOT_RUN | No native result for these cases in this extension run. |
| Shortcuts `Get Clipboard -> Sync to Unic`, native `public.heic` | PASS after controlled lock release | Shortcuts resolved `IntentFile`, invoked the AppIntent, and stored sequence 13 as `kind=image`, `image/heic`, 496 bytes. The actual blob SHA-256 equals the source. The dialog reported local storage and no paired device. This does not establish success while another Engine owner remains active. |
| Shortcuts while Keyboard Engine lock was held | FAIL | The first native `public.heic` execution reported `Unic is busy` and left history at sequence 12. The isolated keyboard process held `unic.lock` after switching to the system keyboard. Terminating that isolated process released the lock; the next execution produced sequence 13. |
| Shortcuts custom MIME `image/heic`, custom MIME `image/png`, native UTI `public.heif` | FAIL | Each fixture read back the original bytes. Shortcuts presented a `Content` value prompt instead of delivering an `IntentFile` to the AppIntent. No history row was added. `public.heif` failure is preserved separately. |
| Shortcuts GIF, WebP, PNG/JPEG/TIFF native UTI; wrong container and oversized input | NOT_RUN | No AppIntent result or terminal result was verified for these cases. |
| Non-PNG receive/history apply, Engine export and memory ceiling | NOT_RUN | This run did not exercise these paths. |

## Failure diagnosis

The fixture uses `UIPasteboard.general.setItems` with exactly one requested representation. For `public.heic` and `public.heif`, `UIPasteboard.hasImages` returned `false` although the native UTI and exact bytes were present. The app's `IOSClipboard.metadata` also checks advertised image UTI and MIME values. The successful Keyboard GIF/WebP and Shortcuts HEIC runs prove only those specific inputs and routes.

The first Shortcuts `public.heic` run reached the AppIntent and reported `busy`. A non-blocking file-lock probe returned `LOCK_HELD`, and `lsof` attributed `unic.lock` to the isolated Keyboard extension process. Switching to the system keyboard did not release the lock. `KeyboardViewController.viewWillDisappear` calls `engineSession.stop()`, which queues `closeOwnedEngine()` asynchronously. A two-hour Simulator log search found no `Keyboard Engine released` or `Engine release unconfirmed` entry. The evidence locates the lock-retention symptom at the keyboard exit/queued-close boundary; it does not prove whether the lifecycle callback or the queued close failed. Terminating only the isolated keyboard process made the lock probe return `LOCK_FREE` and allowed the next Shortcuts HEIC run to save the source bytes.

The `Content` prompt for `image/heic`, `image/png`, and `public.heif` occurs before `SyncContentToUnicIntent.perform()`. The `public.heic` control proves that the workflow and AppIntent registration can resolve an image input. The Simulator/Shortcuts type conversion for the failing offers remains unverified; changing the AppIntent's Engine import cannot correct a value that Shortcuts never supplies.

The Keyboard HEIC capture failure remains unresolved. `KeyboardEngineSession.captureSystemClipboardIfNeeded()` calls `IOSClipboard.read()` and `IOSClipboard.stageEncoded()`. Its catch block records the failed clipboard version without logging the stage or error. There is no evidence that HEIC reached Engine validation in this route. The main app accepted the same 496-byte HEIC fixture in step 7, so a shared Go container rejection is not established.

## Reproduction

Use the isolated Simulator UDID above. Rebuild the Go iOS framework, run `pod install`, and build the Debug Simulator app. Sign the main app and extensions with the App Group entitlement. Install the app and the repository `app/expo/e2e/fixtures/ios-clipboard` fixture. Enable the Unic keyboard with Full Access in iOS Settings. Open the fixture's temporary text field, switch to Unic, and inject each fixture using `simctl launch ... -clipboardImageBase64 <base64> -clipboardImageType <type>`. Confirm the fixture's `Documents/clipboard-image-receipt.json` source and read-back hashes before each observation.

For Shortcuts, create exactly `Get Clipboard -> Sync to Unic`; connect the first action's clipboard output to the second action's `Content` parameter. Inject `public.heic` from the fixture, run the workflow, and retain the first `busy` screenshot. Check the isolated App Group `unic.lock`. Terminate only that device's Keyboard extension process, check `LOCK_FREE`, and run the same workflow again. Compare the fixture source with `clip_item_parts` and `history/<blob>/data` for sequence 13. Inject `public.heif` and retain the first `Content` prompt screenshot. The machine receipt records all hashes and artifact paths.
