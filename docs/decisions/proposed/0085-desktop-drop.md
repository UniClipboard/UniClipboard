# 0085 Targeted delivery with Desktop Drop

- Status: Accepted, implementation in progress
- Date: 2026-12-31
- Related: [Desktop runtime](../../architecture/desktop-runtime.md), [Quick Panel](../../contracts/desktop-quick-panel-contract.md), [Local submissions](../../contracts/local-service-contract.md), [LAN Direct](../../contracts/engine-clipboard-contract.md#lan-direct-transfers)

## Context and choice

Users can drag a selection from another app to one paired device while keeping their system clipboard intact. New content enters local history through the existing content and transfer pipeline. Resends use the same history item. Explicit targeting rules apply throughout. Never infer content from the clipboard or broadcast before filtering.

Quick Panel normally captures the paste target, loads history, takes keyboard focus and later restores it. Switching pages during a drag could interrupt that gesture. A separate resident process would add idle cost. Reuse the role, single-instance launch and service connection. Dispatch the private command before capture and focus, creating a separate non-activating window on demand. Clipboard and favorites behavior and public CLI arguments stay unchanged.

Each window keeps its injected runtime for its lifetime. Production obtains peers, submits to one target and observes receipts. Demos use isolated data with the same renderer. The radar reads snapshots and emits actions. Cached avatar features expire with the window. The sweep briefly lights each portrait. A paper plane stays in the center. Progress surrounds the target. A check covers its portrait and badge on receipt or relay storage. The footer distinguishes those outcomes.

## Settings and gesture

Settings calls this feature 闪传 in Chinese and Drop in English. The page includes the switch, modifier, duration, instructions and availability. Windows, macOS and X11 enable it by default. Wayland explains the limitation, disables activation and registers no trigger while preserving the preference across sessions. Settings live in `desktop.drop`.

1. Hold the primary mouse button, then hold Alt (Option on macOS) for 500 ms by default. Keyboard-only shortcuts retain their bindings. A mouse-first hold takes priority and each gesture claims at most one action. Reuse Helper's delayed progress ring. Early release, another chord, input loss or a settings change ends the hold.
2. Open the radar with its safe center under the pointer or beside it near a work area edge. Cancel a held activation if neither fits. The user can release the modifier while dragging. Peer identities and positions stay fixed during status updates.
3. Only a native copy drop onto a paired avatar can submit. Blank space, Escape, source cancellation and stale activation send nothing. Reject moves to preserve source files. Mouse release can precede the native callback and cannot synthesize a submission.

## Submission boundary

Keep image files, multiple files and directories as native file lists. Accept raw images and text in the offered representation. Never interpret text or external URLs as local paths. Hover reads no payload and traverses no directories. After drop, the existing pipeline checks paths, sizes and resource limits. Logs, events and errors exclude content, paths, device addresses and raw backend errors.

Submit a snapshot asynchronously with one request ID and one nonempty device ID. Honor history, sync settings, authorization and receive policy. Missing, external, revoked or unpaired targets cannot redirect delivery. Never write the system clipboard or synthesize copy or paste. History retries submit the history ID. Reconcile a lost response by request ID without automatically resubmitting. Closing stops observation. The service continues admitted transfers.

## Radar and receipts

Group bindings by device. Show up to eight peers per page, online first and then by descending recent activity within each group. Arrange five to eight on an ellipse with smaller portraits for seven or eight. Hover over an available side edge for 500 ms to turn a page. Leaving cancels the turn and releasing there sends nothing.

Labels distinguish LAN Direct, direct or relayed P2P, node relay, online with unknown route, offline relay, unreachable and paused. Relay availability cannot guarantee quota. Engine determines admission and actual route. Apply [cross-network limits](../../contracts/local-service-config-contract.md#cross-network-file-and-storage-configuration) and [relay ciphertext and quota limits](../../contracts/hybrid-relay-contract.md). Consider authorized standalone LAN transfer for oversized batches. Unknown sizes remain pending.

Show byte progress for the target, preparation for unknown totals and confirmation pending after upload. Only `remote_received` means delivered. Show `relay_stored` as awaiting pickup, `local_written` as unconfirmed and `remote_discarded` as unaccepted. Explain size, quota, permission, network and missing-file failures in place. Offer another target, reselection or history retry where applicable. For ambiguous results only offer record inspection. Late callbacks cannot replace the next result.

## Idle cost and acceptance

Reuse native events and keep only trigger registrations before first use, after cancellation and after completion. Add no idle sampling, hidden window, peer subscription, resident process or background animation. Release UI, bitmaps, timers and observers on close. A cold Drop-only process exits. Account for existing Quick Panel caches and service transfers separately.

Local gestures are F1. Window and service ordering is F2. The [bounded model](../../../formal/desktop-drop/README.md) checks `DropSingleTarget` for duplicate or redirected submissions, `DropRelease` for stale callbacks and `DropReceipt` for current target confirmation. Pairing, authorization and transport protocols remain unchanged.

X11 relies on XFixes and active XDND. macOS needs input permission. Routes come from the opening snapshot with authorization rechecked on submission. The first version reports service limits without predicting encrypted size. Live refresh, route-specific estimates, native drag tests and idle costs remain open.

Test real source apps on all three supported platforms, cold and warm opens, Alt conflicts, cancellation and folders. Check an unselected peer, the original clipboard, history, receipts and retries. Verify the Wayland notice. Compare processes, memory, threads and wakeups before use, after repeated cancellation and after completion under the same configuration using [Helper idle checks](../../architecture/desktop-benchmark.md#helper-ui-idle-memory-checks). HTML prototypes cannot establish native acceptance.
