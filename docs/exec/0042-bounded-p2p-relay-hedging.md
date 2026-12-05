# Phase 1 bounded P2P and Relay hedging

## Scope

Implement small-payload hedging and release of unused Relay quota. The Desktop and Mobile hosts use the Engine policy through their existing interfaces. Large-file continuation is a separate phase. The decision records the design rationale. This plan records the implementation sequence and evidence. [Decision 0042](../decisions/proposed/0042-bounded-p2p-relay-hedging.md)

The draft committed as `5196ccf54bac96ba59f1c41bd01ba21cf65df3a8` forms the Engine work base. The Relay work starts from the verified official Worker repository. Record both final source identities when running the joint acceptance.

## Integration sequence

1. Add the Relay endpoint `POST /v1/relay/mailboxes/{mailbox_id}/reserved-transfers` for the existing envelope and presigned single-chunk response. Keep subsequent operations on the existing transfer routes.
2. Reserve capacity using the active account authority. Bind the reservation to its transfer identity, mode, payload hash, and quota month. Settle committed ciphertext and release uncommitted capacity once. Keep Cloud settlement off the transfer request path.
3. Add negotiated Engine support for the same logical delivery over P2P and the reservable Relay endpoint. Use authenticated receive progress to schedule small-image backup work. Use the commit receipt for text. Converge both candidates on one committed receiver outcome and allow a bounded lookup on a replacement connection.
4. Verify the two changes independently. Then run both Engine processes against the isolated Worker and account ledger to verify the combined behavior. Carry the final guarantees into the live contracts after checking the implementation.

## Failure inventory and acceptance

| Case | Required behavior |
| --- | --- |
| Healthy P2P and a shared slow uplink | Progress can keep the eligible image on P2P. Record both routes, duplicate and control bytes, commit and sender timing, and any Relay charge. |
| P2P body stalls after receive admission | Relay can finish the same delivery. Concurrent validation and a late or failing P2P copy leave exactly one history row, original bytes, and no leaked work. |
| P2P commits while Relay is reserving or uploading | Cancellation stops unnecessary Relay work. If no Relay chunk committed, the balance recovers the entire reservation. Cleanup handles a delayed create response and a late upload. |
| Relay commit races with cancellation or expiry | One durable outcome controls settlement. An accepted chunk stays chargeable. A canceled uncommitted chunk stays unpublished. Replays do not alter the result. |
| Lost result and successor session | The sender can confirm the authenticated original outcome. Unknown, pending, mismatched, expired, or unauthorized results cannot confirm a commit. A receiver restart preserves the accepted result within retention. |
| Peer or Relay lacks the capability | Preserve compatible P2P and existing offline Relay. A refused hedged create cannot fall through to full-charge create. |
| Relay rejection, exhausted quota, or concurrent admissions | Rejection leaves the healthy P2P route usable. Holds consume balance until finalized. Concurrent targets cannot oversubscribe the account. |
| Repeat create, delete, consumption, or commit | Charge or release at most once. Existing full-charge requests keep their semantics. A release from an older UTC month cannot increase the current month's balance. |
| Restart, settlement outage, or authority transition | Persist enough state to retry after recovery. Forward only finalized positive usage to Cloud. Prevent a transition from losing active reservations or allowing two writers. |
| Cancellation, user discard, or revoked trust | Bound all route and result work. Late results cannot override authorization. Release both paths' temporary resources under their existing ownership. |

Produce a repeatable process acceptance receipt with fixture hashes, exact source revisions, raw route and ledger results, and commands. Keep the first unexpected failure and limit retries. Use real Engine commits and the isolated Worker ledger for joint acceptance. A synthetic ledger can support Engine testing. It cannot establish Worker accounting.

Physical-device, native clipboard, real mobile-network, and production rollout checks require their own evidence.

## Isolated Relay acceptance

Relay commit `165544131e06f74b8d7824e05767a7312c99ea12` passed eight focused Worker and Durable Object end-to-end cases. The full Worker test suite passed 72 cases. The focused receipt JSON has SHA-256 `a5148bcd3e7d947ddf5636583ab77436035d789fd119a148629f7da0bd026c3d`.

Canceling a staged 35-byte transfer restored all 35 bytes of available quota. Canceling or acknowledging a committed transfer retained its 35-byte charge. The settlement fixture observed one positive debit in the original UTC month. Restart, a lost settlement response, concurrent admission, cancellation during object copy, and expiry were covered.

Run the following from `deploy/cloudflare` at the Relay commit with Node 22.23.4.

```sh
npm ci --no-audit --no-fund
npm run cf-typegen
npm run typecheck
npm test -- test/local-quota-e2e.test.ts -t '^.*0042 ' --reporter=json --outputFile=reserved-e2e.json
npm test
```

The Worker used local SQLite-backed Durable Objects, an S3 fixture, and a Cloud settlement fixture. The first launch with Node 22.4.0 did not start because a native package binding was missing. The final run used Node 22.23.4. Joint Engine and Worker acceptance, Cloud D1, and live object storage require separate evidence.

## Isolated Engine acceptance

The Engine implementation is `4cba82068d5205f8ae9a941e63d4ab89a8ae997e`. Its candidate head is `0644b32393756cdca2b06b59af73df2dcc5e96d0` after the architecture verification stamp. Two independent Engine processes used real Tailcat over a local DERP and the reference Relay. The delivery suite passed 28 cases with the Go race detector. Four additional cases covered a legacy capability and a disabled Relay.

The reference accounting wrapper recorded 65,292 unused ciphertext bytes released. This covers upload cancellation, a withheld create response, receiver discard, and binding pause. The production Worker accounting is outside that receipt. The Engine and service builds passed. Clean-checkout documentation validation passed with five architecture staleness warnings. The original checkout has relative links from a retained session attachment that fail its local documentation check.

## Joint acceptance boundary

Test actual Worker admission, encrypted object transport, and ledger outcomes with both Engine processes connected. Include the distinct case in which DELETE reaches the Worker before the original reserved create request. A DELETE against an unknown transfer in Relay commit `165544131e06f74b8d7824e05767a7312c99ea12` returns success without recording a cancellation. An accepted late create can then hold quota until expiry. Exercise the order with a server-side barrier and require that the canceled delivery cannot acquire quota after the cancellation is confirmed.

The Worker reproduced the early cancellation race at the original Relay commit. DELETE returned 204, late create returned 200, and 35 bytes remained held. Relay commit `6a01523dc37a61b7d8df37fe8fea0eed5de2c059` fences late creates for the authenticated sender. The sender uses `X-Unic-Relay-Reservation-Cancel: 1` on the existing DELETE endpoint. An echoed header with HTTP 202 confirms pre-cancellation without a release. An echoed header with HTTP 204 confirms an existing reservation reached terminal accounting. A late create from the same sender receives HTTP 409 with `reservation_cancelled`.

The isolated TLS fixture is Relay commit `3eace2d7a8714c2ed9fcc563317a28016163e217`. Its README under `deploy/cloudflare/fixture/` describes startup, the Go smoke command, and injection into both Engine processes. The Relay suite passed 74 Worker tests. An independent Go smoke run from that commit verified the late create fence, full release before commit, retained usage after commit, and expiry. The independent result JSON has SHA-256 `24c9751945de048511cd56428df090a50f1389ba96766f5551ec14f840f072e6`. This is the standalone Go client result. The paired Engine run remains a separate acceptance item.

## Paired Engine and Worker acceptance

The integrated Engine commit `788d8e2d8266bb193e216284660785fabed23247` and Relay fixture commit `3eace2d7a8714c2ed9fcc563317a28016163e217` passed all 14 race-enabled scenarios again from the integration worktree. Each attempt used two independent Engine processes, local Tailcat over DERP, and real local Worker and SQLite-backed Durable Objects. The Worker used an isolated SigV4 object fixture and a Cloud settlement fixture.

Every attempt committed one receiver history entry with the expected hash and returned a verified receiver receipt. There were zero calls to the old full-charge create. Four uncommitted attempts released 32,646 ciphertext bytes in total. Four committed attempts retained 32,646 ciphertext bytes in total and each settled once. The real Worker rejected insufficient quota. A missing reservation endpoint was injected at the client transport to verify safe fallback to P2P.

Use Relay's fixture README to start the loopback service. Set `UNIC_0042_WORKER_READY` to the fixture's private readiness file, `UNIC_0042_WORKER_RESULTS` to a new output file, and use a canonical temporary directory such as `/private/tmp` on macOS. Run `GOWORK=off go test -race -run '^TestPhase1WorkerE2E$' -count=1 -timeout=7m -v ./engine`. The integration worktree's raw 14-row receipt has SHA-256 `b826823789dbf18d7c4efe3e3c8b4268b417c1435fdb07c753824bdb9f4808cf`.

The evidence does not establish physical-device latency, native clipboard behavior, production Relay or Cloud usage, real COS/R2, or the next phase's large-file behavior.

## Cleanup and progress boundary acceptance

The cancellation suite at Engine commit `2e9f73e2b315eabb67d3eaf6db1bfa5edee4a9ed` passed six race-enabled cases. A missing echo on HTTP 204 and an injected HTTP 503 both left the Engine cleanup result unconfirmed. The Worker had received DELETE and reclaimed the hold in those cases. A DELETE blocked before the socket hit the two-second deadline. The hold remained at the first observation. Every case preserved the successful P2P receipt and made zero ordinary create requests.

The progress suite paces the same 15,694-byte PNG in 1,024-byte writes with 120 ms between writes. Both cases use the real receiver and produce ascending consumed offsets. With those frames delivered, the P2P operation took about 1.84 seconds and made no Relay create. With those frames dropped in the transport, the Engine made one reserved create. A storage barrier kept the full P2P body and the winner the same. Cancellation returned the unused hold. Each case produced one matching history entry.

The first supplementary runs stopped short of checking the final state because they expected every uncommitted receive announcement to be removed before its envelope deadline. The corrected cleanup test separates an idle assembly from owned receive slots, staging files, and active claims. The original failures are preserved with the cancellation evidence.

The final race-enabled matrix at Engine test commit `147b75c9d77e16e70113aaad3bb840fcbefc8c8d` and Relay fixture commit `3eace2d7a8714c2ed9fcc563317a28016163e217` passed 22 of 22 cases in one run. Every case produced one verified history entry and used the original bytes. All 22 cases avoided the ordinary create path. Run the paired command above with no case filter for this matrix. The raw NDJSON SHA-256 is `ef155ab251222adcdee1506ee6ef7f2fa1d6c49ff1af140eae98da32dd842a91`. The scoped Go race suite, host headless build, and Windows AMD64 headless cross-build also passed. These builds do not establish platform runtime acceptance.

A separate real-time expiry case at Engine test commit `2e9f73e2b315eabb67d3eaf6db1bfa5edee4a9ed` also passed with the race detector. The fault kept DELETE off the network. The original 15,968-byte hold remained after the client timed out. The account released it 427 ms after the original envelope expired. Releasing the buffered PUT after expiry produced one staged object. The cleanup alarm removed it by 60.244 s after expiry. The account recorded zero usage and no Cloud settlement. Both Engine processes kept the original single receiver commit. The fixture account was never reset during the observation.

Reproduce with the same loopback fixture, `UNIC_0042_WORKER_CASES=cancel_expiry`, and a fresh results path. Allow `-timeout=13m` for the production envelope deadline and object cleanup alarm. The raw expiry receipt has SHA-256 `4ccace46e7babec27d5b593c661aa06a1dcd86fb4d124a282566175daacc0fa9`.

Phase 1 is complete for local code and process acceptance. Physical-device timing, native clipboard application, mobile weak-network behavior, official quota, and production deployment remain separate.

## Phase 2 local process acceptance

Two independent Engine processes exchanged files through real Tailcat sessions and a loopback DERP. The reference Relay exercised signed create, presigned PUT and GET, chunk commit, WebSocket catch-up, and owner consumption ACK. The process fixture injects failures at framed writes and on specific local Relay requests. Each scenario compares the complete receiver file SHA-256 with the deterministic source fixture. It also checks receiver history uniqueness, the stable envelope, staged resource cleanup, and the expected route and receipt.

Run from the repository root on macOS. Each invocation needs a fresh receipt path.

```sh
receipt_dir=$(mktemp -d /private/tmp/unic-0042-phase2.XXXXXXXX)
TMPDIR=/private/tmp GOWORK=off UNIC_0042_PHASE2_RESULTS="$receipt_dir/receipt.ndjson" \
  go test -race -count=1 -timeout=8m -run '^TestPhase2ProcessE2E$' -v ./engine \
  > "$receipt_dir/race.log" 2>&1
shasum -a 256 "$receipt_dir/receipt.ndjson" "$receipt_dir/race.log"
```

The first reference run delivered all 14 files. Three tests failed because the sender also attempted to delete the transfer after the receiver acknowledged consumption. The correction leaves normal consumption cleanup with the receiver. The first receipt SHA-256 is `d0b31b3ee6366395c7681362d4195cfaa0545dcf0857b9a3cf2c72166c8d91c4`. The first restart test also failed (receipt SHA-256 `c3130e30c301d5b258f1091d27d0cf7637584be4541208e61ca82c582d139f6c`). The new process received the result query but lacked an envelope-bound commit record. The deduplication transaction now stores that binding. A targeted restart run and the integrated 16-case matrix subsequently passed.

The final reference run passed 18 of 18 scenarios with Go 1.27.4 on macOS ARM64. It built the working-tree source over commit `b5dc000e57084897282e65e6aa034b73d08e388a`. The tracked Go diff SHA-256 was `ed203125d861adf7475d85a3b57e52732a57aafb1872a751eadeca00bfb754a5`. The before and after source inventories, including new Go files, matched. The source inventory SHA-256 was `69ebca1df6a14e018ecaeb87c297c1a504ec386da74dc81738ce3206e8296523`. The raw receipt SHA-256 was `656a055e010b6e3c4d17f0a5fc6840134057a0c307400e5156f7dca5cb9d1f94`.

All transfers created one matching receiver history entry. The run reported 13 P2P routes, four hybrid routes, and one Relay route. Sixteen targets reported `remote_received` and two reported `relay_stored`. Each healthy file and the Relay-disabled delivery made zero Relay HTTP requests during transfer. The restart test recovered the final receipt without any Relay transfer work. Its new receiver process made independent mailbox startup and reconnect requests. After an HTTP 429, one recovery chunk took 4.020 seconds over P2P and the transfer still committed without a Relay PUT.

Across the matrix, Relay PUTs carried 6,812,088 ciphertext bytes. Two cases overlapped one chunk each, for 1,310,752 duplicate ciphertext bytes in total. The sender and receiver probes observed 27,009 and 13,917 control-frame bytes respectively. The receipt records each scenario's payload hash, route, observed timing, transferred indices and cleanup state. Reference Relay measures object state and transport bytes. Worker quota is measured separately below.

| Observation | Samples | P50 (ms) | P95 (ms) | P99 (ms) |
| --- | ---: | ---: | ---: | ---: |
| Receiver history commit | 18 | 750.111 | 5,599.350 | 5,599.350 |
| Sender terminal state | 18 | 830.212 | 5,599.384 | 5,599.384 |

The timings use nearest rank, with one sample per distinct fault scenario. They include polling delay. They describe this loopback fixture and do not measure production latency.

The race-enabled Engine, store, session, wire, Relay crypto, and Relay client regressions passed on the same source. The reference Relay package built and has no direct test files. The process matrix exercised its Relay server.

### Isolated Worker accounting

Use the unchanged Worker bundle from Relay revision `300407ad487cc0a1b09358edcbff157ded27f226` and Node 22.23.4. The release-path source and dependency lock matched Relay revision `9206be4ded7708f72f4642b1a014cf8b1658b409` at verification. The final Worker bundle SHA-256 was `13564b1a3a3ffffb37beb11c84798c40b495d1e3ffa63ee9b1f4b2263bbf8584`. The bundle contains build-directory path comments, which can change its digest between fixture directories. SQLite-backed Durable Objects and the fixture's SigV4 object endpoint handled real Worker requests. The local TLS fixture originally returned HTTP 426 because it stripped WebSocket upgrade headers. Apply the [fixture bridge patch](../../e2e/syncpath/relay-fixture-websocket.patch) only in an isolated copy. It forwards WebSocket traffic to the loopback Worker while preserving the signed URL and production Worker code.

Run `npm ci --no-audit --no-fund` in the chosen Relay checkout's `deploy/cloudflare` if its dependencies are missing. Then run the following from the UniClipboard repository root. Set `relay_checkout` to the absolute path of the isolated Relay checkout.

```sh
relay_fixture="$relay_checkout/deploy/cloudflare"
worker_run=$(mktemp -d /private/tmp/unic-0042-worker.XXXXXXXX)
mkdir -p "$worker_run/bridge/fixture"
cp "$relay_fixture/fixture/server.mjs" "$worker_run/bridge/fixture/"
ln -s "$relay_fixture/fixture/worker.mjs" "$relay_fixture/fixture/storage.mjs" "$worker_run/bridge/fixture/"
ln -s "$relay_fixture/src" "$relay_fixture/node_modules" "$worker_run/bridge/"
patch "$worker_run/bridge/fixture/server.mjs" < e2e/syncpath/relay-fixture-websocket.patch
node "$worker_run/bridge/fixture/server.mjs" "$worker_run/runtime" > "$worker_run/worker.log" 2>&1 &
worker_pid=$!
trap 'kill "$worker_pid" 2>/dev/null || true' EXIT
for attempt in $(seq 1 100); do
  [ -f "$worker_run/runtime/ready.json" ] && break
  sleep 0.1
done
test -f "$worker_run/runtime/ready.json" || exit 1
TMPDIR=/private/tmp GOWORK=off UNIC_0042_WORKER_READY="$worker_run/runtime/ready.json" \
  UNIC_0042_PHASE2_WORKER_RESULTS="$worker_run/receipt.ndjson" \
  go test -race -count=1 -timeout=3m -run '^TestPhase2WorkerE2E$' -v ./engine \
  > "$worker_run/race.log" 2>&1
shasum -a 256 "$worker_run/receipt.ndjson" "$worker_run/race.log"
```

Healthy P2P made zero Relay transfer requests and used zero quota. When the sender measured low progress, P2P supplied chunk 0. Relay PUT, commit, and receiver GET used only indices 1 through 3, for 785,704 uploaded ciphertext bytes. The ledger and asynchronous settlement each recorded 1,047,864 bytes for the full envelope. The run ended with zero held quota and one receiver consumption ACK. Both files committed once and returned `remote_received`. The final Worker run passed both cases with the race detector. Its receipt SHA-256 is `3bca5ebcb84a81e25d3bcb56b1ddd35a383bc8b66b26682944729ef996d842f4`.

Physical devices, native clipboard application, production Relay, live object storage, and representative shared-uplink latency remain outside this receipt.

## Send-time liveness and confirmed progress acceptance

The process fixtures run two independent Engines over Tailcat and a loopback DERP. They check the reported route, receiver history count, fixture SHA-256, sender receipt, and bounded cleanup. The Worker fixture uses the isolated Relay bundle, SQLite-backed quota ledger, and local object endpoint described above.

Run the local process and integration checks from the repository root on macOS. Use a fresh receipt path. The log archive test also checks the local `INFO` queue, route, and first receiver progress records.

```sh
receipt_dir=$(mktemp -d /private/tmp/unic-p2p-recovery.XXXXXXXX)
TMPDIR=/private/tmp GOWORK=off UNIC_0042_E2E_RESULTS="$receipt_dir/phase1.ndjson" \
  UNIC_0042_PHASE2_RESULTS="$receipt_dir/phase2.ndjson" UNIC_E2E_ARTIFACTS="$receipt_dir" \
  go test -race -artifacts -outputdir "$receipt_dir" -count=1 -timeout=8m \
  -run '^Test(Phase1EngineE2E|Phase2ProcessE2E|TailcatConnectedPublicationDeliversEverything|HybridRelay0040.*|RelaySendDiagnosticsE2E)$' \
  -v ./engine > "$receipt_dir/race.log" 2>&1
shasum -a 256 "$receipt_dir/phase1.ndjson" "$receipt_dir/phase2.ndjson" "$receipt_dir/race.log"
```

The original sender failed the new cases for a delayed first chunk ACK, cumulative ACK recovery, continued progress, and idle-session probing. In the first regression run, the send-time probe also waited on session publication. The normal dispatch barrier now handles that race. A later process run showed that the disconnect fixture cut the connection before the first ACK could reach the sender with the two-chunk window. The fixture now waits for the slot opened by chunk zero's ACK and loses the next unconfirmed chunk. The diagnostic fixture now checks the receiver receipt for its online send and the storage receipt for its offline sends.

The reverse-handoff fixture held an active P2P chunk write and returned an HTTP timeout to another upload. An overlay with the original Relay sender closed the active P2P session. The corrected sender completes recovery on that session. The `phase2_worker_stall` Worker case holds the P2P body after the first confirmed chunk and checks sparse upload with full-envelope accounting.

The verified run used Go 1.27.4 on macOS ARM64 and the working tree over `fbc2b200f2b93ae9c65a28ecf60e89334c474720`. The tracked Go diff SHA-256 was `815c64b9b037fb1627fa41086c8fd9bd0f3441a4061642f39a4b932316a3822f`. The added `engine/peersend_log.go` SHA-256 was `bcd288e2beabd711d09c7a4260d21b587cd593bccfd395b90796ecdca26caefc`.

| Race-enabled scenario group | Passed | Receipt SHA-256 |
| --- | ---: | --- |
| Small payloads | 32 of 32 | `9f5046cdcaab227599c8c878bb3825f3affda77d0df04144be0795f5dba3e3e3` |
| File continuation | 25 of 25 | `86f82db8f498a9c33f70f060cfb6ed5f27a1e05064c9128f68789bc38aa2bfa1` |
| Isolated Worker accounting | 2 of 2 | `de2f2cc862b96761d1fa2f10d0a757256a183f931ca6204f3aab5cb73c6069ec` |

The half-open case reached the sender's Relay receipt in 1,033.3 ms and replaced the session. The session with a measured RTT of 252 ms delivered over P2P with zero Relay requests. The cooldown case first chose Relay, then chose P2P immediately after a matching pong. Text and PNG each completed on the original P2P session after the Relay attempt expired. The local diagnostic archive contained the expected `INFO` records. All six reverse-handoff cases and the connected-publication case passed.

The isolated Worker bundle SHA-256 was `aa140554bf7ce6cd4574d4cfd6952e4ba77f8c6a39eb06c3f9ca48813c590148`. Healthy P2P used zero quota. During the stall, Relay uploaded 785,742 ciphertext bytes and the Worker charged 1,047,902 bytes for the signed envelope. The fixture verified one commit with the expected file hash in each case. It exercised the local transports and ledger. Physical devices, simulators, and production Relay remain outside this run.

The original red process receipt SHA-256 was `90b999ebe08e9de365695e0a84619b01a893c95eac2d34fcb73f6ea60caf1a53`. The reverse-handoff baseline failure log SHA-256 was `3df263ec07eaf8c00486d99e024758341af3e13ed1dd7e6304fa3cbce3d27cf0`.

Docs-Verified: docs/architecture/pipeline.md
