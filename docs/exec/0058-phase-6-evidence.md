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
