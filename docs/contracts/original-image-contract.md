# Original clipboard image contract

- Status: approved target for issue #2738. Engine admission, history, export, and built-in peer transfer support all seven representations. The native macOS Board supports WebP, GIF, HEIC, and HEIF capture and byte-preserving write-back in an isolated named-pasteboard fixture. Isolated native Linux X11 and Wayland services captured, committed, and exported all seven MIME values with equal hashes. A Windows VM captured all seven registered MIME values through its native Board. Android API 36 foreground capture passed all seven formats, Overlay polling and event capture each passed one HEIF fixture, and Shizuku captured a synthetic HEIF URI with byte equality and typed failure terminal cases; see the [Android foreground receipt](../exec/archive/issue-2738/0053-step7-android-native.md) and [Shizuku receipt](../exec/archive/issue-2738/0053-step8-shizuku-provider.md). An iOS 26.3 Simulator passed foreground capture of all seven formats and explicit PNG/HEIC upload; see the [iOS native receipt](../exec/archive/issue-2738/0053-step7-ios-native.md). Remaining mobile routes and platform cases still require acceptance.
- Scope: clipboard capture and explicit upload, imported image files, Engine content, built-in peer transfer, history/export, native write-back, and optional external channels.
- Current implementation: the seven MIME values below are Engine image representations. WebP, GIF, HEIC, and HEIF use disk-backed import and `original_images_v2` peer negotiation. macOS declares read and write support for its accepted native Board. Windows and Linux declare read support for their accepted native paths; their native image write declarations remain PNG-only. Desktop adapters, Quick Panel and the mobile app use the same local PNG renderer for eligible single images. Mobile advertises native PNG writes only. Extensions without apply capability do not gain clipboard access. See the [Engine contract](engine-contract.md#61-输入与描述) and [built-in peer rules](sync-backend-contract.md#original-image-parts).

The Android application requires Android 11 (API 30) or newer. The support
cutoff uses the Android OS version's initial public release year, starting in
2020. It does not use a phone model's launch year. Older API 24, 26, and 29
emulator results are historical diagnostics; see the [support-floor receipt](../exec/archive/issue-2738/0053-android-support-floor.md).

An isolated iOS Simulator verified byte-preserving Keyboard GIF/WebP capture
and a Shortcuts HEIC import after controlled release of the Keyboard Engine
lock. The first Keyboard HEIC and lock-handoff runs failed; see the
[extension receipt](../exec/archive/issue-2738/0053-step9-ios-extensions.md). A later controlled
Keyboard HEIC run preserved its source bytes after explicit paste permission.
A normal switch to the system keyboard released the Engine lock. The first
read-only handoff run showed the system keyboard while the lock remained held.
The later paste-alert probe did not complete a keyboard switch, so it cannot
identify the cause of that first lock failure. The lock failure remains open.
Shortcuts did not convert the tested custom MIME offers or `public.heif`
clipboard offer to an `IntentFile`. HEIF clipboard input through
`Get Clipboard -> Sync to Unic` is currently unsupported and is listed in
the docs-site FAQ. A separate `Select File -> Sync to Unic`
control imported a HEIF file as an image representation with equal bytes.
An isolated Photos HEIC copy also passed `Get Clipboard -> Sync to Unic` with
source, history, and stored bytes equal; the clipboard offer itself was not
independently read back. Real Photos HEIF remains untested because the
simulator rejected the generated source during media import. These routes do
not yet have general native acceptance; see the
[route diagnosis](../exec/archive/issue-2738/0053-step10-ios-route-diagnosis.md).

## 1. Meaning of original bytes

An **offered clipboard image representation** is one encoded byte stream that
the clipboard owner explicitly advertises. A host chooses one supported
representation. Its original bytes are exactly the chosen stream. They do not
prove which file or encoding the producer started with. The host preserves the
chosen MIME and bytes through Engine import, history, built-in peer receive,
and export. A preview is a local derivative and cannot replace them.

An **imported image file** is a file picked by the user, produced by a camera,
or copied as a file. Its original bytes are its file bytes. It retains file
kind and Files policy even when its MIME starts with `image/`. A separate
explicit user request can import it as an image representation. A verified
file MIME is retained; when verification is unavailable, use
`application/octet-stream`. A filename extension does not establish MIME.

On Windows, **Copy image** in history detail or Quick Look explicitly applies
one image file to the local clipboard. Offer the action only after decoding
an eligible preview. Reopen the leased original and identify the container
from the bytes, including for `application/octet-stream`. Check the source,
container and full-resolution decode before writing. Keep a valid PNG intact.
Render JPEG, TIFF, GIF, WebP, HEIC or HEIF through the existing PNG codec.
Use **Copy first frame** for GIF and animated WebP. The renderer retains its
source limits of 128 MiB, 20 million pixels and 8,192 pixels per dimension.
The clipboard PNG limit is 64 MiB. The preview cannot supply clipboard pixels.
The original file, send policy, export, automatic application and ordinary
file restore remain unchanged. No plugin projection is involved.

When an Android clipboard has one item carrying a `content://` URI, a Provider
MIME of `image/*` selects the image representation path, including when `ClipDescription` only
advertises `text/uri-list`. This MIME establishes an offered encoded image; it
does not establish whether the producer copied a source file. An explicit
file-picker, document, camera, or file-transfer entry point remains a File even
when its verified MIME is `image/*`. If the Provider MIME cannot be resolved
and the clipboard has no image MIME, the host does not infer an image from a
filename or URI extension. Classification of third-party file-style clipboard
URIs is source-dependent and requires native evidence.
This rule does not define multi-item `ClipData` classification. The current
Android hosts can examine the first item. No general multi-item classification
guarantee is claimed here.

A **wire body** may differ from the original bytes only by a declared,
lossless transport encoding. The receiving Engine restores the original byte
count and verifies the original-byte hash before commit. A file uses the file
wire path. An image representation uses the image path and Images policy.

A **receiver clipboard** provides an original-byte write only when the host
writes the committed bytes under the same MIME and a native read-back proves
byte equality. A successful history commit, preview render, decoded paste,
or OS write call alone does not establish that guarantee. If no native format matches, the host may use a **derived clipboard PNG**
only when the Engine issues a ticket for that purpose. Without either route,
application returns `unsupported`. History and export retain the original.

Hosts with a PNG writer can offer JPEG, TIFF, GIF, WebP, HEIC and HEIF for this
local operation. Only one image representation under the Images policy is
eligible. Files, mixed content and peer negotiation are unchanged. Use the
first display image at full resolution. Animation, additional pages and
metadata remain in the original. TIFF input supports up to 8 bits per
channel. Limit input to 128 MiB, each side to 8,192 pixels, total area to
20 million pixels and PNG output to 64 MiB. Finish conversion before opening
the clipboard for writing. On conversion failure leave the clipboard intact.
Verify the PNG read-back and use it as the observation baseline. Do not
forward the derived copy or report an original-byte write.

## 2. Formats and bounds

The Engine representation set is the following seven canonical MIME
values. Engine validates the encoded container against the declared MIME
before commit. Validation must not decode and re-encode the image. GIF and
WebP animation, multi-frame TIFF, container metadata, and image metadata stay
in the stored bytes. A mismatched or ambiguous container is rejected with a
typed invalid or unsupported result. MIME aliases may normalize only after
container validation.

| MIME | Image policy | Representation cap | Built-in peer body |
| --- | --- | --- | --- |
| `image/png` | Images | 64 MiB | Legacy PNG bytes |
| `image/jpeg` | Images | 128 MiB | Original bytes; `original_images` |
| `image/tiff` | Images | 128 MiB | Original bytes; optional lossless Zstandard frame; `original_images` |
| `image/webp` | Images | 128 MiB | Original bytes; `original_images_v2` |
| `image/gif` | Images | 128 MiB | Original bytes; `original_images_v2` |
| `image/heic` | Images | 128 MiB | Original bytes; `original_images_v2` |
| `image/heif` | Images | 128 MiB | Original bytes; `original_images_v2` |

HEIC and HEIF remain distinct MIME values. The importer validates their ISO
BMFF brands; it does not infer either MIME from `.heic` or `.heif`. The 128 MiB
new-format cap requires bounded, disk-backed import and receive. Configured
file limits and the existing total/part limits remain separate. A host may
declare a lower native capture bound, but must report a typed limit outcome
instead of changing content kind or encoding.

## 3. Capture selection and failure

The host enumerates all explicitly advertised types and chooses one encoded
representation. It uses the clipboard owner's preferred type order when the
OS exposes that order. Otherwise it sorts the supported canonical MIME strings
in ascending byte order. If the same MIME occurs more than once, the first
owner-advertised instance wins. The acceptance receipt records the selected
MIME and rank. A host must establish through native evidence whether an OS API
preserves owner order or synthesizes bytes. A synthesized encoding is a
derived image, not an offered original representation.

The chosen representation is validated once. An over-limit stream, unknown
length that cannot be bounded during streaming, denied permission, invalid
container, short/extra read, or import failure ends that capture attempt with
a typed result. It does not fall through to another encoding, file kind, or
PNG. A new clipboard version may start a new attempt. The host does not advance
the observation baseline for a failed import. If the epoch has no baseline yet,
the host may establish an empty one for that version. The image is still
neither saved nor sent.

If no encoded representation exists, a host may expose an explicitly labeled
bitmap-derived PNG path. It must have its own size and pixel bounds. A
previously selected representation's failure never triggers that path. Native
format declarations must not count a derived path as byte-preserving capture.

`HostCapabilities.ReadFormats` lists only formats the current native path can
read as encoded representations. `WriteFormats` lists only formats the current
native path can apply and read back with byte equality. Engine content
admission, history, and export do not depend on those host declarations.
Capabilities are scoped to the actual foreground, background, overlay,
Shizuku, X11, Wayland, or extension route. A missing route or permission is
reported without overstating native support.

## 4. Platform and entry-point matrix

`All` below means any of the seven formats in §2 only when the source offers
encoded bytes and the host can read them within its declared limit. `Native`
means only the per-format write-back set established by native read-back.
This table is the approved target, not a claim of implementation. The current
host paths remain governed by their implemented format declarations.

| Platform and entry point | Chosen MIME | Kind / policy | Wire MIME | Write-back MIME | Limit or unsupported result |
| --- | --- | --- | --- | --- | --- |
| macOS automatic clipboard | One of All | Representation / Images | Chosen MIME | — | Typed failure for selected invalid or oversized bytes |
| Windows automatic clipboard | One of All if encoded bytes are offered; bitmap input is derived | Representation / Images | Chosen MIME or labeled derived PNG | — | `FmtImage` needs byte-identity proof |
| Linux X11/Wayland automatic clipboard | One of All if a target supplies encoded bytes | Representation / Images | Chosen MIME | — | Missing target or over-limit is explicit |
| Android foreground, overlay, Shizuku capture | One of All from an encoded item or single image URI; use Provider MIME when no image MIME is advertised for that URI | Representation / Images | Chosen MIME | — | Bound unknown length while streaming; no file/PNG fallback after image selection |
| iOS foreground and extension capture | One of All when offered; pixel-only input is derived | Representation / Images | Chosen MIME or labeled derived PNG | — | No PNG conversion of offered bytes |
| Any platform, explicit clipboard upload | Same encoded selection as automatic capture | Representation / Images | Chosen MIME | — | Typed limit, invalid, or unsupported result |
| iOS Shortcuts image input | One of All when encoded bytes and MIME are supplied | Representation / Images | Chosen MIME | — | Oversized input fails; resize/quality changes need a separate derived action |
| Android/iOS system share of a supported encoded image | Offered image MIME | Representation / Images | Original image MIME | PNG | With host storage and persistence, also save the original in the receive directory |
| Android/iOS photo, document, or camera file | Verified file MIME or octet-stream | File / Files | File MIME | — | Configured file/protocol limits; no implicit image conversion |
| Desktop copied image file | Verified file MIME or octet-stream | File / Files | File MIME | — | Configured file/protocol limits; preserve known MIME |
| Built-in peer send/receive | Committed representation or file MIME | Unchanged kind / policy | Original representation MIME or file MIME | — | Unsupported peer capability fails that target |
| Desktop received apply or history restore | Committed image MIME | Representation / Images | Already received MIME | Native first, then ticket-authorized PNG | Preserve original history and export |
| Android or iOS app received apply or history restore | Committed image MIME | Representation / Images | Already received MIME | Native PNG or ticket-authorized PNG | Requires an available write route. Existing foreground, overlay, focus and permission checks still apply. |
| External channel disabled or absent | Original MIME | Original kind / policy | None | — | No projection work or plugin I/O |
| External channel enabled without opt-in | Existing plugin-supported MIME set | Original kind / policy | Existing RPC MIME set | — | Filter unsupported original-image representations |
| External channel with `image_files_as_images` | Eligible PNG/JPEG/still WebP file | File / Files locally; projected PNG / Images for this channel | `image/png` to plugin | — | 16 MiB input/output and 16 MP; source file intact |

## 5. Peer and external-channel boundary

The built-in peer uses the existing `original_images` capability for JPEG
and TIFF. A peer advertising `original_images_v2` also advertises
`original_images` and accepts JPEG/TIFF. WebP, GIF, HEIC, and HEIF require
`original_images_v2`. Older peers must never receive an unknown image part.
The new parts use `kind="image"`, canonical MIME as `name`, exact original
byte count as `size`, and the existing image hash over original bytes. Only
TIFF may use the existing lossless Zstandard frame. Offline Relay capability
checks follow the same rule. A missing capability reports `unsupported` for
that target; it cannot trigger file or PNG conversion.

LAN Direct uses the [same capabilities on the individual clipboard stream](sync-backend-contract.md#lan-original-image-negotiation).
The receiver admits original parts only from an authorized LAN stream after
negotiation. It validates the original representation and retains its MIME,
size and digest. Image policy, byte limits and lossless TIFF packing apply
unchanged. A local clipboard conversion cannot replace the retained original.

The plugin RPC contract does not gain original-image support implicitly.
An external Go channel must declare each original MIME and direction in its
[capabilities](plugin-contract.md). The host filters undeclared outbound
representations and declines undeclared inbound originals. The six original
formats above retain their encoded bytes and dimensions. PNG keeps its
existing path. Neither thumbnails nor converted previews satisfy an original
request. The
optional `image_files_as_images` path remains an explicitly enabled PNG
projection of one eligible PNG/JPEG/still WebP file. It retains the current
16 MiB input/output and 16 MP limits. It does no work when disabled or absent.
The original local file stays a file with Files policy. A projected plugin
view is a derived image with Images policy for that channel only.

## 6. Verification before capability claims

Native end-to-end fixtures cover each format and entry point, animation,
multiple offered representations, wrong MIME/extension, unknown length, and
the 8/16/32/64/128 MiB boundaries plus configured file limits. For every
promised original-byte route, compare source, committed history part, received
part, export, and supported native clipboard read-back SHA-256 values. Check
MIME, kind, Images/Files policy, limit result, and actual host capability at
each boundary. Test enabled, disabled, and missing external plugins. The
reproducible receipt records source/artifact hashes, commands, first failure,
and platform-specific PASS/FAIL/NOT RUN. A Go or bundle check alone does not
establish native support.
