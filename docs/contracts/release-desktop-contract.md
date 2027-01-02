# Desktop packaging and delivery contract

> Follow the [release contract](release-contract.md#desktop-installation-identity-and-update-ownership) and [release workflow](../architecture/releases.md).
> Stage the exact accepted CLI and preserve immutable build identities. Never rebuild during promotion.
> Require native format evidence and destination read-back before claiming availability.

| Task | Rules |
|---|---|
| Device-test packages, installed layout | [Single target](#single-target-device-test-packages) · [Production staging](#production-staging) |
| `unicd`, FlareRelease and delta updates | [Native updates](#native-application-updates) · [Delivery controller](#desktop-delivery-controller) |
| Draft recovery and release page | [Registration](#recover-registration-from-an-existing-draft) · [GitHub releases](#github-desktop-release-pages) · [Attachments](#attachments-and-publication) · [Legacy bodies](#updating-legacy-page-bodies) |
| Nix, Flatpak and Snap | [Linux sandbox acceptance](#linux-sandbox-acceptance) |
| Upgrade from 1.6.2 | [Upgrade evidence](#desktop-alpha-and-stable-upgrade-from-162-and-162-alpha2) |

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

Both macOS architectures target macOS 13.0. `app/desktop/build/macos-min.txt` supplies the deployment target for CGO compilation, linking and `LSMinimumSystemVersion`.
Explicit compiler flags prevent reuse of cached native objects built for a different target. The versioned macOS CLI packager disables CGO for source discovery and compilation, matching the release workflow.
Before signing or packaging, stage validation checks the plist and the Mach-O deployment target of each regular file in `Contents/MacOS`, including the locked CLI and service.
Production catalogue validation requires matching `acceptance.macos_minimum` on every macOS artifact, including previously built candidates selected for promotion.
This check establishes build metadata only. Runtime compatibility requires native acceptance on the minimum system.

Desktop packaging uses the platform assets in `app/desktop/internal/appicons`. macOS declares the multi-resolution ICNS through `CFBundleIconFile`. Windows executables embed the multi-resolution ICO and PE `VERSIONINFO` metadata (`Unic` description/product name and numeric version from `release/products.toml`) through architecture-specific `.syso` resources, and the NSIS installer uses the same ICO. Linux native packages and the source AUR recipe install scalable SVG and 48- and 512-pixel PNG icons under the hicolor theme. AppImage carries the 512-pixel PNG at its root. The stage manifest digests each staged icon. See the [asset guide](../../app/desktop/internal/appicons/README.md) for regeneration.

Desktop uses `Unic` in its application UI and launcher metadata. macOS localizes the existing `UniClipboard.app` basename to `Unic`. Linux changes the desktop entry `Name` field and keeps its existing filename, executable and icon keys. Windows NSIS writes the `Unic` uninstall display name to the existing registry key and replaces the previous Start menu entry after it creates the `Unic` shortcut. Windows in-app updates replace the private payload. Running the installer refreshes its Windows shell registration and Start menu entry.

Every Desktop stage also retains the root GPL-3.0 license and `licenses/BOARDUI-MIT.txt`, `licenses/Inter-OFL.txt` and `licenses/REMIX-LICENSE.txt`. macOS stores them in the application Resources directory; Linux and Windows store them with the private payload. The normal immutable stage file manifest hashes these notice bytes, and the format constructors preserve them. Windows delta updates use these files as inputs. The NSIS uninstaller removes the three notices and removes the directory only if empty. A local unsigned macOS application-archive replay verifies the actual archive and native identity/private-service smoke. It does not install or open a GUI.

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

The tray owns login registration and exposes the update menu command. Its application name and installation identity remain stable across roles and profiles. Profile-scoped activation uses Desktop IPC. The macOS bundle declares `LSUIElement` so the launcher, tray, Quick Panel, Update role, and bundled service start without a Dock icon. The GUI switches to regular activation as it opens its window and returns to accessory activation during graceful quit. Explicit application quit and updater relaunch retire owned Desktop processes. A previous build may leave a moved-aside view process holding its profile endpoint. The launcher can retire that process after verifying its OS executable identity. The Windows NSIS installer (`packaging/windows/installer.nsi`) uses MUI2 with automatic English, Simplified Chinese and Traditional Chinese language selection. For downgrade checks it compares the installed `DisplayVersion` and the installer version numerically, treating `2.9.0-build.1` as `2.9.0.1`. Equal builds can be reinstalled. Before installing or uninstalling interactively, it checks managed executables in the target install directory and prompts the user to stop those path-scoped running processes (including leftover `.old-<pid>` updater executables) and continue (retrying or canceling if locks remain), while silent (`/S`) and legacy v1 update paths remain non-interactive. Interactive installation finishes with a checked-by-default option to launch `unic-desktop.exe`; silent installs skip GUI pages and legacy v1 updates retain their explicit restart path. Native process and login acceptance remain separate from package construction.
macOS bundles retain `app.uniclipboard.desktop`, while Linux desktop entries, AppStream metadata, Nix, Snap metadata, and Flatpak use `app.uniclipboard.Unic` so the XDG portal app ID does not end in `.desktop`. The Windows installer retains the v1 per-user uninstall registration, checks or stops running owned executables in `$INSTDIR` before replacement or removal, and preserves user data.
Actual v1 installer replacement and GUI behavior of a formally installed package remain unverified. Source-built Windows ARM64 native role/lifecycle acceptance is recorded separately in the [process receipt](../exec/desktop-process-lifecycle.md).

`tools/package/channels.py` renders twelve channel definitions from exact local artifact hashes. Mixed builds, missing inputs, unsafe filenames and modified files fail.
The self-managed Tap retains both CLI Formula and Desktop Cask roles. The AUR workflow builds `uniclipboard-git` from source and repackages a verified Desktop Debian artifact as `uniclipboard-official-bin`. Both recipes require GTK 4.14 or later, GTK4 layer-shell, libXext and libpulse. The binary recipe pins the x86_64 and aarch64 artifacts by SHA-256. The workflow builds the x86_64 package and generates its `.SRCINFO` before any push. Binary publication requires an explicit `publish_binary` dispatch input, a current verified Stable release, and AUR write access.
The renderer records definition hashes and pending publication states. Separate channel workflows consume its output and own submission, signing and publication.
`tools/package/pacman.py` requires an exact package lifecycle receipt, clean production provenance and an explicit signing key environment before repository signing.
The lifecycle attachment entrypoint verifies the package digest and required observations before updating acceptance metadata.

`UNIC_MACOS_SIGNING_IDENTITY` and `UNIC_WINDOWS_CERT_SHA1` let the CLI builder sign executable files before archive hashing and native acceptance.
Desktop signing first verifies distribution signatures on the locked CLI files and signs only Desktop-owned bytes. Real certificate signing is unverified on this host.
The Desktop release workflow builds and locks its own bundled programs from the selected source. For standalone packaging, the [product manifest](../../release/products.toml) pins the CLI version, build number and manifest digest for Desktop. By default, `fetch-cli` downloads the selected target from the exact public CLI release tag and verifies it against the lock. With `--allow-ci`, a configured CI run ID selects the canonical build artifact and verifies its workflow and source. Without a run ID, `--allow-ci` uses the public release and verifies its complete target matrix and macOS signing metadata before downloading the requested targets.
On protected upstream `main`, the ARM64 macOS CLI build and its smoke check use a disposable VM for matching pushes and manual non-distribution builds. Manual non-distribution Desktop builds use the same pool. Native Desktop acceptance uses the VM for the nightly matrix and manual native runs at the triggering revision. Other platforms and alternate source revisions for native acceptance keep their hosted runners.

Desktop Alpha releases, including releases triggered by merging the daily release PR, stage and smoke-test the unsigned ARM64 Desktop bundle in a read-only job on a fresh VM. The release plan verifies the source against the dispatched revision or its ancestors. The signing job extracts the stage with the tar data filter, checks the source, metadata, CLI manifest and binary hashes, and repeats the smoke check before importing the Apple identity. The build host remains a trusted part of the release supply chain. By default, distribution jobs use GitHub-hosted runners.

For Desktop Alpha releases dispatched by `publish-desktop.yml` on protected upstream `main`, set `UNIC_MACBOOK_SIGNING=on` only after provisioning and verifying both signing roles on the external controller. The ARM64 CLI job builds, signs and tests in a fresh `clisign` VM. After the unsigned stage succeeds, a different `desktopsign` VM verifies the stage and signs and notarizes the app and DMG. The labels are `unic-mac-<run_id>-<run_attempt>-<role>`. Each job uses its own temporary keychain. Keep signing credentials out of the unsigned stage, legacy verification and guest seed. Intel builds, publication and Stable promotion retain their hosted runners.

The controller must admit the exact caller, protected ref, attempt, role and ARM64 matrix job. Verify Apple timestamping, notarization uploads and ticket retrieval in the isolated network before enabling the switch. Unset the switch for hosted signing. Set `UNIC_MACBOOK=off` to use hosted runners for all new Mac jobs, including staging and legacy checks. Changing a variable does not move a queued job. For recovery, rerun the affected job in the original run and verify the selected label, source, CLI lock and build number before continuing.

`build-desktop.yml` verifies the exact CLI lock against the selected source before it starts the six native build jobs. A target failure cancels queued and running targets. The workflow requires all six targets to succeed. Explicit distribution mode imports an ephemeral Apple keychain, signs the Desktop payload, submits a copied bundle to Apple notarization and staples the accepted ticket before final archive hashing, and signs, notarizes and staples the `ULFO` DMG container (`--notarize-container`). Credentials stay in the ephemeral keychain. Cleanup runs after failure as well as success.
Native package smoke keeps version inspection state-free, then explicitly initializes its isolated CLI profile with `unic migrate --initialize-empty --json` before shared-configuration IPC. Discovery HOME, XDG and Windows profile paths remain private. Portable and explicit data directories initialize independently; there is no gate bypass or direct receipt write. Disposable DEB lifecycle acceptance initializes before its first business command and verifies that the receipt survives upgrade and removal.

The package workflow runs nonvisual packaging and signed-update checks on six targets.
Linux also checks the DEB lifecycle in pinned Debian 13 (Trixie) containers with GTK 4.14 or later.
Batch and manual runs select all six targets. The package receipts record observed results. These checks do not publish.

### Native application updates

The service uses the [network proxy](local-service-config-contract.md#network-proxy)
for the feed and signed manifest. Desktop verifies the selection received
over private IPC. Each download owner applies the profile setting to mirror
selection, Range probes and retries. On Windows and Linux the Update role
reloads the profile before opening the selected artifact. On macOS the
service normally downloads it. On all three platforms the Update role can
reload the profile and fetch the full archive after the service has retired
if patch reconstruction fails. A cached selection does not own an HTTP pool.

On macOS, unicd starts the background Update role in a separate session. When restart confirmation stops unicd, launchd can signal the daemon’s process group without interrupting the Update role or its bundle swap helper.

The bundled unicd performs scheduled and manual checks. `internal/desktopupdate` converts the numbered FlareRelease feed into mygo manifests. The app version includes `-build.<number>` so later builds of one product version compare numerically. The Desktop Update role uses the pinned mygo SDK for extraction and installation. The adapter validates the target, archive format, bounded size, SHA-256, raw Ed25519 signature over the archive digest, and the signed embedded `release-identity.json`. On macOS, unicd fetches and verifies the archive. Desktop stages and revalidates the transferred file with its embedded public key before retiring any owned processes. On Windows and Linux, Desktop retrieves and verifies the selected archive directly. Manual and automatic downloads both wait for restart confirmation after verification while the original Desktop continues running. Choosing Later discards the staged archive and leaves the installed version in place for the next launch. Only Restart Now lets the Update role retire the owned Desktop processes, install the update, and restart the launcher. A full download may still be needed after confirmation if the installed base has changed. The Desktop package must lock a CLI build with the [update service endpoints](local-service-contract.md#desktop-updates).

Before a channel advances, publication signs and reads back the [numbered update manifest](release-contract.md#numbered-desktop-updater-and-delivery). The channel identifies the build and supplies localized notes. Both unicd and Desktop verify the signed artifact selection. The immutable manifest delegates only mirror selection to a separate FlareRelease key. At download time the downloading process requests a short-lived, independently signed list for the exact artifact and a fresh nonce. The updater combines validated regional mirrors with the official origin and GitHub release asset. It ranks sources by first-byte latency plus the time to read the same prefix. A missing, expired or invalid mirror list leaves both official sources available. Failed probes remain last so servers without Range support can still serve a full response.

Desktop and unicd select at most one signed delta for the exact installed build. Each download gets its own mirror lookup, staging file and digest check. The client compares the bounded mygo index with the release-signed identity of the target archive. mygo verifies the files it reconstructs. The first verified download prompts for restart. If reconstruction fails after confirmation, Desktop retrieves the selected full archive directly because the tray may already have retired unicd. A failed preparation cancels that installation attempt. See the [local service boundary](local-service-contract.md#desktop-updates).

[The standalone generator](../../tools/release/desktop_delta.py) builds the mygo codec in a temporary module. It checks the resolved upstream or UniClipboard fork version against the source tree's `go.sum`, verifies the module cache and redirects the codec's internal version import to the copied comparator. It authenticates both archives and checks the reconstructed tree before emitting an unsigned patch. The Desktop workflow requests the latest two eligible promotions from each of Stable and Alpha through the authenticated FlareRelease history endpoint. It deduplicates them and reads the matching catalogues and archives from R2. An unavailable base or a patch over the remaining size budget leaves the full path available. The publisher signs each verified patch and stores the signed selection after its objects. A retry verifies and reuses that selection without depending on the current channel pointers or retained base files.

Registration passes patches separately for digest-specific mirror management. The six full channel records stay unchanged. Deploy FlareRelease migration 0013 and the matching Workers before enabling this path in production. The [release contract](release-contract.md#numbered-desktop-updater-and-delivery) covers the signed metadata and deployment order.

The downloader shares a ten-minute deadline across sources. Each transfer stops after 30 seconds without progress. It makes up to three attempts or one per signed source if more are listed. A retry accepts a partial response only at the staged offset and with the selected total size. A full response starts over. A digest mismatch discards the staged bytes. When the last source completes a bad prefix from another source, it gets one additional clean download within the same deadline. The adapter verifies the complete archive before handing it to the installer.

`desktop.update_channel` accepts `stable` (default) or `alpha` and takes effect on the next check. Updater preferences use the v2 data directory. `release/products.toml` selects the durable `update_public_key`; an empty key disables in-app updates. The production private key must use mygo's raw Ed25519 format, independent of existing Minisign/Tauri keys. `go run ./tools/release/update-sign` generates a private key directory or signs archives from `UNIC_UPDATE_PRIVATE_KEY` without logging the private key. Its manifest mode adds the [mygo file signatures](release-contract.md#numbered-desktop-updater-and-delivery) for every archive and delta before signing the selection. Desktop reconstructs `signature2` from that selection for installation. The package linker and signing tool agree on the macOS bundle identifier and the existing Windows and Linux startup identifier.
The public Desktop Alpha feed selects the newer build from the promoted Alpha
and Stable pointers. The Stable feed uses only its promoted pointer. Desktop
requests its saved channel, and installing a Stable build through Alpha leaves
`desktop.update_channel` set to `alpha`.

The Desktop release workflow derives the bilingual updater notes from the finalized Markdown changelogs at the candidate's source commit. Each update check selects the release notes using the current `desktop.language`. The adapter sends the Chinese section to mygo for Chinese when the feed includes a translation. Other languages and missing Chinese translations use the English section.

The adapter sends the installed identity as `from=<version>-build.<number>` to the numbered Desktop feed. FlareRelease groups eligible published builds between the installed identity and the selected target under one target-version heading and feature/fix sections. Each bullet identifies its source version and build. Stable feeds include eligible Alpha builds so a Stable user sees changes developed across that release series. The response keeps the target artifact and metadata. Invalid `from` values leave the exact single-build notes unchanged.

The host enables automatic and native-menu updates for direct installations and standalone Windows portable archives with a regular `portable.dat`. System Linux packages, Snap, Flatpak, AppImage, Homebrew-owned bundles and portable archives on other platforms use external updates. Windows ownership receipts take precedence over `portable.dat`, including Scoop's `install.json` and the `update-owner` file NSIS records for winget and Chocolatey. Manual reinstalls preserve the NSIS receipt. Windows portable ZIPs and installers share the same signed updater archive for their target. mygo replaces the owned payload and preserves `portable.dat`, `data/`, the portable README and other unowned files. Public feed/key provisioning remains a deployment prerequisite.

The tray starts installation-source discovery in the background after the service is ready. Foreground startup continues independently. A manual update request shares in-flight discovery and retries once if the background result is unknown. A timeout or unexpected Homebrew error leaves the source unknown. Desktop requires a packaged update public key and an eligible installation source to register automatic updates or open the native updater. Lightweight background launch detaches unicd before handing discovery and registration to a short-lived helper scoped to that service generation.

The registered CLI build entry can also call `native-desktop-acceptance.yml` to run the canonical history/search/copy native-window case on all six targets. Its screenshots, continuous recording, source/binary hashes and cleanup receipt remain distinct from production installer and real-system clipboard acceptance. Windows arm64 records the pinned Go toolchain's unavailable race detector explicitly.

### Desktop delivery controller

`tools/release/desktop_release.py` acquires six-target candidates only from a successful canonical repository build, checks package/source provenance and assembles the complete 22-artifact catalogue. Production assembly requires native executable identity, macOS code signatures, Apple notarization and native updater signatures. Windows payloads and installers may be unsigned Authenticode for both alpha and stable. Their `signed`, `payload_signed` and `container_signed` fields remain false; release pages explicitly declare unsigned Windows. Test certificates never establish production signing. Raw Ed25519 updater signatures remain mandatory for every updater archive. The publication command verifies the exact locked CLI manifest.

The controller uses the maintained boto3 SDK with create-only conditional R2 writes and byte-for-byte read-back. It checks all existing objects before the first write. Four workers handle independent object checks, missing object uploads and public origin read-backs. It reuses objects whose bytes passed preflight. The catalogue and successful publication receipt remain immutable objects. It checks the deployed FlareRelease contract, authenticates with Cloudflare Access service credentials and registers the six updater archives and any signed deltas through the existing API. The Production environment pins the R2 endpoint. When dedicated S3 credentials are absent, the controller verifies the existing Cloudflare token and derives the SigV4 key in memory for the configured account’s default-jurisdiction endpoint. The read-only preflight compares the full bytes of a known v1 object with its accepted hash and checks both numbered contracts. Numbered Desktop registration accepts up to 640 MiB for all full updaters and patches combined and 512 MiB per artifact. All other formats remain downloadable immutable objects. Registration does not change a channel.

Promotion consumes the immutable availability receipt, requires an explicit channel revision and verifies public numbered identity/updater hashes after the API's compare-and-swap mutation. Stable requires one native acceptance receipt for each of macOS, Linux and Windows. Each receipt binds the catalogue SHA-256 and records passing GUI and lifecycle checks against the exact hash of every artifact for that platform. `release-desktop.yml` defines separate manual read-only preflight, publication and promotion operations. The Desktop workflow calls publication and promotion after their product gates. `release-cli.yml` can consume an accepted canonical run without rebuilding the locked CLI bytes.

After Stable channel read-back and GitHub Release publication succeed, the
Desktop delivery workflow dispatches a separate Stable documentation run
from the repository's default branch. This applies to both standalone and
planned Desktop promotion. The release summary links the documentation run.
A repeated promotion reuses the run associated with its Desktop release tag.
Dispatch failures leave Desktop package delivery eligible to proceed. Rerun
the dispatch job after a dispatch failure. Rerun a failed documentation
deployment from its link.

#### Recover registration from an existing draft

Dispatch `recover-desktop-alpha.yml` from the default branch after a Desktop run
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

Find drafts and published releases by exact tag across all result pages.
Bind `desktop/v<version>-build.<number>` to the accepted candidate source,
independent of the CLI tag and v1's `v<version>` tag.

#### Page source and notes

[github_desktop.py](../../tools/release/github_desktop.py) renders the
[Desktop template](../../.github/release-notes/desktop.md.tmpl) from
`m["source_sha"]`. A Git `--source-root` must contain that commit. Never
substitute working-tree files. `joint_plan.py fetch-stable` requires a fresh
`--output` directory. `export_source()` stages `release/products.toml`, the
historical Markdown and a matching `.source-commit` marker in a temporary
directory. Swap `source/` only on success and leave no staging files on
failure. The exported directory works inside a shallow checkout.

- Read `release/changelogs/desktop/v<version>-build.<number>.md` and its
  `.zh.md` counterpart. If a failed Desktop attempt advanced the build, allow
  only the same version's `release/products.toml` build number at or below
  the accepted number. Reject missing translations, placeholders and
  cross-version matches.
- For a new release, generate `desktop-notes.json` from those bodies. Drop
  the build heading, preserve section headings and lists, and localize
  standard headings in historical Chinese Markdown. Limit `en` and `zh`
  to 4,000 UTF-16 code units each. Register the staged bytes with FlareRelease.
  Reuse the verified attachment on resume and promotion.
- Apply the [Stable grouping rules](release-contract.md#stable-release-notes).
  Show English directly and fold Chinese under `<details><summary>中文变更日志</summary>`.
  Link every `blob/<source_sha>/...` changelog and `desktop-notes.json`
  under **Changelog Files**. Include comparison, source, installer table,
  bundled CLI identity, verification and any new contributors.
- New pages link the standalone CLI distribution separately from the bundled
  CLI and npm availability. Keep historical CLI links bound to their source.
  Describe Desktop downloads only and state the applicable signature format
  for each.

#### Attachments and publication

Both templates publish `SHA256SUMS.txt` as an attachment. The checksum list covers every other attachment. It never contains a checksum for `SHA256SUMS.txt` itself.

| GitHub Desktop page | `desktop-cli-manifest.json` | Attachments | Entries in `SHA256SUMS.txt` |
|---|---|---:|---:|
| [Current template](../../.github/release-notes/desktop.md.tmpl) | Exact locked CLI manifest | 33 | 32 |
| Historical template without a CLI manifest | Absent | 32 | 31 |

| Payloads common to both templates | Verification |
|---|---|
| 22 native artifacts and six updater `.sig` files | Match the catalogue. The algorithm is `Ed25519`. Each `.sig` stores the Base64-encoded signature over the archive SHA-256 digest, followed by a newline. |
| `release-manifest.json`, `desktop-notes.json`, `release-page.json` | Schema 1 page context binds catalogue and notes digests, previous comparison tag and generated contributors. Restore omitted context and reject conflicting supplied values. |

1. `github-draft` stages the page. Before writing or beginning R2 delivery,
   verify the tag, page identity and existing bytes. Reject unexpected,
   duplicate or changed assets. Only a draft can resume missing uploads.
   Reject a published release with missing attachments. Never upload to it.
   Download and hash every new upload. A mismatch leaves the draft unpublished.
   Later checks compare GitHub SHA-256 metadata with accepted files and
   download the full bytes when a digest is missing.
2. The `publish` workflow can run `github_desktop.py draft` alongside R2 delivery
   using the same catalogue and notes. The final `github_desktop.py publish`
   command requires a complete attachment set. Recovery verifies the original draft
   bundle before replaying delivery. Publish Alpha only when both operations
   succeed and the origin availability receipt matches. Set `prerelease=true`
   and `make_latest=false`. An Alpha retry cannot downgrade Stable.
3. `promote` verifies all attachments before changing the channel.
   A new Stable draft stays private until verified `desktop/stable` promotion.
   Require its matching receipt and set `prerelease=false`, `make_latest=true`.
   Remote delivery requires production signatures, native inputs and the
   exact CLI lock.

#### Updating legacy page bodies

If the original template contains `{{NOTES_URL}}` without
`{{CHANGELOG_FILES_SECTION}}`, accept only the exact original body or the
pinned `LEGACY_BACKFILL_TEMPLATE` rendered with the same source Markdown
and `release-page.json` context.

`update-body` preserves the first `before.json` snapshot and checks all
32 asset digests. After slow checks and before each bounded retry, compare
the live tag, release identity, attachments and body against that baseline.
An already applied target needs read-back only. Stop on concurrent edits,
including an operator restoring the legacy body. GitHub provides no atomic
compare-and-set on this PATCH. Send only `{"body": ...}`, retain
`first-failure.json` and verify all other metadata and digests are unchanged.

`preview --development` writes local files only. The
[process fixture](../../e2e/packaging/github_release.py) runs the real CLI
and release subprocess with a disposable credential and an explicit loopback
endpoint. Mark synthetic catalogue evidence as fixture-only. It establishes
transport behavior without creating a live release or a production receipt.

### Linux sandbox acceptance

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
native feed continues to use the [Ed25519 signature format](#attachments-and-publication).

Require native upgrade receipts for all six targets from each listed
source version before activating the matching offer. The older single-source
offer remains valid for `1.6.2-alpha.2`. Preserve v1 data during replacement
for explicit history migration.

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
from `publish-desktop.yml` or `prepare-legacy-desktop-alpha.yml`. The label is
`unic-mac-<run_id>-<run_attempt>-legacy`. Desktop Alpha and Stable runs use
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
