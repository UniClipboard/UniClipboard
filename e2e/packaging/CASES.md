# Package lifecycle failure inventory

For one-target construction failures and replay, read [single-target test package acceptance](../../docs/exec/0018-single-target-test-package.md). Run `python3 e2e/packaging/test_package.py` on macOS/Linux before changing that controller.

Run `python3 -B e2e/packaging/run.py` to verify versioned development builds use
`unic-development` for default and named profiles. Reject a development CLI lock
in a production Desktop stage before building. Preserve explicit portable overrides.

1. Missing CLI manifest, wrong lock digest, wrong CLI version/build, duplicate target, unsafe archive member, changed binary or missing acceptance: reject staging before building Desktop.
2. A CLI input or Desktop source changes during construction: reject the output; never overwrite accepted output paths.
3. Desktop build rebuilds or re-signs a locked CLI file: compare staged hashes with the accepted CLI package and reject.
4. Desktop and independent CLI expose the same owned files: install order and uninstall order must preserve the independent CLI.
5. Package versions sort an increasing build or product version backwards: actual package-manager comparisons must reject the encoding.
6. Linux package has missing runtime dependencies: clean package-manager installation must fail acceptance, even if --version works.
7. macOS bundle has an incorrect app ID, missing sibling service or unverified signing: bundle inspection and native acceptance remain separate.
8. Windows portable executable uses normal data paths: launch relocated programs and verify executable-relative portable roots, with explicit UNIC_HOME taking precedence.
9. Linux install/upgrade/remove modifies unrelated service/data or removes user data: fail lifecycle acceptance.
10. Corrupt or unsigned repository metadata is accepted as trusted: fail repository acceptance.
11. Channel manifests contain placeholder hashes, mutable URLs or a wrong target: fail rendering/preflight.
    Run `python3 -B e2e/packaging/channels.py` on Windows as well as Linux. The COPR spec must contain only LF line endings, including the checksum command in `%prep`.
12. Sandbox builds without clipboard/IPC/network permission acceptance: retain pending capability status; do not publish stable.
13. Incomplete candidate or altered package is promoted: reject before any external write.
14. Source-built outputs are reported as the upstream binary build: reject provenance classification.
15. Unsupported format/tool/platform/signing prerequisites: fail clearly without fabricating an artifact.
16. Reject macOS stages with mismatched plist or Mach-O minimum versions and reject production catalogues without matching macOS acceptance.

## Package job selection

Run `python3 -B e2e/packaging/package_scope.py` from the repository root.
Check `.cache/product-dispatch-e2e/package-scope.json`. Dispatch-only changes
select no native build. Platform moves keep both targets. An inconsistent
preview, missing count, wrong event parent or manual or reusable invocation
must select all six targets. This replay never constructs or publishes packages.

## Process entrypoint

`python3 e2e/packaging/run.py` builds the real native CLI, assembles its npm candidate, locks it in temporary metadata, builds Desktop, verifies identities without starting a GUI, and runs malformed-lock/input cases.
Use `--format deb` on Linux with nFPM to build the real package and inspect/install it in a disposable container with `linux-lifecycle.sh`.
The report and checksums are retained. Temporary binaries, profiles and npm archives are removed.
Public destinations, native windows and system clipboard acceptance are separate requirements.

## Signing, release and updater follow-up failures

- Missing/invalid Apple certificate or keychain password must fail without logging private material; temporary keychains must be removed on success and failure.
- Notary rejection/timeout must not mark a package notarized. Stapling must precede final hashing. Locked CLI files must remain byte-identical.
- A CI CLI candidate with the wrong workflow/run/repository/SHA, missing target or altered package must fail lock selection before metadata changes.
- Mixed Desktop sources, missing formats, absent lifecycle/signing receipts or an untrusted updater key must fail final assembly.
- A destination object with different bytes must never be overwritten; retry of identical bytes must resume; partial upload must not move a channel.
- A conditional write conflict must preserve the conflicting object and block registration and the availability receipt, even when other independent uploads succeeded.
- A live FlareRelease contract mismatch, stale revision or mismatched locked CLI manifest must prevent Desktop channel mutation.
- Run `bash e2e/packaging/package-github.sh` with Python 3.11+ and Git. Verify Scoop and WinGet leave the divergent fork default branch intact after upstream workflow drift. Interrupt before opening the PR, resume from the exact Git tree and reject changed content.
- Run `python3 -B e2e/packaging/product_dispatch.py` and verify `.cache/product-dispatch-e2e/SHA256SUMS` from that directory. Require both Linux lock checks, candidate selection, no mutation on integrity failures, bounded Alpha preparation and source-only recovery for the original run and attempt. No production registry writes are permitted.
- The same replay checks the manual COPR exception. Reject other attempts, unexpected branches, automatic selection and unrelated destinations. For 2.8.1 require all three checks on the pinned source, the trusted main workflow and a readable ledger without an active batch. Recheck before submission. The offline fixtures establish the gate decisions only. Verify public package availability separately with Fedora DNF.
- The Desktop dispatcher must accept a verified promotion while npm is pending or failed. The CLI Formula must follow its own successful publication job. A copied rerun job must resolve the artifact from its original execution attempt. The real `dispatch-package-releases.yml` step must dispatch all 11 channels with `release_run_id`, `release_run_attempt`, `publish=true`, and AUR-only `publish_binary=true`, failing closed on `gh` errors or parameter mismatches. The same replay injects a source container failure, checks the binary build still succeeds and guards both publication routes. Run `python3 e2e/packaging/product_dispatch.py` and verify `.cache/product-dispatch-e2e/SHA256SUMS`.
- Run `python3 e2e/packaging/publication.py` to verify separate signing keys and immutable signed metadata read-back before promotion. Replay [macOS daemon update acceptance](../headless/README.md#macos-daemon-update-acceptance) for mirror activation and revocation without changing the selected release. Run `python3 e2e/packaging/updates.py` to reject tampered metadata and signed rollback, observe overlapping range probes, prefer the faster origin, resume at the exact offset across sources and discard corrupt prefixes. Inspect `download_scenarios` in the report.
- Run `python3 e2e/packaging/updates.py` to inspect `delta_resume`. Require the exact installed base, reject duplicate matches and invalid signatures before discovery, and verify the patch digest and cross-source offset. A damaged patch must fail while the archive remains available. The transfer case uses opaque bytes. The native runner with a Go toolchain also compiles the standalone generator, rejects a damaged input and installs a real patch through mygo. Inspect `delta_install` for successful reconstruction, identity rejection, damaged-base recovery and cancellation. Expect one preparation callback per approved download attempt. Inspect `install_records` for one local diagnostic per installation attempt. Compare the requested payloads, verified sizes, fallback reason and outcome with the fixture transfers, cancellation and archive rejection. Run `python3 e2e/packaging/publication.py` to check authenticated base discovery, deduplication, signed patch read-back, registration and immutable retries after removal of the old catalogue.
- Run the native updater suite on macOS and Windows or under `xvfb-run -a dbus-run-session -- python3 e2e/packaging/updates.py` on Linux. Inspect both native restart checks. A confirmed startup must run build 2. Exit 73 before startup confirmation and launch again. Require the restored build 1 process to write its own receipt and the SDK to record the failed build. The isolated probe does not click the production restart dialog. Prebuilt transfer fixtures skip these startup cases.

- The updater must reject corrupt signatures, oversized responses, wrong format/target and downgrades. Run `python3 e2e/packaging/updates.py` on Windows to verify signed in-place replacement preserves the portable marker, profile and unowned files. Check that Scoop, winget and Chocolatey receipts take precedence even when `portable.dat` is present.
- Reuse mygo's native updater and authenticated extraction/swap implementation. Its raw Ed25519/SHA256 protocol must not be confused with Minisign.

## GitHub Release page migration

Before implementation, require real Python release subprocesses and the actual GitHub CLI against disposable HTTP endpoints. Cover v1-style page rendering; all 22 native attachments, manifest, checksums and six raw updater signatures; exact CLI references; immutable tag/source binding; idempotent interrupted draft recovery; changed/extra/corrupt assets; publication without availability; stable without promotion; stable-to-alpha downgrade; and isolated fixture credentials. Missing evidence or cleanup fails. Never create a real Release in this fixture.

## Desktop application artwork

- A placeholder replaces the supplied Unic artwork: compare staged resources with the canonical platform assets.
- macOS omits its icon declaration or resource: inspect the actual bundle plist and ICNS digest.
- Linux loses a launcher icon: compare the staged SVG and PNGs with their source bytes and inspect the installed hicolor paths in a real DEB.
- Windows loses executable icon resources: cross-build both architectures and check that the PE contains the full ICO frame count and app icon group.
- Check the native Dock, Windows and Linux window artwork against the corresponding platform assets during visual acceptance.
- Tray artwork loses template contrast: retain mygo template handling and the v1 macOS padding.
- Native visual acceptance requires separate authorization; process acceptance must not start the GUI.

## Unsigned Windows policy

Run `python3 e2e/packaging/signing_policy.py`. Real production-mode assembly and page-preview subprocesses must accept unsigned Windows for both channels and retain false signature fields. Real temporary Ed25519 signatures must verify. Missing macOS signing/notarization, missing/corrupt updater signatures, changed bytes, mixed source and wrong CLI locks must fail. All files are synthetic fixtures; no production key or remote mutation is used.

The canonical Windows lifecycle runner accepts `-IsolatedVMRoot C:\ProgramData\UniClipboard-Acceptance-<task>` only under SYSTEM in an explicitly authorized disposable VM scope. It refuses an existing root or installation. It initializes the task CLI profile explicitly, checks silent downgrade rejection and preserves the newer installation. Interactive personal accounts are rejected. This path establishes native process lifecycle, not interactive GUI or v1 replacement.
