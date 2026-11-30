# Peer device information execution receipt

## Scope

The tested implementation is `796360609e8ea50c9094e56ec1a5b9e78bd6737b`. The acceptance host ran macOS 27.0 on arm64 with Go 1.27.4. The old production `unic` and `unicd` came from `a0d2cb437`, before the implementation of peer device information. All processes used isolated profiles. Pairing code tests used a local rendezvous service.

The [device contract](../contracts/device-contract.md#peer-device-information) defines storage, trust, and public visibility. The [peer-session contract](../contracts/sync-backend-contract.md#peer-device-information) defines negotiation and framing.

## Automated results

| Verification | Result and evidence |
|---|---|
| Repository race suite | PASS. `TMPDIR=/private/tmp go test -race ./...` exited zero. |
| Engine peer-session E2E | PASS. Dual approval, bounded report exchange, no revision change, device events, legacy negotiation, unknown values, duplicate and malformed reports, persistence, and rejection of late calls after supersession or revocation. |
| CLI and local HTTP | PASS. The `peer-device-information` case used six-digit pairing, read both lists after approval, restarted with a peer offline, and removed the pair. `TestExternalChannelPairing` confirmed that the local HTTP status and CLI omit the field for external channels. |
| Production ticket and version upgrade | PASS. An old/new pair connected with an absent report. Replacing the old daemon under the same profile and device ID populated both records. The owner-socket HTTP response and CLI agreed. A local restart retained the offline report. Whole-device removal survived restart. The ticket and daemon logs omitted device information. The replay records binary SHA-256 and sanitized observations. |
| Production headless acceptance | PASS. `make headless-e2e` exercised the UI-free production binaries and the separate directory-backed adapter process. The run retained its `manifest.json`. |
| Desktop software rendering | PASS. `peer-device-info` exercised the production binding against two isolated daemons and a controlled metadata matrix. Ten assertions and seven screenshots covered local, paired, pending, unknown, and external devices in both schemes. Run ID `20261129T163657Z-441bc64c`. |
| Desktop localization | PASS. `i18n` produced 21 assertions and 40 screenshots across five languages. Run ID `20261129T163657Z-ac3d81af`. |
| Builds | PASS. The production Go Desktop and headless binaries built. The mobile Go binding built and its tests passed. Expo verification passed TypeScript, prebuild, and both platform bundles. Swift syntax parsing passed for the iOS host and keyboard extension. |
| Documentation | PASS. `docscheck` verified the updated architecture page against the implementation revision. Eight earlier staleness warnings remain on other pages. |

The desktop run directories contain `manifest.json` and `SHA256SUMS`. Both manifests record an unchanged source snapshot during execution. The device-information manifest hashes match all 57 files in the implementation commit. The synthetic form factors and OS combinations in the Desktop matrix exercise rendering. The real Desktop pair used two host-native `unicd` processes.

## Reproduction

Run from the repository root. On macOS, use `TMPDIR=/private/tmp` for the Go race tests and the process fixtures.

```sh
TMPDIR=/private/tmp go test -race ./...
TMPDIR=/private/tmp make headless-e2e
TMPDIR=/private/tmp go test -race ./engine -run '^TestPeerDeviceInfoE2E' -count=1 -v
TMPDIR=/private/tmp UNIC_E2E=1 go test -race ./e2e/cli \
  -run '^(TestCLI|TestExternalChannelPairing)$/^(peer-device-information|pair-external-channel)$' -count=1 -v
TMPDIR=/private/tmp make desktop-e2e CASE=peer-device-info
TMPDIR=/private/tmp make desktop-e2e CASE=i18n
go build -o /private/tmp/unic-0041-desktop ./app/desktop/cmd/unic-desktop
(cd bindings && GOWORK=off go build ./... && TMPDIR=/private/tmp GOWORK=off go test ./...)
(cd app/expo && npm ci && npm run verify)
go run ./tools/docscheck
```

For the production upgrade replay, build `unic` and `unicd` at `a0d2cb437` and at the implementation revision. Supply the directories as the first two arguments to the retained `replay.py` artifact. Supply a new JSON receipt path as the third argument. The replay prepares and removes its own isolated daemon profiles.

## First failures and corrections

- The initial old-source race run used the default macOS temporary directory. Socket paths exceeded the Unix socket limit. The canonical-path guard also rejected the `/var` alias. The two affected test classes passed in a focused old-source replay with `/private/tmp`.
- An old-source CLI clipboard run used production binaries with a directory-clipboard fixture. Pairing passed and the fixture did not deliver clipboard contents. Rebuilding the old binaries with `unic_e2e` made that fixture pass. The new six-digit case reached approval on the old fixture build and failed at the intended metadata assertion.
- The independent verifier's environment rejected the local TCP bind in the first Engine run. Its first Desktop commands generated no case result. The Desktop runner removed the first private logs, so the precise no-result cause is unavailable. Both Desktop cases passed one independent retry on the same source and passed the final local runs. The Engine cases passed locally with loopback available.
- The independent code audit found a recognizable `device_info` frame with truncated JSON would disconnect the session. The final receiver skips this frame when the length-delimited packet is complete and its type is readable. The final Engine E2E places a valid report after the malformed report and verifies reception and clipboard transfer. Generic framing failures retain the existing disconnect and recovery behavior.

## Mobile simulator follow-up

Native Release test builds at `c430d8ba1b9ed5ab0745bf8e3a82f551087e93b6` passed the device-list and detail flows on an iPhone 17 Pro simulator (iOS 26.3) and a Pixel 8 emulator (Android 14). Both builds used disposable Engine profiles seeded with three trusted devices and one pending device. The screenshots show a local avatar, an avatar and category badge for each trusted device, and a pending avatar without a category badge or OS. Each detail view reuses its row avatar. The fixture exercises native rendering through Engine state. It does not establish a peer session.

## Remaining acceptance

Native Desktop window rendering and user visual approval, Windows and Linux device-host runs, mobile pairing between devices, and iOS keyboard-extension runtime pairing were NOT_RUN.
