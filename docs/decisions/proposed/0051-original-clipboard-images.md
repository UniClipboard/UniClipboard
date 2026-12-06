# 0051 · Original clipboard images

- Status: Accepted.
- Scope: macOS clipboard capture, built-in peer sync, history, and receiving previews.

## Context

The macOS clipboard can provide TIFF alone. Converting it to PNG during
capture decodes the full image in the resident service, changes the bytes,
and delays sync. A tested 4096 by 4514 uncompressed TIFF also exceeds the old
64 MiB representation limit. Android's platform image decoder does not
guarantee TIFF support.

## Decision

Read one explicitly offered image representation and keep its format and
bytes. Keep JPEG and TIFF in image history on both sides. Give these
representations a bounded disk-backed path and negotiate the new parts
before sending them to a peer. Compress TIFF with a lossless Zstandard frame
outside its image format. Bound the wire body and the restored body
independently and verify the original bytes before commit.

Treat previews as local derivatives. The receiver can generate a smaller
bitmap or PNG when its history interface asks for it. A preview failure
leaves the item available as an image and preserves original export.

## Alternatives

Sending PNG on every device would retain universal decoding and can save
bandwidth. It would also repeat the expensive sender conversion and discard
the original encoding. Sending TIFF as an ordinary file would reuse an
existing byte stream but would apply the file sync switch and file history
semantics. The negotiated image part preserves image policy and uses bounded
file storage for the bytes.
