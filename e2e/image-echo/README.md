# Image echo acceptance matrix

Start each run with all rows marked NOT RUN. A row with variants needs a result per variant.
Use synthetic images and dedicated profiles. Keep system clipboard changes on authorized test devices.

## Setup and independent checks

- Pair A (physical iPhone) and B (physical Windows PC) in both directions. Enable automatic sync, automatic apply, image and file history, local audit and one eligible target per device. Disable unrelated sync clients for the control run. Record actual permissions and observer state. Verify each direction with a distinct control image before and after the run.
- Start with fresh history and settled queues. Send a unique screenshot S once from A. Confirm one logical send, one terminal receipt, one visible S on each device and successful B read-back. Save this checkpoint. Count history across images, files and mixed items with filters off. Check both persisted records and visible rows, including after reopening the UI. Do not use thumbnail similarity alone.
- Unless specified, rows give deltas from that checkpoint. For injected changes use a separate native clipboard writer. Require a new stable generation for each change. Verify marker equality in memory. Wait for each observation before writing the next, except in race cases. A missing observation cannot prove blocking.
- Use a small plain PNG and a full-resolution phone screenshot. Prepare losslessly re-encoded pixels, a one-pixel edit, one image file, and a mixed image with one absolute image path. Use a fresh independent file for the file variant. Never resolve paths supplied as text.
- Wait for terminal receipts and observer progress. Watch for late effects for 60 seconds after the last action, with snapshots at 0, 3, 12, 30 and 60 seconds. Treat an offline peer, failed control, missing observation evidence or unresolved operation as inconclusive. A timeout cannot establish a negative assertion.

## Expected outcomes

| Code | Required result per stimulus |
| --- | --- |
| Quiet | No new logical sends, receipts, history commits, visible rows or echo blocks. A repeated native snapshot can be skipped or unchanged. |
| Block | B returns echo. No history commit, operation, delivery, new row or clipboard overwrite on either device. Exactly one new blocked trace on B when audit is enabled. |
| Send | One new logical B send and one confirmed A receipt. Verify the expected payload, normal history policy and no automatic return from A. Count send operations independently of row reuse and network retries. No echo block for the initiating action. |
| Observe | Record the actual outcome and evidence. This row cannot qualify the original incident as fixed. |

## P0 — incident, positive controls and user intent

| ID | Stimulus | Expected |
| --- | --- | --- |
| 01 | Leave both devices idle after the checkpoint. | Quiet |
| 02 | Open, scroll and dismiss Windows Quick Panel three times. Never copy or paste. Repeat with the iOS history view reopened. | Quiet. Opening the panel must not write the clipboard. |
| 03 | Repeat 02 in the original physical environment with its usual background apps. No injected writer. | One visible S per device and zero return sends. Record external writes separately. If there are extra rows or sends, fail the incident even when the decision matches the fallback policy. |
| 04 | Republish S with its verified marker, first as an image, then as a single image file, then as an image with an absolute path. | Block × 3. Original history identity and source remain intact. |
| 05 | Republish two marked mixed snapshots with different paths 12 seconds apart. Repeat after a 60-second delay without an intervening independent copy. | Block per observed generation, including the late one. |
| 06 | Keep the marker and re-encode a supported small PNG losslessly. | Allow one additional send when image chunk metadata changes. Verify receipt bytes and watch for another return. |
| 07 | Copy S from another application with a new generation and no marker. Run independently at 100 ms, 2.9 s, 3.1 s and 12 s after read-back. | Send each time. Record actual timing. |
| 08 | Copy the same image file twice from the file manager. Repeat with an ordinary image editor copy. | Send × 2 per variant. Confirm the intended file or image representation. |
| 09 | Trigger explicit image submission three times, waiting for completion between actions, without changing the native snapshot. | Send × 3. Separate requests must remain distinct. |
| 10 | Replay one blocked observation with the same epoch and sequence twice. Then notify again for the identical native snapshot. | One original Block in total. No additional audit, history or delivery. |
| 11 | Keep the marker but change one pixel, add a caption, add HTML or attach a second file. Reset the checkpoint for each variant. | Send each eligible variant. No loss of unrelated content. |
| 12 | Copy unrelated T, then republish S carrying its old marker. Repeat after replacing the binding with a new verified apply. | Send for stale S. An old marker cannot restore its association. |
| 13 | Republish S with a stripped or foreign marker and a fresh generation. Separately simulate a deliberate OS copy preserving the current marker and pixels. | Observe. The former follows ordinary admission. The latter can be blocked without an explicit intent signal. Record both as attribution limits. |
| 14 | Inspect, flush, export and reopen audit after 05. Repeat with audit disabled, then re-enable. | See audit checks below. Blocking must be independent of audit availability. |

## P1 — lifecycle, limits and regressions

| ID | Stimulus | Expected |
| --- | --- | --- |
| 15 | Apply received content with a valid active token. Repeat with an expired token. | Valid token produces Block. Stale token conflicts without moving the baseline or claiming a verified echo. |
| 16 | Defer apply, fail the write or change clipboard ownership before read-back. Then copy S intentionally. | No verified binding from the failed attempt. Preserve the competing copy. Explicit S sends once. Check uncertain local-only handling separately. |
| 17 | Suspend and resume, restart the observer or restart the app. Establish a new baseline before copying S. | Quiet on baseline. Fresh copy sends. Old markers do not survive as verified associations. |
| 18 | Race a user copy of T with automatic application of S. Exercise both orders using barriers at write and read-back. | No stale overwrite of T. Each observed user action sends once. No automatic return of S. |
| 19 | Change PNG ancillary data around 8 MiB while retaining image chunk metadata. Re-encode a large image. Compare single files around 16 MiB. | Matching image chunk metadata with the current verified marker can block. Conflicting metadata follows ordinary admission. A file above the size limit cannot match. Distinguish size-policy rejection from echo. |
| 20 | Repeat with JPEG, TIFF, GIF, WebP, HEIC and HEIF on supported hosts. Include derived PNG, animation and color metadata. | Verify the actual applied representation. Block exact marked repeats. Never infer equality from a thumbnail or one animation frame. |
| 21 | Two paired senders independently copy the same S. Then use A to B and C with B and C also paired. | Preserve both independent actions. For one A broadcast require one receipt per target and no secondary send from either receiver. |
| 22 | Deliver a duplicate transport receipt or reconnect during delivery. | One logical delivery per target. No additional history. Distinguish transport deduplication from an observed clipboard echo. |
| 23 | Run the existing text, rich-text projection and ordinary file-batch receipt cases. Test a single image file with a misleading extension. | Existing text and ordinary file policy stays intact. Identical image bytes alone cannot suppress a fresh copy. |
| 24 | Restore S from history locally, then choose an explicit send separately. | Local restore reuses history without dispatch. A verified marked rewrite blocks. Explicit send delivers once. |

## Audit checks

With audit enabled and a drained healthy queue, require one distinct local trace per blocked observation. Require origin `local_system`, impact `blocked`, reason `clipboard_echo`, steps `capture.echo` then `end.terminated`, and skipped processing, commit and sync. Verify source application when available, content type, count and size. Verify no history or operation link. Check the localized desktop reason and filtering. Search the exported trace and logs for fixture canaries in memory. Fail on payloads, file paths, fingerprints, write markers or copy IDs. Keep existing traces across disable and restart within retention. Disabled collection must add no traces or backfill them.

## Execution and evidence

1. Run the [paired Engine matrix](../../engine/image_echo_matrix_e2e_test.go) below. It uses independent profiles, a simulated peer network and synthetic observations. Device descriptors select policies. They do not run the mobile or desktop app.
2. Exercise write and read-back through [Windows](../windowsimage/), [X11](../linuximage/), [Wayland](../waylandimage/) and the [macOS named pasteboard](../../internal/nativeboard/board_darwin_test.go). Repeat 04–08 and 11 per supported native adapter. Test the actual OS copy command separately from injected writes.
3. Extend [mobile-to-desktop](../mobile-to-desktop/) for simulator or emulator to Windows VM coverage. Run 01–14 on the physical iPhone and Windows pair. Reverse direction for 01, 04–09 and 14 where supported. Repeat with Android, including foreground return and background capture. Run 21 with a third device. Mark unsupported variants with capability evidence.
4. Save a per-case receipt with case and variant, source revision and dirty build identity, OS and app versions, device roles, settings, fixture class, relative timestamps, generation-changed and marker-match booleans, observer result, operation and receipt deltas by direction, history commits and visible counts by device, audit counts and reason, redacted screenshots, replay steps and verdict. Keep the first failure before retrying. Use only synthetic content in evidence.
5. Report PASS, FAIL, INCONCLUSIVE, UNSUPPORTED or NOT RUN for each variant. Require all applicable P0 assertions and the physical incident run before claiming resolution. Report attribution limits separately. A policy-conformant fallback cannot turn a reproduced duplicate into a pass.

## Replay

Run from the repository root. Use a fresh output directory per attempt. Keep the complete directory on failure.
On macOS set `TMPDIR=/private/tmp` before running Go. Use a separate quiet run for timing probes.
Time starts after the apply report. The allowed scheduler delay is 50 ms.
Run the large fixture variants without the race detector so its instrumentation does not consume the read deadline.

```bash
set -eu
out=$(mktemp -d "$PWD/image-echo.XXXXXXXX")
echo "$out"
git rev-parse HEAD > "$out/base"
git status --short > "$out/changes"
go version > "$out/environment"
export UNIC_IMAGE_ECHO_MATRIX=1
matrix() {
  local dir="$out/$1"
  shift
  mkdir "$dir"
  go test ./engine -timeout 10m -count=1 -v -artifacts -outputdir="$dir" "$@" > "$dir/run.log" 2>&1
}
matrix timing -race -run '^TestImageEchoMatrix$/^07-' -parallel 4
matrix p0 -race -run '^TestImageEchoMatrix$' -skip '/^07-' -parallel 12
make desktop-e2e CASE=quick-panel > "$out/panel.log" 2>&1
if [ "$(go env GOOS)" = darwin ]; then
  go test -race ./internal/nativeboard -run '^TestNativeImageEchoE2E$' -count=1 -v > "$out/mac.log" 2>&1
fi
matrix p1 -race -run '^TestImageEchoLifecycleMatrix$' -skip '/^(19-bytes|19-file-.*|20-.*)$' -parallel 10
matrix limits -run '^TestImageEchoLifecycleMatrix$/^(19-bytes|19-file-.*|20-.*)$' -parallel 5
matrix regression -race -run '^Test(ClipboardEchoE2E|OriginalImageV2DirectAndRelayE2E|DerivedImageClipboardE2E|AutomaticClipboardIgnoresStaleReceiptFromAnotherPeerE2E|ReconnectCatchupPreservesOfflineClipboardE2E|SameTransferViaTwoBackendsIsCommittedOnce|ConcurrentArrivalsAndFailedFirstCopy)$'
```

- Read each `receipt.json` under `_artifacts`. Compare `checkpoint` and `watch-60`. The final B-to-A positive control runs after that snapshot. Save the desktop report referenced by the panel log, including diagnostics and checksums.
- P0 01 and 04–14 cover Engine admission and effects. The software Quick Panel scenario covers only the browse gesture in 02. Case 03 requires the original pair. Case 13 records attribution limits. Case 14 checks trace details, export, disable, re-enable and restart. Check the localized UI and platform source attribution separately.
- On macOS the native test uses a named pasteboard. On an authorized disposable Windows or Linux desktop only, isolate clipboard sharing, disable cloud sync, verify an empty clipboard and use a local temporary profile. Set `UNIC_DISPOSABLE_CLIPBOARD=1` for that test process only. Run `go test ./internal/nativeboard -run '^TestNativeImageEchoE2E$' -count=1 -v` or build with `go test -c` and pass `'-test.run=^TestNativeImageEchoE2E$' '-test.v'` to the binary. Verify the executable digest before execution. The test replaces the clipboard. Clean up only verified test content.
- The native writer and observer exercise 04, 06, 08 and 11. Independent writes are eligible for local history with sync disabled. The paired suite separately checks delivery. Native read-back runs after observation to avoid competing for the Win32 clipboard.
- P1 uses Engine apply tickets for 15–18 and 24. It exercises the byte and file boundaries, a phone-sized image, JPEG, GIF, a three-peer topology and file controls. It does not simulate every OS race, timeout or unsupported format. The regression suite exercises transport and other clipboard formats separately.
