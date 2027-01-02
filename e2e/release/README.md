# Release process acceptance

Failure inventory recorded before implementation:

- Production profile names alias development data on case-insensitive volumes. Reject both `Development` and `Development-work` through installed CLI launchers.
- A CLI-only platform leaks into Desktop packaging or misses npm registration.
- Version, build number, source or required target identities disagree.
- A clean Windows-style Git checkout changes release metadata bytes and causes cross-platform assembly to reject the candidate.
- Package assembly selects a different executable or loses the uniclip alias.
- npm installs the CLI but leaves its required sibling daemon unavailable as a command.
- An interactive v2 command omits the warning when the v1 directory exists, or warns on a fresh installation or a non-directory path.
- A compatibility warning contaminates JSON output or noninteractive command output.
- Migration help accesses credentials, creates a target or starts a daemon.
- A published CLI package omits the in-process migration importer.
- Migration loses its partial-result exit code, modifies v1 data, or duplicates imported records on retry.
- An archive escapes its extraction directory or omits the sibling daemon.
- An already published package version has conflicting bytes.
- A required platform package is missing but the main package is exposed.
- Platform uploads remain serialized, or a platform failure lets the main package advance.
- An already verified tag is written again on retry or after `npm publish` sets it.
- A corrupt Linux tool cache entry bypasses the download digest.
- Promotion repacks/reuploads or selects mutable latest artifacts.
- Stable advances to an older build or changes alpha's pointer.
- An existing v1 alpha tag blocks a strictly newer v2 release, or an unknown/same-base legacy tag is silently replaced.
- An external partial failure is incorrectly reported as complete success.
- Dirty source reaches real publication or loopback fixture acceptance authorizes a public release.
- A checksum or source changes after candidate acceptance.
- Workflow/registry authorization is assumed from package existence.

Acceptance uses the real Go packager, production CLI/service, npm pack/install and a disposable HTTP npm registry fixture. It emits a sanitized replayable source/command/assertion manifest.
No unit tests are added. GUI, production npm/OIDC, signing and Store operations remain separate.

Run `python3 -B e2e/release/run.py` for CLI packaging and the loopback registry.
Run `python3 -B e2e/release/joint_acceptance.py` for Desktop planning and promotion.
The latter retains the historical tag namespace for published Desktop builds.
Run `python3 -B e2e/packaging/product_dispatch.py` for downstream product routing.
FreeBSD target jobs run `release.py smoke` in the matching guest before assembly.

## Release source selection

Run these commands from the repository root with Python 3.13 and Git 2.38
or later. The scenarios use temporary repositories and an offline GitHub
transport. They never submit a build.

```sh
python3 -B tools/ci/pr_batch_e2e.py
python3 -B -m unittest -v e2e/release/prepare_release_test.py e2e/release/stable_promotion_changelog_test.py
python3 -B e2e/release/daily_alpha.py --receipt .artifacts/release-source-lock/daily.json
python3 -B e2e/release/joint_acceptance.py --output .artifacts/release-source-lock/joint
```

The prepare-release replay covers independent HarmonyOS and joint mobile
plans. It verifies separate baselines, the shared build number, six localized
files and the exact GitHub prerelease and invitation workflow arguments.
The temporary GitHub CLI records calls without publishing or signing.

Inspect `.build/pr-batch-e2e.json` for the selected SHA, scope and dispatch
count. Later main changes and a later failed batch must leave the accepted
source usable. An unrelated head, an unverified change, stale evidence or
a different merged tree must fail. The daily receipt records the release
head, the squash commit and the following build. The next plan must still
detect product changes merged during the prior release. The joint replay
uses a loopback registry to verify that later accepted builds cannot replace
the build selected by a Stable release PR.

## Android APK delivery

Use Python 3.13 with `tools/release/requirements.txt`, Bash, Git, GitHub CLI
(`gh`), jq and Ruby with OpenSSL. Run from the repository root.

```sh
python3 -B -m unittest e2e/release/prepare_release_test.py e2e/release/stable_promotion_changelog_test.py
python3 -B e2e/release/mobile_delivery_test.py --output .artifacts/mobile-delivery
```

The workflow test runs the APK selection step against current and older
release targets with and without the Play bundle. It checks that only the
Play bundle gets a clean Expo prebuild with the Play flag. The release job
checks the final bundle manifest and rejects APK installation permission. It exercises the Android
and joint mobile dispatch scripts for both channels, checks the publication
conditions and runs the Play upload shell with a local Fastlane stand-in.
It checks one internal upload followed by closed Alpha promotion of the same
version code with en-US and zh-CN notes. It rejects a missing version code or
missing translation before promotion. No live Play credentials
are required. The delivery test uses fixture APKs and local GitHub, R2 and FlareRelease services. It checks that
the same ARM64, ARMv7 and x86_64 files reach one build, rejects missing
native libraries and conflicting candidates, and verifies promotion and
retry behavior. Real APK signing and device startup need separate checks.

## iOS upload retry

Run `python3 -B e2e/release/ios_flarerelease_test.py`. The workflow replay
checks that upload depends on the build and release gate, runs the verification
script in fresh download directories and rejects a changed source, missing
digest, absent artifact, replaced IPA and rewritten checksum file. It replays
earlier job histories and refuses missing attempts and ambiguous transmissions. The offline replay does
not access signing credentials or contact Apple.

## iOS GitHub delivery

The mobile delivery command above runs trusted tooling with a separate
historical source tree. The fixture denies tag creation and then draft
creation with HTTP 403. Check the permission hint and retry with the same
IPA. The publisher must reuse the matching tag and verify the attachment.
The issue notice replay checks the Production token boundary and native
release event configuration for both iOS workflows. These local checks
cannot establish the permissions of a deployed GitHub secret.

## F-Droid submission

Run `python3 -B e2e/release/fdroid_submission.py --receipt .artifacts/fdroid-submission.json`
with the ruamel.yaml version pinned in the release checks workflow. The local
HTTP fixture checks first submission, retry and update behavior. It rejects
misplaced APK output, trailing spaces and missing build separators. The upstream
`fdroid rewritemeta` job checks the complete file.

## Release issue notices

Replay from the repository root with Python 3.13, Bash, jq and PyYAML or Ruby.

```sh
python3 -B e2e/release/issue_notices.py --receipt .artifacts/release-issue-notices/replay.json
```

The offline GitHub CLI fixture runs publisher dispatch steps and the notification
command. A draft, a contributor credit, an unrelated PR mention, an unmerged PR,
a foreign reference or a PR itself must never receive a notice. Duplicate
citations, pagination and retries must preserve one comment per issue and
release stage. A failed write must remain visible and recover on replay.
Promotion of the same release must send a distinct stable notice. The receipt
does not prove hosted event delivery or grant publication permission.

The same replay supplies a disposable release documentation tree and a local
Responses API command fixture. A missing key, unavailable endpoint, unknown
passage or empty answer must preserve the original comment. A successful
selection must append only the documented steps and the correct localized
link. The model must never supply arbitrary text, links or mentions. Replays
must not call a real model or post to GitHub.
