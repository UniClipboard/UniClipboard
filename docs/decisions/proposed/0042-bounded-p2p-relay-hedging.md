# 0042 Bounded P2P and Relay hedging

- Status: Phase 1 implemented and verified in local process acceptance. Physical-device and production acceptance remain open. Phase 2 implemented. See the [local process receipt](../../exec/0042-bounded-p2p-relay-hedging.md#phase-2-local-process-acceptance).
- Date: 2026-12-04
- Target living docs: [Pipeline architecture](../../architecture/pipeline.md), [hybrid Relay contract](../../contracts/hybrid-relay-contract.md), [sync backend contract](../../contracts/sync-backend-contract.md), and [observability contract](../../contracts/observability-contract.md).

Implementation amendment on 2026-12-05. The continuation sends through a two-chunk window and switches on receiver progress silence or a transport failure. The initial proposal's one-chunk window and fixed throughput trigger are superseded. An idle-session liveness check and a short cooldown support recovery. See the [current continuation contract](../../contracts/hybrid-relay-contract.md#54-p2p-to-relay-continuation).

The latency follow-up amends the switch. Negotiated, increasing receiver offsets can keep the P2P window active before verification of a full chunk. A genuine stall can start one Relay attempt while the P2P window continues. The authenticated commit receipt settles the delivery, with bounded cleanup tracked separately. [Latency reproduction and acceptance](../../../e2e/ios-sync-latency/README.md)

## Context

The sending Engine selects a route for each target. An eligible active P2P session takes priority at dispatch. Relay starts immediately when there is no eligible active session and Relay admission permits the transfer. A normal P2P send that times out reaches a failed state without starting Relay for that delivery. [Hybrid Relay contract](../../contracts/hybrid-relay-contract.md) · [Sender implementation](../../../engine/internal/delivery/peer_send.go)

A Windows diagnostic export on December 1 recorded send timeouts for text, images, and files. It also recorded Relay heartbeats near capture time. The failure records identify Tailcat and omit the route and receipt stage. They establish the symptom and leave the route and timeout cause unresolved.

[Decision 0040](0040-hybrid-handoff-and-receipt-latency.md) gives an active Relay transfer a bounded P2P probe and supports a return to Relay after a P2P handoff fails. An ordinary P2P transfer starts outside that shared chunk assembly. Supporting an initial P2P transfer that stalls needs an explicit route policy and a shared receive outcome.

## Evidence for the choice

Three experiments used two independent Engine processes on one Mac, real Tailcat over a local DERP, and an isolated reference Relay. The experiments used 83-byte text and a 15,694-byte PNG. The baseline was `8c571f0c22ec6d2cf4c27edc3e21ea7b65876bd4`.

- The first experiment recovered stalls before the P2P header. If P2P already held receive admission, the Relay copy could validate but could not commit. A separate failure showed a sender waiting on the original session after it closed.
- The second experiment allowed both paths to hold bounded receive admissions and resolve one commit. Tests covered simultaneous readiness, a losing path failing validation, and receipt recovery on a successor session. The progress test used preloaded content. The session test used a fixture to trigger receipt replay.
- The third experiment removed both fixture dependencies. The receiver reported consumed PNG bytes and still required the full hash for commit. The sender automatically queried results on the successor session. One text and one PNG delivery recovered their receipt after a real receiver process restart.
- In the third matrix, all three Relay-enabled policies delivered and confirmed 48 of 48 attempts each. On a shared 24 KiB/s uplink, healthy PNG receive P95 was 652 ms for current routing, 1,191 ms for fixed 100 ms hedging, and 651 ms for progress-based hedging. Progress-based hedging sent 118,908 duplicate payload bytes versus 190,240 for fixed hedging across their 48 attempts. It raised PNG receive P95 by 46 ms after a prefix stalled and raised sender terminal P95 by 95 ms when a commit receipt was lost, compared with fixed hedging.
- The third matrix had three attempts per cell. Its P95 and P99 both equal the cell maximum. Charges came from a simulated ledger. The results support the policy choice. Physical-device latency, production billing, and rollout thresholds require separate evidence.

## Proposed decision

Engine owns the policy per target and logical delivery. Use the same policy for automatic sync and explicit sends after their existing eligibility checks. Both routes carry the same target, content snapshot, metadata, and authorization. Apply one absolute deadline and one bounded work budget to the delivery.

### Phase 1 — Short text and small images

| Condition | Proposed routing |
| --- | --- |
| Eligible P2P session, short text | Start P2P and wait for the receiver commit receipt within a bounded lead window. Start eligible Relay when the window expires without a receipt or P2P has a recoverable transport failure. |
| Eligible P2P session, small image | Start P2P. Use advancing, rate-limited receiver byte counts to defer Relay within the absolute deadline. Start eligible Relay after a bounded period without progress or on a recoverable transport failure. Reserve time for Relay within the original deadline. |
| Recent repeated stalls for this target | Immediate bounded hedging is a candidate optimization. Validate its trigger, expiry, and cost before enabling it. |
| No eligible active P2P session | Start eligible Relay immediately and attempt P2P reconnect in the background. |
| Relay unavailable, ineligible, or over budget | Continue eligible P2P under the existing delivery rules. A Relay rejection alone does not terminate P2P. |
| Peer lacks the required capabilities | Use the existing compatible routing and receipt behavior. |

Authenticate progress to the current session and bind it to the admitted delivery. Only advancing offsets within the declared payload size count as progress. A receive-byte count measures consumption. Full content validation and receiver commit remain required for success. Time out missing feedback within the original deadline. Set rollout thresholds from physical-device evidence. The 100 ms experiment lead and the experimental query cadence are lab settings.

Apply an enforced duplicate-byte and concurrency budget. Start with bounded single-representation text and images. Decide the size cutoff and limits before enabling the policy.

### Shared delivery and result rules

Give both routes one delivery identity per target. Bind it to the authenticated sender and immutable content view. Two explicit sends have distinct identities even when they carry the same content. Reject a conflicting view for an existing identity.

Let either route finish validation and claim the single receiver commit even while the other holds a bounded receive admission. Scope each admission and its cleanup to its own route. Commit and the durable result must agree across process restart. A late or concurrent copy may recover the existing result. It must not insert another history row or trigger another automatic clipboard application. Preserve the distinction between Engine commit and host clipboard application.

A verified receiver commit resolves the delivery. Cancel unnecessary work and clean it up outside the receipt path. If Relay only confirms storage, keep the copy available for delivery and retain the existing storage receipt semantics. Distinguish that result from receiver commit. If the sender has no verified result by the deadline, preserve the existing distinction between a known failure and an unconfirmed remote outcome.

On session replacement, allow bounded recovery of the result over the new authenticated session. Bind each query and reply to the original delivery, the active authorized device and its content view. Unknown and pending results cannot confirm delivery. Ignore stale and mismatched replies. Stop query work on cancellation, expiry, or authorization loss. Decide receipt retention, retry backoff, and count and byte limits before implementation.

Keep one operation and one target outcome. Apply cancellation, discard, suspension, and trust revocation to the logical delivery. Handle late writes and commits with bounded, idempotent cleanup and expiry. Release each route's leases and temporary resources after its last consumer exits.

### Phase 2 — Medium and large payload P2P-to-Relay continuation

Phase 1 covers only single `text/plain` (`<= 4 KiB`) and `image/png` (`<= 32 KiB`) representations. To eliminate the gap for medium payloads (such as a 1 MiB file or screenshot) as well as multi-megabyte files, Phase 2 applies to **every** online delivery that is not handled by Phase 1 and whose encrypted payload fits within `effective_relay_max_bytes` (default `25 MiB`), whenever Relay is enabled, a valid `relay_profile` exists, and the active peer session negotiates `CapRelayHandoff`, `CapRelayChunkAck`, and `CapClipAck`. Payloads above `effective_relay_max_bytes` remain on ordinary streaming P2P with zero upfront chunking overhead.

#### Adaptive P2P-first chunking and healthy-path zero-Relay rule

Start eligible deliveries with one `transfer_id`, immutable signed `Envelope`, and shared receiver `TransferAssembly` from chunk 0—**without** calling any Relay HTTP endpoint before continuation triggers:

- **Adaptive chunk size (P2P-first only; offline Relay-first keeps the existing `2 MiB` single-chunk 1-RTT path):**
  - `plainTotal > 2 MiB`: `chunk_size = 1 MiB` (`DefaultChunkSize`), `N = ceil(plainTotal / 1 MiB)`.
  - `256 KiB < plainTotal <= 2 MiB` (e.g., a 1 MiB file): `chunk_size = 256 KiB` (`MinChunkSize`, already admitted by `relaycrypto` and Relay servers), `N = ceil(plainTotal / 256 KiB)` (e.g., four chunks for 1 MiB of plaintext). The plaintext includes the clip header, so a file of exactly 1 MiB has a fifth, short tail chunk. This allows slowness or stall detection after the first `256 KiB` rather than waiting for the whole file.
  - `plainTotal <= 256 KiB` (non-Phase-1 payloads such as small files or non-PNG images): `N = 1`, `chunk_size = plainTotal`, still admitted into `TransferAssembly` so a stall or disconnect can hand off cleanly to Relay with receiver-side deduplication.
- **Verified progress only:** Sender sends `relay_handoff_offer` (with `relay_uploaded_bitmap` all-zeros), waits for `relay_handoff_ack`, and pushes `relay_chunk_data` with at most one in-flight chunk. Only `relay_chunk_ack{status: "recorded", have_bitmap}` counts as verified chunk progress.
- **Zero Relay traffic when P2P succeeds:** While a P2P-started `TransferAssembly` has not been announced on Relay (`relayAnnounced == false`), the receiver MUST NOT poll `ListTransfers` on assembly wait ticks and MUST NOT issue `POST .../ack` or `DELETE` on completion or abort.

#### Stall, disconnect, and sustained low-speed continuation

Stop scheduling new P2P chunks and hand remaining unconfirmed chunks (`!remoteHave[i]`) to Relay when `remaining_chunks > 0` and any of the following triggers:

1. **Disconnect or transport failure** during `relay_handoff_offer`, `relay_chunk_data`, or session loss.
2. **Progress stall:** no new `relay_chunk_ack{status: "recorded"}` advances `remoteHave` for `P2P_CHUNK_STALL_TIMEOUT` (initial default `3s`).
3. **Sustained low speed:** at least one chunk has been confirmed via `relay_chunk_ack{status: "recorded"}`, remaining unconfirmed bytes `>= P2P_SLOW_SWITCH_MIN_REMAINING_BYTES` (`256 KiB`), verified P2P throughput `< P2P_SLOW_SWITCH_MIN_BPS` (`256 KiB/s`), and estimated remaining P2P time `remaining_bytes / verified_bps > P2P_SLOW_SWITCH_MIN_ETA` (`2s`).

At most one in-flight P2P chunk may overlap with Relay upload; the receiver `TransferAssembly` deduplicates chunks idempotently and preserves all previously recorded chunks. If every chunk is already confirmed in `remoteHave` and only the final `clip_ack` is missing, query the delivery result (via `relay_handoff_offer` on a surviving or reconnected session) before planning any Relay work.

#### Mapping to Relay admission, settlement, and fallback

- **Initial rollout (zero Relay server changes):** When continuation triggers, the sender calls the existing `POST /v1/relay/mailboxes/{mailbox_id}/transfers` with the same immutable signed `Envelope`, then uploads and commits **only** the missing chunks (`!remoteHave[i]`). Under this path, Relay admits and deducts `env.total_ciphertext_bytes` at creation under existing account/mailbox limits. Partial-chunk reservation/settlement (charging only the missing subset's committed bytes) is deferred as a backward-compatible server follow-up that keeps the same `Envelope` and `TransferAssembly` identity.
- **Receiver catch-up on partial Relay uploads:** Live WebSocket `transfer_announced` / `chunk_ready` events merge into the existing `TransferAssembly` and download only missing chunks. During `pollPending`, an incomplete `available_bitmap` still does not create a new assembly (§4.5), but if a matching active `TransferAssembly` already exists locally, `pollPending` merges `available_bitmap` into `asm.available` and wakes `runAssembly` so a transient WebSocket blip cannot strand a partial continuation.
- **Route and receipt reporting:** Report `TransportRoute = "hybrid"` when at least one chunk was confirmed via P2P and Relay supplied the remainder, or `"relay"` when zero chunks were confirmed via P2P. If Relay commits all remaining chunks and no P2P `clip_ack` arrives, retain `TargetSent` + `ReceiptStageRelayStored`; if P2P delivers `clip_ack`, upgrade to `ReceiptStageRemoteReceived` (or `TargetDiscarded` / `ReceiptStageRemoteDiscarded`).
- **Relay rejection or unavailability:** If Relay rejects (`429`, `503`, `413`) or is unreachable, keep confirmed receiver chunks intact and attempt bounded P2P recovery within the original delivery deadline. Report the outcome with the applicable route or limit reason.

Validate this P2P-to-Relay direction separately from the existing Relay-to-P2P handoff.

### Compatibility, quota, and rollout

Negotiate the required capabilities before changing on-wire behavior. Keep authentication, encryption, and existing eligibility on both routes.

Phase 1 includes release of unused Relay quota. Reserve the requested ciphertext bytes at creation. Count only ciphertext bytes committed by Relay as usage. Release the remaining reservation on cancellation, receipt cleanup, or expiry. If cancellation wins before Relay commit, release the full reservation. If commit wins, retain the charge for those committed bytes. An object uploaded but never committed consumes temporary storage and remains subject to staging limits. The ledger must resolve retries and concurrent terminal requests once for the transfer and its original quota month.

The existing full-charge create path remains available for compatible transfers. Give the new online hedge a distinct create entry point. An older Relay can safely reject that entry point. The hedge must preserve its quota guarantee if the server is unavailable or does not support reservations. Keep transfer traffic independent of Cloud settlement and report only final committed bytes through the asynchronous ledger. Validate this rule against an isolated production-equivalent ledger before rollout. [Official Relay admission and quota contract](../../contracts/hybrid-relay-contract.md)

Bound extra requests, payload and control bytes, and concurrent work per target and globally. Keep Relay opt-in. Exclude clipboard contents, device addresses, tokens, and credentials from diagnostics. Record route selection, per-route start, receiver progress, receipt recovery, and cleanup with bounded fields. [Observability contract](../../contracts/observability-contract.md)

## Alternatives

- **Race every full payload immediately.** This starts Relay fastest and creates the most duplicate work on healthy P2P. Both uploads can slow down on a shared uplink.
- **Wait for a terminal P2P failure.** This limits duplicate work and retains the P2P timeout delay. A missing receipt still requires safe result recovery.
- **Use a fixed lead window.** This is simple to tune and can start Relay while a healthy transfer is still advancing. The shared-uplink result shows the cost.
- **Use bounded hedging based on receiver progress.** This limits duplicate payload on healthy paths and addresses online stalls. It adds progress and recovery traffic. A stall after real progress can take longer to detect. Bounded delayed attempts follow an established approach to tail latency. [gRPC request hedging](https://grpc.io/docs/guides/request-hedging/)

## Acceptance criteria

- **Phase 1 correctness.** Cover stalls before and after the P2P header, a stall after progress, delayed or missing feedback, simultaneous validation, lost receipts, successor sessions, receiver restart, and legacy peers. Verify one row, the matching content hash, no repeat clipboard application, and bounded cleanup. Exercise Relay rejection, quota exhaustion, user cancellation, receiver discard, and trust revocation.
- **Phase 1 rollout.** Compare current routing, immediate hedging, fixed lead, and receiver-progress hedging on identical fixtures. Run on two physical devices under representative shared uplink and weak-network conditions. Measure mobile resource use where applicable. Agree on tail latency and resource limits before choosing defaults. Verify the agreed accounting rule on an isolated production-equivalent ledger.
- **Phase 2 correctness.** Cover: (a) healthy online P2P for both 1 MiB (`256 KiB` chunks) and multi-megabyte (`1 MiB` chunks) files with zero Relay HTTP requests; (b) P2P stall after verified chunks have landed, asserting Relay uploads only the missing set with at most 1 overlapping in-flight chunk; (c) sustained low-speed P2P on a file near 1 MiB triggering continuation after chunk 0 confirms; (d) stall or disconnect before chunk 0; (e) lost final `clip_ack` after all chunks are confirmed (result recovery without Relay upload); (f) unavailable or quota-exhausted Relay falling back to P2P recovery; (g) over-limit files (`> effective_relay_max_bytes`) staying on ordinary streaming P2P; and (h) receiver WebSocket blip during partial Relay continuation recovered via `pollPending` merge. Verify one history row, exact full-file SHA-256, and bounded cleanup in every case.
- **Evidence for each phase.** Record delivery rate, receiver commit latency, sender confirmation separately, P50/P95/P99 with sample counts, route and feedback bytes, duplicate bytes, and quota deltas. Produce a repeatable end-to-end receipt with build identities, fixture hashes, network conditions, and the observed results. [Real-machine verification](../../architecture/real-machine-testing.md)
