# 0048 — Multi-Node Official Relay, Cross-Origin Routing, and Quota Leases

- 状态：已归档（2026-12-05）
- 落地：[Hybrid Relay contract](../../contracts/hybrid-relay-contract.md#official-relay-fleet) and [pipeline architecture](../../architecture/pipeline.md)
- Date: 2026-12-05
- Related: [0036](../proposed/0036-hybrid-e2ee-relay-and-p2p-handoff.md), [0042](../proposed/0042-bounded-p2p-relay-hedging.md), [hybrid-relay-contract.md](../../contracts/hybrid-relay-contract.md), [pipeline.md](../../architecture/pipeline.md)

The three repositories implement the fleet and verify it in isolated environments. Production retains the global Cloud-authoritative configuration until operators register and enable new nodes.

## Context

Official Hybrid Relay currently runs on a single global origin (`https://relay.uniclipboard.app`) backed by Cloudflare Workers + Durable Objects + geo-routed R2/COS storage. In earlier local-quota work, `uc-cloud` and `UniClipboard/relay` introduced a single-authority cutover (`mode = "cloud"` → `mode = "relay"`) that projects every active account, credential, and current-month reservation from `uc-cloud` D1 into one authoritative Relay cluster.

Two production findings make a single-authority full-snapshot model unsuitable as the long-term architecture:

1. **Planned multi-node / multi-domain official Relay fleet**: Future deployments will operate multiple independent official Relay nodes under distinct origins (for example `us.relay.uniclipboard.app`, `cn.relay.uniclipboard.app`, and third-party/regional domains such as `xxx.com`) to avoid cross-border proxy detours and reduce uplink latency.
2. **Full-snapshot cutover does not scale across nodes**: Projecting an account's full monthly quota and tens of thousands of historical reservations into one Relay cluster cannot be safely replicated across multiple independent Relay clusters (concurrent usage would multiply over-spend, and adding or replacing a node would require full-fleet migrations).

## Decision

Adopt a **Cloud-as-Ledger, Relay-as-Edge-Lease** multi-node architecture across `uc-cloud`, `UniClipboard/relay`, and `Unic` clients:

### 1. Clear Responsibility Split (`uc-cloud` vs Relay Nodes)

- **`uc-cloud` (Control Plane, Identity, Billing, and Authoritative Ledger)**:
  - Owns user accounts, subscriptions, monthly quota limits, the global usage ledger (D1), device credential (`uc_dc_...`) and manual API key (`uc_ak_...`) issuance and revocation, and the official Relay registry.
- **Official Relay Nodes (Data Plane & Edge Execution)**:
  - Stateless/sharded E2EE transfer staging, 1-RTT edge direct upload (`relay-direct-v1`), presigned Direct-to-S3 multi-chunk upload/download, live mailbox notifications, and local fast-path admission against cached credentials and bounded quota leases.

An administrator registers a node in `uc-cloud` by entering its Relay HTTPS API URL and management key. Cloud authenticates to that API with the management key, assigns a stable `node_id`, and provisions the Cloud URL and a node-specific credential through the registration handshake. Relay uses the node credential to authenticate credential verification, lease acquisition, and settlement requests to Cloud. Cloud advertises the node's public HTTPS origin after registration succeeds and the node is enabled. A new node verifies credentials and obtains leases on demand, so registration requires no historical data migration.

### 2. On-Demand Credential Caching & Quota Leases (Replacing Full-Fleet Projection)

- **On-demand credential verification + short cache**:
  - When a Relay node sees a credential (`uc_dc_...` / `uc_ak_...`) not in its local cache, it verifies it on demand against `uc-cloud` and caches the positive result for a bounded TTL (e.g. 60 s–5 min).
  - Revocations either propagate best-effort to active nodes or expire within the short cache TTL. No full-database credential backfill is required when provisioning a new node.
- **Hard monthly quota and per-node leases**
  - `uc-cloud` atomically reserves each grant from the account's globally available balance. Lease holds and synchronous transfer holds draw from the same balance. The sum of settled usage and outstanding holds cannot exceed the monthly limit at admission.
  - Each lease is bound to `(account_id, node_id, lease_id)` and the authoritative UTC billing month. The initial grant is `min(100 MiB, 20% of the globally available balance)`. It expires after 10 minutes or at the end of the UTC month, whichever comes first.
  - Relay requests a lease in the background when an account becomes active on the node. With a valid cached credential and sufficient active lease balance, Relay durably records the transfer's charge or releasable reservation against the lease without a synchronous Cloud call. At 70% consumption, Relay schedules background settlement and renewal for an active account.
  - Settlement moves actual usage from held to used in the original billing month. Retries preserve the same charge. Cloud releases unused bytes after Relay durably closes the lease and confirms its final usage. Expiry ends local admission against that lease. Existing releasable reservations stay held until their terminal decision. If a node crashes before final settlement, Cloud keeps the unverified bytes held against the original month until it can reconcile them. A new UTC month has its own balance.
- **Synchronous reservation fallback**
  - If a transfer cannot fit in an active lease, Relay requests one synchronous Cloud reservation for the full transfer. Each transfer uses the same `reservation_id` on retry and has exactly one charge across the lease and synchronous paths. Relay resolves any ambiguous local debit before falling back.
  - If Cloud confirms insufficient available quota, return `429`. If Cloud is unavailable and local admission cannot proceed, return retryable `503`. Transfers already admitted can continue under the existing upload and download flow.

### 3. Multi-Origin Client Trust & Receiver-Mailbox Routing

Currently `relayclient.ValidatePeerOrigin` requires exact equality between the local configured `relay_origin` and the peer's advertised `relay_profile.relay_origin`. To allow paired devices on different official nodes (for example, an iPhone on `cn.relay.uniclipboard.app` and a Mac on `us.relay.uniclipboard.app` or `xxx.com`) to sync seamlessly:

1. **Official trusted origin list**:
   - `uc-cloud` session/refresh responses deliver a canonical `trusted_relay_origins` list (strictly `https://`) alongside the recommended local `relay_url`.
   - The list is authenticated by the Cloud session over HTTPS and expires after five minutes. Clients store it in `cloud-session.json` and refresh an expired list before starting a new delivery. When an administrator disables a node, Cloud immediately removes its origin from fresh lists and stops issuing its device credentials and leases.
2. **Receiver chooses its mailbox node**:
   - Each device uses the Cloud-recommended regional node and advertises `(relay_origin, mailbox_id, delivery_token)` in its signed `relay_profile`. On repeated health failures, it falls back to the global origin. It registers the new mailbox before advertising it. The sender applies the new profile to new deliveries, and existing deliveries remain associated with the previous mailbox until consumption or expiry.
   - For planned retirement, drain the node by stopping new deliveries and keeping existing mailbox reads and acknowledgments available until their transfers expire.
3. **Sender routes to the receiver's trusted node**:
   - When sending to a trusted peer in official mode, the sender validates that `peer.relay_origin` is in the current `trusted_relay_origins` list and is HTTPS. It routes the transfer directly to that origin. Cloud issues a device credential bound to that exact origin. The client caches and rotates credentials by origin and sends the matching credential in `X-Unic-Relay-Key`.
   - Use the regional mailbox only when both paired devices advertise multi-origin support. With a legacy peer, the newer device maintains and advertises a mailbox on `https://relay.uniclipboard.app` for that peer. A device with both kinds of peers may serve both mailboxes.
   - Self-hosted mode remains unchanged: explicit `sync.relay.url` / `UNIC_RELAY_URL` continues to require exact origin equality with peers and never trusts official Cloud origins unless explicitly configured.

### 4. Compatibility & Rollout Phases

- **Phase 0 (Current)**: Keep production `uniclipboard-hyper-relay` in `mode = "cloud"` (do not invest in single-authority full-snapshot handoff for 10k+ reservations). Reuse existing `relay-direct-v1` 1-RTT edge streaming and native R2 binding on all nodes.
- **Phase 1 (`uc-cloud` + `relay`)** implements admin registration, node authentication, `POST /api/relay/v2/leases/acquire`, `POST /api/relay/v2/leases/settle`, and local lease admission with synchronous reservation fallback.
- **Phase 2 (`uc-cloud` + Client Engine)** adds the expiring `trusted_relay_origins` list, origin-bound credential caching, official-mode `ValidatePeerOrigin`, origin-keyed `relayclient.Client` pooling, and per-peer legacy compatibility.
- **Phase 3 (Fleet expansion and node selection)** adds regional and custom official nodes, Cloud-recommended selection, global fallback, and planned node draining.

## Alternatives Considered

- **Single authoritative Relay with paginated full-snapshot handoff**: Works only for a single global Relay cluster. Every new regional node would break the single-owner assumption and require re-architecting billing anyway.
- **Synchronous `uc-cloud` call on every transfer**: Already works for multi-node today, but adds ~1.0–1.5 s of synchronous latency to every transfer and couples Relay availability directly to `uc-cloud` D1 latency.
- **Leases with bounded overspend** could return allowance sooner after a node failure. Reserving grants in Cloud preserves the hard monthly cap while settlement is pending.
- **A fleet-wide device credential** would simplify the client cache. Origin-bound credentials preserve the existing credential boundary for regional and third-party domains.
- **An independently signed origin list and a client-side latency race** add separate key management and startup probes. Authenticated Cloud discovery supplies both the trusted origins and the regional recommendation.
