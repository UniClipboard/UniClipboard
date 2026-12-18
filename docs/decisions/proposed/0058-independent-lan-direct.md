# 0058 · Independent LAN Direct and pluggable discovery

- Status: Architecture accepted on 2026-12-17. Independent transport prototyped. Phase 3 acceptance remains open. See the [six-phase plan and acceptance gates](../../exec/0058-independent-lan-direct.md).
- Date: 2026-12-17
- Baseline: [Accepted design of 2026-12-10](0058-tailcat-assisted-lan-direct.md). Its physical WAN and native clipboard checks remain open. The baseline describes the deployed path until replacement. Approval covers the architecture and phase 3 and 4 decisions below. Wire formats, public APIs, defaults and cutover still require contract review.

## Accepted decisions

1. Engine owns LAN Direct independently of Tailcat. It must work from an empty profile without loading a peer plugin.
2. Trust the verified device identity once. Users explicitly authorize each selected transport. Adding LAN to an already trusted key requires permission on both sides without another full device pairing. Never grant LAN implicitly.
3. Reuse an authenticated bidirectional LAN session. Either side may initiate it or send over it. Bound idle retention and release resources on suspension.
4. Keep discovery extensible through a private Engine interface. Start with mDNS/DNS-SD and optional Tailcat hints. Do not introduce a public discovery plugin protocol.

## Phase 3 approval decisions

Accepted on 2026-12-17 for [#3317](https://github.com/UniClipboard/UniClipboard/issues/3317). See the [five implementation steps and acceptance checks](../../exec/0058-independent-lan-direct.md#phase-3--separate-identity-trust-and-transport-permissions).

1. **Reuse verified trust.** For an existing trusted device, prove possession of the stored Engine key on the new LAN connection. Skip the manual fingerprint comparison only when that proof matches the trusted record. A conflicting key fails closed. A revoked device requires a fresh pairing.
2. **Allow an optional Tailcat invitation.** An already authorized session may carry an invitation and expiring endpoint hints for the expected peer. Neither grants access or supplies a trusted certificate. Verify identity and confirm permission over LAN. The same flow must work with Tailcat off or absent. Never start it to add LAN.
3. **Require explicit LAN permission.** Upgrading, enabling LAN globally, receiving an invitation or observing an existing Tailcat binding cannot authorize independent LAN. Preserve the released path until cutover. Show an add action on the existing device. Do not create a duplicate device.
4. **Count one deliberate action on each side.** For a verified existing device, sending an explicit request showing the peer and LAN scope counts as the initiator's approval. The other user must allow that request. Opening settings or discovering a peer grants nothing. No final click is required on the initiator. Both approvals must match the same live request and bilateral authorization. On first pairing both users still compare the fingerprint and explicitly approve the selected paths.

A trusted device can have multiple independently authorized transports. Only the intersection of both users' selections is eligible, subject to each transport's setup and policy. No common selection leaves no usable path. A pause retains approval. Removing a binding requires fresh bilateral authorization to restore it. Removing the entire device revokes all paths.

## Phase 4 discovery decisions

Accepted for [#3318](https://github.com/UniClipboard/UniClipboard/issues/3318). See the [implementation and acceptance plan](../../exec/0058-independent-lan-direct.md#phase-4--add-private-discovery-sources). These choices cover ownership and behavior. They do not approve a wire format, platform permission default, public API or production cutover.

1. **Keep discovery private to LAN.** Put the source interface and observation store under `engine/internal/transport/lan/discovery`. Their output is a short-lived, interface-scoped dial hint. Only LAN transport consumes it. The LAN runtime starts each source, assigns its identity, consumes updates and withdrawals, and cancels it on stop. Sources cannot write device records, authorize bindings, install trusted pins or dispatch content. Keep OS adapters in hosts, identity and consent in the device service, and connection reuse and route selection in phase 5. An optional Tailcat adapter consumes an authorized session without making the discovery core depend on a peer plugin.
2. **Use one model with platform adapters.** Prefer Bonjour on Apple platforms and NsdManager on Android. Evaluate Windows DNS-SD and maintained Go implementations for desktop reuse, including Linux. Select implementations after comparing interface scoping, withdrawals, permission recovery, complete on-wire privacy and idle cost. Use rotating opaque names and minimal version and pairing-window metadata. Review SRV targets and system-generated host names as well as TXT fields. Do not enable an unsafe publisher.
3. **Recognize prior authorization privately.** Advertise anonymously. In a fresh TLS connection, prove a prior LAN relationship before disclosing stable identity outside pairing mode. Evaluate a purpose-separated proof derived from the shared LAN authorization context, bound to fresh challenges, roles and the TLS connection. Review secrecy, linkability, relationship-count leakage, replay, revocation and work limits before selecting the wire format. Recognition only selects a possible trusted key. Require the existing signed identity proof and current bilateral LAN readiness. Never downgrade a failed recognition to first contact.
4. **Merge observations before authentication and identities afterwards.** Coalesce identical interface, generation, IP and port tuples. Keep independent source handles, expiry and expected identity constraints. A conflicting hint cannot relax an identity check. Link verified endpoints to one Engine device. Source loss removes dial eligibility only when the last valid observation disappears. Network change retires affected generations and sockets. Revocation stops the affected authorization immediately. See [lifecycle rules](#permission-and-revocation-lifecycle).

5. **Learn both listeners within one network generation.** In [phase 4](https://github.com/UniClipboard/UniClipboard/issues/3318), exchange authenticated listener ports after identity verification. Each side keeps the port with the peer IP observed on the socket, scoped to the current link and grant. Never use an incoming ephemeral port. A single introduction can support both future dialers. Preserve the private hint across socket closure, transient unreachability and external discovery expiry. Replace it on successful admission. Retire it with the link, a changed grant or failed proof. No periodic refresh, disk storage, background redial or pairing fallback. A new network generation or process requires a fresh introduction. [Phase 5](https://github.com/UniClipboard/UniClipboard/issues/3319) owns send scheduling.

### Pairing with nearby devices

Keep both existing invitation inputs. The six-digit code resolves an invitation through the pairing service. A full ticket carries the invitation directly. QR scanning conveys either input. Neither grants permission. Adding a QR or manual address discovery source is outside phase 4.

For local pairing, both users open a time-limited nearby pairing view. Only show instances accepting first contact. Desktop and Mobile show a temporary numeric label for the local instance and the same digits in the other device's nearby list. Users compare the digits and tap the matching row. Derive the label from the opaque, window-specific instance without adding a stable identifier to the advertisement. Keep real device names private even during pairing. No code entry, ticket, camera, WAN or Tailcat is required.

The label is a display hint only. Never accept it as a six-digit invitation, a lookup key, an identity proof or permission. Bind selection to the live instance. If different instances share a label, prevent ambiguous selection and offer a fresh label by reopening pairing. Retire the old selection on withdrawal, rotation, cancellation or expiry. Generate a fresh instance for each new window.

After selection, prove identity, compare the full fingerprint for a new key, and obtain both users' approval for the selected methods. Cancel or expiry ends first contact. No unsolicited prompt may appear outside the window.

For a known device with cross-network permission only, offer LAN from its device details. Use an authorized invitation when available or select it through nearby pairing. Prove the stored key and ask both sides to add LAN to the same record. A refusal leaves other permissions intact. With LAN already authorized, rediscover automatically without a pairing prompt. Keep provider names out of the user interface.

## Target behavior

Make LAN Direct an Engine-owned peer transport with its own binding. Two fresh installations on one LAN should discover each other, pair, exchange content in both directions, restart and reconnect with no WAN, account, Relay, Tailcat plugin, Tailcat binding or cached introduction. Removing Tailcat should leave the LAN path operational. Keep one device identity, one delivery scheduler and one receive pipeline.

### Limits of the deployed design

At `caa295c47747`, follow a selected directory send with no built-in peer process. This is a source trace, not a runtime result.

1. [Peer backend construction and dispatch](../../../engine/internal/delivery/peer_backend.go) attach `LANCoordinator` only to a built-in peer backend implementing `lan.Bridge`. Without one, `dispatchLAN` returns `CodeUnsupported`. The coordinator also reads the parent instance binding for file policy.
2. [LAN transport construction](../../../engine/internal/transport/lan/transport.go) installs bridge callbacks and allocates candidate state under endpoint exchange. [Tailcat](../../../internal/plugins/tailcat/landirect.go) supplies ordinary clip streams as well as introductions and legacy control.
3. The [current pipeline](../../architecture/pipeline.md#lan-direct) can dial after Tailcat disconnects. Restart loses the introduced pins. A fresh installation has no authenticated source for them.

Adding mDNS to that cache would leave the parent process, trust and stream dependencies intact. Persisting pins would retain the bootstrap dependency and stale runtime credentials. A separate LAN identity would split device approval, ordering and receipts. Instead, reuse the Engine identity and separate discovery, authorization and transport.

## Ownership and discovery

| Owner | Proposed responsibility |
| --- | --- |
| Engine device service | Own the device key, pending requests, fingerprints, trust, binding revisions and revocation. Represent LAN as one stable host-owned binding per device across interfaces and discovery sources. |
| Engine LAN transport | Start independently of peer plugins. Own listeners, local authentication, control, clip streams, file data, queries and shutdown. Use the [shared clip implementation](../../../internal/clipstream/lan_clip.go). Remove the mandatory bridge and legacy session control from this path. |
| Discovery sources | Publish and withdraw expiring endpoint hints. A source cannot create a device, grant access, dispatch content or supply a trusted pin. |
| Engine delivery and receive services | Evaluate policy, schedule one target per device, issue short-lived grants and commit results. Hosts own OS permissions, approval UI, clipboard access and receive destinations. |

Use a private discovery interface with start, stop and a stream of upserts and withdrawals. Each external observation carries a source-local handle, interface and network generation, literal endpoint, expiry and optional expected peer ID and protocol hint. Engine bounds lifetimes, candidate counts, pending handshakes and retries. Ignore stale callbacks. Collapse identical endpoints within an interface generation while retaining each source's expiry. Removing one source leaves other observations intact.

- **mDNS/DNS-SD** browses and advertises a versioned service on eligible interfaces. Use a rotating opaque instance name and minimal protocol metadata. Omit stable device identifiers, device names, tickets, fingerprints and content. Resolve locally. Show unknown instances only in a user-initiated pairing view. A user selection starts identity verification.
- **Tailcat** may carry scoped invitations and contribute hints from an already authorized, negotiated session. Bind its hint to the expected device. Do not start Tailcat for LAN. A WAN disconnect may leave a hint until expiry. Disabling the source or removing its binding withdraws its hints. Neither event invalidates an independently authenticated LAN connection.
- **Recent listeners** are internal to the selected link. They do not require an active browser or an external TTL. A learned port gives the opposite direction a candidate to try. Only a successful authenticated connection establishes reachability.
- Further external sources use the same private interface. No public plugin RPC extension is required. With no source or reachable hint, report LAN unavailable for new connections. Never infer reachability from a device record.

## Pairing and endpoint authentication

1. For first contact, both users open bounded LAN pairing windows. Either selects a discovered instance. Unknown peers may perform only the pairing handshake during that window. Bound pending requests and apply the existing identity limits. A pairing code or ticket, if used, can initiate a request only. LAN pairing requires no rendezvous service.
2. Check both socket endpoints against the current eligible directly connected subnet. Retain private IPv4 and IPv6 ULA restrictions, socket caps and the existing dial budget. Negotiate a distinct versioned LAN protocol over TLS 1.3 with fresh runtime certificates. For first contact, treat the channel as untrusted until identity verification and approval complete.
3. Reuse the [Engine Ed25519 key and derived DeviceID](../../../internal/identity/identity.go). Both peers sign and verify a LAN-specific transcript containing the negotiated version and capabilities, ordered roles and keys, fresh nonces, both certificate digests and a TLS exporter for this connection. Reject self, replay, expiry, key/ID conflict, wrong expected peer or invalid proof. Never replace a stored key from discovery. Do not reuse the existing peer-session transcript unchanged.
4. For a new device, a valid proof creates only a pending request. Both users compare the [pair fingerprint](0039-pairing-fingerprint-visualization.md) once and approve the selected transports together. For a trusted device, verify the stored key and request only the additional LAN permission on each side through device settings. Do not repeat the pairing ceremony. A conflicting key cannot use this flow. Merge simultaneous requests for the same verified key. Rejection, expiry or cancellation invalidates the request and closes the pairing channel. Leave unrelated trust intact.
5. Add a scoped approval operation. Atomically check the fingerprint, pending request, device revision and each selected binding revision. Trust the device if needed and authorize only the explicit selection. Fail stale selections. The [current approval operation](../../../engine/internal/devices/service.go) checks the complete pending set. Keep its all-or-nothing semantics for existing flows and reject bulk approval while LAN is pending. Provide scoped approval for other selected paths too, so neither path can silently authorize the other.
6. On a fresh authenticated connection each side checks the stored key, current local authorization and negotiated capabilities, then exchanges authenticated readiness. Bind readiness to the same durable pairing identifier on both sides. Replacing a LAN authorization requires fresh bilateral permission even when one side retained its old binding. A retained trusted key does not require new identity pairing. One-sided approval cannot open a transfer. Each new connection repeats the proof, including after certificate rotation. Cache verified pins only for the authenticated endpoint generation and certificate lifetime. A listener can verify a paired initiator without a reciprocal discovery entry.

For rediscovery outside the pairing window, use a bounded scan only when the local device has at least one authorized LAN binding. Match opaque instances through a paired-only handshake. Require proof of a prior pairing before disclosing stable identity, and reject unknown instances without creating a pending request. Expire negative results with the observation. Specify the recognition mechanism, privacy properties, work limits and replay tests before approving the wire format. Browsing and reconnecting must work after both peers change addresses and discard all cached hints.

Carry offers, grants, progress, cancellation, result queries and receipts over authenticated LAN control. Bind data credentials to the verified control exchange, transfer ID, roles and expiry. Preserve mutual authentication for each HTTP/2 data connection, including reverse connections. A replacement control connection can query a result but cannot inherit a live grant. Revalidate checkpoints under a new grant before resuming.

## Permission and revocation lifecycle

LAN work requires an active Engine, global sync, LAN enabled, host permission for the operation and an eligible interface. Transfer also requires a trusted device, an authorized and enabled LAN binding, and applicable host and content permissions at both ends. Keep LAN policy independent of Tailcat settings. The current `sync.lan_direct.enabled` default is true. Require explicit opt-in before first LAN advertisement because multicast makes the service visible to nearby devices. Hosts request local network or multicast permission in context. Report denied, restricted and unavailable states separately from an empty discovery result. Do not repeatedly prompt.

| Transition | Required effect |
| --- | --- |
| Multicast alone becomes unavailable | Stop mDNS, release multicast resources and withdraw its observations. Keep separately permitted unicast and other sources eligible. |
| Local network permission lost, sync paused, LAN disabled, suspension or shutdown | Block new work first. Cancel pairing, discovery, timers and transfers. Close listeners, control and data sockets. Clear volatile candidates, pins and grants. Retain durable approvals. Resume only after fresh permission and interface checks, discovery and authentication. |
| Interface or address changes | Advance the affected generation, retire its observations and connections and rediscover. Ignore WAN-only changes. Source TTL expiry alone removes a dial hint. It cannot revoke trust. |
| Binding disabled or removed | Invalidate its authorization generation, stop affected work, evict peer candidates and reject late callbacks. Re-enable requires fresh authentication. Restoring a removed binding requires new explicit permission. Removing LAN leaves separately authorized Tailcat paths intact and vice versa. |
| Device unpaired | Commit the device tombstone and remove every binding. Invalidate all routes, sessions, grants and queued work for the device. Rediscovery cannot restore trust. Require a new pairing request and bilateral approval before reuse. |
| File access withdrawn or direction edited | Stop affected file work on a hard permission loss. Apply ordinary direction edits to new admissions under the existing policy rules. Preserve unrelated streams. |

Serialize revocation with grant issuance and the receive commit barrier. Recheck local binding ID and authorization revision on admission, before each publication, at commit and on result lookup. Reject work from an earlier generation even after reapproval. Revocation cannot undo a committed receive or delete user-owned files. Do not infer remote revocation delivery while offline. Each endpoint enforces its own decision immediately.

## Bidirectional delivery and routing

Either peer can initiate control and send. A→B and B→A are independent operations, including simultaneous sends. Reverse data dialing changes only who opens the socket. It never reverses content direction or grants send permission. Apply sender automatic-send and receiver receive policies independently per content kind. Explicit send retains the existing exception for sender automation rules. It never overrides receiver admission.

1. Resolve hints to a single device only after key verification. Keep multiple addresses as dial alternatives. Build the union of eligible peer targets by DeviceID before queueing. Preserve explicit selection, local-only exclusions and one send sequence per dispatch. Discovery, reconnect and additional bindings must not enqueue duplicate sends.
2. For ordinary text, images and eligible files, attempt authenticated LAN first within the bounded setup budget. On pre-offer unavailability, including a TCP connection refusal, use the existing [per-target route order](../../contracts/hybrid-relay-contract.md#41-逐目标路由判定) for independently eligible P2P direct, Relay and Tailcat compatibility paths. Recheck each path's switches, binding, limits and credentials. Never start another provider just to discover LAN peers. A failed proof, explicit admission rejection, cancellation or revocation ends that attempt without automatic rerouting around the decision.
3. Preserve [0057](0057-tiered-transfer-and-lan-direct.md) limits. Oversized files and directories require explicit named targets and LAN-only control and data. Never send them via DERP, P2P or Relay. Keep the host inbox, manifest validation, BLAKE3 verification, verified resume and progress accounting. Ordinary files retain their ordinary destination.
4. Keep the operation, target, original wire ID, view hash and sequence stable across ordinary route attempts. Deduplicate at receive commit by authenticated sender and existing message identity across routes. Keep file result lookup scoped to the authenticated sender and original transfer ID. After possible commit, query the original result over fresh authenticated LAN control. Never resend blindly. Missing evidence leaves delivery unconfirmed. Only a verified committed receipt establishes `remote_received`. Native clipboard application is a separate observation. Preserve ordering and loop suppression.

### Asymmetric reachability

Track the ability to dial a peer separately from the ability to accept its connection. A successful incoming LAN transfer proves that one direction worked at that time. It does not refresh a Tailcat session or prove that the peer accepts new connections. An active discovery source does not establish either direction.

When an authorized peer has already established a live LAN control stream, allow either side to request a transfer on it after negotiating bidirectional control. The sender still needs a new grant for each body. Keep the sole authenticated connection regardless of initiator. For simultaneous successful dials only, agree on one session using device ordering and a shared connection identifier. Drain in-flight work on the other connection and retain the original transfer identity through handoff. If a second transfer cannot start immediately, serialize it on the existing per-device queue. Do not keep mobile processes awake solely to preserve a stream. Bound the idle lifetime, apply revocation immediately and reauthenticate after reconnection. A live authenticated stream can therefore serve both directions even when one listener is unreachable. If no stream survives, discovery alone cannot repair a refused connection.

Keep failure evidence per direction. Distinguish absent or expired observations, lack of a matching subnet, connection refusal or timeout, authentication, confirmation and admission. Record the initial passive P2P evidence separately from the final delivery route. Do not infer a physical network failure from an expired observation. Compare cold and warm setup time, fallback rate, discovery traffic and background wakeups with Tailcat absent, disabled and enabled.

## Contract changes requiring approval

The following changes require explicit review before implementation. Existing contracts remain authoritative.

| Current reference | Proposed change or retained boundary |
| --- | --- |
| [Identity protocol §§4–6](../../contracts/identity-protocol.md), [device contract](../../contracts/device-contract.md), [identity and trust](../../architecture/identity-and-trust.md) | Specify a LAN transcript, canonical encoding, proof vectors, pairing window and scoped approval transaction. Define the host-owned binding alongside plugin instances. Review the bulk approval restriction and expose scoped actions to SDK, local service and mobile callers. |
| [Engine LAN Direct](../../contracts/engine-contract.md#lan-direct-transfers), [local configuration](../../contracts/local-service-config-contract.md) | Remove built-in backend eligibility and Tailcat introduction requirements. Specify LAN opt-in, binding policy, discovery and permission states, unsupported peers and route errors. Keep addresses and secrets private. |
| [Sync backend control and data](../../contracts/sync-backend-contract.md#lan-direct-control-and-data), [0061](0061-peer-sync-compatibility-version.md) | Specify a distinct LAN negotiation, bidirectional control, readiness, limits, result queries and credential binding. A peer offering only legacy LAN capabilities is unsupported on the independent route. No downgrade to Tailcat control or automatic conversion of trust. Review released peer compatibility and the Engine compatibility version before adoption. |
| [Relay §4.1](../../contracts/hybrid-relay-contract.md#41-逐目标路由判定), [pipeline](../../architecture/pipeline.md#lan-direct), [directory contract](../../contracts/directory-contract.md#lan-direct-preparation-and-receive) | Change target enumeration and fallback eligibility. Retain receipt, staging, quota and commit invariants. Report actual route independently of discovery source. Keep Relay provisioning and reconnect catch-up negotiation outside LAN discovery. |

## Acceptance required for adoption

These end-to-end checks gate the replacement. Phase 1 evidence covers the deployed path only.

| Fixture | Observable pass condition |
| --- | --- |
| Fresh isolated LAN, WAN blocked, Tailcat absent, then disabled | Two empty profiles discover via mDNS, pair and transfer both ways. Restart both with empty volatile caches and changed addresses. Repeat with no external service calls or Tailcat process. |
| Source isolation | With multicast unavailable, use only an authorized Tailcat hint and explicit LAN permission on the existing trusted identity. Disconnect Tailcat before sending. With both sources present, withdraw one, then both. Verify one target, correct expiry and no new dial from stale observations. |
| Approval and authentication | Exercise one-sided approval, mixed pending bindings, stale revisions, code-only entry, rejection, wrong key, expired proof and rotated certificates. Verify zero unauthorized bodies or commits. A valid fresh proof with the approved key survives rotation. |
| Revocation and permissions | Revoke during pairing, transfer and before commit. Replay a late completion after reapproval. Remove each binding separately, then unpair offline. Deny and restore OS access, pause, suspend and change interfaces. Verify stopped resources, no stale grants, no unauthorized publication and independent surviving paths. |
| Two-way content | Send simultaneous text and images, ordinary files, oversized files and directory trees each way. Exercise asymmetric policies, reverse data dialing and interrupted resume. Verify hashes, destinations, one commit per accepted item, one eligible native write, no echo and no automatic oversized send. |
| Asymmetric connectivity | Establish B → A, then stop B from accepting new connections while keeping the verified stream. Send A → B with a new grant. Require a single LAN commit. Close the stream and verify bounded fallback with no false direct result. Repeat with roles reversed and after 5, 29, 31 and 60 seconds idle. |
| Mixed targets and failure | Combine LAN-only, dual-path, legacy and unreachable peers. Drop a receipt after commit and repeat with result lookup unavailable. Verify actual routes, one target per device, no duplicate publication, correct unconfirmed state and zero oversized cross-network bytes. |

Extend the [two-service fixture](../../../e2e/cli/testdata/directory-lan-direct.txtar) with clean profiles, isolated network controls and repeatable commands. Separately verify native Desktop, Android and iOS permission, background and clipboard behavior on authorized devices. Record build IDs, platform, isolation evidence, source and binding states, actual routes, fixture hashes, commit and application counts, receipt outcomes and resource counts after shutdown. Preserve the first failure. Exclude addresses, credentials, tickets and clipboard bodies from all artifacts, logs, errors, events and audit records.
