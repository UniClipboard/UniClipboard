# Mobile build and delivery contract

> Follow the [release contract](release-contract.md#publication-authority) and [release workflow](../architecture/releases.md).
> Pin product, version, build and source. Reuse only the verified bytes from the original run.
> Check production availability at the destination. A simulator run proves no Store upload.

| Task | Rules |
|---|---|
| Native variants, Android packaging and signing | [Mobile candidates](#mobile-candidates) |
| iOS signing and TestFlight | [Runner selection](#ios-signing-and-runner-selection) · [Upload and retry](#testflight-upload-and-retry) · [Distribution](#testflight-processing-and-distribution) |
| App Store Connect and `ios/stable` | [Changelog limits](#app-store-promotion) · [Release notes and review](#release-notes-and-review) · [Live verification](#live-verification-and-promotion) · [Promotion retries](#promotion-retries) |
| Build caches, app IDs and in-place upgrades | [Build and upgrade checks](#build-and-upgrade-checks) |
| F-Droid metadata | [F-Droid submission](#f-droid-submission) |

## Mobile candidates

Mobile development builds use the `.dev` application IDs and the same colorful
cat icon on Android and iOS. Android also supplies adaptive and monochrome
layers. Production builds use the IDs from `release/products.toml` and the
black and white icon in each platform’s production asset catalog.

[Mobile build and acceptance](../../.github/workflows/check-mobile.yml) runs
for each ten-PR batch, the daily fallback, weekly and on manual dispatch.
iOS and Android releases each run only their own native build, preflight
collection and tests. Combined mobile releases run both platforms and the
HarmonyOS invitation preparation check. An independent HarmonyOS release
uses that preparation check alone. Release packaging skips the separate
mobile Engine job. The full workflow verifies mobile
bindings, the Engine boundary and the native mobile builds. iOS runs the [pixel gate](../../app/ios/README.md#iphone-pixel-gate)
on roots, settings and registered direct presentations in both appearances
before its native Simulator suite. The iOS job checks the completed suite
receipt against the light and dark reports and the clean build and test source.
The release gate requires the resulting `ios_pixels` commit in the verification
record whenever the selected products include iOS. A successful Android
job alone cannot authorize an iOS or combined mobile release.

Android builds directly in `app/android` and archives the
minified Dev APK, debug APK, instrumentation APK and source receipt together.
Dev uses the Android version name and build number in `release/products.toml`
with a separate application ID and development signature. Lab keeps its fixture version.
After checking the digest and source revision, the emulator job runs Compose
instrumentation and requires the [pixel gate receipt](../../e2e/mobile/android_ui_gate.py)
before it installs the minified build and checks a synthetic share
through the UI. The old demo video and live paired-device scenarios require
separate coverage. See [mobile cases](../../e2e/CASES.md).

On protected upstream `main`, set `UNIC_MACBOOK_IOS=on` after verifying
both disposable guests for iOS Simulator acceptance. Scheduled and manual
`check-mobile.yml` runs and push, scheduled and manual `batch-checks.yml` runs
request `unic-mac-<run_id>-<run_attempt>-iosbuild` for the build and
`unic-mac-<run_id>-<run_attempt>-iostest` for the native test. The controller
must verify the caller, job, attempt and source. Both guests need Xcode 27.2
at `/Applications/Xcode_27.2.app`. Verify that the test guest boots iPhone 18 Pro
with the iOS 27.2 runtime before enabling the switch. Put Homebrew SQLite
first on the test guest's PATH. The macOS 26 system CLI can fail with
`SQLITE_CANTOPEN` when opening a WAL database read-only without its sidecar files.

The iOS build compiles the [native project](../../app/ios/Unic.xcodeproj) with
the Go XCFramework. Export uses the manifest version, build number,
production icon, App Groups and Keychain group. The simulator uses the
development identity. Android builds its checked-in project with Gradle.

The iOS live suite gives XCTest runner preparation seven minutes for the cold
build, connection and health check. The emulator runs on a separate runner
from Gradle. The Engine boundary, bindings tests and three binding scenarios
also consume a separate Linux build.

The **Android release** workflow builds one production APK per target declared
by the selected source. The current targets are `arm64-v8a`, `armeabi-v7a`
and `x86_64`. The Go binding includes `android/amd64` once when either the
`x86_64` APK or the Play bundle is selected. Each APK is zipaligned and
signed using the existing `ANDROID_UPLOAD_KEYSTORE` and the
[public v3 lineage](../../release/android-signing-lineage.b64) exported from
builds 272 and 273. The build pins the decoded proof digest, uses
`--rotation-min-sdk-version 28` and compares the embedded certificates and
capabilities against that proof for every ABI. The legacy certificate retains
installed-data access with rollback disabled. No old private key is needed.
The workflow rejects React Native, Hermes and Android JS bundles in either
format. It checks each APK's single ABI, `libgojni.so`,
identity and signature lineage. ARM64 retains `candidate.json` for F-Droid.
The other APKs use `armv7-candidate.json` and `x86_64-candidate.json`.
When a release includes the additional x86_64 APK, publication and promotion
receipts record all candidate file digests in `apk_candidate_sha256`. They omit
the ARM-only `candidate_sha256` field so older tools reject the receipt before
changing a channel. ARM-only releases keep their original receipt format.
Before delivery or Play upload, a separate job with read-only access checks the
signed x86_64 candidate against pinned prior APKs. The artifact omits local
v4 `.idsig` sidecars. The upgrade driver uses `adb install --no-incremental`
for both APKs and verifies full installation to match direct downloads.
Two 4 KiB emulators verify
history and device-name retention from builds 272 and 273. The 16 KiB case
replaces build 273 without starting its incompatible native library, then
saves and reloads a synthetic item. All cases verify the installed package
hashes, increasing version code, unchanged UID and original install time.
See [upgrade replay](../../app/android/README.md#直装-apk-覆盖升级).
Every Android publication builds a dual-ABI (`arm64-v8a,x86_64`) Google Play AAB
validated with `bundletool`. Gradle uses `-PunicChannel=play` and the explicit
ABI pair. The verifier rejects `REQUEST_INSTALL_PACKAGES`. Google Play manages
updates. The direct APK uses `-PunicChannel=direct` and one ABI per build.
The direct build checks for updates in Settings → About and, by default,
once per UTC day when the app enters the foreground. It imports the released
Android client's update preferences once. Opting into alpha requires
confirmation and triggers a check. Returning to stable never downgrades an
installed build. The [controller](../../app/android/src/main/java/UpdateController.kt)
selects the device ABI and passes the feed's SHA-256 to the Android host
for both direct and GitHub downloads. Only the direct release declares
APK installation permission. Android handles installation and consent.
Dev supports manual checks only. Play and F-Droid own their updates.

When
`publish` is enabled, a separate `Production` delivery job stages an immutable
GitHub Release (`android/v<version>-build.<build>`, prerelease for `alpha`),
uploads each APK and its candidate receipt to R2 with create-only conditional writes
under `artifacts/android/<version>/build.<build>/`, and registers all APKs in one
numbered FlareRelease build. Promotion to `android/alpha` or `android/stable`
checks the complete public APK list against the candidates, including each ABI,
filename, download URL and SHA-256. GitHub Releases lists the same APKs and checksums.
The website lists the Stable APKs. All APKs require Android 10 (API 29) or later.
For both `alpha` and `stable`, `publish=true` also sends the signed AAB to
Google Play internal testing. The Play job verifies the candidate archive
independently of APK delivery. After upload, a separate job promotes that
exact package and version code from `internal` to the closed `alpha` track.
The promotion job reads the AAB's source revision and version. It uses the
matching Fastlane notes for en-US and zh-CN or generates them from the
numbered Android changelogs with the shared 500-character F-Droid formatter.
Missing or invalid notes block promotion. Store listings and images stay unchanged.
Both jobs report failures. Retry a failed promotion without uploading the
bundle again. Finish the initial closed track setup in Play Console before
automatic promotion. Google may require review before testers receive the
release. Promote to production manually in Play Console. The CI service
account only needs app read access and permission to release to testing tracks.

With `publish=false`, `publish_play=true` builds and publishes only to internal
testing. With both publication flags off, `build_aab=true` adds the signed
bundle to the build artifacts without uploading it to Play.

Direct and F-Droid APKs compress native libraries. Play uses uncompressed
native libraries. The Go binding targets API 29 and uses Android RELR tags.
Android 10 ignores standard DT_RELR entries and can crash when loading the
library. The binding build rejects those entries and checks 16 KiB ELF
alignment. APK signing checks 16 KiB ZIP alignment. Android uses the native scanner. iOS keeps
Hermes source maps outside the app. The GitHub Release and numbered FlareRelease
build use the English and Simplified Chinese bodies from the Android Markdown
files at the APK candidate's source commit. Alpha GitHub pages show the candidate
build; Stable GitHub pages group every same-version build through the candidate
and link all source files. FlareRelease and the generated
`android-notes.json` attachment use the bodies with section-heading markers removed.
When the numbered Android feed receives a valid installed `from` identity, it groups eligible published builds through the selected target under one version heading and feature/fix sections. Each bullet includes its source version and build. The native updater sends the installed identity. The response keeps the selected artifact and manifest metadata. The plain-text dialog shows the grouped text.
The public Android Alpha feed selects the newer build from the promoted Alpha
and Stable pointers. The Stable feed uses only its promoted pointer.

The F-Droid build uses the production Android package ID and the version from
`release/products.toml`. Run `bash app/android/build-fdroid.sh` with JDK 17,
Python 3.11 or later, Android SDK Platform 36, Build Tools 36.0.0 and NDK
27.1.12297006 installed under `ANDROID_HOME`. Use the Gradle version from
the wrapper properties when the packager removes the wrapper itself.
The metadata pins the Linux archive and checksum for the Go version in
`bindings/go.mod`. The build compiles the Go binding from source and produces an unsigned
`arm64-v8a` APK at `app/android/build/outputs/apk/release/unic-android-release-unsigned.apk`.

`UNIC_FDROID=1` keeps telemetry credentials out of the Go binding.
`-PunicChannel=fdroid` selects the application resources. The build uses
the native Camera2 and ZXing scanner. This distribution delegates updates
to F-Droid. It omits the APK installation and microphone permissions. Telemetry
upload is disabled. Local diagnostic capture and export remain available.

## iOS signing and runner selection

Configure `IOS_RELEASE_TOKEN` in the GitHub `Production` environment as a
fine-grained personal access token restricted to this repository. Grant
**Contents** and **Workflows** read and write access. GitHub can reject both
tag creation and [Release creation](https://docs.github.com/en/rest/releases/releases#create-a-release)
when the target contains different workflow files from the default branch.
The built-in token lacks workflow write access. An existing tag alone does
not resolve a Release permission failure.

Dispatch iOS publication and Stable promotion from `main`. The credential
check reads the selected commit before TestFlight upload or Stable promotion.
It detects a missing or invalid token but cannot prove write access. Only
the check and GitHub publishing steps receive the token. Both publishers run
tools from the dispatch commit and read candidate data from a separate checkout.
For a write denial, correct the environment secret and rerun the failed delivery
job against the original artifact. Keep the verified tag and IPA intact.

Manual Alpha builds in `release-ios.yml` on protected upstream `main` use
`unic-mac-<run_id>-<run_attempt>-iossign` only with `UNIC_MACBOOK_IOS_SIGNING=on`.
The upload job uses the same selection rule with the separate
`unic-mac-<run_id>-<run_attempt>-iosupload` label. The controller checks the
protected workflow, job, run, attempt and Alpha inputs. Upload requires
`publish=true`. Its disposable guest has Apple transport access and receives
the App Store Connect key for upload. It does not import a signing identity.
Even a non-publishing archive requires signing. Verify the dedicated guest,
source admission, temporary keychain and App Store Connect access separately.
Stable builds always use `xcode-27`. Unset the respective switch or set
`UNIC_MACBOOK=off` to select `xcode-27` for new iOS jobs. A queued job
cannot switch runners automatically if the controller is offline.

### TestFlight upload and retry

The **iOS release** workflow uses Xcode 27.2 and the iOS 27.2 SDK.
Before compiling bindings, [signing preflight](../../tools/release/ios_signing.sh)
imports the distribution identity into a temporary keychain, requires a valid
identity and a default keychain for CMS, validates all four profiles and
explicitly selects xcodeproj 1.27.0 even when newer gems are installed. Publishing also checks the Apple transport tool.
The helper comes from the workflow revision. The candidate checkout
supplies the product inputs. The signing step cleans its keychain on exit. Archive repeats the signing
checks after the dependency build. It fetches and validates the active App Store
provisioning profiles for the main app, `.Share`, `.Keyboard`, and `.LiveActivity` targets via
App Store Connect API (or optional static profile secrets), checks build-number
availability on App Store Connect before archiving when `publish` is enabled,
and exports the signed IPA and dSYMs. Archive applies signing settings to a
temporary copy of the iOS project, including the compiled framework and the
sibling mobile locale tables. The source checkout must be clean before copying
and when recording the candidate. With `publish` enabled, it validates the
iOS Markdown files.

**Bind every attempt to the original workflow run.** Never rebuild the IPA in
another run to retry a failed upload or preparation step. Build emits the immutable
artifact ID and the SHA-256 of the checksum file. Upload and delivery download
that exact artifact. Check the digest, files, source, product metadata and
candidate receipt. Verify access to the target app and its build slot through
App Store Connect. Check that altool can load the same API key and generate
a token before recording the transmission marker. Discard the token.

| Upload state | Action |
|---|---|
| Preparation failed before transmission | Select **Re-run failed jobs** in the original run. Keep its artifact ID and checksum-file SHA-256. |
| Ready to send | Check prior upload jobs and the artifact index for this build. Immediately before sending, retain the checksum file as `ios-testflight-send-<build>`. Never delete this marker to retry. It prevents another run from reusing the build during artifact retention. |
| Transmission started, history incomplete or Apple lists the build | Stop and reconcile with Apple. Neither the marker nor a delayed listing proves non-delivery. |
| Apple confirmed a failed or cancelled send did not arrive | Set `IOS_RETRY_CONFIRMED_ABSENT=run_id:send_attempt:artifact_id` in `mobile-ios`, rerun failed jobs, then remove the variable. The same artifact, valid checksums and an available Apple slot are still required. |
| Send succeeded | Never resend. Retry only failed notes or delivery jobs with the original artifact. |

### TestFlight processing and distribution

The workflow waits for App Store Connect to process
that app, version, and build number. A separate job writes and reads back the
English (`en-US`) and Simplified Chinese (`zh-Hans`) **What to Test** text from
the two Markdown bodies with section-heading markers removed, then runs
`tools/release/ios_profiles.py testflight-distribute` when
`IOS_TESTFLIGHT_BETA_GROUPS` is configured. Distribution attaches any configured
internal Beta groups directly. If the internal group attachment returns HTTP
422, distribution reads the build's groups again and proceeds only if all
groups from the request are present. For external Beta groups, if the current build
is already approved for external testing it attaches the external groups
without creating a new review submission, if another iOS build
is already in Beta App Review (`WAITING_FOR_REVIEW` or `IN_REVIEW`) it defers
external submission cleanly with a `deferred_active_review` receipt and warning
(respecting App Store Connect's single-active-review limit), and otherwise it
attaches the external groups and submits the build to Beta App Review. Its
receipts record the App Store Connect build ID, the text digest for each
language, and the Beta group / review submission state.
The App Store Connect key needs permission to edit TestFlight build metadata and
manage Beta groups / Beta App Review submissions.

After TestFlight processing and notes verification, the `Production` delivery
job checks the original candidate and first registers the numbered iOS build in
FlareRelease (`POST /api/releases/register` under `product-version-build-v1`,
without `artifacts`, using the committed English and Simplified Chinese bodies
with section-heading markers removed and `github-actions:<repo>:<run_id>` as
`source`). Registration checks both FlareRelease contracts, retries transient
TestFlight visibility (`Expected exactly one TestFlight build ... found 0`),
`429`, `5xx`, and network errors with bounded backoff while failing fast on
auth/configuration errors (`401`/`403` or unconfigured TestFlight integration),
and leaves the build in `Ready` state for manual channel promotion after App Store approval. It then
points `ios/v<version>-build.<build>` at the source commit, stages a GitHub
Release draft with the signed IPA and the English and Simplified Chinese
Markdown from that commit, and verifies the IPA attachment before publishing as `alpha` (`prerelease=true`).
Delivery receipts record the FlareRelease registration ID and attempts
as well as the GitHub tag, source commit, channel, and IPA digest.

## App Store promotion

TestFlight availability, submission for review and App Store publication
each require separate evidence. Validate both limits for the destination.

| Destination | UTF-8 bytes | UTF-16 code units |
|---|---|---|
| [App Store review](../../tools/release/ios_appstore_changelog.py), plain-text body | 4,000 per language | 4,000 per language |
| [FlareRelease `ios/stable`](../../tools/release/ios_release.py), aggregated bilingual `changelog` | 192 KiB across both languages | 64,000 per language |

### Release notes and review

1. Find the last shipped `(version, build)` in App Store Connect. Prefer
   `appVersionState` over `appStoreState` and reject conflicting values.
   Accept `READY_FOR_SALE`, `READY_FOR_DISTRIBUTION` or
   `REPLACED_WITH_NEW_VERSION`. `REMOVED_FROM_SALE`, `DEVELOPER_REMOVED_FROM_SALE`
   and `PREORDER_READY_FOR_SALE` alone do not establish shipment. An uncertain
   or incomplete scan cannot establish a first release. Notes preparation
   also accepts explicit `--previous-version` and `--previous-build`.
   Verify that the baseline tag is an ancestor of the candidate. A confirmed
   first release with no shipped baseline requires `--allow-initial-release`.
2. Include every build after that baseline through the target at the candidate
   commit, including intervening TestFlight-only versions. Combine merged
   `ios/v*` ancestor tags, first-parent `[products.ios]` history in
   `release/products.toml` and existing changelogs. Exclude unrelated commits,
   unmerged tags and future builds. Do not infer builds from numbering gaps.
   Both `plan` and `render-prompt` stop if either English or Simplified
   Chinese notes are missing, empty or unfinished, even when both files
   for a recorded build were deleted.
3. [Prepare iOS App Store notes](../../.github/workflows/prepare-ios-appstore-notes.yml)
   runs [the changelog tool](../../tools/release/ios_appstore_changelog.py)
   and [the Codex prompt](../../.github/prompts/ios-appstore-changelog.codex.md)
   on those changelogs and commits. It writes `release/changelogs/ios/v<version>.md`
   and `v<version>.zh.md` and opens a review PR on `ios-appstore/v<version>`.
   Check each plain-text body against the [App Store review limits](#app-store-promotion).

The generation job loads the prompt and
validation tooling from the workflow commit and reads the changelog sources from
the pinned release base. Codex uses the repository variable `CODEX_MODEL` when
set and defaults to `gpt-6-luna`. It returns structured English and Simplified
Chinese text from a read-only checkout. The release tooling validates both bodies
before writing the two versioned files with their metadata headers. The `validate_only`
dispatch input runs the same generation and validation and uploads the final
bundle for inspection. The branch push and PR creation run only in the default
mode. Once the notes PR is merged,
`.github/workflows/submit-ios-appstore.yml` runs
`tools/release/ios_appstore_submit.py` to create or reuse the iOS
`appStoreVersions` record, attach the target TestFlight build, upload and
read-back-verify the localized `en-US` and `zh-Hans` What's New text, and
optionally submit the version through the App Store Connect Review Submissions
API (`submit_for_review=true`, supporting `MANUAL` or `AFTER_APPROVAL`).

### Live verification and promotion

1. [Promote iOS Stable](../../.github/workflows/promote-ios-stable.yml)
   checks out trusted tooling at `${{ github.sha }}` and independently
   verifies the candidate tag in `candidate-source/`. In `mobile-ios`,
   `ios_release.py verify-appstore-live` requires the exact target
   `(version, build)` in `READY_FOR_SALE` or `READY_FOR_DISTRIBUTION`.
   Both failed-job and full reruns bind the same run's verification receipt
   by its producer `verify_run_attempt` and SHA-256.
2. In `Production`, `ios_release.py promote` publishes the aggregated
   bilingual changelog for the [build range](#release-notes-and-review)
   to FlareRelease `ios/stable`. Apply the [Stable limits](#app-store-promotion).
   Verify that `GET /api/releases/:id`
   retains the build's short notes. Check both languages of `changelog` in
   that record and `/v1/ios/stable.json`. Match the feed's version, build
   and `testflightBuildId` against the live build, `manifestDigest` against
   admin `contentHash` and `pub_date` against `publishedAt`. Never synthesize
   a public `notes` field.
3. `ios_release.py github --channel stable` uses `--promote-receipt` to
   publish the same aggregate on GitHub. Verify the tag and IPA digest.
   Upgrade Alpha bodies and reconstructible legacy Stable bodies for that
   version. Stop on unknown manual edits and preserve them.

### Promotion retries

Before posting, read the channel, release, activity and channel again.
The reads must establish one revision `R`. Stop on concurrent changes.

- **Default `--forward-only`** permits a fresh promotion, the first missing
  changelog backfill after a clean `R-1 → R` promotion, or an identical retry
  while the same release has continuously occupied the channel. Manual edits,
  rollbacks, `withdraw_replacement`, moving away and back, missing transitions,
  trailing events other than promotions or a truncated 500-entry activity log
  require operator review and explicit `--expected-revision <cur_rev>`.
- **Explicit `--expected-revision R_req`** uses compare-and-set. To recover
  at `R_req + 1`, require the same `(releaseId, changelog)` and verify the
  atomic `audit_logs` promotion from `R_req` to `R_req + 1`, actor identity
  and canonical `changelogSha256`. Timestamps and matching text alone cannot
  prove the write. Ignore history through `R_req`. Reject later movement,
  other transition types or changed text.

With `--fixture`, verify that App Store Connect and FlareRelease endpoints,
pagination links and redirects use `http://127.0.0.1` before sending requests.
Disable inherited proxies in fixture mode only.

## Build and upgrade checks

Android release jobs restore Gradle dependencies and task outputs through
`setup-gradle`. Both APK and AAB builds enable Gradle's task-output cache. Only
`main` writes Gradle cache entries. iOS release jobs on `main` cache the Xcode
compilation store by runner architecture, Xcode build version, and the Xcode
project. Xcode applies a 1 GiB compiler cache limit and logs compiler cache hits.
Each release builds, signs, and verifies its own candidate.

The production variant retains `app.uniclipboard.android` and
`app.uniclipboard.UniClipboard` from the preceding mobile product. The
v3 alpha candidate starts at `3.0.0 (205)` above the legacy floor `204`. `internal/mobilemigration` and
`bindings/mobile` implement read-only discovery and automatic offline import of
the preceding mobile Expo SQLite history (`uniclipboard.db` plus iOS App Group
`payloads/` and Android `clipboards/` attachments), and the production iOS app
declares `group.app.uniclipboard.UniClipboard` alongside its
`.incoming-share` group. Real Store in-place update behavior, Android upload
certificate lineage, and iOS production provisioning still require verification
before rollout.

### HarmonyOS invitation testing

Select `harmonyos` to prepare only this product. Select `mobile` to advance
all three products past their highest recorded build, using the Android
version by default. Both channels keep Huawei distribution invitation-only.
Daily Alpha still selects Desktop, Android and iOS independently.
For a pinned source, choose a commit that includes the HarmonyOS product
record. A direct Huawei tag above the nine-digit planning limit blocks
preparation instead of allowing a lower build number.

The merge workflow creates a HarmonyOS GitHub prerelease from the accepted
PR head and its bilingual changelog. It explicitly dispatches the main workflow
with that same source. If dispatch fails after publication, check for an
existing invitation workflow run before retrying only the failed HarmonyOS
job. It verifies the existing prerelease and tag commit. The mobile gate covers the existing mobile package
checks. HarmonyOS compilation and signing run during delivery.

The GitHub `release.published` event for `harmonyos/vX.Y.Z-build.N` dispatches
[invitation testing](../../.github/workflows/release-harmonyos.yml) on main.
Publishers using `GITHUB_TOKEN` must dispatch the workflow explicitly because
GitHub suppresses the downstream release event.
The job verifies the tag against main history or a verified squash merge, checks any supplied source, builds the
tagged native client for phone and tablet, and verifies the bundle name and
version before signing. The main-only `harmony-internal` environment holds
the distribution credentials. [Huawei delivery](../../app/harmonyos/invite-test.mjs)
waits for package processing, requests a share link when configuring the
invitation test and submits it for review with tester notifications disabled.
A successful submission does not establish approval or installation.
See the [operator instructions](../../app/harmonyos/README.md#invitation-testing).

## F-Droid submission

For stable Android and joint mobile release PRs, **Prepare Release** generates
the English and Simplified Chinese Fastlane changelogs for the assigned Android
build number. It preserves existing valid notes for that build and limits each
new note to 500 characters.

After the Android stable delivery job succeeds with promotion enabled,
**Android release** invokes **Submit Android release to F-Droid**. The submitter
verifies the public GitHub Release, its production APK candidate record, and the
tag's source commit. It loads the build recipe from that exact commit. The
recipe pins Node, Go, and the Android toolchain. Update the template when the
build's toolchain or source preparation changes. Carry any shared build-step
fixes from F-Droid review back to this template before the next stable release.
Keep build fields in F-Droid order, including `output` before `rm`. The submitter
places `output` before `rm` even for older tags and adds a blank line after
the new build. Pin the same ruamel.yaml version in submission and release checks
as in F-Droid CI to match long-line wrapping. Verify changes with
`fdroid rewritemeta` before updating the pin.

In GitHub repository settings, create an environment named `fdroid` and restrict
it to the default branch (`main`). Set the environment variable
`FDROID_GITLAB_FORK_ID` to the numeric project ID of a public fork of
`fdroid/fdroiddata`. Set the environment secret `FDROID_GITLAB_TOKEN` to an
`api` token for an account with permission to create branches in the fork and
open merge requests against the official project. The automatic job skips when
both settings are absent.

The submitter uses the official project's default branch as its baseline.
It opens a GitLab merge request for the first build or adds the new build to
the existing package metadata while preserving review changes. The first
merge request is titled `New app: UniClipboard`. F-Droid owns the build,
review, signing, and index publication. The workflow summary records the merge
request URL. An open or merged request for the same revision is reused. An
earlier open submission must finish review before a newer build can be
submitted. After resolving it or configuring credentials, use the
**Submit Android release to F-Droid** workflow on `main` with the published
Android stable tag to retry without republishing the Android release.
