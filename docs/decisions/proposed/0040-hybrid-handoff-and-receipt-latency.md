# 0040 Hybrid handoff and receipt latency

- Status: Implemented (core `-race` tests passed; real-machine timing acceptance pending)
- Date: 2026-11-29
- Target living docs: [Pipeline architecture](../../architecture/pipeline.md), [hybrid relay contract](../../contracts/hybrid-relay-contract.md), and [observability contract](../../contracts/observability-contract.md).

## Context

P2P is available. The existing policy uses an eligible active Tailcat session when a send begins. When a send starts over Relay, establishing a P2P session can interrupt the active HTTP batch. The current gate checks connection state, negotiated capability, remaining bytes and chunks, and the switch budget. It has no evidence that P2P will deliver the remaining chunks sooner. [Current handoff contract](../../contracts/hybrid-relay-contract.md#51-切换触发条件与-p2p-探测验证0040) · [Sender implementation](../../../engine/internal/delivery/relay_send.go)

On 2026-11-29, a 2,343,997-byte PNG took 26.025 seconds from Mac receive-operation creation to completion. The Mac receive and iPhone send completion timestamps were 2.232 seconds apart. Cloudflare recorded 35 mailbox polls with HTTP 200 and a median Worker processing time of 15 ms. The matched mailbox logs contained no HTTP chunk commit or download authorization. That pattern is consistent with P2P handoff. It leaves the exact chunk timings, the direct or DERP route, and the Relay-only completion time unknown.

The Relay cleanup request for the same receive was canceled after 1.997 seconds. The receiver currently waits for this request before queuing the P2P completion receipt. Section 5.3 already calls for asynchronous Relay cleanup after commit. [Receiver implementation](../../../engine/internal/receive/relay_service.go) · [Hybrid relay contract](../../contracts/hybrid-relay-contract.md)

## Proposed decisions

### Qualify P2P before taking over an active Relay transfer

Keep the active Relay path while qualifying P2P. Keep the existing authorization, capability, size, and switch limits. Connection establishment makes P2P eligible for evaluation.

Allow one bounded probe per target transfer using an existing, still-missing encrypted chunk. Give the probe a short deadline and cap duplicate work at one chunk. Reuse the original transfer ID, envelope, quota reservation, and receiver assembly. Count the probe only when the receiver verifies and records the chunk from P2P first. Abandon it if Relay delivers the chunk first or the transfer finishes. An accepted offer or a successful socket write alone provides insufficient evidence of delivery.

Switch remaining work only when verified progress supports a shorter estimated completion time over P2P. Compare progress at the receiver, accounting for completed and in-flight chunks and the cost of switching. Keep Relay when the evidence is missing, stale, or inconclusive. A terminal Relay failure may still use an authorized P2P path under bounded recovery rules. If P2P fails after a switch, resume Relay from the verified chunk set.

Engine owns the choice. The current handoff offer acknowledgment describes the receiver's state before the probe. The optional negotiated capability `CapRelayChunkAck = "relay_chunk_ack"` and `relay_chunk_ack` frame are now specified in the [hybrid relay contract](../../contracts/hybrid-relay-contract.md#52-wire-v1-能力协商与可选控制帧). Continue over Relay when a peer cannot provide the required evidence for an elective switch.

### Queue the completion receipt before Relay cleanup

After the receiver verifies and commits the content, enqueue the existing P2P `clip_ack(received)` when the session negotiated it. Then attempt Relay cleanup in the existing receive worker with the current bounded timeout. The HTTP cleanup response has no bearing on the receive outcome or receipt eligibility. Keep the existing expiry fallback when cleanup fails.

Receipt semantics stay tied to Engine commit. Preserve the existing discard and failure outcomes and the existing distinction between `relay_stored` and `remote_received`. A receipt confirms successful Engine receive, while the host owns clipboard application. [Receipt stages](../../contracts/sync-backend-contract.md#transfer-progress-reporting-and-remote-receipt-ack-0034)

## Alternatives

- **Switch as soon as P2P connects.** This keeps selection simple. A newly connected path can take longer to deliver data and can interrupt a Relay upload that is making progress.
- **Keep every transfer on its initial route.** This avoids interruption. It also gives up an eligible P2P path that could complete a large transfer sooner.
- **Race both full transfers.** This can shorten some transfers. It doubles payload work in the worst case. A bounded probe gives the sender delivery evidence with limited extra data.
- **Wait for Relay cleanup before reporting completion.** This keeps the current call order. It adds Relay latency after the receiver has completed its work and provides no additional evidence for the P2P receipt.

## Acceptance criteria

- Compare the current handoff, Relay kept through completion, and an established Tailcat session with identical PNG bytes and network conditions. Exercise fast P2P, slow or stalled P2P, a terminal Relay failure, P2P loss after a switch, and a peer without the feedback capability. Verify one history item, the original byte hash, and bounded probe and cleanup work.
- Hold the Relay cleanup response after receive commit. Verify that the sender receives the completion receipt before releasing the HTTP response. Repeat with a timeout and with a failed receive. A failed receive must never emit a successful receipt.
- Measure from iPhone send to the original image being available to paste on the Mac. Record receiver commit and sender completion separately. Aim for at least 95% of comparable sends of this image size to be available within one second on a healthy established path. Report cold connects, Relay-only paths, and background execution separately.
- Record route and phase timings in the end-to-end receipt with the build identity, fixture hash, and repeatable test conditions. Apply the existing diagnostic privacy limits to payloads, addresses, and credentials. [Real-machine timing and verification](../../architecture/real-machine-testing.md) · [Observability contract](../../contracts/observability-contract.md)
