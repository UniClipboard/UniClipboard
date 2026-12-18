# 0058 phase 4 isolated discovery evidence

Checkpoint for [#3318](https://github.com/UniClipboard/UniClipboard/issues/3318) on 2026-12-17. [Acceptance plan](0058-independent-lan-direct.md#phase-4--add-private-discovery-sources). Phase 3 acceptance is still open. The maintainer requested local development without UI. These results do not enable production discovery or close either gate.

## Environment and reproduction

Source `f281894d9ac6d0f24b70ce33a85e2506570654a1`, base `674624c431517eb38fc3a5af2f26905291270415`. macOS 27.0 arm64, Go 1.27.4, GOMAXPROCS=4. Two temporary profiles on one host. The multicast fixture joins the loopback interface with multicast TTL zero. The identity sockets use an eligible private local address. No system clipboard, native permission prompts or user profiles. No WAN firewall or external-call trace was installed. The multicast-only case instantiates no Tailcat provider. The negotiated-session case uses the Tailcat plugin and a controlled local test transport.

Run from a clean checkout with a private IPv4 interface and multicast-capable loopback. Preserve failures separately. Do not export packet contents or addresses.

```sh
export UNIC_LAN_E2E=1 GOMAXPROCS=4
unset UNIC_MDNS_E2E UNIC_DUAL_SOURCE_E2E UNIC_MDNS_STAGGER
go test -p 1 -count=1 -race -tags unic_e2e -timeout 120s -v \
  ./internal/landirect ./engine/internal/transport/lan ./engine \
  -run 'TestLAN(RecognitionReplay|PeerProof|ApprovedSession|BilateralApproval|SessionDiscovery)EndToEnd$'
export UNIC_MDNS_E2E=1
go test -race -count=2 -v ./engine/internal/transport/lan -run '^TestLANApprovedSessionEndToEnd$'
UNIC_DUAL_SOURCE_E2E=1 go test -race -count=1 -v ./engine/internal/transport/lan -run '^TestLANApprovedSessionEndToEnd$'
UNIC_MDNS_STAGGER=1 go test -count=2 -v ./engine/internal/transport/lan -run '^TestLANApprovedSessionEndToEnd$'
```

The synthetic fixture transfers 16 repetitions of the hex SHA-256 of the stage and direction label. Local non-race test binary and fixture SHA-256 values follow. Build paths can affect the binary digest.

```text
85ee490c2d11a8db39a9eab535a49e3f3141dce1dd2b079f683821d00d50b308  lan.test
c9856a387c6421b2ddf88f6c120ebca2a71f94eef48a36ff26654306641b442c  engine/internal/transport/lan/approval_e2e_test.go
000b9c7324a818018f4ab488a7be943e4d6e7231dd5af66de73bf50abeb84289  engine/internal/transport/lan/discovery_e2e_test.go
3b92d55723ecacb3a8cab2b0c3fc02b1c71a0843b8c381a1fbb997873ad5baf2  engine/lan_discovery_e2e_test.go
bd6ddd3a906f3fb3856c3469a66c41afdbd6d1a978c3e3401c7b9ccf4e270e8b  internal/landirect/identity_e2e_test.go
```

## Mobile browser checkpoint

At `e1d671bec8cb3afbce40137cb8c9ed6f38b17e43`, repeat the race command
above. The first two sources exercise conflict and expiry. A controlled native
browser then supplies the only dialable endpoint. The first, restart and
regrant runs each completed two commits and two receipts after withdrawal
and cancellation. A late callback produced no hints. This exercises the Go
source boundary. It does not exercise an OS resolver.

Regenerate Java and Objective-C headers with `bindings/.bin/gobind` from the
bindings module (`-lang=java,objc -outdir="$OUT" ./mobile`). The Android
adapter compiled with the generated Java sources and Android 36 android.jar.
The iOS adapter passed Swift type checking for arm64 iOS 16 simulator with
a Clang module named UnicCore exporting the generated Mobile.objc.h. The
generated header produced an NSObject initializer nullability warning.
`go -C bindings test ./mobile` passed. The Expo configuration check confirmed
the default test configuration is unchanged and the opt-in adds the service
without dropping existing services. No installed-app or OS permission test
ran. The local device validation resource was busy.

The first push stopped on an import grouping difference in the test-only
Engine hooks. Applied goimports before retrying the repository checks.

## Follow-up verification

Run the following commands separately. The multicast observer uses a
loopback-only group and a documentation address. The session test uses two
temporary Engine profiles, a controlled Tailcat transport and two temporary
history databases. Neither test accesses the system clipboard.

```sh
UNIC_MDNS_E2E=1 go test -race -count=1 -timeout 20s -v \
  ./engine/internal/transport/lan/discovery -run '^TestLANAdvertisementEndToEnd$'
UNIC_LAN_E2E=1 go test -race -tags unic_e2e -count=1 -timeout 55s -v \
  ./engine -run '^TestLANSessionDiscoveryEndToEnd$'
```

The first multicast check failed at 1.00 s with `incorrect withdrawal`.
The observer incorrectly expected a goodbye immediately after the first
announcement. The adapter receives looped-back PTR questions and schedules
a response no earlier than one second after its previous response. The
corrected observer verified an unchanged endpoint, host, instance and TXT
on refresh at 1003 ms. It observed two announcements, one refresh and two
goodbyes (1025 DNS response payload bytes in two seconds, excluding questions
and network headers). The host and instance changed at pairing expiry. The
new announcement had pairing disabled. Shutdown withdrew it. The test does
not measure the fifteen-minute periodic rotation or idle power.

With multicast off, both peers confirmed Tailcat session loss. The three
cases withdraw the source after disconnect, let a four-second hint expire,
or withdraw between the two user approvals. Each case sent one synthetic
1 KiB clip per direction over the original authenticated socket with no
other dial available. Each receiver checked the bytes and one history
commit. Each sender checked the remote receipt. Canceling the network
generation closed both multiplexers. This verifies the LAN transport with
fixture send and receive handlers, not production route scheduling.

On macOS, a standalone Swift harness used the unchanged iOS browser source
with an instrumented sink and the system Bonjour resolver. An isolated
Go advertiser on the same host announced a temporary private listener for
16 seconds. The sink matched the intended endpoint, pairing flag and
positive TTL, then observed removal. This does not cover iOS permissions or
the installed app. Android 16 refused installation of the isolated test APK
with `INSTALL_FAILED_USER_RESTRICTED`. No NSD result was collected. No
permission settings were changed and installation was not retried.

## Simulator evidence, 2026-12-18

Revision `08102a557f6b87f8f3d3f32cf30c68930b769ecb`. The macbook host
ran the two simulators serially with isolated test sinks. Neither test used
the installed application, a system clipboard, a stored pairing, a relay
or a production service. The temporary advertiser used an ephemeral TCP
listener on a private IPv4 interface, pairing enabled and a 16-second
lifetime. Each sink checked the expected endpoint digest, positive TTL and
pairing flag before sending a random 16-byte challenge. Success requires
an identical response and a removal callback after the advertiser exits.

| Platform and path | Observation | Scope |
|---|---|---|
| iPhone 17 Pro, iOS 26.5 simulator, SDK 27.2 | Matched, echoed and withdrew the host advertisement. | Swift adapter via a simulator executable and system Bonjour. No bundled-app permission prompt. |
| Pixel 8, Android 14 API 34, Emulator 36.5.11, host advertiser | NSD started on Wi-Fi and produced zero observations. The earlier run on the original Mac also found no match. | Host-to-emulator discovery failed. No NSD-selected TCP or withdrawal result on this path. |
| Same Android emulator, independent Go advertiser process inside the guest | One matched observation, identical echo and withdrawal. No failure before stop. | Exercises the Java adapter and Android NSD inside one guest only. |

The first Android guest run reported `failed=true` together with successful
match, echo and removal. The original sink counted any unavailable notification
as a failure. A diagnostic sink recorded the state before cancellation and
identified the subsequent notification from `onDiscoveryStopped`. Both
paths reported normal stop and no unexpected loss. The browser source did
not change. The Go binding retires its sink before calling native stop.

A separate unicast control initially passed, then failed during dialing on
a fresh emulator boot. Keep both results. On a third boot the first probe
reported network or host unreachable. The same listener echoed the challenge
at offsets 4 and 9 seconds. Concurrent seven-second multicast observers
filtered for the fixture service, address and port. The host observed two
responses and the guest observed zero. This locates the visibility gap
before the Android browser callback in this environment. It does not
establish which virtual network component dropped the packets, a general
four-second startup delay or a cause for a physical device failure.

Reproduce with the simulator evidence bundle. Run the Apple probe with
`simctl spawn`, then the Android instrumentation with both host and guest
advertisers. Perform the independent multicast and TCP controls on a fresh
emulator boot. The probes substitute callback sinks. They do not verify
gomobile runtime wiring, bilateral approval, encrypted clip delivery,
suspension, Wi-Fi transitions or physical devices.

## Results and limits

| Step | Observed | Open |
|---|---|---|
| 4.1 | Two injected sources, refresh, replacement outside the subnet, withdrawal, expiry, conflicting expected identities, stale selection and late callbacks passed. Both directions transferred after withdrawal. | Multi-interface churn and saturation under concurrent traffic. |
| 4.2 | Both profiles found the peer over IPv4 multicast. The adapter publishes random instance and host labels, version and pairing flag. Linux and Windows discovery package cross-builds succeeded. | Separate hosts, external packet privacy audit, split DNS records, native adapter comparison, IPv6, rotation and WAN isolation. |
| 4.3 | Matching four-digit labels, duplicate selection rejection and scoped bilateral decisions passed. Each stage (first, restart, regrant) verified one committed history row and receipt per direction. The Engine suite also passed the existing ten approval cases. | Approval was programmatic. UI, invitation and scanner regressions remain unverified. |
| 4.4 | Reopened profiles and fresh listeners in reverse order. No preselected public key or seeded address in multicast-only discovery. Wrong relationship and replay on a fresh TLS connection were rejected. | Both physical addresses changing, both cold-start initiators, adversarial load and full privacy review. |
| 4.5 | Negotiated session delivered an independent listener address without multicast. After scoped approval, blocking the session and withdrawing the source left zero hints. Three lifecycle cases each verified two history commits and two receipts. Separately, a multicast observation and synthetic authorized frame for one address gave one target and two directional clipboard commits with receipts. | Distinct addresses, both source orders, removal of an actual binding and in-flight handshake revocation. The isolated session test substitutes the endpoint callback. No deployed protocol switch. |
| 4.6 | Canceling the network generation closed the outgoing socket. Source cancellation alone preserved it. The Swift adapter discovered and withdrew the test service on macOS and iOS Simulator. Android NSD passed within one emulator and missed the host advertisement. | Native permission denial and recovery, suspension, Android NSD, Apple Bonjour, platform power checks and physical device matrix. No UI changes. |
| 4.7 | Race checks, architecture checks for both tag sets, strict incremental lint and docs checks passed. | Hardware, power, idle wakeups, peak work, sustained load, multicast volume and native shutdown measurements. |

First architecture failure: two fixture methods changed the tagged SDK. Moving them into a test-only file restored the original SDK surface. No failed transfer run was discarded. The original dual-source restart fixture could not establish multicast-only rediscovery. The final runs separate those modes.

## Timing observations

At `e35ac65bc79858fe15b255a1e8b7845ea48d575e`, run the approved-session test five times without race instrumentation and with multicast enabled. Compare with five runs at the base using explicit hints. Both runs produced 30 commits and 30 receipts. The candidate includes an intentional invalid relationship attempt and a second observation on restart. These end-to-end readiness times are not isolated protocol benchmarks.

| Stage | Base median (µs) | Candidate median (µs) | Candidate range (µs) |
|---|---:|---:|---:|
| First | 4559 | 3297 | 2885–4038 |
| Restart | 1979 | 2502 | 2200–1002833 |
| Regrant | 2900 | 3057 | 1889–5495 |

Preserve the 1002833 µs restart outlier. On the final multicast-only fixture, delaying the second browser by 100 ms produced six discovery times of 1000502–1004175 µs from the first start. This reproduces the one-second response floor when the second browser misses the initial announcement. It does not prove the exact packet sequence in the earlier outlier.

The independent production smoke measurement `./bench run sync.local --quick --json` at the candidate above completed one round, with 1 KiB verification times of 284.014 and 253.401 ms. Verdict `insufficient_evidence`. This does not exercise the isolated discovery path. No performance pass is claimed.

## 4.4a — Reconnect after losing the last socket

Historical run at `288584d27`. See [bidirectional listener learning](#44a--bidirectional-listener-learning) for the current behavior.

On 2026-12-18, the macbook runner built an arm64 iOS Simulator executable
with Go 1.27.4 and the iPhoneSimulator 27.2 SDK. An iPhone 17 Pro running
iOS 26.5 hosted two isolated Engine profiles in one process. Each had its
own identity, database and TCP endpoint. No mDNS browser, advertiser,
Tailcat plugin, relay or OS clipboard participated.

[The scenario](../../engine/internal/transport/lan/recent_e2e_test.go) first
failed to compile on base `2ca7f92aa` because the recent lookup and reconnect
operation did not exist. The first architecture check rejected the transport
import of the device service. Moving authorization and orchestration into
the device service restored the dependency boundary. The first simulator
run passed with the real expiry timer. The final test also checks the
bootstrap cancellation error to satisfy strict lint.

1. Supply the listener once through an isolated source. Approve both peers,
   withdraw the source, admit the session, then close both multiplexers.
2. Select only the peer ID on the original link. Check a second accept,
   a distinct signed transcript and paired recognition. Reject first contact.
3. Send 1 KiB in each direction. Compare stored bytes and require exactly
   one commit and one remote receipt per direction. Repeat with roles swapped.

| Build | Readiness in each role | Checks |
|---|---|---|
| Before the cancellation assertion | 9.022 ms, 24.500 ms | Both transfers per run passed. After 121 seconds the hint could no longer initiate a connection. Total 122.00 s. |
| `288584d27967a97d26f7cfba431e03d6b9d78487` | 4.663 ms, 9.078 ms | Four commits and four receipts. Both runs rejected missing hints, incoming source ports and replacement links. Separate checks rejected retired links, revoked grants, changed revisions and failed listeners. Total 0.49 s without the expiry wait. |

These are individual observations from lookup through initiator readiness.
The simulator binary SHA-256 digests in table order were
`5edd7bcb9288a7220dfb2494cdd051876a4cdd768308ac8e9e96de4e030dc0f8`
and `9158a88e2d49ceb9205805d63f95a1b2ba7e547200436c9b28960e53f8902772`.

Run on a private interface in an isolated checkout. For the simulator,
cross-compile the same package with `go test -c`, an arm64 iOS simulator
clang target and CGO. Run the test binary via `xcrun simctl spawn` with
the same variables prefixed by `SIMCTL_CHILD_`.

```sh
UNIC_LAN_E2E=1 UNIC_RECENT_TTL_E2E=1 go test -count=1 -v -timeout 200s \
  ./engine/internal/transport/lan -run '^TestLANRecentEndToEnd$'
```

Only the previous dialer learned a listener. Each reversed run established
its own prior outbound connection. This does not prove cross-host reachability,
Android multicast support, cold-start recovery or production send scheduling.
The last item belongs to #3319.

## 4.4a — Bidirectional listener learning

This run supersedes the outbound-only 120-second policy above. The new
[scenario](../../engine/internal/transport/lan/recent_e2e_test.go) uses two
isolated Engine profiles with distinct keys, databases and live TCP listeners
in one arm64 iOS Simulator process on macbook (iPhone 17 Pro, iOS 26.5,
iPhoneSimulator SDK 27.2, Go 1.27.4). No app clipboard, network firewall,
mDNS source, Tailcat plugin, relay or real account was used. The first
check on `976c326fb` failed to compile because the acceptor had no link
attachment operation. The first simulator build passed in 121.82 seconds.
Strict lint then required extracting a composite literal into a local variable.

For source `f070937f249d7bf4dd43a0ad702ad49d93000574`, supply one temporary
listener to A, pair A to B once, withdraw the only external source and close
both multiplexers. After 121 seconds, verify both private entries and exactly
one accepted connection. Reconnect B to A first. Close that connection.
Reconnect A to B. Require distinct paired transcripts throughout. On each
replacement session, exchange 1 KiB per direction, check every byte in the
destination history and count one commit and remote receipt per direction.

| Idle interval | B initiates | A initiates | Commits / receipts |
|---|---:|---:|---:|
| Immediate | 30.631 ms | 8.499 ms | 4 / 4 |
| 121 seconds | 9.450 ms | 4.126 ms | 4 / 4 |

Readiness includes lookup, connect, identity verification and grant confirmation.
Each duration is one observation. The simulator binary SHA-256 was
`6a228035364e45af3d7a120973196f7cd73b50546c3418b5a3702febe99c5a1e`.

Separate scenarios rejected a changed authorization revision, revoked binding,
retired link, missing entry and modified port. Closing the destination
listener caused one failed request and retained the private entry. The
ordinary mDNS advertisement test still observed withdrawal and label rotation.
These checks cover the isolated transport. Reachability across hosts, Android
network behavior, process restart and production scheduling remain separate.

Run in a private test environment. For iOS Simulator use the same build
procedure above with `SIMCTL_CHILD_UNIC_RECENT_LONG_E2E=1`.

```sh
UNIC_LAN_E2E=1 UNIC_RECENT_LONG_E2E=1 go test -race -count=1 -v -timeout 200s \
  ./engine/internal/transport/lan -run '^TestLANRecentEndToEnd$'
```

## Independent mDNS lifetimes and simulator reboot

Phase 4.2a ran on macbook with an iPhone 17 Pro simulator (iOS 26.5,
arm64) and a separate macOS process. The [runner](../../engine/internal/transport/lan/testdata/mdns-restart-ios.sh)
builds both binaries from the same checkout. The [fixture](../../engine/internal/transport/lan/mdns_restart_e2e_test.go)
uses two temporary profiles and real UDP multicast on the isolated loopback
interface (TTL zero). Identity and clip data use TCP on a private local
interface. No user clipboard, UI, external resolver or Tailcat plugin is
involved. The simulator shares the Mac network stack. This does not prove
physical Wi-Fi multicast, Android NSD, native app permissions, automatic
launch after reboot or production send scheduling.

1. Keep the Mac listener running with advertising only. Start a browse-only
   client in the simulator. Use mDNS to select the pairing instance. Check
   the fixture public keys, approve both grants and send in both directions.
2. Close the session, switch the Mac to paired-only advertising and remove
   both test public-key comparison files. Confirm simulator shutdown with
   `simctl`. Boot it again with the host process still running.
3. Launch a fresh client with the same profile. Verify one saved grant, no
   recent endpoint and an empty discovery table. Resolve the anonymous
   listener by mDNS, require paired recognition and bilateral readiness.
   Stop browsing before sending. Check that the host retained its announcement
   instance and never populated a browse table.
4. Require one remote receipt and one byte-verified 1 KiB history commit on
   each side in each round. Do not pass an address or an instance to the client.

Source `2fa7fe7d0e19df642d2a1910468f5bd274d6d8c8`.

| Client process | Discovery through readiness | Commits | Remote receipts |
|---|---:|---:|---:|
| First contact and approvals | 45.871 ms | 2 | 2 |
| Paired after simulator reboot | 26.454 ms | 2 | 2 |

Each duration is one client observation and excludes simulator boot and binary
startup. Counts cover both peers. The simulator binary SHA-256 was
`02e2b221d5846780a8de5ed3f2b479cddc9ffed0c8b296b604f400325bad29ad`.
The macOS binary SHA-256 was
`8340bb8972e401019eaa5cc58a05e38763f20ff2148a5b341490470e0492d2df`.

The baseline at `31cfe3d35` lacked independent advertising. The first remote
attempt selected the first listener without checking its address family.
Advertising stopped before pairing and the client timed out after 35 seconds.
The instrumented run confirmed IPv6 first on both sides. Selecting the
first eligible IPv4 listener for this IPv4 adapter restored discovery.
The corrected simulator run reached paired readiness in 21.606 ms after
reboot. The final run additionally required the paired advertisement to
start before shutdown and remain the same through reconnection.

The local multicast lifecycle check covered no eligible operation, pairing
expiry, browse cancellation with continued query responses, advertiser
withdrawal and replacement while browsing, and network generation retirement.
The race-enabled local suite also covered staggered discovery, identity
proofs, replay rejection, source coexistence and independent recent listeners.

Use a reserved Mac with a shutdown simulator and an isolated checkout.
The script leaves the simulator shut down. Keep only its result and build
digests. It removes the temporary identities and databases.

```sh
UC_MDNS_SIMULATOR_ID="$SIMULATOR_UDID" bash engine/internal/transport/lan/testdata/mdns-restart-ios.sh
UNIC_MDNS_E2E=1 go test -race -count=1 -v ./engine/internal/transport/lan/discovery \
  -run '^TestLAN(Advertisement|MDNSLifecycle)EndToEnd$'
```
