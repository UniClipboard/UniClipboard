# Phase 5 local evidence for #3319

The [execution plan](0058-independent-lan-direct.md) remains open. This record covers two isolated Engine profiles on one Darwin arm64 host with Go 1.27.4. The mac and ios labels identify fixture roles. Neither label establishes native host acceptance. No test accessed the user's clipboard. The original installed Mac-to-Android failure has no attributed cause here.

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
| 5.1.2 | Partial. Window dismissal, removal of hints and revocation during drain passed. A late attempt read zero bytes. | Revoke a queued full Engine job. |
| 5.2.1 | Pass at transport level. Both opposite and same-direction races produced two successful dials, one matching primary, two concurrent commits and two receipts. | Native races remain separate. |
| 5.2.2 | Partial. One admitted transfer completed on the retiring socket. Revocation interrupted the held transfer in a separate run. | Preferred-direction failure with a changing candidate set and an image. |
| 5.3.1 | Partial. Pairing and authorized recognition passed. | Browser and announcement counters for every demand transition. |
| 5.3.2 | Partial. With multicast discovery off and Tailcat absent, B and A independently reauthenticated using learned listeners in 22.537 and 20.174 ms. Each round had two commits and two receipts. Tamper, grant, network and permission fixtures passed. | Scheduled listener refusal, retry backoff and cancellation matrix. |
| 5.3.3 | Partial. Both Engines closed and reopened using their original profiles. Both initiator rounds rediscovered via mDNS and sent both ways without new approval or injected addresses. | Process restart with changed host addresses and independent fallback counters. |
| 5.3.4 | Not run on native hosts. | Service, suspension, permission and network transitions. |
| 5.4.1 | Partial. One scheduled LAN target per text transfer. | Simultaneous live P2P, Relay and LAN eligibility with dispatch counters. |
| 5.4.2 | Partial. Automatic sends and delivery package tests passed. | Full selection, plugin, policy and queued replacement matrix. |
| 5.5.1 | Partial. Warm reuse passed. Joining a recent attempt shares an absolute deadline with subsequent ordinary LAN dialing. | Slow, refused and multiple addresses with measured aggregate time and WAN byte counters. |
| 5.5.2 | Partial. Revocation and denied reads passed. | Alternate route matrix, proof failure during fallback and oversized WAN isolation. No automatic reroute after loss of a queued LAN-only session. |
| 5.5.3 | Not assessed. | Per-route latency and P2P freshness boundaries. Keep production timeout values unchanged. |
| 5.6.1 | Partial. Both initiators paused a 2 MiB host file at 1 MiB. Text completed and applied before release. Late file history was readable and automatic overwrite returned conflict. | Image and native no-echo checks. |
| 5.6.2 | Partial. Stalled body, cancellation and reverse traffic passed. Both transport runs returned to three workers with zero remaining streams. | Full saturation, memory and fairness measurements. |
| 5.7.1 | Partial. Forced post-commit loss and a separately authenticated replacement yielded one query, one body and one commit. | Full dispatch faults before offer and mid-body, plus native apply counts. |
| 5.7.2 | Partial. A negative lookup stayed unconfirmed with one query and no body replay. | Drop the query response, change sender, revoke during query and inspect manual retry history. |
| 5.8.1 | Not run. Resource selection returned no matching idle host. All 29 MacBook simulators were unavailable. Local Android was not ready. | Native matrix and the seven outstanding phase 4 checks. |
| 5.8.2 | Partial. See measurements below. | Idle, churn, suspension, multicast and power matrix. |
| 5.8.3 | Partial. Local replay and sanitized results above. | Native artifacts and full per-stage counters. |

## First failures

- Same-direction dialing initially used a coalesced observation. A second fixture using multiple interfaces also failed before readiness. Its exact failure stage was not captured. An independent second dial scoped to the fixture listener passed.
- Reopening both profiles before authorized presence was implemented timed out at 30 seconds waiting for reconnection. Two cold runs and the joint run subsequently passed.
- Both receipt scenarios originally committed once and read seven bytes with zero queries. The replacement-session implementation issued one query in each case and confirmed only positive evidence.
- The first stopped-listener run checked the second endpoint after the faster peer had finished. The fixture now checks session identity before the final barrier.
- The first concurrent run used manual text application, which does not advance automatic ordering. Replaying with automatic application blocked the late write in both directions.

## Performance scope

`./bench compare sync.local --base 70d907494997c05db931d286eaf2909814a476f2 --json` ran four rounds per revision against `00f2b0e2d`. With 1 KiB text, verified time changed from 341.24 to 295.75 ms in one direction and from 259.36 to 276.59 ms in the other. The tool returned `unassessed`. The final `./bench run sync.local --quick --json` at `0153f731e` returned `insufficient_evidence`. Both artifact checksum manifests verified. These workloads do not isolate LAN setup. The affected-scenario scan also matched Engine and service workloads. Unmatched paths included documentation and the local pairing-window timestamp in the authenticated connection. The latter adds no wire field or I/O.
