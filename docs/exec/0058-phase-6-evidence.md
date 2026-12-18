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
