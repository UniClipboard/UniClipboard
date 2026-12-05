# Apple clipboard loop prevention verification

## Failure cases

- A received application returns through Universal Clipboard or the local observer.
- An identical later user copy is discarded as an application echo.
- An uncertain write produces an automatic send or silently loses a readable snapshot.
- A competing copy is overwritten by an old ticket or automatic retry.
- Keyboard handoff or adapter restart publishes a previous application as a new copy.

## Replay

```sh
TMPDIR=/private/tmp UNIC_E2E=1 go test -race ./e2e/cli \
  -run '^TestClipboardObservationProcessesE2E$' -count=1 -v -artifacts
```

The scenario uses two service processes, a private adapter, and synthetic
native copy identities. Its `clipboard-observation.json` records dispositions
and the replay command. It checks repeated observations, distinct same-content
copies, application read-back, an uncertain write retained locally, recovery,
and the new observation baseline.

The macOS daemon scenario uses a private named pasteboard. Its `receipt.json`
records source and binary hashes, launch modes, tracked history application,
and the later same-content copy that invalidates the previous paste mark.

```sh
TMPDIR=/private/tmp UNIC_MACOS_CLIPBOARD_ARTIFACTS=/private/tmp/unic-macos-clipboard \
  go test -race -tags unic_e2e ./e2e/headless -run '^TestMacOSDaemonClipboard$' -count=1 -v
TMPDIR=/private/tmp make headless-e2e
```

The first headless run failed the source-identity checks because the desktop
implementation changed during the run. The first manifests were retained.
Both production headless cases passed after the Go sources stopped changing.

The final Go race run passed 371 tests and failed `TestRelayShortTextInlineE2E`.
The catch-up case received `DeliveryMode=live`. A single focused rerun on the
changed source reproduced the failure. Seven runs using an archive of the
unchanged base `6bab114d4` passed. The upstream fixture fix in `68dbbbe3a`
explains the intermittent result. After reconnection, event replay can admit
the receipt before the pending mailbox scan. Applying only that fixture fix
in an isolated copy of the changed Engine passed the focused test. The logs
retain the original failure and the isolated check.

## iOS build

Generate the iOS Engine framework, run Expo verification, and then create the
CocoaPods workspace. Expo prebuild can replace an earlier workspace. Build the
app and its embedded keyboard extension for the generic simulator destination.

```sh
UNIC_MOBILE_RELEASE_PLATFORM=ios ./bindings/scripts/build-mobile.sh
(cd app/expo && npm run verify)
(cd app/expo/ios && pod install)
(cd app/expo && xcodebuild -workspace ios/UniClipboardUIShell.xcworkspace \
  -scheme UniClipboardUIShell -configuration Release \
  -destination 'generic/platform=iOS Simulator' \
  -derivedDataPath /private/tmp/unic-ios-clipboard-build \
  ARCHS=arm64 CODE_SIGNING_ALLOWED=NO build)
```

The app and `UniClipboardKeyboard.appex` compiled successfully. This build
checks the Expo registration, target membership, and link with the generated
Engine framework. It does not launch a simulator.

## Physical acceptance

Use an isolated Mac and iPhone signed into the same Apple Account with Handoff
enabled. Confirm ordinary Universal Clipboard across both directions as a
positive control. Explicitly send fixture content through UniClipboard without
changing the source clipboard. Confirm the destination can paste in a real app
and the source cannot paste that test content through Universal Clipboard.
Exercise the main iOS app and keyboard extension independently.

Repeat with two distinct copy actions containing the same bytes, a competing
clipboard change during application, and adapter restart. Cover text, image,
and rich-text or file representations where the participating hosts support
them. Retain a receipt with the exact builds, OS versions, observation outcomes,
and operation counts. The process fixture does not exercise Universal Clipboard
or establish native write ownership on a physical iPhone.

```text
Docs-Verified: docs/architecture/headless.md
Docs-Verified: docs/architecture/overview.md
Docs-Verified: docs/architecture/pipeline.md
```
