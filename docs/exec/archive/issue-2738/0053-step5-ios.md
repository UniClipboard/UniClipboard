# 0053 step 5: iOS encoded image capture and safe write-back boundary

- Source baseline: `db3269e7e` on `inspect-issue-2738`.
- Approved contract: [original clipboard images](../../../contracts/original-image-contract.md).
- Scope: foreground, explicit clipboard upload, Keyboard Extension, and Shortcuts image selection; no new native write-back claim.
- Status: source changes complete; native runtime acceptance pending.

## Failure inventory

1. A received JPEG, TIFF, WebP, GIF, HEIC, or HEIF is silently decoded and written as PNG while the host reports `applied`.
2. A PNG-looking body declared as another MIME is accepted for PNG write-back.
3. A rejected image changes the pasteboard or advances the successful apply baseline.
4. A selected encoded source is converted to PNG, downgraded to File, or replaced by another offered MIME after failure.
5. Shortcuts image input loses its MIME while importing with an empty filename, or a file input changes from Files to Images.
6. `UIPasteboard.data(forPasteboardType:)` materializes an oversized image before the host's 32 MiB check.
7. Keyboard capture or receive exceeds its smaller route limit or extension memory budget.
8. A host advertises new `WriteFormats` without a native same-MIME byte-equality read-back.
9. A generic iOS build or Swift typecheck is reported as device, paste prompt, Keyboard, or Shortcuts acceptance.
10. A mixed text-and-image pasteboard is captured as text before an explicitly offered encoded image is inspected.

## Acceptance boundary

The existing Go mobile E2E proves seven-format Engine import and source-byte
export. An iOS source and build check can verify that all image selection
paths accept the four new MIME candidates and that unsupported received
images cannot enter the PNG write branch. Native pasteboard permission,
Shortcuts `IntentFile` encoding, extension Jetsam behavior, and image bytes
read back from a device remain `NOT_RUN` until an authorized native run.

## Source changes

- `IOSClipboard` and Shortcuts pass all seven canonical image MIME values to
  the shared Go capture decision. Mixed text-and-image pasteboards enter image
  selection first. An offered image error does not enter the text path.
- Received image write-back accepts only a declared, decodable PNG with PNG
  signature. Main App receipt apply, manual history restore, and Keyboard
  Extension receipt apply end with `unsupported` when the selected image is not
  PNG. No received image is decoded and re-encoded as PNG.
- Keyboard file-name extensions preserve TIFF and HEIF MIME names. Foreground,
  Keyboard, and Shortcuts `ReadFormats` and `WriteFormats` remain PNG-only until
  native route acceptance can prove their declarations.

## Verification

| Check | Command | Result |
| --- | --- | --- |
| Swift source typecheck | `xcrun swiftc -target arm64-apple-ios16.0-simulator -sdk "$(xcrun --sdk iphonesimulator --show-sdk-path)" -F app/expo/modules/unic-engine/ios/Frameworks/UnicCore.xcframework/ios-arm64_x86_64-simulator -typecheck app/expo/modules/unic-engine/ios/IOSClipboard.swift` | PASS; pre-existing generated `Mobile.objc.h` nullability warning only. |
| Shared Go image import E2E | `cd bindings && GOWORK=off TMPDIR=/private/tmp go run ./e2e/image-capture > /private/tmp/unic2738-ios-go-image-capture.json` | PASS; seven input SHA-256 values reported, JPEG selected, wrong MIME `invalid_argument`, unknown-length excess `limit_exceeded`, unsupported HEIC legacy host `unsupported`. |
| iOS dependency resolution | `cd app/expo/ios && pod install` | PASS. |
| iOS generic build | `cd app/expo && xcodebuild -quiet -workspace ios/UniClipboardUIShell.xcworkspace -scheme UniClipboardUIShell -configuration Debug -destination 'generic/platform=iOS Simulator' -derivedDataPath /private/tmp/unic2738-ios CODE_SIGNING_ALLOWED=NO build` | PASS (exit 0); the final incremental build compiled the updated source and produced `UniClipboardUIShell.app`. Xcode emitted dependency and existing Swift warnings. |
| Keyboard generic build | Same command with `-scheme UniClipboardKeyboard` | PASS (exit 0); produced `UniClipboardKeyboard.appex`. |
| Patch integrity | `git diff --check` | PASS. |
| Documentation check | `go run ./tools/docscheck` | PASS (exit 0); nine pre-existing stale architecture-page warnings remain. |

The E2E JSON receipt is `/private/tmp/unic2738-ios-go-image-capture.json`
with SHA-256 `3f9493bae42f7e1eba40748718b0e078763a39533fa429a0a6cb35686964a73e`.
The two generic build artifacts are under
`/private/tmp/unic2738-ios/Build/Products/Debug-iphonesimulator/`.

The Go E2E receipt embeds source commit `75fc4f0559fad4aacc8bb1bf176651f81ed68db9`
from its fixture. It verifies Go Engine behavior, not the iOS source changes.

## Remaining native acceptance

- `NOT_RUN`: iOS simulator or device clipboard capture and same-MIME byte
  comparison for all seven formats, including owner order and synthetic UTIs.
- `NOT_RUN`: Main App paste permission, Keyboard Extension capture and apply,
  extension memory pressure, and Shortcuts `IntentFile` source MIME behavior.
- `NOT_RUN`: device verification of failed capture baseline retention and
  received image `unsupported` receipt status.
- `UIPasteboard.data(forPasteboardType:)` still materializes the encoded image
  before the 32 MiB size check. The native memory bound is not proven here.
