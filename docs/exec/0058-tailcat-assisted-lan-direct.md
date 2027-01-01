# Execution plan for Tailcat-assisted LAN Direct

- Historical baseline for [the independent LAN Direct plan](0058-independent-lan-direct.md). [PR #3346](https://github.com/UniClipboard/UniClipboard/pull/3346) replaced the mandatory Tailcat introduction. See the [current LAN Direct path](../architecture/pipeline.md#lan-direct).
- Source reviewed: `4c5b57b602a0c09f6a237b0f8fd93dbcd7a51617`
- Delivery tier: L3. The baseline passed and the user approved the contract changes before implementation.

Deliver the narrowest end-to-end slice first. Two running, paired devices exchange their LAN control endpoints over Tailcat. Once the Tailcat session is gone, start a new file or directory send over LAN. Then add text and image sync and integrate the three routes. Keep endpoints in memory for the current runtime. A restart or an invalid endpoint requires another introduction through Tailcat.

## Module ownership

| Decision or state | Owner and existing entry point |
| --- | --- |
| Exchange the LAN control endpoint with a known peer | `internal/session/landirect.go` sends and receives one negotiated announcement on the authorized Tailcat session. The built-in adapter passes it to the existing LAN owner. |
| Keep candidates and authenticate a local connection | Extend the existing LAN coordinator in `engine/landirect.go`. It owns the runtime listener, candidate cache and connection lifetime. `internal/landirect` supplies LAN sockets, interface checks and TLS pin validation. Engine's existing device binding supplies trust. |
| Send or receive an explicit oversized file | Keep the `dispatchLAN` entry and existing LAN coordinator. Both local and legacy control connections deliver the same file control frames to this coordinator. The existing file pull and commit paths own checkpoints and file publication. |
| Select a route for ordinary content | `engine/peersend.go` owns target selection and the existing per-peer queue. It chooses the path at the start of the target job and reuses existing send code. `engine/peerrecv.go` and `engine/receive.go` own ordinary receive admission and commit. |
| Show progress and receipt | Reuse Engine's existing operation target. CLI, Desktop and Mobile use this result. Any new device hint is an address-free projection of Engine state. |

The first slice needs one private interface for file control. The file coordinator sends an existing `wire.LANControl` frame and observes the closure of the authorized connection. Inbound frames enter the same LAN handler with the peer and connection identity. The new local connection and the released Tailcat control connection are the two adapters for this interface. Keep the file data path and the ordinary clipboard path on their existing entry points because they have different admission and commit rules.

Keep candidate lifetime in one place. Keep route, progress and result on the existing operation. Keep receive results in the existing deduplication store. A callback from a closed connection can update only its own active attempt. Each new abstraction in the implementation review must remove duplicated behavior in a current caller, or connect the two control adapters above. Review changes at the end of each slice before starting the next one.

## Current behavior and contract changes

| Area | Current behavior | Proposed change |
| --- | --- | --- |
| Explicit large files | `dispatchProcessed` enters `dispatchLAN` before ordinary preparation and dispatch limits. `lanCoordinator.submit` registers named targets, then looks up an active Tailcat session. It reports `lan_unreachable` when the session is absent. | Keep the named-target and size fences. Pick an authenticated LAN control connection from a known endpoint before trying the legacy control path. The Engine can queue the target while P2P is disconnected. [Dispatch](../../engine/internal/delivery/service.go) · [LAN submission](../../engine/internal/delivery/landirect_source.go) |
| Control and trust | `LANDirectSession`, `LANDirectSessionDone`, and `SendLANDirectControl` use the exact peer session. The current identity enrollment path writes the provider endpoint. | Advertise an address and a runtime credential binding after session authorization. Authenticate a LAN connection against the existing device and authorized binding. Keep LAN listeners and sessions independent of Tailcat connection election. Baseline `05c21d1aa:internal/session/landirect.go` · [Enrollment](../../engine/internal/devices/record.go) |
| Ordinary clipboard | `peerProcBackend.Submit` builds its target set from live peer sessions and offline Relay plans. Ordinary receive admission starts from a peer-session ID and its token. | Include eligible LAN candidates. Share ordinary clipboard receive and commit after verifying the LAN connection. Keep the receiver's content view, ordering and no-echo behavior. [Send targets](../../engine/internal/delivery/peer_send.go) · [Peer receive](../../engine/internal/receive/peer_recv.go) |
| Link classification | `LinkSnapshots` supplies a per-peer display snapshot. It can carry a cached path when the passive path is unknown. `CheckSendSession` checks session liveness. | For automatic route selection, use fresh, passive evidence for the selected connection. Keep uncertain paths `unknown`. Keep `TransportRoute` compatible and record the actual `direct`, `derp`, or `peer_relay` path when known. [Link snapshot](../../internal/session/probe.go#L602) · [Tailcat path](../../internal/tcnet/path.go#L16) |
| Recovery | LAN file receives use a dedicated `lan_direct` deduplication view. A repeated LAN offer checks destination admission before looking up a stored commit. The ordinary duplicate path can return `discarded`. | Resolve a known LAN file commit from the existing deduplication record on an authenticated connection, before file admission. For ordinary content, use the matching result lookup already supported by the selected transport. Keep an unknown outcome unconfirmed. [LAN receive](../../engine/internal/receive/landirect.go) · [Ordinary receive](../../engine/internal/receive/service.go) |

The approved scope covers endpoint exchange and local authentication, operation admission without a Tailcat session, the existing LAN setting for ordinary clipboard content, and the automatic route order. The implementation retains `lan_direct_v1`, the existing device DTO and the CLI optional Tailcat wait rule. [Engine contract](../contracts/engine-clipboard-contract.md#lan-direct-transfers) · [Sync backend contract](../contracts/sync-backend-contract.md#lan-direct-control-and-data) · [Relay contract](../contracts/hybrid-relay-contract.md#41-逐目标路由判定) · [Device contract](../contracts/device-contract.md) · [Local service contract](../contracts/local-service-contract.md)

## 0. Capture the baseline

1. Recheck the implementation base. Run the existing `directory-lan-direct` CLI case as the positive control. It uses two paired services. It checks a large chunked file, a small file, an empty directory, the actual output tree and `remote_received`. [CLI scenario](../../e2e/cli/testdata/directory-lan-direct.txtar)
2. Extend the two-service fixture with a Tailcat cutover. Use the existing `unic_e2e` daemon transport controls with `UNIC_E2E_DIAGNOSTICS=1`. Enable `dial-timeout` at both nodes before `disconnect`. Wait for the relevant bindings to be disconnected. Keep both Engine runtimes and the eligible LAN interface up. The test transport replaces the Tailcat connection under the real session code. The LAN TCP connection still uses real sockets. [Fixture routes](../../app/service/cmd/unicd/sync_fixture_e2e.go#L14) · [Existing fault sequence](../../e2e/cli/sync_observability_e2e_test.go#L83)
3. Send a new, named-target file or directory after the cut. Use `--connect-timeout 0` to reach the Engine without the CLI's optional P2P wait. On the old implementation, require evidence of `lan_unreachable`, no receiver commit, and no output file. In the new case, first wait for proof that both endpoints were exchanged. Keep the Tailcat reconnect fault enabled until the receiver receipt. For the positive test, fail if either binding connects during the observation. [CLI wait](../../app/service/cmd/unic/sendwait.go#L40) · [CLI submission](../../app/service/cmd/unic/headless.go#L347)

Run the existing positive control from the repository root on macOS.

```sh
TMPDIR=/private/tmp UNIC_E2E=1 UNIC_LAN_E2E=1 \
  go test ./e2e/cli -run '^TestCLI/directory-lan-direct$' -count=1 -v
```

### Process baseline receipt

Both controls passed on macOS ARM64 at the source revision above with Go 1.27.4. The connected case returned `lan_direct` and `remote_received`. The receiver published a matching tree with a chunked file, a small file and an empty directory. Its history kept a directory reference.

In the baseline version of `TestLANDirectCutover`, both authorized Tailcat bindings were connected before the cut. Both daemons blocked new dials, disconnected and stayed disconnected through the send result. A new oversized directory send with `--connect-timeout 0` committed locally. Its only target ended with `lan_direct`, `lan_unreachable` and no receipt. The receiver had zero history entries and its inbox was empty. This reproduces the control session dependency with the daemon transport fixture. The current test expects successful delivery after endpoint exchange and retains the no-introduction check after a restart.

```sh
TMPDIR=/private/tmp UNIC_E2E=1 UNIC_LAN_E2E=1 \
  go test ./e2e/cli -run '^TestLANDirectCutover$' -count=1 -v
```

## 1. File sends over local control

1. **Exchange endpoints.** Add an opt-in capability and one bounded announcement in `internal/wire`, `internal/session` and the built-in `internal/plugins/tailcat` adapter. Exchange the local listener address and certificate fingerprint after session authorization. Store the peer, local binding revision, address and pin in the LAN coordinator's in-memory cache. [Wire frames](../../internal/wire/landirect.go) · Baseline `05c21d1aa:internal/plugins/tailcat/landirect.go`
2. **Open a trusted LAN control connection.** Start the listener with the active Engine. Use existing LAN interface filtering and mutual TLS pin validation. On a dial require the expected peer's pin. On accept resolve the pin to a unique authorized binding. Check the current binding before admitting frames. Give the credential an explicit expiry. Rotate and announce it through the same exchange when needed. Expiry while disconnected requires a fresh introduction. [LAN transport](../../internal/landirect/transport.go#L69) · [Trust check](../../engine/internal/devices/authority.go)
3. **Change the file control connection.** In `engine/internal/delivery/service.go` and `engine/internal/transport/lan/`, select the authenticated connection before sending the offer. Reuse `sendLAN`, `receiveLAN`, `commitLAN`, HTTP/2 chunks and checkpoints. A missing local connection can use the existing authorized legacy path before an offer is sent. After possible commit, recover the same transfer ID and consult the retained receipt. [LAN coordinator](../../engine/internal/delivery/service.go) · [Directory contract](../contracts/directory-contract.md#lan-direct-preparation-and-receive)
4. **Tie cleanup to the owner.** Close the listener and its connections on stop, suspension or disablement. Evict the affected peer and close its connections on revocation. Invalidate candidates on relevant LAN interface or address changes. Keep valid candidates when only WAN reachability changes. Bound the existing connection and worker resources. Keep the current authorization checks at file publication and commit. [Network change](../../engine/engine.go#L802) · [Binding removal and unpair](../../engine/devices.go#L625)

**Review the file slice on its own.** Trace `dispatchLAN` to the existing file commit with each control adapter. The diff should show a single file coordinator and unchanged file framing. The existing CLI command and receipt types are sufficient for this slice. Leave changes to ordinary clipboard dispatch and app availability for the next slice.

**Exit criteria.** Repeat the baseline cutover. Require `lan_direct`, `remote_received`, matching file hashes, a matching directory tree and one receiver commit. Cover stale endpoint, mismatched pin, restart with no introduction, legacy peer, temporary LAN data interruption, receiver rejection, and revocation before commit. Check explicit destinations and cancellation cleanup. The released legacy path still works while its required Tailcat session is available.

## 2. Text and image sync over LAN

1. Reuse ordinary clipboard framing, the send queue in `engine/internal/delivery/peer_send.go` and ordinary admission in `engine/internal/receive/peer_recv.go`. Provide an internal entry for a verified LAN connection. Preserve `WireID`, content view hash, send intent and sequence, type filtering, receiver deduplication and native apply behavior. A LAN connection has its own lifecycle. Tailcat's connection state continues to represent Tailcat. [Send queue](../../engine/internal/delivery/peer_send.go) · [Receive admission](../../engine/internal/receive/service.go)
2. Add eligible LAN recipients to the existing target set for new clipboard events and explicit sends. Register each device once and use its existing `peerJob` to try the LAN connection. Retain existing P2P and Relay dispatch behavior for the remaining work. Preserve automatic policies, explicit-over-automatic scheduling and the rule that connectivity changes do not replay old clipboard events. `UpdateSettings` currently stops LAN work when files are disabled. Restrict that cancellation to file work once the listener also serves text and images. [Settings](../../engine/internal/policy/service.go) · [Pipeline contract](../contracts/pipeline-contract.md)
3. Verify named-target sending through the existing CLI and app entry points first. Desktop History and both mobile send sheets already list trusted peers. CLI already displays `lan_direct`. Add one address-free Engine hint only if the available-device list or an approved CLI wait rule needs it. Keep the hint derived from the candidate cache. Review the Desktop LAN setting description if the approved setting now covers ordinary content. [Desktop menu](../../app/desktop/internal/desktopui/internal/history/history.go#L1696) · [Desktop settings](../../app/desktop/internal/desktopui/internal/settings/live_settings.go#L288) · [Mobile availability](https://github.com/UniClipboard/UniClipboard/blob/c3158237900225c2d9190f1fb98699aff2da57b7/app/expo/src/screens/useSendDevices.ts#L6) · [CLI readiness](../../app/service/cmd/unic/sendwait.go#L40)

**Exit criteria.** With Tailcat disconnected, use `board-set` and `board-wait` in the production CLI process harness to exercise automatic text and image sync. Check one receiver commit and one clipboard apply per fixture, no echo, and independent type and direction settings. Exercise explicit send, paused sync and disabled LAN Direct. If the approved CLI contract changes `--connect-timeout`, cover both named targets and broadcast. Keep physical iOS and Android app behavior separate from directory clipboard evidence. [CLI test harness](../../e2e/cli/README.md)

## 3. Per-target route selection and fallback

1. Complete ordinary route selection inside `peerProcBackend.Submit` and its existing target job. Keep one registration, one job, one content view and one transfer identity per target. `dispatchHost.Register` appends targets, so the dispatcher owns uniqueness. Recheck authorization and capability at attempt start. For ordinary files, use a LAN route only when it preserves the existing receive policy and file destination. Explicit oversized file and directory sends keep the LAN-only entry from slice 1. [Target registration](../../engine/internal/delivery/service.go) · [Operation updates](../../engine/internal/delivery/send_op.go)
2. Use a private decision near the existing job. Its inputs are confirmed LAN availability, the current P2P path and existing Relay eligibility. Its result uses the existing route classification. Apply LAN, direct P2P and eligible Relay in order. Preserve the existing Tailcat compatibility path for eligible remaining cases. Keep dialing, offers and quota handling in the existing transport functions. Start an offer only after selecting the route. [Relay send checks](../../engine/internal/delivery/relay_send.go)
3. Keep existing P2P/Relay hedging and verified-progress continuation for the content they already support. Avoid sending a second body for LAN fallback after the receiver may have committed. Preserve `local_written`, `relay_stored` and `remote_received` as distinct receipt stages. If no existing result lookup can confirm a matching view and transfer ID, keep the result unconfirmed. LAN file checkpoints stay on LAN. [Hedging](../../engine/internal/delivery/hedge_send.go) · [Continuation](../../engine/internal/delivery/relay_continuation.go)

**Exit criteria.** Exercise LAN/P2P/Relay in one multi-target operation. Verify one target entry per device. Cover direct progress, P2P progress stall, failed local candidate, unknown or DERP path, legacy capability, disabled Relay, ciphertext one byte over the effective limit, insufficient quota, lost final receipt, cancellation, and concurrent revocation. Assert the actual route, final receipt, receiver commit count and cleanup outcome. Reuse the [existing P2P/Relay process suites](0042-bounded-p2p-relay-hedging.md) for the branches they already exercise.

## Implementation and acceptance receipt

The LAN coordinator owns the runtime listener, introduced candidates and active connections. It verifies the current binding ID and trust revision before use. Clipboard and large-file work share the authenticated control endpoint. Clipboard work uses the existing peer queue, framed clip, receive admission and commit. Large files still use the existing LAN file data path. A fresh passive observation of the selected Tailcat connection determines whether it qualifies for direct P2P priority.

| Scope | Result |
| --- | --- |
| File and directory cutover | Passed on macOS ARM64 with isolated daemons, real local TCP/TLS sockets and the Tailcat fault fixture. A new directory and file completed after both Tailcat bindings disconnected. Both byte hashes and the directory tree matched. Restart without introduction, receiver file rejection and the pre-0058 receiver passed. |
| Clipboard cutover | Passed with the directory clipboard adapter. Text and PNG each produced one history commit and one application. The fixture also checked no echo, direction settings, explicit sends and LAN Direct disablement. |
| Three routes | Passed with a local Relay fixture. One operation used LAN, direct P2P and Relay on distinct targets. The fixture verified the failed LAN candidate fallback, DERP fallback with Relay disabled and single Relay consumption. |
| Local faults | Passed under the race detector. A wrong pin, cancellation and revocation prevented publication. Losing the first file receipt recovered the original transfer's result with one commit and no new body reads. The existing HTTP/2 resume E2E passed after an interrupted chunk response. |
| Previous P2P and Relay paths | Phase 2 passed all 25 cases. Phase 1 passed 21 cases. Six Phase 1 failures also reproduced at the unchanged baseline. Five PNG cases were blocked by preceding text failures. The Relay ordering and receive-buffer restart scenarios passed. For the restart scenario, the fixture also restarts the sender before enqueue to drop the old Tailcat connection. |
| Production headless build | Passed the existing process acceptance with untagged CLI and service builds. The P2P audit scenario disables LAN Direct in its isolated profiles to preserve its P2P coverage. |
| Physical WAN and native clipboard | Pending. The daemon fault fixture does not establish physical WAN isolation, real production Relay behavior or native clipboard application. |

Replay the CLI cases on a macOS host with an eligible private LAN interface. For mixed versions, point `UNIC_LAN_LEGACY_UNICD` to the `unic_e2e` daemon built from the reviewed source revision above.

```sh
TMPDIR=/private/tmp UNIC_E2E=1 UNIC_LAN_E2E=1 \
  go test -race ./e2e/cli -run '^TestLANDirect(Cutover|LegacyPeer|ClipboardCutover|MixedRoutes|FileFaults)$' -count=1 -v
TMPDIR=/private/tmp UNIC_LAN_E2E=1 \
  go test -race ./internal/landirect -count=1 -v
```

Record these architecture verification trailers when integrating the change.

```text
Docs-Verified: docs/architecture/pipeline.md
Docs-Verified: docs/architecture/desktop-runtime.md
```

## Acceptance evidence requirements

- For production-network acceptance, reuse the [real-machine harness](../../e2e/real/README.md). Use isolated profiles, separate receive directories, and production binaries on the named hosts. Independently confirm WAN isolation and absence of the selected Tailcat session. A WAN cut can leave a previously established Tailcat direct path on LAN. Preserve the LAN control/data paths, local IPC, and the harness management connection.
- Keep the first failure and bound retries. Retain a replay command, exact source and binary hashes, fixture hashes, the cutover checkpoints, sanitized path and reason categories, receipt stages, receiver commit and apply counts, and cleanup results. Checksum the receipt bundle. Keep pairing data, candidate endpoints and raw process logs out of public evidence.
- Regenerate the CLI case catalog if a new `txtar` case is added. Use the existing CLI runner command with its exact case filter in the receipt. [CLI catalog workflow](../../e2e/cli/README.md#新增用例)
- Update the [pipeline architecture](../architecture/pipeline.md#lan-direct) and the affected contracts with each behavior change. Run `go run ./tools/docscheck`. Record required architecture verification trailers at integration. Leave native visual acceptance pending until explicitly authorized. Keep process, real-network and native acceptance results distinct.

## Follow-up design for LAN observability

The existing LAN Direct setting defaults to enabled. It uses the same stored preference for ordinary clipboard traffic and explicit large-file transfers. The global synchronization switch and file policies still apply. LAN Direct and telemetry upload are separate settings.

### Existing audit behavior

The baseline process run reproduced four audit defects. Large-file receive timing started at commit. File-policy rejection lacked receiver evidence. A failed LAN connection had an unknown reason. A file admitted before clearing audit could add a record to the new generation.

The fix uses the existing receive lifetime, `receive.rejected` step, `transport_error` reason and generation guard. LAN file admission captures the time and generation. A receiver only adds policy evidence for an authenticated peer and uses the existing categorical fields.

The macOS process regression passed with race-enabled CLI and daemon builds. It verifies the four fixes through the local audit API. The run also covers clipboard cutover, mixed routes, cancellation, revocation and file receipt recovery. Export and remote validation remain part of the proposed work below.

### Proposed audit contract

- Keep one target per device on the existing operation. Record a failed LAN connection attempt for an eligible candidate before the selected P2P or Relay route. Record the final path and receipt on the target result.
- Add one optional `meta.receive_transfer.lan_direct` path object with `bytes` and optional `duration_ms`. Record accepted logical body bytes, including previously stored file ranges verified again for this transfer. Measure from the start of the admitted body phase through payload verification and staging. Keep the lifecycle duration on the receive step. Omit unavailable timing values. Zero is a measured duration.
- Record an authenticated receiver's rejection, cancellation or failure with existing audit steps and reasons. The receiver receipt confirms commit. An accepted application report confirms clipboard application. A result lookup reads the original committed result.
- Use the existing Desktop audit detail and structured export. Render LAN evidence from its own path object. Keep `transport_path` for the underlying P2P tunnel. Show unavailable measurements as unavailable when reading older traces. Mobile uses its existing transfer view and user-exported local diagnostics.

### Proposed local diagnostics

Add a bounded local `sync.lan_delivery` debug record. Allowlist direction, content mode (`clipboard` or `file`), control path (`local_tls` or `tailcat_legacy`), phase, result, reason and elapsed time. Omit the control path when neither path is available. Record the first terminal failure phase as `control_setup`, `offer`, `data_setup`, `body`, `commit` or `receipt`. Use `receipt_lookup` for a separate receipt query. Emit at most one sample per attempted control dial, delivery or receipt lookup. Record `unreachable` when TLS reports only a generic connection failure. A successful lookup confirms the original delivery. Route the record only to the local log.

A Windows-to-iPhone file test reported `transport_error` in the sender audit and had no matching receiver trace. This reason alone leaves the failure phase unknown. Verify that a control setup failure before receive admission and a data setup failure after an accepted offer preserve the same audit reason and produce different local phases.

Ordinary LAN clipboard work emits generic pipeline diagnostics. Its `discarded` send result currently fails the metric allowlist and the trace translates it to `failed/internal`. Explicit large-file sends bypass the ordinary transfer span and metrics. The proposed LAN outcome vocabulary preserves receipt semantics across both modes. Keep Tailcat's `direct` category for the tunnel path.

### Proposed remote telemetry

Start with one histogram, `unic.sync.lan_delivery.duration`. Use its count for delivery volume and record one sample per terminal delivery. Limit the attributes to direction, content mode and outcome (`confirmed`, `rejected`, `unconfirmed`, `cancelled` or `failed`). This yields at most 20 attribute combinations per resource. Outgoing duration begins at LAN route selection and ends at the terminal receipt or failure. Incoming duration begins at authenticated receive admission and ends at commit or failure. These measurements have different boundaries. Keep individual device, transfer, attempt, endpoint and credential data out of the metric. Reuse the existing metrics collection interval and host consent. Add no per-transfer remote logs, product events or extra spans.

Keep the new metric disabled until the telemetry budget owner approves short-window and billing-period limits. Verify the shared ingestion cutoff across concurrent clients, versions, retries and signals before enabling it. A series count, batch interval or SDK queue bound does not provide a project-wide billing limit. See the [billing safeguards](../contracts/observability-contract.md#11-telemetry-billing-safeguards).

### Acceptance

Reuse the CLI fault and mixed-route processes. Verify that the local audit API and JSONL export agree about route, outcome and lifecycle timing. Cover a policy rejection before body read, mismatched pin, cancellation, revocation, failed LAN candidate with fallback, resumed bytes, and a lost receipt recovered by lookup. Assert that the lookup has one original receiver commit. Check exports for prohibited data. For diagnostics, reuse a local HTTPS OTLP receiver to verify local-only log exclusion, remote opt-out, valid categorical outcomes, single terminal samples, bounded cardinality and delivery independence when the exporter is unavailable. Test the remote metric using an isolated receiver before considering a production enablement.

The existing-field fixes can use the current audit contract. The optional path object, diagnostics contract, and remote aggregate require approval before implementation. Remote enablement also requires the separately verified billing limit.
