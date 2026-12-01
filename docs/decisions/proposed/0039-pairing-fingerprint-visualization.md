# 0039 · Pairing Fingerprint Visualization

- Status: Draft
- Date: 2026-11-29
- Target living docs: [Device identity and trust](../../architecture/identity-and-trust.md), [Identity protocol](../../contracts/identity-protocol.md)

## Context

Both devices independently compute the same 128-bit fingerprint from the two device public keys. The [identity protocol](../../contracts/identity-protocol.md) displays it as 32 hexadecimal characters. Comparing each character takes time. An earlier visual draft encoded the complete fingerprint as markings on a pixel cat. The markings preserved every bit, but users still had to compare individual cells.

## Decision

Show a pixel cat with six independent features in the Desktop and mobile pairing approval views. Keep the body pose fixed. Use broad stripes and patches to make the coat patterns distinguishable at small sizes. Users can compare large shapes and read the coat name next to the image.

| Feature | Value 0 | Value 1 | Value 2 | Value 3 |
|---|---|---|---|---|
| Ears | Pointed | Round | Folded | Notched |
| Eyes | Open | Narrowed | Closed | Wink |
| Mouth | Smile | Open mouth | Tongue out | Straight mouth |
| Tail | Raised | Straight | Curled | Short |
| Accessory | None | Bell | Scarf | Bow tie |

The coat has eight values in order: solid black, orange tabby, black and white, calico, silver tabby, cream, tortoiseshell, and colorpoint.

Use the same feature order on every platform. Distinguish variants by shape and provide localized text for each selected variant, including through screen readers. Keep the shape and feature values consistent across display scales, themes, and languages.

The mapping uses all 16 fingerprint bytes as input to SHA-256, prefixed with `unic/fingerprint-cat/v1` and one zero byte. Read the first ten digest bits, most significant bit first, in five two-bit groups. Use each group as a value in the table. Bits 11 and 12 select the original four coats. Bit 13 adds four to the coat index when set. This transformation is local to presentation.

### Compare and verify

1. Compare the six features with the other device. Any visible difference indicates a fingerprint mismatch when both clients use the same visual scheme. Reject the request if the mismatch is confirmed. For clients without the same visual scheme, compare the complete fingerprint.
2. If the features match, scan a verification QR code displayed by the other device in person or received through an independently trusted channel. The app compares all 128 bits with the locally computed fingerprint of the selected request. Keep the complete, copyable text fingerprint for manual comparison when a scanner or a compatible QR code is unavailable.
3. After a full match, the user explicitly approves through the existing approval flow. The scan checks only the local request. Each side still follows its own approval flow. Engine checks the full fingerprint, device revision, and complete pending binding revision set against the submitted snapshot.

Use a dedicated, versioned verification QR payload carrying the complete fingerprint. Generate and compare it locally. Keep device addresses, ticket secrets, and device metadata out of the payload. Keep the fingerprint and scanned content out of logs and telemetry.

The existing pairing ticket QR code starts pairing. The verification QR code compares an already pending request. Keep the two entry points distinct and reject ticket codes in the verification scanner. A malformed payload, an unsupported version, or a fingerprint mismatch cannot produce a successful comparison. Clear the local comparison when the user switches requests or the pending snapshot changes. The user approves separately after verification.

### Collision boundary

Five features with four values each and eight coats yield 8,192 cats. Under a uniform mapping, two independently sampled fingerprints produce the same cat with probability about 1 in 8,192. Users can also overlook differences between distinct cats. A matching cat is a prompt to continue to full verification. Show successful verification only after comparing the complete fingerprint.

## Alternatives

| Option | Reason |
|---|---|
| Text only | Preserves the existing full comparison and works without a camera. It requires the user to read or copy the full fingerprint. Keep it as the fallback. |
| Encode every bit as fur markings | Preserves every fingerprint bit in the image. Small differences require cell-by-cell comparison. |
| Use the six features as the approval check | Reduces the comparison to a few recognizable shapes. Its 8,192 combinations cannot support a trust decision. |
| Use the six features with full QR comparison | Gives users a quick way to spot mismatches. A successful scan checks the complete fingerprint without manual transcription. |

## Acceptance criteria

- A cross-platform fixture produces the same six feature values from the same fingerprint on Desktop and mobile.
- A side-by-side review at supported panel sizes includes a pair of cats that differ in only one feature. The shape and its text label both identify the difference.
- A pair of distinct fingerprints with the same cat fails full QR verification. A full match permits explicit approval for the current request.
- A pairing ticket presented to the verification scanner and a pending revision changed after a successful scan both fail to authorize the request.
- The complete text fingerprint remains available across mixed client versions and on devices without a camera or with camera permission denied.
