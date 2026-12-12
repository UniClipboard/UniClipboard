# Peer sync compatibility execution receipt

## Scope

The working tree was based on `50c79114cec1339b3da2e8192f5f32ce1a1a5522`. Local acceptance used macOS arm64, Go 1.27.4, and Node 22.23.4. The two-daemon test records the input tree digest and hashes of the three executables. It assigns test product versions `0.0.100`, `0.0.101`, and `0.0.102` and builds the final executable with a Go overlay that raises the compatibility version to `2`.

## Verified behavior

| Verification | Result |
|---|---|
| Engine peer-session E2E | PASS. Approval gates the report. Tests cover live and cached observations, offline restart, valid versionless and malformed reports, legacy negotiation, clipboard transfer after malformed reports, supersession, and unpairing. An independent verifier repeated the affected Engine E2E. |
| Production headless E2E | PASS. Distinct product versions with the same sync version match. A local upgrade while the paired device is offline shows a cached CLI reminder. Two running processes at different sync versions report both update directions. After both upgrade and reconnect, the reminders clear and clipboard content syncs. The existing broad headless scenario also passed. |
| Local service and Desktop | PASS for service privacy and projection tests, Desktop compilation, and localization checks. |
| Mobile binding and Expo | PASS for TypeScript, Expo bundle verification, and Android/iOS production binding builds. The release candidate extractor found version `1` in the actual AAR libraries and XCFramework binaries. |
| Release evidence | PASS for Darwin arm64 CLI archive smoke and loopback mobile release fixtures. The CLI target manifest derives version `1` from the unpacked `unicd`. The fixture covers extraction into Android and iOS candidate receipts. The locally built unsigned Android arm64 APK and iOS arm64 app both contained sync compatibility version `1` with product version `3.6.0` and build `241`. |

## Reproduction

Run from the repository root. Use the pinned Node from `app/expo/.nvmrc` and the release tool dependencies in `tools/release/requirements.txt`.

```sh
TMPDIR=/private/tmp go test -race ./engine -run '^TestPeerDeviceInfoE2E' -count=1 -v
TMPDIR=/private/tmp UNIC_HEADLESS_E2E=1 UNIC_HEADLESS_ARTIFACTS=/private/tmp/unic-0061 \
  go test -race ./e2e/headless -run '^TestProduction(Headless|SyncCompatibility)$' -count=1 -v
TMPDIR=/private/tmp CGO_ENABLED=0 go run ./tools/package -product cli -output /private/tmp/unic-0061-cli
python3 -B tools/release/release.py smoke --directory /private/tmp/unic-0061-cli
python3 -B e2e/release/mobile_delivery_test.py --output /private/tmp/unic-0061-mobile-release
(cd app/expo && npm ci && npm run type-check && npm run verify)
TMPDIR=/private/tmp UNIC_MOBILE_VARIANT=production UNIC_MOBILE_RELEASE_PLATFORM=ios \
  ./bindings/scripts/build-mobile.sh
TMPDIR=/private/tmp UNIC_MOBILE_VARIANT=production UNIC_MOBILE_RELEASE_PLATFORM=android \
  UNIC_ANDROID_ABI_TARGETS=android/arm64,android/arm,android/amd64 ./bindings/scripts/build-mobile.sh
go run ./tools/docscheck
```

The headless output includes `peer-sync-compatibility/manifest.json`, `builds.json`, and `SHA256SUMS`. The manifest records the digest of `builds.json`. The generated CLI target manifest and mobile fixture receipt record artifact identity separately from channel availability.

To reproduce the unsigned mobile builds, first build the production bindings above. Run the following from `app/expo` using the release workflow toolchains.

```sh
export UNIC_MOBILE_VARIANT=production UNIC_MOBILE_RELEASE_PLATFORM=android
npx expo prebuild --platform android --no-install
(cd android && ./gradlew --build-cache :app:assembleRelease -PreactNativeArchitectures=arm64-v8a -PunicAbiFilters=arm64-v8a)
export UNIC_MOBILE_RELEASE_PLATFORM=ios UNIC_PYTHON="$(command -v python3)"
npx expo prebuild --platform ios --no-install
(cd ios && pod install)
xcodebuild -workspace ios/UniClipboard.xcworkspace -scheme UniClipboard -configuration Release \
  -destination 'generic/platform=iOS' -derivedDataPath /private/tmp/unic-0061-ios -jobs 4 \
  CODE_SIGNING_ALLOWED=NO COMPILER_INDEX_STORE_ENABLE=NO SWIFT_ENABLE_BATCH_MODE=NO
```

## First failures and corrections

- The baseline Engine E2E failed because trusted peer results had no compatibility projection. The first implementation run also exposed a test fixture that changed both persisted loopback endpoints during restart. The corrected fixture reuses the endpoints and passed.
- The first migration regression found that a raw column addition failed the existing idempotent migration fixture. The implementation now uses the store's column existence helper. Schema fingerprint and migration checks passed.
- The first local service run found that the JSON privacy allowlist did not yet include the new projection. The allowlist now covers the result and its exact keys. The focused independent rerun and package suite passed.
- The first broad headless run detected concurrent edits to the input tree. The stable-tree replay passed. The first release fixture run lacked the pinned `boto3` dependency. The fixture passed in an isolated Python environment with the release requirements installed.
- The first unsigned iOS build hit an Xcode 27.0 beta Swift driver diagnostic. A constrained retry reached the Expo config phase, which selected a Python without `tomllib`. The build passed with four jobs, Swift batch mode disabled, and `UNIC_PYTHON` set to the release tool environment.

## Remaining acceptance

Desktop and mobile native device-page interaction, Windows and Linux device-host execution, actual Desktop-to-Mobile pairing with release packages, signing, and channel availability require separate acceptance. Use two isolated profiles and packages with known compatibility versions. Confirm the directional reminder and cached confirmation time on the device list and details. Upgrade the older device and confirm that the reminder clears after reconnect.

## Architecture verification

The affected paragraphs were checked against the working-tree implementation. Carry the following trailers in the implementation commit and PR description.

```text
Docs-Verified: docs/architecture/desktop-runtime.md
Docs-Verified: docs/architecture/headless.md
Docs-Verified: docs/architecture/identity-and-trust.md
Docs-Verified: docs/architecture/releases.md
```
