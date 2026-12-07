# 0053 step 3: original image admission and peer transfer

- Source baseline: `75fc4f0559fad4aacc8bb1bf176651f81ed68db9` on `inspect-issue-2738`, with uncommitted step 1 and step 2 work preserved.
- Approved contract: [original clipboard images](../../../contracts/original-image-contract.md).
- Status: Engine admission, history/export, direct peer transfer, and offline Relay transfer implemented and locally verified. Native clipboard acceptance is pending.

## Failure inventory recorded before implementation

1. A new image MIME is accepted in memory and exceeds the 64 MiB representation cap.
2. The declared MIME differs from the encoded container, including HEIC versus HEIF brands.
3. A short, long, or changing source stream leaves a partial private blob or publishes history.
4. GIF animation, multi-frame TIFF, WebP chunks, or metadata changes during validation or export.
5. A new image becomes a file part, follows Files policy, or reaches an external plugin RPC without opt-in.
6. A send to an old peer falls back to PNG, file, another MIME, or an unrecognized wire part.
7. A peer advertises `original_images_v2` without `original_images`, or a sender treats only the legacy capability as sufficient.
8. An offline Relay route persists only the legacy capability and incorrectly admits a v2 image.
9. A receiver accepts a new image without v2 negotiation, accepts a packed non-TIFF body, or admits an over-limit body before reading it.
10. A received image has a short/extra body, wrong hash, invalid container, or stale staged file but still commits history.
11. Cancellation or failed admission leaves a staged blob, receive reservation, content lease, or Relay ciphertext.
12. Host read/write capability declarations overstate a native route merely because Engine accepts the MIME.

## Acceptance layers

| Layer | Required evidence |
| --- | --- |
| Engine import, history, export | A repeatable Engine E2E fixture records each format's source, stored part, and export SHA-256, MIME, kind, policy, and the 64/128 MiB boundary. |
| Direct peer and Relay | A repeatable two-Engine E2E fixture records v2 negotiation, received byte hashes, old-peer `unsupported`, and offline route capability rejection. |
| Static gates | Go race checks, Windows/Linux cross builds, strict changed-code lint, and `go run ./tools/docscheck`. |
| Native clipboard write-back | NOT RUN in this step. The host declarations remain conservative until native byte-equality evidence exists. |

## Implementation and repeatable receipt

The Engine admits PNG (64 MiB) and JPEG, TIFF, WebP, GIF, HEIC, and HEIF
(128 MiB each) under Images policy. It stages the six non-PNG formats in
private files. The new four formats pass a bounded streaming container-structure
check before history publication. The check verifies declared MIME, exact
container length, and GIF/WebP/BMFF boundaries; it does not decode compressed
pixel payloads or HEIF item references. JPEG and TIFF retain their existing
header-level validation.

Built-in peers advertise `original_images_v2` with `original_images`. A direct
or saved offline Relay target without v2 rejects WebP, GIF, HEIC, and HEIF
with `unsupported`; the receiver also rejects an unnegotiated image part.
JPEG and TIFF retain the legacy capability and TIFF-only lossless packing.
External plugin RPC and native write-back declarations remain unchanged.

Run from the repository root:

```sh
UNIC_ORIGINAL_IMAGE_V2_E2E_RECEIPT="$PWD/docs/exec/archive/issue-2738/0053-step3-engine-peer.json" \
  TMPDIR=/private/tmp go test -race -count=1 \
  -run 'TestOriginalImageV2DirectAndRelayE2E|TestOriginalImageV2LegacyPeerE2E' ./engine -v
cd bindings && GOWORK=off TMPDIR=/private/tmp go run ./e2e/image-capture
cd .. && UNIC_ORIGINAL_IMAGE_V2_DB_RECEIPT="$PWD/docs/exec/archive/issue-2738/0053-step3-db-upgrade.json" \
  TMPDIR=/private/tmp go run ./e2e/original-image-v2-db
```

The [JSON receipt](0053-step3-engine-peer.json) records each fixture's MIME,
source byte count, SHA-256, image kind, direct remote receipt, and Relay stored
receipt. The E2E compares the source SHA-256 with both devices' exported
history content after direct and offline Relay delivery. GIF and WebP fixtures
have two frames; the HEIC and HEIF fixtures were decoded by `heif-dec` during
fixture preparation. The mobile binding E2E imports all seven MIME values and
compares exported SHA-256 values. It rejects a fake HEIC container.

The [legacy-peer receipt](0053-step3-legacy-peer.json) records an offline
Relay rejection for GIF after v2 was removed from the peer handshake. The same
saved route still sends JPEG. The [database upgrade receipt](0053-step3-db-upgrade.json)
starts from the released schema version 9 without the v2 table, opens it with
the current Store, and records version 10 plus a working Relay route query.

Before implementation, the GIF Engine E2E failed at import with
`unsupported: unsupported format`. After Engine expansion, the old mobile E2E
failed because it still expected HEIC to be unsupported; the fixture now
asserts the approved behavior. Both first failures were reproduced before
their respective implementation or fixture update.

## Verification limits

- PASS: four-format direct and offline Relay Engine E2E with race detection;
  old-peer direct and offline Relay v2 rejection with JPEG legacy delivery;
  seven-format mobile binding E2E; released-schema upgrade fixture; 402 race
  checks across eight related Go packages; Engine and binding builds; Windows
  and Linux cross builds; `go run ./tools/docscheck` (nine existing stale-page
  warnings); `git diff --check`.
- NOT RUN: native Windows/Linux/Android/iOS clipboard E2E, native byte-equality
  write-back, and real multi-application clipboard copy/paste. Host format
  declarations do not claim the new formats until their native paths pass.
- NOT ESTABLISHED: full pixel decode integrity, HEIF item graph integrity,
  real 128 MiB transfers, all limit and cancellation failure paths, or native
  runtime memory bounds. Container validation establishes only structure.
