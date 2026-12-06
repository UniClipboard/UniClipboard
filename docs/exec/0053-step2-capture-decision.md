# 0053 step 2: clipboard image capture decision receipt

- Source: `75fc4f0559fad4aacc8bb1bf176651f81ed68db9` on branch `inspect-issue-2738`.
- Scope: capture selection and encoded-container validation only. Engine format expansion, peer v2, received apply, and plugin changes remain outside this step.
- Status: capture implementation and nonvisual build checks complete. Real cross-application and device acceptance has not run.

## Failure inventory recorded before implementation

1. A fixed format priority ignores the clipboard owner's offered order.
2. An unordered offer source produces different choices across runs.
3. Duplicate aliases for one MIME select a later instance.
4. An oversized or invalid chosen representation falls through to another encoding.
5. An unsupported encoded image falls through to a bitmap-derived PNG or file.
6. A declared MIME disagrees with the encoded container, or HEIC and HEIF brands are confused.
7. A failed import advances the observation baseline or repeatedly rereads the same failed version.
8. An unknown-length stream exceeds its limit without stopping at the first byte beyond the cap.
9. Android foreground, overlay, or Shizuku reads only the first advertised MIME.
10. iOS foreground, keyboard, or Shortcuts silently resizes or re-encodes an offered image.
11. The clipboard changes while its bytes are read, pairing old metadata with new content.
12. A copied image file changes from Files policy to Images policy without user action.
13. A failed or cancelled import leaves a staged file, descriptor, or lease.
14. Host capability declarations claim a native format without encoded read-back evidence.

## Verification status

| Layer | Result | Repeatable evidence |
| --- | --- | --- |
| Shared decision and container validation | PASS, isolated | `TMPDIR=/private/tmp go test -race ./internal/imagecapture ./internal/nativeboard ./internal/clipboardintegration`: 30 tests passed. Strict changed-code lint on shared and macOS packages: zero issues. This does not prove every native clipboard route. |
| Mobile Engine image import | PASS, nonvisual E2E | `cd bindings && GOWORK=off TMPDIR=/private/tmp go run ./e2e/image-capture` produced [the machine-readable receipt](0053-step2-capture-decision.json). PNG, JPEG, and TIFF remained image parts and export SHA-256 matched source. Wrong MIME, unknown-length over-limit input, and HEIC-only input produced `invalid_argument`, `limit_exceeded`, and `unsupported`, respectively. |
| macOS named-pasteboard capture | PASS, native fixture | `TMPDIR=/private/tmp go test -race ./internal/nativeboard ./internal/clipboardintegration`: 11 tests passed. The named-pasteboard fixture selected JPEG before PNG and preserved the selected bytes. JPEG fixture SHA-256: `ac06cc467dadb59c37582d0a004592b901f075ad7999f1b216c68b725c73d930`; PNG fixture SHA-256: `7fbe3086e4c6aa8998c0d51c7c89622b00b712b7344393e38e38befe67acb456`. Cross-application capture remains untested. |
| Windows and Linux compilation | PASS, build only | `GOOS=windows GOARCH=amd64 go build ./...` and `GOOS=linux GOARCH=amd64 go build ./...` passed. Windows changed-code strict lint passed. Linux strict lint retains the unrelated existing `internal/nativeboard/source_linux.go:80` `gocognit` finding. |
| Android native compilation | PASS, build only | The Android AAR build passed for arm64 and amd64; its SHA-256 is `e843a1c08e1b4a4024b1b9de2237ff5b6c9f01100748ef618c1dda7f78704d33`. `cd app/expo/android && ./gradlew :unic-engine:compileDebugKotlin --console=plain` passed. This does not prove device behavior. |
| iOS native compilation | PASS, build only | The iOS XCFramework build and `swiftc -typecheck` of `IOSClipboard.swift` passed. `pod install` passed. Initial `xcodebuild` failed because the ignored generated `UnicAppIntents.swift` copy predated the new `unsupported` status; the source file already contained the case. After refreshing that generated copy, `xcodebuild -quiet -workspace ios/UniClipboardUIShell.xcworkspace -scheme UniClipboardUIShell -configuration Debug -destination 'generic/platform=iOS Simulator' -derivedDataPath /private/tmp/unic2738-ios CODE_SIGNING_ALLOWED=NO build` passed. The app executable SHA-256 is `e1d26a095b7f927bdcd66ffec631f27dcd3a4ffb943fe3c62f58aeb7e60a28ae`. No simulator was launched. |
| Expo JavaScript bundle | PASS, JS only | Initial `npm run verify` failed because `typescript` was absent. `npm ci` installed the locked dependencies. With Node 22.23.4, `npm run verify` passed and wrote `app/expo/dist/verification/report.json` (SHA-256 `0b798beebf4c6c2a178008ab1ed9dfbd2e92eea263d1265cfe727e59762b525a`). |
| Documentation | PASS | `go run ./tools/docscheck` passed with nine pre-existing stale-page warnings. `git diff --check` passed. |
| Real Windows/Linux, Android, and iOS clipboard E2E | NOT RUN | No Windows VM, Linux desktop session, Android emulator/device, or iOS simulator/device was started. Third-party macOS cross-application copy was not exercised. |

## Open limits

- The Wayland dependency reads an offered pipe with unbounded `io.ReadAll` before the host can check the representation limit. The existing image route remains available; it cannot claim bounded pre-read memory.
- Windows bitmap-derived PNG has a preflight/read race. The derived outcome has no user-visible label yet.
- iOS `UIPasteboard.data(forPasteboardType:)` materializes Data before the host checks its route limit; the iOS native memory bound is not established.
- A structurally truncated TIFF with a valid header and legal EOF may pass the current header-level TIFF validation. Native provider MIME synthesis and owner order still require platform evidence.
- WebP, GIF, HEIC, and HEIF are recognized candidates. The current Engine does not admit them as image representations. They return `unsupported` without conversion or file fallback. Peer `original_images_v2`, received native write-back, and external-channel projection remain later steps.

## Artifact identity

The shared package source SHA-256 is `35362fbd41884ef7f373520704de364c05d5a2df354c9752092b68643d690509`.
The prewritten isolated check SHA-256 is `880d0e3697137215d27e30046af0c9bad173cf9c43fd90e17dd70583e021d316`.
The mobile binding source SHA-256 is `ee4fdda820fdd9778253ad8fd77b7f3e0dcd88f6dd94f2b7b8722ea1ef47b03d`.
The mobile E2E source SHA-256 is `3ae9a91fcbf106f135a98ed0d03075c4fc5c3fe98725e239504888a5856b058d`.
The machine-readable E2E receipt SHA-256 is `23dcdbe1240dfbe499129ee2aa8ed6d25d065a39616af61f850e56cc790f0c30`.

Docs-Verified: docs/architecture/pipeline.md
