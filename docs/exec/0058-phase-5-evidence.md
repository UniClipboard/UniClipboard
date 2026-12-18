# Phase 5 local evidence for #3319

See the [shared online checks and remaining gaps](0058-phase-6-evidence.md#shared-evidence-for-3317-3318-and-3319) for 5.1–5.8. The physical Mac and Android pair kept the WAN available.

The [execution plan](0058-independent-lan-direct.md) remains open. The initial run used two isolated Engine profiles on one Darwin arm64 host with Go 1.27.4. The follow-up below also ran separate Engine executables on an iOS simulator and a physical Android device. The mac and ios labels identify fixture roles. Neither label establishes native host acceptance. No test accessed the user's clipboard. The original installed Mac-to-Android failure has no attributed cause here.

## Revisions and replay

Baseline `70d907494997c05db931d286eaf2909814a476f2` passed the existing nearby, approved and recent scenarios before the changes. A one-way listener failure was not measured on that revision. The joint race run used `0153f731e93cc683738378b363a6a109a196c767`. Fixture SHA-256 values were `ae046c0defa4942067bb2e831566980447f7652ffa35d7a5f9393e182a482e19` for nearby and `d25c3820143b96ea6e61bbebdb46cffb5d020fd558075377f85e39d4ce2d179e` for recent. The stopped-listener binary used the fixture at `b3fe7042a` with SHA-256 `672c8d3358194dbb13ebcf1ae19f06e34bce6946b8c4560729a8d6f75fb3091b`. Later changes extended the concurrent workload and bounded the deadline across candidate types.

Use a private LAN with multicast allowed. Run from the repository root. Go writes the scheduled test evidence into its artifact directory. Preserve verbose output locally for transport counters.

```sh
set -eu
export TMPDIR=/private/tmp GOMAXPROCS=5 UNIC_LAN_E2E=1
UNIC_NEARBY_RESTART=1 go test -race -artifacts -timeout=110s -count=1 -parallel=2 -v ./engine/internal/transport/lan ./engine -run '^(TestLANApprovedSessionEndToEnd|TestLANRecentEndToEnd|TestIndependentLANRevocation|TestIndependentLAN|TestNearbyEndToEnd)$'
UNIC_NEARBY_CONCURRENT=1 go test -race -artifacts -timeout=70s -count=1 -parallel=2 -v ./engine -run '^TestNearbyEndToEnd$'
out=$(mktemp -d)
go test -race -c ./engine -o "$out/engine.test"
shasum -a 256 "$out/engine.test"
for seconds in 5 29 31 60; do
  UNIC_NEARBY_STOP_LISTENERS=1 UNIC_NEARBY_IDLE="${seconds}s" "$out/engine.test" -test.parallel=2 -test.v -test.run '^TestNearbyEndToEnd$' -test.artifacts -test.outputdir="$out" >"$out/$seconds.log"
  test "$(grep -c 'listeners_stopped=true same_session=true' "$out/$seconds.log")" = 8
done
```

## Results in plan order

A partial result leaves its criterion open. Transport fixtures use actual authenticated streams but do not exercise every Engine dispatch or host callback.

| Criterion | Observed result | Missing evidence |
| --- | --- | --- |
| 5.1.1 | Partial. Four idle intervals, two initiators, two directions each. All 16 scheduled sends retained the exact session after both listeners stopped. Each sender verified a single LAN target and positive receipt. Each receiver verified one incoming item and its history. | Independent dial, grant and Relay counters. |
| 5.1.2 | Partial. Window dismissal, removal of hints and revocation during drain passed. A late attempt read zero bytes. | Queued removal also passed with a live alternate. Unpair during queue drain remains open. |
| 5.2.1 | Pass at transport level. Both opposite and same-direction races produced two successful dials, one matching primary, two concurrent commits and two receipts. | Native races remain separate. |
| 5.2.2 | Partial. One admitted transfer completed on the retiring socket. Revocation interrupted the held transfer in a separate run. | Preferred-direction failure with a changing candidate set and an image. |
| 5.3.1 | Partial. Pairing and authorized recognition passed. | Browser and announcement counters for every demand transition. |
| 5.3.2 | Partial. With multicast discovery off and Tailcat absent, B and A independently reauthenticated using learned listeners in 22.537 and 20.174 ms. Each round had two commits and two receipts. Tamper, grant, network and permission fixtures passed. | Scheduled listener refusal, retry backoff and cancellation matrix. |
| 5.3.3 | Partial. Both Engines closed and reopened using their original profiles. Both initiator rounds rediscovered via mDNS and sent both ways without new approval or injected addresses. | Process restart with changed host addresses and independent fallback counters. |
| 5.3.4 | Not run on native hosts. | Service, suspension, permission and network transitions. |
| 5.4.1 | Partial. One scheduled LAN target per text transfer with a live independently authorized TCP peer plugin. | Simultaneous Relay eligibility and full dispatch counters. |
| 5.4.2 | Partial. Automatic sends and delivery package tests passed. | Queued replacement passed. Full selection and policy combinations remain open. |
| 5.5.1 | Partial. Warm reuse passed. Joining a recent attempt shares an absolute deadline with subsequent ordinary LAN dialing. | Slow, refused and multiple addresses with measured aggregate time and WAN byte counters. |
| 5.5.2 | Partial. Revocation, denied reads and pre-offer fallback to the authorized TCP plugin passed. | Alternate route matrix, proof failure during fallback and oversized WAN isolation. No automatic reroute after loss of a queued LAN-only session. |
| 5.5.3 | Not assessed. | Per-route latency and P2P freshness boundaries. Keep production timeout values unchanged. |
| 5.6.1 | Partial. Both initiators paused a 2 MiB host file and a generated PNG at 1 MiB. Text completed and applied before release. Late file history was readable and automatic overwrite returned conflict. | Native clipboard no-echo checks. |
| 5.6.2 | Partial. Stalled body, cancellation and reverse traffic passed. Both transport runs returned to three workers with zero remaining streams. | Full saturation, memory and fairness measurements. |
| 5.7.1 | Partial. Forced post-commit loss and a separately authenticated replacement yielded one query, one body and one commit. | Full dispatch also passed the pre-offer and mid-body faults below. Native application counts remain open. |
| 5.7.2 | Partial. A negative lookup stayed unconfirmed with one query and no body replay. | Lost query responses stayed unconfirmed. Change sender, revoke during query and inspect manual retry history. |
| 5.8.1 | Partial. Both native Engine matrices below passed. | Application matrix, WAN isolation and phase 4 host checks. |
| 5.8.2 | Partial. See measurements below. | Idle, churn, suspension, multicast and power matrix. |
| 5.8.3 | Partial. Local replay and sanitized results above. | Full per-stage counters and platform application artifacts. |

## First failures

- Same-direction dialing initially used a coalesced observation. A second fixture using multiple interfaces also failed before readiness. Its exact failure stage was not captured. An independent second dial scoped to the fixture listener passed.
- Reopening both profiles before authorized presence was implemented timed out at 30 seconds waiting for reconnection. Two cold runs and the joint run subsequently passed.
- Both receipt scenarios originally committed once and read seven bytes with zero queries. The replacement-session implementation issued one query in each case and confirmed only positive evidence.
- The first stopped-listener run checked the second endpoint after the faster peer had finished. The fixture now checks session identity before the final barrier.
- The first concurrent run used manual text application, which does not advance automatic ordering. Replaying with automatic application blocked the late write in both directions.

## Performance scope

`./bench compare sync.local --base 70d907494997c05db931d286eaf2909814a476f2 --json` ran four rounds per revision against `00f2b0e2d`. With 1 KiB text, verified time changed from 341.24 to 295.75 ms in one direction and from 259.36 to 276.59 ms in the other. The tool returned `unassessed`. The final `./bench run sync.local --quick --json` at `0153f731e` returned `insufficient_evidence`. Both artifact checksum manifests verified. These workloads do not isolate LAN setup. The affected-scenario scan also matched Engine and service workloads. Unmatched paths included documentation and the local pairing-window timestamp in the authenticated connection. The latter adds no wire field or I/O.

## Scheduled sends on two native pairs

The production code is at `ad5c34a27` relative to `a234c3ef3`. The native builds used the same production files. A subsequent lint edit changed only the fixture's result formatting branch to a switch. The compiled fixture hash was `e6085f4750bdbbbd92dfdbd40550a25daab6ccb0d5af73342e4a20942c87a68a`. The fault overlay hash was `01482a1d4901fad808ad62ff6440291dc305577854f67a086c278bab48589fa7`. The overlay instruments grant, commit and query handling in test binaries only.

| Pair | macOS binary SHA-256 | Second binary SHA-256 |
| --- | --- | --- |
| MacBook and disposable iPhone 16 simulator, iOS 26.5 | `ca7c7be33113fadf54c5feef9bb35cac6c3ffa6bac93fed303e186522a095673` | `55a7e1dd24c09b67ea3ea61da23eb85859e9cdb199b305209a6ec3e4757eb4b3` |
| Local Mac and physical Android 16 arm64, NDK 27.1.12297006 | `863efef6773f37cdd2c894bfba84a75099a55059733b1e3c55f50a1b8a1dfbe3` | `950c24c79450c7980d9e0bed8a79e27ac782cd893f4915871fd4b41f5d4e487d` |

Both pairs used private temporary profiles, real mDNS selection, mutual approval, ordinary clipboard observations, history checks and simulated host application. The Android driver maps the fixture's second role (`ios`) to the Android executable. ADB exchanged only public identity checks and coordination markers during the test. The clipboard payload traveled over the authenticated LAN connection. Tailcat was absent. WAN was available without a traffic meter. No OS permission changes, installed app replacement, native clipboard writes or UI automation occurred.

Each cell below covers two fresh pairings, one initiated by each side. Counts are **per pair**, across both initiators.

| Scenario | iOS simulator | Physical Android | Evidence |
| --- | --- | --- | --- |
| restart | Pass | Pass | Reopen both Engines with the original profiles, rediscover without injected addresses or new consent, four commits and four receipts. |
| oneway | Pass | Pass | Stop the initiator's listener, suppress authorized mDNS, drop the session and reconnect via learned listeners. Four commits and four receipts. |
| lost | Pass | Pass | Drop four receipt streams after commit. Four grants, four commits and four positive queries. |
| unconfirmed | Pass | Pass | Drop four final receipts and four query responses. Four commits and four unconfirmed targets. No second grant or body. |
| concurrent | Pass | Pass | Pause the file after 1 MiB in both directions. Text applies first. Two late writes blocked. |
| image | Pass | Pass | Pause a generated PNG after 1 MiB in both directions. Text applies first. Both image history entries remain readable and automatic overwrite fails with conflict. |
| midbody | Pass | Pass | Interrupt two images at 1 MiB. No partial image delivery. Two subsequent texts committed. |

Run in the repository root with a dedicated shutdown simulator or one authorized Android device on the same LAN. The iOS script shuts down only the selected simulator. The Android driver removes its temporary directory. Use a new output directory per build.

```sh
export UNIC_NEARBY_MATRIX=1
UC_MDNS_SIMULATOR_ID="${RESERVED_UDID:?}" bash engine/testdata/nearby-ios.sh
out=$(mktemp -d)
python3 engine/testdata/nearby-overlay.py "$out"
GOOS=android GOARCH=arm64 CGO_ENABLED=1 CC="${ANDROID_NDK_HOME:?}/toolchains/llvm/prebuilt/darwin-x86_64/bin/aarch64-linux-android26-clang" go test -tags sqlite_fts5 -c -overlay="$out/overlay.json" -o "$out/android.test" ./engine/nearby_e2e_test.go
go test -c -overlay="$out/overlay.json" -o "$out/mac.test" ./engine/nearby_e2e_test.go
for mode in image midbody unconfirmed restart oneway lost concurrent; do
  UC_ANDROID_MODEL="${AUTHORIZED_MODEL:?}" python3 engine/testdata/nearby-android.py "$out" "$mode" || exit 1
done
```

### Dual authorization and queued work

At `de96b3e64` two profiles also authorized independent TCP peer plugins. The race-enabled package binary SHA-256 was `713eafbc23765508fe4f376c51733e595286445eb4fa64e6a4d7a21ea04adf2b`. The ordinary and replaced cases each produced two grants, two commits and one LAN target per send. Both queued disconnects produced one P2P target per send, zero LAN grants and zero LAN commits. A local plugin write does not prove remote receipt. The receiver independently checked the body and origin. Removing the LAN binding before the first offer failed the queued operation, with zero grants and no received items despite a live TCP alternative.

```sh
export TMPDIR=/private/tmp UNIC_LAN_E2E=1
out=$(mktemp -d)
python3 engine/testdata/nearby-overlay.py "$out" package
go test -race -overlay="$out/overlay.json" -c -o "$out/check" ./engine
for mode in revoked replaced queued ordinary; do
  mkdir "$out/$mode"
  UNIC_NEARBY_GATE="$out/$mode" UNIC_NEARBY_FAULT="$mode" "$out/check" -test.timeout=85s -test.parallel=2 -test.v -test.run '^TestNearbyAlternateEndToEnd$' >"$out/$mode.log" 2>&1 || exit 1
done
```

### Failures and remaining scope

- The original queued loss failed before any offer. Device registration had excluded every later peer backend. Delivery now pins independent alternatives at registration.
- Closing just the receipt stream left the original socket alive with no replacement. Retiring that primary enabled a query. A race-enabled run still failed between selection of a nonpreferred replacement and opening its query stream. The query now follows a superseding primary once within the existing deadline. A separate run lost four responses and retained four unconfirmed targets.
- The first dual-plugin race run failed before a LAN grant. The fixture had checked only TCP readiness. It now checks both bindings on both hosts. The first failure did not record the route or error code, so its exact cause is unresolved.
- The first Android build omitted `sqlite_fts5` and failed at database open. The tagged build passed. The first interruption assertion mistook a retained text receipt for an image. The corrected check inspects the representation and the separate commit counters.
- The first MacBook matrix reservation was unavailable. The runner waited for an idle host. Temporary simulators were deleted after shutdown. No existing simulator was stopped.
- Phase 4 cross-checks 4.3.3 and 4.3.4 remain open for negative consent and existing-trust scenarios. Checks 4.6.1–4.6.3 remain open for native permission changes, real suspension and application interactions. Check 4.7.1 has partial executable evidence. Check 4.7.2 lacks mobile power and full process and network measurements.
- The affected-scenario scan covered six Engine workloads, service memory and local sync. The unmatched paths at the production revision were documentation. The quick local sync run completed with verified checksums and `insufficient_evidence`. It provides no performance verdict. The setup ceiling remains experimental. No production timeout changed.
