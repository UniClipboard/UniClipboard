# Phase 6 file transfer evidence

This record follows the [phase 6 checks](0058-independent-lan-direct.md#phase-6--complete-files-native-acceptance-and-cutover) for [#3320](https://github.com/UniClipboard/UniClipboard/issues/3320). A passing process run does not establish device or rollout readiness.

## Merge scope for #3320

On 2026-12-19 the maintainer ended the remaining acceptance work for this
merge. The branch includes the [independent LAN cutover](#local-cutover),
file and directory recovery, and [Android clipboard recovery](#first-new-android-copy-after-process-restart).
The earlier tables record the state at each checkpoint. Keep their
original first failures and NOT_RUN entries.

- The final online Mac and Android pair passed 17 paste checks, including
  denial and recovery. Six unchanged-clipboard restarts produced no
  duplicate. The [MacBook replay](#macbook-replay-on-the-fixed-revision)
  records the separate Engine, discovery and benchmark results.
- Physical WAN isolation, physical iOS and the rest of the installed
  platform and release matrix remain unverified. The first service-on
  Android paste veto remains unexplained. Later passes do not establish
  its cause.
- Old cross-network approvals do not authorize independent LAN transfers.
  Older peers may still exchange eligible ordinary content. See the
  [mixed-version and rollback observations](#macbook-observations) before
  reverting to the pre-cutover implementation.

This closes the agreed work scope for the merge. It does not certify full
release coverage or close the parent decision.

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

## MacBook follow-up

The clean base was `5b8579c39c229aef4fdcd2f48c4b1ba28a6acc98`. Run these E1 checks on a private multicast link. Execution was pinned to a single MacBook Pro (MacBookPro18,3, macOS arm64, Go 1.27.4, GOMAXPROCS=4). All results in this section exclude the initial Mac mini work. The MacBook repeated the unmodified selection, two-way files and alternate TCP cases before exercising the new fixtures. Test roles named mac and ios are both local processes or goroutines. They do not use the host clipboard. No production route was changed.

### Replay

Start at the repository root. Reuse the sandbox policy from 6.1. Run each executable serially. Use a fresh output directory per run and look for skipped subtests. Run the two repeated groups twice per executable. Keep the load test in its own process without race instrumentation. Use the CLI commands in 6.1 for the separate service runner, with the Git worktree available for source hashing.

```bash
set -eu
export TMPDIR=/private/tmp GOMAXPROCS=4 UNIC_LAN_E2E=1
out=$(mktemp -d)
policy='(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote tcp "localhost:*") (remote udp "*:5353"))'
run_case() {
  mkdir -p "$out/$2"
  sandbox-exec -p "$policy" "$out/$1" -test.v -test.count=1 \
    -test.parallel=2 -test.timeout=10m -test.artifacts \
    -test.outputdir="$out/$2" -test.run "$3"
}
for overlay in control data-faults; do
  python3 -B "engine/testdata/nearby-$overlay.py" "$out/$overlay"
  go test -c -race -overlay="$out/$overlay/overlay.json" -o "$out/$overlay.bin" ./engine
done
run_case control.bin sessions '^TestNearbySessionFilesEndToEnd$'
for n in 1 2; do
  run_case control.bin "frames-$n" '^TestNearbyControlEndToEnd$/^(frame-limit|frame-over|wrong-role|malformed|duplicate-offer|expired|wrong-id)$'
  run_case data-faults.bin "manifest-$n" '^TestNearbyManifestEndToEnd$'
  run_case data-faults.bin "disk-$n" '^TestNearbyDiskWriteEndToEnd$'
done
go test -c -race -o "$out/peers" ./engine
UNIC_NEARBY_MULTI_E2E=1 UNIC_NEARBY_POLICY_E2E=1 UNIC_NEARBY_POLICY_LARGE=1 \
  run_case peers routes '^TestNearby(Selection|Files|FilesAlternate|Multi|FilePolicy)EndToEnd$'
go test -c -o "$out/load" ./engine
UNIC_NEARBY_LOAD=1 run_case load lifecycle '^TestNearbyFileLifecycleEndToEnd$'
```

### Additional results

- **6.2.1, 6.2.3 and 6.3.2.** The [session cases](../../engine/nearby_session_e2e_test.go) ran all five interventions from both sides with the race detector. Two source handles for the same endpoint produced one selectable hint. With authorized advertisements suppressed, both control listeners closed and that source withdrawn between sends, the original primary survived in both directions. Each run counted zero new identity dial calls, two data dial groups, two starts and two commits. No peer plugin was installed.
- A queue barrier held the first job after its authenticated receipt. A replacement socket under the same approval delivered the waiting file exactly once. Removing both grants and approving again left the queued source unread with no additional commit. The test uses fresh submissions and replays each request ID.
- **6.3.1.** Two race runs exercised the 4,096-byte offer, a 4,097-byte offer, zero entry count, wrong initial role, mismatched ID, expiry and replay. The maximum frame delivered once. Invalid offers admitted no body. Replaying a committed offer after suppressing the completion returned the retained result with two offers, one acceptance, one batch, two completion attempts, one publication and one commit in each direction.
- **6.4.1 and 6.5.4.** Force the presence driver to report a changed interface before the SDK network notification, or suspend the receiver through the SDK. In all four runs the old task timed out without a receipt, body or commit. A fresh submission worked after replacement. These are simulated interface changes and Engine lifecycle calls.
- **6.4.3.** Five altered manifest pages covered traversal, a missing parent, an extra entry, inconsistent total size and an invalid cursor. Across both initiators, both senders and two race runs, all 40 faults produced zero source accesses, verified bytes, publications, receiver history additions and receipts. Eight clean controls verified full content on the same grants.
- **6.5.4.** In two race runs the [data driver](../../engine/testdata/nearby-data-faults.py) wrote one actual byte of each of two concurrent chunks before injecting `ENOSPC`. The eight interrupted sends reported `resource_exhausted` on both sides with no verified bytes, receipt, publication or receiver commit. All eight subsequent controls passed. The host volume was never filled.

### Process measurements

The [macOS lifecycle case](../../engine/nearby_lifecycle_darwin_test.go) ran alone, without the race detector. It uses the repository process sampler and counts descriptors in `/dev/fd`. Each cycle starts fresh profiles, rotates one pairing window, approves both peers, runs two transfers, drops the primary, waits for replacement and sends again. Each input is 32 MiB plus one byte. Each interval starts before import and ends after replay of the same request, remote receipt and sender history convergence. It includes 25 ms polling. It excludes source generation and the final byte comparison. The numbers describe the two Engines and the driver together.

| Interval | Measured wall time, median and range in ms | CPU time, median in ms |
| --- | ---: | ---: |
| First send on an approved primary | 166.934 (139.051–167.564) | 290.002 |
| Warm send | 107.213 (106.795–107.319) | 165.619 |
| First send after reconnection | 108.002 (107.584–109.319) | 170.274 |

One warm-up and all three measured cycles returned to eight process descriptors and two goroutines after both Engines closed and the driver waited one second. The process retained memory across cycles. These counts do not distinguish all file types, timers or retained journals. The evidence includes CPU, footprint and wakeup samples for one-second windows before startup, during pairing and at authorized idle. Short windows cannot establish energy use or performance parity.

Under the race detector, five paused pulls did not prevent two small text targets from completing. The submission, repeated request, receipts and history took 47.617 ms with 25 ms polling. There were 13 queue starts, seven file commits, two ordinary receipts and no duplicate commits. This single observation is a progress check.

### First attempts and environment

- The Mac mini session ended when the target was corrected. It had already run a baseline and two manifest rounds. Its control build was stopped and its remaining queue was cancelled. Only MacBook results count here.
- The first plain runner on the MacBook hit the system Bash empty-array error with nounset. No load or route executable started in that attempt. Use the explicit plain build above. The first corrected route command exercised all policy groups except `default`. The skipped group ran separately with `UNIC_NEARBY_POLICY_LARGE=1` under the race detector and passed in 20.28 s. Both automatic and explicit sends covered 100 MiB and 100 MiB plus one byte.
- The isolated source snapshot did not contain Git metadata. The first CLI source manifest failed at `git ls-files` with exit 128. Another already queued invocation encountered the same failure. Reconstructing the original commits and verifying their exact tree IDs restored the source manifest. Applying the Engine network sandbox to the CLI then blocked the local Unix service socket before pairing. Use the normal CLI runner with synthetic directory clipboards. CLI results provide no WAN isolation evidence.
- Documentation validation also needs the original commit history to resolve the architecture verification trailers. An initial run outside Git and a subsequent shallow reconstruction could not check them. Both architecture comparisons passed, including the default and `unic_e2e` dependency checks. The mobile binding build passed. The first incremental lint reported two redundant embedded-field selectors and an old-style octal literal. The corrected strict and tagged service runs both returned zero findings. Restoring commit history without the deleted release inputs also left a Git rename comparison incomplete. Include the deleted objects for document validation.
- The benchmark inventory matched eleven workloads through package paths. Unmatched inputs were this page, the catalog and two CLI tests. All code changes are confined to test files, test overlays and the `unic_e2e` build. The isolated process and transfer measurements address the test scope. The broader commit, contention, retention, service, subscription and synchronization suite was not repeated.

### Recovery and service compatibility

The race-enabled control runner passed the query-loss, interrupted pull, wrong resume, missing lookup and checkpoint cases (33.09 s), two-process checkpoint recovery (11.20 s) and scoped receipt checks (3.52 s). These include a lost completion and a lost lookup response. They retain one publication and commit on a history retry. Use the control executable above and run the following selector with the same sandbox.

```bash
run_case control.bin recovery '^TestNearbyReceiptScopeEndToEnd$|^TestNearbyControlEndToEnd$/^(query-lost|pull|wrong-resume|no-lookup|checkpoint)$|^TestNearbyProcessRecoveryEndToEnd$/^checkpoint$'
run_case control.bin traffic '^TestNearbyFilesAlternateEndToEnd$'
```

Both mixed Engine processes passed the 6.6 replay against phase 5. The CLI clipboard, directory, separate file, restart and file fault cases passed with synthetic profiles. This measures service behavior with test transports.

The initial production headless run passed the external API, core and reconnect scenarios. Its sync compatibility case failed at pair submission after 63.19 s in that test. A single diagnostic run of the same case passed in 80.07 s. The pair call took 4,771 ms and both service probes responded. No ticket, endpoint or pair contents were collected. The first failure remains unexplained. The core manifest covers only the core scenario. Do not count the whole production suite as passing. The update and migration scenarios and standalone adapter helper did not run.

### Discovery load

Run `bash <bundle>/discovery-replay.sh` from the recorded checkout. The macOS runner used one build without the race detector. The observer counted only matching multicast DNS packets on the loopback interface. Each row uses a separate process. CPU columns are process seconds from `/usr/bin/time -lp` and include the observer. They have a resolution of 0.01 s.

| Mode | Cycles | Elapsed ms | Packets / queries | Bytes | Peak extra descriptors / workers | User / system s | Peak resident bytes |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Rotation | 100 | 3,059 | 300 / 100 | 44,700 | 2 / 2 | 0.08 / 0.22 | 17,694,720 |
| Off | 1 | 65,108 | 0 / 0 | 0 | 0 / 0 | 0.01 / 0.01 | 12,959,744 |
| Pairing open | 1 | 65,107 | 16 / 7 | 2,104 | 2 / 2 | 0.02 / 0.01 | 13,451,264 |
| Authorized idle | 1 | 65,109 | 3 / 0 | 615 | 1 / 1 | 0.02 / 0.01 | 13,369,344 |

Every process finished with zero extra descriptors and goroutines. This comparison cannot measure mobile radio activity, power or multicast traffic on a physical interface.

### Alternate traffic and the assisted bridge

- With the **independent** Engines the [TCP plugin](../../engine/nearby_routes_test.go) sent 337 bytes per direction before the negative window and 336 per direction after it. The control overlay recorded only the length returned by each framed write in each plugin process. After LAN loss, two over-limit targets per sender (batch and directory) failed with `lan_unreachable`. Both directions measured **zero** writes for those sends through one second after both terminal results. No new receive or root appeared. The two live 64-byte controls bracket the four 65-byte rejections.
- **6.4.4 remains open.** The first mixed CLI assertion expected `lan_unreachable` and stopped on a different terminal error before reading the counters. The target had disabled LAN reception. Its authorized legacy session still negotiated file control. Running with frame accounting showed `sync_disabled`, no receipt, no receiver history growth and no Relay write requests. The sender wrote exactly one `lan_offer` on each simulated path. Direct wrote 489 bytes and DERP wrote 487 bytes for the 65-byte input at a 64-byte limit. The integration check now distinguishes this legacy behavior from file fallback. The observed control bytes **fail the zero-control-byte criterion** for that path.
- The [service transport fixture](../../app/service/cmd/unicd/transport_e2e.go) counts the actual lengths returned by writes, including partial ones. A normal mixed delivery first exercises both the peer and local Relay. Each rejection samples all sender peer writes and Relay upload attempts through one second after the terminal result. Each entire write delta equaled the encoded offer size. These are peer socket measurements over a local transport with simulated path labels. They exclude physical routing, inbound control, retransmissions below the socket and Relay keepalives.
- The deployed bridge, route selection, compatibility version and identity handshake were unchanged. This observation cannot qualify the independent path for deployment or justify silently changing the released protocol.

### Matched assisted file observations

Run `bash <bundle>/compare.sh` from a clean checkout of the recorded revision with the listed Git objects. It builds the two services and their CLI runner with private profiles. The first 2.5.2 warm-up using the current fixture stopped at daemon startup with exit 1. The old source lacks the audit opt-in key. The replay drops only the two audit settings from the timed case for **all** versions via a test overlay. Each pair uses its own matching CLI and daemon. The older control-only peer is tested separately.

The runner blocks Tailcat after introduction. It measures from CLI invocation through the received result, with the directory first and the file second. Each new profile transfers a tree with a 5 MiB plus three byte file, a small text file and an empty directory, then a separate copy of the large file. The receiver must have the exact tree, hashes and two commits. This measures the introduced path. The older sources cannot run the independent file protocol. The measurements include CLI and polling costs. They do not isolate admission or measure an installed mobile application.

Use one discarded warm-up per version. Run three measured rounds in order A-B-C, B-C-A and C-A-B. A is the 2.5.2 source `6e8d79cabb`. B is phase 5 `d92d5d4896`. C is the phase 6 candidate. The CLI and daemon builds include `unic_e2e` and omit race instrumentation. The current test daemon also counts transport writes. All times are milliseconds.

| Source | First directory median (range) | Subsequent file median (range) |
| --- | ---: | ---: |
| A | 149.361 (149.303–149.368) | 229.432 (225.160–230.101) |
| B | 143.004 (138.669–148.308) | 230.422 (223.708–236.764) |
| C | 144.203 (143.347–150.421) | 232.311 (225.857–233.200) |

The candidate's subsequent file median was 2.879 ms above A and 1.889 ms above B. The observed ranges overlap. Three observations per build cannot establish a performance difference or parity. All 12 runs including the warm-ups completed with both receipts and the expected content. An independent 32 MiB plus one byte send, a tree and an assisted CLI send have different endpoints and costs. Keep their results separate.

The two mixed directions with the 2.4.0 source `179a81f5792c52e0f6e12743a8c731e7f5880965` passed in 2.26 s and 1.28 s. The old daemon used an isolated database and the released session. Each direction delivered one file and one receiver commit without a negotiated LAN endpoint. The test used the current CLI for the legacy service. Only source combinations were exercised.

### Remaining acceptance before the local cutover

| Step | MacBook disposition | Outstanding evidence |
| --- | --- | --- |
| 6.1–6.3 | Added passing selection, policy, queue, control, dial and contention observations above | Installed release matrix and user-facing selection and permissions on each supported platform |
| 6.4 | Manifest and isolated alternate checks are reproducible. The legacy control criterion remains unmet | Physical link changes and real P2P, DERP and Relay control, manifest and body totals during success, rejection, cancellation and interruption. Compare ordinary and host-managed destinations |
| 6.5 | Recovery regressions passed. Disk, link and suspension changes used fault injection or SDK calls | Native lifecycle and operating system storage behavior. No physical volume was filled |
| 6.6.1–6.6.2 | NOT_RUN on physical phones | Both initiators and directions on installed Desktop with Android and iOS, with the WAN first disconnected then restored. Capture approval, permission refusal, paste, write counts, no echo, new local copy, suspension, foreground service and network changes |
| 6.6.3–6.6.4 | Only isolated compatibility and provider checks | Native Tailcat and Relay combinations, mixed installed versions, mDNS loss and single-direction connectivity. Keep #3317–#3319, the prior Mac to Android first-send incident and the unexplained dual-plugin failure open |
| 6.7 | Local samples and archive only | Real mobile power, sustained and recovery measurements, complete resource and journal accounting, regression review and an authorized issue attachment |
| 6.8 | NOT_RUN | No approval request, production switch, bridge removal, rollback drill, shipped-path sign-off or decision archival |

The MacBook resource had no attached physical phone available for these checks. A process role or simulator cannot establish the physical results. No device approval, clipboard content or production data was used.

Extract `phase6-macbook.zip` and run `shasum -a 256 -c SHA256SUMS` and `python3 -B verify.py` from its root. The verifier checks the measured failures as well as successful outcomes. Use `HEAD` for replay. Each observation group carries its own inputs and build hashes where collected. Earlier groups precede lint cleanup or later test instrumentation. The current bundle supplements the earlier size and recovery record.

## Local cutover

The maintainer explicitly requested local cutover and removal of the assisted implementation after the MacBook follow-up. Baseline 05c21d1aa recorded one legacy offer on each simulated path. This review accepts the loss of the optional assisted LAN capability on older peers. It does not convert any trust or change the mandatory sync version. The remaining native gates still block release sign-off.

| Action and forbidden effects | Level and owner | Reuse and observation |
| --- | --- | --- |
| Approve LAN separately on the same device, then send with Tailcat disconnected | E1 CLI testscript and service runner, local API driver, two isolated profiles | EXTEND directory, clipboard, file faults and restart. Check both approvals, one target and one commit. Reject missing authorization and inject an incorrect data certificate pin on a real approved session. Require zero body reads and no publication |
| Send over limit with only cross-network approval. No control, manifest or body may escape | E1 CLI mixed services and local Relay | EXTEND calibrated counters through one second after failure. Reject both directions with released daemons. Check ordinary eligible delivery |
| Keep an approved primary across a provider disconnect and refuse stale work | E1 Engine with controlled discovery and real sessions | REUSE discovery, selection, alternate, queue, receipt, manifest and recovery cases. Check source withdrawal and no duplicate commits |
| Reopen the isolated receiver profile with the last pre-cutover daemon | E1 CLI service runner | EXTEND the cutover case. Keep the same grants, disabled LAN setting, published tree, contents and history IDs. Reject new receive operations |

### Local source decision

The branch now uses one independent Engine session for ordinary LAN clipboard streams and file control. The former plugin endpoint announcements, file control channel, connection-to-binding adapter and negotiated capabilities have been removed. The signed identity handshake, mandatory cross-network compatibility version and independent file protocol retain their versions. An in-memory discovery adapter is exercised with injected hints. The production plugin sends no such hints. Test-only ALPN fixtures compare the earlier one-shot and experimental handshakes and check that they cannot negotiate with each other.

Only an explicit LAN approval creates a LAN grant. An existing cross-network pairing can still send eligible ordinary content. For an oversized transfer it cannot substitute for a LAN grant. Refusing that transfer on mixed versions is an intentional compatibility change. The local rollback target is the pre-cutover source `05c21d1aa4f8662e20fdcdc9b0bcdda122ef6c04`. A store build with an older database schema is outside this rollback test.

### MacBook observations

Use a clean checkout at the commit recorded in the local evidence bundle. Extract the bundle outside the checkout, verify its SHA-256 list and run `bash /path/to/replay.sh` from the checkout root. Use a Mac with a private LAN, Go 1.27.4, Python 3, Git and the three source revisions below. The service cases use test-only daemon builds, temporary homes, isolated inboxes and fixture clipboards. The Engine control and data runners limit outbound connections to the host and multicast DNS. All process roles use the same MacBook. They cannot establish phone behavior or physical WAN isolation.

| Check | Observed local result |
| --- | --- |
| Two granted peers with Tailcat disconnected | Send a directory and a standalone 5 MiB plus 3 byte file. Two receipts and two receive commits. Empty directory and file hashes matched. Disabling receiver files returned `sync_disabled`. Disabling receiver LAN after a sender restart returned `lan_unreachable` without adding a file. |
| Cross-network approval only | Reject a 65-byte input with a 64-byte cross-network limit. Both direct and simulated DERP reported zero peer bytes, zero LAN offers, zero offer bytes and zero Relay writes through one second after refusal. Ordinary P2P, Relay and the DERP fallback still delivered eligible content. The earlier 489 and 487 byte failures remain in the pre-cutover record. |
| Released peers | Build daemons from 2.4.0 `179a81f5792c52e0f6e12743a8c731e7f5880965` and 2.5.2 `6e8d79cabbcc42341d42a7ecab176f19248ab399`. In both pairings the new sender returned `permission_denied` and the old sender returned `unsupported`. No file appeared. An ordinary message then received `remote_received` in all four directions. |
| Receiver rollback | Stop the candidate, start the prior daemon on the same private profile without rewriting the configuration, then read status and history. Both grant IDs, states, revisions and sync flags survived. LAN stayed disconnected. The two remote history IDs and three file hashes matched. No receive operation committed in the new process. |
| Faults and routing | A wrong certificate pin on the actual file connection prevented source reads, publication and receipt. The approved session remained connected. Discard, revocation, audit clearing, a lost first receipt, automatic text and image, direction and pause behavior passed. All seven nonempty transport policies passed in each of three availability states. |

### First attempts

- The initial resource snapshot lacked Git metadata. The CLI evidence collector exited with status 128. Subsequent checks used a disposable Git checkout with verified base and candidate trees. An earlier benchmark setup also tried to apply an empty patch. The restored checkout accepts empty diffs.
- With Relay alone available, selecting a named, approved offline device yielded `no_targets` when the policy excluded cloud delivery. The first correction handled LAN alone and missed P2P plus LAN. Keep the named device in the result when both enabled paths are down. Selection still requires a current LAN grant.
- After restoring the cross-network session the receiver had three remote rows instead of two. A scoped diagnostic found the same text twice before the next LAN send. LAN commits omitted the shared source sequence. The fix records that sequence and applies the existing logical receive claim. Only the cross-network backend can initiate a catch-up. The fixed runs kept one row per copy and protected newer local clipboard contents.
- The first rollback assertion expected the previous process's two committed operations after restart. Operations belong to a process generation. The persistent history already had both rows. The corrected check compares exact history IDs, grants, published contents and zero new committed operations.
- Initial checks found two dead source links, two removed test-build SDK methods, route complexity above the limit and no Node executable on the worker path. Pin the historical references to their source, keep the test-build method signatures, separate route preference and run the bilingual check with Bun and the locked slugger dependency. After the endpoint table removal, restore the older listener blob to the temporary Git object store for the documentation comparison.
- The first strict checks on the isolated endpoint fixture reported declaration order and inconsistent receiver names. Keep fixture types before their methods and use one receiver name. The architecture review identified an A05 forwarding method on the old link. Close the owning stream directly.
- The initial `sync.local` benchmark against pre-cutover runtime code ended with controller exit 1 on round 3. The failed receipt did not retain a more specific cause. Keep this failure open. The two later standard candidate runs completed one warm-up and three measured rounds each. Treat these as shared-host checks without a valid matched speed comparison.

### Code and release checks

The MacBook Pro ran Go 1.27.4 on darwin/arm64. The production `unicd` build contained `unic-lan-identity/1` and `lan_file_resume`. It contained none of `lan_direct_v1`, `lan_endpoint_v1`, `unic-lan-control/1` or `unic-lan-clip-experimental/1`. The binary scan supplements the service traffic checks.

The SDK and dependency comparison used the pre-cutover commit as its base with default and `unic_e2e` builds. Format, strict lint, service and Engine builds, mobile Go binding compilation, boundary checks, the documentation checker and the English and Chinese site link checks passed. The affected receive, delivery, LAN, session, local data and wire packages passed under the race detector. The clipstream package compiled and has no separate tests. Four additional reconnect cases covered lookup timeout, sequence failure, offline clipboard protection and overlapping Relay delivery.

The benchmark selector also listed general Engine and service workloads. The relevant unmatched runtime paths cover clip framing, LAN sockets, the retired Tailcat adapter and peer session code. The independent stream, session, mixed-route, file and released-peer exercises cover these directly. Unmatched documentation and test inputs have no production cost. No native memory or power result follows from the local workload.

The final file suite used the nearby control and data overlays with the race detector. All 22 control cases, both directions of the five session transitions, the six-Engine case, receipt scope, selection and alternate-route checks passed. Independent process exits covered the sender, receiver, both and the damaged checkpoint with each sender role. Data faults included forward and reverse paths, wrong pins, tokens and IDs, and one or two cuts at 10, 50 and 99 percent. Invalid manifests and short writes did not publish or commit. The following valid transfers worked on the same grants.

Read the local bundle's `headless` directory for the commit-bound status of the untagged service compatibility and reconnect checks. These checks use temporary profiles and a synthetic clipboard. The unexplained earlier production pairing timeout remains in the pre-cutover record. The update, migration and native UI suites are outside this change.

### Remaining release work

- NOT_RUN on installed Desktop with physical Android and iOS. Exercise both initiators and both transfer directions. Start with the WAN disconnected, restore it and repeat. Check approval, denied permissions, actual paste and write counts, no echo, a later local copy, suspension, foreground service and network changes.
- NOT_RUN on physical direct, DERP and Relay paths. Capture control, manifest and body totals at the physical boundary. Include failure, interruption, multicast loss and single-direction connectivity. Check installed mixed versions and mobile storage and energy costs.
- Preserve the earlier Mac-to-Android first-send and dual-plugin incidents, the benchmark controller failure and the production pair timeout. No public issue attachment, release rollout, decision archival or closure of the dependency issues is part of this local change.

### Shared-host pairing

At `5b9995ae5` the untagged compatibility case passed in 82.83 s and the standard shared-host benchmark completed. Both fixtures used the default Tailcat map. Even on one machine, the first client dial needs a DERP acknowledgment before opening the peer connection. Disabling the application Relay does not remove this dependency.

On macOS with build inputs cached, run the following from the diagnostic commit `01cb2b888` and then from the fixed checkout. Use a fresh output directory each time. This policy restricts outbound TCP to localhost. It does not simulate physical WAN loss.

```sh
export TMPDIR=/private/tmp
out=$(mktemp -d)
policy='(version 1)(allow default)(deny network-outbound (remote tcp "*:*"))(allow network-outbound (remote tcp "localhost:*"))'
UNIC_HEADLESS_E2E=1 UNIC_HEADLESS_ARTIFACTS="$out/headless" sandbox-exec -p "$policy" \
  go test -race ./e2e/headless -run '^TestProductionSyncCompatibility$' -count=1 -v
sandbox-exec -p "$policy" ./bench run sync.local --quick --json --output "$out/bench"
```

| E1 action and owner | Original network dependency under restriction | EXTEND with a shared loopback DERP fixture |
| --- | --- | --- |
| Headless runner, local API, issuer and joiner across upgrades | Pair submission returned HTTP 503 `unavailable` in 10,196 ms. No completed compatibility check | Keep both approvals, offline cached version, both update directions and final receipt within the four-minute case |
| Real controller, worker CLI, two local profiles | Controller exit 1. The public receipt recorded `cli_device_failed` on the second node. The diagnostic run narrowed this to `pair_submit` before any measurement | Require one hash-verified receipt per direction within the configured receive window, no duplicate and successful cleanup |

These controls establish a reproducible cause for the injected failures. The original 63.19 s test retained no pair status or duration. The original benchmark round 3 retained no public controller manifest in the handoff. Neither historical cause can be assigned from the generic symptoms alone. For acceptance repeat the untagged test without the sandbox and run `./bench run sync.local --json` with one warm-up and three measured rounds. Keep the two network setups separate for performance analysis.

### Independent LAN receive limits and review expiry

Start from the clean `0b14d8769` tree. Apply only the changes to
`engine/nearby_e2e_test.go` and `engine/nearby_policy_e2e_test.go` for the
first two failures. Use the complete candidate for verification. Run on a
private multicast link from the repository root. Use the local sandbox from
6.1 for the two Engine roles.

```bash
set -eu
export TMPDIR=/private/tmp GOMAXPROCS=4 UNIC_LAN_E2E=1
out=$(mktemp -d)
policy='(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote tcp "localhost:*") (remote udp "*:5353"))'
go test -c -o "$out/peers" ./engine/nearby_e2e_test.go ./engine/nearby_files_e2e_test.go ./engine/nearby_policy_e2e_test.go
run_pair() {
  mkdir "$out/$1"
  sandbox-exec -p "$policy" "$out/peers" -test.v -test.count=1 -test.timeout=8m \
    -test.parallel=2 -test.artifacts -test.outputdir="$out/$1" -test.run "$2" >"$out/$1/log" 2>&1
}
export UNIC_NEARBY_POLICY_E2E=1 UNIC_NEARBY_POLICY_LARGE=1
run_pair asymmetric '^TestNearbyFilePolicyEndToEnd$/^asymmetric$'
UNIC_NEARBY_WAIT_REVIEW_EXPIRY=1 run_pair expiry '^TestNearbyEndToEnd$/^mac$'
run_pair policy '^TestNearbyFilePolicyEndToEnd$'
run_pair regular '^TestNearbyEndToEnd$/^ios$'
go test -race -count=1 -v -artifacts -outputdir="$out" ./engine \
  -run '^(TestLANBilateralApprovalEndToEnd|TestReceiverSizeRejectionEndToEnd|TestUnavailableHostFileStorageEndToEnd)$'
```

Run the two failing selectors separately on the baseline. For the first file
failure select the mac initiator. Both roles are local Engine profiles.
The MacBook Pro ran Go 1.27.4 on arm64. File receipts include a one-second
observation of both endpoints after every terminal result.

| Check | First result | Verification |
|---|---|---|
| History batch of 5 MiB plus 3 bytes, sender 100 MiB, receiver 1 MiB | Both connected. Sender received `limit_exceeded`. | Both directions received one ordinary receipt and one commit per batch. |
| Receiver limit zero | The same check also applied to directory manifests. | Ordinary files, a directory and an empty directory passed both ways. The full policy run passed with the receive fix. The combined candidate repeated the asymmetric group. |
| Open the initiator window five seconds later and withhold both votes | Initiator returned `failed` with 4,836 ms left. The other side reported `expired`. | Both reported `expired` at the earlier deadline. The initiator still had 4,793 ms left. Neither retained a live request or trust. |
| Expire after a single vote | The former stream carried only votes and confirmation. | Both requests terminated. Late votes failed. Explicit rejection did not signal expiry. All 11 bilateral cases passed under the race detector. |

Cross-network batch rejection and unavailable host storage still passed.
The quick `sync.local` control verified 1 KiB of text once per direction in
317.53 ms and 307.68 ms. This measures shared-host sync only.

#### Replay on two physical devices

Use an isolated Mac desktop profile with the directory test board, private
inbox, audit on, Tailcat and Relay off. Use the native arm64 Android build
with a separate package, package-level clipboard AppOps set to ignore and
owner approval. The [later control](#physical-mac-and-android-system-paste)
shows why these flags alone cannot prove that the OS blocked all writes.
Keep both apps in the foreground on a private LAN. Avoid parallel discovery
runs. Never approve a peer by its temporary label alone.

1. Open Add Device on Mac first. Open the phone window at least five seconds
   later. Match both labels, initiate from Android and let the request expire
   without a vote. Both apps showed the pairing timeout and no grant remained.
   Refresh both windows. Check all eight fingerprint groups in order and
   independently approve LAN only. No old records were replayed.
2. Use the existing Mac history rows from the isolated board. The file
   contains the ascending byte sequence 0 through 255 repeated to 5 MiB,
   followed by the first three bytes. The tree includes an empty
   subdirectory and two files of 30 bytes and 2 MiB plus one byte using the
   same sequence. Set the Mac limit to 100 MiB and the Android limit to zero.
   Send each row to the sole approved device. Both operations reported
   `lan_direct` and `remote_received`. Track the new Android card IDs.
   The archive summary uses the first member name and a count. The initial
   observer expected the directory name. Inspect the existing card without
   resending.
3. Restore the phone limit to 100 MiB and Mac to 1 MiB. Use Send To on the
   two new cards and select the isolated Mac. Both displayed Sent. For each
   return check one remote trace, one commit and one completed LAN receive.
   Export the new Mac history item with `unic history export REF --output DIR`.
   Compare all file hashes and the tree under `r0/lan3320-tree`. Both
   comparisons passed, including the empty subdirectory. No partial file
   remained. The first file comparison needed a missing observer import.
   It used the saved export and the original operation.
4. Observe history revisions and operation phases for 60 seconds. The first
   observation stopped on an empty sample during a resource heartbeat write.
   A fresh 60.87-second observation took 61 samples. All 20 history rows and
   four operations remained stable. Remove both test grants and stop only
   the isolated instances. OS clipboard integration and a physical WAN cut
   are outside this replay.

### Physical Mac and Android system paste

On 2026-12-18 a Mac mini with macOS 27.0 and a physical Android 16 phone
used the same private LAN with the WAN available. The product tree was
`5e6c852ba`. The [supervised case](../../e2e/mobile-to-desktop/README.md#physical-mac-and-android)
landed locally at `feb32e8c1`. Use that revision to replay the controller.
The Android app initiated the fresh pairing. Both sides compared the full
fingerprint and approved only LAN. The Mac started with no history, one
peer and no pending request. The data runs used regular Desktop binaries,
a dedicated Android package and independent platform paste consumers.

Run `lan-paste` and its [write control](../../e2e/mobile-to-desktop/README.md#android-write-denial)
with distinct output directories. Restart both private applications between
the two ordinary runs. Keep their profiles. Use new text markers for every
send. The Android image source is the same repository fixture across runs.
Check each manifest and its checksums. Never include the clipboard or peer
details in the export.

| Online check | Observed result |
| --- | --- |
| Android foreground service enabled | Two development runs and two runs at the committed revision passed all four automatic transfers per run. Text and PNG passed platform Paste in both directions. Each transfer added one Mac operation, one Mac history item and one visible Android card. All used `lan_direct`. |
| Mac receiving | Each delivery produced one `commit.stored`, one `use.applied` and one pasteboard generation. AppKit pasted the expected text or decoded pixels. |
| Android receiving | Each Mac send reported `remote_received`. A separate Android editor invoked platform Paste and verified the text digest or decoded pixels from a content URI. An additional send with Android in the background had a LAN receipt while the service was active. |
| Both processes restarted | The two restarts preserved the 10 and 29 Mac history IDs respectively. Both reconnected with zero replay operations before the next test. |
| Write denial and recovery | One development control and two committed controls passed. All three inputs in each control received LAN receipts. During denial the editor still pasted the first marker. Both committed runs required a fresh OS rejection within the denial interval. After restoring the UID rule the editor pasted the third marker. |
| Observation after each run | Each of the seven runs ended with at least 60 seconds of stable Mac operations, history, connection and pasteboard generation. The visible Android cards at both ends of the window matched. |

#### Android without the foreground service

In the initial online probe one Android image produced a local card but
no Mac operation in 30 seconds. Sending the same card manually produced
a LAN receive and a matching AppKit paste. The initial probe did not sample
the connection during copy. Manual delivery does not clear the automatic
failure.

Repeat with the Android service off. Observe the approved Mac binding
every 200 ms while the Android fixture copies and the test app resumes.
Use the same controller exercises for Android text then PNG. Check the
new Android cards and the Mac operation and history deltas on timeout.

| Copy on Android | Connection at copy | First connected sample after starting the app | Result |
| --- | --- | ---: | --- |
| Text | Disconnected | 463 ms | One new card, Mac receive, commit, pasteboard change and matching paste. |
| PNG | Disconnected | 577 ms | One new card. Zero Mac operations and zero new Mac history items within the 30-second delivery wait. |

This reproduces the missing automatic image delivery. Suspension closes
the LAN session. The [Android host](../../app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/UnicEngineHost.kt)
can observe the clipboard before reconciling the active runtime. The
[delivery service](../../engine/internal/delivery/service.go) can join a
known connection attempt before selecting its active targets. Mac samples
alone cannot establish when Android admitted the image or selected a target.
Keep the cause open. The service-enabled controls do not clear this failure.

After that probe, outside the measured windows, the Mac pasteboard changed
again. It no longer matched the checked synthetic inputs. A new Mac send
received a LAN receipt without a new Mac history row. Neither the origin
nor an Android paste was established. Exclude this event from the controlled
counts. Both grants were removed and the test processes stopped. The phone
settings and UID modes were restored. The new fixture was uninstalled.
The Mac restoration guard kept the newer clipboard. Android's original
clipboard was unavailable. The first daily launch inherited the empty
pair list of the isolated home. A clean relaunch restored the normal app
environment. The private service socket was closed.

#### First attempts and boundaries

The first Android fixture build used the wrong package for `ContentInfo`.
The phone reported focus through Activity Manager. The first preflight
therefore stopped before copying. The first delivery had a receipt, but
the hierarchy reader lost the XML. Reading the existing paste through the
separate editor succeeded. The runner now uses ADB `exec-out`. A previous
activity could also return instead of copying. The driver now checks the
copy marker after a clear-top launch. Earlier results remain separate.

The initial package-only `ignore` setting did not prevent a foreground write
on this phone. The editor pasted the new marker. Earlier package settings
alone cannot establish zero writes. The control now checks an unshared UID,
blocks only that test UID and restores its foreground rule in a finally
block. Receipt, content and rejection time are independent observations.
The Android checks cannot count identical repeated OS writes. A visible
card delta also cannot establish a complete Android database write count.
File and directory checks above remain export and hash comparisons.

MacBook Pro verification used the same Git tree as `feb32e8c1`. The initial
shallow source transport omitted historical documentation baselines. A
history pack with the required baselines corrected the check. The receive,
LAN and discovery packages passed under the race detector. The 11 bilateral
approval cases, ordinary size rejection, unavailable host storage, CLI
cutover and the three loopback mDNS cases passed. The separate multicast
load and device restart runners were outside this regression. The affected
benchmark scan found only test and documentation paths. Documentation
verification retained the existing release-page warning.

This is partial 6.6.2 evidence. Physical WAN isolation was excluded. Physical
iOS, network transitions, mixed installed builds, independent Android write
counts and the physical cost matrix remain open. There is no release sign-off.

### First automatic copy after LAN suspension

On 2026-12-19 the follow-up to the [foreground-only failure](#android-without-the-foreground-service)
used base `fb2c80ae6` and fix `66b82b211`. Keep the original phone failures.
Mac samples do not give the exact selection time inside that Android process.

#### Reproduction and regression

Two ten-copy probes ran on a MacBook Pro with two local Engine profiles.
On the base tree, all four immediate PNGs finished with zero targets in
6–8 ms. The first connected samples came at 18–21 ms. The same PNG after
150 ms or after connection succeeded. A diagnostic overlay removed the
500 ms text echo wait. Immediate text then failed in the same way. The
production echo guard did not change.

[Dispatch](../../engine/internal/delivery/service.go) could join an existing
connection attempt but found neither an attempt nor a primary immediately
after activation. The new [session window](../../engine/internal/transport/lan/setup.go)
allows only the original grant to reauthenticate within the
[shared deadline](../contracts/sync-backend-contract.md#ordinary-clipboard-on-lan).
The fixed probe delivered all ten copies once. Immediate PNGs finished in
39 ms and 21 ms.

Replay the [two-profile regression](../../engine/nearby_foreground_e2e_test.go)
on an isolated multicast link. No system clipboard is required.

```sh
out=$(mktemp -d)
UNIC_LAN_E2E=1 go test -race -count=1 -artifacts -outputdir="$out" -v \
  ./engine -run '^TestNearbyForegroundEndToEnd$'
find "$out" -name multi.log -print
```

The first controller also required a submitted disposition for a local-only
observation. Correct the expectation to require one local row and zero
transfers when no grant returns. The corrected case still failed on the
base tree. With the fix and race detection, a receiver returning after
300 ms produced one start, LAN target, receipt and matching PNG at the
receiver. Delaying a copy for 850 ms and repeating activation still ended
selection 1,527 ms after the first activation. No prior primary, expiry
and removal followed by new approval produced zero starts and receipts.
Echo, bilateral approval, ordinary LAN and six-profile tests passed.
Quick runs of `engine.lifecycle` and `sync.local` passed. These runs do
not measure physical WAN cost or prove a performance improvement.

#### Physical Android to Mac

The installed code came from tree `ca35a14d462fc7921bd3e0dc66ad4166c8170865`.
Only three documentation files differ from the fix. The private native
Android 16 release package ran without its foreground service. Both peers
verified all eight fingerprint groups and approved only LAN. The normal
Mac desktop and daemon used the private home after pairing. Disable
automatic sending on the Mac for this inbound-only check.

The phone rejected installation of the independent Android editor twice
with `INSTALL_FAILED_USER_RESTRICTED`. The full bidirectional
[physical paste suite](../../e2e/mobile-to-desktop/README.md#physical-mac-and-android)
was NOT_RUN on this fix. For a focused check, serve a local page to Android
Chrome through USB loopback. Use a button to call `navigator.clipboard.writeText`
with fresh synthetic text or `navigator.clipboard.write` with one
`image/png` ClipboardItem from the [same PNG](../../engine/testdata/original-image-v2/source.png).
The page writes only. Check that the Mac observes disconnection before
returning to Android History. Sample the binding every 100 ms from launch.
Use the [paste assertions](../../e2e/mobile-to-desktop/lan_paste.py) with
AppKit Paste. Compare text bytes and decoded RGBA pixels because a browser
can re-encode PNG data.

| Android copy | First connected sample after launch | Mac result |
| --- | ---: | --- |
| Text 1 | 532 ms | Matched |
| PNG 1 | 459 ms | Matched |
| Text 2 | 421 ms | Matched |
| Same PNG again | 432 ms | Matched |

All four copies occurred while disconnected. Each added one visible
Android card, one Mac LAN receive operation, one history row, one
`commit.stored`, one `use.applied` and one pasteboard generation.
The next 61 seconds showed four total receives, four rows, no additional
write and no Mac send. Outbound Mac sync was disabled, so this is not a
bidirectional echo test. Remove both grants, stop the test clients and
restore UID modes. The daily Mac app and original Mac clipboard were
restored. Android's original clipboard was unavailable. Physical WAN
disconnection remained outside scope.

### Bidirectional system paste after the foreground fix

The supervised [physical paste suite](../../e2e/mobile-to-desktop/README.md#physical-mac-and-android)
ran on 2026-12-19 at `f8cc956be`. Only documentation differs from the
installed tree `ca35a14d462fc7921bd3e0dc66ad4166c8170865`. The phone and
Mac binaries matched the preceding focused check. The user confirmed
installation of the separate Android editor. The installer reported a
restriction before successful completion. The installed APK digest matched
the newly built fixture. Both private peers verified all eight fingerprint
groups before approving only LAN. Both systems kept WAN access.

#### First failures and setup

The first two runs stopped on the first Mac text. Android acknowledged the
LAN receive and displayed one new card. Paste in the independent editor
failed. Retesting the first paste against the original digest also failed.
The editor passed a local copy and paste control. Restarting Android with
clipboard access restored did not fix the second run.

The previous cleanup had restored the isolated Android setting for
automatic application to off. The first setup missed this check.
Automatic sending was on. Enable both settings before starting the
controller. Verify them independently of Android UID permissions and
the foreground service. A remote receipt alone does not prove a paste.

#### Cold start outside the measurement

After the editor control, two separate starts of the isolated Android
process led to two Mac receives of the same control text. The second
receive added another history row and pasteboard generation. The Mac
preflight detected the change before starting the next case. The two
private history bodies compared equal. No new copy was requested between
these starts.

The [Android host](../../app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/UnicEngineHost.kt)
initializes the observation version and fingerprints in process memory.
A nonempty initial clipboard can qualify as a change against an empty
baseline. The observation is consistent with this path. It does not
establish a transport retry. Keep cold-start duplication open separately
from foreground resume. Exclude all four setup operations from the
following measurements.

#### Measured results

Replay `lan-paste` with separate output directories for the two service
states. Keep the same approved pair. Check the service state, all four
rows and the final observation in each manifest. Run
`shasum -a 256 -c SHA256SUMS` in each output directory.

| Android foreground service | LAN during both Android copies | Mac to Android | Android to Mac | Stable interval |
| --- | --- | --- | --- | ---: |
| Off | Disconnected | Text and PNG pasted | Text and PNG pasted after return | 60 s |
| On | Connected | Text and PNG pasted | Text and PNG pasted | 60 s |

All eight automatic deliveries selected `lan_direct`. Each added one Mac
operation, one Mac history row and one newly visible Android card. All
four Mac sends reported `remote_received`. The separate Android editor
used platform Paste and checked the text digest or decoded pixels.
Each Mac receive had one `commit.stored`, one `use.applied`, one
pasteboard generation and a matching AppKit paste. Both final observations
had stable Mac operations, history, pasteboard generation and LAN
connection. The Android card sets matched at their endpoints. This
exercise cannot count identical repeated Android OS writes.
Physical WAN disconnection was NOT_RUN at the owner's request.

Both grants were removed. The isolated Android app stopped with
automatic application off, automatic sending on, background service
off and both clipboard UID modes restored to foreground. The separate
editor was uninstalled. The private Mac socket closed. The normal Mac
profile and prior clipboard were restored. Android clipboard restoration
was unavailable.

### Android cold start with an unchanged system clipboard

On 2026-12-19 the [cold start case](../../e2e/mobile-to-desktop/README.md#android-cold-start)
reproduced the earlier duplicate on a physical Android 16 phone and a
Mac mini running macOS 27.0. The WAN remained available. Android initiated
pairing with the isolated Mac profile. Both sides checked all eight
fingerprint groups and approved LAN only. The Mac had one approved peer,
no pending request and no initial history. The daily Mac app was closed
during the exercise. All markers were synthetic.

#### Failure and isolation

The starting revision was `4a41e19b0`. The original installed APK was
`af3ec64f25c32eb4164f4a60dcd2dd6edd6b8290bf23ef17ce27c22dd89d6042`.
The Mac retained the regular build from tree
`ca35a14d462fc7921bd3e0dc66ad4166c8170865`.
Use the manifest digests for the exact controller, paste drivers, editor
and binaries. The first probes used worktree changes to the controller.

- All three initial probes reproduced one extra Android card, one extra
  Mac receive, one extra history row and one extra pasteboard generation
  after an Android restart. AppKit pasted the original bytes. The third
  probe also compared the actual Android copy timestamps. They matched.
- Denying clipboard access across a restart still re-established LAN.
  There was no new card, receive or pasteboard change. Restoring access
  and returning to the same running sync process produced all three.
  A second return to that process produced none.
- The sync host kept its observation version and fingerprints in process
  memory. Losing both made the first readable retained copy look like a
  new local change. Android submitted another send. A transport retry alone does not explain the
  new local history card.

The Android host at `1c8a704eb` keeps the digest of one timestamped
clipboard generation in private preferences. A live read of the same
generation after process restart sets the observation baseline. A new
copy with the same bytes has a new generation. Explicit sends still work.
The digest grants no write permission. This evidence covers completed
preference writes and Android versions with usable copy timestamps.
It does not cover a process kill during an asynchronous preference write.

#### Physical replay and counters

Use the [supervised command](../../e2e/mobile-to-desktop/README.md#physical-mac-and-android)
and a new directory per run. Check the SHA-256 manifests. The updated
APK used the original signer and had SHA-256
`76f920fbbc512ab5ac723ff956dfa6bb858f85f9c45701814f22f2a3424e60cc`.
The independent editor with the timestamp reader had SHA-256
`0ef7cce10db825e8c9f78e942cefbf47b1f9668d0169580d8dc03c3b990d9b00`.

The first fixed run stopped after a successful paste. Android's
package-filtered AppOps history retained unrelated attribution rows
without their package headings. It falsely charged the editor copy to
both packages. The app's last write time had not changed. The driver at
`577580fca` selects intact package headings on the phone and exports
only two totals. Two editor-only calibration copies each added one
editor access and zero app accesses. An allowed `WRITE_CLIPBOARD`
access measures OS authorization. Verify contents separately with
platform Paste.

Run `--cold-start --write-counts` twice with the Android foreground
service off. In both runs the first Android copy and a second identical
copy made while the app was stopped each reached AppKit Paste once.
All four deliveries used `lan_direct`. Each had one Mac receive, one
history row, one `commit.stored`, one `use.applied` and one pasteboard
generation. After each delivery both Android processes were stopped
and the connection dropped. All four restarts with unchanged timestamps
reconnected to the original peer. They added zero Android cards and
zero Mac operations, history rows or pasteboard writes. Each final
60-second window had stable endpoint snapshots and zero allowed writes
by either Android package.

#### Cold copy before a new session

The extended case at `3256895d7` adds the reverse direction and checks
for Mac pasteboard changes between cases. One run failed on the fresh
copy made while the Android app was stopped. The first unchanged
restart produced no duplicate. The Android UI then showed **two**
separate cards with the expected synthetic digest. Only the first
copy had reached the Mac after the second delivery deadline. This
was a missing delivery after successful local capture.

A separate MacBook diagnostic closed the source Engine, reopened the
same profile and copied the same text in a new observation epoch.
The receiver retained the original grant. For the delayed case it
resumed 800 ms after observation began. No plugin was present.

| Reopened sender | New observation | Local rows | Total targets | Remote rows / received records |
| --- | --- | ---: | ---: | ---: |
| Authenticated before the copy | Submitted in 515 ms | 2 | 2 | 2 / 2 |
| Authenticated after 842 ms | Disabled at 514 ms | 2 | 1 | 1 / 1 |

At `3256895d7` a new process with no candidate did not wait for
discovery. A suspended process could wait only for grants that had
an active primary. The experiment demonstrates a mechanism for the missed
delivery. The failing phone did not report the exact point of target
selection. A later instrumented phone run passed all three pastes,
including the reverse paste and restart. It measured the Mac peer
connection only. The [subsequent fix](#first-new-android-copy-after-process-restart)
covers the verified timing gap. Retain the first miss independently.

#### Other physical controls

The first regular run stopped before the Mac PNG delivery. Between
the two intended copies the Mac advanced an extra generation. It
recorded a local file and a LAN receipt from the isolated Android
instance. The foreground application attribution does not establish
the source of this file. The Mac pasteboard still matched the synthetic
PNG. File contents and names are excluded from the evidence. Automatic
sending was paused. The subsequent text and image runs kept Mac file
sync off and enabled automatic sending only inside the test window.

After owner approval, the lab matched the marked Android card to the
single Mac file receipt using metadata. It confirmed deletion of that
card in the isolated app. No other card was selected. Neither the
original file nor a daily profile was modified. The private Android
sandbox did not allow a separate check of the stored bytes.

Three Mac text sends in the UID denial case all received
`remote_received`. The Android app had one allowed write, then zero,
then one. During the middle interval Android reported a fresh refusal.
The editor still pasted the first marker. After recovery it pasted
the third marker. The final 60 seconds added no writes or deliveries.

The first service-enabled run received the text and added one visible
card. Paste failed. There was no new allowed Android write. The service
had been enabled while the private UID still denied reads and writes.
Automatic capture, automatic application and both background directions
were enabled when inspected. The lab restored the foreground UID rules
and returned to the app before the next run. This first failure lacks
a host trace that could distinguish an unreadable baseline from another
application veto. It remains unresolved.

Both online service states passed the full four-paste sequence after
setup. Each Mac send had one remote receipt, one newly visible Android
card and one allowed app write. The editor pasted the text or decoded
PNG pixels and had zero writes on receipt. Each Android send had one
allowed editor write, zero app writes, one Mac commit, one application
and one pasteboard change. Each completed run ended with at least 60
seconds of stable endpoint observations and zero additional Android
writes. This measures real cross-application paste and allowed AppOps
accesses. It cannot count low-level OS writes independently.

### MacBook compatibility and resource checks after the Android fix

The MacBookPro18,3 ran Darwin arm64 with Go 1.27.4 and
`GOMAXPROCS=4`. The initial source was `577580fca`. The tagged discovery, timed
comparison and isolated cold diagnostic used `3256895d7`. Only the
physical controller and its instructions changed between these revisions.
The E2E drivers used private profiles. The discovery and file tests
used test processes on one host. None of these tests disconnected
the physical WAN.

| Replay | Result |
| --- | --- |
| `TestLANDirectLegacyPeer` and `TestLANDirectLegacySender` | Source builds of 2.4.0 and 2.5.2 each passed both directions. A new sender received `permission_denied` for the over-limit file. An old sender received `unsupported`. Both had zero publications and zero receiver commits before the subsequent ordinary delivery with `remote_received`. |
| `TestLANDirectMixedRoutes` | Direct and DERP controls passed. Both 65-byte refusals had zero measured peer bytes, offers, offer bytes and relay write requests over one second. These are fixture counters. |
| `TestLANDirectCutover`, `TestCLI/directory-lan-direct` | The directory and standalone file produced two publications, two matching receipts and two commits. The receiver-disabled control and sender restart passed. Rolling the same private receiver profile back to `05c21d1aa` preserved its identity, two grants, history and file checksums. |
| `TestLANDirectClipboardCutover` | Automatic text and image, binding direction, automatic pause, explicit send, reconnect, catch-up and newer local clipboard protection passed on synthetic clipboards. |
| `TestLANDirectFileFaults` | The mismatched data pin, audit cleanup, discard, lost first receipt and revocation checks passed. |
| `TestProductionSyncCompatibility` | Production services built without the test tag passed in 72.86 seconds. Pair submission took 8,541 ms with the local DERP fixture. The older unexplained production and benchmark pairing failures remain separate observations. |

The first six discovery tests, six focused Engine tests, revocation,
file lifecycle and untagged production compatibility reported 15
top-level passes. There were no skipped subtests in those runs.
The untagged Engine run omitted `TestLANSessionDiscoveryEndToEnd`
at compile time. Its result requires a separate `unic_e2e` build.

#### File transfer and cleanup

Run `TestNearbyFileLifecycleEndToEnd` with `UNIC_LAN_E2E=1` and
`UNIC_NEARBY_LOAD=1`. Four cycles each sent three 32 MiB + 1 byte
files. Every send opened its source once. All 12 publications matched
their original bytes. The first transfer on an established pairing
took 141.204–167.331 ms. Warm transfers took 105.635–107.810 ms.
Socket replacement took 27.255–27.358 ms. Transfers after replacement
took 105.157–107.166 ms. These are same-process workflow times.
The first send excludes initial discovery and approval.

Each close returned to 8 descriptors and 2 goroutines after collection.
Memory remained elevated between cycles. The later recovered windows
reached about 248 MB of process footprint. These short observations
cannot establish long-term memory stability or energy use on a phone.

#### Standard runs and discovery

Both `./bench run sync.local --candidate HEAD --json` and
`./bench run engine.lifecycle --candidate HEAD --json` completed.
Both reported an empty skip set and no findings. The MacBook verified
48 and 18 checksum entries respectively. These are standard standalone
runs. There is no comparison verdict. The workload selector at base
`4a41e19b0` did not match the Android host changes. The Android checks
are the supervised runs above.

For 1,024-byte text, the three measured rounds had median verification
times of 317.030 ms and 299.511 ms by direction. Their ranges were
306.993–318.100 ms and 282.782–303.856 ms. The local sync benchmark
uses the existing local DERP fixture. It does not measure a physical
LAN path. Each Engine reopen workload reported four goroutines in
all three rounds.

Run the isolated `TestLANDiscoveryLoadEndToEnd` loopback observer
with `UNIC_MDNS_LOAD` set to one mode per process. The observer
remained open for every mode.

| Mode | Time or cycles | Packets | Queries | Bytes | Peak extra descriptors / goroutines |
| --- | ---: | ---: | ---: | ---: | ---: |
| Off | 65 s | 0 | 0 | 0 | 0 / 0 |
| Pairing | 65 s | 16 | 7 | 2,104 | 2 / 2 |
| Authorized idle | 65 s | 3 | 0 | 615 | 1 / 1 |
| Churn | 100 cycles | 300 | 100 | 44,700 | 2 / 2 |

All four processes returned to their original descriptor and goroutine
counts. The tagged `TestLANSessionDiscoveryEndToEnd` also passed with
the race detector in 14.21 seconds.

#### Matched file timings

Keep the first 2.5.2 warm-up failure. The daemon exited during sender
startup. The path supplied to the Go test overlay differed from the
canonical temporary directory. A separate Go CLI probe selected the
original imports with the literal key and the replacement imports with
the resolved key. That distinction matters because 2.5.2 rejects the
newer audit key. The corrected harness resolved the source path and
checked that the timed sender did not receive the opt-in. No production
configuration or binary changed to accommodate the timing fixture.

Build matching CLI and daemon pairs with `unic_e2e`. Use the last
assisted test at `05c21d1aa` for the two older pairs and the independent
runner for the current pair. Omit the two unsupported audit settings
from the timed case on both runners. Close Tailcat before sending.
The fixture contains a 5 MiB + 3 byte body, a short text file and an
empty subdirectory. Send the directory first and the standalone large
body second. Check both receipts, both commits, the complete tree and
file hashes. Discard one warm-up per version. Rotate A-B-C, B-C-A,
C-A-B for three measured rounds.

| Source | Directory median and range (ms) | File median and range (ms) |
| --- | ---: | ---: |
| A · 2.5.2 `6e8d79cab` | 146.509 (146.268–150.190) | 229.253 (227.293–229.516) |
| B · phase 5 `d92d5d489` | 145.125 (143.935–147.855) | 231.973 (230.979–231.982) |
| C · independent LAN | 148.214 (142.339–151.707) | 227.273 (222.527–228.769) |

These times include CLI invocation through the receipt. Negotiation and
approval differ between runners. The small samples and different paths
do not establish a performance improvement or an acceptable regression.

### Shared evidence for #3317, #3318 and #3319

Use the [physical cold starts](#android-cold-start-with-an-unchanged-system-clipboard)
and [MacBook checks](#macbook-compatibility-and-resource-checks-after-the-android-fix)
with their stated boundaries. These local results supplement the
[phase 4 evidence](0058-phase-4-isolated-evidence.md) and
[phase 5 evidence](0058-phase-5-evidence.md). They do not close a
multi-platform item on the strength of one tested pair.

| Issue and item | Evidence available | Still open |
| --- | --- | --- |
| #3317 3.3–3.5 | Mac and Android selected and approved a single LAN binding after a complete fingerprint comparison. Separate MacBook Engine cases covered fresh and existing trust, crossing, repair, cancellation, expired votes, stale selection, disjoint and overlapping grants. The revocation suite covered both ends during transfers. | Native existing-trust append, certificate rotation and revoke-at-commit with counters on each platform. Additional native UI evidence and unsupported-version states. |
| #3318 4.3.3–4.3.4 | One isolated online pair started with no Mac peers or pending requests. The MacBook SDK exercised selection, bilateral consent, binding upgrade and unpairing. | Native negative-consent and wrong-key matrix with zero body reads, invitation channel variants and every code, ticket and QR path. |
| #3318 4.6.1–4.6.3 | Physical Android foreground return, service on and off, clipboard write denial and recovery. Isolated discovery covered advertisement lifetime, address families, pressure, observation replacement and listener recovery. | Local-network permission denial and recovery, real LAN changes, WAN-only changes, iOS runtime windows and the native ambiguity and cancellation capture set. A clipboard denial does not test local-network denial. |
| #3318 4.7.1–4.7.2 | Per-case manifests, pairing and restart controls, loopback multicast and process counters. | Full source, dial, handshake and body-read counts at the physical boundary. Mobile power and attributable per-platform idle costs. |
| #3319 5.1–5.3 | Reconnection to the same approved peer after both Android processes stopped. Independent Engine selection, foreground return, primary replacement, multiple devices and cleanup. | Dual physical cold boot with address changes, concurrent socket convergence and listener failures on each installed platform. |
| #3319 5.4–5.5 | One visible target and one remote receipt per successful Mac send. No extra Mac operations on unchanged Android restarts. Direct and DERP fallback controls and zero measured over-limit traffic. | Physical multi-provider routing, per-device queue and sequence counts, fallback budget review with comparable baselines. |
| #3319 5.6–5.7 | Synthetic clipboard ordering and catch-up, observed physical paste and denial, receipt loss after commit, discard and revocation. | Physical bidirectional slow-image ordering, saturation and the complete real-link receipt loss and identity change matrix. |
| #3319 5.8 | Same-host replays and a real online Mac and Android pair. The earlier file and directory observations used different revisions and remain separate. | Cross-platform initiator and provider matrix, energy, full per-direction counters and WAN isolation. |

Physical WAN disconnection and restoration were NOT_RUN by request.
There was no new physical iOS run, installed-release matrix, full-disk
experiment or physical P2P, DERP or Relay byte accounting. No timing
above establishes a rollout threshold. Decision archival, issue updates
on GitHub and final release acceptance remain open.

### First new Android copy after process restart

The owner approved a bounded change to [automatic selection](../contracts/sync-backend-contract.md)
after the [missed cold delivery](#android-cold-start-with-an-unchanged-system-clipboard).
At `33523c636`, activation cannot restart the Android startup budget.
Only the first eligible new automatic change can join the original
grant's reauthentication without a ready route. The interval includes
time spent starting with networking suspended. Desktop and iOS retain
their previous selection rules. No protocol, compatibility version or
public SDK changed.

#### Reopened Engine profiles

Run on a MacBook with two fresh profiles on an isolated multicast link.
The [scenario](../../engine/nearby_foreground_e2e_test.go) uses the public
Engine API. It pairs once, delivers the first text, closes the sender
and reopens its data directory. The next observation uses an empty
baseline and the same synthetic text in a new epoch. In the delayed
cases the original receiver returns 800 ms after observation starts.

```sh
UNIC_LAN_E2E=1 go test -count=1 -race -artifacts -v -timeout=6m ./engine \
  -run '^TestNearby(ColdClipboard|Foreground)EndToEnd$'
```

The first pass without the race detector used the following observations.
The columns count totals across the original and reopened sender.
Each accepted target must have a LAN route and a positive remote receipt.

| Android Engine start | Revision | Connected after copy | Local rows | Targets | Remote rows | Received records |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Active | Before fix at `7945f452b` with the new case | 831 ms | 2 | 1 | 1 | 1 |
| Suspended | Before fix at `7945f452b` with the new case | 830 ms | 2 | 1 | 1 | 1 |
| Active | Fixed implementation | 830 ms | 2 | 2 | 2 | 2 |
| Suspended | Fixed implementation | 997 ms | 2 | 2 | 2 | 2 |

The first fixture repeated an unchanged value in the same epoch for
the second-change control. That correctly produced no local change.
The corrected control uses a new value in that epoch. The first copy
already had a route. The later copy settled before the original deadline
without waiting for another return. The other host, expired budget and
revoked grant cases retained just the original delivery. A new approval
for the same device did not deliver the pending copy.

#### Operation retention during physical restart

The first extended pass with the updated APK finished all three pastes.
The next run stopped after one successful paste. The runner reported
a restart replay even though its four counters for new operations,
history rows, visible cards and pasteboard writes were all zero.
It had compared entire operation lists. A previous text operation was
near the [30-minute retention boundary](../contracts/engine-contract.md).
The failed receipt did not record which old operation disappeared.

With the same live pair and no copy, the lab watched two completed
operations disappear at ages 1,800,291 ms and 1,800,207 ms. Both
invalidated the exact list comparison. The remaining operations, full
history response, visible cards and Mac pasteboard generation stayed
unchanged. The [physical driver](../../e2e/mobile-to-desktop/lan_paste.py)
now counts expired completed operations separately during restart and
quiet observation. New or changed operations, early removal, missing
in-flight work, changed history and additional writes still fail the run.

#### MacBook replay on the fixed revision

MacBookPro18,3 ran `33523c636` on darwin/arm64 with Go 1.27.4.
The race-enabled recovery run passed all six cold and four warm cases.
The late Android and initially suspended cases connected 879 and 1,086 ms
after observation respectively. Both produced exactly two local rows,
two successful targets, two remote rows and two received records.
Cold-start acceptance used the same identity and no Tailcat backend.

The clipboard echo, bilateral approval, LAN binding upgrade, six-peer
and selection cases passed with the race detector. The revocation
scenario also passed. Production compatibility ran without the E2E
build tag and passed in 72.53 seconds. The package-level race checks
covered Runtime, LAN sessions and Delivery.

`make arch-check BASE=7945f452b8d4f81566dc2f0ac00dd382cb154429`
passed on the final implementation with default and `unic_e2e` tags.
The SDK root stayed at 192 functions and 91 single-call functions.
The two internal additions capture existing authorization revisions
and transfer their ownership to the session registry. They add no
public request type, protocol or new SDK delegation.

The affected workload report mapped the implementation to the Engine
and local sync suites. The three unmatched paths were two documentation
pages and the E2E catalog. Run the standard workloads serially.

```sh
./bench affected --base 7945f452b8d4f81566dc2f0ac00dd382cb154429 --json
for id in sync.local engine.lifecycle
do
  ./bench plan "$id" --json
  ./bench doctor "$id" --json
  ./bench run "$id" --candidate HEAD --json
done
```

Both standard runs completed with no skips or findings. The three
measured rounds for 1,024-byte text had median verification times of
309.987 and 304.331 ms in the two directions. Reopening identity used
four goroutines in every measured round and a median heap of 553,424
bytes. Neither workload measures physical Android power or startup
latency. No comparison across different network environments is implied.

The separate tagged discovery run at `408524d17` passed all eight
subcases under the race detector. The file lifecycle scenario passed
all four cycles. Each closure returned to eight file descriptors
and two workers, with both deltas zero. The runner commit changed
no production code relative to `33523c636`.

```sh
UNIC_LAN_E2E=1 go test -tags unic_e2e -race -count=1 -timeout=180s -v \
  -artifacts ./engine -run '^TestLANSessionDiscoveryEndToEnd$'
UNIC_LAN_E2E=1 UNIC_NEARBY_LOAD=1 go test -count=1 -timeout=180s -v \
  -artifacts ./engine -run '^TestNearbyFileLifecycleEndToEnd$'
```

#### Physical replay with startup recovery

The Mac and Android device retained one independent approval. The
upgraded private Android application had SHA-256
`8e582a41273010cae312e8339ffddcab66c38823704cfbe5fad82457b7cea2ff`.
The lab verified the previous signer and installed digest. The Engine
sources came from the staged production changes committed at `33523c636`.
The upgrade preserved the peer identity, fingerprint, grant and Mac
history. The Mac used the same regular service binary as the preceding
physical run. The WAN remained available.

The [updated runner](../../e2e/mobile-to-desktop/README.md#android-cold-start)
at `408524d17` used two fresh markers in separate complete runs. Both
runs used the same APK as the preceding failed snapshot comparison.
Each run delivered two identical Android text copies and one reverse
Mac text. The second Android copy was made while both processes were
stopped. All six pastes passed on `lan_direct`. Each delivery added one
operation, one history row and one visible Android card.

All six subsequent restarts with an unchanged clipboard reconnected
to the same peer. They produced zero new cards, operations, history
rows or Mac writes. Both final 60-second windows had zero additional
writes. Three old completed operations expired in the first window,
and none in the second. No newer operation disappeared. The physical
runner does not measure the instant of route selection inside the
Android Engine. The delayed-authentication timing comes from the
paired Engine scenario above.

The lab then repeated the full ordinary paste sequence in both service
states. It verified the installed foreground service separately from
the user preference. Both runs used the same dedicated editor and
AppKit driver. The per-case counts exclude the earlier failed probes.

| Android state | Mac to Android | Android to Mac | Extra writes during 60 seconds |
| --- | --- | --- | ---: |
| Foreground service off | Text and PNG pasted, one allowed app write per item | Text and PNG pasted, one Mac generation per item | 0 |
| Foreground service on | Text and PNG pasted, one allowed app write per item | Text and PNG pasted, one Mac generation per item | 0 |

A separate repeated denial sequence recorded three remote receipts
and one, zero and one app writes. The denied paste retained the first
marker. The final paste used the new marker. The service-on replay
restored the foreground UID rule before enabling the service. It did
not establish the cause of the earlier service-enabled veto.

These checks extend #3317, #3318 and #3319 for one previously paired
online Android and Mac combination. The earlier coverage limits still
apply. Physical WAN disconnection and restoration were NOT_RUN. No
additional release, host platform or transport combination is inferred.

#### Lab cleanup

Both test grants were removed. The private Mac service had no remaining
peer or pending request. The Android test application kept its updated
private build. The lab stopped the application and foreground service,
restored its UID rules and original automatic settings, then uninstalled
the temporary editor after checking its digest. The Android daily
application remained stopped. The Mac daily application and original
pasteboard were restored. The original Android clipboard was unavailable.
