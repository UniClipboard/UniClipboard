# 0051 — Combined Self-Hosted Relay Deployment and Tailcat Enrollment

- Status: Accepted, implementation in progress
- Date: 2026-12-05
- Related: [0036](0036-hybrid-e2ee-relay-and-p2p-handoff.md), [0042](0042-bounded-p2p-relay-hedging.md), [0048](0048-multi-node-relay-and-quota-lease.md)

## Context

An operator wants to deploy Hyper Hybrid Relay and a Tailcat DERP node together from `UniClipboard/relay`. The [hybrid relay contract](../../contracts/hybrid-relay-contract.md#1-角色与职责边界) gives them independent responsibilities. Hyper stores and delivers encrypted transfers with object storage. DERP helps establish Tailcat connections and forwards encrypted packets while a direct path is unavailable. Both services must remain independently operable.

The existing `sync.derp_map_url` selects the region for a new listener. `internal/tcnet` restores an existing listener's region from its private Tailcat address. The dialer derives its DERP key from the entire target address. Hyper authenticates application devices with Ed25519 and can require an instance access key. Stock `derper` checks an authenticated WireGuard node public key at connection setup through its admission callback. These identities have distinct scopes.

The standalone Go Hyper server sends SSE at `/events`. The current client requires WebSocket and has no SSE fallback. Combined deployment must deliver live and reconnect events to current clients as well as store and retrieve ciphertext successfully. The existing [mailbox event contract](../../contracts/hybrid-relay-contract.md#legacy-sse-compatibility) supplies the WebSocket behavior.

## Proposed Decision

### One deployment entry point

Publish an opt-in combined Docker Compose deployment from `UniClipboard/relay`. Keep separate processes for Hyper, upstream `derper`, and the DERP admission handler. Host discovery and registration on the configured HTTPS origin. Route their HTTP requests to the admission service. DERP and STUN connect directly to the DERP listener. Support the existing Hyper-only install and an independent DERP install. The combined install uses the existing S3-compatible storage settings. It can use the supported local MinIO setup when its public HTTPS endpoint is reachable by clients.

Add WebSocket subscriptions to Go Hyper using the existing authentication, event history and cleanup contracts. Keep the existing SSE route behavior for legacy self-hosted clients. The deployed Worker keeps its existing behavior. The Go server advertises only the transfer capabilities it implements.

For a new single-IP VPS install, give DERP direct TCP `443` for clients on restrictive networks and UDP `3478` for STUN. Serve Hyper and discovery through Caddy on TCP `8443`. Use two DNS names pointing to the VPS. Caddy uses HTTP-01 on TCP `80` and `derper` uses TLS-ALPN-01 on TCP `443`. This layout requires clients to reach TCP `8443` for Hyper. For deployments that require TCP `443` for both services, use a separate public IP or a separate public HTTPS ingress for Hyper. Validate automatic certificate issuance and renewal before declaring the combined profile ready. [Caddy ACME configuration](https://caddyserver.com/docs/caddyfile/directives/tls) · [Upstream DERP deployment guidance](https://github.com/tailscale/tailscale/tree/main/cmd/derper)

### One client configuration

Expose an optional versioned discovery document at `GET /v1/relay/discovery` on the configured self-hosted HTTPS origin. It advertises the same-origin DERP map and registration capability. Keep the document and map free of credentials. Automatic discovery applies after the user opts in to self-hosted DERP. An explicit `sync.derp_map_url` remains the operator override. The client sends the instance access key only to the configured HTTPS origin. It rejects registration redirects and validates discovered URLs before use. Map downloads and DERP handshakes carry no instance access key. Absent discovery preserves Hyper-only mode. An authenticated registration rejection or service outage must remain visible as a DERP setup error.

Require a nonempty instance access key when enrollment is enabled. Use the shared `internal/auth` policy to check the key and verify the Ed25519 device signature over registration and revocation requests. Reuse the existing method, origin, path, body hash, timestamp and nonce signing rules. Carry DERP node public keys in signed request bodies. The admission service stores a bounded, expiring registration keyed by instance, device and node key. It prevents a device from replacing a live registration owned by another device. It checks the exact node key reported by `derper`. Unknown, revoked, or expired registrations fail closed. Bind registrations to the active credential generation so that rotation and revocation block new connections. An accepted connection lasts until it closes. Keep the enrollment service off the packet path.

The Engine enrolls a listener key before starting the listener. It enrolls a target-specific dialing key before starting the first dial to a managed node. Cache valid enrollments, coalesce concurrent requests for the same key, and refresh before expiry. An existing key registration must remain usable during an ordinary reconnect until it expires or is revoked. Pairing and sync authorization stay in the Engine. Enrollment grants use of the relay only. Desktop, iOS, and Android use the same Engine policy.

### Existing paired devices

Apply the selected region immediately to new profiles. Give existing profiles an explicit switch with preflight. Preserve the Engine device identity, device trust, backend permissions, Tailcat listener key, dial key seed and pre-shared key. Keep the old listener usable while preparing the new listener. For a supporting peer, propose a signed endpoint update with a durable increasing generation over the authenticated session. The peer enrolls the candidate dial key and verifies the new listener through an authenticated reverse dial before acknowledging the endpoint change. Publish the endpoint and its generation atomically. A rollback after commit advertises the previous endpoint with a higher generation. An offline or incompatible peer can remain on the old route while it is reachable. If the route is unreachable, an upgraded pair uses a dedicated, expiring recovery ticket after both operators confirm the existing fingerprint. An ordinary settings save must never reset credentials or silently replace a live address.

The first milestone covers persistent device synchronization. Temporary `unic transfer` endpoints generate fresh keys and need separate short-lived registration before using a managed DERP node. Public service enrollment is a separate decision. It requires an account provider, enforceable per-account usage limits, and a way to revoke active connections. Instance access keys cover administrator-controlled self-hosted deployments. Per-connection receive caps and handshake admission alone cannot enforce public account quotas.

## Alternatives Considered

- **Manual public-key registration.** This works for fixed keys. UniClipboard derives a different key for each target address, so a static list requires ongoing operator work and cannot provide one-address setup.
- **Combine both protocols in one server.** This would couple service upgrades and make Hyper a dependency of the Tailcat connection path. The upstream DERP runtime and separate HTTP ingress preserve the service boundary.
- **Use a single HTTP reverse proxy for both data paths.** DERP requires its protocol upgrade inside TLS. A direct DERP listener keeps the upstream path and avoids HTTP upgrade compatibility issues.

## Approved Scope

The maintainer approved implementation of the combined self-hosted scope on 2026-12-05. The affected surfaces are discovery and enrollment in the [hybrid relay contract](../../contracts/hybrid-relay-contract.md), configuration and status in the [local service contract](../../contracts/local-service-contract.md), and the controlled endpoint transition in the [device contract](../../contracts/device-contract.md) and [identity protocol](../../contracts/identity-protocol.md). The acceptance order and failure cases are in the [execution plan](../../exec/0051-self-hosted-relay-tailcat.md).

The maintainer also approved the [dedicated recovery ticket](../../contracts/identity-protocol.md#47-recovery-for-an-unreachable-endpoint) for an already authorized pair.
