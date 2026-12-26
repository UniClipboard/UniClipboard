---
paths:
  - .gitattributes
  - release
  - tools/package
  - packaging
  - nix/package.nix
  - e2e/packaging
  - app/desktop/internal/appicons
  - app/desktop/boardui/assets
  - app/desktop/internal/appupdates
  - app/desktop/internal/cliinstall
  - app/desktop/internal/desktopui/settings_cli.go
  - internal/desktopupdate
  - app/service/cmd/unicd/update.go
  - app/desktop/e2e/updateprobe
  - internal/localconfig
  - app/desktop/build
  - app/desktop/internal/desktopimage
  - app/desktop/cmd/unic-desktop
  - app/desktop/cmd/unic-helper
  - app/desktop/internal/desktophost
  - app/desktop/internal/helper
  - tools/release
  - .github/release-notes
  - internal/releaseinfo
  - app/service/cmd/unic
  - internal/localpaths
  - internal/v1migration
  - e2e/release
  - .github/workflows/build-cli.yml
  - .github/workflows/build-desktop.yml
  - .github/workflows/build-desktop-test.yml
  - .github/workflows/package-acceptance.yml
  - .github/workflows/pr-checks.yml
  - .github/workflows/go-race-audit.yml
  - app/desktop/e2e/install-ubuntu-deps.sh
  - .github/workflows/pr-checks-audit.yml
  - .agents/skills/unic-pr-checks-audit
  - .github/workflows/react-doctor.yml
  - .github/workflows/desktop-designspec.yml
  - .github/workflows/desktop-e2e-nightly.yml
  - .github/workflows/codeql.yml
  - .github/workflows/release-desktop.yml
  - .github/workflows/deploy-docs-cloudflare.yml
  - .github/workflows/record-desktop-acceptance.yml
  - .github/workflows/prepare-legacy-desktop-alpha.yml
  - .github/workflows/native-desktop-acceptance.yml
  - app/desktop/e2e/run.py
  - .github/workflows/sandbox-acceptance.yml
  - .github/workflows/release-cli.yml
  - .github/workflows/dispatch-package-releases.yml
  - .github/actions/package-release
  - .github/workflows/release-aur.yml
  - .github/workflows/release-chocolatey.yml
  - .github/workflows/release-copr.yml
  - .github/workflows/release-flatpak.yml
  - .github/workflows/check-linux-metadata.yml
  - .github/workflows/release-homebrew-cask.yml
  - .github/workflows/release-homebrew-tap.yml
  - .github/workflows/release-nix.yml
  - .github/workflows/release-pacman.yml
  - .github/workflows/release-scoop.yml
  - .github/workflows/release-snap.yml
  - .github/workflows/release-winget.yml
  - .github/workflows/promote.yml
  - .github/workflows/check-expo.yml
  - .github/workflows/release-android.yml
  - bindings/scripts/build-mobile.sh
  - app/expo/scripts/build-fdroid-android.sh
  - .github/workflows/submit-fdroid.yml
  - tools/release/fdroid_submit.py
  - release/fdroid/app.uniclipboard.android.yml
  - .github/workflows/release-ios.yml
  - .github/workflows/promote-ios-stable.yml
  - .github/workflows/prepare-ios-appstore-notes.yml
  - .github/workflows/submit-ios-appstore.yml
  - .github/workflows/prepare-release.yml
  - .github/workflows/daily-alpha.yml
  - .github/workflows/release-on-merge.yml
  - .github/workflows/release-checks.yml
  - .github/workflows/release-issue-notices.yml
  - .github/prompts/release-issue-guidance.md
  - .github/workflows/repo-docs-check.yml
  - .github/workflows/check-nix.yml
  - .github/workflows/check-nix-vendor.yml
  - .github/prompts/prepare-release-changelog.codex.md
  - .github/prompts/ios-appstore-changelog.codex.md
  - tools/ci
  - app/expo/app.config.js
  - app/expo/plugins/withUnsignedAndroidRelease.js
---
# Product builds and CLI releases

## Current implementation

Managed issues track publication separately from build and upload.
For release-bound or multi-outcome work, reject PR closing references
to the managed issue. Compare the owner, repository and issue number. The
[delivery checks](../guidelines/devloop.md) require release source
ancestry for each merged outcome. GitHub releases require a published tag.
External channels rely on an administrator's explicit publication receipt.
Closing a release-bound issue also requires a post-release receipt covering
the published versions. These operations never publish a build.

`release/products.toml` owns the standalone product metadata and declares the joint build targets and Desktop update key. CLI and Desktop have separate build and delivery controllers. A joint workflow coordinates both products. Android and iOS have independent release workflows and metadata.

Engine owns the baseline sync compatibility version. CLI native smoke reads it from the archived `unicd` before recording it in the target receipt, and Desktop consumes that exact CLI build. Android and iOS candidate generation reads the compiled value in the native Engine libraries inside each packaged app. The [release contract](../contracts/release-contract.md) defines artifact evidence and channel validation.

Use the [product manifest](../../release/products.toml) for the build numbers configured at this revision. Use [npm dist-tags](https://www.npmjs.com/package/@uniclipboard/cli) for CLI channel availability and [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases) for public Desktop preview installers. A checked-in build number is a build input. A joint release can allocate a higher number.

New GitHub Release drafts use `Unic Desktop <version> (build <number>)`, `Unic Android <version> (build <number>)`, or `Unic iOS <version> (build <number>)`. Release matching also recognizes existing Desktop and Android titles with the legacy `UniClipboard` prefix and preserves the title of an existing release.

### Mobile candidates

Expo development builds use the `.dev` application IDs and the same colorful
cat icon on Android and iOS. Android also supplies adaptive and monochrome
layers. Production builds use the IDs from `release/products.toml` and the
black and white icon from `app/expo/app.json`.

**Mobile build and acceptance** runs the mobile binding and Engine boundary
checks and Expo bundle verification on matching pull requests. Pull requests
that change Expo, the shared mobile runner or the workflow also run the Android
demo `shell` suite. The Android job enables transition animations for the
demo suite and checks five paired-device sheet openings in the `shell`
recording with [DesignSpec](../../app/expo/e2e/README.md#android-device-sheet).
The native artifacts include the video and `device-sheet.json`.
Matching pushes to `main`, scheduled runs, and manual
dispatches run the demo suite and build both Engine-enabled apps for `live`,
`v1` and `migration` acceptance. CI uploads native receipts and Expo bundle
verification artifacts separately.

The iOS live suite gives XCTest runner preparation seven minutes for the cold
build, connection and health check. The Android job stops the Gradle daemon
after building the demo APK so the emulator can use the released memory.

The **Android release** workflow builds one production APK per target declared
by the selected source. The current targets are `arm64-v8a`, `armeabi-v7a`
and `x86_64`. The Go binding includes `android/amd64` once when either the
`x86_64` APK or the Play bundle is selected. Each APK is zipaligned and
signed with `apksigner` using APK Signature Scheme v3 key
rotation from the legacy Expo `debug.keystore` to `ANDROID_UPLOAD_KEYSTORE`
with `--rotation-min-sdk-version 28` and rollback disabled on the legacy key.
The workflow checks each APK's single ABI, `libgojni.so`, `libreactnative.so`,
identity and signature lineage. ARM64 retains `candidate.json` for F-Droid.
The other APKs use `armv7-candidate.json` and `x86_64-candidate.json`.
When a release includes the additional x86_64 APK, publication and promotion
receipts record all candidate file digests in `apk_candidate_sha256`. They omit
the ARM-only `candidate_sha256` field so older tools reject the receipt before
changing a channel. ARM-only releases keep their original receipt format.
Every Android publication builds a dual-ABI (`arm64-v8a,x86_64`) Google Play AAB
validated with `bundletool`. Android v3 Settings → About includes an in-app updater that
checks `/v1/android/{stable,alpha}.json`, verifies downloaded APK SHA-256
digests natively, and launches the system installer via `FileProvider`. When
`publish` is enabled, a separate `Production` delivery job stages an immutable
GitHub Release (`android/v<version>-build.<build>`, prerelease for `alpha`),
uploads each APK and its candidate receipt to R2 with create-only conditional writes
under `artifacts/android/<version>/build.<build>/`, and registers all APKs in one
numbered FlareRelease build. Promotion to `android/alpha` or `android/stable`
checks the complete public APK list against the candidates, including each ABI,
filename, download URL and SHA-256. GitHub Releases lists the same APKs and checksums.
The website lists the Stable APKs. The in-app updater selects the first available
ABI in Android's supported ABI order. All APKs require Android 11 (API 30) or later.
For both `alpha` and `stable`, `publish=true` also sends the signed AAB to
Google Play internal testing. The Play job verifies the candidate archive
independently of APK delivery. After upload, a separate job promotes that
exact package and version code from `internal` to the closed `alpha` track.
Both jobs report failures. Retry a failed promotion without uploading the
bundle again. Finish the initial closed track setup in Play Console before
automatic promotion. Google may require review before testers receive the
release. Promote to production manually in Play Console. The CI service
account only needs app read access and permission to release to testing tracks.

With `publish=false`, `publish_play=true` builds and publishes only to internal
testing. With both publication flags off, `build_aab=true` adds the signed
bundle to the build artifacts without uploading it to Play.

Direct-download APKs (and F-Droid) enable
`expo.useLegacyPackaging=true` and `android.enableBundleCompression=true` so
native libraries, DEX bytecode, and the Hermes bundle are deflated inside the
APK, while the Google Play AAB keeps both flags `false` so Play handles wire
compression and serves `mmap`-friendly uncompressed splits. Both Android and
iOS release builds shrink unused resources/locales (`resourceConfigurations`
matching the five app languages), strip local symbols from `UnicCore`, pack
Android Go dynamic relocations with `RELR` (`-androidapi=30`), implement QR
scanning natively without `expo-camera` or ML Kit, and externalize iOS Hermes
source maps out of the `.app` bundle. The GitHub Release and numbered FlareRelease
build use the English and Simplified Chinese bodies from the Android Markdown
files at the APK candidate's source commit. Alpha GitHub pages show the candidate
build; Stable GitHub pages group every same-version build through the candidate
and link all source files. FlareRelease and the generated
`android-notes.json` attachment use the bodies with section-heading markers removed.
When the numbered Android feed receives a valid installed `from` identity, it groups eligible published builds through the selected target under one version heading and feature/fix sections. Each bullet includes its source version and build. The native updater sends the installed identity. The response keeps the selected artifact and manifest metadata. The plain-text dialog shows the grouped text.
The public Android Alpha feed selects the newer build from the promoted Alpha
and Stable pointers. The Stable feed uses only its promoted pointer. The app
requests its saved channel and preserves Alpha after installing a Stable build.

The F-Droid build uses the production Android package ID and the version from
`release/products.toml`. Run `bash app/expo/scripts/build-fdroid-android.sh`
with the Node version in `app/expo/.nvmrc`, JDK 17, Python 3.11 or later,
Android SDK Platform 36, Build Tools 36.0.0, and NDK 27.1.12297006 installed
under `ANDROID_HOME`. The script supports separate `prepare` and `assemble`
phases so the packager can scan the prepared source tree before compilation.
Use the Gradle version from the generated wrapper properties when the packager
removes the wrapper itself.
The metadata pins the Linux archive and checksum for the Go version in
`bindings/go.mod`. The build compiles the Go binding from source and produces an unsigned
`arm64-v8a` APK at `app/expo/android/app/build/outputs/apk/release/app-release-unsigned.apk`.

`EXPO_PUBLIC_UNIC_FDROID=1` selects the F-Droid Android distribution in
the Expo config, Metro, and the mobile binding build. Preparation selects
Expo module sources, removes legacy local Maven declarations, and removes the
unused Google Play Install Referrer dependency from Expo Application. Pairing QR
scanning uses the native Camera2 + ZXing Core scanner shared with standard
Android builds, and the Engine's Android
photo action uses the system camera. This distribution delegates app updates
to F-Droid. It omits the APK installation and microphone permissions. Telemetry
upload is disabled. Local diagnostic capture and export remain available.

The **iOS release** workflow
runs on `xcode-27` (Xcode 27.2, iOS 27.2 SDK), fetches and validates the active App Store
provisioning profiles for the main app, `.Share`, `.Keyboard`, and `.LiveActivity` targets via
App Store Connect API (or optional static profile secrets), checks build-number
availability on App Store Connect before archiving when `publish` is enabled,
and exports the signed IPA and dSYMs. With `publish` enabled, it validates the
iOS Markdown files, uploads the IPA, and waits for App Store Connect to process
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
After App Store Connect confirms the target `(version, build)` is live (`READY_FOR_SALE` or `READY_FOR_DISTRIBUTION`), `.github/workflows/promote-ios-stable.yml` checks out the release tooling from the trusted workflow commit (`${{ github.sha }}`) while independently checking out and verifying the candidate release tag into `candidate-source/`, runs `ios_release.py verify-appstore-live` (in `mobile-ios`) exporting the producer `verify_run_attempt` and receipt SHA-256 so failed-job reruns and full reruns always bind the same-run verification receipt, and then runs `ios_release.py promote` and `ios_release.py github --channel stable` (in `Production`). Both the FlareRelease `ios/stable` promotion `changelog` and the upgraded GitHub Stable Release body group every bilingual build changelog strictly after the authoritative App Store Connect previously shipped `(version, build)` baseline (`READY_FOR_SALE`, `READY_FOR_DISTRIBUTION`, or `REPLACED_WITH_NEW_VERSION`, preferring `appVersionState`, never trusting `REMOVED_FROM_SALE` / `DEVELOPER_REMOVED_FROM_SALE` / `PREORDER_READY_FOR_SALE` alone or treating uncertain/incomplete scans as initial releases) through the target build at the candidate source commit (spanning any skipped TestFlight-only marketing versions), with candidate build discovery combining merged `ios/v*` ancestor tags, first-parent `release/products.toml` `[products.ios]` history, and existing changelog files so paired deletions fail closed, while verifying per-build FlareRelease short notes in the admin release record and reading back `/v1/ios/stable.json` (`testflightBuildId`, `manifestDigest`, `pub_date`, and bilingual `changelog`, with no fabricated public `notes`). Default `--forward-only` promotion without `--expected-revision` clamps preflight reads `(GET channel -> GET release -> GET activity -> GET channel)` to a single provable revision `R` to abort on concurrent interleaving before `POST`, and allows only fresh first-time promotion, initial missing-changelog backfill on a clean `(R-1 -> R)` promotion, or continuous same-tenure identical-content retry, failing closed on manual edits, rollbacks, `withdraw_replacement`, ABA transitions, missing audit transitions, trailing non-promote events, or 500-entry activity truncation until an operator explicitly supplies `--expected-revision <cur_rev>`. Explicit `--expected-revision R_req` compare-and-set permits exact-same `(releaseId, changelog)` recovery at `R_req + 1` verified against FlareRelease's atomic `audit_logs` `(R_req -> R_req + 1)` transition, actor identity, and canonical `changelogSha256` without wall-clock comparisons or coincidental content matches, ignoring `<= R_req` history while rejecting any post-commit movement, non-promote transitions, or changed text. Existing Alpha and reconstructible legacy same-version Stable GitHub bodies backed by verified tag and IPA digest upgrade to the aggregated bilingual changelog via `--promote-receipt`, while unknown manual GitHub Release edits fail closed without overwriting. `--fixture` restricts ASC and FlareRelease endpoints, pagination links, and redirects strictly to loopback `http://127.0.0.1` before transport and disables proxy inheritance without changing production transport.
Retry failed TestFlight notes or delivery jobs with the original build
artifact. TestFlight availability, submission for review, and App Store
publication have their own acceptance states. For App Store production release
notes, `.github/workflows/prepare-ios-appstore-notes.yml` runs
`tools/release/ios_appstore_changelog.py` and Codex
(`.github/prompts/ios-appstore-changelog.codex.md`) against the same authoritative App Store Connect previously shipped `(version, build)` baseline (or explicit `--previous-version`/`--previous-build`), discovering candidate builds independently from merged `ios/v*` ancestor tags, first-parent `release/products.toml` `[products.ios]` history, and existing changelog files and failing closed if any candidate build in range lacks valid non-empty English and Simplified Chinese source changelogs, to synthesize all per-build
changelogs and commits since that shipped App Store baseline into plain-text
`release/changelogs/ios/v<version>.md` and `v<version>.zh.md` files (validated
against App Store Connect's plain-text and 4,000-character rules) and opens a
review PR on `ios-appstore/v<version>`. The generation job loads the prompt and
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

Android release jobs restore Gradle dependencies and task outputs through
`setup-gradle`. Both APK and AAB builds enable Gradle's task-output cache. Only
`main` writes Gradle cache entries. iOS release jobs on `main` cache the Xcode
compilation store by runner architecture, Xcode build version, and the Expo
lockfile. Xcode applies a 1 GiB compiler cache limit and logs compiler cache hits.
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

### F-Droid submission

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

### Prepare Release and automatic merge dispatch

Run **Prepare Release** (`.github/workflows/prepare-release.yml`) with `platform` (`desktop`, `cli`, `mobile`, `android`, or `ios`), `channel` (`alpha` or `stable`), optional canonical semver `version` (defaults to the current product version in `release/products.toml`), and optional `base_branch` (defaults to `main`). `tools/release/prepare_release.py` computes the next unused build number, selects the comparison baseline, updates `release/products.toml` (preserving LF bytes and unrelated sections), and initializes bilingual Markdown under `release/changelogs/<product>/v<version>-build.<number>.md` and `.zh.md`. A `mobile` release gives Android and iOS one shared build identity and creates two files per product. Each product uses its own comparison baseline. When an iOS comparison tag is unavailable, preparation uses the recorded prior iOS build's changelog commit if available, including the historical combined Markdown layout.

When a Desktop Stable promotion already has its metadata and bilingual build
changelogs on the base branch, preparation records the request in
`release/promotions/desktop/v<version>-build.<number>.md`. The request provides
the release PR diff. The workflow validates and previews the existing build
changelogs without regenerating them. Stable publication still requires the
native acceptance receipts.

The changelog jobs use `openai/codex-action@v1` with the repository variable `CODEX_MODEL` (default `gpt-6-luna`), optional `CODEX_REASONING_EFFORT`, the `CODEX_API_ENDPOINT` and `CODEX_API_KEY` secrets, and `.github/prompts/prepare-release-changelog.codex.md`. Before calling Codex, `tools/release/prepare_release.py render-prompt` pre-filters non-merge commits in the pinned comparison range using the shared product path classifier, strips commit trailers, and annotates each matching commit with its full hash, summary, matched direct or shared-engine paths (marking shared Go Engine packages compiled into Android and iOS via `bindings/mobile`), and any non-target platform paths. Codex runs read-only and returns structured English and Simplified Chinese Markdown bodies. Release tooling from the workflow revision resolves PR citations from both ASCII and full-width Chinese `(commit <sha>)` / `（commit <sha>）` suffixes, rejects unresolved commit references, and validates both bodies before writing the two files with their generated release headings. Validation rejects placeholders and limits each Desktop and Android body to 4,000 UTF-16 code units and each iOS body to 4,000 UTF-8 bytes.

When the comparison has no Desktop, Android, or iOS release input changes for the selected product, the tooling writes the bilingual maintenance entry without calling Codex. It uses the same product path classification as daily Alpha planning.

For `mobile`, the `changelog` job generates the Android changelog and the separate `ios_changelog` job generates the iOS changelog because `codex-action` drop-sudo can run only once per job. The iOS job replaces the finalized checkpoint before `publish` runs. The `publish` job runs `go run ./tools/docscheck` against the finalized release branch. If the check passes, the job pushes branch `release/<platform>-<channel>-v<version>-build.<number>` and opens a release PR against `base_branch` with each changelog preview.

Prepare Release takes a source commit from each generated changelog entry and
resolves its PR from the product's comparison range. A GitHub merge
establishes ownership for commits it introduces, and a first-parent squash
commit can identify its PR in its subject. Entries without either form of
evidence are published without a PR number. Both languages use the same Git
history, and PR citations supplied directly by Codex are discarded.

**Daily Alpha releases** (`.github/workflows/daily-alpha.yml`) runs on the
default branch at 01:00 UTC+08:00. It checks Desktop, iOS, and Android
independently against the source tag of each product's highest published
numbered GitHub Release. It skips a product when the source diff contains no
production inputs for that product. Shared Engine changes affect all three.
Shared Expo and binding changes affect both mobile products. Host-specific
source, native modules, and platform-specific Expo variants affect their own
product. Documentation, tests, release metadata, and CI orchestration do not
trigger a daily Alpha.

After a Stable release, the daily workflow advances the minor version and
sets the patch to zero. Desktop starts at build 1 for an unused version.
Android and iOS each keep their own increasing build number across version
changes. After an Alpha, the workflow keeps the version and allocates the next
unused build. Published, reserved, and already prepared identities constrain
the allocation. An open release PR or an active delivery for a product defers
that product's daily release.

Daily Alpha uses the same release PR and merge dispatch as manual preparation.
Each product in the daily matrix uses its own initial and finalized checkpoint
artifact names.
The changelog job accepts the Lody GitHub App by account ID for scheduled Daily
Alpha runs from this repository's `main` branch. Manual preparation uses the
Codex Action's default repository write-access check.
The [pinned DevLoop Action](../../.github/workflows/prepare-release.yml) with `operation: daily-alpha` accepts Daily Alpha from the release workflow without human approval. It requests a merge at the exact prepared head after **PR
checks** and **Release checks** pass. Failed checks or a changed head stop the
automatic merge. GitHub's branch rules still apply. Desktop follows its joint
CLI release flow, Android follows its GitHub and Alpha updater delivery flow,
and iOS follows its TestFlight and GitHub delivery flow.

When a release PR from the repository is merged into the default branch, **Release on PR Merge** (`.github/workflows/release-on-merge.yml`) validates the branch name against `release/products.toml` and the finalized changelog files on the merge commit. It runs `make relay-upgrade-e2e` on that commit before dispatch. The check compares published SQLite schema steps with release fingerprints, then verifies a fresh profile and two upgrade profiles through route exchange and offline Relay delivery. After the check passes, the workflow dispatches the matching release workflow(s) and deletes the merged release branch:

- `desktop` -> `release-cli.yml` (`channel`, `version`, `expected_source=<merge_commit_sha>` — joint CLI + Desktop release)
- `cli` -> `release-cli.yml` (`channel`, `expected_source=<merge_commit_sha>` — standalone CLI release)
- `mobile` -> `release-android.yml` (`channel`, `publish=true`) and `release-ios.yml` (`channel`, `publish=true`), both with `expected_source=<merge_commit_sha>`
- `android` -> `release-android.yml` (`channel`, `publish=true`, `expected_source=<merge_commit_sha>`)
- `ios` -> `release-ios.yml` (`channel`, `publish=true`, `expected_source=<merge_commit_sha>`)

Keep the existing SQLite schema fingerprints fixed. When adding a migration, run `go test ./internal/store -run '^TestReleasedSchemaSteps$'`. Review the schema for the new step and append the fingerprint printed by the test to [the baseline](../../internal/store/testdata/released_schema_digests.json). The headless PR checks also run `make relay-upgrade-e2e` and upload its delivery receipts.

### Joint CLI and Desktop delivery

Run **Release CLI and Desktop** from the selected release source. Supply
`channel` and `version`. The entry uses `release-cli.yml` to retain the npm
trusted publishing identity. Leave `version` empty to release the CLI
independently. When `expected_source` is supplied (for example, the release PR
merge commit dispatched by `release-on-merge.yml` on `main`), the `plan` job
verifies that `expected_source` is a 40-character commit SHA that is identical
to or an ancestor of the dispatched branch HEAD, then propagates that exact
`source_sha` across planning, CLI/Desktop builds, legacy upgrade verification,
and Desktop publication/promotion (`desktop_release.py acquire --source-sha`
independently re-verifies ancestry against the workflow run HEAD). This keeps
`workflow_run.head_branch` on the default branch for npm OIDC and package
channel dispatch while preventing concurrent merges to `main` from breaking or
altering an in-flight release.

Desktop builds and legacy upgrade verification use the validated `source_sha`. Joint release control scripts use the workflow revision when the selected product source is an older commit. They retain the selected product source and metadata for compatibility checks and keep historical release page templates. A standalone Desktop dispatch that supplies `expected_source` must match the dispatched commit.

The Desktop publication and promotion calls grant `actions: write` so GitHub
can validate the reusable workflow's standalone mirror job. Joint calls skip
that job and use the separate package dispatch workflow for mirroring.

Alpha records the source SHA, selected CLI and Desktop build number in a
create-only Git tag under `joint-release/alpha/`. The planner allocates new
numbers above existing product tags, draft GitHub releases, previous
reservations and, for CLI, every published npm platform version. The configured
number is a floor for that version. A retry restores the saved plan. The plan
supplies metadata to the build jobs without editing the checkout.

The planner checks the newest eligible CLI build record against all six Desktop targets. It compares the target-specific repository inputs of `unic` and `unicd` with the hashes in the CLI manifest. The inputs include the transitive Go sources, embedded files, module files, and CLI packaging command. A changed, added, or removed input triggers a new CLI build from the selected source. Allocation of a new CLI build includes the npm version inventory. Recovery verifies the pinned digest or the original source and generated metadata. Desktop preparation and staging check the CLI lock, package integrity, and shared source compatibility. The Windows installer lifecycle fixture uses the same lock as the production installer and changes only the fixture build number.

CLI native packaging and the three Linux AMD64 end-to-end suites start from the same pinned commit. Candidate assembly waits for every native package and for the required suites to pass. Once the CLI build is available, the workflow stages its immutable build record alongside Desktop construction. The CLI and Desktop publication jobs use the exact recorded manifest digest. The CLI job publishes to npm and verifies its own public availability.

Desktop delivery preflights the GitHub draft and then stages its attachments alongside numbered R2 delivery. The public GitHub Alpha page waits for both results. The legacy checks verify twelve upgrade receipts. The two macOS ARM64 source versions run in sequence on one runner with separate source checkouts, test profiles and receipts. The workflow advances Desktop Alpha using the channel revision from the legacy staging receipt. It stores the verified selection under `joint-release/published/`.

After native acceptance, run **Record Desktop native acceptance** with the
exact Alpha build identity and the three platform receipts. The workflow
checks the catalogue digest and every package hash, GUI result and lifecycle
result. It stores the verified receipts under `joint-release/accepted/`.
The workflow can also register a previously published build that still
matches the public Alpha feed and its six updater hashes.

Stable chooses the highest accepted Desktop build for the requested version and pins its matching CLI manifest for the run. For new releases, the Desktop GitHub Release includes the exact locked CLI manifest. Historical releases recover it from the original CLI build record. The Desktop branch verifies and stages the legacy stable upgrade offer across all twelve native upgrade receipts before promotion, then verifies the public origin receipt, GitHub attachments and native acceptance using the channel revision from the legacy staging receipt. It uses the original signed assets and checks the channel revision and public feed. The CLI branch verifies the existing npm packages and promotes them to `latest`.

The same Actions run displays the two results. Re-run failed jobs to reuse each successful job and its artifacts. Recovering a CLI candidate skips CLI construction. Each product can complete while the other product is failed or still running. The final joint status reports the success of both products.

### Package-manager distribution

After a successful Desktop promotion on the default branch, `dispatch-package-releases.yml` dispatches eleven Desktop package workflows. They verify the Desktop job, its promotion receipt and its exact GitHub release asset hashes. A separate dispatch after the CLI publication job starts the Homebrew Tap Formula. Each dispatch checks its own product's publication result, including when the release reuses existing builds. The Tap Cask follows the Desktop promotion. Standalone CLI publication uses npm.

Package preparation paginates the job list for each attempt through the requested attempt. It requires the latest matching job to succeed and uses the original attempt's receipt when GitHub copies that job into a rerun. A jobs API error stops preparation.

The official Homebrew Cask workflow preserves the existing upstream Cask metadata while changing the build identity, architecture downloads, minimum macOS version, and Desktop-only release discovery. It checks the rendered Cask as a Cask in a temporary tap. For Stable, it audits the Cask online, verifies that livecheck selects the candidate, and installs and uninstalls it from a temporary app directory before submission. It checks the proposed PR body against Homebrew's current template before the human approval gate, includes that body in the prepare job summary, and checks it again after approval before creating the PR. It trusts only that temporary Cask and removes the trust and tap on exit. The official and Tap Desktop Casks use `https://release.uniclipboard.app/v1/desktop/stable.json` for livecheck. They take `identity.version` and `identity.buildNumber` from the feed and combine them as `version,build`. Both Casks download the exact GitHub DMGs for their recorded build. Chocolatey only pushes with a verified Stable promotion and rechecks the selected Stable feed before push. Alpha generates a preview, not a Community Repository submission.

The joint release summary records both publication results and both dispatch results. On the project repository's default branch, a successful joint release requires both dispatch requests to succeed. Package workflows and registry review continue independently.

Alpha runs prepare definitions and build preview packages. COPR submits to its separate Alpha project. Stable runs can publish or submit after rechecking the current Stable selection and native acceptance. Each workflow can be retried independently against the same joint run. Registry review and public package availability have separate outcomes.

Only the COPR preparation step can use a reviewed independent Stable delivery. The [release contract](../contracts/release-contract.md#package-manager-publication) identifies the exact attempt. `tools/release/package_channel.py` reads GitHub metadata and verified files without checking out the delivery branch. It checks native results per file because a replacement job can cover only part of a platform. The default branch still controls submission. A preview neither submits an SRPM nor proves Fedora package availability.

The publication destinations are the project Homebrew Tap, Homebrew Cask, Scoop Extras, Chocolatey, WinGet, the project AUR packages, the signed x86_64 pacman repository, COPR and the Snap Store. Nix and Flatpak publish versioned first-party assets through GitHub Releases. Flatpak renders its AppStream metadata from `packaging/linux/app.uniclipboard.Unic.metainfo.xml` and validates it with `flatpak-builder-lint appstream` in `check-linux-metadata.yml` and `release-flatpak.yml`; Flathub itself still requires a human-authored submission per Flathub policy. See the [delivery runbook](../exec/0018-desktop-release-runbook.md#package-manager-distribution) for credentials, retry inputs and first-party installation.

Scoop Extras discovers updates from `https://release.uniclipboard.app/v1/desktop/stable.json`, not the repository-wide GitHub Latest release, which can be Android or iOS. It uses the Windows x64 updater filename from that feed only to read the version and build; Scoop still installs the matching Windows x64 or ARM64 GitHub portable archive and checks the GitHub SHA-256 list. The generated manifest uses four-space JSON indentation, retains `bin` shims for the bundled `unic.exe` and `unicd.exe`, and directs v1 users to the Desktop setup wizard for an explicit history import.

Scoop Extras and WinGet use `tools/release/windows_submission.py`. The publisher reads the upstream tree, applies only the generated manifests and creates a numbered branch in the verified fork through the GitHub Git API. It never updates the fork default branch. A retry checks the parent, changed paths, contents and PR head. A conflicting branch or closed submission requires review. The publisher checks Stable before creating the branch and before opening the PR. Submission and upstream approval are separate outcomes.

Homebrew Cask retains its Git submission path. If workflow files differ, it requires a fast-forwardable fork before pushing a new branch.

WinGet declares the schema for each manifest type and validates the complete set on Windows before submission. The Chocolatey package declares the required `clipboard`, `clipboard-manager` and `sync` tags. Snap repackages the accepted Debian artifact, excludes its host launcher symlink, and checks the finished archive before upload. The Snap command points directly to the packaged Desktop executable.

The AUR source recipe follows main and uses its checked-in CLI lock. The CLI publication job checks both Linux targets and proposes a compatible newer lock when shared sources differ. The Release checks workflow on a lock PR checks the merge preview against both target packages and runs an Arch source build pinned to the PR head. A maintainer reviews and merges the lock. Preview dispatches pin the workflow commit. Download or integrity errors stop recovery.

Stable source delivery pins makepkg to the same main commit used for both CLI checks. It restores the rolling branch in the public PKGBUILD and .SRCINFO while preserving the computed package version. On a shared-source mismatch it tries newer published CLI builds in descending version order. If none fits, it requests a standalone CLI Alpha release PR, subject to review. If main changes again during that CLI build, the standalone CLI workflow rechecks the pending source request. Only a reviewed CLI PR can start another build. A deferred source job records an `aur-waiting-<identity>` artifact and fails explicitly. On a main lock change, `aur_resume.py` checks the current Stable identity and the originating AUR workflow, then dispatches `source_only` with the original joint run and attempt. A newer `aur-published-<identity>` receipt or an active AUR source job for the same request suppresses recovery. The normal delivery checks still apply. If the waiting marker expires, manual dispatch still requires the joint run’s original Desktop promotion receipt and native acceptance records. Stop if those records are unavailable.

Desktop staging can acquire a published lock from the exact CLI release tag and verifies the manifest, target packages, and shared-source compatibility. A configured CI build record supplies candidate artifacts for an unpublished lock.

The Desktop dispatcher passes `publish=true` to all channels and adds `publish_binary=true` only for AUR. For a verified Stable release, the AUR workflow publishes both `uniclipboard-git` and `uniclipboard-official-bin`. Alpha AUR runs remain previews. Manual runs of `release-aur.yml` default both publication inputs to `false`.

AUR runs the source and binary packages as independent matrix jobs with fail-fast disabled. Each job verifies the release identity. A failed job keeps the workflow red and does not cancel its sibling. The `binary_only` recovery mode requires both publication flags and omits the source job. The `aur-definitions-source` and `aur-definitions-binary` artifacts contain the respective recipe, generated `.SRCINFO` and package archive.

If the rolling source lock is stale during a Stable release, the AUR workflow can publish only `uniclipboard-official-bin` with `publish=true`, `publish_binary=true`, and `binary_only=true`. This path still verifies the accepted binary package and current Stable channel. It does not publish or validate the rolling source package.

`go run ./tools/package -product cli` builds `unic` and `unicd` for the current target. The versioned archive contains those programs and the `uniclip` alias. Unix archives preserve the relative symlink. Windows archives provide `uniclip.cmd`. Development packaging through `make package-headless` and `make package-desktop` remains available and unsigned.

All runtime programs handle `--version` and `--version --json` before initialization. Release builds embed version, build number and source SHA. Development builds report `dev` unless packaging supplies metadata.

CLI assembly uses the existing npm main/platform-package model. `@uniclipboard/cli` pins every optional platform package to the exact `<version>-build.<number>` registry version. Both npm CLI command names use one launcher. The package also exposes `unicd` through a dedicated service entrypoint. [CLI login startup](headless.md#command-surface-and-temporary-transfer) registers the resolved installed `unicd` path. Run `unic service enable` again if that executable moves. The launcher executes the real CLI beside its sibling service. Alpha selects the npm `alpha` dist-tag. Stable selects `latest`. Channel names do not enter package versions.

The declared CLI matrix covers macOS arm64/amd64, Linux arm64/amd64 and Windows arm64/amd64. The Windows arm64 target passed native hosted executable acceptance in distribution run 43408274394. Each target runs its own executable identity acceptance. The CLI smoke retries temporary executable cleanup for a bounded Windows sharing violation after the native processes exit; a persistent lock still fails acceptance. Linux amd64 also runs production headless and packaged release/upgrade process acceptance. Remote native acceptance passed for all five targets in run 42777109814. The [remote verification receipt](../exec/0018-cli-remote-verification.md) records exact source, artifacts and the observed headless retry.

## Desktop staging and package definitions

### Single-target device-test packages

The registered `Build CLI` dispatch accepts `test_target` and `test_format`. Select one of the six native OS/architecture targets; `none` preserves the normal CLI path. `default` selects macOS DMG, Windows setup EXE or Linux DEB. Explicit formats use the existing Desktop format constructor. Target/format mismatches and combinations with distribution, desktop-only, sandbox or native-window requests fail before the native runner starts.

`build-desktop-test.yml` runs one selected native package job, not the six-target release matrix. `tools/package/desktop_test.py` builds the current checkout's CLI, runs native executable/alias smoke, assembles a single-target npm candidate in scratch space, then locks that exact manifest into a development Desktop stage. The existing stager checks native identity and private CLI/service configuration IPC. Only the selected format and its input/hash receipts enter the downloadable `desktop-test-<target>` artifact, retained for seven days.

Checked-in versions, CLI release locks and updater keys remain unchanged. Temporary metadata disables automatic updates, and child build processes do not receive production signing or ingestion configuration. The downloadable file uses a `test-<source>-` prefix; its manifest preserves actual unsigned/not-notarized states. The workflow has read-only repository permissions and no release credentials. It does not publish npm, create a GitHub Release, upload R2 objects or change a channel. These packages retain the existing installation identity; `--development` does not make an installation parallel-safe. `TESTING.md` requires a dedicated machine/account for installer tests; a custom path does not isolate an existing Windows registration. Unpacked archives may use separate folders. Every test launch uses an explicit test `UNIC_HOME`.

The bundle contains one native package, `test-package.json`, `artifacts.json`, exact CLI/stage manifests, `TESTING.md` and a complete `SHA256SUMS`. `desktop_test.py verify` rejects modified bytes, symlinks and extra/missing files. Native version/IPC acceptance is separate from installation and GUI acceptance. See the [single-target receipt and replay](../exec/0018-single-target-test-package.md).

### Production staging

`go run ./tools/package -product desktop -target <os>-<arch> -cli-manifest <file> -output <directory>` delegates production staging to `tools/package/desktop.py`.
The metadata must lock the exact CLI manifest digest, version and build. The stager checks the selected npm package SHA-256/SHA-512, native acceptance fields and both executable hashes before building Desktop.
It copies accepted CLI/service files unchanged. It rejects moving source, changed inputs and existing output directories.
`--development` permits a dirty construction candidate and records that state; it does not establish a release or a separate installation identity.
Use isolated homes for all construction candidates. Version-`dev` executables use the separate development identity and default data directory.

Versioned CLI candidates and Desktop stages link `unic`, `unicd`, `unic-helper` and `unic-desktop` with `-s -w` on Linux, macOS, and Windows.
The linker omits symbol and DWARF debug data before packaging hashes or signs the executables.
Desktop copies the CLI and service executables byte for byte from its locked CLI candidate, so their size follows that candidate.

Desktop packaging uses the platform assets in `app/desktop/internal/appicons`. macOS declares the multi-resolution ICNS through `CFBundleIconFile`. Windows executables embed the multi-resolution ICO and PE `VERSIONINFO` metadata (`Unic` description/product name and numeric version from `release/products.toml`) through architecture-specific `.syso` resources, and the NSIS installer uses the same ICO. Linux native packages and the source AUR recipe install scalable SVG and 48- and 512-pixel PNG icons under the hicolor theme. AppImage carries the 512-pixel PNG at its root. The stage manifest digests each staged icon. See the [asset guide](../../app/desktop/internal/appicons/README.md) for regeneration.

Desktop uses `Unic` in its application UI and launcher metadata. macOS localizes the existing `UniClipboard.app` basename to `Unic`. Linux changes the desktop entry `Name` field and keeps its existing filename, executable and icon keys. Windows NSIS writes the `Unic` uninstall display name to the existing registry key and replaces the previous Start menu entry after it creates the `Unic` shortcut. Windows in-app updates replace the private payload. Running the installer refreshes its Windows shell registration and Start menu entry.

Every Desktop stage also retains the root GPL-3.0 license and `licenses/BOARDUI-MIT.txt`, `licenses/Inter-OFL.txt` and `licenses/REMIX-LICENSE.txt`. macOS stores them in the application Resources directory; Linux and Windows store them with the private payload. The normal immutable stage file manifest hashes these notice bytes, and the format constructors preserve them. A local unsigned macOS application-archive replay verifies the actual archive and native identity/private-service smoke. It does not install or open a GUI.

The format constructor supplies DEB, RPM, pacman packages, NSIS setup EXE, portable ZIP, macOS DMG/application archive and AppImage/update archive entrypoints.
macOS DMG construction (`tools/package/macos_dmg.py`) emits a `ULFO` (LZFSE) disk image with `UniClipboard.app` copied via `ditto`, an `Applications` symlink, a volume icon (`app/desktop/internal/appicons/icon.icns`), the checked-in text-free BoardUI Retina background (`packaging/macos/dmg-background.tiff`, regenerated via `tools/package/macos-dmg-assets.py`), and a programmatically generated `.DS_Store` without Finder GUI/AppleScript automation.
If `hdiutil create` reports `Resource busy`, the packager retries up to twice with a fresh temporary image path. Other creation errors fail immediately.
The writable staging image is hidden from Finder browsing. The constructor detaches it by the device identifier returned at attachment and reports the native error if detachment fails.
Only tested construction/lifecycle states count as acceptance; see the [package delivery receipt](../exec/0018-v2-package-channel-receipt.md).
Native Linux packages require GTK 4.14 or later. On Ubuntu the DEB baseline
is 24.04 LTS. The GTK4 layer-shell library provides the Quick Panel layer
surface on compositors that support it. Ubuntu 24.04 and GNOME can use the
ordinary window path. The receive chime uses mygo audio output.

The strict Snap uses `core24` and the GNOME content snap for GTK4 and
graphics. It registers its Desktop entry and keeps the profile in
`$SNAP_USER_COMMON/unic`. Ubuntu 20.04 compatibility requires native Snap
acceptance with the installed base and content snaps. The existing sandbox
CI runs on Ubuntu 24.04 and covers package and service lifecycle.
Flatpak uses its declared GNOME runtime. AppImage uses the host's GTK 4.14
or later and host audio libraries.
An adjacent `<AppImage>.unic` directory selects the Unic profile through
`UNIC_HOME` when the caller supplied neither `UNIC_HOME` nor `UNIC_PROFILE`.
Desktop roles and the service it starts use the same profile. The launcher
passes its inherited home and XDG environment to system helpers. With only
`.unic` active, helpers use the host environment. The upstream `.home` and
`.config` modes apply their overrides before the launcher runs.

Desktop packages keep `unic-desktop`, `unic-helper`, `unic` and `unicd` together in a private directory. Linux exposes only `uniclipboard` as the graphical launcher, preserving independently installed CLI commands.

Settings > General can expose the bundled `unic` and `uniclip` commands for the current user. macOS and Linux create symlinks in `~/.local/bin`. Add this directory to `PATH` if the shell cannot find the commands. Windows creates a directory junction and `.cmd` launchers in `%LOCALAPPDATA%\Programs\UnicCLI\bin` and adds that directory to the current user's `PATH`.

Installation stops on existing command conflicts or a missing CLI pair. AppImage, Flatpak, Snap, and Nix offer the independent CLI installation command. On macOS, move the application to Applications before installing from a disk image or an App Translocation path. Use the remove action before moving or uninstalling Desktop. The installation receipt identifies managed commands. Removal preserves unregistered and replaced commands. On Windows, it also preserves the user `PATH` entry if unrelated commands still use the bin directory. `desktop_e2e` builds leave the host's bin and `PATH` untouched.

The Desktop builder emits `unic-desktop`, `unic-helper` and the signed
`unic-desktop.roles` receipt together. Windows uses the `.exe` suffix.
The receipt lives beside the binaries on Linux and Windows and in
`Contents/Resources` in a macOS app. Install, update and roll back these
files as a set. The builder seals the Linux payload after linking. Linux
packagers must preserve its bytes. The Nix source build sets the interpreter
at link time. The prebuilt Nix channel uses an FHS environment to run the
original ELF files. On disposable Ubuntu release runners, an AppArmor profile
allows the Nix store's Bubblewrap executable to create the user namespace
for the native launch check. Both Nix packages include Pango in the runtime library
path so Helper can load PangoCairo directly on first Cue display.
Sign the nested macOS binaries before signing the bundle.
Sign both Windows executables before the installer. The receipt identifies
members of one build. Publisher identity still comes from platform signing.

The installed `unic-helper` has no MyGo or BoardUI dependency. Release
packaging marks the Desktop update client for production. The client verifies
that the installation is self-managed and that the parent of the replacement
target is writable before it registers for background updates.

`unic-helper` owns the tray and native Cue window. `unic-desktop` supplies the launcher, GUI, Quick Panel, standalone Cue, Stack and Update roles. The macOS `CFBundleExecutable`, Windows Start-menu and Scoop shortcuts, and Linux desktop entry keep using the launcher without a role argument. Login startup also enters this launcher and reads the saved desktop mode.

The macOS package includes a bundle-relative `Contents/Library/LaunchAgents`
job pointing at `Contents/MacOS/unicd`. The app identifier determines the
job label and Mach service name. Development stages use the development
identifier. Packaging checks the shared agent source against the pinned
CLI manifest before assembling Desktop. The CLI binary keeps its original
signature. Native tests that register jobs use a disposable application
identifier and a private home, then unregister the job before removing
the test bundle.

The tray owns login registration and exposes the update menu command. Its application name and installation identity remain stable across roles and profiles. Profile-scoped activation uses Desktop IPC. The macOS bundle declares `LSUIElement` so the launcher, tray, Quick Panel, Update role, and bundled service start without a Dock icon. The GUI switches to regular activation as it opens its window and returns to accessory activation during graceful quit. Explicit application quit and updater relaunch retire owned Desktop processes. A previous build may leave a moved-aside view process holding its profile endpoint. The launcher can retire that process after verifying its OS executable identity. The Windows NSIS installer (`packaging/windows/installer.nsi`) uses MUI2 with automatic English, Simplified Chinese and Traditional Chinese language selection. Before installing or uninstalling interactively, it checks managed executables in the target install directory and prompts the user to stop those path-scoped running processes (including leftover `.old-<pid>` updater executables) and continue (retrying or canceling if locks remain), while silent (`/S`) and legacy v1 update paths remain non-interactive. Interactive installation finishes with a checked-by-default option to launch `unic-desktop.exe`; silent installs skip GUI pages and legacy v1 updates retain their explicit restart path. Native process and login acceptance remain separate from package construction.
macOS bundles retain `app.uniclipboard.desktop`, while Linux desktop entries, AppStream metadata, Nix, Snap metadata, and Flatpak use `app.uniclipboard.Unic` so the XDG portal app ID does not end in `.desktop`. The Windows installer retains the v1 per-user uninstall registration, checks or stops running owned executables in `$INSTDIR` before replacement or removal, and preserves user data.
Actual v1 installer replacement and GUI behavior of a formally installed package remain unverified. Source-built Windows ARM64 native role/lifecycle acceptance is recorded separately in the [process receipt](../exec/desktop-process-lifecycle.md).

`tools/package/channels.py` renders twelve channel definitions from exact local artifact hashes. Mixed builds, missing inputs, unsafe filenames and modified files fail.
The self-managed Tap retains both CLI Formula and Desktop Cask roles. The AUR workflow builds `uniclipboard-git` from source and repackages a verified Desktop Debian artifact as `uniclipboard-official-bin`. Both recipes require GTK 4.14 or later, GTK4 layer-shell, libXext and libpulse. The binary recipe pins the x86_64 and aarch64 artifacts by SHA-256. The workflow builds the x86_64 package and generates its `.SRCINFO` before any push. Binary publication requires an explicit `publish_binary` dispatch input, a current verified Stable release, and AUR write access.
The renderer records definition hashes and pending publication states. Separate channel workflows consume its output and own submission, signing and publication.
`tools/package/pacman.py` requires an exact package lifecycle receipt, clean production provenance and an explicit signing key environment before repository signing.
The lifecycle attachment entrypoint verifies the package digest and required observations before updating acceptance metadata.

`UNIC_MACOS_SIGNING_IDENTITY` and `UNIC_WINDOWS_CERT_SHA1` let the CLI builder sign executable files before archive hashing and native acceptance.
Desktop signing first verifies distribution signatures on the locked CLI files and signs only Desktop-owned bytes. Real certificate signing is unverified on this host.
The [product manifest](../../release/products.toml) pins the CLI version, build number and manifest digest for Desktop. By default, `fetch-cli` downloads the selected target from the exact public CLI release tag and verifies it against the lock. With `--allow-ci`, a configured CI run ID selects the canonical build artifact and verifies its workflow and source. Without a run ID, `--allow-ci` uses the public release and verifies its complete target matrix and macOS signing metadata before downloading the requested targets.
On protected upstream `main`, the ARM64 macOS CLI build and its smoke check use a disposable VM for matching pushes and manual non-distribution builds. Manual non-distribution Desktop builds use the same pool. Native Desktop acceptance uses the VM for the nightly matrix and manual native runs at the triggering revision. Other platforms and alternate source revisions for native acceptance keep their hosted runners.

Joint Alpha releases, including releases triggered by merging the daily release PR, stage and smoke-test the unsigned ARM64 Desktop bundle in a read-only job on a fresh VM. The release plan verifies the source against the dispatched revision or its ancestors. The hosted signing job extracts the stage with the tar data filter, checks the source, metadata, CLI manifest and binary hashes, and repeats the smoke check before importing the Apple identity. The build host remains a trusted part of the release supply chain. CLI distribution builds, signing, notarization, publication and Stable promotion stay on GitHub-hosted runners.

`build-desktop.yml` verifies the exact CLI lock against the selected source before it starts the six native build jobs. A target failure cancels queued and running targets. The workflow requires all six targets to succeed. Explicit distribution mode imports an ephemeral Apple keychain, signs the Desktop payload, submits a copied bundle to Apple notarization and staples the accepted ticket before final archive hashing, and signs, notarizes and staples the `ULFO` DMG container (`--notarize-container`). Credentials stay in the ephemeral keychain. Cleanup runs after failure as well as success.
Native package smoke keeps version inspection state-free, then explicitly initializes its isolated CLI profile with `unic migrate --initialize-empty --json` before shared-configuration IPC. Discovery HOME, XDG and Windows profile paths remain private. Portable and explicit data directories initialize independently; there is no gate bypass or direct receipt write. Disposable DEB lifecycle acceptance initializes before its first business command and verifies that the receipt survives upgrade and removal.

The primary PR Desktop suite uses the same Ubuntu 24.04 and native GTK 4.14 runtime baseline as the native Linux acceptance workflow. It installs display and recording tools. PR checks run the smoke suite and modified isolated cases in four duration-balanced shards. The nightly workflow runs the full suite in six shards. The runner records a separate evidence artifact for each shard.

The package workflow runs nonvisual packaging and signed-update checks on six targets.
Linux also checks the DEB lifecycle in pinned Debian 13 (Trixie) containers with GTK 4.14 or later.
Direct pull requests compare the original PR paths with the merge preview. A mismatch selects all six targets.
Git counts a rename once and reports both paths for platform selection.
A PR that changes only `dispatch-package-releases.yml` runs the classifier and GitHub Release checks
without platform builds. Editing this page in the same PR preserves that selection. Platform-specific assets select both architectures of each
affected platform. Shared or unknown inputs, incomplete diffs, manual runs and reusable
calls retain all six targets. The package receipts record observed results. These checks do not publish.

### Native application updates

The bundled unicd performs scheduled and manual checks. `internal/desktopupdate` converts the numbered FlareRelease feed into mygo manifests. The app version includes `-build.<number>` so later builds of one product version compare numerically. The Desktop Update role uses the pinned mygo SDK for extraction and installation. The adapter validates the target, archive format, bounded size, SHA-256, raw Ed25519 signature over the archive digest, and the signed embedded `release-identity.json`. On macOS, unicd fetches and verifies the archive. Desktop stages and revalidates the transferred file with its embedded public key before retiring any owned processes. On Windows and Linux, Desktop retrieves and verifies the selected archive directly. Manual and automatic downloads both wait for restart confirmation after verification while the original Desktop continues running. Choosing Later discards the staged archive and leaves the installed version in place for the next launch. Only Restart Now lets the Update role retire the owned Desktop processes, install the update, and restart the launcher. A full download may still be needed after confirmation if the installed base has changed. The Desktop package must lock a CLI build with the [update service endpoints](../contracts/local-service-contract.md#desktop-updates).

Before a channel advances, publication signs and reads back the [numbered update manifest](../contracts/release-contract.md#numbered-desktop-updater-and-delivery). The channel identifies the build and supplies localized notes. Both unicd and Desktop verify the signed artifact selection. The immutable manifest delegates only mirror selection to a separate FlareRelease key. At download time the downloading process requests a short-lived, independently signed list for the exact artifact and a fresh nonce. The updater combines validated regional mirrors with the official origin and GitHub release asset. It ranks sources by first-byte latency plus the time to read the same prefix. A missing, expired or invalid mirror list leaves both official sources available. Failed probes remain last so servers without Range support can still serve a full response.

Desktop and unicd select at most one signed delta for the exact installed build. Each download gets its own mirror lookup, staging file and digest check. The client compares the bounded mygo index with the release-signed identity of the target archive. mygo verifies the files it reconstructs. The first verified download prompts for restart. If reconstruction fails after confirmation, Desktop retrieves the selected full archive directly because the tray may already have retired unicd. A failed preparation cancels that installation attempt. See the [local service boundary](../contracts/local-service-contract.md#desktop-updates).

[The standalone generator](../../tools/release/desktop_delta.py) builds the unmodified mygo codec from the pinned, verified Go module in a temporary directory. It authenticates both archives and checks the reconstructed tree before emitting an unsigned patch. The Desktop workflow requests the latest two eligible promotions from each of Stable and Alpha through the authenticated FlareRelease history endpoint. It deduplicates them and reads the matching catalogues and archives from R2. An unavailable base or a patch over the remaining size budget leaves the full path available. The publisher signs each verified patch and stores the signed selection after its objects. A retry verifies and reuses that selection without depending on the current channel pointers or retained base files.

Registration passes patches separately for digest-specific mirror management. The six full channel records stay unchanged. Deploy FlareRelease migration 0013 and the matching Workers before enabling this path in production. The [release contract](../contracts/release-contract.md#numbered-desktop-updater-and-delivery) covers the signed metadata and deployment order.

The downloader shares a ten-minute deadline across sources. Each transfer stops after 30 seconds without progress. It makes up to three attempts or one per signed source if more are listed. A retry accepts a partial response only at the staged offset and with the selected total size. A full response starts over. A digest mismatch discards the staged bytes. When the last source completes a bad prefix from another source, it gets one additional clean download within the same deadline. The adapter verifies the complete archive before handing it to the installer.

`desktop.update_channel` accepts `stable` (default) or `alpha` and takes effect on the next check. Updater preferences use the v2 data directory. `release/products.toml` selects the durable `update_public_key`; an empty key disables in-app updates. The production private key must use mygo's raw Ed25519 format, independent of existing Minisign/Tauri keys. `go run ./tools/release/update-sign` generates a private key directory or signs archives from `UNIC_UPDATE_PRIVATE_KEY` without logging the private key.
The public Desktop Alpha feed selects the newer build from the promoted Alpha
and Stable pointers. The Stable feed uses only its promoted pointer. Desktop
requests its saved channel, and installing a Stable build through Alpha leaves
`desktop.update_channel` set to `alpha`.

The Desktop release workflow derives the bilingual updater notes from the finalized Markdown changelogs at the candidate's source commit. Each update check selects the release notes using the current `desktop.language`. The adapter sends the Chinese section to mygo for Chinese when the feed includes a translation. Other languages and missing Chinese translations use the English section.

The adapter sends the installed identity as `from=<version>-build.<number>` to the numbered Desktop feed. FlareRelease groups eligible published builds between the installed identity and the selected target under one target-version heading and feature/fix sections. Each bullet identifies its source version and build. Stable feeds include eligible Alpha builds so a Stable user sees changes developed across that release series. The response keeps the target artifact and metadata. Invalid `from` values leave the exact single-build notes unchanged.

The host enables automatic and native-menu updates for direct installations and standalone Windows portable archives with a regular `portable.dat`. System Linux packages, Snap, Flatpak, AppImage, Homebrew-owned bundles and portable archives on other platforms use external updates. Windows ownership receipts take precedence over `portable.dat`, including Scoop's `install.json` and the `update-owner` file NSIS records for winget and Chocolatey. Manual reinstalls preserve the NSIS receipt. Windows portable ZIPs and installers share the same signed updater archive for their target. mygo replaces the owned payload and preserves `portable.dat`, `data/`, the portable README and other unowned files. AppImage self-update remains unsupported by the pinned SDK. Public feed/key provisioning remains a deployment prerequisite.

The tray starts installation-source discovery in the background after the service is ready. Foreground startup continues independently. A manual update request shares in-flight discovery and retries once if the background result is unknown. A timeout or unexpected Homebrew error leaves the source unknown. Desktop requires a packaged update public key and an eligible installation source to register automatic updates or open the native updater. Lightweight background launch detaches unicd before handing discovery and registration to a short-lived helper scoped to that service generation.

The registered CLI build entry can also call `native-desktop-acceptance.yml` to run the canonical history/search/copy native-window case on all six targets. Its screenshots, continuous recording, source/binary hashes and cleanup receipt remain distinct from production installer and real-system clipboard acceptance. Windows arm64 records the pinned Go toolchain's unavailable race detector explicitly.

### Desktop delivery controller

`tools/release/desktop_release.py` acquires six-target candidates only from a successful canonical repository build, checks package/source provenance and assembles the complete 22-artifact catalogue. Production assembly requires native executable identity, macOS code signatures, Apple notarization and native updater signatures. Windows payloads and installers may be unsigned Authenticode for both alpha and stable. Their `signed`, `payload_signed` and `container_signed` fields remain false; release pages explicitly declare unsigned Windows. Test certificates never establish production signing. Raw Ed25519 updater signatures remain mandatory for every updater archive. The publication command verifies the exact locked CLI manifest.

The controller uses the maintained boto3 SDK with create-only conditional R2 writes and byte-for-byte read-back. It checks all existing objects before the first write. Four workers handle independent object checks, missing object uploads and public origin read-backs. It reuses objects whose bytes passed preflight. The catalogue and successful publication receipt remain immutable objects. It checks the deployed FlareRelease contract, authenticates with Cloudflare Access service credentials and registers the six updater archives and any signed deltas through the existing API. The Production environment pins the R2 endpoint. When dedicated S3 credentials are absent, the controller verifies the existing Cloudflare token and derives the SigV4 key in memory for the configured account’s default-jurisdiction endpoint. The read-only preflight compares the full bytes of a known v1 object with its accepted hash and checks both numbered contracts. Numbered Desktop registration accepts up to 640 MiB for all full updaters and patches combined and 512 MiB per artifact. All other formats remain downloadable immutable objects. Registration does not change a channel.

Promotion consumes the immutable availability receipt, requires an explicit channel revision and verifies public numbered identity/updater hashes after the API's compare-and-swap mutation. Stable requires one native acceptance receipt for each of macOS, Linux and Windows. Each receipt binds the catalogue SHA-256 and records passing GUI and lifecycle checks against the exact hash of every artifact for that platform. `release-desktop.yml` defines separate manual read-only preflight, publication and promotion operations. The joint workflow calls publication and promotion after their product gates. `release-cli.yml` can consume an accepted canonical run without rebuilding the locked CLI bytes.

After Stable channel read-back and GitHub Release publication succeed, the
Desktop delivery workflow dispatches a separate Stable documentation run
from the repository's default branch. This applies to both standalone and
joint Desktop promotion. The release summary links the documentation run.
A repeated promotion reuses the run associated with its Desktop release tag.
Dispatch failures leave Desktop package delivery eligible to proceed. Rerun
the dispatch job after a dispatch failure. Rerun a failed documentation
deployment from its link.

#### Recover registration from an existing draft

Dispatch `recover-desktop-alpha.yml` from the default branch after a joint run
fails with a complete Desktop Alpha draft. Supply the original version, build
number, source SHA and catalogue SHA-256 from the draft receipt. Deploy the
matching FlareRelease limit before dispatch. Recovery checks the deployed
boundary with rejected validation requests before any production write.

The workflow runs the current controller against the original source checkout.
It verifies the draft checksums, all catalogue files, native updater signatures
and the attached CLI lock. It reuses the accepted release notes and CLI
publication. It then registers and verifies origin availability, publishes the
existing GitHub draft, verifies and stages all twelve legacy upgrade receipts,
and advances Alpha using the revision from staging.

### GitHub Desktop Release pages

For a new Stable Desktop page, `github_desktop.py` reads every same-version bilingual build changelog through the accepted build from that exact source commit. The page groups items by feature or fix and adds source build attribution to each bullet. `joint_plan.py fetch-stable` exports those historical Markdown files into the source-bound directory. The original Alpha body and `desktop-notes.json` stay tied to the accepted build while the Stable page body changes on promotion. During Desktop and Android Stable promotion (`desktop_release.py promote` and `android_release.py promote`), passing `--source-root` reuses the same `github_desktop.version_changelog()` aggregator to attach `changelog: { en, zh }` to the `/api/channels/{desktop,android}%2Fstable/promote` payload (including already-promoted build backfill when `--forward-only` is set) and verifies exact read-back on `/v1/{desktop,android}/stable.json`, leaving per-build `notes`, Alpha channels, legacy callers without `--source-root`, and iOS untouched.

`tools/release/github_desktop.py` adapts the v1 Release template to independent numbered Desktop builds. The template is `.github/release-notes/desktop.md.tmpl`. It extracts detailed English and Chinese items from the fixed candidate source commit `m["source_sha"]` (`release/changelogs/desktop/v<version>-build.<number>.md` and `.zh.md`, falling back only to the same-version `release/products.toml` build number `<= m["build_number"]` when an earlier failed attempt shifted the build number), expands English items, folds Chinese items under `<details><summary>中文变更日志</summary>`, and links `Changelog Files` to both `blob/<source_sha>/...` Markdown files and the `desktop-notes.json` attachment. For new releases, draft staging generates the `desktop-notes.json` attachment directly from those Markdown bodies. It keeps the headings and list items, removes the build heading, and localizes standard headings in historical Chinese Markdown. FlareRelease registration uses the staged attachment. Resume and promotion operations use the same accepted attachment bytes. Mobile download claims remain outside this Desktop page.

The tag is `desktop/v<version>-build.<number>` and points to the accepted candidate source, independently of the CLI tag. Draft staging attaches the 22 native files, six raw updater signatures, the immutable catalogue, bilingual notes, reproducible page context (`release-page.json`, schema 1) and `SHA256SUMS.txt`. New releases also attach `desktop-cli-manifest.json` with the locked CLI manifest. Historical releases keep their original 32 attachments. Existing bytes and tag identity must match. Missing draft assets can resume. Extra or changed assets fail. Every new upload is downloaded and hashed before accepting staging. Later staging and publication compare GitHub's SHA-256 metadata with the accepted catalogue and page files. An asset without a digest still requires full-byte read-back. Published releases cannot repair missing assets or downgrade from stable to alpha. A Git checkout `--source-root` missing the `m["source_sha"]` commit fails closed rather than reading the checkout working tree, while `tools/release/joint_plan.py fetch-stable` expects a fresh `--output` directory (matching the ephemeral CI runner and shared `release_assets()` downloader) and exports `source/` via `export_source()` by staging the historical `release/products.toml` and bilingual Markdown in a fresh temporary directory stamped with `.source-commit` and swapping `source/` only on success (leaving existing state intact with no leftover staging files on failure). For pre-migration pages whose `source_sha` held the legacy template (`{{NOTES_URL}}`), `github_desktop.py` deterministically matches either the unbackfilled legacy body or the pinned `LEGACY_BACKFILL_TEMPLATE` reconstruction without relaxing arbitrary body validation; `update-body` preserves the first `before.json` snapshot, re-verifies live release state against that initial baseline after slow attachment checks and before each retry (reading back without re-writing if the target body is already live, refusing to overwrite if an operator restored the legacy body after initial read, and acknowledging that GitHub Releases `PATCH` has no server-side atomic CAS), and sends a single-key `{"body": ...}` PATCH.

The existing delivery workflow supports `github-draft`, `publish` and `promote`. It stages or verifies the page before origin/channel mutation. Alpha pages become public prereleases only after origin publication read-back. Stable publication leaves a draft until verified stable promotion, then marks the page as the latest Desktop release. The page context restores the original comparison tag/contributors across workflows. Local `preview --development` produces reviewable files without creating a page; remote operations retain all production signing gates.

The CLI and Desktop controllers search the paginated GitHub release list by exact tag to find both drafts and published releases.

`e2e/packaging/github_release.py` drives the real GitHub CLI and release subprocess against disposable loopback HTTP endpoints. Its report and checksums establish process/transport behavior only. It does not create a real draft or public GitHub Release.

`sandbox-acceptance.yml` runs actual Nix, Flatpak and strict Snap construction/execution on both Linux architectures. The harness overrides source acquisition with the exact verified pre-publication DEB; generated runtime/build steps remain unchanged. Missing runtimes, namespace failures or confinement failures fail the job. The prebuilt Nix launcher runs the original Desktop ELF files in an FHS environment. It supplies GTK libraries, including `gtk4-layer-shell` for the Wayland Quick Panel, without modifying either sealed executable. The source-built flake puts these libraries in both the launcher environment and the private Desktop binary's RUNPATH, so direct autostart launches can resolve them. The Nix build checks guard both supported launcher paths; these checks do not exercise a live compositor. The locked private CLI pair remains unchanged. The process harness verifies real private CLI/service IPC and bounded shutdown inside each environment. These nonvisual process checks do not establish clipboard, file/network, refresh or sandbox GUI acceptance.

## Desktop alpha and stable upgrade from 1.6.2 and 1.6.2-alpha.2

Keep the existing compatible legacy offer in place when promoting the first
GTK4 build. The legacy Linux offer selects by platform and architecture and
cannot filter hosts by GTK version. Offer the Snap separately on Ubuntu 20.04
after native acceptance. Stage a new legacy offer only after the Linux package
is compatible with the old hosts or the legacy offer can enforce its runtime
requirements.

FlareRelease can offer the selected 2.x `alpha` or `stable` build to Desktop
`1.6.2` and `1.6.2-alpha.2` when the old client requests `/alpha.json` or
`/stable.json`. Each offer uses separate Minisign signatures and the six exact
published GitHub Release assets for that build (`alpha` requires a published
prerelease; `stable` accepts either an accepted prerelease prior to promotion
or an already-promoted stable release, and always rejects drafts). The numbered
native feed continues to use raw Ed25519 signatures.

The signed macOS bundle retains the old `Contents/MacOS/gui-go` launch path
and accepts the old restart flags through that path. The Windows installer
accepts the old updater's passive invocation for an existing
`1.6.2` or `1.6.2-alpha.2` installation. It waits for the old files to become writable
before replacement and relaunches without passing the old flags. On Linux, the
legacy updater replaces an AppImage in place. The package manager continues
to own DEB and RPM upgrades.

Run **Prepare legacy Desktop offer** (`.github/workflows/prepare-legacy-desktop-alpha.yml`,
selecting `channel: alpha` or `channel: stable`, defaulting to `alpha`) after
publishing and registering the candidate, or manually to backfill an
already-published stable release. It binds the offer to the authenticated
registration digest. It downloads the exact release assets, matches the GitHub
catalogue to the origin publication receipt, and signs the files with the
pinned v1 signer. The workflow tests both source versions on all six targets.

The combined `darwin-aarch64` job can run in a disposable Apple silicon VM.
Before setting `UNIC_MACBOOK_LEGACY=on`, provision Go, Python 3.13 and `gh`
in the guest and allow the `legacy` role for job `native` in the external
controller. Accept only `workflow_dispatch` on protected upstream `main`
from `release-cli.yml` or `prepare-legacy-desktop-alpha.yml`. The label is
`unic-mac-<run_id>-<run_attempt>-legacy`. Joint Alpha and Stable runs use
the release plan's validated commit, including an ancestor of the dispatch
revision. Manual verification uses the dispatch revision. Recovery runs,
signing and staging stay hosted. Unset the opt-in or set `UNIC_MACBOOK=off`
to restore hosted scheduling for new runs. Cancel queued jobs separately.

The native jobs verify the old and new signatures, replace an isolated
installation, verify the restart entry and explicitly migrate synthetic
clipboard history. The Windows replacement check uses the version and build
number from the signed candidate offer to verify the installed Desktop
executable.

Enable the workflow's optional `stage` input to verify the source version,
target, channel, candidate hash, and registration digest in all twelve upgrade
receipts. The staging job verifies the ready origin registration and writes the
offer using a create-only R2 operation at
`_control/desktop-legacy-alpha/<manifestDigest>.json` (for `alpha`) or
`_control/desktop-legacy-stable/<manifestDigest>.json` (for `stable`) in the
release bucket. Its receipt records the offer hash, target channel, R2 key, and
the observed channel revision (`/api/channels/desktop%2Falpha` or
`/api/channels/desktop%2Fstable`). The numbered channel promotion activates
that offer (and FlareRelease `/stable.json` checks `desktop-legacy-stable`
first with fallback to `desktop-legacy-alpha`). Staging leaves the current
offer available. Roll back the numbered channel selection to restore the
previous offer, or remove the selected offer object to stop new offers.

## v1 upgrade notice and migration

The [migration resilience runner](../../e2e/release/MIGRATION_RESILIENCE.md) checks the target read-only after the importer exits. When neither a WAL nor a rollback journal exists, it opens the offline database as immutable so macOS SQLite can verify it without creating a WAL. When a journal exists, normal read-only access preserves visibility of committed WAL records. The runner closes each connection before restarting the importer or service.

The CLI checks known v1 paths only when stderr is a terminal and `--json` is absent. It performs directory stat calls; it does not open credentials or a database. A default v1 directory or the active `UC_PROFILE` directory triggers the warning. Missing paths and regular files remain silent. Custom and portable profiles outside these locations require explicit `--source` selection.

The warning explains v1 incompatibility and points to migration help, preflight and import commands. It does not request acknowledgement or migrate automatically. `unic migrate --help` prints a concise read-only guide before opening any profile, while bare `unic migrate` runs offline import directly using the default v1 source and active target.

CLI archives and npm platform packages include the migration importer within `unic`. Explicit migration runs in-process without starting the service. The importer keeps source data unchanged, verifies reopened target content and resumes by record identity. Partial migration returns 3. The importer fills unset display name, theme, anonymous usage-event, and tag presentation settings. All peers must use v2 and pair again with new device identities and trust relationships. See the [preference contract](../contracts/history-contract.md#v1-preference-preservation).

The importer encodes Windows drive paths as absolute SQLite file URIs (`file:///C:/...`), retaining read-only/query-only access. A drive letter must not become the URI authority. The [unsigned Windows receipt](../exec/0018-unsigned-windows-acceptance.md) records the native replacement and frozen-history acceptance boundary.

The packaged-process E2E uses a temporary home, pseudoterminals and fixed encrypted Rust fixtures. It checks fresh-install silence, directory detection, JSON output, offline help, read-only preflight, partial results, source hashes and idempotent repair/retry. It never reads a personal v1 profile or system credential.

## Build, publication and promotion

Git attributes require LF checkout bytes for release TOML metadata on every platform. Metadata digests cover the original file bytes. The real Git checkout regression enables `core.autocrlf=true` and verifies that checkout preserves the canonical metadata bytes before building candidates.

`build-cli.yml` runs on scoped pushes to `main` and accepts manual dispatches and reusable release calls. Explicit distribution builds import the existing Apple certificate into a temporary keychain, sign CLI executables before hashing and remove the keychain after construction. Its callers provide an exact source SHA. It checks the metadata digest, source identity, required target set and native executable receipts before `npm pack`. CI builds do not publish.

### Release issue notices

[`release-issue-notices.yml`](../../.github/workflows/release-issue-notices.yml) listens for
GitHub Release publication and promotion. GitHub suppresses release events created
with `GITHUB_TOKEN`, so Desktop, Android, iOS and CLI publishers also dispatch
`release-issue-notices` after publication. The notification job runs from the
default branch and reads the published page by tag. Dispatch failure does not
block distribution. CLI build records currently contain no changelog citations.

[`issue_notices.py`](../../tools/release/issue_notices.py) resolves direct issue
references and follows merged PRs to their GitHub closing links and explicit
issue references such as `Refs #123`. It ignores contributor credits and foreign
repositories. It reads both languages and deduplicates by issue, release ID and
preview or stable stage. A preview invites the reporter to test. Stable comments
use the issue's bug or enhancement label when available. These comments never
close issues or supply DevLoop publication receipts.

When `CODEX_API_KEY` is configured, the job checks out only the documentation
from the release tag in a separate directory. The script and
[selection prompt](../../.github/prompts/release-issue-guidance.md) come from
the default branch. [The selector](../../tools/release/issue_guidance.py)
ranks passages in the issue title's language using the title and the first
2,000 characters of the report. It sends the public title, tag and up to 16
passages to the configured Responses API (`CODEX_API_ENDPOINT` and `CODEX_MODEL`).
The issue body stays on the runner. Only a valid passage number can append the
original text and a preview or stable documentation link. Missing documentation,
no match, invalid output and API errors leave the base notice intact. Allow
up to 20 seconds per request and 90 seconds total for optional guidance.

Preview recipients with authenticated read access using
`python3 -B tools/release/issue_notices.py --tag desktop/v2.6.0-build.7`.
Rerun a failed notification job to skip completed comments. The
[offline replay](../../e2e/release/README.md#release-issue-notices) exercises both stages.

### PR check trigger boundaries

PR checks classifies the full merge-preview diff and runs the repository documentation check on every pull request. Changes limited to release metadata and changelogs also run the release checks. They normally skip the Go race tests, independent race audit and Desktop jobs.

| Workflow | File | Trigger scope |
|---|---|---|
| PR checks | `.github/workflows/pr-checks.yml` | All pull requests and merge groups. Classification gates Lint, Go race tests, production headless E2E, the [unified service and Desktop memory checks](desktop-benchmark.md#fixed-native-memory-checks), the [clipboard latency gate](desktop-benchmark.md#clipboard-latency-gate), and four-shard Desktop E2E smoke plus changed isolated cases. Pushes to `main` use path filters. Manual dispatch runs all core checks. Full Desktop E2E, DesignSpec, and native acceptance also run nightly. |
| React Doctor | `.github/workflows/react-doctor.yml` | Advisory scan for PRs that change Expo, the BoardUI React reference, the docs-site application, or the workflow itself. PR path filters skip README and AGENTS files, docs-site content, and public assets. Every push to `main` runs a full scan. |
| CodeQL | `.github/workflows/codeql.yml` | PR checks on `main` select languages by source extension and skip analysis for documentation or release metadata alone. Unclassified changes select all languages. Matching pushes to `main`, weekly runs, and manual runs use the full matrix. |
| Build CLI | `.github/workflows/build-cli.yml` | Builds and accepts complete candidates on matching pushes to `main`, manual runs, and release calls. |
| Package process acceptance | `.github/workflows/package-acceptance.yml` | The ARM64 macOS packaging job uses a disposable VM for same-repository PRs and a hosted runner for forks. When the matrix selects macOS ARM64, a separate GitHub-hosted macOS job runs signed update acceptance so LaunchServices can restart the restored app and record its build. Runs independently on PRs that change Desktop packaging, installers, updaters, app icons/license assets, the Desktop release-note template, Desktop packaging/release workflows, or `tools/ci/pr_changes.py`. Direct PRs classify the merge-preview diff to run the classifier and `github-release` with zero platform builds for a dispatch-only change, whether or not this page also changes, affected platform targets for platform-specific or mixed changes, and all six targets for shared/uncertain/incomplete diffs, `workflow_dispatch`, and `workflow_call`. |
| Mobile build and acceptance | `.github/workflows/check-expo.yml` | `app/expo/**`, `e2e/mobile/**`, shared mobile flows, `.codex/config.toml`, `bindings/**` and core Go packages transitively imported by `bindings/` (excluding desktop/service-only `internal/*` packages and `release/products.toml`). PRs run binding, Engine boundary, E2E collection, MCP discovery and Expo bundle checks. Expo, mobile runner and workflow changes also run Android demo-shell acceptance. Matching pushes to `main`, scheduled runs and manual dispatches run full simulator and emulator acceptance. |
| Nix flake check | `.github/workflows/check-nix.yml` | `flake.nix`, `nix/**`, `go.mod`, `go.sum`, `packaging/linux/**`, Desktop icons/assets and workflow changes. Also runs weekly in the upstream repository, because the flake has no `flake.lock` and a nixpkgs change can break the build. |
| Nix vendorHash check | `.github/workflows/check-nix-vendor.yml` | Any `*.go` file, `go.mod`, `go.sum`, `flake.nix`, `nix/**` and workflow changes. Builds only the vendored Go modules of both Nix packages, so a stale `vendorHash` fails in the pull request that causes it. |
| Docs Check (`docs-site`) | `.github/workflows/docs-check.yml` | `docs-site/**` and workflow changes. |
| Repo docs check | `.github/workflows/repo-docs-check.yml` | Called by PR checks for pull requests and merge groups. Also runs after pushes to `main`. Checks documentation links, architecture freshness, and [review trailers](README.md#verification). |
| Release checks | `.github/workflows/release-checks.yml` | `release/**`, `daily-alpha` / `prepare-release` / `prepare-ios-appstore-notes` / `submit-ios-appstore` / `promote-ios-stable` / `release-on-merge` / mobile release workflows, prompt/templates and `tools/release/{prepare_release,mobile,desktop_release,github_desktop,android_release,fdroid_submit,ios_profiles,ios_appstore_changelog,ios_appstore_submit,ios_release}.py`. Runs the release issue notification replay, metadata, notes, and branch validation (`tools/ci/validate_release.py`) plus `daily_alpha.py`, `prepare_release_test.py`, `stable_promotion_changelog_test.py`, `mobile_delivery_test.py`, `fdroid_submission.py`, `ios_testflight_notes.py`, `ios_testflight_distribute_test.py`, `ios_appstore_changelog_test.py`, `ios_appstore_submit_test.py`, `ios_flarerelease_test.py`, and `ios_stable_promotion_test.py`. |

CLI and service changes run production headless E2E when the classifier selects them. Tests and benchmarks compile the binaries they exercise. Product builds and package acceptance run in their dedicated workflows. Use a standalone Build CLI run for a `cli-npm-candidate` artifact that the Desktop lock tool can acquire. A first-attempt PR run cancels superseded first attempts on the same ref. Reruns use separate concurrency groups.

The [planner](../../tools/ci/pr_changes.py) verifies the PR checkout and both parents against the event. Strict Lint uses the first parent. The planner compares the original PR paths with the first-parent preview paths. It counts both sides of a move and checks the rename-aware file count separately. Invalid event revisions, unreadable branch rules or unavailable PR path sets fail detection. When the event base differs from the first parent, update the PR branch from the target and check the new preview. Do not reuse a result from the old event. A count or path mismatch selects full core coverage. The planner takes case paths from both sets. It adds only cases that still exist and are registered as isolated in the preview. An invoked package workflow selects all six targets if it cannot verify its comparison. Standalone workflows keep their own path filters. Package acceptance includes its legacy Desktop offer test. Main pushes can reach detection for root Go files, the recorder plan, macOS settings resources and contract test vectors.

Workflow trigger checks, the dependency graph replay and Desktop catalogue
verification run in parallel with detection. The comparison plan also starts
the ownership, evidence and audit controls alongside the selected tests.
The final report requires every planned job, including these controls.
Use the [timing guide](../../tools/ci/actions-trace.md) to distinguish local
push time, workflow creation, job waits and setup time.

The [Ubuntu preparation action](../../tools/ci/pr_linux/action.yml) reuses
downloaded packages by hosted image version, architecture, dependency profile
and installer revision. The nightly Desktop suite and independent race audit
populate the desktop and font caches on the default branch. An installed
profile requires no network. The PR smoke builder primes the cache for its
consumers. On a hit the installer verifies archive checksums, installs the
local files with dpkg and checks the complete requested profile. A cold or
unusable cache uses bounded mirror downloads. The shared installer is a root race input even though it lives in
the Desktop tree.

PR checks compile the Desktop UI race test executable once per candidate.
The UI and DesignSpec shards download it from the same workflow run, start
separate processes in the package directory and stream results through
`go tool test2json`. Standalone DesignSpec runs compile from their selected
source. PR smoke builds the race-enabled Desktop pair, CLI and fixture daemon
once. Each shard verifies the source, toolchain and binary identities, then
copies programs into private installations. Different tag sets still build
independently. The smoke timing table assigns each selected case to exactly
one nonempty shard. Receipts must agree on the shared binary digests.

Go receipts record package and top-level test seconds. The
[Engine executor](../../tools/ci/pr_engine.py) enumerates the compiled
binary and partitions its tests over three processes. The slowest tests
in the [timing sample](../../tools/ci/pr_engine_timings.json) go first.
New tests receive a one-second weight. The wrapper preserves detector and
timeout flags, forwards every worker's output to the Go test driver and
fails on any worker failure. The independent audit checks each worker's
read log and combines observed inputs. Scheduled audits retain the original
single-process execution. No selection approval follows from timing data.

The [DesignSpec partitioner](../../tools/ci/pr_design.py) assigns each
registered contrast scene with both themes to one of three PR shards.
The [scene timing sample](../../tools/ci/pr_design_timings.json) sums both
themes per scene. A new scene gets the largest recorded weight. The interaction shard runs all remaining
contracts. The evidence checker reconciles scenario IDs and pass outcomes
with the registry. It records scenario times without exporting arbitrary
subtest names.

The [inventory](../../tools/ci/pr_inventory.py) reads the Go race build inputs and
uses the Go parser to enumerate top-level tests. The Desktop runner owns
case IDs and shard assignment. The [report](../../tools/ci/pr_evidence.py)
checks Go JSON results and Desktop smoke manifests against that inventory
and verifies dependency job outcomes. Each report shows the original and
preview diff totals when available, the effective race list, the planned
shards, observed results and missing package and test outcomes. The JSON
includes per-path changes for both comparisons. Missing or unexpected tests fail
verification. Explicit test skips are separate from missing results. Other
jobs retain job-level evidence. A partial rerun can carry successful receipts
from the same candidate and workflow run. When GitHub copies a successful job
after it finished, the report matches its name, start and finish times to the
original execution. It keeps that execution's receipt and excludes the copy
from rerun timings. A new execution needs its own receipt. See the Actions summary and
`pr-test-report-<attempt>` for the JSON and Markdown results. The default-branch
memory reporter updates a single bot comment for a uniquely matched open
PR at the tested head. It checks the report run, attempt, head when available
and count bounds before publishing the summary. Run `python3 -B tools/ci/pr_evidence_e2e.py` to replay the local report
checks on two real packages.

Use the [runtime inputs](../../tools/ci/pr_owners.json) for tests that read
files outside their package or build executables. Each owner is a package
directory, `job:headless`, `job:desktop-e2e` or `job:bench_memory`. `inputs` are tracked files or trees with a
trailing slash. `builds` are executable package directories. Changes to a
binary's production dependencies reach its process consumers. A new dependency
can activate headless, Desktop smoke or both Desktop UI shards and DesignSpec
even if no directory rule selected them. Explicit Desktop smoke exemptions
and the merge queue's integration deferral still apply. The existing
Desktop registry owns scenario IDs. Run
`python3 -B tools/ci/pr_selection_e2e.py` to replay ownership checks.

The [source scanner](../../tools/ci/testinventory/inputs.go) inspects active
Go test files. Resolvable cross-package paths and build targets require an
owner. A parent test that opens a nested package's files must declare the
dependency. A tree declaration covers the directory and its contents.
Unknown file reads and commands retain the consuming package within
the existing scope. The report records source locations. An invalid declaration
requests broad execution and fails verification. Unbuildable inventories and
inconsistent native catalogues fail detection. Source scanning cannot infer
the meaning of assertions or every runtime read through a helper.

The [Engine review](../../tools/ci/pr_engine.py) binds all top-level
`engine/*_test.go` sources to the declared runtime files and build
targets. Review includes test helpers, the `go list -deps .` boundary
check, child copies of the test executable, private temporary files
and environment-gated workers. The package graph includes the real
Link Preview executable and its imports. The input list includes its
schema, the Lua examples and the original-image fixtures, which also
belong to `internal/nativeboard`.

During an independent full run, the Go test driver records Engine file
operations in a private temporary directory. Every declared input group
must be opened. An unexpected repository read or missing evidence fails
the audit. Publish only the declared groups and counts. The Go log
cannot observe arbitrary system calls or child-process reads. Keep
process targets explicit and verify their callers separately.

Only a change with at least one Desktop Go source in the active graph
can omit Engine from the root race list. Every other path must be a
Desktop Go input, a selected isolated Desktop case or verified companion
text. An import, test dependency or runtime input always retains Engine.
The reviewed sources and declarations must match. Upstream changes outside
Desktop and documentation since the last independent audit restore Engine.
Missing validation keeps the original scope.

Changes to `tools/ci/pr_*` or `tools/ci/testinventory/**`, including new
files, require broad coverage. Verified direct PRs with these changes,
without a diff fallback or ownership errors, also run a strict subset
of the broad Go list on the same candidate and target. This comparison
uses representative inputs even though the selector change itself requires
full coverage. Each side disables Go test result caching. The report compares
package and test outcomes, including skips, and lists excluded failures.
The comparison does not contribute a second time to totals. Runner seconds
and queue seconds are sums. Elapsed time covers the completed jobs in the
current attempt before reporting. See the [rollout evidence](../exec/0074-test-selection.md).

The [impact calculation](../../tools/ci/pr_impact.py) keeps the original
race list and the effective package list. A verified direct PR may use a
strict subset on Linux amd64 with cgo and the default Go flags. Set the
repository variable `PR_CHECKS_FULL=true` to request broad PR checks.
The [independent race workflow](../../.github/workflows/go-race-audit.yml)
enumerates the full root module without the incremental list. It excludes
the separately sharded UI package. It runs nightly at 18:23 UTC and on
demand. PR checks request it for manual runs and selector comparisons.
For other PRs the plan must select Go race tests in the current run.
The planner then selects every `release/` branch and PR heads with a SHA
ending in `0` (about one in sixteen). Merge queue preflight defers the
race tests and skips this audit. The workflow uses the plan's `audit`
output. The audit grants no release or merge permission.

The [health check](../../tools/ci/pr_validation.py) reads Actions history
only for an eligible strict subset. Narrowing requires the latest completed
scheduled or manual full audit on the default branch to pass on its first
attempt within 36 hours of creation. Its source must be an ancestor of the
PR base and the checked policy files must match. The reader pages through
the 30-day rerun window preceding that audit. It uses update times to catch
late attempts, including selector comparisons outside the SHA sample.
It checks the jobs across attempts to distinguish actual audit or comparison
runs from skipped jobs on failed or retried PRs.
Incomplete history, a timeout or an unsuccessful or retried sample since
audit creation keeps the original scope. A later fresh full validation
restores eligibility. The report lists failing packages
outside the incremental selection and any outcome differences for review.

The executor checks the original list independently. An invalid list runs
the original scope when available and fails the job.

| Level | Race coverage |
|---|---|
| L0 | Verified production, test and runtime consumers plus opaque readers, subject to the Engine review above |
| L1 | Retain the Desktop boundary for a verified local source move, unresolved local inputs or separate job policy |
| L2 | Root race scope for other structural changes and uncertain root inputs. Preserve the existing event policy outside direct PRs. |
| L3 | Broad applicable checks for selector or global changes, inconsistent counts or invalid owners |

A missing required path set or checkout mismatch stops detection.
Production imports propagate through callers. Test-only imports, external tests and test embeds stop at the test
owner. A Desktop-only move keeps the complete Desktop list when the PR
is current with its base and both trees contain only in-scope consumers.
The planner checks the old and new source paths with the Go toolchain,
declared runtime inputs and separate jobs. It requires ordinary Go files
and successful independent validation. A deletion without a matching
rename, a changed build constraint or an incomplete proof keeps root
coverage. Unclassified inputs retain broader coverage.

A companion document may leave the Go selection unchanged when both
the original and merge-preview diffs show an in-place text edit to a
regular, non-executable file. This applies to direct Markdown children
of `docs/architecture` and `docs/contracts` and to section articles in
the English and Chinese documentation site. A known reader, import or
embed still selects its consumer. The Desktop case catalogue also needs
a changed isolated case in the smoke dispatch. The CLI catalogue,
new documents and binary inputs have no such exemption. The existing
Desktop component exemption applies to smoke only. It does not veto
Go dependency selection or disable UI and DesignSpec checks.

Run `python3 -B tools/ci/pr_impact_e2e.py` to compare every compiler input
against the dependencies of the test binaries for the current race target.

The `pr-checks-plan-<attempt>` artifact records revision and tree IDs, the run and attempt, comparison counts, fallback reasons, job scopes and Actions outputs. Check the original scope in the Go job summary and the effective scope in the evidence job summary. An unknown input without a separate owner selects broad core coverage. Root-module Go files select Lint and race even outside the usual directories. Changes to the strict lint configuration select Lint. The CJK installer selects Go race, both UI shards and full DesignSpec.

After successful detection and evidence upload, the workflow runs `python3 -B app/desktop/e2e/run.py catalog --check`. This checks the generated case table even when the diff selects no Go race tests or a queue defers smoke to the merge group.

Go settings tests read the macOS SettingsSchema resources. Headless acceptance uses the mirror fallback fixtures and runs the Text Tools module tests separately from the root module. Neither fixture alone selects memory checks. The local DERP server affects both headless acceptance and service memory. Source capture feeds both memory workloads.

Desktop smoke builds the CLI, runs `tools/i18ncheck` and uses the Loopback plugin. A change confined to `*_test.go` files in either command does not select smoke. These tools and Loopback alone do not select Desktop idle memory. The file clipboard in `internal/testboard` affects both smoke and Desktop idle memory. The UI race shards cover direct imports of `relayclient`, `relaycrypto` and `rendezvous`. These transport changes alone do not select Desktop smoke or idle memory.

The workflow also supports GitHub's `merge_group` event. When a branch ruleset requires a queue, the PR workflow runs the SQLite schema check for Go changes. The merge group runs the affected integration tests and reuses the docs-site, Linux metadata, and release tooling checks.

Run `python3 -B -m unittest tools/ci/pr_changes_test.py` for the classifier and independent workflow filters. Run [the workflow replay](../../tools/ci/pr_checks_e2e.py) with `python3 -B tools/ci/pr_checks_e2e.py` for Git previews, Actions output bindings, smoke shard numbers, UI shard names, the package selector in an offline Go module and the result script with simulated job results. This replay does not prove UI test regex coverage or DesignSpec shard membership. The local report in `.build/pr-checks-e2e.json` covers selection. Check the job names, conclusions and individual shard receipts for the exact hosted run and attempt.

`Go race tests` excludes `desktopui`, which has separate shards. A direct PR that selects Go tests can start from the Desktop package set when it changes at least one path under `app/desktop/` and both comparisons satisfy the following rule. Every path outside Desktop must be an in-place text edit to an existing regular Markdown file directly under `docs/architecture/` with unchanged mode. An added, removed, moved or binary page, a symlink or any other outside input restores the root set. This exception applies only to Go race. For example, adding an architecture edit to a Desktop component change keeps Desktop race and selects smoke.

The original Desktop package set includes `tools/uipreview/cmd/recorder` because its page consistency test reads Desktop sources directly. The job checks production, test and external test imports with `go list -race`. An outside importer restores the root package set. An incomplete listing or a missing recorder fails the Desktop selection. See the [selection audit](../exec/0073-pr-checks.md) for the rollout evidence and a replay command.

Direct PRs confined to Go component files directly in `app/desktop/internal/desktopkit/` skip Desktop smoke unless they change `acceptance_test.go`. See the [Desktop E2E rules](../contracts/desktop-e2e-contract.md#entry-and-catalogue). PRs that select Desktop UI tests run two `Desktop UI race tests` shards for the non-DesignSpec UI tests. Selecting UI race also selects the default DesignSpec matrix unless full coverage applies. Smoke alone does not select DesignSpec. Changes to layout, themes, fonts, shared UI, DesignSpec fixtures, or global build inputs select the full matrix. Nightly Desktop acceptance uses the same full matrix. Standalone runs use six processes for light laws, dark laws, popup stability, interactions, hover sweeps and remaining tests. Full PR runs also assign the interaction contrast sweep to three separate processes. On failure each shard attempts to upload annotated screenshots if available. The `Test` job compares the race, UI race and DesignSpec results with their selections. It also runs for DesignSpec alone and requires the unselected dependencies to be skipped.

The [PR checks audit](../../.github/workflows/pr-checks-audit.yml) and [manual skill](../../.agents/skills/unic-pr-checks-audit/SKILL.md) share the [ci-audit-state ledger](https://github.com/UniClipboard/UniClipboard/tree/ci-audit-state). On main pushes, daily and on dispatch, automation checks for the next multiple of ten merged PRs. Manual runs can review part of that group early. Both take the oldest unreviewed main merges in merge-time and PR-number order. Three early reviews leave seven for the automatic run.

The ledger branch contains only audit data. Each write requires its previously read branch tip. The collector reserves the PR numbers in `cursor.json` before requesting diffs. An abandoned claim expires after 30 minutes. A saved review resumes without calling the model. Issue publication requires a separate reservation and checks the batch marker across open and closed reports. An uncertain submission without a matching issue requires manual reconciliation as described in the skill. The final commit advances the cursor and adds `batches/NNNNNN.json` together, including PR numbers, head SHAs, run attempts, review time, findings and optional issue URL. Restore a missing branch from its confirmed tip before resuming. Labels carry no progress data.

The workflow sends bounded diff excerpts, final-head job attempts, current CI rules and triage context to the configured Responses endpoint using `CODEX_API_KEY`, optional `CODEX_API_ENDPOINT` and `CODEX_MODEL`. The model has no tools. Validated findings produce one triage issue per batch with `ci:pr-checks`, `enhancement` and `status:triage`. Clean reviews advance without an issue. Temporary evidence artifacts expire after 30 days. Run `python3 .agents/skills/unic-pr-checks-audit/scripts/replay.py` with DevLoop installed for an offline replay and inspect `.build/pr-audit-replay.json`.

Full DesignSpec runs give popup stability its own process and receipt.
The light and dark law shards and the remaining tests run separately.
Smoke runs keep all DesignSpec tests together.

The Go race, Desktop UI race, and DesignSpec jobs install `fonts-noto-cjk`
using only the runner's Ubuntu distribution sources. The font setup keeps
APT signature verification enabled and leaves the runner's source files intact.

Package process acceptance runs the GitHub, R2 transport, and 11-channel `dispatch-package-releases.yml` step replay (via `e2e/packaging/product_dispatch.py` with an isolated `gh` shim validating run/attempt inputs, AUR-only `publish_binary=true`, and failure propagation) on the Ubuntu runner with GitHub CLI installed. It uploads the transport receipt with the GitHub release checks. The Linux containers run format construction and package lifecycle checks when selected.

The repository CodeQL workflow uses the `code-quality` query suite for C#, Go, Java, JavaScript/TypeScript, and Python. Go uses autobuild. Buildless Java analysis excludes Kotlin. Review its SARIF results in GitHub Code scanning. Keep GitHub-hosted Code Quality disabled while this workflow is active to avoid duplicate analysis.

`release-cli.yml` supports alpha and direct stable publication. When `candidate_run_id` is supplied, the CLI record job acquires the canonical candidate directly. Otherwise the workflow checks for a durable record for the selected version/build and restores its exact package files when it exists. It awaits the reusable build when no record exists. It stages the manifest and packages in a draft GitHub release before publishing to npm. The product tag is `cli/v<version>-build.<number>` and must reference the accepted source SHA. Existing assets are compared and never overwritten. Incomplete staging fails before npm publication, and recovery requires the original candidate artifacts.

Public npm operations require clean source, GitHub Actions OIDC and npm with dist-tag OIDC support. Every package must authorize the exact release and promotion workflow identities. Packages may require an initial owner-controlled bootstrap before trusted publishing can be configured. Configuration is a deployment prerequisite, not proof supplied by local acceptance.

Publication validates every local archive and every existing registry version before the first mutation. Up to three platform npm mutations (`publish` or `dist-tag`) run concurrently, while all platform packages poll registry read-back concurrently so asynchronous registry processing does not block remaining uploads. The main package runs only after every platform's integrity and tag pass registry read-back. A tag write is required only if the tag differs from the selected build. Platform worker results are recorded in manifest order. A durable record becomes public only after a real availability receipt passes validation.

`promote.yml` currently offers CLI only. It downloads the requested durable manifest, verifies all existing npm package integrity values and moves the exact package set to `latest`. It does not rebuild, pack or upload. It retains alpha. Both mutating workflows share one CLI concurrency group.

Registry reads request cache revalidation. The controller polls for each package
version and each required tag update with a separate 15-minute deadline.
A visible package version with conflicting integrity fails immediately.

Retries preserve exact identity and reject integrity conflicts. An older build cannot replace a newer selected build. Known v1 alpha/beta/rc tags may advance only to a strictly higher product version. Unknown or same-base legacy tags require review. npm changes across packages are not atomic; a partial failure has a failed receipt and can be retried with the same candidate. External writers outside the workflow concurrency group remain an operational constraint because npm does not expose a compare-and-swap tag API.

### Alpha release timing and caches

Once the signed CLI candidate is locked, the joint workflow runs CLI delivery and Desktop construction concurrently. Desktop publishes after its own build and signature checks. Legacy Alpha upgrade acceptance consumes that registered build before Desktop promotion. Start timing each product at the first relevant release dispatch, including a shared CLI build when needed. Stop each timer at its public read-back. The joint timer ends at the later result. Include runner queue time, retries and required upgrade acceptance in the P95 target of under 20 minutes.

CLI assembly, publication and promotion share the pinned npm download cache. Desktop delivery uses the pip cache keyed by its requirements. Linux Desktop packaging restores downloads per target and tool lock, reusing entries for unchanged SHA-256 values. The installer checks every download against the current lock, including cache hits, and replaces corrupt entries with verified bytes. Publication still uses the accepted immutable candidates and destination read-back.

## Invariants

- Product version and build number identify immutable bytes. Channel selection is external metadata.
- A CLI candidate contains the complete declared target set before publication.
- Required packages have exact dependencies and verified SHA-256/SHA-512 identities.
- Missing, conflicting or incomplete candidates fail before a main package channel advances.
- CLI never registers with FlareRelease.
- Promotion never reconstructs accepted packages.
- Production availability requires destination read-back. A local fixture is separate evidence.
- PostHog linker values and release credentials retain the existing host/token validation.

## Code map

| Path | Responsibility |
|---|---|
| `release/products.toml` | Product metadata and CLI target matrix. |
| `internal/releaseinfo` | Early executable build identity output. |
| `app/service/cmd/unic/upgrade.go` | Known v1 directory checks and terminal notice. |
| `app/service/cmd/unic/migrate.go` | Offline help and in-process history import. |
| `internal/localpaths` | Shared v1 source location without directory creation. |
| `tools/package` | Go CLI builds/aliases, exact Desktop staging, native formats, channel definitions and repository construction. |
| `tools/release/release.py` | Assembly, native smoke, npm publish/promote and durable build records. |
| `.github/workflows/build-cli.yml` | Native CLI target construction and acceptance. |
| `.github/workflows/release-cli.yml` | Candidate recovery, reusable build and npm publication. |
| `.github/workflows/promote.yml` | Exact npm build promotion. |
| `e2e/release` | Real Go/npm processes, disposable registry and GitHub command fixture. |

## Verification

Use Node 22.23.4 or a supported newer version, Python 3.11+ and the Go version from `go.mod`.

```sh
python3 e2e/release/run.py
cd .cache/release-e2e
shasum -a 256 -c SHA256SUMS
```

The report records source hashes, process observations and assertions. Acceptance keeps no installed package or binary archive. The GitHub command fixture verifies orchestration order and exact-byte recovery; it does not verify real GitHub API behavior.

Replay the daily Alpha decision and PR merge gate with a local Git repository
and GitHub command fixture. The command writes a JSON receipt.

```sh
# Install the pinned devloop CLI first (docs/guidelines/devloop.md).
python3 e2e/release/daily_alpha.py --receipt /tmp/daily-alpha-e2e.json
```

## Gaps

The first scheduled or manual audit on the default branch and the trusted
comment require the workflows on that branch. A PR preview cannot verify
these two operations. Static discovery cannot prove coverage of every
dynamic process or the adequacy of assertions. See the [execution evidence](../exec/0074-test-selection.md).

Stable advancement requires the exact Desktop acceptance and publication receipts described above. Each distribution format has its own availability and acceptance evidence. Native sandbox GUI, package refresh and real-OS clipboard, file and network acceptance remain separate checks.

Mobile candidate builds, simulator runs, production signing, Store upload and rollout each have their own acceptance gate. The [mobile release preparation receipt](../exec/0031-mobile-m5-receipt.md) records candidate builds and simulator observations. The [iPhone receipt](../exec/0031-mobile-m2-receipt.md#ios-physical-device-acceptance) records the physical-device scenarios tested so far.

Exact interface requirements are in the [release contract](../contracts/release-contract.md). Process ownership remains in the [headless architecture](headless.md).

## Accepted CLI acquisition

`tools/release/cli_candidate.py` acquires the exact `cli-npm-candidate` artifact from a successful canonical Build CLI run in this repository. It checks workflow identity, source SHA, product identity, the complete declared matrix, native receipts and package SHA-256/SHA-512 before changing a Desktop lock. `--require-macos-signing` rejects unsigned macOS component builds.
The optional `cli_artifact_run_id` records the immutable acquisition source for pre-publication construction. Desktop channel promotion requires its own delivery and acceptance evidence.
