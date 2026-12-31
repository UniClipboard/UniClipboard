# 0083 Image and image file groups in history

- Archived on 2026-12-31
- Implemented in the [clipboard pipeline](../../architecture/pipeline.md) and [history contract](../../contracts/history-contract.md#image-groups-in-history-views)

## Decision

Group images from different sources when the available width, height and encoded byte count match within three seconds of the first arrival. Skip grouping when dimensions are missing. Different images can have the same measurements, so group only the results of a query. Keep each distinct original and its history ID. A source, type or filename filter can reveal other matching members.

## Problem

One picture can reach a device as a named JPEG, an exported PNG and a recompressed PNG through a peer, an external channel and the system clipboard. Keeping only the last copy can lose filenames, encodings, metadata and available actions. Similar screenshots, edits and multiframe images can also share a thumbnail or a perceptual hash.

## Earlier proposal

The proposal considered expandable groups with individual copy and export actions, separate confirmation for group deletion, and a way to split a group manually. Each member would retain its original bytes, origin, tags, favorite status, expiry, permissions and receipt. The default action would target the most recent member matching the filters. Membership would expire with the last remaining member. Grouping would have no effect on delivery, automatic application or plugin policy.

The initial design considered comparing existing digests across single static images and verified image files, then using known local conversion records. Without such records, a background worker could compare full-resolution pixels and alpha for compatible still images. Uncertain orientation, color space, animation, multiple pages, HDR or a decode failure would prevent grouping. The proposed worker would consider at most eight candidates over 30 seconds, check memory before decoding and revalidate membership before publishing results.

## Cost and verification

The adopted design avoids background decoding, extra file reads and a scan of old payloads. Search filters members before ranking them. Counts and pagination use the same grouping rules. The earlier proposal for expansion, manual splitting and group operations remains outside this change.

Verification covers distinct originals with matching metadata, image and file representations, source changes, filtering, pagination and deletion. Physical Handoff timing needs separate validation with Apple devices.
