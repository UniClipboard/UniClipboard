# 0077 · Signed Desktop delta updates with mygo

- **Status** — Accepted, implementation in progress
- **Date** — 2026-12-25
- **Scope** — Desktop installations eligible for the built-in updater on macOS, Windows and Linux, including standalone Windows portable installations.
- **Targets** — [Native application updates](../../contracts/release-desktop-contract.md#native-application-updates), [release contract](../../contracts/release-contract.md#numbered-desktop-updater-and-delivery) and [local service contract](../../contracts/local-service-contract.md).

## Decision

Keep mygo unchanged. Use its native file-level delta format and public installation API. Offer at most one direct patch from the installed build to the selected release. Always publish the full signed archive. Keep the current channel rules, installation ownership, restart confirmation and rollback behavior. No new user setting is needed.

The client reconstructs a fresh application directory from installed files and a signed patch. It needs neither the old archive nor a local copy of any intermediate release. Package managers, AppImage, standalone CLI distribution and mobile updates remain outside this decision.

## Why this approach

The [current updater](../../../internal/desktopupdate/source.go) authenticates a compressed archive and checks its embedded release identity. Reproducing that exact archive from patched files would tie clients to the release compressor and its metadata.

In a Linux AMD64 experiment from 2.7.0 build 7 to build 9, direct xdelta3 on gzip saved only 1%. Using installed binaries as the base reduced the patch to 20.49 MiB, but reconstructing the signed gzip took 18.60 seconds. The native mygo patch was 7.07 MiB. mygo can copy unchanged files, apply binary differences and include changed files whole when that is smaller. It checks the resulting files against its signed index. This avoids recompression and a second patch implementation.

### Cross-version evidence

The experiment used the Linux AMD64 updater archives from 2.6.0 build 7, 2.7.0 build 9 and 2.8.0 build 2 (Alpha). All three passed release-key verification. The target came from source `1deba04c8`. The harness used repository revision `c216080f6`, mygo `v1.0.0-beta.11`, Go 1.27.4 and an Apple M4 host. It signed experimental deltas with temporary keys.

| Path to 2.8.0 build 2 | Download | Bytes saved | Median local time (range) | Peak RSS | Patch generation |
| --- | ---: | ---: | ---: | ---: | ---: |
| Full archive | 62.14 MiB | — | 1.24 s (0.89–1.33) | 11.83 MiB | — |
| 2.7.0 build 9 | 4.69 MiB | 92.4% | 0.69 s (0.63–0.69) | 10.00 MiB | 79.79 s |
| 2.6.0 build 7 | 10.10 MiB | 83.8% | 1.46 s (1.32–2.19) | 11.86 MiB | 89.70 s |

Each path ran three times in rotating order. Local time includes signature verification and extraction or patch application. All nine output trees matched the target files, modes and link destinations. Background workloads were active. These measurements exclude network transfer, installation and restart. They establish feasibility for these artifacts only. Patch generation used up to 733 MiB of resident memory.

## Release selection and publication

1. For Stable, use the last two distinct promoted Stable builds. For Alpha, use the last two promoted Alpha builds and the latest Stable build. Deduplicate by version and build number. Select only older bases for the same native target. Freeze the base set before signing the immutable release. If a build can advance from Alpha to Stable, include the required Stable bases at first publication.
2. Verify the original signed archives and their embedded identities. Generate each patch from their final application trees, including platform signing and notarization outputs. Build a standalone release tool from the same pinned, unmodified mygo codec as Desktop. Isolate that build from application imports and preserve its license. Verify compatibility on every dependency upgrade.
3. Apply each patch to its exact base in isolation. Compare the complete staged tree with the full archive, including file bytes, paths, permissions and link targets. Omit a failed or non-saving patch before signing the manifest. A missing optional patch must not block an otherwise valid full release. Never relax the full release gates.
4. Bind the exact target identity file path, size and SHA-256 from the verified full archive in the signed release metadata. Sign the SHA-256 of each patch with the existing release key. Publish immutable objects, verify read-back and include only verified patches in the signed selection. Retain the existing full archive and channel URL for older clients. Never append patches to an already signed release.

A direct patch bounds the client to one reconstruction. Chaining would require several downloads, intermediate trees and additional failure handling. The extra generation and storage cost stays on the release side.

## Trust and download boundaries

Extend the signed per-target record in `desktop-update-v1.json` with optional deltas. Bind each exact source version and build to its target release, platform, format, canonical URL, size, SHA-256, signature and official fallback URLs. Require an unambiguous match. Keep the signed manifest size limit. The channel chooses the release. Only authenticated metadata may authorize patch bytes.

Both unicd and Desktop must verify the selection before exposing a matching delta to mygo. Preserve [direct and daemon downloads](../../../internal/desktopupdate/daemon.go). On macOS the candidate token must authorize only that candidate's selected patch and full archive. Reject arbitrary URLs and stale selections.

Reuse [mirror resolution](../../../internal/desktopupdate/mirrors.go) and [ranked downloads](../../../internal/desktopupdate/download.go) for each object. Register mirrors against the patch's own digest. Resolve a fresh signed list at download time. The mirror key can authorize locations only. Missing or invalid mirror data leaves the signed official sources available. Resume across sources only for the same object. Start a fresh transfer and resolve new sources when switching to the full archive.

## Verification, fallback and installation

- Verify patch size, digest and release signature before parsing. Check the exact source and target build identifiers. Apply only into an isolated staging directory. Preserve resource limits, path confinement, platform checks and ownership of installed files. Exclude portable data and user state.
- Before handing the patch to mygo, authenticate the target identity through the signed manifest. Require exactly one regular `release-identity.json` in the bounded patch index. Its path, size and digest must match the verified target archive. mygo then verifies the actual bytes of every reconstructed file against that index. The full path retains its archive signature and identity checks.
- If the base is unavailable or patch transfer, verification or reconstruction fails, discard partial output and try the verified full path once. An invalid release manifest, cancellation or failure of the final full path stops the update. Never install partially verified output.
- Confirm restart and prepare installation once per installation attempt, after verifying the downloaded object and before returning it from `Open`. Reuse successful confirmation only within that attempt, including a full download after a reconstruction failure. Cancellation or failed preparation must stop the installation. Never repeat preparation or turn a refusal into permission on fallback. Preserve mygo's swap and rollback ownership.

### Why verification and confirmation precede reconstruction

On macOS ARM64, the unchanged mygo installer applied a signed patch labelled 2.8.0 build 2 that actually reproduced 2.7.0 build 9. Comparing the indexed identity digest with the target archive rejected this fixture and triggered a successful full download. A damaged base also triggered a full download. The public progress and stream callbacks ran before reconstruction. Cancelling after `Install` returned did not prevent the helper from replacing the application on exit.

This design accepts a possible wait for the full archive after confirmation. If preparation retires a tray-owned daemon, Desktop must retain the verified full selection and resolve fresh sources for fallback. The client depends on the pinned delta index format. An unsupported format must never authorize a patch installation.

## Acceptance before rollout

Require signed publication and read-back for each supported target. Confirm that older clients still install the full archive. Verify matching and skipped builds, cross-version reconstruction, tampered metadata and patches, damaged installed files, interrupted mirrors, cancellation, full fallback, single confirmation, restart and rollback. Check both download owners and preservation of Windows portable data. Verify native signatures and macOS notarization after reconstruction. Measure bytes, latency, memory and temporary disk use on all six targets.

Isolated macOS acceptance used fixture keys, simulated confirmation and the public installer. Standalone generation reproduced the experimental patches byte for byte on macOS ARM64 and Linux AMD64 release inputs. Production registration, real Desktop confirmation and cross-platform acceptance remain open.
