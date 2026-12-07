# 0053 step 5: Windows and Linux encoded-image capture

- Source baseline: `db3269e7e` on `inspect-issue-2738`.
- Approved contract: [original clipboard images](../../../contracts/original-image-contract.md).
- Scope: explicitly advertised WebP, GIF, HEIC, and HEIF clipboard bytes on Windows and Linux X11. Wayland remains conservative until its pipe is bounded before reading.
- Status: Windows registered MIME and X11 TARGETS capture paths updated; Wayland keeps the prior accepted set until its dependency has a bounded pre-read path.

## Failure inventory

1. Windows `FmtImage` synthesizes PNG from a bitmap and is reported as the producer's original encoding.
2. Windows registered clipboard formats are enumerated but an unrelated registered name is treated as an image.
3. Windows reads a clipboard HGLOBAL before its `GlobalSize` exceeds the selected representation cap.
4. X11 `TARGETS` enumeration is mistaken for owner preference order; the selected MIME changes across owners.
5. X11 direct or INCR transfers allocate or append beyond the selected cap, or accept a truncated stream.
6. A selected invalid image falls through to another encoded representation or bitmap-derived PNG.
7. Wayland's dependency reads a full pipe with `io.ReadAll` before this host can check size; adding 128 MiB formats there would falsely claim bounded capture.
8. An unsupported received image is silently skipped on clipboard write but the host reports success.
9. Host `WriteFormats` claims an unverified new format after a cross-build only.
10. A cross-build or synthetic check is presented as native Windows, X11, or Wayland acceptance.

## Verification boundary

Windows and Linux cross-builds, bounded reader review, and static format-route checks are available on this macOS host. Native Windows/X11/Wayland clipboard sessions are `NOT_RUN` and require separate hosts. A code-only change cannot establish third-party owner ordering, format synthesis, or native byte equality.

## Implementation and local result

Windows enumerates registered MIME names through the existing clipboard
dependency. `FmtImage` remains an explicitly derived PNG path and never
becomes an encoded-image offer. The Windows read checks `GlobalSize` before
copying an encoded image. The shared decision now admits the four new MIME
values on Windows and validates their complete outer containers.

X11 enumerates `TARGETS`, chooses one canonical MIME without treating target
order as owner preference, and bounds direct and INCR property reads before
container validation. It now accepts the four new MIME values. An invalid
selected representation ends the attempt. Windows and X11 writes reject an
unsupported representation instead of silently skipping it.

Wayland still uses the dependency's `clipboard.Read`, whose `wlReceiveOffer`
reads the pipe with unbounded `io.ReadAll`. Its accepted image set remains
PNG/JPEG/TIFF. Adding the four formats there requires a bounded read before
the dependency allocates the entire offered body. No `WriteFormats` declaration
was expanded in this slice. The pre-existing Wayland JPEG/TIFF route also
lacks a pre-read memory bound; this change does not resolve that older gap.

Run from the repository root:

```sh
GOOS=windows GOARCH=amd64 go build ./internal/nativeboard ./app/desktop/cmd/unic-desktop
GOOS=linux GOARCH=amd64 go build ./internal/nativeboard ./app/desktop/cmd/unic-desktop
GOOS=windows GOARCH=amd64 golangci-lint run -c .golangci-strict.yml --new-from-rev=HEAD ./internal/nativeboard/...
GOOS=linux GOARCH=amd64 golangci-lint run -c .golangci-strict.yml --new-from-rev=HEAD ./internal/nativeboard/...
```

All four commands passed locally. The [machine-readable build receipt](0053-step5-winlinux-build.json)
records source hashes and separates build/lint `PASS` from native `NOT_RUN`.
No Windows, X11, or Wayland clipboard E2E was run on this macOS host.
