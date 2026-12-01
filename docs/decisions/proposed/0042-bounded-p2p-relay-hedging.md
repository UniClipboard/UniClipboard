# 0042 Bounded P2P and Relay hedging

- Status: Phase 1 implemented and verified in local process acceptance. Physical-device and production acceptance remain open. Phase 2 remains proposed.
- Date: 2026-12-01
- Target living docs: [Pipeline architecture](../../architecture/pipeline.md), [hybrid Relay contract](../../contracts/hybrid-relay-contract.md), [sync backend contract](../../contracts/sync-backend-contract.md), and [observability contract](../../contracts/observability-contract.md).

## Context

The sending Engine selects a route for each target. An eligible active P2P session takes priority at dispatch. Relay starts immediately when there is no eligible active session and Relay admission permits the transfer. A normal P2P send that times out reaches a failed state without starting Relay for that delivery. [Hybrid Relay contract](../../contracts/hybrid-relay-contract.md) · [Sender implementation](../../../engine/peersend.go)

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

### Phase 2 — Large-file P2P-to-Relay continuation

Start eligible large-file deliveries with one transfer identity, immutable chunk manifest, and shared receiver assembly from the first P2P chunk. Reuse the verified chunk progress and bounded handoff work from Decision 0040 where applicable. A verified progress record means the receiver checked and recorded that specific chunk. A slow P2P route can continue while verified progress advances.

If P2P stalls or disconnects, stop scheduling new P2P chunks and let eligible Relay send only chunks the receiver has yet to confirm. Preserve recorded chunks. Reconcile in-flight chunks with the receiver bitmap and bound overlap. If no chunks are confirmed, Relay can send the full missing set within admission and resource limits. If every chunk is confirmed and only the final receipt is missing, query the delivery result before planning any further payload work.

If Relay cannot admit the remaining work, recover P2P within the original deadline where possible. Report the outcome with the applicable route or limit reason. Define how the initial P2P manifest and assembly map to Relay admission and settlement before implementing this phase. Validate this direction separately from the existing Relay-to-P2P handoff.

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
- **Phase 2 correctness.** Stall P2P after verified chunks have landed. Assert Relay sends only the missing set, with bounded overlap for in-flight chunks. Cover a stall before any chunk, a lost final receipt, an unavailable Relay, and an over-limit file. Verify one history row, the full file hash, and cleanup.
- **Evidence for each phase.** Record delivery rate, receiver commit latency, sender confirmation separately, P50/P95/P99 with sample counts, route and feedback bytes, duplicate bytes, and quota deltas. Produce a repeatable end-to-end receipt with build identities, fixture hashes, network conditions, and the observed results. [Real-machine verification](../../architecture/real-machine-testing.md)
