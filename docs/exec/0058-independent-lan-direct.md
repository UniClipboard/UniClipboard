# 0058 · Independent LAN Direct delivery plan

[Accepted architecture](../decisions/proposed/0058-independent-lan-direct.md) · [Deployed baseline](0058-tailcat-assisted-lan-direct.md)

Deliver in order. Each phase depends on the preceding gate. Keep the working path available until its replacement passes the same end-to-end checks. Use isolated fixtures for unfinished paths. Do not ship a parallel trust store, migration for unreleased data or a temporary public switch. Phase 1 has baseline evidence. Phase 2 has an isolated transport prototype. Phases 3–6 are planned.

## Evidence and change control

Before each change, list failure cases and record the source revision, build identities, workload, platform, permission state and network isolation. For each gate, publish a replay command, sanitized route timeline, per-direction receipt and commit counts, fixture checksums and first failures with their resolution. Never export addresses, credentials, tickets or clipboard contents. Mark skipped cases open. Keep simulated faults distinct from native failures.

Compare cold and warm setup, verified delivery latency, fallback counts, idle wakeups, network bytes and open resources against the same workload before the change. Run the affected benchmarks, Engine architecture checks and documentation checks. Explain regressions before advancing. Obtain approval for the affected [contract changes](../decisions/proposed/0058-independent-lan-direct.md#contract-changes-requiring-approval) before changing public behavior. Update live docs with each implementation. The architecture decisions do not approve a new wire format, permission default or route timeout.

## Phase 1 — Establish route evidence

**Work.** Instrument ordinary selection in `engine/internal/delivery`, `internal/landirect` and `internal/tcnet`. Use the same passive P2P snapshot as routing. Extend the existing local log allowlist. Preserve routing, retries and remote telemetry. Capture both healthy and asymmetric runs.

**Acceptance**

- [ ] Distinguish LAN eligibility, candidate, subnet, TCP, TLS, confirmation and attachment outcomes. Retain elapsed time and initial P2P path and detail across fallback. Verify that no extra dial or remote event occurs.
- [ ] Run the existing LAN transport, policy matrix and Relay diagnostic E2E tests. On isolated Mac and Android Engines verify six healthy LAN receipts and six history items per peer.
- [ ] Enable a test Relay. Verify two healthy directions, then close only Android's test listener. Send from Mac, reverse after 27 seconds and send from Mac again after 11 seconds. Verify the observed refusal and working reverse path. Explain the selected route from the actual P2P snapshot. Never derive staleness from the delay alone.
- [ ] Provide a replayable sanitized fixture and a separate incident note. Track any unexplained installed-build failure separately from the injected case.

**Baseline evidence.** The physical control saw direct P2P after refusal, then reverse LAN, then stale P2P and Relay. The two-process Mac control retained direct P2P. The installed sender selected Relay in about 28 ms versus roughly one second for the injected refusal. The historical listener state and Relay HTTP 502 cause remain unknown. The Android shell fixture did not exercise the installed app lifecycle or Retry UI.

## Phase 2 — Run the transport without Tailcat

**Work.** Separate LAN startup and shutdown from `peer_backend.go`. Move clip framing dependencies out of the Tailcat backend using `internal/clipstream/lan_clip.go`. Reuse `internal/landirect` sockets, deadlines and the receive pipeline. Use fixture-provided endpoints and explicitly authorized test identities. Validate a two-way stream prototype before choosing a maintained multiplexer or existing framing. Review protocol limits and compatibility first.

**Acceptance**

- [x] Block WAN and Relay. Run with Tailcat absent and again with it disabled. Confirm zero Tailcat startup, introduction or external service requests.
- [x] With fixed local hints, send distinct text in each direction through one authenticated connection. Require one committed item and one matching receipt per send. Verify both choices of initiator.
- [x] Reject wrong identity, off-subnet hints and unauthorized requests before body admission. Verify zero commits. Cancel mid-stream and repeat start/stop. Return listeners, streams and workers to baseline.
- [x] Compare setup cost and concurrent text delivery during a large body. Record the framing decision, cancellation behavior and resource limits. Keep fixture-only provisioning out of public APIs.
- [x] Limit the independent runtime to listener, trust, clip exchange and worker state. Exercise generation cancellation and explicit stop without a backend or file host.
- [x] Bind framing once from the authenticated endpoint protocol. Reject mixed ALPN and verify the released clipboard path separately.
- [x] Preserve bounded route, dial and bind reasons. Verify negative paths without logging peer details or issuing diagnostic dials.

**Acceptance evidence.** [Issue #3316](https://github.com/UniClipboard/UniClipboard/issues/3316) tracks the replay kit and measurements for [PR #3322](https://github.com/UniClipboard/UniClipboard/pull/3322). On macOS arm64, the race builds without Tailcat and with Tailcat disabled each completed 30 sessions across both initiators. Every session produced five matching text receipts and SQLite commits, one denial before a body read and one cancellation. Active streams, sockets and workers returned to baseline. The process observer counted exactly the four expected local connection attempts per session and no denied attempts or datagram sends. A separate blocked-network control detected one denied attempt. These results cover the isolated transport and the released CLI regression. Native application and automatic pairing are outside this phase.

**Protocol review and replay.** The released control path consumes one socket per clip. The sender owns its receipt reader and closes the stream on cancellation. Reusing that reader for two simultaneous offers would race receipt and body reads. HTTP/2 request streams in the current file client originate on the client side. The isolated prototype uses smux v1.5.63 protocol 2 to give each side independent streams over a single pinned TLS 1.3 connection. Each stream carries the existing validated header and 64 KiB body frames. An ID-matched readiness response precedes body transmission. The ordinary final acknowledgement still follows commit. The separate experimental ALPN prevents negotiation with released control peers. This experiment grants no rollout approval.

Keepalives are off. The existing endpoint limits are 32 accepted and 16 dialed sockets. The transport admits 16 active exchanges. Each multiplexed session has a 4 MiB receive budget and a 256 KiB stream window. The receiver pauses an 8 MiB transfer after consuming 1 MiB. The fixture verifies two concurrent 1 KiB text receipts, cancels the paused transfer, then checks another commit over the same session. Each test direction uses a fresh pair of SQLite databases. The fixture supplies the receive policy and calls the shared framing and history commit paths. Native application, discovery, durable identity proofs and the production scheduler remain outside this check.

On macOS with an active private interface, run the following from the repository root. The sandbox permits TCP to this host only. The first build excludes the Tailcat plugin. The second loads it as disabled through the Engine plugin manager. Keep the logs with the source revision and binary hashes.

```sh
set -eu
out=$(mktemp -d)
export UNIC_LAN_E2E=1
policy='(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote tcp "localhost:*"))'
go test -race -c -tags sqlite_fts5 -o "$out/absent" ./engine/internal/transport/lan
go test -race -c -tags sqlite_fts5,unic_e2e -o "$out/disabled" ./engine/internal/transport/lan
sandbox-exec -p "$policy" "$out/absent" -test.run '^TestIndependentLAN$' -test.v -test.count=3 -test.timeout=60s > "$out/absent.log"
sandbox-exec -p "$policy" "$out/disabled" -test.run '^TestIndependentLANDisabled$' -test.v -test.count=3 -test.timeout=60s > "$out/disabled.log"
sandbox-exec -p "$policy" "$out/absent" -test.run '^TestIndependentLANRevocation$' -test.v -test.count=3 -test.timeout=60s > "$out/revocation.log"
git rev-parse HEAD > "$out/base"
(cd "$out" && shasum -a 256 absent disabled *.log base > SHA256SUMS && shasum -a 256 -c SHA256SUMS)
```

For the legacy protocol control, run `UNIC_E2E=1 UNIC_LAN_E2E=1 go test -count=1 -timeout 240s ./e2e/cli -run '^TestLANDirectClipboardCutover$' -v` outside the fixture sandbox. The independent test makes four local TCP attempts per initiator (wrong pin, mixed ALPN, released control and multiplexed session). The revocation test makes one separate attempt per repetition. It withdraws trust between route selection and binding. Cancellation of the listener context exercises the same cleanup path as certificate expiry without waiting for the certificate lifetime.

## Phase 3 — Separate identity trust and transport permissions

**Work.** Extend the existing device service and durable binding revisions. Specify signed connection proofs, readiness, scoped approval and revocation with the identity, device and SDK contracts. Expose the same selection through host and service flows. Use explicit hints until discovery lands.

**Acceptance**

- [ ] Pair two fresh offline profiles. Require bilateral fingerprint approval and grant only selected transports. A code, one-sided approval, expired request or stale revision delivers zero bodies.
- [ ] Add LAN to an existing trusted device without repeating identity pairing. Require both permissions, one device row and unchanged unrelated authorizations. Reject substituted keys, replay and silent grants.
- [ ] Restart both peers and rotate runtime certificates. Verify fresh proof under the durable key without reapproval. Remove either binding independently and exercise the surviving path.
- [ ] Revoke before commit and reject late results even after reapproval. Unpair offline and verify that discovery cannot restore trust. Retain sanitized approval and commit transitions.

## Phase 4 — Add private discovery sources

**Work.** Implement expiring upserts and withdrawals for mDNS/DNS-SD and optional Tailcat hints. Keep OS network permissions in hosts. Merge observations per interface generation and link devices only after proof. Review paired-only rediscovery privacy and bounded work before enabling advertisement. Manual entry and QR are optional future sources.

**Acceptance**

- [ ] With WAN blocked and no Tailcat, discover, pair and send both ways using only mDNS. Restart both peers, change both addresses and clear volatile caches. Reconnect without user pairing.
- [ ] Disable multicast and use an authorized Tailcat hint. Disconnect Tailcat after LAN authentication. Verify LAN delivery. With both sources present require one target and one commit.
- [ ] Withdraw sources independently. Retire expired hints and old interface callbacks. Preserve a healthy session after hint expiry. With no session or hints, attempt no stale dial.
- [ ] Deny and restore permissions, suspend and switch networks. Verify bounded retries, no repeated prompts and no stable identity in advertisements. Unknown peers outside pairing windows create zero pending requests. Publish source counts and resource deltas.

## Phase 5 — Reuse sessions and schedule once per device

**Work.** Manage authenticated sessions in the LAN transport. Route once per verified device in delivery. Prefer a healthy session, then bounded LAN setup, then independently eligible ordinary routes. Retain current fallback policy unless separately approved. Preserve wire identity, sequence, grants and result lookup across retries.

**Acceptance**

- [ ] Establish B → A. Stop B's listener and send A → B over the surviving connection with a new grant. Require one LAN commit, no new dial and no Relay for a live session. Reverse roles. Repeat after 5, 29, 31 and 60 seconds. Record intentional idle eviction separately.
- [ ] Race simultaneous dials and sends. Retain the sole usable direction or converge on one preferred session, drain active work and avoid duplicate targets. Check text progress during image transfer.
- [ ] Close the last session. Verify bounded re-establishment or eligible fallback. Reject rerouting around identity failure, explicit rejection or revocation. Never route oversized content over WAN.
- [ ] Drop the final receipt after commit. Recover the original result or report unconfirmed delivery. Verify one publication, no blind resend and no echo. Release idle and suspended sessions within approved limits.

## Phase 6 — Complete files, native acceptance and cutover

**Work.** Move offers, cancellation and queries to independent control. Reuse HTTP/2 data connections, reverse dialing, quotas, inbox rules, hashes and resume checkpoints. Remove mandatory Tailcat bridge ownership after parity. Review released-peer behavior and compatibility versions before cutover.

**Acceptance**

- [ ] Verify text, images, ordinary files, explicit oversized files and directories both ways. Interrupt and resume with fresh grants. Verify exact manifests, BLAKE3 hashes, destinations and zero oversized WAN bytes.
- [ ] Run native Desktop ↔ Android and Desktop ↔ iOS on a real LAN with WAN blocked. Exercise foreground, suspension, permission loss, restart and network change. Verify one eligible native clipboard application, no echo and separate commit receipts. Record supported desktop and headless coverage and any gaps.
- [ ] Repeat with Tailcat absent, disabled and enabled. Include mixed legacy peers, offline Relay and revoked bindings. Require no downgrade or implicit permission. Recheck the original physical WAN and native clipboard gates.
- [ ] Publish the platform matrix, repeatable artifacts, performance comparison, clean shutdown counts and rollback procedure. Update contracts, architecture, both user documentation locales and decision status. Stop rollout on authorization bypass, duplicate commit, corrupted content or unintended WAN use.

## Completion

Close each child only with its gate evidence and reviewed implementation. Close the parent when all six children pass, unresolved incident work has an explicit owner or follow-up, and the live documentation describes the shipped behavior. Preserve the original evidence through review. Roll back a failed rollout to the last compatible build without widening trust or silently translating bindings.
