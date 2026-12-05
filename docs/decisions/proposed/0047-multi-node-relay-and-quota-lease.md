# 0047 — Multi-Node Official Relay, Cross-Origin Routing, and Quota Leases

- Status: Draft
- Date: 2026-12-05
- Related: [0036](0036-hybrid-e2ee-relay-and-p2p-handoff.md), [0042](0042-bounded-p2p-relay-hedging.md), [hybrid-relay-contract.md](../../contracts/hybrid-relay-contract.md), [pipeline.md](../../architecture/pipeline.md)

## Context

Official Hybrid Relay currently runs on a single global origin (`https://relay.uniclipboard.app`) backed by Cloudflare Workers + Durable Objects + geo-routed R2/COS storage. In earlier local-quota work, `uc-cloud` and `UniClipboard/relay` introduced a single-authority cutover (`mode = "cloud"` → `mode = "relay"`) that projects every active account, credential, and current-month reservation from `uc-cloud` D1 into one authoritative Relay cluster.

Two production findings make a single-authority full-snapshot model unsuitable as the long-term architecture:

1. **Planned multi-node / multi-domain official Relay fleet**: Future deployments will operate multiple independent official Relay nodes under distinct origins (for example `us.relay.uniclipboard.app`, `cn.relay.uniclipboard.app`, and third-party/regional domains such as `xxx.com`) to avoid cross-border proxy detours and reduce uplink latency.
2. **Full-snapshot cutover does not scale across nodes**: Projecting an account's full monthly quota and tens of thousands of historical reservations into one Relay cluster cannot be safely replicated across multiple independent Relay clusters (concurrent usage would multiply over-spend, and adding or replacing a node would require full-fleet migrations).

## Decision

Adopt a **Cloud-as-Ledger, Relay-as-Edge-Lease** multi-node architecture across `uc-cloud`, `UniClipboard/relay`, and `UniClipboard` clients:

### 1. Clear Responsibility Split (`uc-cloud` vs Relay Nodes)

- **`uc-cloud` (Control Plane, Identity, Billing, and Authoritative Ledger)**:
  - Owns user accounts, subscriptions, monthly quota limits, global usage ledger (D1), device credential (`uc_dc_...`) and manual API key (`uc_ak_...`) issuance/revocation, and the signed list of trusted official Relay origins.
  - Never sits synchronously on the hot path of every clipboard transfer once a node holds an active quota lease.
- **Official Relay Nodes (Data Plane & Edge Execution)**:
  - Stateless/sharded E2EE transfer staging, 1-RTT edge direct upload (`relay-direct-v1`), presigned Direct-to-S3 multi-chunk upload/download, live mailbox notifications, and local fast-path admission against cached credentials and bounded quota leases.
  - Adding a new Relay node (e.g. `us.relay.uniclipboard.app` or `xxx.com`) requires zero historical data migration: configure its Cloud verification secret, register its origin in `uc-cloud`, and begin serving traffic immediately.

### 2. On-Demand Credential Caching & Quota Leases (Replacing Full-Fleet Projection)

- **On-demand credential verification + short cache**:
  - When a Relay node sees a credential (`uc_dc_...` / `uc_ak_...`) not in its local cache, it verifies it on demand against `uc-cloud` and caches the positive result for a bounded TTL (e.g. 60 s–5 min).
  - Revocations either propagate best-effort to active nodes or expire within the short cache TTL. No full-database credential backfill is required when provisioning a new node.
- **Per-node bounded quota leases (Bank HQ / Branch model)**:
  - `uc-cloud` remains the sole owner of each account's remaining monthly quota.
  - When an account becomes active on a specific Relay node, that node requests a bounded **quota lease** from `uc-cloud` (e.g. `min(100 MiB, 20% of remaining monthly quota)`, TTL 10 min, keyed by `(account_id, node_id, lease_id)`).
  - Foreground transfers on that node deduct locally from the active lease with **zero synchronous calls to `uc-cloud`**.
  - When a lease crosses a low-water mark (e.g. 70% consumed) or expires, the node asynchronously settles actual consumed bytes back to `uc-cloud`, releases any unused lease remainder, and requests a fresh lease if the account is still active.
  - Worst-case cross-node overspend is strictly bounded to the sum of active leases held by concurrent nodes, and crashed nodes' leases expire automatically without blocking other nodes or global handoffs.

### 3. Multi-Origin Client Trust & Receiver-Mailbox Routing

Currently `relayclient.ValidatePeerOrigin` requires exact equality between the local configured `relay_origin` and the peer's advertised `relay_profile.relay_origin`. To allow paired devices on different official nodes (for example, an iPhone on `cn.relay.uniclipboard.app` and a Mac on `us.relay.uniclipboard.app` or `xxx.com`) to sync seamlessly:

1. **Official trusted origin list**:
   - `uc-cloud` session/refresh responses deliver a canonical `trusted_relay_origins` list (strictly `https://`) alongside the recommended local `relay_url`.
   - Clients persist this list inside `cloud-session.json` (never in user-edited `config.toml`).
2. **Receiver chooses its mailbox node**:
   - Each device connects its own mailbox subscription to its selected/nearest official node and advertises `(relay_origin, mailbox_id, delivery_token)` in its signed `relay_profile`.
3. **Sender routes to the receiver's trusted node**:
   - When sending to a trusted peer in official mode, the sender validates that `peer.relay_origin` is in `trusted_relay_origins` (and strictly `https://`), then uploads directly to `peer.relay_origin` using its official Cloud credential (`X-Unic-Relay-Key`).
   - Self-hosted mode remains unchanged: explicit `sync.relay.url` / `UNIC_RELAY_URL` continues to require exact origin equality with peers and never trusts official Cloud origins unless explicitly configured.

### 4. Compatibility & Rollout Phases

- **Phase 0 (Current)**: Keep production `uniclipboard-hyper-relay` in `mode = "cloud"` (do not invest in single-authority full-snapshot handoff for 10k+ reservations). Reuse existing `relay-direct-v1` 1-RTT edge streaming and native R2 binding on all nodes.
- **Phase 1 (`uc-cloud` + `relay`)**: Implement `POST /api/relay/v2/leases/acquire` and `POST /api/relay/v2/leases/settle` in `uc-cloud`, and per-account lease caching in `UniClipboard/relay` (with transparent fallback to synchronous reservation if leases are unavailable).
- **Phase 2 (`uc-cloud` + Client Engine)**: Expose `trusted_relay_origins` in Cloud session responses, relax official-mode `ValidatePeerOrigin` to allow any origin in `trusted_relay_origins`, and allow per-peer `relayclient.Client` pooling keyed by origin.
- **Phase 3 (Fleet expansion & client selection)**: Add regional/custom official nodes (`us.relay.uniclipboard.app`, `cn.relay.uniclipboard.app`, etc.) with latency-based node selection and automatic fallback.

## Alternatives Considered

- **Single authoritative Relay with paginated full-snapshot handoff**: Works only for a single global Relay cluster. Every new regional node would break the single-owner assumption and require re-architecting billing anyway.
- **Synchronous `uc-cloud` call on every transfer**: Already works for multi-node today, but adds ~1.0–1.5 s of synchronous latency to every transfer and couples Relay availability directly to `uc-cloud` D1 latency.

## Open Questions

- Exact lease sizing curve for Free vs Pro tiers (e.g. minimum lease floor so a 25 MiB transfer never fails due to lease fragmentation when remaining quota is 30 MiB).
- Whether `uc-cloud` should sign `trusted_relay_origins` with an embedded Ed25519 key or rely solely on TLS + authenticated Cloud session refresh.
- How clients pick the best official node on startup (GeoIP hint from `uc-cloud` vs lightweight `/healthz` RTT race).
