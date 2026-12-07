# 0053 step 7: iOS Simulator native clipboard image acceptance

- Source baseline: `81bb65366471cf64136440a53f5d4d17aced7064` on `inspect-issue-2738`; the iOS source correction was uncommitted at build time. Its exact SHA-256 is in the [machine receipt](0053-step7-ios-native.json).
- Device: isolated iPhone 17 Pro, iOS 26.3 Simulator, UDID `C1E50402-B1A7-4AD2-961A-2845CE0775B7`. No physical device or pre-existing simulator was used.
- App: `app.uniclipboard.shell`, Debug simulator build. Fixture: `app.uniclipboard.e2e.clipboard`.
- Contract: [original clipboard images](../../../contracts/original-image-contract.md).

## First failures and correction

1. The first synthetic PNG pasteboard offer advertised `image/png`, but `UIPasteboard.hasImages` returned `false`. The app did not show its image read prompt. The fixture read back the original 408 bytes with the same SHA-256. `IOSClipboard.metadata` now checks explicitly advertised image MIME and image UTI values. The rebuilt app showed the paste permission prompt and imported the PNG as an image representation. The first-failure screenshot is `/private/tmp/unic2738-ios-first-failure-no-image-prompt.png` (SHA-256 in the machine receipt).
2. The first HEIC import displayed `unsupported image representation`. The installed Go simulator framework was an older binary with SHA-256 `4f58a8a31e3a0477b056629e7c569d8c08765ed84e7df6da40e964d3505023ed`. The screenshot is `/private/tmp/unic2738-ios-heic-first-failure-stale-engine.png`. Rebuilding `UnicCore.xcframework` from the current source and reinstalling the Debug app imported the same HEIC bytes. The source framework and installed signed framework have the same arm64 Mach-O UUID `9AF4E109-8E4F-3DF7-B0E3-2B0A09119EB8`.
3. The first explicit-upload menu check was covered by an iOS paste permission alert. The first attempt failed and its screenshot was retained at `/private/tmp/unic2738-ios-explicit-paste-prompt.png`. The E2E flow now handles that alert before opening the menu.
4. The first oversized-image E2E flow saw the previous invalid-container alert, so its generic alert assertion was insufficient. The revised flow dismisses the previous alert and asserts the exact `clipboard image exceeds the size limit` message. Only this revised run counts as the size-limit result.

## Native results

| Route or condition | Result | Evidence |
| --- | --- | --- |
| Main App foreground capture | PASS | Seven single-MIME synthetic offers: PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF. Each fixture read-back SHA-256 equaled the source SHA-256. Engine history rows 1–7 have `kind=image`, one `rep` part, the selected MIME, and stored bytes whose SHA-256 equals the source. |
| Main App explicit clipboard upload | PASS | A distinct PNG and HEIC entered as history rows 8 and 9 with `kind=image`, `rep` parts, their original MIME, and equal source/stored SHA-256 values. |
| Wrong container | PASS | PNG bytes advertised as `image/webp` produced `invalid clipboard image representation`; the read prompt remained. History count and maximum sequence stayed at 9. No fallback representation or File row appeared. |
| Oversized representation | PASS | A synthetic 33,554,433-byte `image/png` offer produced `clipboard image exceeds the size limit`; the read prompt remained. History count and maximum sequence stayed at 9. |
| Keyboard Extension | NOT_RUN | The disposable Debug build used `CODE_SIGNING_ALLOWED=NO`. Its installed app has no App Group entitlement, so the extension cannot share the App Group Engine state needed for a meaningful capture check. |
| Shortcuts / AppIntent | NOT_RUN | No signed App Group build or configured Simulator Shortcuts workflow was exercised. The main-app result does not establish `IntentFile` behavior. |
| Non-PNG receive and history apply | NOT_RUN | No second receiving Engine or native history-restore flow was exercised in this simulator run. The source-level `unsupported` boundary remains unclaimed as native acceptance. |
| Engine export API from Simulator history | NOT_RUN | The native check read the committed representation bytes from SQLite and its blob store. It did not invoke the Engine export API. The earlier Go E2E export result does not establish this Simulator route. |
| Extension memory limit and real cross-app owner ordering | NOT_RUN | The fixture offered one synthetic representation at a time. It did not measure extension memory or test third-party pasteboard owners. |

The Engine database stores image kind and representation MIME. It does not store an independent Images/Files policy column. The Images policy is inferred from the contract mapping for a representation image; the native receipt directly proves the kind and stored bytes. The seven-case script's Maestro assertion alone is not counted as proof: each case also required a new Engine sequence and an exact byte comparison.

The iOS host calls `UIPasteboard.data(forPasteboardType:)` before applying the 32 MiB capture limit. The oversized case proves a terminal result and unchanged history. It does not prove a 32 MiB peak memory bound.

## Reproduction and artifacts

The repository fixture records the pasteboard's advertised types, `hasImages`, change count, source SHA-256, and pasteboard read-back SHA-256. Run the main-app E2E on a fresh isolated simulator with the current Debug app, rebuilt Go framework, fixture, and Metro server:

```sh
python3 app/expo/e2e/issue2738-ios-original-image.py \
  --device C1E50402-B1A7-4AD2-961A-2845CE0775B7 \
  --output /private/tmp/unic2738-ios-native-repeat
```

The script creates a JSON receipt, Maestro output, and per-case screenshots in the output directory. The accepted run used the same script with `--skip png,heic` after those first two formats had been verified manually. Its five-case raw receipt is `/private/tmp/unic2738-ios-native-six/receipt.json`. The combined nine-case machine receipt is [0053-step7-ios-native.json](0053-step7-ios-native.json); it includes every source and stored hash, binary identity, failure, and route status. The Debug app's main dynamic library SHA-256 is recorded there. The Release build was stopped during concurrent host load before it produced an app; no Release result is claimed.
