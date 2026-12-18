# Phase 6 file transfer evidence

This record follows the [phase 6 checks](0058-independent-lan-direct.md#phase-6--complete-files-native-acceptance-and-cutover) for [#3320](https://github.com/UniClipboard/UniClipboard/issues/3320). A passing process run does not establish device or rollout readiness.

## 6.1 — Baseline and approval

The starting revision was `21d5948b65e885f4fafab79d4b52317619824185`, with a clean tree on 2026-12-18. The previous phase merged at `d92d5d48962a52083f137449ac904becf652b301`. The first probe added only the [two-Engine file scenario](../../engine/nearby_files_e2e_test.go) and fixture setup. Both roles ran locally on macOS arm64 with Go 1.27.4. The role names identify the simulated peers, not operating systems. No host clipboard, plugin, cached introduction, preloaded binding or development relay participated.

Each pair used two new profiles, two separate host inboxes, interactive protocol approvals on both sides and a closed pairing window before sending. On macOS the test binary ran under the following outbound sandbox. UDP multicast discovery remained available. This is process isolation, not physical WAN isolation. Build before applying the sandbox.

```sh
export TMPDIR=/private/tmp GOMAXPROCS=4 UNIC_LAN_E2E=1
out=$(mktemp -d)
go test -c -o "$out/peers" ./engine/nearby_e2e_test.go ./engine/nearby_files_e2e_test.go
policy='(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote tcp "localhost:*") (remote udp "*:5353"))'
sandbox-exec -p "$policy" "$out/peers" -test.v -test.count=1 -test.timeout=265s -test.parallel=2 -test.run '^TestNearbyFilesEndToEnd$'
```

The first binary had SHA-256 `e16e494caa4eb1ee751073230166a16f8d700e2cab59f1c2368ec34f4647a167`. Its first pairing initiator was the Mac role. Both directions ran before the suite stopped on failure. A diagnostic variant printed only SDK error codes. A build-only overlay then counted successful clipboard grants and commits, file offers, accepted file grants, data opens and file completions. The instrumented binary had SHA-256 `28c78b1114a6b1d6a956dfffa5df580fbe4e225e835574759e344fd8d2af48f9`. It reproduced both failures. Counts below are **per direction**.

| Input at the 64 B test limit | First result | Received history rows | Verified receipts |
| --- | --- | ---: | ---: |
| Text, PNG, ordinary 64 B file | Three single-target `lan_direct` sends | 3 | 3 |
| 0 B, 1 KiB and 4 MiB + 1 B batch | `unsupported` before registration | 0 | 0 |
| Nested tree with a 65 B file and empty directory | Submission error, diagnosed as `sync_disabled` | 0 | 0 |

The overlay counted six clipboard grants and six commits in total. No separate file offer, grant, data open or completion occurred. [Delivery](../../engine/internal/delivery/service.go) included the approved nearby offer for clipboard content. The old file dispatcher only accepted a plugin-backed peer coordinator. [Directory preparation](../../engine/internal/submission/directory_prepare.go) stopped even earlier because it required an installed backend before checking the byte budget. Both paths excluded an independently authorized peer.

The maintainer approved the following protocol scope on 2026-12-18 after reviewing the reproduction and the Engine, identity and file-control clauses.

- Negotiate the optional file capability on a new stream of a mutually authorized primary. Bind fresh challenges, version and roles to the signed session transcript. Send no file details before negotiation succeeds. Retain the deployed hello, compatibility version, clipboard path and production timeouts. Never retry through another provider after independent selection.
- Keep one data reconnect under live control. Permit at most one control replacement before an offer or after affirmative, authorized proof of retryable non-publication. Retain the logical transfer ID, renew data credentials and query uncertain results first. Keep only minimal private retry state for an explicit retry of the same history and grant. Never automatically resend at startup. This approval does not authorize cutover.

### 6.1.2 — Released control and assisted regression

Inspect the accepted Desktop and CLI sources behind the local joint release tags. Numeric compatibility, pairing, control capabilities and the host inbox callback are distinct requirements. The table describes negotiation in either direction with the candidate. Only rows explicitly exercised below have process evidence.

| Peer source | Known capability | Expected file path |
| --- | --- | --- |
| Stable 2.0.0–2.3.0 | No LAN file capability | No oversized transfer. Ordinary traffic follows negotiated permissions. |
| Stable 2.4.0, `179a81f579`, Mobile 3.5.0 builds 237–238 | `lan_direct_v1` | Exact authorized compatibility session, no introductions or result lookup. |
| Stable 2.5.0–2.5.2, accepted sources `5c47b99677`, `65c5e4080b`, `6e8d79cabb`, Mobile 3.6.0 builds from 239 | Adds `lan_endpoint_v1` | Introduced control and lookup or exact compatibility session. |
| Published Desktop 2.6.0 build 4, Mobile 3.7.0 build 251 | Adds independent identity and isolated clip code | No negotiated independent file stream. A numeric compatibility report does not supply one. |
| Phase 5, `d92d5d4896` | Independently approved ordinary clipboard stream | Ordinary traffic remains eligible. An independent file probe cannot reveal metadata to the older responder. |
| Two phase 6 peers | File control v1 on an approved primary | One authorized stream per exchange. No secondary backend after a failed probe. |

Use the [assisted commands](0058-independent-lan-direct.md#61--capture-the-gap-and-review-protocol-boundaries). The pre-introduction test daemon was built with `-tags unic_e2e` at `4c5b57b602a0c09f6a237b0f8fd93dbcd7a51617`, SHA-256 `dd52f1d6c0cb95004811e8585685f6907d11f93d5a708fb80e10d5046e491560`. It is a source proxy. It does not prove an installed released pair.

- The assisted directory and file runs passed on the baseline. The clipboard behavior passed, but editing the new Engine fixture during the run invalidated its source manifest. A fixed checkout passed that case and the mixed direct and relay controls.
- The old receiver rejected the opt-in audit setting. A second wait on its already consumed exit caused the original five-minute timeout. With the audit key removed, the old daemon still rejected the newer database created by the current CLI. Keep the isolated empty-profile receipt and let the old daemon initialize its own database. The wrapper now consumes each process exit once.
- A mismatched pin correctly prevented receive admission and publication. The audit assertion expected the obsolete generic transport error. The current mapping emits `lan_unreachable`. Check the exact operation, failed status, route, reason and empty receipt.
- Two fresh runs on the fixed baseline passed the legacy and file-fault suites (23.438 s and 23.991 s including harness build). The legacy direction was current sender to old receiver. The independent scenario and native gates remain separate.

## 6.2–6.3 — Device queue and independent control

The first queue-only build (`a336b9d9bff203452023a96a688b535eb2cfe6840170566f1d85ddb0d661fdd6`) reached a single independent LAN target in both directions for both content groups. With no signed file exchange yet, the four targets reported unsupported and committed nothing.

After negotiation, the two pairing initiators each ran text, image, ordinary file, batch and tree in both directions. The sender required one LAN target and a remote receipt. The receiver checked local history, the host inbox and the payload. There were 20 receipts with matching receives, including eight on the separate file path.

| Execution | Binary SHA-256 | Elapsed | Observation |
| --- | --- | --- | --- |
| First working exchange | `f130ef9994c7c65c78d0d65f052cbd79491804f6838ddef66564b003d50cc077` | 7.40 s | Both roles, pairing closed |
| Restart before submission, race detector | `3fc8dbdea9273ed49fa3682f7d48c1bac700a5bb533f801c45233301d672b111` | 9.67 s | Fresh authentication after reopening both profiles |
| Listeners stopped after pairing | `9317b597ed2906b329195f6ede554bfcde1aa18d2839d721a7953ab57eb3e289` | 7.05 s | Existing primary, no new control dials |
| Engine-wide permits, race detector | `fe038f943ea301a9d7b08918a8c78b39697ffa219f625127027fa8188ee937ec` | 9.41 s | Same 20 exchanges |

The first policy run took 95.58 s and passed 26 cases per sender, including explicit history sends, receiver restrictions, automatic directory policy and 0 B, 64 B and 100 MiB limits. Its binary SHA-256 was `69590acc557d04adeaed93809ef8a0a2771b3dbdfb5f4daaddc3830ef5365a94`. Set `UNIC_NEARBY_POLICY_E2E=1 UNIC_NEARBY_POLICY_LARGE=1`, add `engine/nearby_policy_e2e_test.go` to the build above and select `^TestNearbyFilePolicyEndToEnd$` with `-test.timeout=45m`. To check listener withdrawal, generate the existing overlay with `python3 engine/testdata/nearby-overlay.py "$out"`, build the two original files with `-overlay="$out/overlay.json"` and set `UNIC_NEARBY_STOP_LISTENERS=1`. Use `UNIC_NEARBY_RESTART=1` for the cold reopen run.

## 6.4 and 6.5.1 — Size, data path and interruption controls

For the two standalone Engines, add `engine/nearby_sizes_e2e_test.go` to the initial build. Use `UNIC_NEARBY_SIZES=all`, `-test.run '^TestNearbySizesEndToEnd$'`, `-test.artifacts` and `-test.timeout=45m`. Use fresh directories for artifacts. The initial run with binary `868f51f329fc0b6c93340758e57d88cc9ed3a96f526ea8d2069597c1bab5c81a` passed in 241.16 s. It included two pairing initiators and both directions. The mixed batch included zero bytes, 1 KiB and the three sizes around 4 MiB. The other groups covered 100 MiB plus one byte, 1 GiB, 4 GiB plus one byte and two colliding trees with 2,050 files. Each largest file used 1,025 chunk requests. The post-receipt duplicate window was one second. Peak concurrency instrumentation was added after this first build.

Build the [data fault overlay](../../engine/testdata/nearby-data-faults.py) in a fresh empty directory. It instruments the test HTTP endpoints only. Use the same sandbox and the following extra inputs.

```sh
python3 -B engine/testdata/nearby-data-faults.py "$out"
go test -c -overlay="$out/overlay.json" -o "$out/peers" ./engine/nearby_e2e_test.go ./engine/nearby_files_e2e_test.go ./engine/nearby_data_e2e_test.go
sandbox-exec -p "$policy" "$out/peers" -test.v -test.count=1 -test.timeout=6m -test.parallel=2 -test.artifacts -test.outputdir="$out" -test.run '^TestNearbyDataFaultsEndToEnd$'
```

The first instrumented run (`159fd46c0782e80d3d8b4c5e3517b09ac5164ba61411e2bdcf7e8e12766bb246`, 60.76 s) exercised 16 cases in each direction with the Mac role initiating pairing. It covered receiver dial, forced reverse, both unavailable, mutual pin failures, expiry, wrong token and wrong transfer ID in forward and reverse. The 45,000,000-byte interruption cases reused the same control and credentials on the first reconnect. A second interruption returned failure without publication or commit.

| Data interruption | Bytes revalidated and reused | Bytes retransmitted after one interruption |
| --- | ---: | ---: |
| 10% | 4,194,304 | 305,696 |
| 50% | 20,971,520 | 1,528,480 |
| 99% | 41,943,040 | 2,606,960 |

### Six peers and simultaneous transfers

Run `UNIC_LAN_E2E=1 UNIC_NEARBY_MULTI_E2E=1 go test -count=1 -timeout=6m -artifacts -v ./engine -run '^TestNearbyMultiEndToEnd$'` on a private LAN. Here the same loopback-only TCP sandbox applied. The first execution reached the final counts but counted the discarded download's private directory as a published root. It had zero adoptions. The corrected check reads the ownership marker, counts the staging directory separately and still rejects any other extra entry.

Both fresh executions passed, one with the race detector (6.68 s, `2de1fb8acd84f31b8de267e112c298ce562622488af6b9402f9267ad585d58ef`) and one without (2.04 s, `d9a35721beaa624ad948f50ff2e4460bcab38fdec6da3924c49143f1e7c37545`). Each held four outgoing transfers and one reverse transfer. The two overflow checks read no bodies. Both short texts were applied without echo while the five pulls waited. The test discarded one receive, reused both released slots and required the other three pulls to finish. A history send to two devices reported one receipt and one unreachable device. The one-second observation window ended with 13 queue starts, seven file commits and two ordinary receipts.

### First full data and compatibility controls

The full data overlay at `d1fa9cdc2` ran in 119.91 s. Binary `31dd3220202af671b39e5e1a4471150dabfd41e1ce21a40aac0ce75c119dd727` passed 64 transfers with both pairing initiators. The fixed `4a0bf17a7` checkout passed all six assisted groups in 117.649 s, including the directory script, clipboard, cutover, legacy, file fault and mixed route cases.

### First macOS and iOS Simulator run

Use `UNIC_NEARBY_FILES=1 UC_MDNS_SIMULATOR_ID="$reserved_id" bash engine/testdata/nearby-ios.sh`. Require a dedicated, shutdown simulator. The first device selection found no idle booted target. The host reservation then created one disposable simulator and removed it on exit. The local-only toolchain selection failed before boot because the installed Go was 1.27.3. Automatic toolchain selection used the required 1.27.4 on macOS 27.2.1, Xcode 27.2, iOS 26.5 simulator. A fresh simulator ran `d1fa9cdc2`. The two independent Engine processes used a real LAN session with four approvals and 20 remote receipts matching 20 commits, including eight separate file transfers. macOS SHA-256 `5fb574b7f000adf5ef382d4f2dbbe09911dd9956c5bbba9cdf7734622ac408f1`. Simulator SHA-256 `add9af23d3a6be838a665607c6724581716defdf6e8278c7e3c63ed18e4156be`. Verified shutdown and deletion. This is same-host Engine evidence. There is no physical WAN isolation or OS application evidence here.

## 6.5 — Recovery on independent file streams

The first control run on 2026-12-18 used binary `60c5b0832d61199e390a93c93fd4ff8757172054067f4a66c3d9497e78866e97`. Suppressing both the post-commit receipt and its query reply left a timeout. Retrying the original history item allocated another ID. The receiver published the 65-byte file twice and committed twice. A pre-offer interruption and an interrupted pull also failed to recover. Adoption failure left one publication, zero commits and no receipt.

The maintainer approved the independent v1 `lan_file_resume` reply on 2026-12-18. The receiver needs retained proof of the same live grant and transfer before publication starts. Only one matching offer may follow on that stream. This does not change the bridge, identity handshake, compatibility version or rollout status. See [file control](../contracts/sync-backend-contract.md#file-control).

An intermediate binary (`f97b92590b12ed439d4d29819eb0e806d8cfbf43c852d592830d8274d5bc9e75`) issued two offers and two queries after a mismatched acceptance. No body reached publication. The sender had treated stream loss as sufficient after a positive query. Automatic recovery now also requires the first matching acceptance. The corrected runs made one offer and one query.

Both sending directions passed on fresh profiles. Each sender also initiated pairing in its run. The first sixteen cases ran with the race detector in 93.30 s and without it in 75.00 s. The disk-space case and the extended two-interruption cleanup check passed separately in 9.42 s and 9.85 s with the latter under the race detector. These are functional run durations. Other isolated work overlapped.

| Intervention | Observed per sender |
| --- | --- |
| One or two losses before offer | Two authenticated opens at most. One offer after the first loss. No offer after two losses. |
| Invalid challenge, expired offer, wrong acceptance or continuation ID | No publication or commit. Wrong continuation caused no second body. |
| Unavailable disk space | A synthetic 1 EiB offer reached the real reserve check. No acceptance or batch request. Sender received `resource_exhausted`. |
| Lost control after 16 MiB of 32 MiB plus one byte | Same ID, fresh token and certificate. Four digest checks, five chunk downloads, one publication and commit. |
| Two pull interruptions | Two offers, two queries, zero publications. One retained journal with seven-day expiry. After aging only its timestamp on the stopped receiver, startup removed that journal and owned stage. An unrelated lookalike directory survived. |
| Corrupt first checkpoint, reopen both profiles | Three fresh digest checks, six downloads including the damaged chunk, verified final bytes and one commit. |
| Lost completion | One query recovered the receipt. Only one batch POST. |
| Lost completion and query response, including reopening sender, receiver or both | One second idle before explicit retry. One offer, one POST, two queries, unchanged ID, one publication and one commit. The two Engines reopened their profiles inside a test process. |
| No query handler | First attempt and explicit retry remained unconfirmed. One POST, publication and commit. |
| Host adoption failure after rename | Initial attempt and explicit retry remained unconfirmed. One POST, one publication, zero commits and zero success receipts. |

## Local replay

Use the environment and sandbox from 6.1. Run each build in a fresh output directory. Repeat with `-race` on the Go build for the race check. The test-only overlay intercepts the real control writes, query handling and verified pull progress. It counts HTTP requests without recording their credentials.

```sh
out=$(mktemp -d)
python3 -B engine/testdata/nearby-control.py "$out"
go test -c -overlay="$out/overlay.json" -o "$out/control" ./engine
sandbox-exec -p "$policy" "$out/control" -test.v -test.count=1 -test.parallel=2 \
  -test.timeout=9m -test.artifacts -test.outputdir="$out" \
  -test.run '^TestNearbyControlEndToEnd$' > "$out/control.log" 2>&1
```

### Authorization, policy and alternate paths

Include `TestNearbyReceiptScopeEndToEnd` in the control selector. The three-profile fixture pairs each sender separately with one receiver. It suppresses the first completion of each transfer and queries one retained ID under three authenticated grants. Only the original sender received that result. Another authorized peer and the original peer after bilateral unpairing and new approval both received a refusal. Counts in each fresh run were three offers, three adoptions, three queries, one recovered result and two refusals. The test checks one body per source and the persisted target summary. Neither transfer IDs nor pairing material enter the report.

The initial queued cancellation case stalled at 524,288 bytes. The manifest sorts names by path. The blocked body sorted before the member that had to finish to release the test barrier. Prefixes now order those two fixture names. Both sending directions passed cancellation, revocation, unpairing, pause, receiver revocation, receiver pause, receiver file policy, replacement of the inbox and source change. The fixture retains a previously delivered file through these interventions.

The later full policy run with binary `4e472181ba8db44317f6364a3a68eec8b3f0d3e447b244c862b8b9305c6c2742` stopped the direction and offline groups before submission. The diagnostic build reported `unsupported` at all four refresh calls. [RefreshConnections](../../engine/internal/devices/pairing.go) requires a peer plugin. The independent fixture installs none. The corrected case waits for the actual trusted binding and its expected connection state without that plugin probe. It still verifies queue starts, target state, source reads, history, receipt and publication. The updated policy suite exercised 28 cases in each direction. See the separate race finding below.

The alternate-route fixture paired an actual TCP plugin alongside LAN. After removing the LAN primary it sent an ordinary file in each direction over TCP before and after the failure probes. Each sender's over-limit batch and tree both failed with `lan_unreachable`. During those failures the TCP send authorization, receive open and receive completion counts stayed at one per side. After the last positive control each count reached two. No additional receive or root appeared. This control cannot establish DERP or Relay byte totals.

```sh
out=$(mktemp -d)
go test -c -o "$out/peers" ./engine
export UNIC_NEARBY_POLICY_E2E=1 UNIC_NEARBY_POLICY_LARGE=1
export UNIC_NEARBY_MULTI_E2E=1 UNIC_NEARBY_REVOCATION=1
sandbox-exec -p "$policy" "$out/peers" -test.v -test.count=1 -test.parallel=2 \
  -test.timeout=15m -test.artifacts -test.outputdir="$out" \
  -test.run '^TestNearby(Files|FilesAlternate|Multi|FilePolicy|Revocation)EndToEnd$' > "$out/peers.log" 2>&1
```

### 6.6 — Mixed source and assisted compatibility

Both pairing initiators ran in two macOS processes. The phase 5 build uses only test file replacements. The phase 6 sender queued one over-limit target and received `unsupported`. The phase 5 sender rejected the over-limit selection before queueing. Each kept its local history item. Neither read the body, requested an inbox or opened a receive. Both sent and verified text and an ordinary file before and after refusal with the listeners stopped. Repeat the following with a fresh directory for each run.

```sh
set -eu
out=$(mktemp -d)
mkdir -p "$out/old" "$out/fixture/mac" "$out/fixture/ios"
git archive d92d5d48962a52083f137449ac904becf652b301 go.mod go.sum engine internal plugin plugins sourceapp |
  tar -xf - -C "$out/old"
for name in e2e files_e2e compat_e2e policy_e2e; do
  cp "engine/nearby_${name}_test.go" "$out/old/engine/"
done
git show 244cf40c3:engine/nearby_routes_test.go > "$out/old/engine/nearby_routes_test.go"
go -C "$out/old" test -c -o "$out/phase5" ./engine
go test -c -o "$out/phase6" ./engine
export UNIC_NEARBY_FIXTURE="$out/fixture"
set -- -test.v -test.count=1 -test.timeout=250s -test.run '^TestNearbyFileCompatibilityEndToEnd$'
UNIC_NEARBY_ROLE=mac sandbox-exec -p "$policy" "$out/phase6" "$@" > "$out/candidate.log" 2>&1 &
candidate=$!
UNIC_NEARBY_ROLE=ios sandbox-exec -p "$policy" "$out/phase5" "$@" > "$out/phase5.log" 2>&1 &
old=$!
status=0
wait "$candidate" || status=1
wait "$old" || status=1
test "$status" = 0
```

For the [assisted CLI run](../../e2e/cli/lan_direct_cutover_e2e_test.go), set `UNIC_LAN_LEGACY_UNICD` to the isolated pre-introduction binary in 6.1.2. Check its SHA-256 before each run. The reverse case swaps both ticket issuer and sender. Both directions require one committed identical file, zero introduced candidates and an authenticated receipt. The CLI tests use private directory clipboards. They do not use the Engine process sandbox.

```sh
export UNIC_E2E=1 UNIC_LAN_E2E=1 UNIC_E2E_ARTIFACTS=$(mktemp -d)
go test -count=1 -timeout=400s -v ./e2e/cli \
  -run '^TestCLI$/^directory-lan-direct$|^TestLANDirect(Cutover|ClipboardCutover|FileFaults|LegacyPeer|LegacySender|MixedRoutes)$'
```

### State snapshot race

The first corrected policy run passed without race instrumentation in 100.17 s. Running just the direction and offline groups with `-race` on binary `52d274533bf9ccb173a541bc48f2a34f14d58afe245ec14fc2ff7692ab8af245` reported two conflicts. The state snapshot read the event revision in `events.Stream.Revision` while LAN session admission or retirement incremented it in `events.Stream.Publish`. The LAN callback released the runtime lock before publishing. Moving publication inside the existing runtime lock also preserves the ordering between a snapshot and subscription registration. No extra worker, timer or public field is needed.

The correction passed the two original groups in 14.42 s and the full 28-case matrix in both directions in 118.66 s under the race detector. Both used the exact replacement for `engine/nearby.go` (SHA-256 `f78ede4d439dd2c1831875d23f4c226b7a15bf19c9ff44c6b8f7dd6de30218c9`) through a build overlay while the CLI fixture checked its input files. The integrated Engine package then passed both groups again with `-race` in 13.54 s. Replay with the policy flags above and `-test.run '^TestNearbyFilePolicyEndToEnd$/^(direction|offline)$'`.

### 6.5.3 — Process termination after a lost result

The [process recovery case](../../engine/nearby_process_e2e_test.go) uses the same control overlay. Use the 6.1 process sandbox and environment. The parent runs two fresh executables and waits for the selected children to exit without closing their Engines. Only the designated children exit with code 77. Both exits must precede either replacement in the dual-exit case. The surviving peer stays running in single-exit cases. The new executables open the original profiles and inboxes with no pairing, address injection or imported session. The two roles need concurrent test slots.

```sh
out=$(mktemp -d)
python3 -B engine/testdata/nearby-control.py "$out"
go test -c -race -overlay="$out/overlay.json" -o "$out/process" ./engine
sandbox-exec -p "$policy" "$out/process" -test.v -test.count=1 -test.parallel=2 \
  -test.timeout=9m -test.run '^TestNearbyProcessRecoveryEndToEnd$' > "$out/process.log" 2>&1
```

The first build referenced an absent history field. No executable ran. Using `HistoryItem.ID` fixed the fixture. The first execution passed in 15.97 s and the fresh race build passed in 23.75 s. Binary SHA-256 values were `357cc1077dd89e3b1aed5316288b3a5901526325f6db586d89f81f1f870dde21` and `b961c026c6c5b5615d4a406abad6f598e7ea0f006100a17deead3ab767b34d00`.

| Terminated process | Pairing initiator and sender | Before exit per pair | After reconnection per pair |
| --- | --- | --- | --- |
| Sender | Each role | One offer, one POST, one query, two lost completions, timeout | No automatic offer, POST or query. Manual retry issued one query and received one completion. |
| Receiver | Each role | Same counts | Same counts |
| Both | Each role | Same counts | Same counts |

The observation window was one second after both peers reported the original binding connected. The sender checked the original transfer digest on both queries. Each side retained one unchanged history ID. The receiver had one matching 65-byte file.

The extended suite also interrupts a 32 MiB plus one byte transfer after 16 MiB of verified data. It drops the initial query, waits for both processes to exit and damages the first staged chunk. The receiver starts with no history row. After the one-second idle check, a manual retry using the original history ID issues a fresh query and one matching offer. Three valid chunks pass digest checks. Six GETs retrieve the damaged first chunk and the five remaining chunks. Each direction ends with one byte-identical file, one commit and one remote receipt. The extended process fixture has SHA-256 `4dbc79cb78b025820d067ab2097f4d2b36d08267700148fb97062892eaf382b3`. All eight cases passed with the race detector in 34.92 s and on fresh profiles without it in 23.39 s.

## Local acceptance record, 2026-12-18

The recovery work continued from `244cf40c31f2281f3d3a6aa3639a70d12627fbdd` with in-progress recovery and test edits. The file recovery and compatibility suite is recorded at `889347945a7d7f2bb3359a07f907704cd77bda28`. The snapshot lock fix is at `34079993739d6209a6978f3a29d29d42f3aa7ee7`. The initial process harness and final control suite are at `c5b8d478a972634ef11e2390ea38f8992af14da7`. The process harness changed only tests and documentation. The local bundle separates these source sets and records executable hashes. Runs with overlapping jobs provide functional evidence only.

- Two fresh control runs before the snapshot fix passed 17 interventions per sender. The final race build repeated all 34 cases in 78.04 s. It also passed receipt isolation, the six-peer case, the ordinary and separate file exchanges and the TCP isolation case. Use `UNIC_NEARBY_MULTI_E2E=1` and the control overlay with `-test.run '^TestNearby(Control|ReceiptScope|Multi|Files|FilesAlternate)EndToEnd$'`.
- The size suite passed in 249.16 s. Four transfers of 4 GiB plus one byte each made 1,025 chunk requests with a peak of four concurrent pulls. Every tree fixture verified two roots containing 2,050 files in total. The separate data suite passed 64 exchanges in 120.47 s. The revocation suite passed nine interventions per direction in 45.16 s. These three runs preceded the event lock change.
- Both mixed phase 5 and phase 6 runs and both assisted CLI runs passed. Each CLI run produced 19 build manifests. Both legacy sending directions returned an authenticated receipt with zero introduced candidates.
- Two fresh macOS and iOS 26.5 Simulator runs on the corrected runtime each recorded four approvals, 12 ordinary sends, eight separate sends, 20 remote receipts and 20 commits. The first used the corrected working tree. The second used the committed runtime. Both produced identical binaries. SHA-256 was `e1cb27bdaaa8ca73b2e4156c2914c6b5a22ca6ed4a4cd13eb9bef4dc16c3cdbf` on macOS and `9383c39f241a64310af3e3c7245208d9e29c2f8f5e8600dd543cbabfdeaccf39` on the simulator. Both disposable simulators were removed. These runs used the two Engine executables with synthetic inputs.

### Check coverage

PASS below applies only to the stated local scope. PARTIAL retains the named gaps. NOT_RUN denotes absent evidence. The project checklist stays open until its full criteria are met.

| Check | Local status | Evidence and limits |
| --- | --- | --- |
| 6.1.1 | PASS | Two-way baseline, sandboxed TCP and multicast DNS, six ordinary commits, zero separate offers. |
| 6.1.2 | PARTIAL | Released-source inventory and both legacy directions. The full installed release matrix remains open. |
| 6.1.3 | PASS | Maintainer approval for optional file negotiation and bounded recovery, including the resume reply. |
| 6.2.1 | PARTIAL | New and retained items, invalid selections, replay, two targets and mixed permissions. Full duplicate discovery and filter permutations remain open. |
| 6.2.2 | PASS | All 28 policy cases per sender, both directory settings, zero, lowered and default limits. |
| 6.2.3 | PARTIAL | Both sides checked policy, revocation, pause, cancellation and unpairing. A queued same-grant socket replacement still needs its own run. |
| 6.3.1 | PARTIAL | Authenticated control, mismatched IDs, expired offer, challenge failure and grant-scoped results. Exhaustive frame boundary and replay cases remain open. |
| 6.3.2 | PARTIAL | Swapped initiators, closed pairing and listeners, retained primary. Full discovery withdrawal and dial accounting still need a matched run. |
| 6.3.3 | PASS | Four outgoing slots, one reverse slot, two overflows, text progress and slot reuse. Echo checks used simulated host callbacks. |
| 6.4.1 | PARTIAL | Forward and reverse dials, both unavailable, pins, token, ID and expiry. A real network generation change remains open. |
| 6.4.2 | PASS | Size boundaries through 4 GiB plus one byte, hashes, chunk concurrency, progress and matching remote outcomes. |
| 6.4.3 | PARTIAL | Paged trees, nested and empty directories, collisions, changed source and destination, reserve check and history cleanup. Malformed manifests and unsafe paths need further coverage. |
| 6.4.4 | PARTIAL | A live TCP alternative stayed unused for oversized traffic. No measured DERP, P2P or Relay byte totals. |
| 6.5.1 | PASS | Interruptions at 10%, 50% and 99%, one reconnect and exhaustion after the second loss. |
| 6.5.2 | PASS | Pre-offer, partial body, missing result, missing query reply, unavailable lookup and unauthorized queries. |
| 6.5.3 | PASS | Both directions passed all three post-commit process termination combinations and the dual-exit corruption case with a partial body. |
| 6.5.4 | PARTIAL | Nine live interventions, synthetic reserve refusal and owned journal expiry. No physical disk exhaustion or real application suspension. |
| 6.6.1–6.6.2 | NOT_RUN | Neither physical device was ready in the local resource inventory. No installed Desktop and mobile pair, physical WAN isolation, native paste, OS writes, real background lifecycle or permission interaction. |
| 6.6.3 | PARTIAL | Mixed Engine and legacy CLI cases only. Native provider, Relay and link permutations remain open. |
| 6.6.4 | NOT_RUN | No new matched native evidence for #3317–#3319. The installed first-send incident and the earlier dual-plugin failure remain unresolved. |
| 6.7.1–6.7.2 | PARTIAL | Local measurements and checkpoint counters below. The three-source file comparison, physical power and full resource lifecycle remain open. |
| 6.7.3 | PARTIAL | Local checksummed bundle only. No issue attachment or external publication. |
| 6.8.1–6.8.3 | NOT_RUN | No cutover approval, bridge removal, rollback rehearsal, shipped-path review, archival or closure. |

### 6.7 — Local measurements and checks

Run the following on an idle host. The comparison uses the same benchmark harness and committed sources. The two local nodes exchange 1 KiB of text. The subscription scenario counts allocations at four device counts. Neither workload establishes independent file throughput or energy consumption.

```sh
base=244cf40c31f2281f3d3a6aa3639a70d12627fbdd
candidate=34079993739d6209a6978f3a29d29d42f3aa7ee7
./bench affected --base "$base" --json
./bench plan sync.local,engine.subscription --json
./bench doctor sync.local,engine.subscription --json
./bench compare sync.local,engine.subscription --base "$base" --candidate "$candidate" --json
make arch-check BASE="$base"
make arch-check BASE=d92d5d48962a52083f137449ac904becf652b301
go -C bindings build ./mobile
go run ./tools/docscheck
```

The standard profile alternated the two revisions on macOS arm64 with Go 1.27.4. It ran one warm-up and three measured rounds per revision and scenario. No scenario was skipped. All 12 metrics were `unassessed`. The comparison provides no parity verdict.

| Verified time in ms | Starting revision, median (range) | Corrected runtime, median (range) |
| --- | ---: | ---: |
| Node 1 to 2 | 287.02 (286.65–293.99) | 293.29 (288.18–293.48) |
| Node 2 to 1 | 268.77 (245.95–273.59) | 273.79 (265.01–274.04) |

Median subscription allocations stayed at 88, 157, 553 and 4,426 for 0, 1, 10 and 100 devices. The measured timing increases were 6.27 ms and 5.02 ms. Three observations and no workload-specific assessment cannot establish the cause. The inventory also suggested commit, contention, lifecycle, retention, selection and service memory workloads. These were not run. Unmatched runtime files in `internal/landirect` are covered by the data and checkpoint cases. The remaining unmatched files are the CLI fixture, catalog and documentation.

Both architecture baselines passed in default and `unic_e2e` builds with no new A03–A06 findings. Strict incremental lint and the mobile binding build passed. Documentation validation passed with eight existing warnings. The bundle stores redacted counts, input hashes and benchmark results. Run `shasum -a 256 -c SHA256SUMS` and `python3 -B verify.py` at the extracted root to check the files and counters. Use the repository at the recorded revision for replay.
