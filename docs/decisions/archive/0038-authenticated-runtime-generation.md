# 0038 Authenticated runtime generation for reconnects

- 状态：已归档（2026-11-29）
- 落地：[Identity protocol](../../contracts/identity-protocol.md#authenticated-runtime-generation), [identity and trust](../../architecture/identity-and-trust.md#automatic-peer-reconnection), [pipeline](../../architecture/pipeline.md).

An authenticated reconnect can reach the live device while its previous session remains half-open. A liveness probe preserves healthy duplicate sessions, but a half-open session consumes the full probe budget before the new session can be selected.

Include a durable, increasing runtime generation in the existing signed handshake. A verified newer generation proves that the same profile started a new runtime under its exclusive directory lock. Keep the probe when generations are equal or unavailable. Negotiate the extension through the identity version list so a v1 peer can still parse the entire Hello and verify the original transcript.

Engine remains the authority for trust, binding approval, and session grants. The built-in session layer and Engine apply the same generation ordering. The generation travels through an in-process authority capability. The external plugin RPC and peer-session wire version remain unchanged.

The [identity protocol](../../contracts/identity-protocol.md#authenticated-runtime-generation) defines the encoding and the [pipeline architecture](../../architecture/pipeline.md) describes the recovery path.
