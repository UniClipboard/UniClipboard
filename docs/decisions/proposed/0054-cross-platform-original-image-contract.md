# 0054 · Cross-platform original clipboard image contract

- Status: Accepted on 2026-12-07; implementation and route-specific native acceptance remain in progress. The Android single-URI MIME rule was clarified by user confirmation on 2026-12-07.
- Scope: Issue #2738, all clipboard hosts, Engine, built-in peer transport, history, and optional external channels.
- Extends: 0051, whose accepted scope covers macOS capture and PNG/JPEG/TIFF peer history.
- Evidence base: source at `75fc4f0559fad4aacc8bb1bf176651f81ed68db9` on 2026-12-07. No native or end-to-end acceptance was run for this proposal.
- Target contract: [Original clipboard image contract](../../contracts/original-image-contract.md).
- Clarification (2026-12-07): The user confirmed the rule for a single Android clipboard URI with Provider `image/*` MIME and uncertain producer origin. The current normative rule is in the target contract; the accepted definitions below remain the historical decision text.
- Integration note (2026-12-07): This decision became 0054 because `main` assigned 0053 to the Quick Panel decision. Existing `docs/exec/archive/issue-2738/0053-*` receipts retain their historical names and hashes.

## Problem and evidence

The current Engine admits PNG, JPEG, and TIFF representations. Its built-in
peer preserves the admitted bytes, but other clipboard paths may convert or
reclassify them. These are source observations, not native test results:

| Boundary | Observed behavior | Source |
| --- | --- | --- |
| macOS capture | The first offered PNG, TIFF, or JPEG in that fixed order wins. A selected oversized image does not fall through. | `internal/nativeboard/board_darwin.go` (`contentTypes`, `readParts`, `readPasteboardPart`) |
| Windows and Linux capture/write | The normal format tables contain PNG only. Windows `FmtImage` is an alternate read path without a proven encoded-byte identity. | `internal/nativeboard/desktop_windows.go`, `desktop_linux.go`, `clipboard_x11_linux.go`, `board_desktop.go` |
| Android automatic capture | The importer can decode a failed or unsupported image to PNG; a large URI can become a file. | `app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/UnicEngineHost.kt` (`stageAndroidClipboardSnapshot`, `stageImageBytes`) |
| Android explicit upload | Only PNG remains a representation; other encoded images become files. Shizuku and overlay can classify by the first advertised MIME. | `UnicEngineHost.kt` (`stageOriginalClipboardImage`), `ClipboardUserService.kt`, `OverlayClipboardController.kt` |
| iOS capture/upload/write | Automatic capture and received non-PNG images can become PNG; explicit non-PNG clipboard images become files. | `app/expo/modules/unic-engine/ios/IOSClipboard.swift`, `UnicEngineModule.swift` |
| Engine and peer | JPEG/TIFF have a 128 MiB representation limit and require `original_images`; PNG uses the legacy 64 MiB path. | `engine/state.go`, `engine/original_image.go`, `internal/wire/wire.go`, `internal/wire/original_image.go` |
| External channels | `image_files_as_images` projects eligible files to PNG; normal plugin views omit JPEG/TIFF representations. | `engine/image_file_sync.go`, `engine/plugins.go` |

Existing products also separate clipboard-image behavior from file transfer or
history limits. [Apple Universal Clipboard](https://support.apple.com/guide/mac-help/copy-and-paste-between-devices-mchl70368996/mac)
describes copying an image between devices and directs multiple-file sharing
to a different workflow. [Windows Clipboard history](https://support.microsoft.com/en-us/windows/apps/using-the-clipboard)
lists bitmap among its supported formats and states a 4 MB item limit.
[KDE Klipper](https://docs.kde.org/stable_kf6/en/plasma-workspace/klipper/preferences.html)
exposes an explicit option for saving copied image data. None of these product
documents promises preservation of the source image's encoded bytes. This
proposal makes that boundary explicit for `unic`.

## Accepted definitions

1. **Offered clipboard representation.** A host selects one representation
   whose encoded bytes were explicitly offered by the clipboard owner. The
   selected MIME must match the encoded container. Its original bytes mean
   exactly those selected bytes, not the producer's unknown source file. When
   several encodings are offered, the selection is recorded and deterministic;
   no host may claim that the selected encoding was the producer's source.
2. **Imported image file.** A file picked, photographed, or copied as a file
   remains a file. Original bytes mean its file bytes. Its image MIME is
   retained, but its kind and sync policy remain Files. A separate explicit
   user action may request an image representation.
3. **Wire body.** An image representation carries its selected MIME, exact
   uncompressed byte count, and a hash of those bytes. Lossless transport
   compression may change the wire bytes only; the receiver restores and
   verifies the selected bytes before commit. A file uses the file wire path.
4. **Receiver clipboard.** History and export preserve the committed bytes.
   Clipboard write-back is separately guaranteed only when a host writes the
   same encoded bytes under the same MIME and native read-back proves equality.
   Decode/re-encode is a derived write, never an original-byte write. An
   unsupported write is reported without claiming clipboard application.
5. **Derived bitmap.** If no encoded representation is offered, a host may
   create a PNG from pixels only through a separately disclosed derived-image
   path. A failed import, invalid container, or exceeded limit cannot enter
   that path. A derived image must not be labeled original.

## Accepted format decision

The target Engine image representation set is PNG, JPEG, TIFF, WebP, GIF,
HEIC, and HEIF. This deliberately expands the public Engine and peer
contracts. The importer validates the container before commit. It does not
decode and re-encode to make a representation admissible. GIF animation,
multi-frame TIFF, WebP animation, metadata, and container brands remain in the
encoded bytes. Rendering a preview does not change the stored representation.

| Encoded container | Canonical MIME | Target representation policy | Target built-in peer body | Current Engine representation |
| --- | --- | --- | --- | --- |
| PNG | `image/png` | Images, 64 MiB | Legacy PNG bytes | Yes |
| JPEG | `image/jpeg` | Images, 128 MiB | Original bytes with `original_images` | Yes |
| TIFF | `image/tiff` | Images, 128 MiB | Original bytes; optional lossless Zstandard with `original_images` | Yes |
| WebP, still or animated | `image/webp` | Images, 128 MiB target | Original bytes with a new peer capability | No |
| GIF, still or animated | `image/gif` | Images, 128 MiB target | Original bytes with a new peer capability | No |
| HEIC | `image/heic` | Images, 128 MiB target | Original bytes with a new peer capability | No |
| HEIF | `image/heif` | Images, 128 MiB target | Original bytes with a new peer capability | No |

HEIC and HEIF remain distinct MIME values. The importer checks ISO BMFF brands
instead of trusting a filename or declared MIME. An ambiguous or mismatched
container is rejected with a typed invalid or unsupported result; it is not
renamed by its extension. MIME aliases are normalized only when the encoded
container confirms the canonical type. A peer that lacks the new capability
gets `unsupported`; no automatic PNG conversion or file fallback occurs.
Reusing `original_images` alone would let an older peer advertise support for
formats it cannot parse. The approved `original_images_v2` capability admits
WebP, GIF, HEIC, and HEIF image parts using the existing `kind="image"`,
MIME-as-name, original-size, and original-hash frame shape. PNG retains its
legacy frame. JPEG/TIFF retain `original_images` compatibility with older
peers; a v2 peer must also accept them. TIFF alone may use the existing
lossless Zstandard transport frame. Other image bodies remain unchanged.

The following platform matrix records byte-preserving source paths visible in
code. `C` means a capture path can pass the offered encoded bytes to Engine;
`W` means a write path supplies that MIME and its stored bytes to the OS.
Neither code-path observation proves native round-trip. `—` means the current
path does not preserve that format as an image representation. Target capture
is `C` for every format only when the owner offers encoded bytes; target `W`
remains conditional on native read-back evidence.

| Platform | PNG now | JPEG now | TIFF now | WebP now | GIF now | HEIC now | HEIF now | Target encoded capture / write |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| macOS Desktop | C/W | C/W | C/W | — | — | — | — | All C; W per native proof |
| Windows Desktop | C/W | — | — | — | — | — | — | All C when encoded format exists; W per native proof |
| Linux X11/Wayland Desktop | C/W | — | — | — | — | — | — | All C when encoded target exists; W per native proof |
| Android foreground/overlay/Shizuku | C/W | — | — | — | — | — | — | All C from URI or encoded item; W per native proof and mode |
| iOS foreground/extension | C/W | — | — | — | — | — | — | All C when offered; W per native proof and extension access |

Android automatic capture can import some non-PNG images after conversion or
as files; iOS explicit upload can import non-PNG images as files. Those paths
are intentionally `—` here because they do not preserve the original image
representation. Windows `FmtImage` likewise needs byte-identity evidence.

## Target entry-point matrix

`All` means the seven formats above, only when encoded bytes are explicitly
offered and the host can read them within its declared limit. `Native` means
the write set must be established by byte-for-byte native read-back on that
platform; it must not be inferred from image decoding. `—` means no clipboard
write is involved. Limits below are outcomes, not promises that each host can
buffer 128 MiB. Each host must publish its actual capture/write limits.

| Platform and entry point | Offered MIME / selection | Committed kind and policy | Wire MIME | Write-back MIME | Limit or unsupported outcome |
| --- | --- | --- | --- | --- | --- |
| macOS automatic clipboard | All; select one explicitly offered encoding | Representation / Images | Selected MIME | — | Typed failure for selected over-limit or invalid bytes |
| Windows automatic clipboard | All if native encoded bytes are available; bitmap-only input is derived | Representation / Images; derived PNG is labeled | Selected MIME or derived PNG | — | No claim of original bytes for `FmtImage` until proven |
| Linux X11/Wayland automatic clipboard | All if the owner advertises and supplies encoded bytes | Representation / Images | Selected MIME | — | Unsupported target or over-limit is explicit |
| Android foreground, overlay, Shizuku capture | All from an image URI/encoded item; inspect every advertised MIME | Representation / Images | Selected MIME | — | Unknown length must be bounded while streaming; no file/PNG fallback on failure |
| iOS foreground and extension capture | All explicitly offered encoded types; pixel-only content is derived | Representation / Images; derived PNG is labeled | Selected MIME or derived PNG | — | No automatic PNG conversion of offered bytes |
| Any platform, explicit clipboard upload | Same encoded selection as automatic capture | Representation / Images | Selected MIME | — | Typed limit, invalid, or unsupported outcome |
| iOS Shortcuts image input | All if encoded bytes and MIME are supplied | Representation / Images | Selected MIME | — | Oversized input fails; resizing or quality changes require a separate derived-image action |
| Android/iOS photo, document, or camera file | File bytes and verified MIME, or octet-stream if unknown | File / Files | File MIME | — | Configured file/protocol limits; no implicit image conversion |
| Desktop copied image file | File bytes and verified MIME, or octet-stream if unknown | File / Files | File MIME | — | Configured file/protocol limits; never default a known MIME to octet-stream |
| Built-in peer send and receive | Committed representation or file | Same kind and policy | Original representation MIME or file MIME | — | Missing peer capability is `unsupported` for that target |
| macOS, Windows, Linux history restore or received apply | Committed representation | Representation / Images | Already received MIME | Native, if proven | Otherwise `unsupported`; history/export still keep original bytes |
| Android foreground/background history restore or received apply | Committed representation | Representation / Images | Already received MIME | Native, if proven; report actual overlay/Shizuku route | Otherwise `unsupported`; do not mislabel an extension |
| iOS foreground/extension history restore or received apply | Committed representation | Representation / Images | Already received MIME | Native, if proven | Otherwise `unsupported`; a PNG conversion is derived |
| Optional external channel, disabled or absent | Original item unchanged | Original kind and policy | None | — | No projection work or plugin I/O |
| Optional external channel, enabled without opt-in | Supported legacy view only | Original kind and policy | Existing RPC MIME set | — | New representations are filtered until RPC support is approved |
| Optional external channel with `image_files_as_images` | One eligible PNG/JPEG/still WebP file | Original file / Files locally; projected PNG / Images for that channel | `image/png` to plugin | — | 16 MiB input/output, 16 MP; source file unchanged |

The optional external projection has different semantics from original-byte
delivery. It is never evidence that GIF animation or HEIC/HEIF bytes survived.

## Accepted selection and failure rules

- Enumerate all advertised types before choosing. Prefer the owner's explicit
  preferred order when the OS exposes one. Where it does not, sort canonical
  MIME strings in ascending byte order. Do not call an unadvertised OS
  conversion API an original representation. The selected MIME and selection
  rank are recorded in the fixture receipt; native evidence must establish which OS
  APIs preserve the owner's order.
- Validate the chosen encoded container against its canonical MIME. A wrong
  MIME, truncated stream, or ambiguous HEIF brand fails with a typed result.
  A filename extension never overrides encoded bytes and is not itself a
  reason to reject an image file. If its file MIME cannot be verified, retain
  file kind and use `application/octet-stream` rather than guessing.
- After choosing, a limit, permission, or import failure is final for that
  attempt. Do not switch to another representation, file kind, or PNG after
  failure. Capture may retry only after a new clipboard version is observed.
- Preserve existing 64 MiB PNG and 128 MiB JPEG/TIFF Engine limits. The
  approved 128 MiB cap for WebP/GIF/HEIC/HEIF needs a bounded
  streaming implementation. Keep configured file limits separate.
- `HostCapabilities.ReadFormats` and `WriteFormats` describe actual system
  clipboard paths. Engine admission and history export are independent of
  native write support. A format stays out of `WriteFormats` until byte-for-byte
  write/read-back passes native acceptance.

## Contract clauses affected

- `docs/contracts/engine-contract.md` §3.3 and §6.1: core/host format sets,
  MIME/container validation, representation limits, Images/Files policy,
  explicit import and failure semantics.
- `docs/contracts/engine-contract.md` §8: capture, `BeginApply`, and host
  capability accuracy.
- `docs/contracts/sync-backend-contract.md` “Original image parts” and
  “External channels”: peer negotiation and unchanged plugin projection.
- `docs/contracts/history-contract.md`: image kind, MIME, original export,
  and history restore behavior.
- `docs/architecture/pipeline.md` and `docs/architecture/overview.md`: only
  after the corresponding implementation is verified.

## Implementation and verification gate

The format set, `original_images_v2`, selection rule, representation cap,
and rule that unsupported native write-back leaves history/export intact were
approved before the target public contract was written. Implementation remains
separate from that approval.
Native end-to-end fixtures must compare source, committed, received, export,
and supported clipboard read-back SHA-256 values. The receipt must identify
platform, entry point, format, MIME, content kind, policy, limits, first
failure, and PASS/FAIL/NOT RUN. This draft alone does not establish native
support or close issue #2738.
