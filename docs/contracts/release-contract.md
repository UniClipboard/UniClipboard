# Product build and release contract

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
Default version-`dev` data uses `unic-development/`; released data uses `unic/`. Both remain separate from v1 data. The socket defaults to the chosen data directory and remains subject to platform path-length bounds.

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

## Desktop GitHub Release page contract

Stable GitHub pages for Desktop and Android group every bilingual build changelog for the same product version at the accepted source commit through the selected build; iOS Stable GitHub pages and FlareRelease `ios/stable` promotion changelogs group every bilingual build changelog strictly after the authoritative App Store Connect previously shipped `(version, build)` baseline (`READY_FOR_SALE`, `READY_FOR_DISTRIBUTION`, or `REPLACED_WITH_NEW_VERSION`, preferring `appVersionState` over deprecated `appStoreState` and never trusting `REMOVED_FROM_SALE` / `DEVELOPER_REMOVED_FROM_SALE` / `PREORDER_READY_FOR_SALE` alone or treating uncertain/incomplete scans as initial releases) through the target build at the verified source commit, spanning any skipped TestFlight-only marketing versions. Candidate build completeness across `(prev_live, target]` is discovered independently of existing changelog filenames by uniting merged `ios/v*` ancestor tags, first-parent `release/products.toml` `[products.ios]` history (covering untagged builds while excluding non-iOS commits, unmerged branch tags, future builds, and unrecorded gaps), and existing changelog files, failing closed on any paired, single-language, or blank/unfinalized gap. They show one version heading and group bullets under Features, Fixes, Breaking Changes, or Other Changes. Each bullet carries its source version and build, plus its PR number when present. Pages link every included source changelog. Missing or incomplete bilingual source files (including blank or paired-deleted build changelogs in `ios_appstore_changelog.py plan`/`render-prompt` and `github_desktop.version_changelog`), or a missing/non-ancestor App Store baseline without explicit `--allow-initial-release` (or uncertain/removed-only history), block Stable publication and App Store prompt generation.

Alpha pages and numbered updater notes remain bound to their exact accepted build. Stable promotion may change the GitHub page body after verifying the original Alpha body and attachments. When Desktop, Android, or iOS Stable promotion (`desktop_release.py promote`, `android_release.py promote`, `ios_release.py promote`) runs with `--source-root`, it computes the same `version_changelog()` bilingual summary as the GitHub Stable Release and sends it as `changelog` to FlareRelease, then verifies public `/v1/{desktop,android,ios}/stable.json` and admin `GET /api/releases/:id` read-back equality (for iOS: strict identity, `testflightBuildId` matching the verified ASC build, `manifestDigest` matching admin `contentHash`, `pub_date` matching admin `publishedAt`, bilingual `changelog` in both public and admin records, and no fabricated public `notes`, while verifying per-build short `notes` in the admin `GET /api/releases/:id` layer) before writing a promoted receipt; callers omitting `--source-root` or promoting `alpha` keep legacy behavior without sending `changelog` (`ios_release.py promote` additionally requires App Store Connect live verification via `verify-appstore-live` showing `READY_FOR_SALE` or `READY_FOR_DISTRIBUTION` for the exact `(version, build)` before mutating `ios/stable` or upgrading the GitHub Release from `prerelease=true` to `prerelease=false`, clamps preflight reads `(GET channel -> GET release -> GET activity -> GET channel)` to a single provable revision `R` to abort on concurrent interleaving before `POST`, enforces durable FlareRelease-backed compare-and-set where default `--forward-only` without `--expected-revision` permits only fresh first-time promotion, initial missing-changelog backfill on a clean `(R-1 -> R)` promotion, or continuous same-tenure `(pointerChanged -> ... -> R)` identical-content retry and fails closed on manual changelog edits, rollbacks, `withdraw_replacement`, pointer/content ABA, trailing non-promote events, missing audit transitions, or 500-row activity truncation until an operator confirms current revision via explicit `--expected-revision`, preserves explicit `--expected-revision R_req` compare-and-set while permitting exact-same `(releaseId, changelog)` recovery at `R_req + 1` based on the server's atomic `audit_logs` `(R_req -> R_req + 1)` transition, actor, and canonical `changelogSha256` without wall-clock comparison or coincidental content matches while ignoring `<= R_req` history and rejecting any post-commit movement or non-promote events, and `promote-ios-stable.yml` loads release tooling from the trusted workflow commit, pins `verify-appstore-live`'s producer `verify_run_attempt` and receipt digest across failed-job reruns, and checks out the candidate tag into an isolated `candidate-source/` directory). Desktop's `desktop-notes.json`, Android's `android-notes.json`, iOS TestFlight notes, and FlareRelease registration keep their immutable per-build content. Existing published Stable page bodies remain fixed on retries unless upgraded via `--promote-receipt` for iOS, which accepts only reconstructible Alpha or legacy same-version Stable bodies backed by the verified tag and IPA digest and refuses unknown manual edits without overwriting. `--fixture` restricts all ASC and FlareRelease service URLs, pagination links, and redirects strictly to loopback `http://127.0.0.1` before transport and disables proxy inheritance on fixture openers without altering production transport.

Use product tag `desktop/v<version>-build.<number>`. Bind its actual Git ref to the accepted source commit. Do not reuse CLI tags or v1's shared `v<version>` tag. GitHub page state is distinct from FlareRelease channel state.

Use the migrated v1 page sections: detailed bilingual changelog, comparison/source, changelog file links, installer table, bundled CLI identity, verification and optional new contributors. New pages link to the standalone CLI distribution and keep their bundled CLI identity separate from npm availability. Historical pages retain their source-bound CLI download section. Future Desktop releases extract detailed English and Chinese items from the fixed source commit `m["source_sha"]` (`release/changelogs/desktop/v<version>-build.<number>.md` and `.zh.md`, or the matching same-version `release/products.toml` build number `<= m["build_number"]` when an earlier joint attempt advanced the assigned build number), expand English items directly in the page body, collapse Chinese items inside `<details><summary>中文变更日志</summary>`, and link `Changelog Files` to every source Markdown file included on the page plus the `desktop-notes.json` attachment. Missing bilingual Markdown, unfinished placeholders, or cross-version mismatches fail closed. For a new Desktop release, generate the `desktop-notes.json` attachment from the same Markdown bodies with `en` and `zh` fields. Preserve list items and section headings and localize the standard headings in historical Chinese changelogs. Enforce the Desktop notes budget of 4,000 UTF-16 code units per language. Register the staged notes with FlareRelease. For a resumed draft or an existing release, verify and reuse any previously accepted attachment. Do not advertise mobile release support or claim every download has the same signature format. Keep the raw Ed25519 format for numbered updates. The legacy Alpha compatibility offer uses separate signatures verified with the embedded v1 key and binds to the selected numbered Alpha build. Activate it only after verifying matching native upgrade receipts for all six targets from each listed source version. The supported source versions are `1.6.2` and `1.6.2-alpha.2`. The older single-source offer remains valid for `1.6.2-alpha.2`. Program replacement preserves v1 data for explicit history migration.

Attach exactly the complete 22-artifact Desktop catalogue, six updater `.sig` files, `release-manifest.json`, `desktop-notes.json`, `release-page.json` and `SHA256SUMS.txt`. New pages also attach `desktop-cli-manifest.json` with the exact bundled CLI manifest bytes. The checksum list covers every attachment except itself. `release-page.json` keeps schema version 1 and binds the catalogue digest, bilingual-note digest, previous comparison tag and generated contributors to support deterministic later promotion. An existing context must match supplied nonempty inputs; omitted optional context is restored from the immutable attachment.

Preflight the tag, page identity and all existing attachment bytes before writes. Reject unexpected, duplicate, changed or missing published attachments. Resume missing draft attachments without replacing existing bytes. Download each new upload and compare its SHA-256. A mismatched upload leaves the page in draft and fails acceptance. Alpha retries cannot downgrade an already stable page. Pre-migration releases whose `source_sha` still holds the legacy template (`{{NOTES_URL}}` without `{{CHANGELOG_FILES_SECTION}}`) accept only two exact deterministic reconstructions without relaxing arbitrary bodies: the unbackfilled legacy template body, or the pinned backfill template rendered from the same `source_sha` bilingual Markdown and `release-page.json` context (preserving deterministic Stable promotion even if the default template later evolves). A Git checkout `--source-root` lacking the `m["source_sha"]` commit fails closed instead of reading the checkout working tree, whereas an untracked exported source directory (including `dist/catalogue/source` inside a shallow CI checkout, atomically staged in a temporary directory and stamped with `.source-commit` before replacing `source/` on success; `fetch-stable` itself expects a fresh `--output` directory per the shared `release_assets()` downloader contract) serves the exported `m["source_sha"]` files. Updating a pre-migration published page (`update-body`) preserves the first pre-write snapshot (`before.json`), preflights all 32 attachment digests, re-verifies live tag ref, Release identity, attachments and body against that initial run baseline after slow checks and before every retry (skipping duplicate writes with read-back verification if the target body is already live, rejecting concurrent changes including an operator restoring the legacy body from an initially backfilled state, and acknowledging that GitHub Releases REST API `PATCH` provides no server-side atomic conditional CAS), sends a single-key `{"body": ...}` patch, bounds transient retries while retaining `first-failure.json`, and verifies all non-body metadata and attachment digests remain unchanged.

Publication preflights the GitHub tag, draft identity and existing attachments before it starts R2 delivery. It stages and verifies missing GitHub attachments concurrently with R2 delivery from the same catalogue and accepted notes. Publication of the Alpha page waits for both operations and requires a matching successful origin-availability receipt. Alpha pages use `prerelease=true` and `make_latest=false`. Recovery verifies the original draft bundle before replaying R2 delivery. Channel promotion verifies the complete GitHub attachment set before changing the channel. Stable public pages also require a matching verified `desktop/stable` promotion receipt and use `prerelease=false` and `make_latest=true`. Production signature, native-input and exact CLI-lock checks apply to remote delivery.

Local development previews cannot mutate GitHub. Process acceptance may use synthetic catalogues only with an explicit loopback fixture URL and disposable GitHub CLI credentials. Its output must identify the fixture and cannot be used as a production receipt.
