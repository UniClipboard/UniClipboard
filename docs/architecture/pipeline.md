---
paths:
  - engine/api/clipboard.go
  - engine/api/runtime.go
  - internal/imagecodec/
  - internal/imagepreview/
  - engine/api/content.go
  - engine/api/history.go
  - engine/api/operations.go
  - engine/api/settings.go
  - engine/api/actions.go
  - engine/api/plugins.go
  - internal/v1migration/
  - internal/mobilemigration/
  - bindings/mobile/migration.go
  - engine/api/transfers.go
  - engine/internal/content/
  - engine/internal/transport/links.go
  - engine/internal/transport/lan/
  - engine/internal/transport/relay/
  - engine/api/directory
  - internal/landirect
  - internal/clipstream/
  - internal/localcontent/directory.go
  - sourceapp/
  - app/desktop/internal/board/
  - internal/clip/clip.go
  - internal/imagecapture/
  - internal/nativeboard/
  - app/service/cmd/unicd/clipboard_reader.go
  - app/service/cmd/unicd/file_copy_windows_test.go
  - internal/waylandwire/selection.go
  - internal/clipboardintegration/
  - internal/localcontent/
  - internal/localapi/api.go
  - internal/session/
  - internal/tcnet/
  - internal/wire/wire.go
  - internal/wire/catchup.go
  - internal/wire/landirect.go
  - internal/wire/original_image.go
  - plugin/rpc/
  - plugin/serve.go
  - plugin/serve_action_content.go
  - plugin/serve_backend.go
  - internal/pluginproc/
  - app/service/internal/host/history.go
  - app/service/internal/host/received_files.go
  - engine/types.go
  - engine/transfers.go
  - engine/clipboard.go
  - engine/content.go
  - engine/history.go
  - engine/management.go
  - engine/management_receipts.go
  - engine/api/management.go
  - engine/plugins.go
  - engine/observability.go
  - engine/internal/runtime/
  - engine/internal/events/
  - engine/nearby.go
  - engine/internal/policy/
  - engine/internal/operations/
  - engine/internal/observability/
  - engine/internal/plugins/
  - engine/internal/history/
  - engine/internal/devices/
  - engine/internal/delivery/
  - engine/internal/submission/
  - engine/internal/clipboard/
  - engine/internal/receive/
  - internal/peerbackend/
  - internal/wire/hedge.go
  - internal/relayclient/client.go
  - internal/relayclient/shared.go
  - internal/relaycrypto/crypto.go
  - internal/cloudauth/relay_fleet.go
  - internal/store/reconnect_catchup.go
  - bindings/mobile/capture.go
  - bindings/mobile/engine.go
  - app/android/host/src/main/java/app/uniclipboard/engine/
  - app/ios/Host/
  - app/ios/Extensions/keyboard/
  - app/ios/Extensions/share/
  - app/ios/Intents/
  - internal/audit/
  - internal/procmetrics/
  - plugin/plugin.go
  - internal/store/history.go
  - internal/store/history_repeat.go
  - internal/store/relay.go
  - internal/store/annotations.go
  - internal/store/search.go
  - internal/store/store.go
  - internal/store/lan_files.go
  - internal/sqldb
  - plugins/examples/texttools
  - internal/plugins/builtinclassify
  - internal/emailaddr/
  - internal/plugins/builtinpreview
  - internal/plugins/builtinsecurity
  - plugin/tags.go
---
# Clipboard pipeline and local history

Engine owns processing, commit, synchronization, local history and user-triggered Actions.

## Current behavior

On macOS, [native capture](../../internal/nativeboard/board_darwin.go) checks
for the advertised `com.apple.is-remote-clipboard` type without reading its
value. This undocumented hint may be absent. Marked captures skip local
source application attribution. A marked change carries
`AppleHandoff` through observation. It keeps the local clipboard processing
policy and uses `apple_handoff` as its history source. The Mac can forward
the copy automatically. Text uses the normal peer receipt check. For marked
images and files, the [binary check](../../engine/internal/clipboard/echo_service.go)
compares verified history keys against paired receipts from the preceding
three seconds. The same trusted binding revision must still allow sync. A size and
dimensions match only affects grouping. See the [observation rules](../contracts/engine-contract.md).

An automatic plain-text observation matching an earlier receipt can reuse the live history ID of its paired
rich-text receipt. The processed plain bytes must match. The row retains
its formats and current source. Exact file reuse still verifies disk payloads.

A single image or image file can also appear once across several sources.
History records dimensions from import validation or the first 4 KiB of
bytes already passing through storage. It skips missing dimensions.
The history transaction groups originals by pixel width, pixel height and
byte length within three seconds of the first arrival. The window never
slides. List, search and counts filter before grouping. Each distinct
original remains addressable by ID. Grouping has no effect on delivery,
receipt or automatic application. See [history groups](../contracts/history-contract.md#image-groups-in-history-views).

Management runs use a separate optional plugin RPC. Engine binds each run to an active plugin generation and caller. Only a one-use reveal releases transient display data. A bounded journal stores safe interruption and terminal receipts.

Clipboard, submission and history services consume shared [public data contracts](../contracts/engine-contract.md#public-data-contracts).
The SDK snapshots the file list in `api.ContentInput` before invoking host readers.
It wraps file and directory sources to translate errors and preserve optional
capabilities. LAN Direct uses the same `api.LANDirectDestination` from host
selection through receipt. The SDK wraps only its adoption callback.
Offline imports use `api.HistoryImportRequest` directly and reject
host sources. The content store owns size validation and reservation.
Submission retains its own routing and history context. It copies selected
targets before asynchronous work. History normalizes a private query before
sorting filters. Receive copies the source application and part descriptors
when building a snapshot. Subscription snapshots copy them again on each read
because the subscription retains its initial state.

The stage chain is Capture/Receive → Processing → Commit → Sync → Use → End.

- **Entry points**: `ObserveClipboard` uses origin `local_system` and a reserved observation request key. Baseline, echo, unchanged and empty observations do not enter processing. `CommitAutomaticText` uses the same pipeline origin for opt-in host text capture outside the clipboard. It applies automatic sync policy and leaves clipboard observation state independent. After replay lookup, a new automatic capture requires an active run before import can reclaim history. Direct imports remain available before startup and while suspended. Stopping and stopped instances reject new imports. `CommitContent` is the only SDK entry for explicit leased content. It sets origin `explicit`. `RunAction` sets origin `action`. Clipboard observation has separate admission rules. Accepted submissions share `runSubmission`. Remote receipt uses `delivered` without a submission record.
- **Android manual text**. The [Android transfer adapter](../../app/android/src/main/java/Transfers.kt) rejects blank drafts. For both local saves and targeted sends, the host imports the entire draft, including indentation, trailing spaces and line breaks.
- **Clipboard observation**. An adapter can link the read-back baseline to a native copy ID. A distinct native copy ID allows a new observation even if the content matches. A readable snapshot whose origin is uncertain after an application attempt can enter local history without dispatch. A new observation epoch establishes a baseline before it admits changes.
- **Windows file observation**. Windows can change its clipboard sequence when OLE flushes an existing Shell file object or its owner exits. The [native reader](../../internal/nativeboard/files_windows.go) checks the OLE formats and reads at most eight bytes from the DataObject format inside a stable snapshot. Only the [private reader pipe](../../app/service/cmd/unicd/clipboard_reader.go) carries the local owner and object evidence. The [adapter](../../internal/clipboardintegration/clipboard.go) compares it with the last accepted snapshot and the exact ordered file paths, names, sizes and directory flags. It advances the native generation without submitting a copy only for [recognized maintenance transitions](../../internal/clip/clip.go). A new live object remains eligible even for the same files. Unrecognized layouts and transitions take the normal path. No time window or file reads are used for this comparison. Conditional writes still check the actual native sequence.
- **Android foreground observation**. After a process restart the host compares the live timestamped clipboard version with its last observed generation digest. A match seeds the new observation epoch without dispatch. The [mobile host](overview.md#mobile-clients-and-in-process-engine) keeps this checkpoint separate from write authorization.
- **Android suspension**. The host and Engine retire their observation positions together. Only suspension of configured background sending sets a time cutoff for copies on resume. Foreground-only capture still observes new copies on return. Background reads carry the monitor generation from before the OS read. Only current callbacks may establish a baseline or report a change. After an ambiguous submission, a new baseline reconciles the position without sending the same snapshot again. A rejected write ticket alone does not trigger a retry.
- **Wayland clipboard observation**. The daemon adapter uses the generation from its Wayland selection tracker as the copy ID. It skips reading an unchanged selection and discards a snapshot if the selection changes during the read. See the [headless adapter invariants](headless.md#invariants).
- **Clipboard echo comparison**. The host supplies a native copy generation and a local image write marker. File observations use names and sizes. Image observations use format and size. A verified image write binds a marker to local metadata. PNG import retains dimensions and existing image chunk CRCs. For mobile image-file copy, the Engine takes a private hard link to the completed immutable PNG before publication. If linking is unavailable, it streams the file into private storage. It reads the dimensions and chunk checksums at import, without loading the full PNG into the Go heap. Ordinary PNG imports retain their in-memory representation. The comparison skips image bodies and never opens a file. Conflicting metadata or an independent generation without the current marker clears this native write check. A marked Handoff capture still passes through the paired receipt check. Clipboard verifies writes and transport integrity independently. For text, Clipboard compares new observations against trusted paired receipts from the last three seconds. A receipt-first match keeps local history policy and skips dispatch. This also covers deferred writes. Clipboard reserves the local text fingerprint before submission. An exact return preserves the receipt for manual application and prevents another automatic write. No timer delays dispatch. A crossed transfer can send once in each direction. A verified native write or a new capture retires earlier matches for independent generations. This includes local images and files without the Handoff marker. Their native generation suffices to retire prior receipts without reading the content. Receipts that arrive later remain eligible. Plain text can match a rich item's plain representation at capture. Two rich items require exact representations. See the [clipboard contract](../contracts/engine-clipboard-contract.md#8-剪贴板观察应用与防回环).
- **Local file references**. On Windows, reading a referenced regular file allows concurrent rename and deletion. An open reader can finish reading the file it already opened. A later read still resolves and validates the source at its recorded path.
- **Encoded image capture**. The shared `internal/imagecapture` decision selects one advertised image representation from all reported offers. macOS uses `NSPasteboardItem.types` order; hosts without verified owner order sort canonical MIME values. The Engine image set is PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF. A selected unsupported format, invalid container, or over-limit representation ends the attempt without PNG or file fallback. A bitmap-derived PNG is available only when no encoded image is advertised. Mobile hosts call the same decision through `bindings/mobile`; Android imports a bounded URI stream as an image representation. iOS preserves the selected `UIPasteboard` bytes through representation import, subject to its route-specific limit. Native acceptance is route-specific; see the [step 2 receipt](../exec/archive/issue-2738/0053-step2-capture-decision.md), [iOS native receipt](../exec/archive/issue-2738/0053-step7-ios-native.md), and [original-image contract](../contracts/original-image-contract.md).
- **Original image representations**. Engine streams JPEG, TIFF, WebP, GIF, HEIC, and HEIF into private storage and records a SHA-256 digest. The clipboard identity includes the MIME, size, and digest. History keeps the original representation in a blob that the content lease can open directly. The Images policy applies to these representations. The Engine chooses native write-back first. For a single image it can authorize a local PNG when the host declares that source format. Paired built-in transport sends JPEG/TIFF with `original_images` and the four new formats with `original_images_v2`; offline Relay routes persist the same capability boundary. Legacy plugin format and part lists omit them, and the built-in image export action can read them.
- **Clipboard image rendering**. `engine/internal/clipboard` selects the write path for receipt ordering, automatic application and history restore. `internal/clipboardintegration` stages the leased original and renders the authorized snapshot for both the adapter and Quick Panel. Mobile bindings propagate the same ticket decision and stream the local PNG to a private file before publication. Both routes use the bounded first-frame decoders in `internal/imagecodec` shared with Desktop previews. The clipboard uses full resolution. Before PNG encoding, the renderer maps JPEG EXIF and TIFF first-page orientation to display coordinates, including mirrored orientations. Invalid or conflicting orientation tags stop conversion before any clipboard write. The verified PNG becomes the local observation baseline. History, exports and restore sync keep the original. See the [image limits](../contracts/original-image-contract.md).
- **Explicit image copy from a file**. The history ticket retains a single file. For keyed managed payloads, `engine/internal/history` checks the stream against its existing snapshot identity before releasing the final bytes. The adapter stages those bytes, verifies the container and decodes within the [image bounds](../contracts/original-image-contract.md). It checks the clipboard generation again and reports the actual PNG it reads back. This path cannot grant a restore send.
- **Native v2 capture candidates**. Windows registered MIME bytes and X11 `TARGETS` can select WebP, GIF, HEIC, or HEIF. Wayland selects all seven image MIME values on one data-control connection and bounds the selected pipe before validation. Its text, file, and write routes retain the clipboard dependency. An isolated Windows VM verified registered MIME reads through the native Board and Engine. Isolated X11 and Sway Wayland services verified source, Board, history, and export hashes for all seven formats. Windows and Linux now declare these read formats; their native image write declarations remain PNG-only. Android foreground, explicit clipboard upload, Overlay, and Shizuku share one selection path. Android defers a pending foreground read until window focus returns; a null read gets one delayed retry per focus or clipboard event, while a failed selected nonempty version is not staged again until the version changes. An isolated API 36 emulator verified all seven foreground formats, a wrong-container terminal failure followed by a new-version commit, and one HEIF case in each Overlay mode. The Shizuku shell UID UserService now opens the current clipboard URI through a shell-attributed Provider Binder. An isolated API 36 emulator committed synthetic HEIF bytes from an explicit image MIME and from a URI with only `text/uri-list`. Wrong-container, denied-read, and 128 MiB plus one byte stream cases each reported one fixed failure code, left no history commit, and left no residual staged file. These checks do not establish third-party Provider or file-style URI classification. iOS foreground, explicit clipboard upload, Keyboard, and Shortcuts select from the seven image MIME values. An isolated iOS Simulator verified foreground capture of all seven formats and explicit PNG/HEIC upload with equal source and history hashes; wrong-container and over-limit offers left history unchanged. Keyboard, Shortcuts, received apply, and Engine export were not accepted in that run. Mobile host declarations remain conservative for unverified routes. iOS received or restored non-PNG images return `unsupported` instead of silently becoming PNG. These isolated checks do not establish third-party producer coverage or desktop UI paste; see [Windows](../exec/archive/issue-2738/0053-step7-windows-native.md), [Linux](../exec/archive/issue-2738/0053-step7-linux-native.md), [Android](../exec/archive/issue-2738/0053-step7-android-native.md), [Shizuku](../exec/archive/issue-2738/0053-step8-shizuku-provider.md), and [iOS](../exec/archive/issue-2738/0053-step7-ios-native.md).

Android supports API 29 and newer. The Shizuku reader opens a Provider asset with the calling package on API 29, adds the attribution tag on API 30 and passes an `AttributionSource` on API 31+. These paths share the same permission checks, size limit and failure handling.

An isolated iOS Simulator verified Keyboard GIF/WebP source-to-history byte
equality. Keyboard HEIC capture failed. Shortcuts imported a native HEIC offer
with byte equality after the active Keyboard Engine lock was released; the
first attempt returned busy while the Keyboard extension still held that lock.
Other tested Shortcuts offers did not resolve to an `IntentFile`. These results
do not establish general Keyboard or Shortcuts acceptance; see the
[extension receipt](../exec/archive/issue-2738/0053-step9-ios-extensions.md).
- **Processing**: The service passes an explicit processing order for configured IDs across built-in, Go process and Lua processors. Unlisted processors keep their assembly order. Processors may declare an optional `processor_stage` of `guard` or `annotate` (default `annotate`): Engine always runs all `guard` processors before `annotate` processors, and `plugins.order` only orders processors within the same sub-stage. Local entries emit `clipboard.captured`; receipt emits `clipboard.received`. Processors can stage tags, persistence, sync and expiry through `processingContext`. They cannot change content. Each call has a 200 ms budget including its shared per-instance serial gate. Errors, timeout, panic or an invalid mutation discard that call's changes. A failed `on_error=block_sync` processor disables sync for all later processors. Persistence and sync default to true. Exact limits are in the [plugin contract](../contracts/plugin-contract.md).
- **Delivery selection**. Delivery projects part metadata once for the input and again for each converted representation. Policy narrows the selection for each backend and binding. A device override cannot restore a removed part. The trusted built-in peer adapter permits original images subject to peer negotiation. External Go channels declare original formats separately for each direction. Delivery filters sends and checks incoming channel permissions. Receive stages admitted original bytes through the same storage checks as peer originals. File-to-image conversion needs separate host opt-in.
- **Commit**. History owns staging, retention selection, normalized tags, history event construction and post-commit enrichment and observer notification. Submission and Receive hold the publication locks and decide when to publish the related result or receipt. LAN Direct records its receive audit after eviction accounting and before enrichment. Engine prepares content and blobs before entering the commit barrier. SQLite commits the history row, any required history evictions, and the history revision in one transaction. The same transaction writes successful receive deduplication and advances the peer sequence when applicable. A temporary receipt commits deduplication and its sequence without a history row. Engine selects a free or replaceable Received slot before the transaction and publishes the replacement only after success. History queries, receipt queries, and submission events observe the committed state. [Commit barrier contract](../contracts/pipeline-contract.md#72-提交屏障与取消顺序)
- **Repeated content**. History computes the identity of the complete processed snapshot during staging. Under the writer lock it selects a matching record before planning evictions. Capture, explicit submission and receive share this lookup. A match preserves the payload, ID, creation time, tags, favorite, annotations and last use. It updates the occurrence time and moves the existing item to the top. The source changes except for a plain echo of rich text. History emits an update without rerunning automatic enrichment. Each distinct local copy can still send. Each accepted clipboard transfer retains its receipt, `received` apply kind and ordinary application policy. Standalone LAN Direct file delivery has no clipboard receipt. See the [history identity rules](../contracts/history-contract.md#1-所有权与记录单位).
- **Sync**. Engine checks global and item switches, automatic sync, backend type policy, file thresholds, and transfer limits. Explicit submissions bypass the automatic file threshold. Backends prepare in ID order and reserve targets for one shared operation. A submission publishes its final result and operation reference with the history change. Delivery tracks the latest publisher for each target and backend. If a submission fails before creating a send operation, its backend results identify the publisher until History stores or supersedes them. Registered targets start after commit, outside the publication locks. A dispatch failure after commit is recorded on the operation or in the submission's sync result. Restart marks pending history sync summaries interrupted. [Sync decision contract](../contracts/pipeline-contract.md#3-同步决策)
- **Explicit clipboard writes**. The host writes once, reads back the clipboard and rebases observation before submitting the readback lease. It either calls `CommitContent` directly or sends the [local adapter command](../contracts/local-service-contract.md#adapter-session) that invokes it. Both paths report commit and dispatch failures and emit `sent` only for queued work. A saved item never triggers an automatic retry with a fresh ID.
- **Target selection**. Submission owns and sorts each supplied backend and device list before computing [request identity](../contracts/pipeline-contract.md#4-幂等并发与保留). A retained match takes precedence over current target and lease checks. For new work, omitted lists allow all eligible targets. Device selection restricts delivery to peer-session backends. Delivery still checks route availability and authorization.

A live external backend update terminates unfinished targets owned by the old
process with a failed status. The replacement handles subsequent submissions.

An external Go backend can opt into single image file projection under the
image sync policy. External-channel backends that do not opt in filter file
submissions cleanly (`policy_filtered`) instead of sending skipped file parts
over RPC. The macOS adapter asks Engine for current demand before
reading the optional image from the same clipboard item. It transfers that
data through private clipboard import. The send view uses that PNG or
converts the file to PNG. History stores the original file selection. The
[external-channel contract](../contracts/sync-backend-contract.md#6a-外部渠道-profile0009进程外-rpc-子集已实现)
defines the size and format bounds.
- **Built-in session publication**: The session backend serializes session election, the Engine `connected` callback and local session registration with send-session lookup. A send dispatched while the callback returns waits for registration instead of failing because its newly published session is not yet in the backend map. The publication lock is released before send authorization and body I/O; the backend state mutex is never held across the authority callback. This adds no retry or replay. See the [readiness-race receipt](../exec/tailcat-connected-publication.md).
- **Peer send queue**. Each peer has at most one active and one waiting send per lane. Independent LAN can run a second lane for eligible short text. Within a lane, an explicit send takes priority over an automatic send and can cancel an automatic send in progress. A catch-up send cannot replace waiting work. Submission cancellation removes its waiting send and signals its active transfer. Verified transport results retain their receipt and terminal state. Queue bookkeeping uses a lock separate from session authorization. The lifecycle check admits each new worker before Stop can begin waiting for it.
- **Pre-write session recovery**. The built-in backend probes an idle or
  network-invalidated authenticated session before it asks for permission to
  write the clip. If the session fails, the Engine can wait for a bounded
  replacement session on the same peer binding and authorization revision
  while the dispatch remains unauthorized. The replacement uses the usual
  send authorization. After authorization, delivery follows the existing
  receipt contract.
- **Peer send order**. Engine reserves a durable sequence once per dispatch and uses it across LAN Direct, P2P and Relay. If reserving a catch-up sequence fails, Engine records a sync failure and can still commit local history. That submission creates no candidate or send operation and does not retry allocation. Automatic application checks the sequence against newer applicable receipts and successful automatic writes from the same peer. An older receipt stays eligible for manual use under the existing receive and history policies. Unsequenced receipts follow arrival order.
- **Half-open session recovery**. A returning device with a [newer authenticated runtime generation](../contracts/identity-protocol.md#authenticated-runtime-generation) can replace its old session immediately. For equal or unavailable generations, if the new connection would lose the session election, the backend probes the preferred session outside the publication lock. It runs at most one election probe at a time for that session. A responsive session or a transfer with recent I/O progress keeps its priority. If the old session closes, the backend waits for its Engine disconnect event and reruns the election.
- **Send-time liveness and resume**. After selecting P2P, a queued send checks an idle built-in session before sending the payload. The probe uses one budget for the write slot, ping, and pong. Recent transfer activity protects the session. An idle timeout closes the selected session, wakes the dialer, and lets Engine start an eligible Relay send. Background and manual probes retain separate write and response budgets. An authorized send that encounters a replacement can retry over the surviving session up to two extra times after a recoverable `unavailable`, `timeout`, `not_found`, or `conflict` error. The receiver deduplicates by wire ID. A mobile network-path monitor coalesces bursts of path changes with a 1.5 s quiet period and at least 8 s between notifications. It ignores virtual interfaces. [Liveness contract](../contracts/sync-backend-contract.md#peer-session-liveness-probes-and-link-inspection)
- **Tailcat startup**. When choosing a new server address, the transport fetches the server map once. If it contains a single eligible region with a single relay node, the transport uses that node without waiting for latency probes. Other maps retain Tailcat's region selection and node shuffling. Pinned addresses and offline pairing reservations keep their existing selection rules. A server with one eligible relay in its selected region connects to it while STUN runs. On Linux and Android, netcheck skips nodes that explicitly disable STUN. Other platforms keep the original fallback timing. If a client completes the Tailcat handshake before discovery finishes, the server can send that client its bound interface candidates. The complete endpoint list follows through the normal update path. This changes neither device approval nor application delivery.
- **Windows interface discovery**. Each network monitor or local endpoint scan reads the adapter addresses in one batch. The scan respects supplied addresses and falls back to the system interface lookup if the snapshot fails or an adapter changes. No address snapshot survives a scan.
- **Windows proxy discovery**. Tailcat still resolves proxies for outbound requests. Its network monitors share concurrent initial WPAD probes to establish the PAC URL for change detection. The monitor queues network notifications until that baseline is ready. A static region probe needs no PAC URL. Closing a monitor stops its wait, although Windows can finish an outstanding probe afterward.
- **Tailcat reconnect**. Concurrent dials and open connections to the same address share one Tailcat client. The transport derives a distinct node key for each target address from the saved client key. Independent clients can receive packets through the same DERP relay without competing for a node key. When the last user releases a client, the transport closes it. A later dial creates a new client with the same target-specific key, which prevents repeated registrations from adding duplicate peers to the listener. The listener uses its saved identity, and the Engine authenticates the peer through the existing device binding.
- **Clipboard catch-up on reconnect**. A compatible authenticated Tailcat
  session can query the peer once after reconnect. The Engine offers one
  retained automatic plain-text clipboard item and checks the device's
  original and current authorization. A receiver that needs the newer
  source version can request that item. The sender uses its regular target
  queue and route selection. Delivery dispatches the retained item directly
  with its original sequence, candidate and connection. This path creates
  no new local submission. The receiver deduplicates the item with
  ordinary delivery and requires an unchanged local clipboard checkpoint
  for automatic writing. The catch-up state owns pending requests, receive
  claims, and the order of competing receives. The Engine serializes their
  updates with receipt and clipboard changes. The deduplication record
  distinguishes a temporary result from a history commit. A temporary P2P
  catch-up receipt leaves the corresponding Relay copy available until its TTL.
  Receipt queries inspect automatic-apply eligibility without recording audit
  steps.
  [Catch-up contract](../contracts/pipeline-contract.md#clipboard-catch-up-on-reconnect)
- **Original clipboard images**. A host may import a selected encoded image from a private staged file when its route declares that MIME. Engine handles JPEG, TIFF, WebP, GIF, HEIC, and HEIF as image representations backed by private blobs. The built-in authenticated peer transport negotiates `original_images` for JPEG/TIFF and `original_images_v2` for the four new formats. Direct and Relay sends may compress TIFF and otherwise preserve original bytes. Receivers restore and verify the original bytes before the history commit. Relay routes remember both capabilities for offline delivery. The native macOS Board selects, stages, writes, and reads back the four v2 formats under their exact MIME values; an isolated named-pasteboard fixture verifies byte equality and copy ID. UI previews live outside the transfer and history content. Other native capture claims remain limited to each host's verified route and declared MIME set. [Original-image framing](../contracts/sync-backend-contract.md#original-image-parts)
- **Reconnect during Relay authentication**. A per-device send that starts without a session starts eligible Relay work immediately. A direct session on the same authorized binding can take over while the sender prepares credentials. If a connected session lacks direct path evidence during preparation, the sender checks the passive path again every 100 ms. After local credential refusal or an HTTP 401 challenge, a compatible session can also take over. If admission fails and no session is ready, the sender waits for a reconnect only until five seconds after the Relay attempt began. This deadline limits extra waiting. A session that becomes ready during ongoing credential work can still take over immediately. An HTTP 403 remains terminal. The sender uses the original operation and sequence, rechecks outbound policy and obtains a new stream grant. A late credential result cannot issue a second create. An accepted or uncertain create does not permit an ordinary P2P resend. [Route selection](../contracts/hybrid-relay-contract.md#41-逐目标路由判定)
- **Small online Relay recovery**. When both peers negotiate the capability and Relay is enabled, the Engine starts P2P for a bounded single text or PNG representation. Recoverable failure or a bounded wait can start one presigned Relay reservation. A consumed byte offset on the current authenticated session can defer a PNG hedge. Both routes of one verified automatic text delivery hold the same peer sequence until the final route and any discard record finish. Other transfers cannot claim that sequence during this interval. Only a receive commit confirms delivery. Verified completion cancels the other route and requests cleanup for its Relay reservation. A storage-only outcome stays distinct. This path applies only to its negotiated small representations. [Small online delivery contract](../contracts/hybrid-relay-contract.md#44-small-online-deliveries-with-releasable-relay-quota)
- **Online chunk continuation**. Eligible deliveries start in a shared P2P receive assembly. Engine stages one encrypted manifest and keeps up to two unconfirmed P2P chunks in flight. Authenticated in-flight byte progress keeps the path active. A separate deadline still requires verified chunks. A stall can start one Relay attempt while the P2P window continues. Relay starts outside that window and checks the receiver's verified bitmap before uploading. The receiver deduplicates both paths and publishes one result. A Relay failure leaves P2P able to continue on its existing session. A matching pong, authenticated progress, or session replacement clears the cooldown. Verified chunks survive session replacement and the committed receipt remains bound to the signed envelope. [Continuation contract](../contracts/hybrid-relay-contract.md#54-p2p-to-relay-continuation)
- **Relay reservation cancellation**. The Engine sends explicit sender cancellation for an online reservation even when the create response is lost. The Worker can fence a delayed create or finalize an existing reservation. A confirmed cancellation does not itself report a refund. The Worker retains committed ciphertext charges and retries pending accounting and object cleanup.
- **Hybrid relay handoff**. Engine keeps the HTTP upload running during a single P2P probe. Negotiation can retry before the first chunk write. A write error or a lost acknowledgement ends the probe without resending the chunk because the peer may already have received it. Before closing or replacing a probe session, Engine checks queued discard and clip acknowledgements. A full chunk bitmap or a completed chunk acknowledgement proves staging only. The [receiver](../../engine/internal/receive/relay_service.go) sends `clip_ack` with status `received` after a [persistent or temporary commit](../../engine/internal/receive/install.go). The [sender](../../engine/internal/transport/relay/session.go) treats only `received` as confirmation of that commit. A full offer bitmap leaves HTTP active while the probe waits for the clip acknowledgement within its deadline. A failed probe leaves all outstanding HTTP commits eligible. A replacement offer supplies fresh receiver coverage and preserves independently committed Relay chunks. If HTTP fails while a probe loses its session, recovery waits up to the existing offer grace period for a replacement. It prefers a missing chunk that has neither been uploaded nor started over HTTP, then a missing chunk that has yet to complete its HTTP upload. Within each group it prefers the largest chunk so the probe better represents the remaining transfer. The receiver must record the probe chunk before Engine can use its timing to decide whether to switch. An active P2P probe can finish after an HTTP timeout. When a terminal Relay failure falls back to P2P recovery, Engine performs bounded retries on transient unavailable offer errors while waiting for a live handoff session. See the [hybrid relay contract](../contracts/hybrid-relay-contract.md#51-切换触发条件与-p2p-探测验证0040).
- **Short-text Relay delivery**. Eligible single-chunk text can travel as bounded ciphertext through Relay when the receiver has a compatible live subscription. The receiver feeds the chunk through the same receive assembly. Relay can select presigned object storage when inline delivery is unavailable. See the [inline delivery contract](../contracts/hybrid-relay-contract.md#online-short-text-e2ee-inline-fast-path-single-chunk-text).
- **Relay download buffers**. For binary HTTP responses from Relay or object storage, the client reserves a buffer when the content length exceeds 4 KiB and fits both the requested and protocol chunk limits. The reader still checks for an extra byte and propagates transport failures.
- **Shared offline Relay upload**. Compatible offline targets in one dispatch can share an encrypted upload when their queues are idle, their final payload matches, and their mailbox origin supports the feature. Official Relay charges the sender once for that ciphertext. Committed chunks advance each active target’s progress. Only confirmed mailbox entries receive a stored receipt. When publish is interrupted, the sender retries the same request and keeps any confirmed target outcomes. Each target keeps a separately authorized mailbox entry and can release it independently. The shared payload expires or is removed after the last claim ends. Older peers and unsupported Relay origins use the ordinary per-device path. [Shared upload contract](../contracts/hybrid-relay-contract.md#shared-uploads-for-offline-recipients)
- **Relay catch-up**. Each Engine uses one slot to buffer and commit an incoming Relay transfer. Startup and WebSocket reconnect scans select the newest eligible complete upload from the available mailboxes. The Engine remembers which older entries to skip until they expire, including across restarts. A manual refresh can claim all eligible pending uploads. A failed mailbox query retries even while the WebSocket connection is active. Receipts report whether the receiver admitted the transfer from the pending mailbox list or a live path. See the [Relay receive contract](../contracts/hybrid-relay-contract.md#45-relay-receive-buffer-and-consumption).
- **Relay recovery**. After the receiver processes available results successfully, the retry timer queries only the failed mailboxes. A fresh scan request can still query all active mailboxes. A recovered listing or manual refresh wakes a waiting subscription. If that probe fails, it skips the redundant scan. Credential changes can also interrupt the wait. Only a stable connection resets the subscription failure count, so intermittent listing success cannot prevent regional fallback.
- **Sender registration**. The mailbox owns each shared request for up to eight seconds. Startup and live profile exchange can stop waiting independently. Only the request result determines the cooldown. A live session that encounters a failed registration, including the first caller, requests another profile exchange after cooldown. If credentials change during the request, a late failure still schedules that exchange but leaves the new credentials free for an earlier caller. If all profile callers stop waiting, a late success wakes active sessions immediately and a late failure observes the same cooldown. Startup recovery alone never requests publication. The fleet keeps one timer for the earliest pending deadline. Each sender still observes its own cooldown when sessions request fresh profiles. Revocation, a changed limit or mailbox shutdown invalidates affected requests. Closing the fleet cancels the timer.
- **Sender revocation**. Token deletion and registration admission share the route lock. Startup verifies each saved token against the current row before starting a request. A live session checks that the registered token is still stored before advertising it. Neither check creates a replacement token. The lock is released before waiting for a network response. Each active mailbox cancels its pending registration and starts deletion immediately. If the canceled registration reports success within the shared two-second cleanup deadline, the mailbox sends one more deletion within that deadline. Other mailboxes proceed independently. Remote deletion remains best effort because a server can process a request after its caller disconnects. Local trust checks continue to reject unpaired senders.
- **Official Relay routing**. Cloud recommends a mailbox origin and supplies an expiring set of trusted origins. Engine uses the receiver's signed profile for negotiated multi-origin delivery and sends an origin-bound credential. Legacy peers use the global mailbox when the Cloud directory trusts it. Multiple mailboxes share the Engine receive slot and receipt ledger. An explicit self-hosted origin uses the existing equality check. See the [official Relay fleet contract](../contracts/hybrid-relay-contract.md#official-relay-fleet).
- **Relay profile withdrawal**. The [authenticated session owns the Relay profile](identity-and-trust.md#automatic-peer-reconnection).
  A peer that disables Relay, including on Cloud
  sign-out without a fallback credential, withdraws its advertised route over
  a supported authenticated session. The sender removes the saved route and
  any pending profile for that device. A live Tailcat session can still
  deliver the item. A temporary credential hold preserves the route. A valid
  profile restores Relay eligibility after re-enabling it. See the
  [Relay profile contract](../contracts/hybrid-relay-contract.md#31-信箱标识与路由交换relay_profile).
- **Relay route schema upgrades**. The shared Store applies missing SQLite migration steps when the Engine opens a profile. Step 11 creates the original-image capability table for profiles that ran the earlier Relay migration before it included that table. Existing route, trust, capability, and history rows remain in place. Devices can refresh their capabilities at the next authenticated connection. The fleet migration keeps existing tokens, keys them by device and Relay origin, and persists mailbox drain deadlines.
- **Receive**: Admission checks part sizes, policy, deduplication and storage before body delivery. A header rejected for a receiver size limit produces a finite discard reason and, when the bounded local audit recorder admits the event, a `blocked` rejection trace without received content or history. Processing sees only accepted parts. An empty filtered result is dropped without successful deduplication. Received content is never forwarded. Before committing, Engine rechecks lifecycle, sync policy, and source authorization and selects a free or replaceable Received slot. A failed transaction leaves existing history and receipts intact.
- **iOS text application**. History restore and received clipboard writes in
  the app and Keyboard require a complete, nonempty text read within 4 MiB.
  A truncated UTF-8 prefix fails the apply ticket before any pasteboard write.
  The host releases the lease without advancing the applied baseline.
- **iOS Shortcuts**. The Sync to Unic action uses the selected device or the
  saved default. Only an unset default or an explicit all-devices choice
  permits broadcast. Unreadable preferences and unavailable selections stop
  the request. Settings publishes a new selection after the atomic write.
  With no paired devices the action requests a local commit and requires a
  history ID before reporting a save. A background start may send that
  history item once after a committed `no_targets` result without an
  operation, restricted to the original recipients that connected.
  The action binds operation snapshots to the submission and counts each
  selected device with a `remote_received` receipt once. It reports Relay
  storage, failures and unconfirmed results separately. A timeout alone
  confirms no delivery. See the [submission contract](../contracts/pipeline-contract.md).
- **iOS transfer progress**. The foreground transfer summary owns one Live
  Activity for sending and receiving. During background send completion,
  the native host supplies byte progress and ends the activity before
  releasing its background task. The original Send To sheet reads the
  per-device result by operation ID on return. It distinguishes a remote
  receipt from Relay storage, rejection, failure and an unconfirmed result.
  A discard request for an active peer receive goes
  through the mobile binding to Engine. During sharing, the iOS host stages
  encoded image and HTML offers as representations. The mobile binding
  streams their original bytes to Engine for validation. Other attachments
  such as archives and movies keep their file names and use the file path.
  For a file URL, the iOS host accepts a URL object or decodes the provider's
  data with Foundation. Both paths require a local regular file and copy it
  before the provider callback returns.
  A file URL uses `application/octet-stream` because another type offered
  by the same provider may represent different bytes.
  When the app shares back to its own extension, the host stages the
  originals after the activity completes. The inbox import creates a local
  history entry. Sending requires a separate user action in **Send To**.
  For shares from other apps, the Share Extension observes only the
  operations returned by its own history sends. It uses per-device
  receipts and never writes to the clipboard. See the
  [mobile host lifecycle](overview.md#mobile-clients-and-in-process-engine).
- **Action Cue**: When `desktop.cue.enabled` is off, the service skips automatic Cue matching. When it is on, Engine takes a snapshot of the registered actions and releases its state lock before matching. It checks the persisted item's origin, type, tags, payload byte bounds, MIME formats, and precompiled RE2 expressions against up to 64 KiB of text. It does this in memory without waking plugins. Local submissions publish content-free matches after writing history. Receives publish them after final admission and receipt commit. The service checks the Cue switch again before merging plugin matches with enabled host Quick Open actions (`desktop.quick_open.*`, remote devices only). The Cue lists at most three actions. Local clipboard matches still require `desktop.cue.allow_local_copy` or a per-plugin `cue_allow_local_copy`. See the [Action contract](../contracts/clipboard-action-contract.md).
- **Temporary receive**: `AdmitTransfer` reserves the shared receive path under backend `unic.transfer` and pseudo-channel `transfer`. It creates no stored device or channel. Ephemeral receipts bypass device/channel authorization, but still require active lifecycle, enabled sync, receive policy and storage admission. They use origin `external`, run received processors and do not request automatic clipboard application.
- **Lifecycle and history reads**. Startup and suspend/resume are serialized so suspension drains the run that startup opened. When retaining an item for read or apply, Engine pins its history and cache data before releasing its locks and resolving host file references.
- **Use**: `BeginApply` and `BeginApplyHistory` apply content without a new commit. History tickets freeze the stored origin classification for `history_applied`; the event requires successful application with `UserRestore=true`. Desktop can call `SyncRestoredHistory` after explicit restore when `sync.on_restore` is enabled. Action-result application remains local. See [desktop runtime](desktop-runtime.md).
- **Actions**: User-triggered `ListActions`/`RunAction` support text, image, file and directory history for Go plugins; Lua Actions remain text-only. An Action declares where the host can show it (`history.item_menu`, `history.context_menu`, `history.toolbar`, `history.actionbar_more`, `quick_panel`, `cue`), its bounded `Effect` (`commit_text`, `open_url`, `notify`, or `export_file`), and which follow-up behaviors it requests. A `commit_text` result writes a new `action` record through the capture processors and ordinary sync decisions. An `open_url` effect returns a validated `http://`/`https://`/`mailto:` URL intent, a `notify` effect returns a single-line status notice (≤ 256 bytes), and an `export_file` effect returns a validated source-part export intent (`PartIndex`, `SuggestedName`, `MIME`) for the host to stream to a user-selected file; none of these three writes a new history record. The source remains unchanged. Action execution shares the processor instance gate. Go declarations can select deadlines up to five minutes; zero keeps the ten-second default. Lua retains its VM budget. Request IDs share the submission namespace. Plugin failures return opaque errors. The host applies the new history item or carries out the returned effect. The built-in `builtin.export` plugin ships enabled by default and exposes `builtin.export/export_image` (`image` -> `export_file`) for `history.context_menu` and `history.actionbar_more`. The [text tools example](../../plugins/examples/texttools/README.md) provides upper/lower/trim/plain (`history.item_menu`, `history.toolbar`; `copy`, `notify`) when explicitly installed and enabled. Service routes are `GET /v1/actions` and `POST /v1/history/{id}/actions/{key}`.
- **History**: SQLite records and private blobs belong to Engine. Host-managed files remain external references. Stable IDs, pagination, edits, leases, expiry and apply follow the [history contract](../contracts/history-contract.md). Cleanup defaults to enabled, 180 days, unlimited eligible records and an exclusion for `favorite`. The shared managed storage budget defaults to 4 GiB. Live history settings affect existing records. Tag exclusions protect records and managed files. Explicit item expiry is independent. The service exposes `/v1/history*` and `unic history`.
- **Notifications**: Observers receive content-free events and cannot mutate content. Each observer has a 64-entry queue that drops the newest event when full and a 200 ms callback budget. Delivery is lossy. Successful capacity eviction emits `clipboard.deleted` once per deleted history ID.

The service can activate eligible Go plugins at runtime. The eligible classes
are Action, Enricher, Action plus Enricher, and external-channel backend.
Engine assembles the verified child process before registering its capabilities
or publishing the backend and its policy. An inactive,
enabled instance can activate when the user saves its required settings.
Engine runs each external Go plugin from a verified private copy named
`unic-plugin-<plugin-id>` with the original executable extension. Instances
of the same plugin share the executable name and run as separate processes.
External Go plugin subprocesses receive a minimal allowlisted environment
(`UNIC_PLUGIN_PROTOCOL`, `UNIC_PLUGIN_DIR`, OS temporary-directory and Windows
system-root variables, Unix TLS certificate variables, and outbound HTTP proxy
variables) without inheriting unrelated host environment variables or
credentials.

On [Desktop owner release](headless.md#plugin-lifetime-on-desktop-release),
Engine retires the service-selected instances together. A dispatcher holding
an older processor or observer snapshot must still pass the instance gate.
The gate rejects queued calls and cancels active work. An item that already
selected the processor retains its failure policy. In particular, cancellation
discards the patch and `block_sync` keeps that item local. Later snapshots
omit the processor. Delivery rechecks the
originating backend under the runtime lock at target registration and when
applying status reports. A process exit fails pending transfers even during
restart backoff. The host waits for outstanding outbound RPC responses
before sending Close, within the close request deadline.

## Built-in content tags

The service assembles `builtin.security` (Guard stage, enabled by default and user-disableable via `plugins.instances."builtin.security"`) and `builtin.classify` by default. The service ignores the retired `builtin.text` instance and order entry when reading an existing configuration.
`builtin.security` runs in the `guard` processor sub-stage before standard `annotate` processors and before commit/sync, detecting private keys, API tokens/JWTs, credentialed connection strings, secret key-value assignments, known password-manager source applications, sensitive filenames, and user-defined app/regex/keyword rules locally with zero network access. By default (`mode = "block"`), matched items set `Persist = false` and `Sync = false`.
The classifier adds `builtin:text`, `builtin:image`, `builtin:files` or `builtin:folder` from the Engine item type on capture, explicit commit, Action results and receipt.
It also adds `builtin:link` when the first 64 KiB of text contains an HTTP(S) URL.
The classifier runs five default full-text rules for colors, version numbers, UUIDs, IPv4 addresses and file paths. The path rule tags Unix and Windows path text with `builtin:path` alongside `builtin:text` on any host OS. The classifier trims surrounding whitespace before matching these full-text rules. Each default rule has an independent switch.
Email address classification is enabled by default. Desktop and the CLI can disable it and enable JSON, table text, IPv6 and date rules, which start disabled. Desktop lists these switches in the classifier's Auto Tags settings, independently of sidebar visibility.
The classifier and the email action share `internal/emailaddr`. They scan the first 64 KiB of plain text for a complete address and check the domain against the bundled public suffix list, ignoring case. They skip filenames such as `icon@2x.png` and keep looking for an address such as `demo@163.com`.
The JSON, table text, IPv6 and date rules require the full text to fit within that limit. The mobile binding uses the default rules. See the [classification contract](../contracts/plugin-contract.md#built-in-content-classification) for the matching details and custom regular expressions. Local Lua processors can apply tags through `ctx:add_tag` under the existing sandbox and event subscriptions. Tags belong to the local history, so each peer applies its own rules.
The optional text tools example adds `builtin:email` independently. Its standalone Go module and manifest support GitHub source installation with `--path plugins/examples/texttools --build`. The example pins the SDK at a published commit and runs in a separate plugin process.
These processors annotate content without changing it. The classifier performs no network or file-body reads. Changes to its rules or enablement apply after service restart. Existing history retains its stored tags.
Tag IDs remain language-independent through storage, filtering and cleanup settings. Desktop localizes built-in labels, protects their management operations and lists them even when history is empty. Custom tag labels retain their literal names. Built-in sidebar visibility survives refresh within the current desktop session.

The reserved `favorite` tag is local history metadata. Desktop writes it through the existing revision-checked tag update from the history and Quick Panel actions. The Favorites sidebar uses the existing Engine tag search and exact count. The tag is omitted from tag catalogues and ordinary tag displays. See the [history contract](../contracts/history-contract.md#favorites).

The offline v1 importer preserves canonical link, image, folder and code memberships from the profile-scoped v1 search tag table, separately from encrypted custom assignments. The default classifier has no code-detection rule. A custom rule may target `builtin:code`. The importer also preserves palette and hexadecimal colors from the v1 presentation layout through host configuration. Every CLI and Desktop migration automatically fills safe missing tags and colors while preserving target edits, existing color overrides and deletions. See the [history contract](../contracts/history-contract.md#v1-tag-migration-and-automatic-recovery-issue-2252).

The importer maps the persisted v1 favorite flag to `favorite`. It uses the
v1 favorite cleanup preference to fill an unset v2 `history.excluded_tags`.

Windows drive-letter source databases use absolute SQLite file URIs with an empty authority. Source databases remain read-only and query-only.

Offline CLI and Desktop imports share the profile initialization receipt and
service transition lock. Pending imports bind to one source identity; partial,
cancelled and failed imports cannot grant CLI admission. Credential lookup
preserves binary bytes and fixed platform guidance. Linux uses the standard
bounded Secret Service prompt protocol. See the
[initialization contract](../contracts/local-service-config-contract.md#explicit-cli-migration-initialization)
and [credential boundaries](../contracts/history-contract.md#v1-system-credentials-and-process-resilience).

Legacy mobile SQLite import preserves original creation times and its built-in
`starred` and `pinned` tags. Before importing, the mobile host saves an initial
history policy with automatic cleanup off and no age limit when no explicit
destination cleanup policy exists. The old SQLite history export does not
provide the legacy app's count preference, so the importer does not guess a
limit. The initial policy also excludes starred and pinned items if cleanup is
later enabled. An explicit destination policy is left unchanged. This prevents
first-open eviction; it does not restore entries already removed from a previous
import, and it does not change clean-install or Desktop policy.

## Invariants

- Processors and observers cannot change content. User-triggered Actions create new content.
- A request ID commits at most once. Reserved `obs:` and `recv:` prefixes belong to Engine. Cached failures remain idempotent; changed parameters return conflict.
- Network dispatch follows successful commit. Send failure never rolls back history or reruns processing.
- Delivery owns target outcomes. History serializes the live target snapshot and its merge with the terminal write. If the operation has already finished, the initial writer skips the update. Retrying one target preserves the other targets.
- One peer dispatch uses one sequence across its LAN, P2P, Relay, hedge and handoff routes. Only a successful automatic clipboard write advances the receiver's per-peer high-water mark.
- Disabled sync, no backend or no target does not prevent local persistence when the processor permits it.
- Stop/suspend and commit are ordered by `commitGate`; a completed lifecycle barrier prevents late commit.
- Committed content is immutable. Tags and expiry remain editable. Delete/expiry hides records immediately while existing leases and operations remain valid.
- Receive publication keeps history, successful deduplication and the Received slot consistent. A nonpersistent receipt still stores deduplication.
- A small shared delivery binds both receive claims to the authenticated sender, one transfer ID and one immutable view. Either claim can commit after full validation. Release is route-specific. A bounded outcome query on an authorized successor connection can recover an existing receipt.
- Relay consumption requires a durable commit of the clipboard content to local history. The same transaction records deduplication, which permits a repeat consumption ACK after a restart. Relay normally removes its copy of a temporary receipt at expiry.
- Zero-byte representations are invalid. A nonempty set of zero-byte regular files is valid.
- History and Received hold independent content references. History and `MaxStoredBytes` share storage accounting; external file references account for zero owned bytes.
- Events, logs, errors and submission results contain no content, paths, filenames or raw plugin errors.
- Changed or moved external files return `source_changed`. Engine must not replace or delete user source files.

## Sync settings and file ownership

`sync.automatic=false` suppresses clipboard-origin dispatch after local commit.
`sync.files` restricts file policy in both directions.
`sync.cross_network_file_max_bytes` bounds combined file bytes for cross-network peer sessions and Relay. It defaults to 100 MiB, which is also the hard limit. Zero disables file batches on those paths. Independent LAN receive uses the authenticated stream to select the fixed ordinary batch ceiling and retains permission, protocol and storage checks. Automatic copies above the limit retain local history and record `large_file_auto_sync_blocked` before dispatch to any backend when the applicable sync policy permits an attempt.
History preserves processor sync prohibition for later restore sends.
Received files use the default-cache ledger or a user-managed external reference.
`storage.max_bytes` governs managed payloads and outstanding reservations across live content, history and private cache.
Unified age/count cleanup and capacity reclamation delete eligible records and release their managed files, with the same tag exclusions.
History scans by last occurrence, then by private order and insertion sequence. A page of held payloads does not end a search for reclaimable bytes.
Deleting, evicting or expiring a row transfers its held bytes to Content before History lowers its total. Content counts inline parts once per row and external blobs once per blob, even with several leases. The last lease or reader releases the charge.
Cleanup scans read the item ID, sequence number, occurrence time, ordering key and expiration time in pages of at most 256 candidates. Under storage pressure the scan also computes owned bytes. History loads blob sizes and cache reference counts with tag protection on demand per page. It tracks selected references across pages and checks live holds through Content. A live reservation retries after each deletion. An incoming commit plans all required evictions before writing.

For a persistent submission or receive, acquire the commit barrier for reading, history visibility for writing and the history writer, in that order. Resolve matching content under the writer. If another commit introduced an unverified disk candidate during staging, release the writer and visibility locks, verify its bytes, then reacquire both locks in order and select again. For a new item with a count limit, count eligible rows before taking the runtime lock. The writer also serializes cleanup settings. Keep final authorization, capacity, live hold checks and the transaction under the runtime lock. Recheck the verified files’ identity, size and modification time after planning evictions. If a file changed or disappeared, skip that candidate and recompute the plan. Receive releases the writer after the durable step while visibility still protects receipt publication.
There is no separate file-retention or payload-only eviction path.
History deletion and expiry preserve user-managed received files.
See [desktop runtime](desktop-runtime.md) for host storage boundaries.

## LAN Direct

[Automatic invitations](../contracts/sync-backend-contract.md#endpoint-exchange-and-authentication) carry candidate addresses on an existing authenticated Tailcat session. The [review and recovery exchange](../../engine/internal/devices/invite.go) runs on a separate LAN socket. Once both peers confirm readiness, the Engine hands the LAN socket to the nearby transport. A pre-seal interruption can trigger [one fresh review](identity-and-trust.md#lan-review-in-hosts) after both peers have voted. The invitation does not enqueue content or change routing priorities.

Each [authenticated socket](../../engine/internal/transport/lan/approved.go) owns its multiplexed streams, expiry and binding revision. Admission checks the active session. Losing a primary fences new streams while admitted work can drain. Expiry or revocation cancels that work. The runtime keeps no second table of introduced endpoints.

The LAN transport tracks [source-scoped observations](../../engine/internal/transport/lan/discovery/link.go) independently on each eligible [LAN interface](../../internal/landirect/pairing_link.go). The network worker publishes a listener snapshot only if the network generation is still current. Each interface has its own browser, advertiser, listener and address checks. An unavailable interface does not suppress discovery on another interface. A hint permits a bounded dial from that local address only. Withdrawal and expiry prevent new selection without closing an authenticated session. Proof must satisfy every active expected identity for the endpoint. The link bounds background reconnect work to one scan and two attempts per second with a two-attempt burst. A paired proof may finish after withdrawal only if another observation covered that endpoint from dial start and the original pin still matches. First contact always needs its original selection. A negative proof stays suppressed for the observation. A transient connection failure schedules a jittered retry starting at 0.5–1 second and doubling to a 30-second ceiling within the observation lifetime. Retiring the link closes its dialed sockets. An interface-specific [peer listener](../../internal/landirect/identity.go) shares the local network permission lifetime. Canceling that lifetime also closes idle listeners and unfinished handshakes. Canceling only the browser preserves unicast and durable authorization. The [optional Tailcat source adapter](../../engine/internal/transport/lan/discovery/tailcat.go) accepts hints from its caller. Only isolated tests supply these hints. No production plugin registers a LAN discovery channel.

The LAN transport records [both authenticated listeners](../../engine/internal/transport/lan/discovery/recent.go) on session admission. Each side attaches its socket to the matching link before readiness. Source zero holds one private entry per peer inside the bounded table. These entries survive external withdrawal, temporary unreachability and socket closure until the generation ends or the grant or proof fails. The network worker attempts the learned listener when an authorized device becomes unreachable. No idle address refresh runs. Scheduled sends may [join that attempt](../../engine/internal/transport/lan/setup.go) without starting a new browser. The device keeps one setup deadline across the join and any subsequent ordinary LAN dial.

The [mDNS adapter](../../engine/internal/transport/lan/discovery/mdns.go) opens separate sockets for browsing and responding on an eligible interface. The IPv6 listener joins the selected interface without a zone on its wildcard bind. Outgoing link-local datagrams use that interface as their destination zone. Both sockets check the receiving interface and source port before DNS parsing. The [Windows reader](../../engine/internal/transport/lan/discovery/packet_info_windows.go) enables Winsock packet information for the selected address family and reads the interface index with each datagram. It discards incomplete datagrams and missing or invalid control messages. [Other platforms](../../engine/internal/transport/lan/discovery/packet_info_other.go) use the corresponding `x/net` control message. `Link.Run` owns the browser and its source-local observations. `Link.Advertise` owns the listener announcement and replies to queries even with no browser. Each operation ends on its own cancellation or link retirement.

For previously authorized devices the listener, browser and advertiser
[retry independently](../../engine/internal/transport/lan/discovery/presence.go).
A transient failure waits one second, doubling to 30 seconds. A permission
denial waits for a refresh or a network change. A same-link notification
wakes waiting discovery tasks without replacing a healthy listener or an
authenticated session. Losing the link, withdrawing demand and stopping the
runtime cancel the corresponding waits. A temporary pairing window retains
its own lifetime and never extends approval.

A failed LAN listener setup or a terminal error from the built-in mDNS responder or browser can produce a [local warning](../../engine/internal/transport/lan/discovery/diagnostics.go). Terminal native browser failures use the same local diagnostic. The [log handler](../../internal/observability/logs.go) accepts only the diagnostic fields listed in the [local logging rules](../contracts/observability-contract.md#41-结构与筛选). Cancellation and ineligible windows are silent.

The [DNS-SD resolver](../../engine/internal/transport/lan/discovery/dnssd.go) scopes split answers to a sender within one IPv4 or IPv6 browser. No partial bundle becomes a dial target. A pairing-only run ends at its deadline. With authorization the responder rotates to paired-only mode. The caller owns demand and cancels obsolete authorization snapshots. Mobile registration installs a Bonjour or NSD browser factory without starting either operation. Opening [Nearby](../../engine/nearby.go) starts the [pairing window](../../engine/internal/transport/lan/discovery/window.go) on a single eligible link; when no active presence exists and no eligible LAN interface is available, `open` marks the new window `denied` immediately rather than waiting for a background poll. It prefers IPv4 and uses a registered native browser where available. Browsing stops after the outgoing dial returns or an incoming connection arrives. The responder delays withdrawal until review ends to preserve the initiator’s post-proof observation check.

The independent [LAN identity endpoint](../contracts/identity-protocol.md#independent-lan-identity-v1) reuses the bounded control sockets. It exchanges Engine proofs on a separate ALPN before handing a connection to approval logic. Changing a selection in the approval UI grants no access. During review either peer can signal expiry over the authenticated socket. This ends the request without a grant. The [scoped LAN decision](../contracts/device-contract.md#scoped-lan-approval) must be confirmed locally and match the peer’s grant before the LAN path can carry data. The [LAN session registry](../../engine/internal/transport/lan/sessions.go) owns the authenticated sockets. Simultaneous dials converge on the connection initiated by the lower device ID, then the lower authenticated transcript for a tie. A sole connection works in either direction. A retiring connection rejects new streams and closes after the last admitted stream exits. Revocation cancels both active and retiring connections. [Delivery](../../engine/internal/delivery/nearby.go) offers ordinary clipboard transfers over the approved socket in either direction. Registration excludes the same verified device from later peer offers. Queued LAN work retains the binding revision and reacquires the primary before each send. For an unrestricted send, Delivery retains independent peer grants that allow the same content. If the primary becomes unreachable before an offer, it rechecks both grants and reports the selected route on the original target. Explicit backend choices and catch-up retain their existing paths. Closing the sheet preserves an admitted session. The [network generation](../../engine/nearby.go) keeps one [listener](../../engine/internal/transport/lan/discovery/presence.go) per eligible interface for pairing and authorized recognition. The window bounds first contact. After approval, an unresolved peer can reconnect from the learned listener or mDNS. When every peer is connected, only anonymous responders remain active for discovery. Suspension retires all listeners and volatile observations.

[LAN session changes](../../engine/nearby.go) publish device events under the same runtime lock that protects state snapshots and subscription registration. The stream lock protects reader queues. It cannot serialize a snapshot with the next event on its own.

The [device scheduler](../../engine/internal/delivery/scheduler.go) reserves a second serial lane for sequenced LAN text up to 64 KiB. Each lane accepts one active and one pending job. Receiver application uses the sender sequence across both lanes. After a lost receipt the [approved session](../../engine/internal/transport/lan/approved.go) retires the affected primary, lets admitted streams drain and queries a different authenticated connection with the same grant revision. The receiver checks the original sender, transfer ID and view hash. A negative answer cannot authorize a second body.

The Engine LAN transport and the peer session backend share [clipboard framing](../../internal/clipstream/clip_stream.go), part decoding, body deadlines and receipt validation. LAN Direct [negotiates original images](../../engine/internal/transport/lan/images.go) on the same authenticated stream before offering a clip. JPEG and TIFF require the base capability. GIF, WebP, HEIC and HEIF also require v2. PNG and text keep their original framing. An incompatible peer can use another approved route only before the offer. No plugin processes LAN frames. Both authenticated peer transports use the same sender sequence and content view to suppress a duplicate automatic text receive on reconnect. Only the cross-network backend can request catch-up.

The [LAN runtime](../../engine/internal/transport/lan/runtime.go) multiplexes streams on the socket that completed mutual approval or paired recognition. Each stream uses a single [buffered reader](../../internal/clipstream/lan_clip.go). The sender waits for clipboard admission before writing any body.

Only the host owns LAN discovery and sessions. The [peer backend](../../internal/session/engine.go) handles ordinary cross-network traffic. It has no LAN endpoint exchange, LAN control handler or LAN binding authority.

An explicit send to selected devices can route oversized files and directories through LAN Direct. [Delivery](../../engine/internal/delivery/nearby_files.go) resolves one file target per device. Directory preparation accepts independent recipients without a plugin. File jobs use the device scheduler and the grant recorded at admission. A queued independent job can use a new primary under the same grant. A replacement grant cannot acquire queued work. The [file capability exchange](../../engine/internal/transport/lan/file_control.go) runs on each new stream before file metadata. File exchanges have no plugin fallback.

Removing a cross-network binding leaves a separately approved LAN session intact. A peer that lacks a LAN grant cannot receive a LAN offer. The [receipt lookup](../../engine/internal/transport/lan/files.go) checks the same grant and transfer before permitting a single continuation on the querying stream.

The Engine closes local listeners and connections when the runtime stops or suspends, global sync pauses, or the LAN Direct preference turns off. On a network notification the Engine checks the [selected LAN interface](../../engine/internal/transport/lan/discovery/presence.go). Losing the link or changing its name, index or address prefix retires that network and its candidates. A WAN-only change preserves them. Revoking a binding invalidates that peer’s grant. Control addresses and credentials stay within the transport.

Apple hosts use [Bonjour](../contracts/identity-protocol.md#isolated-mobile-browser)
to discover endpoints. A refreshed address can extend the same observation
without changing its selection or restarting a send. Discovery never grants
a binding and runs independently of the dispatch deadline.

On suspension, [LAN sessions](../../engine/internal/transport/lan/setup.go) remember only the peer and binding revisions of live primaries. Runtime activation starts one shared foreground deadline. [Delivery](../../engine/internal/delivery/service.go) can join reauthentication for a fresh automatic clipboard change with no available route. The original observation still owns the send. No socket, discovery hint or pending send survives suspension.

On Android cold start, [Delivery](../../engine/internal/delivery/peer_backend.go) snapshots existing independent LAN grant identities under the lifecycle lock. The first new automatic clipboard change can join normal authentication for those same grants if no other route is available. The deadline starts at Engine start, including a start in suspended mode. The host still treats the retained generation as a baseline. No clipboard payload or network hint is persisted for this wait.

Ordinary clipboard sync uses the device queue and shared receive pipeline. An approved LAN session works while Tailcat is disconnected. Before transmission, eligible alternatives use their own permissions and the same content view. When Relay is eligible, LAN and P2P run concurrently within one 100 ms deadline. Stale P2P evidence allows one authenticated check of the selected session and its transport path, even without a LAN candidate. Only a confirmed direct path can gain P2P priority. A late reply cannot trigger another send. The Engine revalidates the selected route before sending. During a [chunked transfer](../contracts/hybrid-relay-contract.md#54-p2p-to-relay-continuation), two slow progress intervals can start Relay work outside the active P2P window. Both paths use one signed envelope and one receive assembly. Reconnect catch-up stays on its authorized peer backend. See the [route contract](../contracts/hybrid-relay-contract.md#41-逐目标路由判定).

File policy applies at both ends. The data plane opens four mutually authenticated HTTP/2 connections on a directly connected LAN subnet. The receiver can ask the sender to initiate those same data connections in the opposite direction. File bodies on this route stay on the LAN.

For independent files, [Delivery](../../engine/internal/delivery/nearby_files.go) reserves the pending transfer ID, grant and manifest digest per history item and device. A fresh submission keeps any earlier reservation until the receiver accepts the new offer. Only then does it replace the reservation before serving the manifest or data. An explicit retry uses the existing reservation. Removing the history item removes its pending record. [Receive](../../engine/internal/receive/landirect.go) scopes completion to the sender, transfer and grant. The [private store](../../internal/store/lan_files.go) tracks whether publication can still start. [Store.Open](../../internal/store/store.go) creates the two LAN recovery tables and expiry index after history migrations. The LAN tables do not change the SQLite user version. The [history upgrade](../contracts/history-contract.md) sets the minimum compatible Engine version for the profile. [Download](../../engine/internal/transport/lan/download.go) clears that permission before the first root rename. A failure between publication and history commit leaves no success receipt or permission to publish again. [Upload](../../engine/internal/transport/lan/upload.go) queries uncertain results before retrying. Only a positive response on the new authenticated stream permits one matching offer. No startup worker replays sends.

The data plane pulls a paginated manifest, large-file chunks and small-file batches. The receiver validates file bytes against BLAKE3 before publishing completed roots in the host-owned receive directory. The inbox retains incomplete transfer staging and the Engine data directory retains checkpoints. Across control streams the receiver rehashes local chunks and checks fresh sender digests. Independent checkpoints include the binding revision. The receiver includes the revalidated byte count in its first data request, so the sender's progress starts at the same checkpoint. Later requests carry the cumulative count. Successful local history and deduplication commit produce the sender's remote receipt. If the local control connection fails, the sender can query the retained result by the original transfer ID on a new authenticated connection. See the [wire contract](../contracts/sync-backend-contract.md#lan-direct-control-and-data) and [directory contract](../contracts/directory-contract.md#lan-direct-preparation-and-receive).

Engine checks selected device trust at admission without loading bindings or live link status. Delivery checks binding authorization at send time.

Desktop uses the history item's existing Send To action for an explicit device selection. Mobile uses the existing file picker and Send To sheet. Both display LAN Direct in the same transfer operations as ordinary sync.

Self-hosted Relay clients learn retention from mailbox capability responses or one cold health probe. Each sender signs the lifetime into the envelope for normal, continuation and shared delivery. The self-hosted server determines retention. Live receive, peer handoff and catch-up verify the signed expiry without a separate client lifetime limit. Official Relay keeps its ten-minute send lifetime and thirty-minute receive limit. See the [Relay contract](../contracts/hybrid-relay-contract.md#self-hosted-retention).

## Receive boundaries and diagnostics

For admitted peer streams, the receiver reads in-memory representations
into a buffer sized for the declared payload and one excess byte. Large
parts must deliver a 64 KiB prefix before the full allocation. The receiver
still checks EOF and propagates stream failures before publishing a part.
Files and original images retain their separate staging paths.

Every adapter supplies part sizes before shared admission. External channels supply actual byte lengths.
Admission requires the declared total to equal all part sizes without overflow.
Engine holds the profile lock before removing temporary `unic-content-*` and `unic-recv` directories from InboxDir at startup.
Cleanup uses an opened directory root and does not follow symlinks. Other entries and retained cache payloads remain intact.
Cache-backed files survive receipt dismissal while history or a lease owns them.
Import uses the protocol file cap; transfer uses the configured file cap.
A backend with files disabled rejects a file-bearing batch without text fallback.

Engine emits fixed-field diagnostics independently of UI subscriptions.
Commit, queue, send, receive and apply outcomes are separate measurements.
Idempotent waits do not repeat commit metrics. Send success does not prove remote receive or apply.
Callback failure does not change business results. The host owns bounded asynchronous output.
See [observability](observability.md) and its [contract](../contracts/observability-contract.md).

## Code map

| Path | Responsibility |
|---|---|
| `engine/` (`engine.go`, `types.go`, `options.go`, `clipboard.go`, `content.go`, `devices.go`, `history.go`, `observability.go`, `plugins.go`, `transfers.go`) | Public SDK facade, direct domain assembly, type/error conversions, and build-tagged test hooks |
| `engine/internal/runtime/`, `events/`, `operations/`, `policy/` | Lifecycle transitions & admission, snapshot/revision event stream, passive request/operation index, and unified settings/capabilities policy |
| `engine/api/plugins.go` | Shared plugin instances, executable descriptors and process options. The plugin manager builds launch state from these values. |
| `engine/internal/plugins/` | Plugin lifecycle, live start/stop/replace, processor/observer chain, action/enricher contracts and invocation grants |
| `engine/internal/submission/` | Submission idempotency, directory preparation, processor execution, Actions, Cue matching, and atomic local commit + dispatch publication |
| `engine/internal/content/` | Single reference & storage reservation ledger, managed file cache, blobs, original-image storage, directory manifests/views |
| `engine/internal/history/` | Durable history mutations, search, import, retention/eviction, periodic expiry sweep, and background enrichment scheduler |
| `engine/internal/clipboard/` | Observation epoch/sequence checkpoint, single-slot apply tickets, echo suppression, and history restore sync |
| `engine/internal/delivery/` | Outbound dispatch host, backend selection, peer/plugin backends, LAN Direct outbound/control, Relay fleet/shared/continuation/hedging, and history sync projection |
| `engine/internal/receive/` | Unified inbound admission, deduplication, P2P/LAN/Relay/external/temporary-transfer installation, discard arbitration, and Received inbox |
| `engine/internal/transport/` | Peer path selection and acknowledgements, LAN HTTP/2 and control messages, relay chunk assembly, uploads, downloads, mailbox fleet and probes |
| `engine/internal/observability/` | Redacted audit recorder/export, diagnostics, product events, tracing hooks, and bounded performance sampling |
| `internal/imagecapture/`, `internal/nativeboard/`, `internal/clipboardintegration/` | Encoded image choice, native desktop reads, authorized clipboard rendering and read-back |
| `internal/imagecodec/`, `internal/imagepreview/` | Cross-platform first-frame codecs and shared bounded raster decoding |
| `bindings/mobile/capture.go`, `app/android/host/`, `app/ios/Host/`, `app/ios/Extensions/keyboard/`, `app/ios/Intents/` | Shared mobile decision, bounded representation import and native capture routes |
| `internal/v1migration/testdata/`, `internal/v1migration/v1fixture/` | Embed the synthetic v3 data and reference image used to build legacy profiles for migration tests |
| `internal/store/history.go`, `internal/store/relay.go`, `internal/store/reconnect_catchup.go` | History, deduplication, Relay mailbox routes, and reconnect catch-up persistence |
| `plugins/examples/texttools` | Optional text tools action plugin example |

Service routes live in `app/service/internal/server/`; CLI handling lives in `app/service/cmd/unic/history.go`. Shared clients and DTOs live in `internal/localapi/`.

## Specifications

- [Pipeline contract](../contracts/pipeline-contract.md), [history contract](../contracts/history-contract.md), [Action contract](../contracts/clipboard-action-contract.md).
- [Engine contract](../contracts/engine-contract.md), [SDK extension contract](../contracts/sdk-extension-contract.md).
- [Plugin contract](../contracts/plugin-contract.md), [sync backend contract](../contracts/sync-backend-contract.md).

## Gaps

- Two-host CLI acceptance covers the recorded source snapshot. Native clipboard acceptance remains pending. See the [physical-host receipt](../exec/baselines/0004-2026-11-10-cli-twohost.md).
- Nonempty `CommitRequest.WritebackGuard` returns `unsupported`; automatic writeback is cancelled.
- The original LAN Direct file path passed in both directions between macOS and Windows VMs on its pre-merge client snapshot. The new control connection has same-host process coverage. Physical WAN-cut acceptance, native mobile transfer acceptance and automatic recovery after mobile suspension remain pending.

## Explicit history search

The store requests a SQLite page cache of 128 KiB on Windows and 64 KiB on
macOS for each connection, including the writer and the independent history
reader. On both platforms the search pool closes its reader after ten idle
seconds and reopens it on demand. On macOS SQLite can also read up to 32 MiB
of each database through file-backed mappings to avoid copying clean pages
into private memory.
On Linux, Android and iOS the independent history reader keeps its connection
open with a 256 KiB page cache budget. This setting leaves the writer and
the audit database unchanged.

Engine persists base search documents and readiness state with each history record in the same transaction.
When indexing a text or HTML blob, Engine builds the string directly from the bounded file stream. It checks the exact byte count and UTF-8 validity before using the text.
Both normal pipeline commits and offline imports use this path. Startup can repair missing base documents from persisted representations and basenames.
Base documents contain committed text or an HTML-text fallback and individual file basenames. Search reads the stored index.
Search and prospective counts share source validation and match the origin stored on each item. Unpairing a device leaves its retained history searchable by exact device ID and by the aggregate `remote_device` source. External channels remain a separate source.
A case-sensitive FTS5 trigram index accelerates normalized substring matching; canonical `instr` checks decide membership. One- and two-rune terms use exact substring scans.
Search and batch counts look up documents by history item and check their integer IDs against the FTS matches. The SQL uses `+id` for this membership check so SQLite does not probe every matching FTS row ID for each item.
Preview matching compares folded text at UTF-8 character boundaries and returns highlight ranges in Unicode code points.
Delete cascades remove search documents and their FTS postings. Query-time expiry prevents stale hits before physical cleanup.
A separate bounded SQLite reader serves search/count/catalogue work without holding the existing writer connection. `internal/sqldb` selects the platform SQLite driver. Android uses NDK-built SQLite with FTS5 on `arm64-v8a` and `x86_64`, and the pure Go driver on `armeabi-v7a`. All three use the same search connection policies.
Index quota or extraction failure preserves history and reports an incomplete index for content-dependent queries. Ordinary metadata browsing remains available.
The [search contract](../contracts/history-search-contract.md) defines the public methods and resource limits. The [execution receipt](../exec/desktop-search-implementation.md) separates process evidence from native UI acceptance.

### Asynchronous history enrichment

Eligible Go enrichers run through a bounded Engine queue after history commits. They can add local annotations, tags and derived search documents. The original content and base search readiness are independent of enrichment results. Hosts retrieve annotations and assets through the [local service](../contracts/local-service-plugins-contract.md#history-annotations-and-enrichment). See the [history contract](../contracts/history-contract.md#derived-history-annotations-and-assets) for ownership and bounds.

Smart Preview derives local annotations for verification codes, colors, JSON, QR codes, video metadata, archive top-level entries, CSV/TSV headers and rows, and XLSX sheet names and leading rows. Archive previews index at most 16 displayed top-level names; table previews index sheet names and headers, not data rows. The file providers read local content without network requests and do not change the original history item. The Smart Preview master setting and individual provider switches control new enrichment. The web link provider requires the link tag and its own enabled setting.

- Verification codes use plain text of up to 1,024 bytes. The provider accepts standalone six-digit values and unambiguous sequences of four to eight ASCII digits adjacent to a supported verification label. The annotation stores only the byte range in the original text.
- Color preview accepts complete `#RGB`, `#RRGGBB` and integer `rgb()` values. The annotation stores the three RGB channels.
- JSON preview accepts a complete UTF-8 object or array of up to 32 KiB with unique object keys. The annotation stores the top-level kind and child count.
- QR preview reads one PNG representation from a clipboard image of up to 8 MiB. It bounds decoded pixels to 12 Mi and stores one valid UTF-8 payload of up to 4,096 bytes in a local annotation.
  For images supporting `RGBA64At`, all hosts build the decoder's luminance plane directly, preserving its alpha blending and rounding without allocating a color object for every pixel.

## Directory references and one-shot transfer

Copying a selection containing a directory captures only top-level private source references by default. It does not enumerate descendants, create a byte snapshot, or dispatch a regular-file subset. `sync.directories.automatic` defaults to false. Source edits never initiate a transfer. macOS and Windows adapters supply local copy markers to distinguish another copy of the same directory; Linux currently cannot distinguish identical repeated selections and requires explicit send for that case.

Explicit send prepares current directory content in a bounded background operation. The captured reference and completed immutable snapshot have separate history kinds, `directory_reference` and `directory`. Every target of one operation reads the same snapshot. Directory capture returns the transitional observation disposition `preparing` while Engine completes local processing and baseline reconciliation. Ordinary capture remains unchanged.

The tree is a bounded manifest representation plus ordinary file streams. Empty directories and hidden files are preserved. Links, special entries, overlapping roots, unsafe names and unsupported trees fail the batch. File policy governs the entire selection, including an empty directory. The receiver validates manifest structure before member payloads and verifies member hashes before history/Received publication. Source references never enter a backend. Exact bounds and interfaces are in the [directory contract](../contracts/directory-contract.md).

Directory snapshots use ordinary history, content leases and cache accounting. Default-cache clipboard views reuse payload bytes through root-confined hard links where supported; additional copies require a storage reservation. The final holder releases each temporary view. Published custom trees belong to the user. Explicit history send preserves an existing processor sync prohibition, prepares references anew, and resends snapshots without reading the original source.

A newer local copy cancels unfinished automatic directory preparation so that an old slow tree cannot arrive after the newer copy. Explicit source sends continue independently of clipboard changes. Background transmission uses the submission-owned lifetime when present; history-restore RPC completion does not cancel its queued transmission.

Directory references and snapshots receive the `builtin:folder` classification, separate from `builtin:files`. The desktop shows them with a folder badge, a folder type filter and a folder preview.

## Source application provenance

Desktop captures optional application platform, identifier, display name, attribution and PNG icon.
Engine keeps an immutable metadata snapshot with each content object and history record.
Icons persist inside the record and count toward storage budgets; deleting history also deletes its cached icon.
Adapter IPC, processors, backend views, RPC and peer wire headers preserve this metadata.
Receipt retains the original application, and history restore sends the stored application.
Content hashes exclude metadata, so a focus or icon change alone cannot create history or trigger synchronization.
Native extraction uses the current platform APIs and returns unknown when identity is unavailable.
The [source application contract](../contracts/source-application-contract.md) specifies inference limits, icon bounds, and acceptance.

The built-in peer-session body reader bounds each blocked network body read or write with the 30-second body I/O inactivity budget. The bound resets for the next I/O call and does not cap total transfer duration or idle peer lifetime. A failed or aborted receive ends its session instead of draining an unfinished rejected body. This releases unpublished receive staging when a cancelled sender leaves a stalled stream. See the [backend body-lifetime contract](../contracts/sync-backend-contract.md#built-in-peer-session-body-lifetime).

## Go Action content sharing

Go Actions accept text, image and file history items through an invocation-owned
`ActionSource`. Source parts are streamed to external processes through the
existing binary RPC transport. The Engine retains source content and revokes
readers when the invocation ends. Providers remain independent plugins.
Results remain new text history items; failed uploads create no success item.

Action declarations may select a deadline up to five minutes. The ordinary
default remains ten seconds. Explicit caller cancellation is opt-in and does
not change RequestID deduplication. See the [Action contract](../contracts/clipboard-action-contract.md#go-action-source-content).

## Local audit log

Local audit and performance sampling default to off. The observability service
allocates their shared state only on explicit opt-in. Without a recorder,
plugins skip audit records and activity timing. No audit worker, sampling timer,
process probe or performance cache starts. Reopening an enabled profile resumes
normal retention. Disabling the facility preserves existing files.

When enabled, Engine maintains a local audit catalogue at `audit-catalog.sqlite` and data
segments in `audit-segments/` inside the Engine profile (`internal/audit/`,
`engine/observability.go`, `engine/internal/observability/`).
Business paths
enqueue strictly allowlisted metadata non-blockingly to a single background
writer with bounds for the queue (1,024 events), metadata (2 KiB) and steps
per trace (128). Retention defaults to 30 days. The writer prunes against a
512 MiB disk target by default. Desktop uses the local service default.
The same segment files also hold raw process and plugin performance samples,
process lifecycle points, and GUI-free background intervals. They share the
same retention period, disk target, generation, and oldest-segment eviction.
The Desktop settings let users change retention days. Engine embedders can
override the disk target with `AuditOptions.MaxDiskBytes`. The audit writer
starts a new segment on a new UTC day or when the latest file needs rotation.
Each segment contains complete trace records and their evidence. Late steps
return to the segment that owns the trace. The read path merges segment
results using the public sort keys and cursor.
The audit queue allocates event payloads when operations enter the queue.
Performance history aggregation decodes one row at a time within each cursor
page. It copies entries for chart frames that it keeps after visiting a row.
On macOS, each audit catalogue and segment connection sets SQLite's
`cache_size` to zero. This limits retention of unused database pages across
segments after historical queries. Active pages and uncommitted writes still
use memory. Startup validates and recovers each segment. The catalogue and
newest segment keep their writer connections. Older segments open connections
on demand and release them when idle. Reopened writers use full synchronous
durability for late updates.
The [macOS unicd memory gate](desktop-benchmark.md#macos-unicd-memory-gate)
measures the daemon after repeated reads of retained performance samples.
Write admission reserves capacity for main pages, WAL frames and checkpoint
growth. If the journal cannot be reused safely, audit collection reports a
capacity gap and retries on future activity. The primary clipboard path
continues independently.
Audit records hold weak `history_id` references so deleting or expiring history
preserves audit evidence. Exact lookups by a nonempty history ID use the
partial history index. Overflow, cap hits, or write failures never block primary
clipboard operations and instead mark affected traces incomplete or persist
collection gap windows. On restart, previously persisted in-flight attempts and
steps transition to `unknown` with `incomplete_reason=service_restart`. Audit
data never includes clipboard content, filenames/paths, raw plugin/OS errors,
credentials or provider URLs, and never enters sync, OTLP, PostHog or diagnostic
bundles.

For paired-device receives, the audit writer preserves the observed payload
path and per-path reception evidence in the receive step. The shared chunk
assembler credits the path that first verifies and stages each chunk. A
duplicate chunk adds no audit bytes, count, or duration. Ordinary peer streams
record body bytes and read time. The Desktop timeline and structured export
read the same local evidence.

LAN Direct file receive steps measure the lifecycle from receive admission
through commit. An explicit LAN file offer blocked by global sync or file
policy records a local header-only rejection on its authenticated route.
The rejection has no history ID. An unreachable LAN send records a transport
error in the local target result.

An accepted host application report provides local write evidence. Audit keeps
the application request and result as separate steps. Action invocation and
completion attach to the source trace. Returning a validated host intent
completes the Engine Action step. The intent carries no evidence that the host
executed it. A committed Action result has its own trace with a weak parent
reference. When the plugin contract supplies no proof
of an external effect, audit records the effect as unknown when it could have
occurred. Confirmed local trust and channel mutations and aggregate history
cleanup are system records.

The catalogue owns the retention setting. Users can select 7, 30, or 90 days.
Retention removes a wholly expired segment as a file and prunes a partially
expired segment in bounded batches. The checks include segments containing
only performance data. Disk pressure can evict records before their selected
retention period ends. Clearing the audit generation removes both lifecycle
traces and performance history, including queued writes from the old generation.

Clear advances the generation, removes the old segment registrations and
writes the receipt in one durable catalogue transaction. Pruning and startup
remove unregistered audit segment files. Queued and late results keep the
generation of their operation. Export releases each bounded read before
writing the batch to the client. See the [local audit API](../contracts/local-audit-contract.md#local-audit-log).

Engine keeps a 1,024-point live performance cache in memory. A tracker starts
with Engine, samples at five-second intervals, and stops on close. The audit
writer persists these raw samples and process lifecycle events in the existing
segments so earlier Engine instances remain queryable after `unicd` restarts.
`internal/procmetrics` reads operating-system process counters. The performance
tracker uses a dedicated PID probe: private working set on Windows, physical
footprint on macOS, and PSS on Linux. It does not replace an unavailable value
with another memory metric. Resource telemetry retains its separate platform
footprint probe. Stored performance entries identify their memory basis; older
entries without a matching basis retain CPU data but do not enter memory
statistics. Legacy or unavailable process-memory positions break memory trends
without breaking CPU trends. Processor, Action, and Enricher callbacks add
per-plugin invocation counts and elapsed
time. A historical query aggregates retained readings actually sampled inside
its selected absolute interval for averages and peaks. Carried chart values do
not add another reading. Long charts may reduce their display
to 1,024 time buckets and report their `chart_resolution_ms`. Narrowing the range
shows the raw process exit positions. The reduced display does not change
interval statistics or extend usage across service downtime. An aligned
`chart_gaps` flag marks unobserved positions. The view breaks its line instead
of inventing zero samples during service downtime.
Helper accounts for its native Cue window in the existing Helper sample.
Standalone Cue and Stack processes contribute registration and exit samples
and use the shared five-second sampler while running. They do not start a
resident sampler. A successful unregister or a failed OS probe
sets an exited Desktop role's current usage to zero. The live memory cache is
subject to its per-record capacity; committed audit samples remain available
until retention or the shared disk limit removes them.
The tracker keeps one active and one latest completed in-memory background
summary after the previous GUI PID becomes unreadable to the OS probe. The
audit store retains historical GUI-free intervals, including intervals closed
by `unicd` restart. It does
not infer GUI absence from a missing registration at service startup. These
summaries exclude GUI usage and list standalone Cue and Stack activity separately from
resident process totals. Quick Panel's background averages include zero usage
on valid sampling ticks when the process is absent. Actual Quick Panel
readings determine its peaks and sample counts. The performance tracker keeps
its live cache separate from persistent audit
history. See the
[Engine audit contract](../contracts/local-audit-contract.md#local-audit).
