# 0053 step 4: macOS named-pasteboard image bytes

- Source baseline: `f723ca662bea8d1dd8e514b3adf62402096a6e91` on `inspect-issue-2738`.
- Approved contract: [original clipboard images](../../../contracts/original-image-contract.md).
- Scope: WebP, GIF, HEIC, and HEIF on the native macOS `Board` through an isolated named `NSPasteboard`.
- Status: macOS native Board named-pasteboard capture and write-back passed; cross-application and other-platform acceptance remain open.

## Failure inventory

1. A declared pasteboard UTI maps to the wrong MIME, or its bytes are silently synthesized or converted.
2. The host ignores the owner's advertised type order or changes rank when the same MIME appears twice.
3. A selected invalid or over-limit encoding falls through to PNG, another encoding, or a file.
4. A header-only check accepts a body that Engine later rejects without a typed capture failure or cleanup.
5. A copied image consumes 128 MiB in Go memory despite the private staged-file path.
6. A failed capture advances the observation baseline or leaves a staged file.
7. A write reads a different staged file, changes bytes, loses the copy ID, or reports success before the board confirms the write.
8. `ReadFormats` or `WriteFormats` includes a MIME that the native Board cannot read back with byte equality.
9. A MyGo GUI board inherits the native Board's format declaration without its staged-file and copy-ID path.
10. A named-pasteboard result is claimed as third-party cross-application or general-pasteboard acceptance.

## Acceptance

The native fixture writes each declared UTI to a named `NSPasteboardItem` and
reads through `Board.ReadForCapture`. It checks selected MIME, encoded size,
SHA-256, and an invalid preferred representation with a valid alternative.
It writes each representation through `Board.WriteWithCopyID`, then reads the
same named board and compares the MIME, bytes, and copy ID. It does not launch
a GUI application or access the general pasteboard.

The fixture proves only the isolated native AppKit path on this macOS host.
Third-party applications, the general pasteboard, and platform versions not
present in this run remain `NOT_RUN`.

## Result and reproducible receipt

The fixture was written before the native format mapping changed. Its first
run failed in all four format cases: `Board.ReadForCapture` selected fallback
PNG instead of the owner's rank-zero WebP, GIF, HEIC, or HEIF offer. After the
native Board added the four exact UTIs and enabled the four MIME values in its
capture decision, the fixture passed with race detection. The native adapter
then added these formats to `ReadFormats` and `WriteFormats` only when its
`SupportsOriginalImages` path and local import path are both present. The MyGo
GUI Board does not claim this native adapter capability.

Run from the repository root:

```sh
UNIC_MACOS_ORIGINAL_IMAGE_V2_E2E_RECEIPT="$PWD/docs/exec/archive/issue-2738/0053-step4-macos-named-board.json" \
  TMPDIR=/private/tmp go test -race -count=1 \
  -run '^TestOriginalImageV2NamedPasteboardE2E$|^TestReadOrderedImageRepresentations$' \
  ./internal/nativeboard -v
```

The [JSON receipt](0053-step4-macos-named-board.json) records owner rank zero,
the selected MIME and UTI, source/capture/native read-back SHA-256, and copy-ID
equality for each of the four formats. Receipt SHA-256:
`08965f8de2d9648a30f2e320fa4d4ab9bb47a875815f816d6a75d9e18ec0337e`.
The bad preferred HEIC fixture fails without falling through to a valid PNG.
The fixture ran six tests with no skips. It did not test large-image peak
memory, third-party producers, general-pasteboard focus, or another macOS
version.
