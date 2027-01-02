# Product build and release contract

| Task | Specification |
|---|---|
| PRs, CI and candidate selection | [Release architecture](../architecture/releases.md) · [Prepare Release](#prepare-release-and-automatic-merge-dispatch) |
| Build numbers, npm, joint Alpha or Stable | [Joint plan](#joint-release-plan) · [CLI and Desktop delivery](#joint-cli-and-desktop-delivery) · [Publication authority](#publication-authority) |
| Signing and staging | [Desktop](release-desktop-contract.md) · [Android and iOS](release-mobile-contract.md) · [TestFlight retries](release-mobile-contract.md#testflight-upload-and-retry) |
| Stable changelogs and GitHub attachments | [Build ranges](#stable-release-notes) · [Desktop pages](release-desktop-contract.md#github-desktop-release-pages) · [App Store](release-mobile-contract.md#app-store-promotion) |
| Package managers and issue notices | [Distribution](#package-manager-distribution) · [Notification workflow](#release-notification-workflow) |

## Scope

Each standalone product owns `version` and a positive `build_number` in `release/products.toml`.
A build identity is `(product, version, build_number)`. Channels are alpha and stable.
CLI packages belong to npm. Desktop and Android file delivery uses R2 and FlareRelease.
iOS build delivery uses TestFlight and GitHub Releases.

For Android and direct-install Desktop update checks, the public `stable` feed
returns only the explicitly promoted Stable build. The public `alpha` feed
returns the newer build selected by the Alpha and Stable channel pointers.
Registration alone does not make a build available to the updater. Installing
a Stable build through the Alpha feed does not change the saved Alpha channel
preference. An installed build is never offered an older build.

## Release issue notices

A published GitHub Release can notify issues in the same repository. The published
changelog selects the issues and merged PRs. Preview and Stable may share one
release ID. Each issue receives at most one bot comment per release ID and stage
while the comment marker remains present. The release page links to the exact
build. Optional usage instructions come verbatim from the release tag's
documentation. A model failure must leave the original notice available.
Notifications leave issue state and release gates unchanged.

## Joint release plan

The joint release takes a product version and channel. An Alpha plan binds
the workflow run and source SHA to an unused Desktop build number and either
an exact compatible CLI manifest or an unused CLI build number. Allocate above
existing build records and outstanding reservations. When allocating a new CLI build, include versions observed in every npm package. Persist the plan before starting native builds.
Retries use its original source and identities. A new run cannot reuse another
run's reservation.

For CLI reuse, verify the GitHub build tag, exact manifests, native acceptance,
and macOS signing. Compare each target's recorded source hashes with the
repository inputs of `unic` and `unicd` from the selected source. Any changed,
added, or removed input requires a new CLI build and preserves the previous
immutable assets. The Desktop matrix repeats package and shared source
compatibility checks during staging.

Stage the exact CLI build record before either product publishes a new Alpha build. Desktop construction can run while the build record is staged. Serialize record staging to reject builds with conflicting bytes. CLI publication and channel verification use npm. Desktop publication and promotion use the locked CLI artifact identity, the Desktop catalogue and the Desktop delivery evidence. Each product can publish while the other product is pending or failed. A failed-jobs rerun reuses the other product’s success. The joint result reports both outcomes. Serialize npm mutations in the CLI writer group and preserve the Desktop channel revision check.

Joint Stable pins the accepted Desktop Alpha build selected in the release PR and its exact CLI manifest. Without an explicit selection, use the highest accepted build for the requested version. Reject a missing selection or a retry that changes the saved build. The CLI branch promotes the existing npm packages. The Desktop branch verifies the original Alpha publication, three native acceptance receipts covering the exact catalogue and the Desktop channel state. It promotes the existing signed Desktop bytes. A failure in either destination leaves the other branch free to finish.

### Package-manager publication

After verified Desktop promotion on the repository default branch, dispatch Desktop package channels. Bind each dispatch and manual retry to the canonical release run and attempt. Resolve the successful Desktop job and the attempt in which it produced its receipt. Require the published Desktop tag to match the catalogue source commit. Require GitHub's asset digest and download bytes to match the catalogue for each selected package.

For manual COPR preparation only, accept independent Stable delivery [49728111263, attempt 1](https://github.com/UniClipboard/UniClipboard/actions/runs/49728111263/attempts/1) for `desktop/v2.5.2-build.1` at `6e8d79cabbcc42341d42a7ecab176f19248ab399`. Require the reviewed repository, workflow revision, branch, event, verification and delivery jobs. Pin both the catalogue and the Stable acceptance receipt by SHA-256 in the trusted checkout. Check the published CLI manifest digest and every catalogued asset. Match each file to a successful native job from attempt 1 of run 49726288705, 49726789973 (RPM) or 49727270546 (Windows ARM64). The first run failed overall. Its failed jobs cannot count as acceptance.

For `desktop/v2.8.1-build.1`, accept only [52071877294, attempt 1](https://github.com/UniClipboard/UniClipboard/actions/runs/52071877294/attempts/1) from `ci/desktop-281-stable` at `c68f5002dc974161f35d681316b22888058c553e`. Require successful selection, CLI publication, Desktop delivery and joint verification. Match the release tag to source `4406d82e2a01e5eab45fab4ea343422c76b35cc5`. Pin the catalogue and Stable receipt hashes, verify the published CLI manifest and every catalogued asset, and match each file to its successful target and format job in [52071153608, attempt 1](https://github.com/UniClipboard/UniClipboard/actions/runs/52071153608/attempts/1). This run records the evidence URL per platform.

Both independent previews require the current Stable identity and updater hashes. Recheck Stable before submission from the default branch. Reject any other independent run or attempt. Keep automatic dispatch, Alpha and all other destinations on the default-branch path. New independent deliveries require separate review of the source, workflow, published bytes and native reports.

The Homebrew Tap Cask follows Desktop promotion. The Homebrew Tap Formula follows the joint run's CLI publication job and its receipt. It verifies the released CLI build tag and the exact manifest and two macOS archive hashes. Before updating the Formula for Stable, verify that npm still selects that build. The Cask and Formula update separate files in the Tap.

Alpha dispatches prepare preview packages. COPR may publish to its separate Alpha project after rechecking the current Alpha feed.
Stable publication requires the original native acceptance receipts and a
current Stable feed match before mutation. Workflow results are independent of
the CLI and Desktop release result. A successful registry submission records
submission only. A first-party GitHub release records availability after
verifying the release state and asset hashes.

Preserve the rolling identity of the project-owned AUR source package. Its
build uses the default branch and that source's own CLI lock. An AUR binary
recipe generated from the numbered Desktop assets is a separate build path.

## CLI candidate and npm identity

The npm destination version is `<version>-build.<build_number>`; neither channel name is encoded.
Alpha uses npm `alpha`; stable uses npm `latest`. Promotion changes tags on existing versions without rebuilding, repacking or re-uploading.
The main package is `@uniclipboard/cli`. Platform packages use `@uniclipboard/cli-<node-os>-<node-arch>`.
Every platform dependency is pinned exactly. Both `unic` and `uniclip` invoke the same launcher; `unicd` remains beside the real CLI executable and has its own npm command entrypoint.

Candidate manifests record product/build/source identity, target set, executable hashes, package SHA-512 integrity, source cleanliness and acceptance results.
A candidate set is complete only when all declared targets are present and agree on identity.
Retries compare immutable package integrity; package existence alone is insufficient.
Publish platform packages first and the main package last. Read back each version and integrity before advancing its channel.
Promotion verifies the complete existing package set before changing any tag. Do not overwrite a newer channel selection. Known v1 alpha/beta/rc tags can advance to a strictly higher product version. Unknown or same-base legacy tags fail before mutation.
Partial external failures are recorded per package and may be retried with the same manifest. npm tag updates across packages are not an atomic transaction.

## Publication authority

Single-target device-test construction is a separate, nonpublishing operation. It builds a fresh native CLI from the selected source and locks its exact accepted manifest into a development Desktop stage. It may select only one declared target and a compatible format. Test dispatch rejects distribution and other construction-mode flags. It never edits checked-in release metadata or satisfies a complete product candidate matrix.

Test packages explicitly preserve unsigned/not-notarized states, have disabled automatic updates, and retain the existing installation identity. Their downloadable bundle has one `test-<source>-` package plus exact input manifests, a test-purpose receipt and full SHA-256 inventory. The test workflow has no publication credentials or write/OIDC permissions. A successful test package is not release, installer-lifecycle, GUI or public-availability evidence. Existing production signing, source, CLI-lock and complete-catalogue gates remain unchanged.

Public publication requires a clean source SHA and product acceptance.
The [release gate](../architecture/releases.md#ten-merged-prs) pins the
accepted source. Prepare release metadata on that commit. After the release
PR merges, use its exact checked head for upgrades, new builds, tags and delivery.
Check the metadata commit's `Release-Base` trailer against the original
branch point. Reject product edits in the release PR. A Stable promotion
keeps the previously accepted product bytes and source identity.
Later changes to `main` belong to a subsequent release. Keep signing,
notarization, native checks and promotion requirements in force.

Require the source to be the trusted workflow commit or its ancestor. For
a squash merge, require exactly one merged release PR from this repository
to `main` with that head SHA. Verify the merge commit is reachable from the
trusted revision. Require a metadata-only diff from the common base and
reproduce the committed tree by merging the head into the first parent.
Reject an unmerged head, an ambiguous association or a changed tree.

In `full-checks.json`, select the
exact source or the nearest first-parent ancestor with applicable evidence.
A newer joint claim supersedes earlier single-product claims. Keep their
outcomes for audit. For each revision, prefer a current matching
`packages` intent, then a joint `both`
record, then a full `gates` record. Require the selected record to pass.
A joint request requires one joint or full result. A single-product result
cannot cover the other product or advance the ten-PR cursor. Require every
selected workflow to succeed and every omitted workflow to be skipped.
Verify the repository's successful `main`
`batch-checks.yml` run against the recorded run ID, controller SHA and attempt.
Never fall back past a failed record or borrow a newer build's result.

An unresolved ten-PR batch blocks new acceptance. Package work may overlap
a running batch. A result recorded during that batch cannot use the
earlier-source exception until the original boundary clears. Only the
full controller may advance the cursor. Serialize all writes to
`full-checks.json` and reject stale owners.

A verified release may continue when the original tenth merge strictly descends from its verified
revision. Neither that merge nor the current batch source may equal the
candidate or the verified revision. For an exact squash-head receipt, use
the authenticated merge commit only for ordering. Recheck the successful run even during
recovery. Reusing a result must leave the active batch and cursor unchanged.

For an ancestor, compare the cumulative Git diff to the candidate. Allow only
regular non-executable file additions or edits. In `release/products.toml`,
only valid product `version` and `build_number` values may differ. Other allowed
paths are the candidate builds' English and Chinese Markdown changelogs,
Desktop promotion request and Android Fastlane `en-US` and `zh-CN` changelogs.

For iOS upload retries require the successful build job's artifact ID
and checksum-file digest in the same run. Verify source, identity, bytes
and slot availability before sending. An expired artifact, ambiguous upload
or occupied slot cannot authorize a replacement or a second upload.
Reject another run when a transmission marker for that build exists.
If an operator confirms non-delivery after a failed or cancelled send,
bind that confirmation to the run, sending attempt and original artifact.
A newer build attempt cannot inherit that confirmation.

Desktop delivery binds the verified Desktop revision to the immutable CLI
manifest digest. A separate CLI publication verifies its own build source.
Package-channel publication requires the corresponding successful product
gate on the selected upstream release run. Preview-only rendering remains available.

The sole exception to main ancestry and the upstream product gate is manual
COPR submission of the reviewed 2.8.1 build above. Its maintenance branch
lacked that gate. For a publication request, `release-copr.yml` on `main` must
run all three Desktop checks on the pinned source in that workflow. Package
process acceptance, Nix flake and Nix vendor checks must all succeed. Require
the verified catalogue and a readable batch ledger with no active batch at
preparation and again before submission. These checks grant no other
publication authority and do not advance the batch cursor.

CLI release and promotion use npm OIDC trusted publishing. Workflow identities must be authorized per package, with dist-tag management enabled for promotion.
Local orchestration acceptance uses only a loopback npm registry fixture; fixture acceptance cannot establish npm OIDC/provenance or public availability.
A GitHub build record stores the immutable manifest. It is not CLI channel authority.

Trusted publisher configuration follows the [npm trusted publisher contract](https://docs.npmjs.com/trusted-publishers/).
Configure `release-cli.yml` for publication and dist-tag management. Configure `promote.yml` for dist-tag management on every main/platform package.
The workflows pin npm 11.21.2 because dist-tag OIDC requires npm 11.21+ or 12.2+.

## CLI manifest and receipt fields

The checked-in product table has `schema = 1`. Release TOML files must use LF checkout bytes on every platform, enforced by `.gitattributes`. Metadata SHA-256 covers those exact bytes. Product versions are canonical numeric `major.minor.patch` values. Build numbers are integers from 1 to 999999999. Product target arrays must not contain duplicates. CLI target names are `darwin-arm64`, `darwin-amd64`, `linux-arm64`, `linux-amd64`, `windows-amd64` and `windows-arm64`.

Each native `manifest-<os>-<arch>.json` contains `product`, `product_version`, `build_number`, `metadata_sha256`, `source_head`, `source_dirty`, `source_sha256`, `source_unchanged`, `os`, `arch`, `go`, `binaries_sha256`, `archives_sha256` and `aliases`. Native smoke adds `acceptance.version_smoke`, `acceptance.alias_smoke` and `acceptance.native`, all true on success. Assembly requires these observations for every declared target.

Native smoke also records `sync_compat_version` from `unicd --version --json` after unpacking the checked archive. The value is a positive unsigned 32-bit integer. Assembled manifests carry this field in the target receipts. Desktop inherits the evidence from the exact CLI archive it consumes.

The assembled `release-manifest.json` contains:

| Field | Value |
|---|---|
| `schema`, `product` | `1`, `cli`. |
| `version`, `build_number`, `npm_version` | Product identity and exact npm encoding. |
| `source_sha`, `source_clean`, `metadata_sha256` | Source identity, cleanliness and original metadata digest. |
| `targets` | Complete target names. |
| `target_manifests` | Native manifests keyed by target. |
| `packages` | Platform packages first; main package last. |

Every package records `name`, `version`, `file`, `sha256` and SHA-512 `integrity`. Platform packages also record `target` and `binaries_sha256`. Digests cover the final packed file. Existing public integrity values must match exactly. The main package's optional dependencies must equal the complete exact platform set.

A publication receipt records `product`, `version`, `build_number`, `manifest_sha256`, `channel`, `registry`, `fixture`, `operation`, `status` and `packages`. Overall status is `running`, `available` or `failed`. Package status is `pending` or `available`; a pending package in a failed receipt is not proof of public availability. A failed receipt also records `error`. A fixture receipt must never finalize a public build record.

Durable record staging creates or verifies the exact Git tag, then uploads immutable assets without replacement. A complete record can resume release without rebuilding. A source/metadata mismatch fails. A partially staged record fails before npm mutation and requires recovery from the original candidate artifacts. Promotion needs the accepted manifest and existing npm versions; it does not need to reconstruct the package files.

## CLI initialization and v1 migration

CLI business commands require explicit profile initialization. An uninitialized profile returns exit code **6** before contacting or starting a service, sync, or clipboard adapter; JSON mode reports `reason: migration_required` on stderr. Use `unic init` for initialization or `unic migrate` for explicit v1 history import. Help, version and the diagnostic/management exceptions remain available before initialization. CLI and Desktop share readiness through `cli-migration.json`; see the [initialization contract](local-service-config-contract.md#explicit-cli-migration-initialization) for completion, pending-import and command-exemption rules. Custom/portable v1 sources outside the known discovery locations require explicit `--source` selection.

`unic migrate` (with no arguments) runs offline v1-to-v2 history migration directly from the default local v1 source into the active target profile, printing human-readable progress and a grouped summary (or JSON with `--json`). `unic migrate --help` (and `-h` / `unic help migrate`) shows a concise offline migration guide without opening a profile, credentials or the service, covering backup, stopping v1 and the target service, `--dry-run`, `--passphrase-stdin`, `--initialize-empty`, `unic init --fresh`, and exit codes (`0` complete/ready, `3` partial, `1` failed, `2` usage). Users may specify `--source` and `--target`. All devices must use v2 and establish new pairings. Persisted v1 favorites (`is_favorited` -> `favorite` tag; older sources without that column count `favorited` index rows under `unsupported_tags` and report `partial`) and unset display name, theme, analytics, favorite retention exclusion, tag layout/colors, and supported shortcuts migrate per the [history contract](history-contract.md#v1-tag-migration-and-automatic-recovery-issue-2252); device identities, trust, network/sync settings, and other settings do not migrate.

Every CLI archive and npm platform package includes the migration importer within `unic`. The `unic migrate` command runs offline in-process and returns 3 for partial migration. The importer keeps its existing read-only source, exclusive target, resumable import and reopened-content verification rules. Explicit passphrases travel through stdin, never command arguments or environment variables.

## Desktop installation identity and update ownership

These requirements are accepted. Desktop staging and format construction are partially implemented; complete native installer and release acceptance remain pending.

The Desktop display name is `Unic`. Preserve existing channel package identifiers, including the `uniclipboard` base name and channel-specific identifiers. The macOS/Windows Desktop application identifier remains `app.uniclipboard.desktop`, while Linux desktop entries, AppStream metadata, and Flatpak use `app.uniclipboard.Unic` (with `<replaces><id>app.uniclipboard.desktop</id></replaces>`) so the portal application ID does not end in `.desktop` (which KDE's `kglobalacceld` treats as a desktop-service component rather than an application component). Preserve existing installation paths, v1 migration data paths, and login registration keys when updating the display name.
Within one distribution channel, v2 replaces the installed v1 program. Official parallel v1/v2 Desktop installation is not a supported mode.
Alpha and stable share one installation identity. Channel switching replaces program files and preserves v2 user data; it does not authorize automatic downgrade.
Development builds use a separate installation identity and data directory.

Executable names are `unic-desktop`, `unic` and `unicd`; `uniclip` remains the CLI alias.
Desktop and CLI have independent product versions. Each product increments its build number within a version. Desktop consumes one exact accepted CLI build and manifest.
Every native package format must correctly order increasing product versions and increasing builds. Exact format encodings require tool validation before candidate construction.

Desktop keeps its bundled CLI and service in an application-private directory. It must not overwrite independently installed CLI files or public commands.
Package-manager installations delegate updates to the owning package manager. Accepted direct-download formats use the application update path supported by that format.
An installer must respect other package managers' file ownership; retaining an application identifier does not authorize cross-manager removal.

v2 uses data directories separate from v1. Program replacement preserves v1 data for explicit history migration and must not silently reuse v1 settings, device identities or trust.
Uninstall removes only the installation's owned program files and preserves user data by default.
Release acceptance must verify v1-to-v2 replacement, alpha/stable replacement, independent CLI coexistence, development isolation and data preservation with actual package lifecycle operations.

## Desktop and mobile gates

Desktop locks an exact accepted CLI build and manifest for each channel. npm channel selection belongs to CLI delivery.
The accepted CLI files are reused unchanged. Signing/notarization precedes final distribution hashes.
Desktop/mobile must check the deployed FlareRelease build-identity contract before registration or channel mutation.
A numbered FlareRelease build uses separate version/build fields and explicit updater selection for same-platform formats.
A missing native project, lock, signing prerequisite or required acceptance fails clearly. No placeholder artifact satisfies release.
Mobile native applications and Store publication are not implemented by the CLI vertical slice.

Android and iOS candidate receipts record `sync_compat_version` from the embedded Engine libraries in the candidate APK, AAB, or IPA. Verify every packaged Engine copy and require one shared positive value. Mobile's native binding exposes the same compiled value for runtime acceptance. Before promoting a compatibility bump to Stable, verify matching package candidates across affected platforms. After each channel publishes, verify the matching update is available through that channel.

## Desktop staging and format evidence

Desktop metadata locks `cli_version`, `cli_build_number` and `cli_manifest_sha256` to one accepted CLI manifest. A seed or empty digest cannot satisfy a production build.
The selected target must exist in both Desktop metadata and the CLI manifest. Staging checks native CLI acceptance, package integrity and executable hashes; it must not rebuild or re-sign those CLI bytes.
CLI native signatures, when requested through `UNIC_MACOS_SIGNING_IDENTITY` or `UNIC_WINDOWS_CERT_SHA1`, are applied before binary/archive hashes and native smoke acceptance.
Desktop signing verifies those locked signatures first and updates only Desktop-owned file hashes.

A stage manifest records product/version/build/target/source identity, metadata digest, source file hashes, development status, private payload path, file/alias hashes, the CLI lock and explicit acceptance results.
Each format directory contains `artifacts.json` with final file names, SHA-256 values, sizes, source/CLI identities, stage manifest digest and acceptance/signature state.
Constructing unsigned files must not set release signing or public availability to passed.
A package lifecycle receipt binds exact artifact hashes, target, format and required installation/reinstallation/upgrade/removal/data-preservation/file-ownership/service-shutdown observations.
Attaching a receipt requires a matching target/format and package hash. A DEB receipt cannot accept an RPM or pacman package.

DEB/RPM/pacman use product version plus native package revision for build number. Windows setup uses `major.minor.patch.build`; each component must fit 0..65535 and build number must be positive.
Scoop and Chocolatey use the same four numeric components. Homebrew Cask records `version,build`; Nix/Snap use a build-bearing version string. Native upgrade ordering remains an acceptance requirement for every manager.

Channel definitions must come from one product build and one CLI manifest digest, with validated local package hashes and fixed HTTPS destinations.
Rendering retains pending installation, native, submission, approval and availability states. It is not proof that the destination URL exists.
Source AUR builds produce their own source receipt; Nix may patch only Desktop-owned executable paths, preserving locked static CLI/service files.

`UNIC_HOME` overrides portable/default paths. A regular sibling `portable.dat` selects `data/` beside the resolved executable. Other marker types fail.
Development builds, including versioned test packages, default to `unic-development/`. Production builds default to `unic/`. The build mode selects the namespace independently of the version. Desktop and its locked CLI must use the same mode. Both remain separate from v1 data. The socket defaults to the chosen data directory and remains subject to platform path-length bounds.

## Numbered Desktop updater and delivery

The in-app updater uses mygo's raw Ed25519 format: a base64 32-byte public key and a base64 64-byte private key. The original `signature` covers the archive SHA-256 digest. Existing Minisign and Tauri key encodings are not interchangeable with this format.

Publish `/artifacts/desktop/{version}/build.{number}/desktop-update-v1.json` alongside the immutable archives. Read it back through `?source=origin` and record its SHA-256 in `publication.json` as `update_manifest_sha256` before promoting the channel. Keep the existing single `downloadUrl` in the channel feed for installed clients. Deploy signed metadata before distributing clients that require it. The bundled CLI must include the signed selection protocol.

The JSON envelope contains base64 `payload` and `signature`. Verify Ed25519 with the packaged key over ASCII `UniClipboard Desktop update v1`, one NUL byte and the exact decoded payload bytes (at most 64 KiB). The payload contains `product` (`desktop`), `version`, string `buildNumber` and `artifacts`. Exactly one updater must match the native target. Its platform (including architecture), format, download URL, size, SHA-256 and archive signature must match the selected feed record. The canonical `downloadUrl` identifies the selection. Each signed `fallbackUrls` array contains one or two distinct official addresses. Production supplies the numbered R2 path with `?source=origin` and the exact GitHub release asset. Neither address depends on mirror routing. HTTP loopback is for local fixtures only. A missing or invalid envelope fails the check. Channel assignment and localized notes remain external. This protocol does not provide TUF metadata expiry or key rotation.

**File signatures.** Keep the original digest signatures. In the signed payload, each updater archive and each nested delta also carries `signature2`, a base64 Ed25519 signature with the release key over the following UTF-8 statement. Use a single space between each label and its value and LF after every line, including the last.

```text
mygo-update-file-2
app <identifier>
kind <archive or delta>
target <platform>
version <version>-build.<number>
from <source>
sha256 <lowercase hex digest>
```

Use `app.uniclipboard.desktop` on macOS and `UniClipboard` on Windows and Linux. The target includes the architecture. An archive has an empty source, retaining the space after `from`. A delta uses its exact numbered base and the patch digest. Desktop derives these signatures only from the authenticated payload. Reject missing or malformed signatures for an upgrade before download. mygo verifies the file statement during installation. A signed older or equal selection can still indicate no update without this field. Publish this format on each channel before offering a newer build to beta.19-based clients. Immutable earlier manifests stay unchanged.

**Optional Desktop delta transport.** A signed native updater record may contain a `deltas` array. Each entry inherits the parent platform and target build. Omit `platform` and `updater` on the entry. Select only an exact `from` match for the installed numbered version, including the build suffix. The target must be newer. Reject duplicate matches and invalid matching metadata before contacting any source. An absent match leaves the archive available.

Require `format` equal to `mygo.delta`, a distinct `downloadUrl`, one or two `fallbackUrls` under the archive URL policy, a positive `size` smaller than the archive, lowercase hex `sha256` and a base64 Ed25519 `signature` over the patch digest using the release key. The signed payload limit still applies. Resolve mirrors with the patch digest and use independent staging and resume offsets. Verify the completed patch before handing it to a caller. For installation require an `identity` object containing `path`, `size` and lowercase hex `sha256` of the identity file in the verified target. Missing identity metadata leaves the full archive available. Recreate the mygo offer from the authenticated selection. Discard any independent list received over IPC.

Read the `mygo delta 1` index only after verification. Bound both compressed and expanded index sizes to 16 MiB. Require the exact source and destination versions and one regular identity entry of 1–16384 bytes at `Contents/Resources/release-identity.json` inside a macOS bundle or `release-identity.json` elsewhere. Match the signed path, size and digest. mygo checks reconstructed bytes against the same index. A failed index check or reconstruction permits one full-archive fallback. Confirm once after the first successful download and identity check. Cancellation or preparation failure ends the attempt. A new attempt requires new approval.

**Generating patches.** Place each signed updater beside its release catalogue. Run the following command from the repository root on a POSIX build host with Go and Python 3.11 or later. Choose a fresh output path.

```sh
python3 tools/release/desktop_delta.py --platform linux-amd64 \
  --base previous/release-manifest.json --target current/release-manifest.json \
  --output update.delta
```

The tool uses the Desktop public key from `release/products.toml`. It checks archive sizes, SHA-256, signatures, versions, platform and embedded identities. It generates a direct patch and applies it in isolation. Equality covers paths, file contents, permissions and link targets. The command refuses a non-saving patch or an existing output. It writes unsigned bytes and prints metadata as JSON. No signing secret is required.

**Automatic selection.** Apply FlareRelease migration 0013 and deploy the admin and public Workers before the publisher. Both the draft publication and standalone origin publication paths use `--auto-deltas`. On first publication the authenticated `GET /api/desktop/delta-bases?version={version}&buildNumber={build}` returns `data.bases` with string `version` and `buildNumber`. Select the latest two distinct eligible earlier promotions in Stable and then Alpha, deduplicated across channels. This includes Stable bases before an immutable Alpha build can advance to Stable. Fetch archives only from the configured bucket under the matching numbered prefix. Missing history permits an archive-only release. Reject inconsistent existing objects.

Register optional top-level `deltas` separately from `artifacts`. Each entry has `platform`, `from`, `format`, `filename`, `r2Key`, `downloadUrl`, `size`, `sha256` and `signature`. Store `{platform}-from-{from}.delta` beside the full updater. Bind the origin fallback and identity in the signed selection. Resolve mirrors by the patch digest. On retry authenticate the stored manifest with the release key and verify its patch bytes before reusing them. Never extend the selection after publication.

For manual selection, repeat `--delta-base previous/release-manifest.json` on `desktop_release.py publish` or `github_desktop.py draft --publish-origin ...` for the frozen catalogue set. Keep base order and files fixed across retries. Omit unavailable or non-saving patches before signing. The release signer binds each generated patch to its target record and origin fallback. Upload and read back each immutable patch using the same storage checks as the full archives. With no bases the publisher produces an archive-only release.

**Mirror authority.** Before the first publication, configure a separate Ed25519 signing key in the FlareRelease public Worker secret `MIRROR_PRIVATE_KEY` (base64 PKCS#8). Configure only its raw 32-byte public key in the UniClipboard Actions variable `UNIC_MIRROR_PUBLIC_KEY` (standard base64). The release signer binds it as `mirrorPublicKey` in the immutable payload. Missing or reused keys block publication. The mirror key cannot sign software releases. Keep that key stable for the lifetime of the build. If replaced, builds trusting the previous key retain their official sources.

**Mirror lookup.** Resolve mirrors immediately before downloading an eligible selection, including a cached one. Request `GET /v1/desktop/mirrors.json` on the release origin with `version`, string `buildNumber`, `platform`, lowercase `sha256` and `nonce` (16 fresh random bytes as lowercase hex). Set a two-second deadline and a 32 KiB response limit. Use a non-cacheable envelope with the same base64 fields as the update manifest. The mirror authority signs ASCII `UniClipboard Desktop mirrors v1`, one NUL byte and the exact payload bytes. Check `product` (`desktop`), every request field, integer Unix seconds `issuedAt` and `expiresAt`, and `urls`. Reject expired lists, lifetimes outside 1–300 seconds and issuance over 30 seconds in the future. Accept at most four distinct public HTTPS mirror addresses without credentials, query or fragment. Never reuse a previous list. Any lookup or verification failure discards all mirror addresses and preserves the official sources. A valid empty list has the same effect.

**Operations.** In FlareRelease, open the numbered Desktop release and select the matching updater. Enter the direct HTTPS URL of a byte-identical copy. Verify and enable it. The service checks the complete size and SHA-256 before activation. Disable it on the same release to remove it from subsequent lookups. FlareRelease currently serves regional mirrors for mainland China. Changes affect new downloads without changing the release, rebuilding clients or interrupting a running transfer. Repeat registration for each target and build.

For multiple addresses, probe concurrently with `Range: bytes=0-65535` and a shared three-second timeout. Rank only matching 206 samples with identity encoding. Never mix bytes across signed artifact identities. Refuse an archive at or below the installed numeric version and build. Require the full digest, archive signature and embedded identity before installation.

The signed archive contains exactly one regular `release-identity.json` with the Desktop product, product version, build number and native target. The client verifies the declared identity against that signed content before handing the archive to mygo. A correctly signed archive for another build must fail. Same-version builds compare as `<version>-build.<number>` inside the SDK. Feed channels remain external metadata.

The metadata's `update_public_key` enables in-app updates for direct installations and standalone Windows portable archives with a regular sibling `portable.dat`. An empty key disables them. `desktop.update_channel` accepts `stable` and `alpha`, defaults to `stable`, and applies on the next check. Windows portable builds use the signed Windows updater archive for their target. Installation waits for restart confirmation and preserves `portable.dat`, the `data/` directory, and other files outside the package's owned payload. The Windows updater archive and owned-file list omit portable state. Package-manager ownership takes precedence over the portable marker, including Scoop's `install.json`. Package-managed installations, portable installations on other platforms and AppImage use external updates. Windows NSIS records `/MANAGED=winget` or `/MANAGED=chocolatey`; reinstall preserves existing ownership.

Apple notarization derives a copied, signed stage. It submits and staples that bundle once before deriving both containers. The original signed stage and locked CLI bytes remain unchanged. Final container hashes include the stapled bundle. A payload signature is distinct from a separately signed installer/container. Artifact records expose both states. Windows production Authenticode is optional for payloads and setup EXEs in both alpha and stable. Unsigned payloads and installers retain false signature fields and the release page explicitly declares unsigned Windows. Test certificates must not be recorded as production signatures. A payload signature does not establish a container signature. This exception does not relax macOS Developer ID/notarization or raw Ed25519 updater verification.

The immutable Desktop catalogue requires every declared target and format. Object keys use `artifacts/desktop/<version>/build.<number>/<filename>`. Uploads use conditional create-only S3 writes and full-byte read-back. Existing bytes must match. A conflict fails without overwriting the key. Publication verifies the exact locked CLI manifest and the Desktop catalogue.

FlareRelease limits Desktop registration to 640 MiB in aggregate and 512 MiB per object. Reserve capacity for all six full archives first. Include at most 24 smaller patches from four earlier builds within the remaining budget. All 22 platform/format combinations remain in the object catalogue. Non-updater download assets are not silently discarded. Registration does not promote a channel. Promotion requires a matching availability receipt and the expected channel revision. It verifies the public numbered identity and exact updater hashes after the mutation. Stable additionally requires package lifecycle and native GUI evidence for every catalogue entry. Missing evidence blocks stable promotion.

Publication and promotion are separate manually selected operations. Preparation and CI construction do not establish production delivery. `--fixture` accepts only loopback services and cannot publish a development candidate to production.

Desktop staging also compares target-selected configuration, local API, lifecycle and server source hashes against the CLI candidate's dependency manifest. A changed shared contract requires a new accepted CLI build before Desktop staging. Product versions alone never establish private-service compatibility.

## Stable release notes

Alpha pages, numbered updater notes, `desktop-notes.json`, `android-notes.json`,
TestFlight notes and FlareRelease registration keep the accepted build's
content. A Stable GitHub page can replace the verified Alpha body after
checking its attachments. Retries preserve an existing Stable body, with
the [iOS receipt-based upgrade](release-mobile-contract.md#live-verification-and-promotion)
as the exception.

[version_changelog](../../tools/release/github_desktop.py) reads the accepted
source commit. Require complete, finalized English and Simplified Chinese
changelogs for every included build. Link the source files on GitHub.
Under one version heading, group bullets by Features, Fixes, Breaking Changes
and Other Changes. Keep the source version, build and any PR number on each.

| Product | Included builds | FlareRelease promotion |
|---|---|---|
| Desktop and Android | Include only the chosen version through the accepted build. Exclude builds of every other version. | With `--source-root`, send the same bilingual `changelog` to `/api/channels/{desktop,android}%2Fstable/promote`, including a `--forward-only` backfill on an already selected build. Alpha and legacy calls without `--source-root` omit it. |
| iOS | All builds since the [last App Store shipment](release-mobile-contract.md#release-notes-and-review) through the verified live build | [Verify the live build and revision](release-mobile-contract.md#live-verification-and-promotion) before updating `ios/stable` or its GitHub page. |

Check the public `/v1/{desktop,android,ios}/stable.json` against the expected
identity and changelog before writing the promotion receipt. iOS also verifies
the admin release record. GitHub publication and channel promotion have
separate receipts.

## Desktop GitHub Release page contract

Use the [Desktop page and attachment rules](release-desktop-contract.md#github-desktop-release-pages)
for staging, origin publication and recovery. Check the
[legacy upgrade offer](release-desktop-contract.md#desktop-alpha-and-stable-upgrade-from-162-and-162-alpha2)
separately before activation.

## Release workflow inputs

### Prepare Release and automatic merge dispatch

**Prepare Release** pins the triggering `main` SHA before planning.
When a separate acceptance run has already passed, supply its full
`release_source` SHA on `main`. The workflow checks ancestry at dispatch
and calls [Release Gate](../../.github/workflows/release-gate.yml) on that
exact revision. A skipped Daily Alpha does not start checks.
Changelog jobs and PR creation use the SHA returned by the gate.
The metadata commit records that base in its `Release-Base` trailer. The
release PR may change only the permitted release metadata. The merge gate
checks the first release commit's parent and the recorded base. Rebasing
onto a different source or merging later product changes into the release
branch stops the release before any new acceptance request.

**Release on PR Merge** submits the PR head to the gate. Later merges
on `main` stay out of the build. The [source check](../../tools/release/release_source.py)
handles a squashed release by verifying the merged PR, the allowed
metadata diff and the resulting Git tree. It can fetch a closed PR head
after branch deletion. Daily planning and iOS release history use the same
check for a previous release tag. Manual publication, recovery and
promotion check the actual product candidate `source_sha`. Desktop binds
the approved catalogue to the CLI manifest digest. CLI publication checks
the CLI source separately. Package-channel publication requires a successful
product gate on the canonical publication run, including on manual retries. See [publication authority](#publication-authority).

Run **Prepare Release** (`.github/workflows/prepare-release.yml`) with `platform` (`desktop`, `cli`, `mobile`, `android`, `ios`, or `harmonyos`), `channel` (`alpha` or `stable`), optional canonical semver `version` (defaults to the current product version in `release/products.toml`), and optional `base_branch` (defaults to `main`). `tools/release/prepare_release.py` computes the next unused build number, selects the comparison baseline, updates `release/products.toml` (preserving LF bytes and unrelated sections), and initializes bilingual Markdown under `release/changelogs/<product>/v<version>-build.<number>.md` and `.zh.md`. A `mobile` release gives Android, iOS and HarmonyOS one shared build identity and creates two files per product. Each product uses its own comparison baseline. When an iOS comparison tag is unavailable, preparation uses the recorded prior iOS build's changelog commit if available, including the historical combined Markdown layout.

When a Desktop Stable promotion already has its metadata and bilingual build
changelogs on the base branch, preparation records the request in
`release/promotions/desktop/v<version>-build.<number>.md`. The request provides
the release PR diff. The workflow validates and previews the existing build
changelogs without regenerating them. Stable publication still requires the
native acceptance receipts.

The changelog jobs use `openai/codex-action@v1` with the repository variable `CODEX_MODEL` (default `gpt-6-luna`), optional `CODEX_REASONING_EFFORT`, the `CODEX_API_ENDPOINT` and `CODEX_API_KEY` secrets, and `.github/prompts/prepare-release-changelog.codex.md`. Before calling Codex, `tools/release/prepare_release.py render-prompt` pre-filters non-merge commits in the pinned comparison range using the shared product path classifier, strips commit trailers, and annotates each matching commit with its full hash, summary, matched direct or shared-engine paths (marking shared Go Engine packages compiled into Android, iOS and HarmonyOS via `bindings/mobile`), and any non-target platform paths. Codex runs read-only and returns structured English and Simplified Chinese Markdown bodies. Release tooling from the workflow revision resolves PR citations from both ASCII and full-width Chinese `(commit <sha>)` / `（commit <sha>）` suffixes, rejects unresolved commit references, and validates both bodies before writing the two files with their generated release headings. Validation rejects placeholders and limits each Desktop, Android and HarmonyOS body to 4,000 UTF-16 code units and each iOS body to 4,000 UTF-8 bytes.

When the comparison has no Desktop, Android, iOS or HarmonyOS release input changes for the selected product, the tooling writes the bilingual maintenance entry without calling Codex. It uses the same product path classification as daily Alpha planning.

For `mobile`, Android, iOS and HarmonyOS run the same changelog steps on
separate runners in that order. Each job restores the previous Git bundle
and adds its two localized files. The jobs use distinct checkpoint names
because `codex-action` can drop sudo only once per runner. All three jobs
must succeed before the PR can be published. The `publish` job runs `go run ./tools/docscheck` against the finalized release branch. If the check passes, the job pushes branch `release/<platform>-<channel>-v<version>-build.<number>` and opens a release PR against `base_branch` with each changelog preview.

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
Shared translations and bindings affect both mobile products. Locale entry
points in shared tools affect the corresponding native package. Swift sources and
`settingsIos.json` affect iOS. Documentation, tests, release metadata, and CI orchestration do not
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
Before pushing a Daily Alpha branch, the [release workflow](../../.github/workflows/prepare-release.yml)
checks that the target is `main` and the restored checkpoint provides
[`merge-daily-alpha`](../../tools/release/prepare_release.py).
It requests a merge commit that retains the prepared head in `main` after both
**PR checks** and **Release checks** pass. Failed checks or a changed head stop the
automatic merge. GitHub's branch rules still apply. Desktop follows its joint
CLI release flow, Android follows its GitHub and Alpha updater delivery flow,
and iOS follows its TestFlight and GitHub delivery flow.

After a same-repository release PR merges into the default branch,
[Release on PR Merge](../../.github/workflows/release-on-merge.yml) checks out
the exact gate output and validates the branch name, `release/products.toml`
and finalized changelogs. It runs `make relay-upgrade-e2e` there and confirms
the checkout still matches before passing that SHA as `expected_source` to
each workflow. It deletes the release branch after dispatch.

| Platform | Workflow | Other inputs |
|---|---|---|
| Desktop | `release-cli.yml` | `channel`, `version`, and the reviewed `accepted_build` for Stable |
| Standalone CLI | `release-cli.yml` | `channel` |
| Android | `release-android.yml` | `channel`, `publish=true` |
| iOS | `release-ios.yml` | `channel`, `publish=true` |
| HarmonyOS | `release-harmonyos.yml` | GitHub prerelease tag and `expected_source`, invitation testing only |
| Mobile | Android, iOS and HarmonyOS workflows | Same SHA, version and build. Android and iOS keep their channel and publish inputs. |

Keep the existing SQLite schema fingerprints fixed. When adding a migration, run `go test ./internal/store -run '^TestReleasedSchemaSteps$'`. Review the schema for the new step and append the fingerprint printed by the test to [the baseline](../../internal/store/testdata/released_schema_digests.json). The batch headless checks also run `make relay-upgrade-e2e` and upload its delivery receipts.

### Joint CLI and Desktop delivery

Run **Release CLI and Desktop** from the selected release source. Supply
`channel` and `version`. The entry uses `release-cli.yml` to retain the npm
trusted publishing identity. Leave `version` empty to release the CLI
independently. When `expected_source` is supplied, the `plan` job
authenticates that exact 40-character commit against the dispatched revision
under the [publication rules](#publication-authority).
For Alpha, it propagates that exact `source_sha` across planning, new CLI
and Desktop builds, legacy upgrade verification and Desktop delivery (`desktop_release.py acquire --source-sha`
independently checks the same source against the workflow run HEAD). This keeps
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

**Cloud session recovery rollout.** Deploy [refresh recovery](hybrid-relay-contract.md#cloud-session-recovery)
in Cloud before shipping clients. The joint build includes the session manager
in its source checks, but an independently installed `unicd` can keep running
after Desktop quits. An older writer can drop a pending request ID or send
the retired token without it. For a shared profile, stop all writers including
standalone services, update Desktop, `unic` and `unicd` together, then restart
only the updated copies. Before a downgrade, keep Cloud recovery available
and use a current client online to finish any pending renewal or sign out.
Stop all writers again before reverting them together.

CLI native packaging and the three Linux AMD64 end-to-end suites start from the same pinned commit. Candidate assembly waits for every native package and for the required suites to pass. Once the CLI build is available, the workflow stages its immutable build record alongside Desktop construction. The CLI and Desktop publication jobs use the exact recorded manifest digest. The CLI job publishes to npm and verifies its own public availability.

Desktop delivery preflights the GitHub draft and then stages its attachments alongside numbered R2 delivery. The public GitHub Alpha page waits for both results. The legacy checks verify twelve upgrade receipts. The two macOS ARM64 source versions run in sequence on one runner with separate source checkouts, test profiles and receipts. The workflow advances Desktop Alpha using the channel revision from the legacy staging receipt. It stores the verified selection under `joint-release/published/`.

After native acceptance, run **Record Desktop native acceptance** with the
exact Alpha build identity and the three platform receipts. The workflow
checks the catalogue digest and every package hash, GUI result and lifecycle
result. It stores the verified receipts under `joint-release/accepted/`.
The workflow can also register a previously published build that still
matches the public Alpha feed and its six updater hashes.

A Stable release PR selects one accepted Desktop build. The joint plan requires that exact build even when a newer Alpha receives acceptance before dispatch. Manual Stable runs without a selection choose the highest accepted build for the requested version. The plan pins the matching CLI manifest for the run. For new releases, the Desktop GitHub Release includes the exact locked CLI manifest. Historical releases recover it from the original CLI build record. The Desktop branch verifies and stages the legacy stable upgrade offer across all twelve native upgrade receipts before promotion, then verifies the public origin receipt, GitHub attachments and native acceptance using the channel revision from the legacy staging receipt. It uses the original signed assets and checks the channel revision and public feed. The CLI branch verifies the existing npm packages and promotes them to `latest`.

The same Actions run displays the two results. Re-run failed jobs to reuse each successful job and its artifacts. Recovering a CLI candidate skips CLI construction. Each product can complete while the other product is failed or still running. The final joint status reports the success of both products.

### Package-manager distribution

After a successful Desktop promotion on the default branch, `dispatch-package-releases.yml` dispatches eleven Desktop package workflows. They verify the Desktop job, its promotion receipt and its exact GitHub release asset hashes. A separate dispatch after the CLI publication job starts the Homebrew Tap Formula. Each dispatch checks its own product's publication result, including when the release reuses existing builds. The Tap Cask follows the Desktop promotion. Standalone CLI publication uses npm.

Package preparation paginates the job list for each attempt through the requested attempt. It requires the latest matching job to succeed and uses the original attempt's receipt when GitHub copies that job into a rerun. A jobs API error stops preparation.

The official Homebrew Cask workflow preserves the existing upstream Cask metadata while changing the build identity, architecture downloads, minimum macOS version, and Desktop-only release discovery. It checks the rendered Cask as a Cask in a temporary tap. For Stable, it audits the Cask online, verifies that livecheck selects the candidate, and installs and uninstalls it from a temporary app directory before submission. It checks the proposed PR body against Homebrew's current template before the human approval gate, includes that body in the prepare job summary, and checks it again after approval before creating the PR. It trusts only that temporary Cask and removes the trust and tap on exit. The official and Tap Desktop Casks use `https://release.uniclipboard.app/v1/desktop/stable.json` for livecheck. They take `identity.version` and `identity.buildNumber` from the feed and combine them as `version,build`. Both Casks download the exact GitHub DMGs for their recorded build. Chocolatey only pushes with a verified Stable promotion and rechecks the selected Stable feed before push. Alpha generates a preview, not a Community Repository submission.

The joint release summary records both publication results and both dispatch results. On the project repository's default branch, a successful joint release requires both dispatch requests to succeed. Package workflows and registry review continue independently.

Alpha runs prepare definitions and build preview packages. COPR submits to its separate Alpha project. Stable runs can publish or submit after rechecking the current Stable selection and native acceptance. Each workflow can be retried independently against the same joint run. Registry review and public package availability have separate outcomes.

Manual COPR preparation accepts the independent Stable deliveries listed in the [release contract](#package-manager-publication). `tools/release/package_channel.py` verifies GitHub metadata and published files without checking out the delivery branch. It checks native results for each file because a replacement job can cover only part of a platform. A preview does not submit an SRPM or prove Fedora package availability.

For the 2.8.1 maintenance build alone, a submission request on `main` runs the three Desktop packaging workflows on the pinned release source. This source is outside the main history and its original delivery lacked product verification. The COPR workflow checks all three results and the batch ledger before preparing packages and again before submission. It leaves the shared release gate and batch records unchanged. Only this COPR check compares the Helper and Desktop library search paths for equality. Other Nix runs require Pango in the Helper path.

The channel renderer writes the RPM spec with LF line endings on every host. This keeps shell commands generated on Windows executable by `rpmbuild` on Fedora.

The publication destinations are the project Homebrew Tap, Homebrew Cask, Scoop Extras, Chocolatey, WinGet, the project AUR packages, the signed x86_64 pacman repository, COPR and the Snap Store. Nix and Flatpak publish versioned first-party assets through GitHub Releases. Flatpak renders its AppStream metadata from `packaging/linux/app.uniclipboard.Unic.metainfo.xml` and validates it with `flatpak-builder-lint appstream` in `check-linux-metadata.yml` and `release-flatpak.yml`; Flathub itself still requires a human-authored submission per Flathub policy. See the [delivery runbook](../exec/0018-desktop-release-runbook.md#package-manager-distribution) for credentials, retry inputs and first-party installation.

Scoop Extras discovers updates from `https://release.uniclipboard.app/v1/desktop/stable.json`, not the repository-wide GitHub Latest release, which can be Android or iOS. It uses the Windows x64 updater filename from that feed only to read the version and build; Scoop still installs the matching Windows x64 or ARM64 GitHub portable archive and checks the GitHub SHA-256 list. The generated manifest uses four-space JSON indentation, retains `bin` shims for the bundled `unic.exe` and `unicd.exe`, and directs v1 users to the Desktop setup wizard for an explicit history import.

Scoop Extras and WinGet use `tools/release/windows_submission.py`. The publisher reads the upstream tree, applies only the generated manifests and creates a numbered branch in the verified fork through the GitHub Git API. It never updates the fork default branch. A retry checks the parent, changed paths, contents and PR head. A conflicting branch or closed submission requires review. The publisher checks Stable before creating the branch and before opening the PR. Submission and upstream approval are separate outcomes.

Homebrew Cask retains its Git submission path. If workflow files differ, it requires a fast-forwardable fork before pushing a new branch.

WinGet declares the schema for each manifest type and validates the complete set on Windows before submission. The Chocolatey package declares the required `clipboard`, `clipboard-manager` and `sync` tags. Snap repackages the accepted Debian artifact, excludes its host launcher symlink, and checks the finished archive before upload. The Snap command points directly to the packaged Desktop executable.

The AUR source recipe follows main and uses its checked-in CLI lock. The CLI publication job checks both Linux targets and proposes a compatible newer lock when shared sources differ. A maintainer reviews and merges the lock. On a direct `main` push that changes the CLI lock in `release/products.toml`, **Release checks** verifies the lock and runs the Arch source build against the pushed revision. Preview dispatches pin the workflow commit. Download or integrity errors stop recovery.

Stable source delivery pins makepkg to the same main commit used for both CLI checks. It restores the rolling branch in the public PKGBUILD and .SRCINFO while preserving the computed package version. On a shared-source mismatch it tries newer published CLI builds in descending version order. If none fits, it requests a standalone CLI Alpha release PR, subject to review. If main changes again during that CLI build, the standalone CLI workflow rechecks the pending source request. Only a reviewed CLI PR can start another build. A deferred source job records an `aur-waiting-<identity>` artifact and fails explicitly. On a main lock change, `aur_resume.py` checks the current Stable identity and the originating AUR workflow, then dispatches `source_only` with the original joint run and attempt. A newer `aur-published-<identity>` receipt or an active AUR source job for the same request suppresses recovery. The normal delivery checks still apply. If the waiting marker expires, manual dispatch still requires the joint run’s original Desktop promotion receipt and native acceptance records. Stop if those records are unavailable.

Desktop staging can acquire a published lock from the exact CLI release tag and verifies the manifest, target packages, and shared-source compatibility. A configured CI build record supplies candidate artifacts for an unpublished lock.

The Desktop dispatcher passes `publish=true` to all channels and adds `publish_binary=true` only for AUR. For a verified Stable release, the AUR workflow publishes both `uniclipboard-git` and `uniclipboard-official-bin`. Alpha AUR runs remain previews. Manual runs of `release-aur.yml` default both publication inputs to `false`.

AUR runs the source and binary packages as independent matrix jobs with fail-fast disabled. Each job verifies the release identity. A failed job keeps the workflow red and does not cancel its sibling. The `binary_only` recovery mode requires both publication flags and omits the source job. The `aur-definitions-source` and `aur-definitions-binary` artifacts contain the respective recipe, generated `.SRCINFO` and package archive.

If the rolling source lock is stale during a Stable release, the AUR workflow can publish only `uniclipboard-official-bin` with `publish=true`, `publish_binary=true`, and `binary_only=true`. This path still verifies the accepted binary package and current Stable channel. It does not publish or validate the rolling source package.

`go run ./tools/package -product cli` builds `unic` and `unicd` for the current target. The versioned archive contains those programs and the `uniclip` alias. Unix archives preserve the relative symlink. Windows archives provide `uniclip.cmd`. Development packaging through `make package-headless` and `make package-desktop` remains available and unsigned.

### Release notification workflow

[`release-issue-notices.yml`](../../.github/workflows/release-issue-notices.yml) listens for
GitHub Release publication and promotion. GitHub suppresses release events created
with `GITHUB_TOKEN`, so Desktop, Android and CLI publishers also dispatch
`release-issue-notices` after publication. iOS uses the native release event
from its dedicated token. The notification job runs from the
default branch and reads the published page by tag. Dispatch failure does not
block distribution. CLI build records currently contain no changelog citations.

[`issue_notices.py`](../../tools/release/issue_notices.py) resolves direct issue
references and follows merged PRs to their GitHub closing links and explicit
issue references such as `Refs #123`. It ignores contributor credits and foreign
repositories. It reads both languages and deduplicates by issue, release ID and
preview or stable stage. A preview invites the reporter to test. Stable comments
use the issue's bug or enhancement label when available. These comments never
close issues.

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
