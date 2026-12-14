# 0066 · Engine replacement register

**Historical inventory of the paused design.** The [model](../../../architecture/overview.md#engine-state-ownership)
defines the required outcomes independently of this inventory. Use the
[verification record](0066-engine-verification.md#working-tree-follow-up)
for the replacement and its outstanding acceptance criteria.

## What must disappear

The starting commit is `a6fd2cfac118dd70a95a3b21477d7ff8111d1dc3`.
The paused work has Engine tree `784a1fcc64f854ef9c4d315548f6674b8e1dde52`.
References below describe that tree. Its SDK holds a single `*usecase.Node`.
That object still connects lifecycle, devices, settings, operations, storage,
receive claims, tickets, plugins and Relay. It has 378 methods with pointer
receivers. Its package accounts for 3,380 of 6,363 decisions. Splitting up
the receiver or renaming the package would leave the decisions in place.

### Send

The paused path crosses `usecase/backend.go`, `peersend.go`,
`delivery/attempt.go`, `usecase/send.go` and `delivery/task.go`.
For example, `peerDelivery.finish` resolves the fact and edits failure,
discard or supersession. `dispatchHost.Report` then applies the update to
the public operation's targets. `publishSendLocked` converts the result
again. The ordered target array already has one physical copy. The defect
is divided authority over the meaning and timing of its writes.

| Remove together | Retain or replace | Decision that disappears |
| --- | --- | --- |
| `dispatch`, `dispatchHost`, `submissionDispatch`, `backendReadiness` and the offer/wait/finish relay of calls | Delivery prepares one dispatch containing unique registered targets. Reserve the operation and a body hold only when needed. Submission either publishes that dispatch or abandons it. | No backend decides whether the local commit succeeded. No separate waiter can release a parked send. |
| `plannedPeerSend`, `peerDelivery`, `scheduledPeerSend` and the business half of `peerProcBackend` | A queue slot refers to one target. That record holds intent, immutable view, current attempt and evidence. Each attempt acquires and releases its own connection-bound grant. A queue never stores another mutable target result. | No route-specific priority, retry or final-state mapping. |
| `drop`, `finish`, `Report`, `publishSendLocked`, `sendStatus` and the editable send fields of `opEntry` | Delivery accepts scoped evidence, validates membership and current attempt, resolves state once and returns a read-only change. Derive operation phase and outcome from the sealed set. Retain the final projection when releasing the body. | A route cannot pre-classify an error, clear a receipt or repair a final status. The operation cannot finish independently. |
| The independent winner logic in `hedgeBridge`, `relayContinuation`, `relaySharedBatch` and LAN fallback | Preserve mailbox membership, per-route byte windows and authenticated bitmap facts. Delivery owns the single budget and result per target. Each protocol owns only the retries of its own idempotent requests. | No second path may issue a body, reclassify a success, or cancel another mailbox on the basis of a missing response. |
| `syncMu` and independent completion writes by the outer send path | Delivery supplies the result for each attempted key. Apply it to the latest history projection under History's writer. Preserve unrelated targets. | No summary-driven retry, operation reopening or second writer for the history row. |

**Counterexample for the replacement.** A negotiated peer writes the last
byte and then loses the session. Calling the transport successful on write
would conflict with the missing receipt. Delivery retains `local_written`,
reports failure, and refuses to send another ordinary body. The exact same
write to a legacy peer ends successfully. Only one decision reads the
negotiated receipt requirement. Neither the queue, protocol, SDK nor History
needs its own version of this condition.

### Receive

The paused path carries a `receiveRequest` through `receiveAdmission`,
`receiveTicket` and `receiveClaim`. `usecase/ops.go` connects a discard
callback and a route to a mutable operation. `receive/delivery.go` has
its own install-versus-discard arbitration. `receive_install.go` handles
the durable write and separately publishes the receipt.

| Remove together | Retain or replace | Decision that disappears |
| --- | --- | --- |
| `dedupInflight`, `hedgeReceives`, `catchupState` receive occupancy and each route's private admission owner | Receive indexes an ordinary installation by authenticated source, transfer ID and view. Distinct ordinary views stay separate. For a negotiated shared delivery, check the fixed view before joining. The automatic-text sequence is a secondary index to that record. Persist only successful claims as the protocol requires. | Matching deliveries cannot independently execute processing, reserve slots or install. The same sequence can outlive a wire ID. |
| `receiveAdmission`, `receiveTicket`, `receiveClaim`, `hedgeReceive` and per-path commit objects as separate lifetimes | One installation owns its route memberships, staging reservation, progress and eventual inbox slot. A route holds a reference and may report verified bytes. | A failed path can drop its membership. Only the installation decides that no path can finish. |
| `markReceiveDiscard`, `discardReceive`, a mutable `Operation.Receive` and each independent commit flag | Serialize discard and durable install on that installation. Commit records success before exposing the receipt. Expose progress and disposition by reading the installation. Stop new writes immediately on discard and release staged bytes when writers drain. | No second cancellation flag or late commit can contradict a published result. |
| `relayCoordinator`, `lanCoordinator`, `lanInbox` and `relayAssembly` as business owners | Keep per-channel authentication, active readers, file validation and chunk reconstruction. Return a verified stream or bounded file manifest. Receive authorizes delivery, discard and consumption. | A download, permission to ACK and local persistence cannot be conflated. |
| Independent receipt application flags that can diverge from a live ticket | Keep the receipt in Receive. Join by receipt ID to Clipboard's application result and active ticket. Pin eligibility derives from the live ticket and any outstanding slot reservation. | No independent receipt lock, second automatic high-water mark or synthetic host success. |

**Counterexample for the replacement.** A Relay download finishes with
`persist=false`. The receiver can publish a temporary item and successful
dedup record. The Relay object remains available. Neither a successful
download nor a duplicate lookup proves durable consumption. The ACK
requires the proof created by the installation transaction.

### Remaining common state

| Old authority to retire | Final decision and data retained |
| --- | --- |
| `Engine.node`, `usecase.Node`, its broad mutex, `instance()` as a forwarding path, and mirrored options and types | The public constructor wires only concrete domain handles. A domain receives only its collaborators. Runtime owns admission and a short publication boundary. No SDK-shaped internal surface survives. |
| `opEntry`, `updateOp(func(*Operation))`, mutable public operation copies, and the broad `requestIndex` dependency on private entries | Keep request uniqueness and independent eviction clocks. References identify a result and a typed source record. Devices, Delivery and Receive alone provide their own projections. No generic update function. |
| `preparedSubmission`, `preparedHistory` and `processedContent` as independently completable workflows | Keep immutable prepared values and one local commit. History computes row changes. Content owns the reservation. Submission owns the sole local success/failure result. The inbound workflow never calls it. |
| Independent backend, directory, clipboard and peer eligibility filters | Policy evaluates the same intent, settings revision, binding and part metadata. Route capability checks still belong to their protocol. Content still validates bytes and source validity. |
| `pluginRegistry` and `enrichmentScheduler` on the central receiver, callback access to the whole Engine | Plugins owns installed generations, invocation and provider cancellation. History owns the enrichment queue and validates the subject revision for a derived asset. A plugin cannot grant access or publish a record. |
| Outer audit, performance and trace hooks that re-decide business success | Owners issue redacted immutable outcomes. Observability owns formatting, buffering, retention and export. Events only publishes committed revisions. |

## Reuse decisions

Each row grants reuse only for the named behavior. A file name or a test
fixture is never a reason to retain a private interface. A direct reuse
still requires the corresponding acceptance evidence below. File stems
include build-tag variants and exclude tests.

### Original root and paused usecase

The list covers the union of the original `engine/*.go` implementation and
the paused `engine/internal/usecase/*.go`. A shared stem is assessed for
both. Preserve exported SDK declarations in the root. Delete every file in
`usecase` as its last responsibility is replaced.

| Source stems | Reuse decision |
| --- | --- |
| `engine`, `options`, `state`, `types`, `errors` | Keep public shapes, stable errors and validation constraints. Rebuild construction and read composition. Drop duplicate DTOs, status switches and default injection. |
| `instancedir`, `lock_unix`, `lock_windows` | Keep path checks and platform locking in Runtime. Delete outer lock ownership. |
| `ops`, `submission`, `pipeline`, `restore` | Keep semantic request parameters and the distinctions between actions, captures, existing items and ingress. Replace general mutation and nested prepare/finish flows. |
| `content`, `content_types`, `file_cache`, `original_image`, `image_file_sync` | Reuse byte and format validation, reference handling and conversion. Delete ad hoc accounting and permission decisions made while converting files. |
| `directory`, `directory_prepare`, `directory_view`, `directory_probe`, `directory_probe_e2e` | Retain bounded scanning, manifest validation and test-only probes. Reuse the same content source checks for history and explicit sends. Drop duplicated eligibility checks. |
| `history`, `history_types`, `history_cleanup`, `history_import`, `history_search`, `history_search_types` | Keep validated import, cursor semantics and durable mutations. Replace outer ownership of eviction, part references and query revisions. |
| `history_sync`, `catchup_candidate`, `reconnect_catchup`, `reconnect_catchup_state` | Keep durable sequence and candidate metadata. Delivery selects one dispatch and folds results. Receive owns logical-source dedup. Clipboard owns the checkpoint. Remove a second reconnect workflow. |
| `devices`, `pairing`, `peerauth`, `candidates` | Keep approval proof, ticket handling and identity checks. Devices alone creates, replaces, expires and invalidates offers and bindings. Remove repeated liveness and expiry decisions. |
| `peerproc`, `tailcat_host`, `backend_status`, `channels` | Keep backend wire integration, channel identity and capability discovery. Devices owns grants and channel enablement, revision and removal. Plugins owns provider instances. Never recover authorization from connection display state. |
| `send`, `backend`, `peersend`, `hedge_send`, `pluginbackend` | Reuse frame construction, scoped readers and provider report decoding. Replace the full registration, fallback, completion and release chain above. |
| `peerrecv`, `hedge_receive`, `receive`, `receive_admission`, `receive_delivery`, `receive_install`, `transfer` | Keep bounded frame and original-hash validation, temporary source proof and durable transaction fields. Replace all independent installation and cancellation paths. |
| `relay`, `relay_continuation`, `relay_fleet`, `relay_shared`, `relay_catchup`, `relay_payload` | Reuse signed payloads, membership validation, encryption, route authentication, byte windows and fleet I/O. Delete Relay-owned target resolution, candidate admission and installation. |
| `landirect`, `landirect_clip`, `landirect_control`, `landirect_source`, `landirect_receive`, `landirect_e2e` | Keep endpoint proof, local file openers, result lookup and test controls. Delivery chooses a route. Receive commits any inbound result. Retire LAN-only policy and completion. |
| `clipboard`, `clipboard_apply`, `clipboard_echo` | Preserve host evidence and part reads. Delete the outer ticket and observation orchestration. The Clipboard owner decides capture and application once. |
| `action`, `enrich`, `enrich_types`, `observers` | Retain effect validation, revision-bound enrichment, asset limits and observer isolation. Eliminate action-specific content commits and direct observer writes. |
| `plugins`, `plugin_registry`, `plugin_source`, `plugin_replace`, `plugin_start`, `lua` | Keep capability validation, reader grants, launch and rollback. Replace central registry access with one instance generation per enabled provider. |
| `events`, `diagnostics`, `trace`, `product_events`, `peersend_log` | Reuse subscription semantics, stable signal names and redaction. Remove independent error/outcome classification. |
| `audit`, `audit_evidence`, `audit_management`, `catchup_audit` | Preserve audit schema, correlation, limits and management operations. Only consume final domain evidence. |
| `plugin_perf`, `plugin_perf_background_history_refactor`, `plugin_perf_clock`, `plugin_perf_clock_e2e`, `plugin_perf_history`, `plugin_perf_history_build`, `plugin_perf_persist` | Reuse clock, series, persistence and sampling controls from the bounded diagnostics implementation. Drop central performance ownership. |

### Paused SDK and extracted packages

These are the other production sources in the paused tree. Keep protocol
libraries below Engine, the identity implementation, SQL representation
and cryptographic primitives at their existing boundaries. Do not move
business decisions there to reduce measured Engine complexity.

| Directory relative to `engine` | File stems | Reuse decision |
| --- | --- | --- |
| `.` | `engine`, `options`, `types`, `errors`, `clipboard`, `content`, `devices`, `history`, `hooks_e2e`, `observability`, `plugins`, `transfers` | Keep necessary public signatures, type identity, conversions and tagged hooks. Replace every dependency on `usecase`. No second private SDK. |
| `internal/runtime` | `lifetime`, `lock`, `lock_unix`, `lock_windows` | Retain profile exclusion and drain primitives. Consolidate admission classes and generation checks here. |
| `internal/content` | `blobs`, `cache`, `file_cache`, `file_source`, `staging`, `store`, `types` | Reuse owned storage, bounded reads and stream lifetime. Require one reservation-to-reference conversion and final release across all callers. |
| `internal/content` | `directory`, `directory_readers`, `directory_view`, `formats`, `manifest`, `original_image`, `supported` | Keep format parsing, immutable descriptors, source checks and protocol limits. Keep policy external to the codecs. |
| `internal/history` | `cursor`, `filter`, `index`, `query`, `records`, `retention` | Keep exact paging, search, CAS and candidate ordering. Replace independent byte-credit inference with Content's actual reclaimable amount. |
| `internal/devices` | `authority`, `handshake`, `offers`, `record`, `session` | Retain challenge, replay protection, proof and binding checks. Remove dependence on a caller to decide expiry, revocation or approval. |
| `internal/policy` | `sync` | Retain direction and format predicates. Extend to the full ordered view decision. Remove equivalent checks from target construction and receive paths. |
| `internal/delivery` | `scheduler`, `attempt`, `failure`, `hedge` | Keep queue order, cancellation evidence, timing and authorized recovery constraints. Eliminate separately interpreted retry booleans. Return one next action per target transition. |
| `internal/delivery` | `target`, `task`, `result`, `status`, `summary`, `history_sync` | Keep unique identity, closed registration, terminal immutability and projection rules. Delete caller-owned writable slices, caller-provided terminal states and independently editable aggregate status. |
| `internal/receive` | `delivery`, `inbox`, `relay` | Reuse slot expiry, replay validation and discard ordering. One install state governs route membership and operation progress. No second winner flag. |
| `internal/transport/relay` | `assembly`, `chunks`, `download`, `handoff`, `upload`, `window` | Keep verified chunk I/O, integrity, concurrency and bitmap rules. Report storage and proof independently. No business retry or eligibility. |
| `internal/transport/relay` | `fleet`, `mailbox`, `probe`, `routes`, `scan`, `schedule`, `session` | Keep protocol readiness, fleet sessions, enumeration and polling. Receive decides selection and consumption. Delivery decides fallback. |
| `internal/transport/lan` | `catalog`, `clip`, `control`, `download`, `e2e`, `files`, `listener`, `transport`, `upload` | Preserve authenticated LAN framing, result queries, resumable I/O and tagged controls. Remove any authority to publish history or target state. |
| `internal/clipboard` | `echo`, `fingerprint`, `image`, `observation`, `write` | Reuse comparison, epoch, sequence and token logic. Accept only committed trust-scoped evidence. Own the whole ticket lifecycle here. |
| `internal/submission` | `identity`, `index` | Preserve digest equivalence and two retention lifetimes. Separate passive lookup from the submission result. Remove the generic dependency on `opEntry`. |
| `internal/plugins` | `action_call`, `actions`, `activity`, `execution`, `instance`, `observers`, `processing`, `spec` | Retain declaration checks, serial invocation, patch rollback, observer bounds and drain. Remove provider callbacks that can alter state outside their grant. |
| `internal/plugins` | `enricher`, `enrichment`, `enrichment_result`, `source` | Reuse validation and reader grants. History owns the bounded enrichment queue and persists a derived result only for a current subject. |
| `internal/events` | `stream` | Keep snapshot registration and overflow protocol. Remove duplicate notification queues that carry work. |
| `internal/observability` | `attempt`, `capture`, `catchup`, `content`, `processing`, `target`, `use` | Keep allowlisted evidence and redaction. Disallow business state transitions and authority reads in sinks. |
| `internal/observability` | `perf`, `perf_background`, `perf_chart`, `perf_clock`, `perf_clock_e2e`, `perf_history`, `perf_report`, `perf_time`, `perf_update` | Reuse bounded samples and storage. Preserve billing limits and test clocks. No new remote signal. |
| `internal/fault`, `internal/ids` | `error`, `domain`, `ids` | Keep stable values and opaque keys used by multiple owners. Delete private mirrors used solely to route through the old node. No mutable services. |

## Replacement order and deletion condition

Each row is a reviewable change to the single production path. Migrate the
callers and delete the superseded code in that change. For a file shared by
several rows, delete the completed owner's fields, branches, callbacks and
tests of private wiring immediately. Keep the other owner's unmodified
behavior only until its row. If two rows cannot stand alone, replace them
together. Do not introduce a compatibility shim, a second path, a feature
flag, or a new place to collect the unfinished work.

| Order | Cut and mandatory removal | Evidence required before accepting it |
| --- | --- | --- |
| 1 | Runtime, Events and operation lookup. Unify admission, protect active operations from eviction, and remove general operation mutation and duplicate subscription queues. Keep the SDK wired directly to completed owners. | Startup failure, stop during startup, cancelled shutdown wait, read after stop, late callback after close, event overflow and a snapshot concurrent with publication. |
| 2 | Content and History. Remove competing byte ledgers, private hold counters outside Content, outer retention ordering and duplicate row writers. | Failed durable transaction with a pinned victim, oldest eligible eviction, import replay, stale cursor, retained open reader after delete, exact byte recovery and restart. |
| 3 | Devices and Policy. Delete the prior offer service, connection-based trust guesses, per-caller format filters and automatic-threshold branches. | Expire a replaced code, reject stale approval, unpair mid-transfer, retain local data, compare automatic and explicit selection with disabled backend and a hard limit. |
| 4 | Delivery and transport. Cut all outgoing routes together, including provider callbacks. Delete the entire send chain in this register and its operation mutations. | Mixed routes, concurrent registration, explicit preemption, missing ACK, a new grant on session replacement, sequence allocation failure with preserved local history, uncertain commit, independent mailbox outcomes, monotone progress and one release. |
| 5 | Receive. Switch P2P, LAN, Relay, plugin, reconnect and temporary inputs together. Remove the receive chains and per-route terminal states above. | Simultaneous claims, one-body failure with a surviving route, full inbox, discard on both sides of commit, skipped older Relay objects after restart, manual retrieval and temporary receipt without consumption. |
| 6 | Clipboard and Submission. Delete the second observation position, outer ticket logic, parallel local transactions and action-specific dispatch. | Genuine copy, peer match, token echo, stale write, observation replay, local-only capture, delayed response, history resend and no duplicated processing. |
| 7 | Plugins and Observability. Remove central plugin access, lifecycle repair hooks and sink-owned classifications. Retire the final private SDK and all `usecase` imports. | Enabled, disabled and absent provider, failed replacement, no unauthorized grant, slow observer, failed audit sink, no secret fields or new billing signals. |

For each row, compare public results and effects using the same fixtures on
the starting commit and candidate. Repeat one real rule change against the
new owner. Record production paths touched, changed and unchanged outcomes,
and the eliminated state or decision. A change that still requires editing a
second owner for the same rule fails. A passing import check alone cannot
accept a row. Keep E2E assertions when retiring tests tied to a deleted type.

### Review authority inside each owner

Apply this check to each replacement and repeat it across all production
packages at W8, including code moved outside `engine/`.

1. Start at each mutable record. List the observable outcome, the code that
   commits it and every writer, including timers, callbacks and recovery.
2. Read the list in reverse. For each receiver or group sharing writable
   state, list the outcomes it can decide through fields, closures and
   interfaces. Check them against the [ownership summary](../../../architecture/overview.md#engine-state-ownership).
3. Reject competing writers for one fact, unrestricted Engine access and
   any object that controls unrelated outcomes. For example, Receive can
   commit an installation. Only Clipboard can confirm a successful host
   write. Verify that a failed host write leaves the installed receipt
   intact. Splitting methods across files or receivers sharing the same
   writable state does not resolve a violation.

Record the source locations, removed write paths and unchanged control
outcome. Replace the checker's broad `usecase` allowance with the approved
directed dependencies when production work resumes. Import checks cannot
establish who decides an outcome inside a package.

Use the [verification record](0066-engine-verification.md) for the measured
starting point, the isolated experiment and the unrun acceptance work.
