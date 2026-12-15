# 0066 · Engine state ownership and publication

- 状态：已归档（2026-12-14）
- 落地：[Engine ownership](../../architecture/overview.md#engine-state-ownership), [Pipeline](../../architecture/pipeline.md), [Trust](../../architecture/identity-and-trust.md), [Engine contract](../../contracts/engine-contract.md)
- Closure — the ownership model is in place. The [verification record](../../exec/archive/0066/0066-engine-verification.md#working-tree-follow-up) retains unresolved performance, complexity and external acceptance items. Archival does not certify those targets. The subsequent public contract package decision revises the named-type constraint for selected data types only.
- Scope — one in-process Engine. Keep the public Go types, callable methods, errors, JSON, wire and storage formats, approval, authentication and encryption unchanged.
- Inputs — product requirements, the contracts below and externally observable scenarios. Existing private objects have no standing in this model. The [replacement register](../../exec/archive/0066/0066-engine-replacement.md) evaluates the implementation separately.

## Design decision

Keep local commit, delivery, installation and host application independent.
A committed item may have no dispatch. A dispatch has one target per
destination and any number of permitted attempts. Several routes can supply
one installation. One installation can outlive a failed write to the host.
Only the owners of these four decisions can advance them.

```text
local observation ── Clipboard ──┐
explicit request ────────────────┴─ Submission ── optional History item
                                            └── optional Delivery dispatch
                                                  └─ target ── attempts
inbound stream ── Receive ── installed receipt ── optional Clipboard ticket
                       └── optional History item
```

Delete the need to reconcile a mutable operation with a send, merge route
outcomes with an independent receive, or infer a new command from an event.
The public operation is a view. An attempt has no business outcome of its
own. A history row is never a queue. The SDK has no execution loop.

## What a user can observe

A local copy can enter history while the sender has no route. A later send of
that record can reach one device and fail on another. A receiver can install
the content while the host keeps a newer clipboard. Deleting the history item
can still leave a readable lease. These are four independent questions.

| Question | Authoritative answer | Evidence |
| --- | --- | --- |
| Did this request commit locally? | One retained submission result, possibly with no history or operation ID | [Pipeline §§1–4](../../contracts/pipeline-contract.md), `TestReconnectCatchupPreservesOfflineClipboardE2E` |
| What happened to each destination? | One target per backend, kind and ID within one dispatch, with its own evidence and disposition | [Engine §6](../../contracts/engine-contract.md), `TestLANDirectMixedRoutes`, `TestExplicitSendPreservesRelayCommitE2E` |
| Did the receiver install the content? | The local installation transaction and its deduplication proof | [Relay §4.5](../../contracts/hybrid-relay-contract.md), `TestRelayReceiveBufferE2E`, `TestReconnectCatchupOverlappingRelayE2E` |
| Did the host write it, and can it still read it? | Verified host report for one ticket, and independently a valid lease or open reader | [Engine §§7–8](../../contracts/engine-contract.md), `TestClipboardObservationProcessesE2E`, `TestClipboardEchoE2E` |

A successful send never implies a paste. A lost response never proves failure
before commit. A change notification never authorizes a second attempt.

## Ownership

Each row names the only writer of a fact. An ID is a reference. A read-only
snapshot has a revision or a fixed lifetime. A persisted projection cannot
restart work, grant authority or correct the live record. All names below
identify business responsibilities, independent of file layout.

| Owner | Authoritative facts and keys | Allowed changes and lifetime |
| --- | --- | --- |
| Runtime | Profile lock, lifecycle, active generation, settings revision, admission classes, worker and shutdown completion | Open without network. Start once. Suspend invalidates the generation. Stop drains network work, preserving queries and leases. Close drains reads and callbacks before releasing storage and the lock. A cancelled wait does not cancel shutdown. |
| Policy | The revisioned sync configuration and effective sync decision for intent, source, binding and selected parts | Apply the global and per-backend rules to a binding snapshot supplied by Devices. Return an ordered view or a rejection reason. No caller recomputes it. |
| Devices | Local identity, pairing offer and expiry, candidate request, peer trust, reviewed bindings, session generation, validated capabilities, channel enablement and channel membership revision | Replace a code only after success. Check expiry on use and retire the same offer on timer expiry. Bind approval to fingerprint, device revision and the reviewed binding set. New paths need approval. Revoke locally before draining all affected grants. |
| Plugins | Instance generation, declared capabilities, enabled instances, pipeline order, callback exclusivity and outstanding invocation | Activate, replace or drain an instance. Close partial startup in reverse order. Serialize a processor, observer or action as required. Discard a late response or failed patch. Keep external protocol state with the provider. |
| Operations index | Instance request key, semantic digest, result and operation links, operation capacity and expiry | Bind only after successful admission. Remove a key after both links expire. Indexes hold no content or editable outcome. |
| Submission | Request result, item ID, admitted input hold, captured processing, policy marks and local commit | One result per retained request. Processing ends in committed or failed. Retain only the public result metadata, identifiers, dispositions and redacted errors. Never retain the body for replay. Host cancellation normally detaches a waiter. Opted-in cancellation targets the original work only. |
| Delivery | Dispatch identity, durable source sequence, sole reconnect candidate, target membership, device queues, route choice, retry budget, verified receipts, byte progress, cancellation winner and final summary | One dispatch owns a set of target records. Attempt changes never allocate another target. Closing registration plus all terminal targets ends the dispatch. A retry of a retained history item creates a new dispatch. |
| Receive | Authenticated logical claim, receive operation, staged parts, destination slot, installed receipt, receipt expiry, durable automatic Relay skip set and consumption eligibility | Admit, validate, install or abandon. Only a committed claim can establish a success record. A temporary receipt and a history-backed receipt give different Relay consumption rights. |
| Clipboard | Host capability declarations, observation epoch, latest accepted sequence and replay, baseline, recent peer evidence, active ticket, verified application outcome and automatic high-water mark per device | Accept a baseline or a change. Settle a ticket at most once. A successful read-back advances the baseline. Retire the epoch on suspension and the device watermark on unpair. |
| History | Durable item, origin, pending enrichment, derived annotations, tags, record and query revisions, cursor validity, explicit expiry, retention order, import identity and eligibility of eviction candidates | Mutate records under one writer. Persist the original processed view, independent of target filtering. Remove metadata and surrender its references. A restored send reuses the record. |
| Content | Object, leases, readers, per-holder references, stream slots, staging reservations, managed payloads, pins and physical reclamation | Reserve before accepting bytes. Convert charges exactly once. Take the successor reference before dropping the predecessor. Release owned data only after the final holder leaves. Host files remain host-owned. |
| Transport by protocol | Authenticated connection I/O, framing, chunk integrity, accepted offsets, network responses and protocol deadlines | Report facts scoped to a grant, attempt and content view. Close streams and finish protocol cleanup. A socket, an HTTP response and a verified receipt have different meanings. |
| Events | Instance revision, subscription snapshot boundary, per-reader queue and overflow | Assign revisions at publication. Register with the same snapshot. On overflow emit one resync error and terminate. No task dispatch from events. |
| Observability | Redacted trace, audit, counters, sampling and bounded diagnostic delivery | Record what the owner decided. A sink may fail or lag without changing a commit, receipt, retry, cleanup or authorization. |

### Identity and lifetime

There are two small, bounded indexes with different deadlines. Neither owns
a workflow. They need no service, callback hub or general operation executor.

- **Request identity.** The operations index owns the instance’s request claims. Pairing uses the same collision check with its own opaque parameter digest and operation reference. Only the originator interprets parameters. A semantic mismatch is a conflict. Match before checking a released lease or the active generation. An explicit commit and its legacy method share one claim. Action, automatic text, history send and pairing retain distinct semantics. Keep omitted selections different from an explicitly empty selection. Reserved observation and receive keys cannot be supplied by hosts.
- **Operation retention.** The operations index owns only operation ID allocation, kind, lookup, active capacity and terminal eviction order. A slot points to the one pairing, dispatch or receive record. Its owner supplies the immutable terminal snapshot once. There is no second writable phase, target array, cancellation flag or error. List and get read the same projection. This leaf data structure accepts no transport, storage or plugin dependencies. Submission alone expires its results and releases their links.
- An active operation cannot be evicted. Submission capacity and TTL start from their own completion rules. Evicting a completed operation does not change a retained commit. Evicting a submission does not stop an active transfer. Neither holds the body for replay. Clipboard separately retains the latest accepted observation response for its epoch even after ordinary request eviction.
- Restart retains history, trust, configured settings where persisted, source sequences, authorized reconnect metadata and bounded durable deduplication. It restores no submission, live target, receive slot, clipboard ticket or subscription. Persisted unfinished targets become interrupted. No replay of processing or sends.

### Rules at the seams

| Question | Decision | Inputs another owner may provide |
| --- | --- | --- |
| May a transport use this path? | Devices grants or rejects a generation-bound identity and binding. Policy permits or denies this view. Delivery chooses the eligible path. | Live connection evidence, size, capabilities, current settings and intent. A discovery hint or link display cannot grant authority. |
| Who can edit the body? | A new explicit Action result can create a new item. Captured and received processing can attach metadata and restrictions only. | Plugins returns a validated patch or an effect. An error with `block_sync` leaves a prohibition that subsequent patches cannot remove. |
| Who owns the history sync summary? | Delivery folds the attempted targets with the previously retained targets. History stores the result under its writer. | Delivery supplies per-target results. History supplies the previous record. Neither reconstructs a live job from the stored summary. |
| Can space be reclaimed? | Content computes outstanding charges and actual reclaimable bytes. History alone chooses eligible records. Receive alone chooses eligible inbox victims. | Each holder can relinquish its own reference. An eligible record with a pinned payload can free zero bytes. |
| May a receipt be replaced? | Receive selects an expired or evictable slot. Clipboard supplies the one active ticket's receipt ID. | The pin is derived from the ticket. No independently writable `locked` flag. A prepared slot is hidden from readers. |
| Can a host use an older receipt? | Clipboard decides automatic use from the authenticated sequence, applicable newer receipts, checkpoint and successful automatic writes. | Receive supplies arrival-ordered facts. Manual application retains its normal checks. Receipt admission never depends on automatic applicability. |
| Who controls an upload after a peer wins? | Delivery freezes the target and cancels the losing attempt. Relay transport finishes bounded cleanup. Only the remote authority can confirm accounting. | Relay returns evidence of pre-cancel, settlement or an unknown result. None of these changes the winning receipt. |

## Dependencies and entry points

The SDK constructs typed owners once. A public method validates its public
shape, translates named fields and errors, and enters the named business
operation. A state read copies projections under one read boundary. SDK
assembly owns no rule, task, transaction, timer or mutable domain table.

| Entry | Owner of the whole decision | Other work requested directly |
| --- | --- | --- |
| Observe a local copy | Clipboard | Submit a genuine change. Record a peer match locally where required. Keep token echoes out of processing. |
| Commit, automatic text, Action, send history | Submission | Acquire content, invoke the declared plugin chain when applicable, ask Delivery to prepare accepted targets, publish with History. |
| Start, resume, replace or cancel a target | Delivery | Consult Devices and Policy. Request bounded attempts from P2P, LAN, Relay or a selected provider. Drop the send hold through Content after work drains. |
| Receive a peer, channel or temporary transfer | Receive | Check source authority and policy, reserve content, validate the entire stream, run received processing once, commit with History and publish peer evidence to Clipboard. |
| Apply received content | Receive supplies the eligible item. Clipboard owns the write. | Pin the one ticket at admission. Receive exposes the resulting state through the same receipt. Report the verified result to Clipboard. |
| Apply history and optionally restore sync | Clipboard | Lease the existing item through History. Only a verified successful restore can request a separate existing-item send. |
| Pair, approve, revoke or reconnect | Devices | Bind authenticated sessions and invalidate affected grants. A reconnect offers metadata under the negotiated protocol. Delivery starts a new requested send only after current checks. |

The allowed dependencies below describe decisions. An arrow permits a
narrow request with immutable inputs. It gives no access to the callee's
tables or locks. Owners read the current generation from Runtime and publish
changes through Events. These leaves cannot start business work.

```text
Receive    -> Devices, Policy, Plugins, Content, History, Clipboard
Clipboard  -> Submission, History, Content, Devices, Policy
Submission -> Plugins, Content, History, Delivery
Delivery   -> Devices, Policy, Content, History, selected transport or provider
History    -> Content, Plugins (invoke a declared enricher)
Devices    -> selected protocol or provider (pair, authorize, revoke)
Devices, Submission, Delivery, Receive -> operation index
Plugins, protocol adapters -> scoped readers and protocol libraries
```

- **Settings.** Runtime owns the replacement revision and compares it once. Each domain validates its own slice outside publication. Install the slices together on a matching revision. Compose reads from the installed slices. Keep no second mutable settings object. Devices persists binding rules under their own revision. A policy evaluation reads that binding as data.
- **External channels.** Devices owns the enabled flag, instance binding, CAS revision, auto-apply preference and removal status. A channel has no peer fingerprint or approval grant. Plugins performs provider pairing and keeps credentials private. Devices rechecks channel membership and enablement at admission and before publication. Policy applies current global, backend and representation restrictions. Without remote revocation, removal is local. With that capability, disable first, request leave, delete on success and retain `remove_failed` on failure. The received item records the arrival-time auto-apply preference. A provider acceptance is never a peer ACK.
- **Enrichment.** History queues bounded work after publication or on an explicit request. It passes a scoped read grant to a declared enricher through Plugins. Plugins returns a validated, immutable result. History checks the item and source revision again and writes the local annotation and asset references, or releases unused reservations. A deleted or expired item cannot be revived. The annotation never mutates the original content, its hash or its sync view. Events carries no enrichment job.
- **Revocation.** Devices invalidates the grant and closes its cancellation signal. Its users finish their own work and surrender their grants. A backend must confirm its revocation barrier. Inability to drain requires the specified fail-closed shutdown. Devices never edits a send or receive.
- **Applying a receipt.** Receive supplies eligible receipt evidence and the requested lease under the publication boundary. Clipboard alone opens and closes a ticket. A query joins the receipt to the current ticket and application result by ID. Clipboard never calls Receive. Ending a ticket releases the pin even when the host still holds the lease. Host-confirmed restore dispatch is a separate command.
- **Sending from history.** Delivery reads a retained item and supplies only the attempted target projections to History. The history writer serializes updates to a row. A stale update cannot replace a newer attempt. Neither History nor a subscriber calls Delivery.
- **Protocol traffic.** A receiver accepts a source proof, header and bounded stream. A sender accepts a fixed view, scoped authorization and an attempt identity. It reports progress, authenticated response, possible commit and transport error. It cannot report the SDK target state or decide a fallback.

An inbound transport invokes a protocol-specific receiver supplied at
construction. It cannot import the SDK or write a business record. Only the
owner reads and mutates its private tables. A consumer receives the smallest
immutable input, a scoped resource, or a result. No object contains every
owner except the SDK's construction wiring. No internal package may accept
that wiring, a service locator, or a callback bag representing it.

There is no general `usecase`, `core`, `workflow`, `coordinator` or equivalent
destination for leftover code. A rule belongs to the row whose observable
answer changes. If no row fits, first identify the contract and the new
business fact. Shared mechanisms such as codecs, stable fault values and
the publication lock cannot decide outcomes.

The same boundary applies inside a package. A record may update several
fields together when they express one decision. For example, Delivery
settles a target and derives the dispatch result. It may request a grant
from Devices, but it cannot renew trust or change the binding. A receiver
that can decide both outcomes violates ownership even if each field has
only one writer. Check the authority available through callbacks and
captured references as well as direct field access.

## Publication is a bounded critical section

[Pipeline §7.2](../../contracts/pipeline-contract.md) requires one visibility
boundary. Runtime supplies the synchronization primitive and generation.
Submission writes a local commit. Receive writes an inbound commit. Each
describes its own transaction explicitly. There is no common function with
an origin switch, a list of steps, or hooks that can perform arbitrary work.

1. **Prepare outside the boundary.** Take scoped holds and reserve capacity. Snapshot the input, run plugins and validate files, directory manifests and host sources. Prepare immutable values and bounded publication space before the database write. A backend can offer targets, but no transport can read the body or send it yet.
2. **Serialize with invalidation.** Enter the publication boundary. Recheck the work generation, current permissions and any relevant source or binding revision. Serialize with Stop, suspension, settings replacement, cancellation and revocation. Obtain the history writer only for a durable mutation. Finalize the admission plan without network calls. Use a bounded database wait. Never hold an owner lock while entering the boundary from a callback.
3. **Commit once.** For a durable local change, write the history item, references, evictions and any successfully prepared candidate metadata together. A failed sequence reservation disables only the affected synchronization work as described below. For inbound work, include the success claim and any durable consumption proof in the same transaction as the optional item. An inbound temporary receipt still needs the successful dedup write. A local change without durable mutations commits in memory. A failed transaction leaves the previous receipt and history intact.
4. **Publish before releasing readers.** Install the already prepared records, transfer their holds, finish the request and expose eligible jobs or the received item. Events assigns revisions in the same section. Snapshot and subscription registration use this boundary too. No reader can see a new durable item paired with an uncommitted result. After database success, cancellation cannot undo the result.
5. **Release and run.** Outside the boundary, release unused reservations, wake waiting calls and eligible work, send protocol replies, notify observers and process diagnostic output. Stop and Close wait for actual I/O to exit before reclaiming resources. Notification failure never undoes a commit.

| Competing event | Before commit | After commit |
| --- | --- | --- |
| Stop, suspension or opted-in cancellation | Cancel uncommitted work, release holds and publish failure for an admitted request | Keep the result and history. End unfinished transfers. A verified terminal receipt remains final. |
| Sync disabled or trust revoked | Keep eligible local history. Block dispatch. Reject the affected inbound work before publishing it. | Invalidate affected transfers and grants. Wait for required teardown before reporting revocation success. Never retract a durable peer copy. |
| Inbound policy changed while processing | Re-evaluate once. If the selected view would change, discard without rerunning processors. | Leave the installed result intact. Recheck current permission before application. |
| Disk or slot pressure | Protect active pins and the old slot. Reject before publication if the required bytes or slot cannot be obtained. | A later cleanup pass uses normal retention and actual remaining holds. |
| Crash | Recover only committed storage. Remove orphaned staging data. | Recover durable records and successful claims even if the event never reached a subscriber. Recreate no live operation. |

### Local inputs

[SDK extension](../../contracts/sdk-extension-contract.md), [Action](../../contracts/clipboard-action-contract.md),
[plugins](../../contracts/plugin-contract.md) and [directory](../../contracts/directory-contract.md)
define which inputs may start work.

| Input | Processing and storage | Dispatch identity |
| --- | --- | --- |
| Clipboard change | Clipboard validates epoch, sequence, copy identity and write attribution before admission. Baseline, empty, unchanged and attributed write echoes end here. A recent authenticated peer match takes the local-only capture path with ordinary history policy. | Only a genuine eligible change asks Submission for automatic dispatch. Preserve `preparing` for deferred directory capture. |
| Automatic text | Validate one UTF-8 text input. Capture and persist under normal policy. Do not touch observation state. | Automatic permissions apply. The call cannot select devices or carry private source metadata. |
| Explicit commit or legacy submit | Capture once, retain the result under the same request key and translate the legacy return at the edge. `LocalOnly` requires both selections absent. | A disabled sync path or a failed dispatch can coexist with local success. Only queued work carries an operation ID. |
| Action | Run once against a retained source. A text result creates a new persisted action item and uses captured processing. Effects such as opening a URL return only to the caller. Leave the source unchanged. | Only a content-producing result requests normal explicit dispatch. Failure creates neither content nor a send. |
| Send existing history or restore | Revalidate the source and lease the original record. No new item, processing or explicit replay of a prior result. | Respect the retained sync prohibition. Restore excludes the source device. Explicit history send can select it. Use a fresh source sequence. |
| Reconnect request | Read only the one recorded automatic plain-text candidate. A newer candidate replaces the old one permanently. Expiry or deletion gives an empty offer. Never search backward. The original history transaction records its sequence and authorized bindings, even with no current target. | One authenticated request can dispatch that candidate to one still-authorized binding. Reuse the source sequence with a new transfer ID. Preserve the original operation. |

Policy returns either a selected ordered view or the specific reason for
exclusion. It checks global, backend, binding, type, direction, automatic
threshold and hard transfer limits in one place. Manual intent bypasses only
the automatic restrictions specified by the [device contract](../../contracts/device-contract.md).
A blocked file group cannot become a text send. The original history view is
unchanged. Delivery folds sorted per-backend dispositions once. Any accepted
target yields queued. Otherwise apply the contracted precedence of disabled,
not requested, no backend, failed, no targets and filtered within the
applicable request path. Delivery rechecks at dispatch. Ordinary settings
changes affect later starts. A hard invalidation stops existing work.

### One target across all paths

**Dispatch.** Delivery reserves a durable `send_seq` for peer work before
transport starts. Eligible automatic text needs the sequence before target
admission even when no device is reachable. Failure to reserve it makes
that sync attempt `failed`. Preserve the local commit, create no affected
peer job and store no new candidate without a sequence. Other backends
retain their independent results. Retries and alternate paths preserve the
sequence. An explicit resend or restore allocates a fresh one.

**Target.** The peer queue key is backend instance and device. A target is
keyed by operation, backend, kind and opaque target ID. It fixes intent,
transfer identity and selected view. Sharing ciphertext never shares a
mailbox outcome. An external channel has its own group target and uses the
provider's declared receipt semantics.

**Attempt.** Each peer attempt obtains a new connection-bound grant just
before the first byte. Revalidate the binding, root call, active generation,
effective view and all referenced source versions. Open and retain the
required readers before issuing the header. Reject a stale or mismatched
grant. Revoke it and close its streams when that attempt ends. A replacement
session cannot inherit the old grant. A partial write invalidates the
affected stream. Authenticate any result recovery for the original
delivery identity. See [backend §4](../../contracts/sync-backend-contract.md).

1. **Register.** Reserve each target once. Accept synchronous reports while other registrations are still possible. Seal membership when offers finish. A late registration cannot reopen a finished operation.
2. **Schedule.** Keep one active and one waiting peer send per queue. A newer equal or higher priority send replaces the waiter. An automatic send behind an explicit waiter ends as `superseded`. An explicit send requests preemption of an active automatic send. Settle each target independently.
3. **Choose at start.** Apply the [routing rules](../../contracts/hybrid-relay-contract.md) to fresh evidence. Oversized explicit files use the named-device LAN file path. Ordinary content tries eligible LAN, verified direct P2P, eligible Relay, then a remaining authorized compatibility session when safe. No eligible route at admission creates no fictitious live target. Revalidate a saved Relay profile before creation.
4. **Continue only with proof.** Before a possible commit, an authorized replacement session can resume within budget. Each new attempt must obtain its own valid grant and match the original source. After a LAN body starts, query that same result instead of resending the body. A shared upload groups two to eight eligible offline targets with the same origin and exact ordered view. It has one immutable manifest and distinct mailbox results. Uncertainty permits only the protocol's idempotent request replay or result query. A missing response cannot authorize another full send.
5. **Settle once.** Apply the table below. Publish unthrottled state changes and terminal evidence. Coalesce monotone byte updates at the contracted 200 ms interval. Derive the operation from its target set. Persist only the attempted targets and merge retained peers. Cancel losing work after a winning result. Return the delivery hold only after the last reader exits.

| Evidence | Target consequence | Further work |
| --- | --- | --- |
| Bytes, chunk bitmap, a probe or a staging PUT | Progress or resume evidence only | A verified bitmap controls missing chunks. Consumed bytes can renew inactivity, never the separate verification budget. |
| Local write, no negotiated receipt | Sent with `local_written` | End the legacy attempt. |
| Local write, negotiated receipt outstanding | Sending with local evidence. A disconnect or deadline yields failure with `local_written` retained. | Await or recover only the authorized receipt. Never resend an uncertain ordinary body. |
| Confirmed Relay storage for this mailbox | Sent with `relay_stored` when the route settles on storage | No inference about installation. Preserve other mailboxes' independent outcomes. |
| Verified peer commit, including LAN completion | Sent with `remote_received` | Stop competing work. Publish before detached Relay cleanup. |
| Provider accepts a group or repository write | Expose the backend’s declared acceptance semantics. Do not manufacture a peer receipt. | Keep separate target results for each registered destination. |
| Verified peer discard | Discarded with `remote_discarded`. Attach `limit_exceeded` only for the negotiated size reason. | Terminal. Do not retry a discard. |
| Preemption, user cancellation, or other error wins before a conclusive result | Superseded for preemption, failed with the applicable stable code otherwise | Ignore late target changes. Preserve uncertainty about any already published remote copy. |

Route selection and protocol retries have different scopes. Delivery may
launch the permitted small-message Relay attempt on recoverable failure or
450 ms without receiver progress. For continuation it uses verified ranges,
the two-chunk peer window, the three-second inactivity budget and the
separate 30-second verification budget. Relay decides how to upload the
requested missing chunks. A retry of a protocol request preserves its
identity. A multi-route transfer may share one reservation. A peer result
can finish before the two-second detached cancellation finishes. Only the
Relay authority confirms charges or release. A superseded upload may still
have a durable copy.

An empty registration never produces a successful operation. A peer reject without a discard receipt is a failure. A retryable error permits only a still-authorized action within the remaining budget.

The [backend receipt contract](../../contracts/sync-backend-contract.md)
and [Relay §§4–5](../../contracts/hybrid-relay-contract.md) distinguish a
verified peer result from a durable mailbox write. When permitted attempts
compete, reuse a verified peer result for that delivery before settling for
storage. A terminal target is immutable. All sent gives success, some sent
gives partial, all superseded gives superseded, otherwise the outcome is
failed. A stored history summary has its own projection for skipped backends
and interrupted work. It must never manufacture an additional receipt.

### One inbound installation

1. **Authenticate and claim.** Devices authenticates a peer and current binding. A channel or temporary transfer presents its own scoped source evidence without inventing a trusted device. Receive checks Policy and Content before payload admission. A startup mailbox download waits for active admission before processing.
2. **Identify.** Use authenticated source, transfer ID and view for ordinary claims. An independent duplicate cannot mark the first attempt successful. A negotiated competing route may join the same verified delivery and share its result. Serialize authorized reconnect text by logical source and sequence as well, since its transfer ID differs. Ordinary distinct views remain separate. A conflicting copy of one negotiated competing delivery cannot join or overwrite the original.
3. **Assemble.** One admission holds one reservation. Protocol readers report verified ranges into one assembly. A path failure cannot discard useful bytes on a surviving path. Check the complete original hash before filtering. Received processing only annotates. No received input can enter automatic forwarding.
4. **Install or discard.** Receive alone arbitrates cancellation and installation at publication. A user discard before commit stops writers. Receive releases the reservation after cleanup and requests bounded remote deletion. A repeat discard succeeds. An unknown ID gives `not_found`. A different operation kind gives `invalid_argument`. After installation, discard returns `conflict` and preserves the receipt. A full inbox with every slot pinned rejects admission. Expiry, dismissal and application cannot steal a reserved slot.
5. **Acknowledge.** A temporary commit may publish a receipt and a dedup record. Only proof of the durable payload commit authorizes Relay consumption ACK. Retry that ACK from durable proof after restart without another install. Discard requests rejection and cleanup without a consumption ACK.
6. **Recover.** One Relay slot covers assembly through the commit attempt. Automatic mailbox recovery selects the newest eligible complete transfer across mailboxes by signed creation time, then sender, transfer ID and signature. Record the older unselected transfers durably so later automatic scans also skip them after restart. Keep them on Relay until consumption or expiry. Manual refresh may still claim all eligible complete transfers. Retain the first admission mode. A live transfer may progress before every remote chunk exists. Deferred work can use a yielded idle slot.

For the [peer receive protocol](../../contracts/sync-backend-contract.md),
bind each admission token to its connection, metadata and reservation.
Consume it only once within the protocol deadline. Release an expired
reservation even when no payload arrives. A wire ID cannot authenticate
a later call. For a temporary SDK transfer, Receive owns the private
staging directory and supports exactly one completion or cancellation.
Keep the distinction between a temporary source and a nonpersistent
installation.

### Application and storage

[History §§4–7](../../contracts/history-contract.md) and [Engine §§7–9](../../contracts/engine-contract.md)
give different lifetimes to the record, receipt, read handle and write ticket.

- Clipboard compares automatic observations only with committed evidence from a currently trusted peer. Use the three-second lookback and 500 ms overlap from [Engine §8.1](../../contracts/engine-contract.md). A matching plain projection on exactly one plain-only side is eligible. When both sides include HTML, compare all representations. Keep image, file and unordered batch comparison within Clipboard. Explicit sends, Actions, other automatic sources and a host-confirmed `UserInitiated` observation bypass this peer comparison.
- Clipboard checks the current epoch, sequence, host ability, applicable view and any reconnect checkpoint. Its sole ticket owns the active pin. Attributed observations suppress write echoes. A competing genuine copy invalidates stale success. A verified read-back advances the baseline and, only for automatic use, the device watermark. A failed or deferred write leaves the successful baseline unchanged. Repeating the same report is idempotent. A different report conflicts. No implicit ticket timeout can manufacture a result. Close the ticket independently of the host's obligation to release the lease.
- History owns explicit expiry, deletion and cleanup. Age and count use creation time and commit order for ties. Excluded items do not count toward the limit. An omitted tag list uses defaults. An empty list removes exclusions. Each pass deletes at most 256 items. Count cleanup cannot evict the new item on its own commit. Explicit deadlines remain independent. Reading or restoring never refreshes age.
- Content owns the physical budget, including private cache, history payloads, active staged bytes and retained readers. History supplies committed deltas. Count each payload once. Slot limits are separate. A changed host source fails closed. Never delete a host-owned file. A failed receive cannot silently switch destinations.

## Contract questions that affect implementation

These interpretations keep the observable behavior under review. They do
not authorize a new API, change a wire message or settle ambiguous wording.

| Evidence | Working interpretation | Check before replacement |
| --- | --- | --- |
| [Engine `6.2–6.3](../../contracts/engine-contract.md) describes connected devices and offline skips. [Relay §4.1](../../contracts/hybrid-relay-contract.md) permits offline storage. | An authorized mailbox can supply a route without a live peer session. An offline peer with no eligible route cannot create a send by itself. | Compare `send-skips-offline-target.txtar` with `TestLANDirectMixedRoutes` and `TestExplicitSendPriorityAndRelayCatchupE2E`. Cover profile withdrawal while waiting. |
| [Pipeline §4 and §7.1](../../contracts/pipeline-contract.md) differ on a receive submission. | Keep one internal receive claim and one received-processing pass. No host request key or new public submission is implied by ingress. | Verify public lookup, events and dedup across restart. Resolve any observed difference before cutover. |
| [Pipeline §5](../../contracts/pipeline-contract.md) describes an embedded submission. [Engine §8.1](../../contracts/engine-contract.md) lists the observation fields. | Preserve the actual SDK type and serialized shape in both builds. The commit result and observation replay have different lifetimes. | Compare named fields and real host responses. Adding a field requires separate contract review. |

## Review boundary

Only the [verification record](../../exec/archive/0066/0066-engine-verification.md) reports
measurements. [Device approval](../../contracts/device-contract.md),
[identity](../../contracts/identity-protocol.md), [plugin RPC](../../contracts/plugin-rpc-contract.md),
[image handling](../../contracts/original-image-contract.md), [audit](../../contracts/local-audit-contract.md)
and [observability limits](../../contracts/observability-contract.md) remain
hard constraints. Missing end-to-end evidence is an open item. A private test
that mentions a particular object cannot require its preservation.
