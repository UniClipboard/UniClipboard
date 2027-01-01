# 0058 · Independent LAN Direct delivery plan

[Identity and trust](../architecture/identity-and-trust.md) · [Delivery pipeline](../architecture/pipeline.md#lan-direct) · [Earlier assisted design](0058-tailcat-assisted-lan-direct.md)

## Delivery closeout, 2026-12-19

[PR #3346](https://github.com/UniClipboard/UniClipboard/pull/3346) merged the independent LAN path in `3f21cecb8`. The maintainer approved the source cutover before the full release matrix was complete. The original gates and checkboxes below preserve the plan at the time. Use the dated evidence and the issue records for final coverage.

| Phase | Delivered and verified within the recorded scope |
| --- | --- |
| [1 · Diagnostics](https://github.com/UniClipboard/UniClipboard/issues/3315) | Local setup results and P2P observations. The listener fault reproduced asymmetric routing. The installed incident remains unattributed. |
| [2 · Transport](https://github.com/UniClipboard/UniClipboard/issues/3316) | Bidirectional delivery using explicit endpoints with Tailcat absent or disabled, including rejection before body reads. |
| [3 · Authorization](https://github.com/UniClipboard/UniClipboard/issues/3317) | Engine identity and separate bilateral LAN approval. [Shared checks](0058-phase-6-evidence.md#shared-evidence-for-3317-3318-and-3319) distinguish host approval from isolated Engine cases. |
| [4 · Discovery](https://github.com/UniClipboard/UniClipboard/issues/3318) | [Source lifetimes and mDNS](0058-phase-4-isolated-evidence.md). The [Tailcat hint tests](0058-phase-4-isolated-evidence.md#follow-up-verification) used a controlled source. No production plugin registers that discovery channel. |
| [5 · Scheduling](https://github.com/UniClipboard/UniClipboard/issues/3319) | [Session reuse, listener failures and receipt recovery](0058-phase-5-evidence.md). |
| [6 · Cutover](https://github.com/UniClipboard/UniClipboard/issues/3320) | [File and directory transfer, bounded recovery, compatibility and physical paste](0058-phase-6-evidence.md). The Mac and Android pair kept its WAN connection. |

[Follow-up #3347](https://github.com/UniClipboard/UniClipboard/issues/3347) tracks the outstanding Tailcat discovery integration, first failures, physical WAN isolation and restoration, physical iOS, remaining platform and provider combinations, installed-version rollback and comparable energy measurements. Closing [#3314](https://github.com/UniClipboard/UniClipboard/issues/3314) records implementation scope only. Release acceptance still requires the missing evidence.

## Original delivery sequence

Keep delivery gates in order. Keep the working path available until its replacement passes the same end-to-end checks. Use isolated fixtures for unfinished paths. Do not ship a parallel trust store, migration for unreleased data or a temporary public switch.

Phases 1 and 2 established the route evidence and isolated transport. The implementations of phases 3, 4 and 5 merged in [#3324](https://github.com/UniClipboard/UniClipboard/pull/3324), [#3341](https://github.com/UniClipboard/UniClipboard/pull/3341) and [#3343](https://github.com/UniClipboard/UniClipboard/pull/3343). Their outstanding acceptance work can run alongside [steps 6.1–6.5](#phase-6--complete-files-native-acceptance-and-cutover). See the [phase 4 checkpoint](0058-phase-4-isolated-evidence.md) and [phase 5 evidence](0058-phase-5-evidence.md). The merge of #3343 permits development only. Steps 6.6 and 6.7 collect joint evidence. Step 6.8 requires all phase 3–5 checks, 6.1–6.7 and the cutover reviews to pass.

## Evidence and change control

Before each change, list failure cases and record the source revision, build identities, workload, platform, permission state and network isolation. For each gate, publish a replay command, sanitized route timeline, per-direction receipt and commit counts, fixture checksums and first failures with their resolution. Never export addresses, credentials, tickets or clipboard contents. Mark skipped cases open. Keep simulated faults distinct from native failures.

Compare cold and warm setup, verified delivery latency, fallback counts, idle wakeups, network bytes and open resources against the same workload before the change. Run the affected benchmarks, Engine architecture checks and documentation checks. Explain regressions before advancing. Obtain approval for the affected [contract changes](../contracts/README.md) before changing public behavior. Update live docs with each implementation. The architecture decisions do not approve a new wire format, permission default or route timeout.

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

See the [online approval, restart and revocation checks](0058-phase-6-evidence.md#shared-evidence-for-3317-3318-and-3319) for the current #3317 scope and remaining native cases.

[Issue #3317](https://github.com/UniClipboard/UniClipboard/issues/3317) · [Scoped LAN approval](../contracts/device-contract.md#scoped-lan-approval) · [Phase 2 evidence](https://github.com/UniClipboard/UniClipboard/issues/3316/artifacts/1)

Use two isolated Engine profiles on a private subnet. Block WAN, Relay and rendezvous. Start with explicit local endpoint hints and the phase 2 transport. Test both initiators. Keep production routing and released peer behavior intact. Phase 4 supplies automatic discovery and optional Tailcat hints. Phase 5 schedules delivery. Phase 6 covers native cutover. A later phase cannot substitute for a missing approval check.

Before changing each public boundary, document the current failure, affected contract clauses, proposed behavior, compatibility and rejection cases. Obtain review under [contract change control](../contracts/README.md). The decisions settle the user actions. They leave the encoding, storage representation, SDK signatures, defaults and rollout subject to review.

### 3.1 — Device identity and LAN binding

Extend the device service and SQLite transaction path in `engine/internal/devices` and `internal/store/devices.go`. Use the existing Engine key, device record and binding uniqueness constraint. Define a stable Engine-owned LAN instance independent of plugin registration. Distinguish the device revision, binding edit revision (`revision`), local authorization generation (`auth_revision`) and shared pairing identifier. Specify how the last value survives restart. Keep transient requests, addresses, pins and transfer grants out of durable identity.

- [ ] Open a profile with one trusted Tailcat peer. Upgrade, restart, enable LAN and supply an address. Observe one device, unchanged trust and Tailcat policy, zero new authorized LAN bindings and zero LAN bodies.
- [ ] Stage two concurrent requests for the same verified peer. Observe one device and at most one pending LAN binding. Reject a mismatched key or ID without overwriting any record. Roll back the whole change on a stale revision or failed write.
- [ ] Start with no plugin registered. A LAN-only profile can represent a pending binding and its policy without creating a Tailcat instance or loading a backend.

### 3.2 — Authenticate the LAN connection

Replace fixture-provided trust in runtime pins with proof under the Engine key. Extend the existing identity checks and LAN handshake. Publish canonical test vectors for the versioned transcript, ordered roles, capabilities, fresh challenges, both certificate digests and TLS channel binding. Limit unknown peers to bounded pairing windows. Until proof and approval finish, permit only the required control exchange. Keep the proof distinct from transfer readiness and the per-clip admission response.

- [ ] With Tailcat absent and then disabled, two new offline profiles can verify each other from explicit hints. Both display the same fingerprint. Before approval there are zero body reads, commits and successful receipts.
- [ ] Reject self, off-subnet endpoints, wrong expected peers, key substitution, expired or repeated proofs, changed capabilities, a different connection and incompatible protocol versions. A valid proof alone never authorizes transfer.
- [ ] Outside a pairing window, an unknown endpoint cannot create a pending request or obtain stable identity. Verify the reviewed pending limits and timeout cleanup. Record bounded reasons and counts only.

### 3.3 — Approve selected paths on both devices

Add a scoped operation alongside the current complete-set approval. Check the displayed selection, fingerprint, live request, device revision and selected binding revisions in one local transaction. Preserve the existing bulk semantics for eligible legacy requests. Reject bulk approval while LAN is pending and prevent individual binding operations from bypassing the checks. Bind readiness to the same bilateral authorization on both peers. No cross-device database transaction is assumed.

- [ ] First pairing requires a fingerprint comparison and explicit selection on each device. Test LAN only, both paths, partial overlap and no overlap. Only mutually approved, independently configured paths can transfer. A pairing code, ticket or valid proof alone delivers nothing.
- [ ] On a trusted device, A explicitly sends the scoped request and B allows it. Verify one action per side, no second fingerprint ceremony and no final confirmation on A. Prove the stored keys on LAN. Observe one device per side, one LAN binding each, unchanged Tailcat permissions and one commit with a matching receipt per test send in both directions.
- [ ] Exercise explicit hints with no Tailcat service. Separately inject an invitation for an expected peer through the same request flow. An invitation alone, a wrong peer or an unreachable LAN yields zero authorized transfers. Do not start Tailcat for this operation.
- [ ] Exercise one-sided approval, crossed requests, rejection, cancellation, expiry, stale selection, legacy bulk approval and direct binding authorization. No unrelated path changes. Crossed requests for the same verified key converge on one request without expanding its scope. A disconnect between local writes cannot enable data until fresh proof and matching readiness. Expired or cancelled requests cannot be completed by late responses.

### 3.4 — Restart, rotation and revocation

Reauthenticate on each new connection. Use the existing authorization generation and receive publication lock to invalidate in-flight work before publication. Separate pause, removal of a transport and device unpairing. Discard volatile state on shutdown and invalidate callbacks from old generations.

- [ ] Restart both peers, replace runtime certificates and clear hints. Supply fresh explicit addresses. Require fresh identity proofs and the existing bilateral authorization. Transfer both ways without new prompts. Old pins or captured readiness alone must fail.
- [ ] Pause and resume LAN. Require fresh connection authentication. Remove LAN while offline, then restore it with the same trusted keys. An old approval on the other device cannot satisfy the new request. Require both users to approve the replacement without repeating identity pairing.
- [ ] Remove LAN and verify the authorized Tailcat path still works. In a separate run remove Tailcat, stop its plugin and verify LAN with a fresh explicit hint. Neither action changes the surviving policy.
- [ ] Revoke during approval, during body transfer and immediately before commit. If revocation wins, require zero publication and no successful receipt. Reauthorize and replay the old callback. Verify zero additional commits. Unpair offline, restart and supply the same hint. The tombstone remains until a fresh bilateral pairing.

### 3.5 — Expose the same actions through hosts

Project the Engine approval state through the SDK, local service, CLI, Desktop and Mobile bindings. Keep one device entry with separate transport controls. Show the selected peer and scope before sending. Distinguish waiting for a reachable endpoint, waiting for peer approval, permission denial, unsupported peers, authorized but offline, paused and ready. Keep OS permission requests under host control.

- [ ] Drive the first-pair and add-LAN flows through the service and host entry points. Verify the same selected binding IDs and revisions reach Engine. A stale screen refreshes without silently approving new paths. No host writes trust directly.
- [ ] Demonstrate sending, allowing, rejecting, cancelling and retrying an expired request. Show pause, resume, path removal and unpairing. Verify one device entry and independent controls across restart. With an unsupported peer or denied OS permission, show an actionable state and preserve existing access.
- [ ] Exercise Desktop and Mobile approval views with isolated profiles. Attach reviewed visual evidence for UI changes and exercise CLI/service error states. Keep sensitive material out of captures, logs and exported evidence. Record missing platforms as open.

**Exit evidence.** Attach a sanitized artifact to #3317. Include the revision, build and fixture hashes, host and permission matrix, isolation proof, replay commands and per-step results. Record approval transitions, body reads, commits and receipts by direction, stale callbacks, cleanup counts, first failures and unresolved gaps. Compare startup, authentication, warm transfer, idle wakeups, bytes and resource use against the phase 2 workload. Run the relevant benchmark, architecture and documentation checks. Require all five steps before advancing.

## Phase 4 — Add private discovery sources

Track [#3318](https://github.com/UniClipboard/UniClipboard/issues/3318) against the [discovery and recognition rules](../architecture/identity-and-trust.md#private-lan-recognition). The maintainer authorized isolated non-UI implementation while [#3317](https://github.com/UniClipboard/UniClipboard/issues/3317) remains open. Its acceptance gate still applies to phase 4 closure. Merging the implementation alone does not satisfy it. Use isolated profiles until cutover. Preserve all existing invitation paths. The maintainer subsequently approved real foreground pairing and bidirectional delivery on admitted LAN sessions. Exclude new QR and manual address sources, public plugin RPC, general production scheduling and fallback changes.

[Non-UI results and open environments](0058-phase-4-isolated-evidence.md#non-ui-acceptance-matrix) cover isolated transport, standalone Android and simulator runs. The [Desktop and Mobile checkpoint](0058-phase-4-isolated-evidence.md#desktop-and-mobile-checkpoint) recorded 19 of 28 criteria passed at that checkpoint. As of 2026-12-18, #3318 records 21 of 28. Track the seven remaining checks there.

### 4.1 — Own observations in the LAN runtime

Define one cancellable source loop with update and withdrawal events. Assign source identity at registration. Track source-local handles, interface, generation, literal address and port, expiry and optional expected identity. Validate subnet and scope before dialing. Bound observations, timers, concurrency and retries. In an isolated Engine scenario, drive two sources against real local endpoints and record connection attempts.

- [x] Repeated updates refresh a single observation. Two sources for one endpoint share one concurrent dial. Moving a handle retires its old address. Conflicting expected identities cannot override a pin or create trust.
- [x] Withdraw and expire each source in both orders. The other observation remains eligible. After the final expiry, zero stale dials occur and a healthy session still carries traffic.
- [x] Change one interface, inject late callbacks and stop both sources. Reject stale generations and out-of-scope addresses. Preserve unrelated interfaces. Release workers and timers without creating device or approval records.

### 4.2 — Prove anonymous desktop discovery

Prototype DNS-SD publication, browsing, resolution and withdrawal on a private subnet. Compare native and maintained Go options. Use opaque rotating instances and minimal protocol metadata. Use test-only publication until the privacy review passes. Browse only during pairing or with an enabled LAN authorization.

- [x] With WAN blocked, no Tailcat process and no seeded hints, two fresh desktop profiles each discover the other's live listener. Observe zero rendezvous, Relay and external DNS requests from this workflow.
- [x] Capture registration, refresh, rotation and withdrawal. Inspect PTR, SRV, TXT, A and AAAA, including synthesized host names. No stable application identity, human device name, ticket, fingerprint or content appears. Document unavoidable network metadata. Reject implementations that expose stable identity.
- [x] Closing the pairing window with no authorized peers stops browsing and advertising. Restarting or rotating an instance leaves no stale dial or duplicate target. Record the adapter choice and measured idle cost.

### 4.2a — Independent browsing and advertising

Give each link separate cancellable discovery and advertisement operations. An open pairing window permits both. With authorized peers keep a low-frequency paired-only announcement and answer PTR queries even when browsing is paused. Run a browser on demand at startup, after network replacement or after bounded recent-listener recovery fails. Stop browsing when all required peers are connected. Back off unanswered queries. Keep ordinary source TTLs and learned listeners separate. Retire both operations when the link loses permission. Do not enable production discovery or change UI.

- [x] Verify no traffic without eligibility, pairing deadline, independent cancellation in both directions, query response while browse is stopped, source withdrawal, restart and generation cleanup.
- [x] Keep a Mac peer advertising while its browser is off. Shut down and boot the paired iOS simulator. Restore identity and grants only. With an empty link and no Tailcat or endpoint injection, rediscover via mDNS, verify fresh paired readiness and exchange one byte-verified clip and receipt per direction.
- [x] Publish runner, build checksums, timings, initial failures and limits. Separate isolated multicast from native app permissions and physical network reachability.

[Simulator evidence and reproduction](0058-phase-4-isolated-evidence.md#independent-mdns-lifetimes-and-simulator-reboot)

### 4.3 — Pair from the nearby view

Replace the test-only preselected address and key with actual discovery and user selection. Use the phase 3 proof, request, scoped decisions and readiness checks. Show the same temporary numeric label on the advertising device and its nearby row on the other device. Select by live instance, never by digits. Keep the six-digit invitation flow separate.

- [ ] With two empty profiles and both windows open, select the matching nearby label without entering or scanning anything. Verify the full fingerprint and approve on both sides. Send in both directions with exactly one commit and receipt per transfer.
- [ ] Force two distinct instances to display identical digits. Block ambiguous selection without creating a request. Reopen pairing with a fresh instance and reject stale selections after withdrawal, rotation or expiry. Verify that the nearby flow never submits digits to the pairing service or exposes a real device name in DNS-SD.
- [ ] Exercise closed and expired windows, cancellation, rejection, one-sided consent and wrong keys. Require zero unauthorized body reads and commits, zero unsolicited pending requests outside pairing and no automatic downgrade.
- [ ] Add LAN to an existing trusted cross-network device with and without an active invitation channel. Require key continuity and both approvals, one device record and no change to prior access on rejection. Recheck six-digit code and full-ticket entry and their QR paths separately.

### 4.4 — Recognize authorized peers after a cold start

Review the paired-only protocol before implementing it. Document key provenance, separation from readiness, fresh channel binding, role separation, message lengths, replay rejection and per-peer and aggregate work limits. Obtain protocol approval before changing the wire format. Feed the recognized key into normal identity verification and recheck both authorizations.

- [x] Restart both peers, change both addresses, clear all volatile hints and rotate certificates. With WAN and Tailcat absent, reconnect via mDNS alone in each initiating direction. Exchange content both ways without another prompt.
- [x] Replay an old proof on another connection. Try unrelated keys, mismatched or revoked grants and a peer with cross-network permission only. Require zero unauthorized disclosures of stable identity, approvals, body reads and commits.
- [x] Flood the isolated fixture with unknown instances and repeat failed observations. Measure peak work, retry intervals and negative-cache expiry. Stay inside the reviewed limits and recover on a fresh legitimate observation.

### 4.4a — Learn both listeners for the current network generation

Exchange only the active local listener port inside authenticated bilateral readiness. Bind the port to the role, grant and fresh transcript. Combine it only with the observed socket IP on that interface. Never copy an incoming ephemeral port or accept an advertised IP. Keep one private, volatile listener per authorized peer per link generation. Replace on new admission. Normal traffic needs no periodic refresh. External source expiry and withdrawal do not retire this entry. Keep temporary connection failures eligible for a later bounded attempt. Discard failed peer proofs or invalid grants. No background retry loop, persistence or pairing fallback. Phase 5 owns production scheduling.

- [x] Establish A → B once. Withdraw the only bootstrap hint and close both sockets. With mDNS and Tailcat absent, wait over 120 seconds. Let B reconnect first, close that socket and let A reconnect. Require fresh proofs, two byte-verified commits and two receipts on each connection without re-pairing or address injection.
- [x] Reject a missing hint, changed grant, invalid listener proof and retired network. Keep a temporarily unreachable listener without retrying in a loop. Keep ordinary discovery TTLs unchanged.
- [x] Record simulator build, revision, timings, first failures and limits. Distinguish same-generation recovery from cold start.

[Simulator evidence and reproduction](0058-phase-4-isolated-evidence.md#44a--bidirectional-listener-learning)

### 4.5 — Add optional Tailcat hints

Adapt an already authorized, negotiated session. Constrain its hint to the expected device and use the independent LAN listener. Do not start Tailcat for discovery. Keep ordinary route selection unchanged.

- [x] Disable multicast. Discover through the authorized session, prove LAN identity and readiness, disconnect Tailcat and send both ways over LAN. An unexpected identity or missing LAN permission cannot transfer.
- [x] Inject both sources in both orders, with identical and distinct addresses. Require one verified device, one target and one commit per send. Repeat with one source removed during authentication.
- [x] Distinguish WAN loss from explicit source disable or binding removal. Enforce bounded expiry on WAN loss and immediate withdrawal on disable or removal. A separately authorized healthy LAN session survives all three.

### 4.6 — Integrate native lifecycle and permissions

Use host-owned adapters and permission prompts. Test Bonjour on Apple platforms, Android NSD and selected desktop adapters. Separate multicast availability from local unicast permission. Tie Android resources to active work and release them on stop. Recheck permissions and interfaces on resume.

- [ ] On each supported host, deny, restore and revoke permission. No repeated prompts or retry loops. Multicast loss alone preserves permitted unicast. Local network denial stops LAN sockets, grants, transfers and discovery while retaining durable approvals.
- [ ] Exercise foreground, background service where supported, actual suspension, resume, Wi-Fi changes and WAN-only changes. Require fresh discovery after suspension, no stale callback acceptance and no reset for WAN-only changes.
- [ ] Verify matching Desktop and Mobile nearby selection, approval and cancellation. Show the local digits and matching remote row on both platforms. Check duplicate labels, empty results and permission recovery. Attach sanitized native captures. Record emulator and physical-device results separately.

### 4.7 — Publish reproducible acceptance evidence

Repeat the end-to-end matrix on native hosts, including a desktop and physical Android device in both roles. Compare against phase 3 under matched load. Preserve the first failure before retrying. Keep raw network captures private.

- [ ] Publish revision, build and fixture checksums, OS and device types, network isolation, permissions, commands and sanitized results per step. Include source counts, dial attempts, handshakes, approvals, body reads, commits, receipts and cleanup.
- [ ] Compare discovery and reconnect latency, idle CPU and wakeups, memory, multicast bytes, sockets, workers, timers and mobile power impact with discovery off, pairing open and authorized idle. Repeat rotation, churn and suspend cycles. Explain regressions and verify resource return after stop.
- [x] Attach a pass, fail or not-run result for each environment and criterion to #3318. Record first failures, fixes, unresolved gaps and rerun results. Skips cannot pass. Leave phase 5 session reuse and delivery scheduling to their own gate.

**Budget experiments.** Start isolated measurements with 64 candidates, two concurrent background recognitions, the existing 1.5-second dial budget, a 120-second pairing window and 15-minute rotation. Measure jittered retries capped at 30 seconds for transient failures. Suppress negative recognition until observation expiry. Bound aggregate dial rate under churn. These are experiments, not approved production defaults. Record limits before testing and results before adoption.

## Phase 5 — Reuse sessions and schedule once per device

Track [#3319](https://github.com/UniClipboard/UniClipboard/issues/3319) under [#3314](https://github.com/UniClipboard/UniClipboard/issues/3314). Follow the [LAN scheduling rules](../architecture/pipeline.md#lan-direct). Development can start from #3341. Keep #3317 and the seven remaining #3318 checks open for joint validation. No phase 5 result automatically satisfies those checks.

**Baseline and scope.** Reproduce with two isolated, mutually authorized profiles before changing ownership. Capture the current nearby session path, ordinary routing and a forced one-way listener failure. Record the revision, workload and first result. Implement 5.1–5.8 in order. Exercise a real scheduled send after each step and attach a replayable artifact. Keep old invitation and supported cross-network behavior available. Phase 6 owns full file and directory control migration, compatibility cutover and final native parity.

See the [phase 5 local evidence](0058-phase-5-evidence.md) for replay commands, first failures and outstanding checks.

### 5.1 — Move session ownership into LAN transport

Move the active session registry out of Delivery. Reuse the approved connection and its authorization checks. Delivery acquires a usable session at execution time. Tie readiness to verified device, binding revision, network generation and host state. Discovery supplies hints only.

- [ ] Establish B → A, stop B's listener and send A → B. Reverse roles. At 5, 29, 31 and 60 seconds of idle time in separate trials, require a fresh grant, zero new dials, zero Relay attempts, one commit and one receipt while the stream survives. Record intentional eviction separately.
- [ ] Close the pairing window and withdraw discovery hints. The authorized session still carries traffic in both directions. Revoke or unpair during queued work and verify no stale grant, body read or new commit after revocation.

### 5.2 — Converge simultaneous connections

Retain the sole authenticated direction. Resolve concurrent successes using the same device order and shared connection identifier at both ends. Route new work to the winner. Drain existing streams on the loser without inheriting grants.

- [ ] Race opposite-direction and same-direction dials with simultaneous sends. Both peers select the same connection, exactly one primary remains after drain, and each logical send commits once.
- [ ] Fail the preferred direction, inject new candidate addresses and delay an image transfer. Keep the usable direction, complete admitted work without churn and release retired sockets and workers. Verify revocation interrupts draining.

### 5.3 — Drive discovery and reconnect from demand

Aggregate pairing, unresolved peers, permission and link state. Reuse the phase 4 generation-scoped last listener and reconnect operation. Keep one shared attempt per device and endpoint. Use exponential backoff with jitter after repeated failures and cancel obsolete work. Never persist hints or use a hint as authorization.

- [ ] With no eligible peer or pairing window, run neither browser nor advertiser. Pairing runs both. With all required peers reachable, stop browsing and retain low-frequency anonymous announcements where permitted. One unresolved peer resumes shared browsing.
- [ ] Drop the last session with mDNS and Tailcat disabled. Use one bounded attempt before fresh discovery, without a second cache. Each host independently reconnects using its learned listener, reauthenticates and sends both ways. Verify one commit and receipt per send and no Relay. Cover missing hints, refused listeners, expired grants and cancellation.
- [ ] Cold restart both hosts with empty caches, changed addresses and no Tailcat or injected hints. Discover through mDNS and verify scheduled sends in both directions. No duplicate jobs or successful-path fallback.
- [ ] Check Desktop service operation, Android foreground and user-enabled service, and iOS permitted runtime. On suspension release work without extra wakeups. On resume or LAN change use fresh generations and reject old callbacks. WAN-only change preserves LAN. Multicast loss permits authorized unicast. Local network denial stops LAN activity.

### 5.4 — Queue once per verified device

In Delivery, merge eligible targets by DeviceID before enqueueing. Reuse the current device queue and dispatch sequence. Keep multiple endpoints and bindings as alternatives. Select a live session when the job runs. Recheck sender policy, receiver admission and grant generation.

- [ ] Combine LAN, P2P and Relay eligibility, duplicate observations and concurrent reconnects. Observe one target and queue entry per selected device, one dispatch sequence, one publication and one result per send.
- [ ] Exercise automatic copies, explicit devices and backend filters, nil versus empty selections, independent non-device plugin targets, local-only exclusions, disabled paths and LAN-only peers. Replace the session while queued. No stale socket use, policy bypass, extra history row or lost target.

### 5.5 — Bound LAN setup and fallback

Use the healthy session immediately. Otherwise try the recent listener first and then viable current candidates. Include discovery wait, dialing and verification in one experimental 1.5-second setup budget per device per send. The caller's earlier deadline wins. Prepare other eligible routes without publishing an offer, staging a body or starting a provider for discovery. Limit parallel work to readiness checks. Preserve existing ordinary route order and timeouts.

- [ ] Measure healthy, no-candidate, refused, slow and multiple-candidate cases. A warm session adds no setup. No candidate incurs no full browse wait. Additional addresses never restart the budget. Successful LAN sends produce zero WAN payload bytes.
- [ ] On pre-offer unavailability use only independently authorized alternatives. Verify LAN-only and explicitly restricted targets cannot escape their scope. Failed identity proof, rejection, cancellation and revocation end the attempt. Oversized files and directories transfer zero WAN bytes.
- [ ] Compare latency and route outcomes against baseline, including P2P freshness boundaries. Record the measured budget and proposed production value for review. Do not silently change the shipping fallback policy.

### 5.6 — Preserve progress and clipboard ordering

Use bounded streams on the existing authenticated session. Allow control messages and small text to progress during large transfers. Preserve logical order independently of completion order. Serialize when capacity is exhausted.

- [ ] Throttle image A, then submit text B. B progresses before A completes. Both remain in history. Late A cannot replace B on the clipboard or cause an echo. Repeat in reverse and with concurrent traffic.
- [ ] Saturate available streams. Verify bounded workers and memory, cancellation and receipt progress, no starvation of the large transfer and resource return after completion.

### 5.7 — Recover the original result

Preserve operation, target, wire or transfer ID, view hash, sequence and history identity across attempts. Deduplicate by authenticated sender and original identity. After possible commit, query with fresh authentication and current authorization. Missing evidence stays unconfirmed. Retain the existing in-place retry interaction.

- [ ] Disconnect before offer, during body transfer and after commit but before the final receipt. Automatically retry only confirmed, eligible non-commits within the remaining limits. A committed result recovers without another body, publication, clipboard application or echo.
- [ ] Lose the query response or use a different identity or revoked grant. Never expose another sender's result, infer success or blindly resend. Manual retry uses the original record. Distinguish remote receipt from native clipboard application.

### 5.8 — Publish joint native and performance evidence

Repeat the full scheduled path against the baseline. Share runs with #3318 where the fixture matches. Record phase 4 results separately for 4.3.3–4.3.4, 4.6.1–4.6.3 and 4.7.1–4.7.2. Keep the original installed Mac → Android incident distinct from injected faults.

- [ ] Run MacBook with an isolated iOS simulator and Desktop with physical Android, swapping initiators. Test WAN blocked and available, Tailcat absent, disabled and enabled, mDNS loss, real restart, one-way listener failure and lost receipt. Report physical, simulated and software-rendered results separately.
- [ ] Compare cold and warm latency, fallback counts, multicast traffic, browser backoff, idle CPU, wakeups, memory, sockets, workers, timers and mobile power with discovery off, pairing open and authorized idle. Repeat rotation, churn and suspend cycles. Document limits, regressions and cleanup.
- [ ] Attach revisions, binary and fixture hashes, environment, permission states, commands, first failures and sanitized timelines with source, dial, proof, grant, body, commit and receipt counts per direction. Record pass, fail or not run for each criterion. Skipped checks stay open. Review contracts and resource limits before adoption.

## Phase 6 — Complete files, native acceptance and cutover

Track [#3320](https://github.com/UniClipboard/UniClipboard/issues/3320) under [#3314](https://github.com/UniClipboard/UniClipboard/issues/3314). Follow the [file control and recovery rules](../contracts/sync-backend-contract.md#lan-direct-control-and-data). Start from the [phase 5 merge](https://github.com/UniClipboard/UniClipboard/commit/d92d5d48962a52083f137449ac904becf652b301). Record the actual starting revision if it is newer. Implement 6.1–6.5 in order. Run a real two-peer send after each change. Keep each first failure, the cause if known, the fix and the rerun. For each numbered check, report pass, fail or not run by platform and direction. Partial coverage stays open.

Use the [existing runners and drivers](../../e2e/CASES.md) and [evidence levels](../guidelines/e2e-development.md#handoff-template). Run from the repository root. Bind sender and receiver to approved isolated profiles at execution. Record the installed builds and explicit pairing approvals. Measure forbidden effects from before submission through the terminal result, the applicable retry or duplicate observation window and cleanup. Record those deadlines before each run. Use two independent clean executions for new or materially changed multi-device cases. Retain both receipts.

| Checks | Owner and starting point | Required extension or retained observation |
| --- | --- | --- |
| 6.1–6.5 | REUSE the E1 assisted CLI controls below. EXTEND the [two-peer Engine scenario](../../engine/nearby_e2e_test.go) and [file fault cases](../../e2e/cli/lan_direct_file_faults_e2e_test.go). | Replace the assisted setup in the independent cases only. Measure file admission, publication, dropped receipts and forbidden route bytes. Preserve the released regressions. |
| 6.4–6.7 | EXTEND the E2 [real sync runner](../../e2e/real/README.md) with separate hosts. Reuse its pairwise and directory cases. | Verify actual routes and tree identity. Check interruption, duplicate counts and cleanup on both hosts. |
| 6.6–6.7 | EXTEND the [Desktop](../../app/desktop/e2e/README.md), [Mobile](../../app/mobile/e2e/README.md) and [cross-app](../../e2e/mobile-to-desktop/README.md) flows. | Retain E4 consumer paste checks. Bind the same actions to authorized physical devices for E5 WAN isolation, lifecycle and power observations. Record missing hardware or permissions as NOT_RUN. |
| 6.6.2 supervised online paste | EXTEND the [cross-app runner](../../e2e/mobile-to-desktop/README.md#physical-mac-and-android) with `run.py lan-paste`. The lab provides an isolated LAN-approved Mac and USB Android pair. The platform drivers use an AppKit text view and the existing Android clipboard fixture. | E4 on physical hardware. Paste unique text and PNG in each direction, require matching content and a single operation per input, then observe 60 seconds for duplicates. The earlier directory board cannot establish paste. Record the device runs separately from physical WAN isolation. |
| 6.6.2 foreground return | EXTEND the [paired Engine fixture](../../engine/nearby_e2e_test.go) with a real suspend and resume. REUSE the physical service-off paste case separately. | Compare immediate and connected clipboard observation. Check local admission, target selection, a single LAN receipt and receiver history. Exclude duplicate or late delivery during a bounded observation. Engine results cannot establish Android capture timing. |
| 6.6.2 Android cold start | EXTEND the physical cross-app runner with `lan-paste --cold-start`. Bind the isolated Android sender and Mac receiver to the same private pair. Reuse the Android editor and AppKit assertions. | After a successful text paste stop both Android processes. Reopen the same profile without copying. Require reconnection, unchanged visible history and no Mac operation, row or write. Repeat with a fresh copy of the same text and observe for 60 seconds. |
| 6.6.2 Android first new copy | EXTEND the [foreground Engine suite](../../engine/nearby_foreground_e2e_test.go) with a reopened identity and a delayed receiver. Pair once before closing the source. | Require exactly one new LAN target and commit for an unchanged grant in both active and initially suspended starts. Exclude an expired budget, replacement grant, second copy and other hosts. See the [results](0058-phase-6-evidence.md#first-new-android-copy-after-process-restart). |

### 6.1 — Capture the gap and review protocol boundaries

Use two clean profiles with distinct device keys, bilateral LAN approval and isolated receive directories outside each profile. Separate a build without Tailcat from a disabled installation and from an introduced peer whose Tailcat session later disconnects. Use the [phase 5 replay](0058-phase-5-evidence.md#revisions-and-replay) for ordinary traffic. Run the [existing directory fixture](../../e2e/cli/testdata/directory-lan-direct.txtar) and [assisted controls](0058-tailcat-assisted-lan-direct.md#implementation-and-acceptance-receipt) on a private test LAN. Supply the reviewed legacy daemon via `UNIC_LAN_LEGACY_UNICD` for mixed-version coverage. Check the individual test results for skips.

```sh
export UNIC_E2E=1 UNIC_LAN_E2E=1
go test -count=1 -v ./e2e/cli -run '^TestCLI$/^directory-lan-direct$'
go test -count=1 -v ./e2e/cli -run '^TestLANDirect(Cutover|ClipboardCutover|FileFaults|LegacyPeer|MixedRoutes)$'
```

- [ ] **6.1.1** With WAN blocked and Tailcat absent, exchange ordinary text, image and file controls. Explicitly send a file batch and directory above a lowered test limit to the same named peer. Capture the actual first outcome, route, grant, body, commit and receipt counts in both directions. Trace [dispatch selection](../../engine/internal/delivery/service.go) through [`dispatchLAN` and `FilePolicyLocked`](../../engine/internal/delivery/peer_backend.go). Explain any mismatch with the expected missing `PeerBackend` failure.
- [ ] **6.1.2** Record successful assisted transfers and ordinary policy rejections separately. Inventory released builds, their advertised capabilities, current grants, unsupported outcomes, control frames, limits and file destinations. Distinguish the [fixed identity hello](../contracts/identity-protocol.md#independent-lan-identity-v1), recognition and legacy file control. Record the supported peer pairs and expected outcome for each direction.
- [ ] **6.1.3** Submit the reproduction and affected [Engine](../contracts/engine-clipboard-contract.md#lan-direct-transfers), [identity](../contracts/identity-protocol.md#independent-lan-identity-v1) and [file](../contracts/sync-backend-contract.md#file-control) clauses for review. Obtain approval before extending the wire or public behavior. Specify signed capability negotiation, rejection and replay cases, grant lifetime, recovery budget and proof of non-commit. Keep the deployed hello, timeouts and compatibility version unchanged pending review.

### 6.2 — Admit one authorized file target per device

Move independent eligibility into [Delivery](../../engine/internal/delivery/nearby.go). Reuse file planning, the device queue and receive admission. Resolve the current primary for the pinned `engine:lan` binding and authorization revision at execution. Preserve explicit backend filters and ordinary [file](../contracts/engine-clipboard-contract.md#sync-settings-and-file-ownership) and [directory](../contracts/directory-contract.md#selection-and-preparation) policies.

- [ ] **6.2.1** With no peer backend, select a LAN-only peer from a new submission and from history. Reach the independent file control boundary without plugin startup or introduction. Repeat with duplicate observations, dual permissions, several selected devices and an unreachable target. Count one target, queue entry, sequence and final outcome per selected device. Never widen an empty or restricted selection.
- [ ] **6.2.2** Exercise automatic and explicit sends at zero, a lowered limit, the default 100 MiB and one byte over each positive limit. Count bytes across the batch. At zero, exclude even empty files and trees from cross-network sync. Preserve ordinary destinations and exercise both values of `sync.directories.automatic`. An over-limit automatic copy stays local. Only explicit named targets may enter the separate path on byte, part or directory preparation limits.
- [ ] **6.2.3** Disable sync, LAN, file access or receiver direction. Revoke, unpair or replace a binding while queued. Recheck policy on each side before body admission and again before publication and commit. Require zero unauthorized body reads, publications and commits. An authorized replacement socket on the same grant may serve queued work. A new grant cannot inherit it.

### 6.3 — Carry file control over the existing primary

Extend [duplex dispatch](../../engine/internal/transport/lan/runtime.go) with the reviewed negotiation. Open bounded per-transfer streams on the [session registry](../../engine/internal/transport/lan/sessions.go). Reuse the [file state machine](../../engine/internal/transport/lan/files.go). Isolate the released [bridge callbacks](../../engine/internal/transport/lan/transport.go) and [session fallback](../../engine/internal/transport/lan/upload.go) from this route.

- [ ] **6.3.1** Run `lan_offer`, `lan_accept`, `lan_dial_fallback`, `lan_cancel`, `lan_complete` and `lan_result_query` on authenticated LAN control. Check the control size bound, transfer ID, peer, roles, grant and expiry. Reject malformed, mismatched, stale or replayed work before a new body. A committed duplicate can return only its retained result.
- [ ] **6.3.2** Swap initiators, close pairing, withdraw discovery and stop the sender's control listener after admission. Send both ways on the surviving primary with zero new control dials and zero Tailcat calls. Count data dials separately. Simultaneous connections converge on one primary. Only admitted work may drain. Each successful send has a fresh grant, one commit and one receipt.
- [ ] **6.3.3** Exercise simultaneous opposite-direction transfers, four outgoing slots, one incoming slot and overflow. Verify bounded queuing or busy responses. While a large file stalls, small text, receipts and cancellation make progress. Cancel one transfer without closing unrelated streams. Verify no starvation, late clipboard overwrite or echo.

### 6.4 — Verify data, integrity and ownership

Reuse the [HTTP/2 file protocol](../contracts/sync-backend-contract.md#file-control) and [host inbox and checkpoint rules](../contracts/directory-contract.md#lan-direct-preparation-and-receive). Bind temporary data credentials to each approved exchange. Measure transfer-specific metadata and payload counters separately from unrelated provider traffic.

- [ ] **6.4.1** Exercise receiver dialing, forced reverse dialing and failure in both directions. Keep content direction fixed. Verify local subnet checks, TLS 1.3, mutual certificate pins, transfer token and expiry. Reject a wrong pin, token, transfer ID or network generation with zero unauthorized reads and commits. Preserve the existing per-direction dial and progress timeouts.
- [ ] **6.4.2** Send 0 B, 1 KiB, 4 MiB minus one byte, exactly 4 MiB, 4 MiB plus one byte, 100 MiB plus one byte, 1 GiB and over 4 GiB. Use a lowered limit or mixed batch to exercise small members on the separate path. Use persistent sources for large inputs. Verify exact byte counts, whole-file hashes, batched small files, four concurrent 4 MiB chunk pulls where applicable, BLAKE3 and monotonic verified progress. Progress alone cannot establish receipt.
- [ ] **6.4.3** Transfer a tree with at least 1,000 files, nested and empty directories, Unicode names and colliding top-level names. Cross a manifest page and an ordinary preparation limit. Compare every entry, size and digest. Reject unsafe paths, changed sources and inconsistent counts. Preserve the disk reserve, check destination identity before each exclusive publication and never merge trees. Retain completed user files through history cleanup. A later history failure cannot issue a success receipt.
- [ ] **6.4.4** With real alternative routes available and with LAN unreachable, verify zero DERP, P2P and Relay bytes for over-limit control, manifest and payload. Include rejected, cancelled and interrupted transfers. A successful file receive publishes each root once, commits history and deduplication once and returns one authenticated completion. Check ordinary and host-managed destinations separately.

### 6.5 — Recover without duplicating a receive

Use the original history record, target and logical transfer identity. Inspect [retained results](../../engine/internal/transport/lan/files.go) before restarting any uncertain transfer. Separate a data retry from a new control grant and a later user action. Use the approved recovery bounds from 6.1.

- [ ] **6.5.1** Interrupt data at 10%, 50% and 99% of a chunked transfer. Permit at most one data reconnect on the same live control and transfer ID. A second outage exhausts that allowance. Record verified, reused and retransmitted bytes. Require exact final hashes and at most one publication per root.
- [ ] **6.5.2** Lose control before the offer, during a pull and after commit before completion arrives. Retire old credentials. Resume automatically only with positive evidence of an eligible non-commit, fresh authentication, a new grant and new data credentials. Query a possible commit by authenticated sender and original ID. Recover a retained completion with zero additional body bytes. Drop the query response and test a peer without lookup support. Missing evidence stays unconfirmed. Another peer or revoked grant cannot read the result.
- [ ] **6.5.3** Restart each process separately and together. Observe zero unsolicited resends. Retry from the original record after resolving any uncertain result. Recheck source identity, manifest, authorization and destination. Rehash local checkpoints and compare with fresh sender digests before skipping chunks across sessions. Corrupt one checkpoint and verify that only valid data is reused. Preserve one logical history item and one final receive.
- [ ] **6.5.4** Inject cancellation, revocation, pause, disk exhaustion, a changed source and destination replacement. Stop affected work and reject late completions. Never claim success for a failed commit or automatically resume cancelled or revoked work. Verify journal ownership, retention and expiry, clean up only owned staging and preserve completed user files.

### 6.6 — Run native and compatibility acceptance

The [Android cold-start replay](0058-phase-6-evidence.md#android-cold-start-with-an-unchanged-system-clipboard) separates a retained copy from a new copy with identical bytes. The [first new copy gate](0058-phase-6-evidence.md#first-new-android-copy-after-process-restart) covers delayed authentication. Keep the original phone trace limitations and the first service-enabled paste failure visible. The [MacBook controls](0058-phase-6-evidence.md#macbook-compatibility-and-resource-checks-after-the-android-fix) used local test processes.

Run both sending directions and both pairing initiators. Use the same synthetic fixtures across hosts. Track the original installed Mac → Android first-send failure and the [unexplained first dual-plugin failure](0058-phase-5-evidence.md#failures-and-remaining-scope) separately. A later successful retry or injected refusal cannot establish either cause.

- [ ] **6.6.1** Run actual Desktop ↔ physical Android and Desktop ↔ physical iOS with the WAN physically disconnected and LAN still active. Prove isolation and repeat online. Start with clean profiles, no cached introductions and no Tailcat. Pair, send text, images, ordinary files, explicit oversized files and trees, restart, change addresses, rediscover and send again. Record Desktop ↔ Desktop, macOS, Windows, Linux and headless `unicd` coverage and gaps. Label simulator, VM, standalone Engine and test clipboard evidence separately.
- [ ] **6.6.2** Verify native application and cross-application paste for eligible content. Count publication, history commit, remote receipt, OS write and echo independently. Require one eligible write, zero prohibited writes and no echo. Exercise a newer local copy, actual suspension and resume, Android foreground and opted-in service, iOS permitted execution, permission denial and recovery, LAN change and WAN-only change. No new background entitlement or wakeup.
- [ ] **6.6.3** Repeat with Tailcat absent, disabled and enabled, Relay offline, mDNS loss, a single live direction, mixed released peers and revoked bindings. Verify independent grants, unchanged eligible ordinary routes and explicit upgrade or authorization outcomes. No implicit migration, downgrade, duplicate send or unsupported route. Re-run released compatibility cases from 6.1 in both directions.
- [ ] **6.6.4** Cross-reference matching runs in [#3317](https://github.com/UniClipboard/UniClipboard/issues/3317) for native approval and revocation, [#3318](https://github.com/UniClipboard/UniClipboard/issues/3318) for 4.3.3–4.3.4, 4.6.1–4.6.3 and 4.7.1–4.7.2, and [#3319](https://github.com/UniClipboard/UniClipboard/issues/3319) for the remaining 5.1–5.8 cases. Keep each unmet criterion open. Include each issue's own expected counts, screenshots where required and environment restrictions.

### 6.7 — Measure cost and prove cleanup

Compare the assisted baseline, merged phase 5 and the phase 6 candidate on the same hardware, networks and inputs. Mark unsupported baseline cases explicitly. Record the sample count, run order, instrumentation and variability. A quick or inconclusive sample cannot establish parity.

- [ ] **6.7.1** Measure cold and warm time to admission and receipt, small-text latency during a throttled file, large-file throughput, tree completion time, fallback counts, retransmitted bytes and WAN metadata and payload totals. Explain differences and review regressions against the baseline before adoption.
- [ ] **6.7.2** Compare discovery off, pairing open, authorized idle, sustained transfer and recovery. Record CPU, memory, wakeups, multicast traffic and physical mobile power. Repeat rotation, link change, cancellation, suspension and shutdown. Verify listeners, sockets, file descriptors, streams, workers, timers and open files return to baseline after stop. Account for retained journal bytes separately.
- [ ] **6.7.3** Attach a reproducible, sanitized bundle to #3320. Include source, build and fixture hashes, platform and permissions, isolation proof, replay commands, results by check and direction, first failures and unresolved items. Include counts from discovery through authorization, body reads, publication, commit, receipt, OS application and cleanup. Record affected benchmark, architecture and documentation checks. Exclude private paths, network addresses, credentials, pairing material and clipboard contents.

### 6.8 — Review and switch the deployed path

The maintainer authorized the [local source cutover and rollback rehearsal](0058-phase-6-evidence.md#local-cutover). The checklist below covers installed builds and release review. Keep it open until the remaining device and network evidence is available.

Keep the working path until parity is demonstrated. A merge, an isolated Engine pass or an unavailable device cannot clear a native gate. Separate the cutover decision from development approval.

- [ ] **6.8.1** Link the passing phase 3–5 records and all 6.1–6.7 results. Review the supported release matrix, [0061 compatibility rules](../decisions/proposed/0061-peer-sync-compatibility-version.md), performance evidence and rollback procedure. Record explicit cutover approval. An optional negotiated feature keeps the current `sync_compat_version`. Review any mandatory baseline change separately.
- [ ] **6.8.2** Remove mandatory bridge ownership only after approval. Re-run independent and released-peer smoke tests and rehearse rollback to the last compatible build. Verify no trust conversion, stale grant, silent retry or damage to published files. Stop rollout on authorization bypass, corruption, duplicate publication or commit, oversized WAN traffic, downgrade, echo or an unreviewed compatibility break.
- [ ] **6.8.3** Verify the shipped path against architecture, contracts and both English and Chinese user documentation. Update the decision ledger and archive only after all implemented behavior is documented and verified. Attach the review and rollback receipts to #3320. Close #3314 only after all six child gates pass and any unresolved incident has an explicit owner or follow-up.

## Completion

The [phase 6 merge scope](0058-phase-6-evidence.md#merge-scope-for-3320) records the maintainer’s decision to stop further acceptance for this merge. Unchecked items across the six phases retain their original evidence requirements for a full release review.

Close each child only with its gate evidence and reviewed implementation. Close the parent when all six children pass, unresolved incident work has an explicit owner or follow-up, and the live documentation describes the shipped behavior. Preserve the original evidence through review. Roll back a failed rollout to the last compatible build without widening trust or silently translating bindings.
