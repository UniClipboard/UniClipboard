# Directory content contract

Status: Accepted specification for implementation under 0024. Implementation is present; acceptance is recorded separately in the [execution plan](../exec/0024-directory-copy-and-send.md).

## Selection and preparation

A directory copy imports a deferred source reference as a file part with MIME `application/vnd.unic.directory-reference`. Its declared size is zero and its host-owned source validates the selected directory identity without enumerating it. A mixed selection retains all top-level references. References remain private database metadata and are never transferred. Their history kind is `directory_reference`; they are not immutable byte snapshots.

For ordinary peer transport, explicit submission prepares a new immutable content object before processing and commit. Automatic submission does so only when global sync, file permission, automatic sync and `sync.directories.automatic` permit it. Otherwise it commits the reference locally with no dispatch. Preparation checks the combined file bytes against the cross-network limit before it copies file contents. An oversized automatic submission keeps the reference in local history and records `large_file_auto_sync_blocked`. Preparation never runs in the clipboard polling thread. All targets of one operation share the resulting snapshot. Retrying the same admitted request returns its original result, without another scan.

A `DirectorySource` is a host adapter whose `ReadDirectory` returns bounded entries and an operation-local validation callback. Concurrent sends never share mutable scan state. Engine streams each member into owned storage and calculates SHA-256. A changed source returns `source_changed`; unsupported entries reject the entire selection. This detects observed changes but does not guarantee a filesystem-atomic view during concurrent writes.

## Manifest and payloads

A completed directory content has regular-file parts and one representation with MIME `application/vnd.unic.directory+json`. This representation is structured content metadata, not a text alternative or an archive. The JSON manifest has ordered roots `{name,directory}` and entries `{root,path,directory,file,size,sha256}`. `root` is a zero-based root index; `file` is a zero-based file-payload index. Directory entries have no payload. A directory root has an explicit empty-path directory entry. A regular-file root has one empty-path file entry. All file payloads occur exactly once in the manifest. SHA-256 is lowercase hexadecimal over the exact file bytes.

The limits are 128 roots, 4096 entries, 2048 file payloads, 64 path components, 4096 UTF-8 bytes per relative path, 255 UTF-8 bytes per component, and a 512 KiB encoded manifest. The shared cross-network limit counts the whole selection for both automatic and explicit preparation. A zero file limit disables empty trees as well. Existing per-file limits and the 4 GiB total protocol cap still apply. Manifest bytes count toward total and storage budgets.

Paths use `/`. Reject absolute paths, drive names, backslashes, empty interior components, `.` and `..`, control characters, invalid UTF-8, Windows-reserved punctuation/names, trailing spaces/dots, duplicate normalized paths, and file/directory conflicts. Compare names using Unicode NFC and case folding for portable collisions. Reject overlapping selected roots and duplicate roots. Equal top-level names use distinct internal root containers and remain separate clipboard items. Do not silently rename descendants.

Include hidden files and empty directories. Ignore no entries implicitly. Reject symlinks, junctions, and special files rather than following or omitting them. Copy hard links as independent regular files. Preserve file bytes and tree shape; do not promise ownership, ACL, executable mode, timestamps, extended attributes, or resource forks.

## Policy and receive

The ordinary clipboard manifest and its file payloads form one atomic content batch under file policy, including trees with no files. Text policy cannot strip the manifest. A deferred reference remains local. Wire and plugin RPC versions remain 1. The manifest travels as an existing representation and files as existing file streams.

Validate the bounded manifest, payload bijection, lengths, hashes and paths before publication. Reject the entire batch on any failure. Receive staging and managed materialization stay under an opened owned root. No partial history or Received item becomes available. Never merge a tree into an existing destination.

The private cache retains payloads in its ledger. Materialized trees are lease-owned views, rebuilt from retained payloads as required. They must not create uncharged byte copies. Hosts can save received trees in user-managed directories. Cleanup must never follow links, delete source or user-managed trees, or remove content while a clipboard or send holder needs it.

## LAN Direct preparation and receive

An independently authorized peer permits directory preparation without an installed peer plugin. An explicit backend selection restricts preparation and delivery to the requested backend paths. Global sync, file access, ordinary preparation limits and the automatic directory preference still apply. On independent LAN receive, the configured cross-network limit does not block a snapshot or an empty tree. The ordinary batch ceiling and manifest checks still apply. A directory reference alone cannot authorize a transfer.


An explicit send to named peers with independent LAN grants can use LAN Direct when the selected files or directory exceed the limits of ordinary preparation. A host can implement `LANDirectorySource.ReadLANDirectory` to enumerate the tree without the ordinary clipboard manifest entry limit. The Engine keeps the top-level references, validates a separate LAN listing, and opens each regular file through a random-access source. Directory entries use the portable path and type rules above. Parallel file reads check the source version. Directory traversal remains separate from clipboard polling.

The [LAN Direct offer](sync-backend-contract.md#lan-direct-control-and-data) declares the file count, total entry count and file bytes. The receiver checks the manifest against those values before downloading file bodies. It keeps the listing and its path/ID index in memory. The offer bounds the manifest by its entry count, which fits `uint32`. Top-level selections still use the Engine's content and history reference APIs.

The receiver writes under a dedicated `.unic-lan-<stage-id>.unicpart` staging directory inside the host-managed inbox. The receiver checks the amount still needed against free disk space while keeping a 1 GiB reserve. Transfer state is an application-private journal at `<DataDir>/lan-resume/<transfer_id>.json`. During a data reconnect on the same control stream, the receiver validates local checkpoint hashes before skipping verified chunks. Independent checkpoints belong to the authenticated peer and binding revision. A new control grant requires fresh sender digests even when the transfer ID stays the same. A later explicit transfer can reuse checkpoints only when the authenticated peer, binding ID, authorization revision, relative path, size and modification time still match. Before reusing an old chunk, the receiver compares its local BLAKE3 digest with a fresh `HEAD` digest from the current sender. A mismatch triggers a fresh download for that chunk. Engine startup and periodic maintenance sweep stale journal-owned staging after seven days from the last checkpoint.

The receiver publishes verified roots with exclusive renames inside the inbox. Collisions receive new top-level names. Directory contents are never merged into an existing user directory. The receiver checks receive authorization and any host-provided destination identity before each publication. The host adopts the completed roots into history by reference. History expiration and application storage cleanup preserve completed user-owned files. Android and iOS reclaim their app-private roots under the [mobile private inbox policy](history-contract.md#mobile-private-inbox).

## Copy actions and application

Use a local clipboard change marker independently of canonical network content identity. Directory polling never walks descendants. A platform that lacks a reliable marker must report its repeated-copy limitation; unchanged name/size hashes do not prove another copy action. Test clipboards provide an explicit deterministic copy marker.

Apply top-level local tree paths through the existing ticket, lease, stale-observation and echo protocol. A late receive cannot replace a newer local copy. Source-reference restore does not trigger implicit directory preparation or transfer. Explicit history send prepares source references anew and resends immutable snapshots without reading the original source. When a history send specifies devices, the prepared snapshot is temporary and the original history item keeps its source reference.

## Acceptance

Use real paired service processes and deterministic fixture trees. Record no-work evidence separately from absence of sends. Retain inventories, empty directories, per-file SHA-256, source/binary identities, case results, replay instructions and cleanup outcomes. Native clipboard and cross-application paste remain separate platform acceptance.

## Platform limits

macOS uses the pasteboard change count and Windows uses the clipboard sequence number. These paths are compile-checked separately from native acceptance. The current Linux mygo adapter has no reliable generation marker: it supports explicit send and changed selections, but cannot detect another copy of an identical selection. Desktop settings disclose this limit. Native clipboard and cross-application paste remain NOT_RUN until separate authorized acceptance.

Directory arguments require paired-device `--to` sending. Temporary transfer codes and links do not claim directory support. Ownership, ACLs, timestamps, extended attributes, and resource forks are not transferred.

A newer local copy supersedes unfinished automatic directory preparation. Explicit sends have independent lifetimes. Submission cancellation applies only to the Engine-owned submission context; short-lived adapter RPC contexts must never cancel queued history-restore sends.

Desktop history sends await asynchronous admission acknowledgement with the desktop lifetime context, independently of user cancellation. After acknowledgement, a cancelled user context triggers cancellation of the admitted request. Cancellation does not guarantee that an underlying blocking operation has stopped.

## CLI snapshot export

`unic history export ID --output DIR` reconstructs a directory snapshot as independent user-owned copies. Root index N maps to `rN/<original-root-name>` under DIR. This stable mapping preserves equal root names and mixed file/directory selections. The result lists those relative paths. Empty directories and zero-byte files remain present. The CLI validates the bounded manifest and verifies each exported file size and SHA-256. It does not expose the manifest as a user file or flatten descendants.

Each `rN` container uses exclusive creation. Existing containers cause failure, including empty containers or symlinks. The CLI never merges or overwrites them. On a reported error or context cancellation it removes only containers created by that invocation. Failure to remove an incomplete container is reported. During execution these containers are provisional; abrupt CLI process death may leave them for user inspection. Exported copies survive history deletion and service restart. Export requires a stored directory snapshot. An explicit submission through the ordinary clipboard path creates a stored snapshot. Native clipboard application remains a separate acceptance layer.

The ordinary peer-session path applies the [body-lifetime bound](sync-backend-contract.md#built-in-peer-session-body-lifetime). Continuous directory transfers may exceed 30 seconds. A stalled body I/O call or aborted receive fails the ordinary batch and releases unpublished files.
