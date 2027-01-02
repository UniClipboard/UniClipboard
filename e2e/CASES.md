# E2E case index

Use the [shared entry](README.md#shared-entry) to list selectors, inspect prerequisites and replay single cases or batches. The catalogs below still own their case IDs.

Use [replay instructions](README.md) and [evidence levels](../docs/guidelines/e2e-development.md#select-the-least-costly-environment-that-proves-the-claim).
Names below are scoped to their runner. A linked helper or fixture alone has no verdict.

Use the [architecture samples](samples/README.md) to trace a single case through
its existing suite before changing that suite.

## Choose by device

Count the endpoints under test. A computer running the controller, an isolated
helper process or a relay does not count as a physical device. Count it when
its own desktop clipboard or installed service is an endpoint. Classify each
run by its actual inventory. The evidence levels E1–E5 describe what the run
proves, so two E4 runs can require different hardware.

### 1. Virtual endpoints only

| Equipment | What you can test | Entry |
|---|---|---|
| One Android emulator or iOS Simulator | UI, history, settings, migration and original image intake | `mobile`, `intake` (Android), `ios-intake` and [native checks](#mobile-flow-groups) |
| One dedicated Android emulator | Shizuku access or Wi-Fi recovery with synthetic clipboard input | `shizuku` or [ClipboardResumeTest](#android-background-clipboard-resume) |
| One mobile emulator or simulator with a local test peer | Conflicts, iOS transfer UX, HarmonyOS clipboard round trips | `conflict`, `transfer-ux`, [HarmonyOS](mobile/README.md) |
| Two iOS Simulators | Image transfer, history, receipt and latency | `ios-sync-latency` |
| Android emulator or iOS Simulator + Parallels Windows VM | Text and PNG delivery, Android photo picker, iOS Nearby, Paint and Safari paste | `delivery`, `paint`, `safari` and [direct runner options](#cross-app-directions) |
| Android emulator + Tart macOS VM | Wi-Fi recovery with both system clipboards, pending sends, Shizuku restart and lock screen | [wifi_resume.py](mobile-to-desktop/README.md#android-wi-fi-resume) (direct script) |

### 2. Virtual and physical endpoints

| Equipment | What you can test | Entry |
|---|---|---|
| Physical Windows PC + Android emulator | Native LAN invitations and paste on a shared private subnet | [lan-invite with INVITE_AVD](mobile-to-desktop/README.md#windows-and-android-invitations) |
| Physical Windows PC + x86_64 AOSP emulator | Invitation protocol subset using two Engine workers, without native paste | [invite_avd.py lab procedure](mobile-to-desktop/README.md#isolated-engine-checks-on-windows-and-an-aosp-emulator) |
| Physical Mac running a service + Parallels VM | Cross-host service sync and binding policy | `real` with the [wake-refresh](real/lab.parallels.example.toml) or [binding-policy](real/lab.parallels-policy.example.toml) inventory |

### 3. Physical endpoints only

| Equipment | What you can test | Entry |
|---|---|---|
| Mac + Android phone | Bidirectional system paste, cold start and write denial | [run.py lan-paste](mobile-to-desktop/README.md#physical-mac-and-android) |
| Mac or Windows PC + Android phone | Native LAN invitations, approval, refusal and removal | [lan-invite](mobile-to-desktop/README.md#automatic-lan-invitations) with `INVITE_AVD` unset |
| iPhone + Windows PC | Image echo incident and controls | [Supervised image echo matrix](image-echo/README.md) |
| Two or more physical computers | Production service sync, recovery and isolation | `real` with [distinct hosts](#real-sync-scenarios). Verify the inventory since SSH also reaches VMs |
| Dedicated phone + external meter | Physical energy use during sync | `bench energy-d5 verify` for a recorded trial |

For [physical lock, wake, OEM background restrictions and cellular handoff](#open-coverage),
plan separate device acceptance. The virtual Wi-Fi run cannot establish those results.

### No mobile device or second computer required

Local process suites include `cli`, `engine`, `headless`, `bindings`,
`invite-protocol` and `invite-engines`. Some require LAN permission.
For `desktop`, check each case for a local display or a guest requirement.
See the [shared entry](README.md#shared-entry) for platform, network and
authorization requirements. A direct script or supervised procedure has its
own instructions and may not appear in `e2e/run.py list`.

## Find the owning suite

| Behavior | Evidence and environment | Selector or replay entry |
|---|---|---|
| iOS welcome memory | E3, fresh iPhone 16 Pro simulator, iOS 26.5. Verify the Release development app, foreground welcome page and same process across four host samples. Reject missing footprint, wrong page, late reads and cleanup failures. | [Build and replay](../docs/architecture/mobile-benchmark.md), `./bench run mobile.ios.welcome-memory --quick --candidate "$new" --output "$out" --json` |
| Android foreground home | EXTEND mobile/perf, E3, F0. Verify D1 and D2 and all package processes on an exclusive Pixel 6 AVD across six PSS samples. Reject lost focus, missing service or process replacement. | [AVD replay](../docs/architecture/mobile-benchmark.md#android-home-and-interaction-replay), `./bench run mobile.android.home-history --quick --candidate "$rev" --output "$out" --json` and repeat with `mobile.android.home-empty` |
| Mobile D2 interactions | EXTEND mobile/perf, E3, F0. Verify scroll away and back, detail and tabs, four settings destinations and positive and empty search results. Reject missing frames or unsupported instruments. | [Flow replay](../docs/architecture/mobile-benchmark.md#interaction-evidence), `./bench run mobile.android.history-scroll --quick --candidate "$rev" --output "$out" --json` and repeat for each flow and platform |
| iOS home restart and resume | EXTEND native history, E3, F0. On a fresh iPhone 16 Pro simulator verify empty D1 or D2 with 400 texts and 100 images, open Add after restart and same-process resume, and sample host memory at 30–35 seconds. Reject stale pages, changed rows, missing actions, replaced processes and incomplete samples. | [Home flow](../app/mobile/e2e/perf/flows/home-startup.mjs), [replay](../docs/architecture/mobile-benchmark.md#home-replay), `./bench run mobile.ios.home-empty --quick --candidate "$new" --output "$out" --json` and repeat with `mobile.ios.home-history` |
| Make pipeline verdicts | E1, offline. Check eight pipelines across seven targets, including partial success, skipped tests, stale logs and logging failures. | [Process control](make-pipelines.sh), `bash e2e/make-pipelines.sh` |
| Signed iOS upload retry | E1, exact build artifact and source. Reject replacements before upload. | [iOS replay](release/README.md#ios-upload-retry) |
| Independent CLI and Desktop releases | E1, isolated GitHub and npm fixtures. Check both FreeBSD npm packages, six Desktop targets, separate build allocation and exact retry identity. | [Release acceptance](release/README.md) |
| Android Play testing tracks | E1, local Fastlane stand-in. Promote the same internal build with both localized notes. Reject missing input. | `python3 -B e2e/release/prepare_release_test.py WorkflowExecutionTests.test_android_play_testing_tracks -v` |
| Release source selection | E1, temporary Git repositories and offline Actions history. Check per-product release jobs, native platform selection, combined receipt coverage and global batch blocking. Retain the accepted source across later main merges and batch failures. Reject unrelated heads, changed trees and stale verification. | [Release source replay](release/README.md#release-source-selection), `python3 -B tools/ci/pr_batch_e2e.py` |
| PR race audit selection | E1, temporary Git previews and offline Actions history. Replay a failed race test with the same build, reject damaged and cross-run inputs, and check release metadata, mixed code changes, SHA sampling, independent rule checks, comparison controls, smoke partitions, preflight and skipped audits. | [Workflow](../tools/ci/pr_checks_e2e.py), `python3 -B tools/ci/pr_checks_e2e.py`. [Ownership](../tools/ci/pr_selection_e2e.py), `python3 -B tools/ci/pr_selection_e2e.py`. [Receipts](../tools/ci/pr_evidence_e2e.py), `python3 -B tools/ci/pr_evidence_e2e.py`. [Audit history](../tools/ci/pr_audit_e2e.py), `python3 -B tools/ci/pr_audit_e2e.py`. |
| External channel original images | Isolated Engine and subprocess. Compare bytes and decoded dimensions in each direction, including the 16 MiB limit. Reject a 16 MiB plus one byte inbound image. Check authorization, policy, MIME and invalid input. | [Engine channel case](../engine/channel_original_image_e2e_test.go), `go test -race -count=1 -timeout=5m -v ./engine -run '^TestExternalOriginalImageProcessE2E$'` |
| Windows Shell file copy and OLE ownership | [Windows file capture](../app/service/cmd/unicd/file_copy_windows_test.go) in a private window station in Session 0. A real Shell file object goes through native reads, the private reader encoding, automatic capture and Engine history. Count one observation and one row per explicit copy. Flush, owner release and combined notifications must add none. | In a Windows SSH lab, set `$env:UNIC_WINDOWS_FILE_E2E="1"` and run `go test -count=1 -v -artifacts -outputdir .artifacts/windows-file-copy ./app/service/cmd/unicd -run '^TestWindowsFileCopyEndToEnd$'`. The worker refuses interactive sessions. Inspect `windows-file-copy.log`. |
| Local history decision diagnostics | E1, real local worker and loopback TLS OTLP collector. Verify local-only Handoff fields, debug overrides, valid join and reuse fields, rejection of private values and incomplete records. A control event reaches the remote worker without any history decisions. | `go test -race -count=1 ./internal/observability -run '^TestHistoryDecisionLocalLogEndToEnd$'` |
| Clipboard copies before and after matching peer receipts | E1, [two paired Engines](../engine/clipboard_echo_e2e_test.go) and synthetic observations. Simulate an Apple Handoff observation on a Mac profile paired with Windows. Check forwarding, source filtering, returned history, prior text and image receipts, explicit override, equal-size different images and local decision fields. After a peer image A, copy an unmarked local B, then copy A through Handoff. Verify a fresh send and history reuse, then suppress a new matching receipt. Receive identical text or PNG bytes via an external channel, a paired device and a synthetic clipboard observation (local-only for PNG). Verify two distinct receipts, one history and search result, and no return send. Independently copied PNGs and image files can send again while sharing one history item. Send equal-sized PNGs with different pixels through a channel, a peer file without MIME and a local file. Verify one visible result, three retained originals, filtered views and deletion of the visible member. Check one decision per commit, two joined records sharing a process-local tag, increasing member counts, and distinct rich and exact reuse decisions. Check a rich receipt followed by a plain echo and deletion before the echo. See [history reuse checks](../formal/history-reuse/README.md). Confirm both deliveries when the local copy comes first. Reject automatic application of the matching return, allow manual application, then check for extra sends after 650 ms. Check stable history IDs, updated origin, distinct receipts, retained favorites and tags, ordinary receive application, and exact text, HTML, image and file matching. After the sender receives the remote receipt, wait 3.1 seconds and verify that an identical text copy reaches the peer again. Verify separate deliveries for distinct copy IDs, A → B → A and same-name, same-size files with different bytes. Change a cached file in place without changing its size. Confirm that the next two receipts share a new ID. Verify the received bytes of reordered batches. A palette-only PNG edit with the old write marker and a new generation reaches the peer. A verified file generation does not send again until another copy occurs. | `TMPDIR=/private/tmp go test -race -count=1 -artifacts -v ./engine -run '^TestClipboardEchoE2E$'`. Inspect `clipboard-echo.json`. |
| Restore after a new receipt changes the history source | E1, [three paired Engines](../engine/restore_test.go). Apply a phone item, receive the same bytes from another peer, and resend. The new source appears in history. Only the other peer receives the restore. | `go test -race -count=1 -artifacts -v ./engine -run '^TestSyncRestoredHistoryExcludesOriginDevice$'` |
| History reuse across restart, concurrency and annotations | E1, [isolated Engine](../engine/clipboard_echo_e2e_test.go) and [real link preview plugin](../engine/enrich_test.go). Verify durable blobs, search order, capacity, concurrent copies, deletion, retained annotations and assets. | `go test -race -count=1 -artifacts -v ./engine -run '^(TestHistoryRepeatE2E\|TestEnricherLinkPreviewRealProcessE2E)$'`. Save the verbose test result. |
| Overlapping sends of the same clipboard content | E1, [isolated Engine with a controlled backend](../engine/backend_test.go). Send to two devices while a second backend fails before registration. Repeat for one device and the recovered backend. Finish the older operation last. Restart and check all three device results and the backend status. | `go test -race -count=1 -artifacts -v ./engine -run '^TestSyncTargetsPersistAcrossRestart$'`. Save the verbose test result. |
| Image echo, native write markers and physical incident replay | Engine, isolated native board and E5 controls have separate verdicts | [Image echo matrix](image-echo/README.md), physical case 03 |
| Built-in adapter receipt wake-up | E1, two paired hosts and the service socket. Verify a single clipboard write before the first fallback tick and no replay after it. | `TMPDIR=/private/tmp go test -race ./app/service/internal/host -count=1 -v -run '^TestAdapterSubmitSocket$'` |
| macOS clipboard latency over loopback Relay | E3, [two Engines and private named pasteboards](../engine/clipboard_latency_darwin_test.go) in an active macOS session. Use the default host settings and five polling offsets. For ten copies each of 128 B text, 1 MiB PNG and a 5 MiB file, time copy to first Relay POST, POST to receipt publication and publication to native write. Record copy to native write and copy to verified read-back separately. Require Relay-only storage and no duplicates or return sends through 650 ms after each group. | Use a fresh output path. `mkdir -p .artifacts/clipboard-latency && TMPDIR=/private/tmp UNIC_CLIPBOARD_LATENCY_RESULTS="$PWD/.artifacts/clipboard-latency/$(date +%s).json" go test -tags unic_e2e -count=1 -v -run '^TestClipboardLatencyE2E$' ./engine` |
| macOS independent and simultaneous copies | E3, [two private pasteboards and a loopback Relay](../engine/clipboard_latency_darwin_test.go). Verify a repeat after a received write and an intervening different copy within three seconds. Hold both first requests until both peers have captured the same content. Require one send per independent copy, manual access to matching returns, unchanged generations and no further requests for 650 ms after each sequence. | Use a fresh output path. `mkdir -p .artifacts/clipboard-repeat && TMPDIR=/private/tmp UNIC_CLIPBOARD_REPEAT_RESULTS="$PWD/.artifacts/clipboard-repeat/$(date +%s).json" go test -race -tags unic_e2e -count=1 -v -run '^TestClipboardRepeatE2E$' ./engine` |
| PostHog exception export and crash pickup | E1, isolated CLI and daemon with a local TLS receiver. Check signal names and fatal error labels after restart, reject private details and verify file cleanup. | [PostHog integration](cli/README.md#posthog-integration), [TestPostHog](cli/posthog_e2e_test.go), `make posthog-e2e` |
| Pairing, automatic send, history, payloads, offline recovery | E1, isolated directory clipboards. Check daemon and background command exit on teardown, including [the failure controls](../docs/exec/e2e-consolidation.md#m1-cli-process-cleanup). | [CLI cases](cli/CASES.md), [matrix](cli/MATRIX.md), [runner](cli/README.md). Use TestCLI and the script stem |
| Frozen directory transfer | E1, fresh output per attempt. The default batch excludes the LAN case unless opted in. Check the node and step in pairing failures without printing the peer list. | [Directory runner](../tools/directorye2e/run.py), `python3 tools/directorye2e/run.py --output .cache/directory-1 --run '^TestCLI$/^directory-cli-export$'` |
| Directory receive race | E1, fresh output per attempt. Require an empty file selection at the read gate and exactly one deferred directory before dismissal. | [Directory runner](../tools/directorye2e/run.py), `python3 tools/directorye2e/run.py --output .cache/directory-race-1 --run '^TestCLI$/^directory-receive-race$'` |
| First automatic PNG after LAN suspension | Paired Engine profiles, no host clipboard. Require the original grant, one receiver commit and no delayed replay. | [Foreground return](../engine/nearby_foreground_e2e_test.go), `UNIC_LAN_E2E=1 go test -count=1 -artifacts -v ./engine -run '^TestNearbyForegroundEndToEnd$'` |
| Android cold clipboard with an existing LAN grant | Reopen the same Engine profile. Count new copies, exact LAN targets and receiver commits across delayed authentication, revocation and expiry. | [Cold start](../engine/nearby_foreground_e2e_test.go), `UNIC_LAN_E2E=1 go test -count=1 -artifacts -v ./engine -run '^TestNearbyColdClipboardEndToEnd$'` |
| LAN invitation identity | Known-key proof on private sockets. Reject another ALPN, probe ID or purpose. | `UNIC_LAN_E2E=1 go test -count=1 -v ./internal/landirect -run '^TestLANPeerProofEndToEnd$'` |
| Invitation crash and recovery | E1, two subprocesses with loopback streams and private SQLite profiles. Also replay the frame, negotiation, proof, retry and store guards. | [Protocol selectors](invitations.py), `python3 -B e2e/run.py run invite-protocol sealed grant both drop-proofs` |
| Multi-interface Nearby selection | Use two or more active private adapters. Exercise per-interface browser registration, one visible row per instance, collision rejection, withdrawal, network changes and stale handles on the original deadline. | `UNIC_LAN_E2E=1 go test -race -count=1 -v ./engine -run '^TestNearbySelectionEndToEnd$'` |
| Same-host dual Engine LAN group | [All bilateral approval modes, explicit files, nearby pairing and the twelve invitation cases](README.md#dual-lan). Requires authorized private LAN and multicast. | `UNIC_LAN_E2E=1 python3 -B e2e/run.py run engine dual-lan --lab-ready` |
| Invitation fault delivery | Two full Engines, existing Tailcat trust, real LAN sockets, synthetic clipboard. Cut the echo after both votes, require fresh bilateral approval within the original deadline, and forbid a third request. Check recovery delay, delivery and revocation. | [Engine faults](../engine/invite_fault_e2e_test.go), `UNIC_LAN_E2E=1 python3 -B e2e/run.py run invite-engines duplicate reapprove cut-again cancel-retry late-vote drop-proof drop-proofs --lab-ready` |
| Desktop Drop radar | macOS and Windows. Verify one cold frame, 20 warm frames, dismissal and same-process resource deltas without changing the clipboard. | `./bench run desktop.drop --quick --json`. [Sampling windows](../docs/architecture/desktop-benchmark.md#drop-radar) |
| Daemon history and Go allocation gates | Windows, macOS, Linux. Separate private daemons for 60 CLI writes and 10,000-row search. Verify history count, ordered hits and misses before sampling. Reject incomplete per-operation allocation evidence. | `./bench run service.text-memory,service.search-memory,service.alloc-memory --json`. [Workloads and limits](../docs/architecture/desktop-benchmark.md#fixed-native-memory-checks) |
| Native clipboard automatic sync memory | Windows, macOS, Linux X11. Two isolated services and two external native clipboard drivers. Copy without submitting, verify new peer history and native PNG SHA-256. Reject missing samples and stale images. | `./bench run service.auto-memory --json` for 18 copies or `./bench run service.auto-soak --json` for 312. Linux needs Xvfb and xauth. [Lab and limits](../docs/architecture/desktop-benchmark.md#fixed-native-memory-checks) |
| Android and iOS shared binding memory | Two in-process Engines on a host. Observe nine PNGs and verify remote SHA-256, allocations, peak and recovery. Device UI and native memory require separate runs. | `UNIC_MOBILE_MEMORY=1 go -C bindings test ./mobile -run '^TestTwoEnginesPairApproveAndSync$' -count=1 -timeout 5m -v`. Require `ImageMemory` subtest PASS. [Budgets](../docs/architecture/desktop-benchmark.md) |
| Native automatic invitations | E4 for physical devices. Set INVITE_AVD for separate Windows emulator evidence. Use one disposable [Windows](mobile-to-desktop/README.md#windows-and-android-invitations) or Mac host and a physical Android device per case. Native approval, permission, lifecycle, fault and actual paste checks. | [Setup and replay](mobile-to-desktop/README.md#automatic-lan-invitations), `python3 -B e2e/run.py list lan-invite`. Offline driver tests include Windows desktop permission and lock checks. Run `python3 -B e2e/test_invitations.py`. |
| One-sided LAN removal and restoration | Two Engines, automatic pending on both dial directions, reject or cancel, independent local rearm after bilateral refusal, waiting cards across restart, stale decision, interrupted promotion, delayed proof recovery and LAN-only delivery. Native desktop deletion uses the same paired identity. | `UNIC_LAN_E2E=1 python3 -B e2e/run.py run invite-engines restore-low restore-high restore-restart restore-wake restore-peer --lab-ready` and [supervised reauthorization](mobile-to-desktop/README.md#one-sided-restoration) |
| Existing Tailcat pair adds LAN | Two isolated profiles, loopback Tailcat transport and real LAN sockets. Enable host review after trust. Cover allow, reject, cancel, restart from seal plus receipt, LAN-only acknowledgement and revocation. | `UNIC_LAN_E2E=1 UNIC_E2E_ARTIFACTS="$PWD/.artifacts/0078" go test -count=1 -v ./engine -run '^TestLANBilateralApprovalEndToEnd$/^auto'` |
| Unified nearby and ticket pairing | Two isolated Engines, LAN interface, loopback and production Tailcat with a local DERP server. Verify LAN-only consent and delayed startup. In silent, drop LAN replies without closing TCP and require a single targeted send to reach loopback P2P with a remote receipt before the LAN timeout. In separated and restart, close LAN before restoring each relay directory independently. Require resolved endpoints and bidirectional delivery. | `UNIC_LAN_E2E=1 UNIC_E2E_ARTIFACTS="$PWD/.build/pairing" go test -count=1 -v ./engine -run 'Test(LANBilateralApprovalEndToEnd|UnifiedTicketEndToEnd)$'` |
| LAN discovery failure and recovery | Start with no selected interface. Require one local warning, fresh IPv4 and IPv6 observations after recovery and clean retirement. Verify local socket codes survive filtering and a positive control reaches an isolated TLS collector while rejected fields and discovery records stay out of the export. | `UNIC_MDNS_E2E=1 go test -race -count=1 -v ./engine/internal/transport/lan/discovery ./internal/observability -run '^TestLAN(MDNSLifecycle|MDNSFamilies|DiscoveryLocalLog)EndToEnd$'` |
| Approved LAN rediscovery without first-contact multicast | Two isolated Engines approve each other over a direct fixture. Close both endpoints and reopen both profiles without supplied addresses or another transport. Require both sessions, a LAN-only acknowledgement, one matching item and no duplicate for five seconds. | [Bilateral approval](../engine/lan_approval_e2e_test.go), `UNIC_LAN_E2E=1 UNIC_E2E_ARTIFACTS="$PWD/.build/rediscovery" go test -count=1 -v ./engine -run '^TestLANBilateralApprovalEndToEnd$/^rediscover$'` |
| Apple Bonjour interoperability | E1 on a Mac with a private LAN. Verify native publication, native browsing and both together against the same service and endpoint. Require the selected adapter, exact pairing scope, timed resolution, withdrawal and zero retained hints. | `UNIC_LAN_E2E=1 CGO_ENABLED=0 go test -count=1 -artifacts -json ./engine/internal/transport/lan/discovery -run '^TestBonjourInteropEndToEnd$'`. Inspect each `bonjour.json` and repeat with `-race` and cgo enabled. For the long-lived registration case set `UNIC_BONJOUR_RENEW_E2E=1` and allow three minutes for the native pair. |
| Restart both failed discovery tasks | E1, repeat approved LAN rediscovery after the first native starts or portable writes fail on just one reopened node. Require attempts in both directions and one receipt without another approval or injected address. | `out=$(mktemp -d) && python3 -B engine/testdata/nearby-overlay.py "$out" rediscover && UNIC_LAN_E2E=1 UNIC_E2E_ARTIFACTS="$out" go test -count=1 -race -overlay="$out/overlay.json" -v ./engine -run '^TestLANBilateralApprovalEndToEnd$/^rediscover$'`. Inspect `lan-rediscover.json`. |
| LAN original image history and stream compatibility | E1, [two approved Engines](../engine/delivery_route_matrix_e2e_test.go) and [controlled smux peers](../engine/internal/transport/lan/image_stream_e2e_test.go). Require matching MIME, size and SHA-256, one receive, no Relay, and no unnegotiated body. | `UNIC_LAN_E2E=1 go test -race -tags unic_e2e -count=1 -v ./engine ./engine/internal/transport/lan -run '^TestLAN(OriginalImageHistory|ImageStream.*)$'` |
| Built-in content and delivery route matrix | E1, [two isolated Engines](../engine/delivery_route_matrix_e2e_test.go), local HTTP Relay, controlled peer path and approved LAN. Check 26 rows across five initial states. | [Replay all 130 cells or diagnose one](#delivery-route-matrix) |
| Silent LAN loss with P2P and HTTP Relay | [Two approved Engines](../engine/lan_approval_e2e_test.go), [loopback peer and local Relay](../engine/lan_loss_e2e_test.go). Require one healthy LAN delivery without uploads. Check local route logs for a delayed reply with a still-connected LAN (relay-stale-direct), a timed-out probe and a closed socket (relay-stale-lost). Drop LAN replies without closing TCP for the silent cases. With Relay disabled (silent) or ready (relay-direct), require direct P2P and no Relay creates. For relay-offline (P2P disconnected), relay-stalled (P2P writes held for 800 ms) and relay-only (cloud policy), require one Relay create within 350 ms including local setup, a stored receipt and one matching receiver body. Check for late duplicates after 600 ms. | `UNIC_LAN_E2E=1 UNIC_E2E_ARTIFACTS="$PWD/.build/relay-loss" go test -race -count=1 -v ./engine -run '^TestLANBilateralApprovalEndToEnd$/^(silent\|relay-.*)$'` |
| First automatic text after restart during Relay authentication | E1, [two isolated Engines](../engine/reconnect_relay_auth_e2e_test.go) and a local TLS Relay. Reopen the paired phone profile and capture one change during the initial handshake without a network change notification. Require a remote receipt on the original send within one second of unblocking the peer, then one matching history item after 600 ms. Exercise close after receipt, a DERP path that becomes direct on the same connection, a direct connection that becomes ready after five seconds of pending credentials, delayed credential results, successful Relay storage, HTTP 403, uncertain creation, cancellation, cloud-only policy and an offline peer. Inspect each `reconnect-auth.json`. This does not measure native app launch or OS clipboard access. | `go test -race -count=1 -artifacts -v ./engine -run '^TestReconnectDuringRelayAuthE2E$'` |
| Self-hosted Relay retention | E1, [two Engines and loopback Relay](../engine/relay_inline_e2e_test.go). Advertise 30 days and verify all 30 signed days, no warm health probes, live delivery, consumption cleanup and disconnected catch-up. | `TMPDIR=/private/tmp go test -race -count=1 -artifacts -v ./engine -run '^TestRelayShortTextInlineE2E$'`. Inspect `relay-short-text-inline.json`. |
| Relay outage and recovery | [Virtual-clock HTTP tests](../engine/internal/transport/relay/retry_test.go) count 24 hours of failed queries and subscription attempts without contacting a live service. Check partial outages, credential recovery and concurrent registration. E1 [local fleet](../engine/relay_fleet_e2e_test.go) and [receive buffer](../engine/relay_receive_buffer_e2e_test.go) verify regional fallback, legacy delivery, subscription catch-up, manual refresh and 24-hour retention with a controlled server clock. | `go test -race -count=1 -v ./engine/internal/transport/relay` and `go test -race -count=1 -artifacts -v ./engine -run '^Test(OfficialRelayFleetEndToEnd\|RelayReceiveBufferE2E)$'` |
| Relay Worker quota and shared delivery | E1, [reservation](../engine/hedge_worker_e2e_test.go) and [continuation](../engine/relay_continuation_worker_e2e_test.go) require both peers to register and upgrade to WebSocket within 15 seconds. Verify a single delivery and no duplicate charge. [Shared delivery](../engine/relay_shared_worker_e2e_test.go) compares four recipients with shared, mixed and legacy capabilities. | [Run against the local Relay Worker](#local-relay-worker) |
| P2P stall, Relay contribution and P2P recovery | [Two Engine processes](../engine/relay_continuation_e2e_test.go), local DERP with controlled direct path evidence and a local HTTP Relay. In resume, block P2P chunk 1 until the receiver verifies Relay chunk 3. Require the original session to finish chunks 1 and 2, one matching history entry, a remote receipt and clean teardown. Pace chunk 1 identically in sustained, slow_relay and unmeasured. Require zero peer offers or chunks during the cloud-only sample upload. Require early Relay commits for chunks 2 and 3 only after a fast prior upload. Require no Relay create during the measured send with a slow or missing sample. Use a fresh results path. | `UNIC_0042_PHASE2_RESULTS="$PWD/handoff-$(date +%s).jsonl" go test -race -count=1 -v ./engine -run '^TestPhase2ProcessE2E$/^(healthy_large\|sustained\|slow_relay\|unmeasured\|stall\|resume\|disconnect\|slow\|cooldown\|reject_429)$'` |
| Cross-network pairing without LAN approval | Two ticket-paired Engines. Both plugin file settings must deny an oversized LAN send without a receipt or receiver history | [File policy](../engine/landirect_e2e_test.go), `go test -race -count=1 ./engine -run '^TestLANDirectFilePolicyEndToEnd$'` |
| New LAN file submission after a lost receipt | [Two approved local Engines](../engine/nearby_receipt_e2e_test.go) on an isolated LAN. Lose both replies to the first submission. Submit the file again and verify a separate delivery under the same history ID. Lose a third receipt. Force a busy sender, close both allowed streams before the next write, then have the receiver decline the fourth offer. An explicit retry must query the third transfer and leave exactly three adopted files. | `mkdir -p "$PWD/.artifacts" && out=$(mktemp -d "$PWD/.artifacts/lan-repeat.XXXXXX") && python3 engine/testdata/nearby-control.py "$out/overlay" && UNIC_LAN_E2E=1 go test -race -count=1 -timeout=4m -overlay="$out/overlay/overlay.json" -artifacts -outputdir="$out" -v ./engine -run '^TestNearbyRepeatedFileEndToEnd$'` |
| Approved LAN file batch | Independently approved Engines. Verify both files, one commit, file denial and a paused receiver | [Explicit files](../engine/landirect_explicit_e2e_test.go), `UNIC_LAN_E2E=1 go test -race -count=1 -artifacts ./engine -run '^TestLANDirectExplicitFilesEndToEnd$'` |
| Independent LAN file policy, data, recovery and compatibility, including [CLI cutover and same-profile rollback](../docs/exec/0058-phase-6-evidence.md#local-cutover) | Isolated Engine profiles with LAN opt-in. Process roles do not establish native coverage | [Phase 6 replay](../docs/exec/0058-phase-6-evidence.md#local-replay), [MacBook follow-up](../docs/exec/0058-phase-6-evidence.md#macbook-follow-up), [control faults](../engine/nearby_control_e2e_test.go), [session replacement](../engine/nearby_session_e2e_test.go), [manifest and disk faults](../engine/nearby_data_e2e_test.go), [resource lifecycle](../engine/nearby_lifecycle_darwin_test.go), [alternate routes](cli/lan_direct_routing_e2e_test.go), [process exits](../engine/nearby_process_e2e_test.go), [mixed peers](../engine/nearby_compat_e2e_test.go) |
| Plugin download proxy | E1, [private HTTP proxy](downloadtest/proxy.go) with a reachable bypass detector. Verify registry, service and CLI installs, live updates, refused GitHub CONNECT and cache fallback. | `UNIC_E2E=1 go test ./e2e/cli -run '^TestMarketplaceDownloadProxy$' -count=1 -v` |
| Desktop update proxy | E1, macOS daemon, background updater process group isolation, signed feed, Range probes, resumed download and post-daemon fallback. Deny direct retries. | `UNIC_MACOS_UPDATE_ARTIFACTS="$PWD/.artifacts/update-proxy" go test ./e2e/headless -run '^TestMacOSDaemonUpdate$' -count=1 -v` |
| Plugin marketplace selection and replacement | E1, CLI and service with a loopback catalog. Skip incompatible OS and runtime library requirements. Verify the selected v2 pin on install and live update. Reject missing Desktop and unavailable builds without switching the installed pin. | [CLI](cli/README.md), `UNIC_E2E=1 go test ./e2e/cli -run '^TestMarketplaceLivePluginUpdate$' -count=1 -v` |
| macOS user agent activation and ownership release | [Signed disposable job](packaging/README.md#macos-user-agent). Verify the launchd PID, unchanged generation after release, explicit stop and job cleanup. Requires separate local authorization. |
| External clipboard API | E1, two isolated daemons, directory clipboard, live and file-only rotation, repeated listener cleanup and fresh idempotency state | `UNIC_HEADLESS_E2E=1 UNIC_HEADLESS_ARTIFACTS="$PWD/.artifacts/external-api" go test -race ./e2e/headless -run "^TestProductionExternalAPI$" -count=1 -v` |
| [Native daemon clipboard](../app/service/README.md#native-desktop-clipboard-acceptance) | E1, Linux and FreeBSD X11 CLI detection, opt-out, SSH exclusion, session mismatch, idempotence, restart, INCR and optional two-display automatic delivery | `TestDaemonNativeDesktopClipboard` |
| CLI lifecycle C02 (offline help, JSON catalog and completion, with `completion.json`), production startup, daemon restart, plugin staging cleanup, reconnect and compatibility | E1, platform-specific opt-ins require their own evidence | [Headless](headless/README.md), [shutdown replay](../docs/exec/e2e-consolidation.md#headless-shutdown), `make headless-e2e`, `make service-lifecycle-e2e` |
| Desktop owner release C37–C38. Keep the service, CLI lease, history and control plugins. Fence Desktop-dependent Lua and Go instances through updates, restart backoff and cleanup failures | E1, real owner pipe, private profile, local fixture server and callback counters | [Isolation replay](cli/README.md#desktop-owner-release), `make service-lifecycle-e2e` and `make desktop-e2e CASE=startup-lifecycle` |
| Pairing across daemon upgrades and shared-host pairwise transfers | E1, two private profiles with loopback DERP, both approvals required | [Compatibility and sync.local replay](../docs/exec/0058-phase-6-evidence.md#shared-host-pairing) |
| Windows Quick Panel input focus | E3, dedicated Windows desktop with Edge. Check native placement anchors before and after blur, on a button, in read-only text, with a document selection and in editable content. No system clipboard or input injection. | Set `$env:UNIC_WINDOWS_PANEL_E2E="1"` in PowerShell, then run `go test -count=1 -v -run '^TestWindowsPanelInputFocus$' ./app/desktop/internal/quickpanel`. |
| Windows Show in folder | Native Windows Shell with a process-local folder association and a synthetic executable path. Check the exact parent and reject missing paths. No desktop or transfer claim. | In PowerShell set `$env:UNIC_E2E="1"` and run `go test -count=1 -v -run '^TestWindowsFolderHandler$' ./app/desktop/internal/cuehelper` in a dedicated process. |
| Windows Win+V takeover and release | E3, interactive Windows 11 with real clipboard and a dedicated editor. Check repeated opens, single paste, recovery and the shell input host after unbinding. | [N03](../app/desktop/e2e/testdata/standalone-quick-panel-real/README.md), `-HotkeyCase win-v-stability` and `-HotkeyCase win-v-recovery` |
| Windows Win+V hook thread recovery | Reserved Windows session with no Win+V owner. Stop the native pump, refresh, verify replacement and release. No synthetic input. | Set `$env:UNIC_WINDOWS_WINV_E2E="1"` and run `go test -count=1 -v -run '^TestWinVNativePumpRestart$' ./app/desktop/internal/quickpanel`. |
| Desktop layout and contrast matrix | E1, software renderer. Check all registered scenes in both themes, six languages and two scales. Inspect the final failed scene IDs and any captured frames. | [Desktop DesignSpec](../app/desktop/internal/desktopui/designspec_test.go), `UNIC_DESIGNSPEC_FULL=1 UNIC_DESIGNSPEC_SHOT_ON_FAIL=1 UNIC_DESIGNSPEC_SHOT_DIR="$PWD/.artifacts/designspec" go test -race -count=1 -v -run '^TestDesignSpecLaws$' ./app/desktop/internal/desktopui` |
| Window interactions, clipboard, processes and software views | Check mode and guest requirements before claiming E3 | [Desktop cases](../app/desktop/e2e/CASES.md), [runner](../app/desktop/e2e/README.md), `make desktop-e2e CASE=<id>` |
| Native iPad history | E3, fresh portrait iPad or iPad mini. Check centered top tabs, switching, lower-left Add, filter titles, search, rotation, detail placement and relaunch. | [Tablet suite](../app/mobile/e2e/flows/ios-tablet.mjs) |
| Native iPhone pixel gate | E3, fresh portrait iPhone. Run the simulator gate build in light and dark. Verify first appearance, delayed diagnostics, refreshes on roots, settings and all registered direct presentations, intermediate motion, dismissal to the parent, repeated [detail return taps](../app/mobile/e2e/flows/ios-detail-return.mjs), image lifetime, switch state, selection, motion, interruption, geometry and one-pixel leaks. Check the SwiftUI interaction inventory and require switch changes and reversals to leave unrelated pixels stable during and after saving. Require eight laws and paired counterexamples. | [Replay](../app/ios/README.md#iphone-pixel-gate), [flow](../app/mobile/e2e/flows/ios-pixels.mjs) and [verifier](mobile/ios_pixels.py) |
| Native iPhone gestures | E3, disposable iPhone. Check 44 pt bounds and edge taps on pairing, favorite, refresh, pin and prompt dismissal. Verify single-tap timing, native double tap without transient detail, short swipes, More and Delete, copy after return and persistent full-swipe deletion. | [Gesture suite](../app/mobile/e2e/flows/ios-list.mjs) |
| Native iPhone history scrolling | E3, disposable iPhone after setup. Import 22 text shares. Swipe up and down on grid cards, list rows and compact rows. The newest item must leave the screen and return without opening detail or revealing Delete. | [History scrolling](../app/mobile/e2e/flows/ios-history-scroll.mjs) in [gestures](../app/ios/README.md#simulator-acceptance) |
| Native iPhone history response | E3, after gestures. Open an opaque image file eight times. Record tap, detail, interrupted and completed returns, native zoom and double tap with one local image copy and no detail. | [Response workload](../app/mobile/e2e/flows/ios-history-render.mjs) and [replay](../app/ios/README.md#history-response-workload) |
| Native iPhone JPEG file copy | E3, signed development app on a fresh isolated simulator. Copy a JPEG as PNG. Check for one card and an enabled Copy action after resume. Verify each filename before checking 8192 and 8193 pixel wide PNGs, a preview-only BMP and 8-bit and 16-bit grayscale TIFFs. | [File copy](../app/mobile/e2e/flows/ios-file-copy.mjs), [replay](../app/ios/README.md#image-file-copy) |
| Native iPhone history actions | E3, after list deletion on the same isolated simulator. Check complete and invalid long links, single-item actions, archive exclusions, an opaque PNG file with confirmed native copy, a broken image, both filters and image double tap. | [History actions](../app/mobile/e2e/flows/ios-history-actions.mjs) in [gestures](../app/ios/README.md#simulator-acceptance) |
| Native iPhone storage cleanup and settings | E3, disposable iPhone simulator. Leave a pending Cloud status read under the session lock and load storage before unlocking. Delete one preview while another is locked. Show the error and refresh the cache amount on the same page. Unlock the survivor and verify successful cleanup. Load a missing Shortcuts target. Reject a locked preference write, preserve the selection and stored bytes, then unlock and explicitly select all devices. | [Settings and extension guides](../app/mobile/e2e/flows/ios-settings.mjs) in the [gestures suite](../app/ios/README.md#simulator-acceptance) |
| Native iPhone keyboard observations | E3, after setup on a disposable development simulator. Simulate the installation hint and heartbeat only. Check invalid, expired, locked and recent observations, typing and foreground reentry. Real keyboard permissions require separate acceptance. | [Keyboard trial](../app/mobile/e2e/flows/ios-keyboard.mjs) in [gestures](../app/ios/README.md#simulator-acceptance) |
| Native iPhone incoming share recovery | E3, disposable simulator with automatic capture enabled. Skip a broken entry, survive failed removal of a saved share and offer only manual clipboard capture. Repair the first entry, resume and find two distinct records. | [Inbox recovery](../app/mobile/e2e/flows/ios-inbox-recovery.mjs) in the [gestures suite](../app/ios/README.md#simulator-acceptance) |
| Swift iOS history, empty search, detail and relaunch | E3, same disposable iPhone simulator. Replay the Swift welcome flow on the live Engine. Use the system clipboard fixture and quick actions, reject a stale search result after restart, verify no unselected send and return to long-press selection. | [Native iOS replay](../app/ios/README.md#simulator-acceptance), [history](../app/mobile/e2e/flows/ios-native-history.mjs) |
| Android direct upgrade and first launch | E3, Android 15 disposable English emulator. Complete setup after replacement and verify history survives restart. On 16 KiB, an external share must leave setup pending. After a verified initial install, failures include available app exit records and native frames for the app, its sync service and Android system server. | [Upgrade replay](../app/android/README.md), [driver](mobile/android_upgrade.py) |
| Expo to Swift preferences | E3, same disposable iOS Simulator. Set capture off and automatic application on in Expo. Install Swift over it and verify both settings and completed setup. | [Upgrade replay](../app/ios/README.md#simulator-acceptance), [upgrade](../app/mobile/e2e/flows/ios-native-upgrade.mjs) |
| History, selection, permissions, settings, image intake | E3, disposable iOS Simulator (`app.uniclipboard.UniClipboard.dev`) or Android emulator (`app.uniclipboard.android.dev`). Foreground image intake requires fixture readback before checking history. | [Mobile driver](mobile/README.md), [Mobile execution](../app/mobile/e2e/README.md), flow groups below |
| Android paired-device detail sheet | E3, disposable Android emulator with the demo APK. Open the same peer five times. Reject early exposure, disappearance and reversed entry motion in the recording. | [Android shell and DesignSpec replay](../app/mobile/e2e/README.md#android-device-sheet) |
| HarmonyOS UI scenes | E3, disposable emulator. Check the HarmonyOS scenes, package separation, [nearby pairing in Add Device](mobile/README.md#harmonyos-nearby-pairing), [history layouts and navigation](mobile/README.md#harmonyos-history-motion), [record detail and long press](mobile/README.md#harmonyos-record-surfaces), [history search and keyboard](mobile/README.md#harmonyos-search), [selection editing, shortcuts, devices and settings](mobile/README.md#harmonyos-content-and-settings), nested returns, swipe actions, pagination, paused sync, recipients, onboarding and [single-tap approval, rejection and cancellation](mobile/README.md#harmonyos-approval-motion). | [Scene suite](mobile/README.md#harmonyos-scenes) · [Runner](mobile/harmony_scenes.py) |
| HarmonyOS clipboard and device sync | E3/E4, disposable API 24 emulator and isolated macOS Engine peer. Open, stop and reopen nearby discovery. Reject a request and a stale approval, verify the fingerprint, copy and paste, restart, return PNG and file bytes, cancel a mixed system share and reopen a renamed peer and a retention policy. | [Mobile replay](mobile/README.md#harmonyos) · [Driver and scenario](mobile/harmony.py) |
| HarmonyOS diagnostic reports | E3, disposable phone. Check preview dismissal, confirmed upload, the synthetic receipt and deletion with the [loopback lab](mobile/README.md#harmonyos-diagnostic-reports). | [Replay](mobile/harmony_reports.py) |
| HarmonyOS local storage and content leases | E1, native host library with a private profile. Check target selection, copy outcomes, multi-term search, filtered paging, original bytes, cancelled invitations and shutdown during blocked export. | [Host boundary](mobile/harmony_peer.py) |
| System share to a receiving host | E1, two paired Engines. Check text, files and original PNG/JPEG bytes. Remove the copy and read the image, reject failed storage and ensure automatic sync and history resend create no file. | `go test ./engine -run ^TestShareIntentReceive$ -count=1` |
| Mobile external access settings | E3, fresh isolated device. Check authenticated HTTP against the native host, foreground recovery and closed port after disable and restart. | [Mobile external suite](../app/mobile/e2e/README.md#external-access), [flow](../app/mobile/e2e/flows/external-access.mjs) |
| Mobile external access | E1, isolated profile and loopback HTTP with a memory clipboard. Verify failed bind, repeated shutdown, token creation, authentication, system write and part, idempotency, SSE revocation, permission denial, suspend and incomplete upload cleanup. Force queue overflow and transient SQLite snapshot failure with access on and off. Verify recovery, cancellation, concurrent replacement and SSE resync. [Interrupt in-flight snapshot reads](../bindings/e2e/external-access/blocked.go) at the SQLite execution barrier and reopen the same profile. | [Binding replay](../bindings/e2e/external-access/main.go), `go -C bindings run -race ./e2e/external-access` |
| Mobile image capture and local file copy | E1, isolated Android/iOS binding. Verify seven formats, unchanged exports, rejected invalid bytes, lease lifetime, suppressed PNG read-back and a fresh external copy. Set `UNIC_MOBILE_MEMORY=1` to measure Go allocations and elapsed time from file preparation through lease creation on a deterministic 2048 × 2048 PNG. | [Image capture](../bindings/e2e/image-capture/main.go), `go -C bindings run ./e2e/image-capture` |
| Local saves across a mobile binding restart | E1, separate writer and reader processes. Reopen four items, compare PNG and file bytes and reject any send operation. | [Local commit](../bindings/e2e/local-commit/main.go), `go -C bindings run ./e2e/local-commit` |
| Remote history after unpairing | E1, two mobile bindings over loopback. Approve both peers, sync text, suspend receiver networking and unpair. With no devices left, require the same retained item in the Remote list and keyword search. Exclude the local copy on the sender. Check single-device filtering and counts in Engine. | [Mobile binding](../bindings/mobile/mobile_test.go), `go -C bindings test -count=1 -v ./mobile -run '^TestTwoEnginesPairApproveAndSync$'` and [Engine](../engine/history_source_test.go), `go test -count=1 -v ./engine -run '^TestSearchHistory(RemoteDevice\|RejectsInvalidDeviceSources)$'` |
| Mobile settings and LAN inbox after publication | E1, two disposable processes. Reopen a 101 MiB private reference. Check storage categories, same-file save input, saved bytes after deletion, and immediate reclamation. Also check previews, photos, folders and settings. No network or picker. | [Settings and media](../bindings/e2e/settings-media/main.go), `go -C bindings run ./e2e/settings-media` |
| Multiple production services | E2, macOS, Linux, Windows | [Real sync](real/README.md), private lab selectors below |
| Cross-app delivery and actual paste | E4, simulated mobile endpoints and Windows VM or supervised physical Mac and Android | [Cross-app runner](mobile-to-desktop/README.md), directions below |
| Foreground history image, receipt and latency | E4, two iOS simulators | [iOS latency](ios-sync-latency/README.md), `--suite ios-sync-latency` with [private lab template](real/lab.ios.example.toml) |
| Mobile D5 sync | EXTEND latency lab and mobile/perf, E4, F0. Isolated Engine sender to installed iOS simulator or Android AVD app. Require the empty history checkpoint on Android before sending. Nine remote PNGs, ≤30 s per send, receipts, hashes, route, receiver CPU and process memory. Reject duplicates, wrong peer, late samples and reused rounds. | [D5 replay](../docs/architecture/mobile-benchmark.md#d5-sync-replay), `./bench run mobile.ios.sync --quick --candidate "$rev" --output "$out" --json`, repeat for `mobile.android.sync`, then `./bench verify-d5 "$dir"` |
| Physical D5 energy | E5, authorized dedicated phone and calibrated external meter only. Verify nine deliveries and 900 intervals. Reject CPU proxies and virtual devices. | [Controlled trial](../docs/architecture/mobile-benchmark.md#controlled-physical-energy), `./bench energy-d5 verify "$trial"` |
| Partial clip delivery | E1, two services with a local TCP fault and private OTLP collectors. Require exactly 17 failed payload bytes in each direction, no successful transfer and an unchanged receiver clipboard through recovery. | [Sync faults](cli/sync_observability_e2e_test.go), `make sync-observability-e2e` |
| Passive routes, same-listener redial, listener restart and relay isolation | E1, two production services and private DERP/STUN. Use a short system temporary path for Unix sockets. Check both exporters and both active directions. Require an outgoing unknown increase after idle. In direct mode, remove the only relay and verify delivery. In forced DERP mode, keep the relay running and reject direct samples through service shutdown. | `make sync-path-e2e`, [passive and opt-in cloud](syncpath/syncpath_test.go), [reconnect](syncpath/reconnect_test.go) |
| Content provider, audit target, failure and descriptor registration | E1, process and stream boundaries | `go test -count=1 ./e2e/actioncontent ./e2e/rpcstreams`, [actions](actioncontent/), [streams](rpcstreams/) |
| Browser interoperability | Requires website checkout, Bun and public transfer permission. Verify saved bytes and external history in a private profile | [Browser case](webinterop/webinterop_test.go), `make web-interop-e2e` |

## Local Relay Worker

Start the global fixture from `deploy/cloudflare/fixture/README.md` in the
Relay checkout. Keep its private directory and process alive for the test.
Set `fixture_dir` to that directory. From the UniClipboard root run

```sh
mkdir -p .artifacts
out=$(mktemp -d "$PWD/.artifacts/relay-worker.XXXXXX")
UNIC_0042_WORKER_READY="$fixture_dir/ready.json" \
UNIC_SHARED_RELAY_WORKER_READY="$fixture_dir/ready.json" \
UNIC_0042_WORKER_CASES=reject_429,worker_settled,cancel_reservation,lost_create \
UNIC_0042_WORKER_RESULTS="$out/reservations.jsonl" \
UNIC_0042_PHASE2_WORKER_RESULTS="$out/continuation.jsonl" \
go test -race -count=1 -v ./engine -run '^Test(Phase1WorkerE2E|Phase2WorkerE2E|RelaySharedWorkerE2E)$'
```

Require all three tests to pass. Check eight text and PNG reservation results
and two file continuation results. A 429 must leave the balance unchanged.
For the same three chunks, expect 3 PUTs with shared delivery, 6 with one
legacy recipient and 12 with a legacy Relay. Stop the fixture after the run.

## Delivery route matrix

Use this matrix for changes to built-in content formats, part selection,
route eligibility, wire handling and receive admission. Run on a host with
permission to discover and approve isolated peers on a private LAN. Each
cell creates two fresh Engine profiles. The peer connection uses loopback
TCP with controlled path evidence. LAN uses an approved local session.
A local HTTP Relay stays available to the receiver even when the peer
connection is blocked. No system clipboard or hosted service is used.
Physical DERP connectivity and native clipboard writes need separate evidence.

| Content | Approved LAN | Direct peer | DERP with Relay | DERP without Relay | Offline peer with Relay |
|---|---|---|---|---|---|
| Plain text, HTML, combined plain text and HTML | LAN | P2P | Relay | P2P | Relay |
| PNG, JPEG, TIFF, GIF, WebP, HEIC and HEIF individually | LAN | P2P | Relay | P2P | Relay |
| PNG + JPEG + WebP alternatives, text + HEIF + attachment | LAN | P2P | Relay | P2P | Relay |
| File, zero-byte file, batch including an image file and an empty file | LAN | P2P | Relay | P2P | Relay |
| Directory with a nested file, directory with an empty child | LAN | P2P | Relay | P2P | Relay |
| Text, PNG, JPEG or file above the Relay limit | LAN | P2P | P2P | P2P | Limit exceeded |
| Explicit file above the cross-network limit | LAN inbox | No LAN grant | No LAN grant | No LAN grant | No LAN grant |
| Automatic file above the cross-network limit | Local only | Local only | Local only | Local only | Local only |

The table gives the first route with both content policies and compatible
capabilities enabled. The LAN column holds the competing peer reply. JPEG
and TIFF require original image negotiation. GIF, WebP, HEIC and HEIF also
require v2. A new Engine core format needs its own full row. Do not weaken
a cell to accept a fallback when the preferred route supports the content.

Run from the root with Python 3.11 or later and a Go race toolchain.

```sh
export UNIC_E2E_OUT="$PWD/.artifacts/delivery-route"
UNIC_LAN_E2E=1 python3 -B e2e/run.py run engine delivery-matrix --lab-ready
```

Check the printed `result.json` for PASS, 26 rows, 130 cells and scratch
cleanup. On a failed Go process, inspect the private `go-failure-*/stdout.jsonl`
and `stderr.log` beside the receipt. A skipped case or missing LAN permission is NOT_RUN. The Engine
requires the expected first route and final receipt, one history item from
the sender and one linked receive record for ordinary transfers. Check each
part's kind, MIME or filename, size and SHA-256, including the directory
manifest. Verify the dedicated inbox for explicit over-limit files. Require
Relay cleanup and observe history and Relay counters for a further 250 ms.
Refusals must have the expected reason and no peer writes, Relay creation,
receiver history, receipt or inbox entry.

The 10 MiB file with DERP and Relay must start on Relay. A verified P2P
chunk makes the result hybrid. Require both transports for hybrid completion
and either a remote receipt or a successful HTTP chunk commit with Relay
storage. Check the full received file in either case.

For detailed evidence or focused diagnosis use the same native test.
To select one cell replace the filter with
`-run '^TestDeliveryRouteMatrix$/^01-short-text$/^derp-relay$'`.
A partial selection does not establish matrix acceptance.

```sh
mkdir -p .artifacts
out=$(mktemp -d .artifacts/delivery-route.XXXXXXXX)
UNIC_LAN_E2E=1 go test -race -tags unic_e2e -count=1 -json -timeout=15m -run '^TestDeliveryRouteMatrix$' ./engine > "$out/tests.jsonl"
```

### Stale path and shared deadline

Run the following checks from the same working directory with the same
private LAN access. The [stale path cases](../engine/delivery_route_matrix_e2e_test.go)
reuse the two Engine profiles and receiver checks above. They exercise
text, images, files, direct recovery, indirect and late replies, and policy
and size exclusions. The [LAN loss lab](../engine/lan_loss_e2e_test.go)
requires overlapping checks and covers primary loss during the check. It verifies the
winner, one history item per send, the HTTP create count and the shared
100 ms deadline. Allow local queue and HTTP overhead outside that deadline.

```sh
UNIC_LAN_E2E=1 go test -race -tags unic_e2e -count=1 -json -timeout=4m -run '^TestDeliveryStalePath$|^TestLANBilateralApprovalEndToEnd$/^(relay-.*|silent)$' ./engine > "$out/probes.jsonl"
```

## Real sync scenarios

Set `[suite].scenarios` in a private copy of the [lab example](real/lab.example.toml).
Use [plan, doctor and run](real/README.md). Confirm distinct host count and payload sizes.
See the [dispatch logic](real/scenarios.go) and [accepted names](realconfig/config.go).

| Selector | Observation |
|---|---|
| `contract` | Service contract checks |
| `pairwise` | Active pairs in isolation. Two-node mesh can supply the same baseline |
| `mesh` | All nodes paired, configured payload matrix |
| `isolation` | Revocation blocks the target while surviving nodes and local commits continue |
| `directory` | [Directory faults](real/README.md#directory-cli-catalog), limits, cancellation and recovery |
| `directory-revoke` | Focused revocation during directory transfer |
| `directory-crash` | Sender crash during directory transfer |
| `wake-refresh` | [Refresh and recovery](real/wake_scenarios.go) after network-change notification. Physical sleep remains untested |
| `binding-policy` | [Binding policy matrix](real/binding_policy_scenarios.go) and [example](real/lab.parallels-policy.example.toml) |
| `transfer-progress` | [Progress](real/transfer_progress_scenarios.go), bidirectional concurrency, receipt and discard |

For dual iOS use `[ios].cases` with `p2p_healthy`, `hybrid_healthy`, `p2p_paced`,
`hybrid_paced`, `hybrid_commit_tail`, `p2p_long` or `p2p_clipboard`.
[Long sends and clipboard submissions](ios-sync-latency/README.md) check
the sending tile after 61 seconds or transfer center progress after resume,
then require an authenticated receipt and exactly one matching receiver PNG.
Obtain the live list with
`python3 -B e2e/ios-sync-latency/run.py --list-cases`.

## Cross-app directions

Conflict, Transfer UX and cross-app delivery share the [mobile driver](mobile/driver.py).
Follow the [controller instructions](mobile-to-desktop/README.md) for disposable
devices, local DERP, [setup](mobile-to-desktop/flows/m2d-setup.mjs) and
[pairing](mobile-to-desktop/flows/m2d-pair-join.mjs). Check the manifest, cases CSV,
screenshots and SHA256SUMS. Baseline delivery and third-party paste have separate assertions.

| Direction | Selection and observation |
|---|---|
| iOS → Windows | `--pairs ios`, `ios-text` [send](mobile-to-desktop/flows/m2d-send-text-ios.mjs), `ios-png` [import](mobile-to-desktop/flows/m2d-import-png-ios.mjs) and [send](mobile-to-desktop/flows/m2d-send-png-ios.mjs) |
| iOS → Windows over LAN Direct | [Supervised Nearby](mobile-to-desktop/README.md#supervised-nearby-pairing-over-lan-direct), `--nearby --pairs ios --delivery-kind text`. Observe the first vote pending, then both approvals and one matching receipt with only the reviewed LAN binding. |
| Mac ↔ Android | [Physical LAN paste](mobile-to-desktop/README.md#physical-mac-and-android), `run.py lan-paste`, [cold start](mobile-to-desktop/README.md#android-cold-start) `--cold-start` or [write denial](mobile-to-desktop/README.md#android-write-denial) with `--write-control`, [two-way scenario](mobile-to-desktop/lan_paste.py), [AppKit](mobile-to-desktop/MacPaste.swift) and [Android editor](../app/mobile/e2e/fixtures/android-clipboard/PasteFixture.java) |
| Android → Windows | `--pairs android`, `android-text` and `android-png` [send](mobile-to-desktop/flows/m2d-send-android.mjs) |
| Android photo library → Windows | E4. [System picker](mobile-to-desktop/README.md#android-photo-library), `--pairs android --android-album resume --delivery-kind png`. Repeat with `jpeg` and the `direct` control. One file, exact export, one device receipt and no manual send. |
| iOS → Windows Paint | [Paint prerequisites](mobile-to-desktop/README.md#ios-clipboard-to-windows-paint), `--paint-formats`, verified clipboard reset before onboarding and [image send](mobile-to-desktop/flows/m2d-send-image-ios.mjs) |
| Windows → iOS Safari | [Safari prerequisites](mobile-to-desktop/README.md#windows-clipboard-to-ios-safari), `--safari-formats webp` and [paste](mobile-to-desktop/flows/windows-to-safari.mjs) |

## Mobile flow groups

Use the [mobile acceptance guide](../app/mobile/e2e/README.md) and [mobile runner](mobile/README.md).
Use the controller for multi-step suites. Individual modules include setup and fixture steps.

### Native Android pixel gate

In `HomeUiTest.addMenuRoutesEachChoiceAndResumesTrackedSend`, open the compact
add button and select each action. Check that the menu closes before each
choice and the button returns to full size. With the menu open, verify all
tabs remain visible and one tap closes the menu and selects Devices.
During a tracked send the same
button must resume the send without opening the menu.

Developer options uses the [smoothness replay](../app/android/README.md#ui-smoothness-in-developer-options).
`SectionUiTest.developerStatsRefreshAndResetWithoutChangingTransport` checks
that passive refresh preserves the snapshot, explicit refresh adds a sampled
page and reset removes the samples without writing transport settings.

E3, disposable emulator. [Replay the native suite](../app/android/README.md#android-pixel-gate) with animations enabled. Require both themes, all root pairs, intermediate frames and every [counterexample](../app/android/src/androidTest/assets/designspec/counterexamples.tsv) rejected by its own law. Check the associated real Compose tests ran.

In `AndroidDesignSpecTest.rootFadeKeepsContentDuringLoad`, switch from Devices
to Settings and withhold the settings snapshot for fifteen 32 ms samples. Check
that the body stays visible in each frame, then supply the snapshot and verify
the Settings account row.

In `AndroidDesignSpecTest.gridKeepsLoadedCardsUntilFade`, load a synthetic
clipboard grid and switch to Devices. Withhold the device snapshot for eight
frames. Compare the grid body with its loaded image in each frame. Check that
the preview store has released its results, then supply the snapshot and verify
that the grid leaves the composition.

In `HomeUiTest.gridUsesTheFirstCachedFrameAndReleasesOnlyTheLastObserver`,
mount two subscribers to one grid image. Remove them in sequence and verify
that only the last removal caches the bitmap. Remount and check the first
composition and load count. Reject other revisions and layouts. Clear the cache
or remove the record before disposal and verify the thumbnail stays absent.

Run `GridScrollTest.scrollTextGrid` on an idle emulator. It scrolls a synthetic
text grid forward and back three times using the platform frame clock. Compare
`grid_scroll` reports at the same display size, density and refresh rate. Check
that scrolling reaches new rows and returns to the loaded first card. Treat
frame timing and main thread CPU time as diagnostics. This case bypasses
touch input, Binder and image decoding.

Run `HomeUiTest.pendingWordsFromHistoryBlocksNavigationUntilClosed` to tap
the Devices tab while the word picker waits over history. Require no tab
action until the overlay closes, then repeat the tap and require one action.

In `AndroidDesignSpecTest.detailStaysVisibleUntilWordsAreReady`, open the word
picker from detail. Delay the preview for 480 ms and check the detail actions
every 32 ms. Supply synthetic text, check intermediate frames and visible
tokens, then reopen during the exit fade and return to detail.

For Android background settings, run `SectionUiTest.backgroundDirectionsAndMethodChoiceRespectUserConsent`
and `SectionUiTest.adbSetupTracksOnlyTheCurrentAuthorization` on the Dev build.
Verify disabled directions, cancellation without writes, explicit method confirmation
and removal of stale ADB instructions after refresh. The synthetic host does not grant OS permissions.

Run `SectionUiTest.storageSavesOnlyConfirmedCleanupAndChangedLimits` on the same Dev build.
Check that cleanup needs confirmation, each changed limit sends the selected byte count,
and disabled controls and repeated selections send no changes.

### Android background clipboard resume

E3, F2. Run [ClipboardResumeTest.wifiResume](../app/android/README.md#background-clipboard-recovery)
explicitly on an isolated Dev emulator. `CurrentRead`, `BaselineOnly`,
`Aligned` and `Progress` cover late callbacks, paused copies, Engine ticket
admission and fresh copies after network changes and lost results. The OS
network changes are real. Clipboard input and capabilities are synthetic.
The [Android and Tart Wi-Fi runner](mobile-to-desktop/README.md#android-wi-fi-resume)
extends this case with Shizuku, two real system clipboards, delayed suspension,
catch-up, binder recovery and lock-screen transitions. Run `cycles` with at
least two iterations to cover both first senders. OEM power management still
requires separate device acceptance.

### Android remote history search

The [native Android suite](../app/android/README.md#原生回归测试) also runs `HomeUiTest.otherDevicesKeepsBothOriginsAcrossKeywordAndMenuChanges` on a disposable emulator. Select Other devices from shortcuts, enter a keyword, clear the filter and reselect it from the menu. Both paths keep the two origin kinds without a device ID. The [store regression](../internal/store/search_revoked_source_test.go) checks retained and excluded records separately.

### Mobile device status

Run the Android `SectionUiTest` from the [native Android acceptance guide](../app/android/README.md). The suite checks that device refresh keeps the ready card stable. It also checks the ZIP action, local report preview, back navigation, explicit upload and deletion confirmation using synthetic receipts.

### Live history, device settings and paste access

[devices-settings](../app/mobile/e2e/flows/live-devices-settings.mjs) (iOS DR01 opens a local
summary with telemetry off, cancels, reopens and still exports ZIP through the native sheet),
[Android pairing scanner](../app/mobile/e2e/flows/android-pair-scan.mjs) (Engine runtime during scanning, cancellation and Home, [replay](../app/mobile/e2e/README.md#android-pairing-scanner)),
[iOS pairing scanner](../app/mobile/e2e/flows/ios-pair-scan.mjs) (three entry points,
stable preview and cancellation on Simulator, [replay](../app/mobile/e2e/README.md#ios-pairing-scanner)),
[history-batch-delete](../app/mobile/e2e/flows/live-history-batch-delete.mjs),
[history-delete](../app/mobile/e2e/flows/live-history-delete.mjs),
[history](../app/mobile/e2e/flows/live-history.mjs),
[paste-access](../app/mobile/e2e/flows/live-paste-access.mjs),
[setup](../app/mobile/e2e/flows/live-setup.mjs).

### Migration, partial repair and restart

[clear-clipboard](../app/mobile/e2e/flows/migration-clear-clipboard.mjs),
[done-enter](../app/mobile/e2e/flows/migration-done-enter.mjs),
[partial-repair](../app/mobile/e2e/flows/migration-partial-repair.mjs),
[restart-bypass](../app/mobile/e2e/flows/migration-restart-bypass.mjs),
[wait-partial](../app/mobile/e2e/flows/migration-wait-partial.mjs).

### [Conflict with local daemon](../app/mobile/e2e/conflict/README.md). Use a fresh disposable device for replay because fixtures persist

[android-clipboard](../app/mobile/e2e/flows/conflict-android-clipboard.mjs),
[history](../app/mobile/e2e/flows/conflict-history.mjs),
[setup](../app/mobile/e2e/flows/conflict-setup.mjs),
[sheet](../app/mobile/e2e/flows/conflict-sheet.mjs) covers iOS cancellation during Relay delivery (E2E-01), first setup, explicit selection and remote receipt without opening Unic, an unselected control, opening Unic without importing the draft, and mixed delivery of seven original image formats, HTML, a URL and files (E2E-02). It checks the received part kinds, MIME types and original bytes. The selected desktop then sends a ZIP back and requires a receipt while the extension is still open. Running E2E-02 alone also exercises two selected recipients and a targeted retry after reconnect.

### [iOS transfer UX](../app/mobile/e2e/transfer-ux/README.md), settings, cancellation, progress and retry

[demo-e2e](../app/mobile/e2e/flows/ios-transfer-demo-e2e.mjs),
[set-prefs](../app/mobile/e2e/flows/ios-transfer-set-prefs.mjs),
[pair after setup](mobile/driver.py),
[setup](../app/mobile/e2e/flows/ios-transfer-setup.mjs),
[tx01-auto-copy-on](../app/mobile/e2e/flows/ios-transfer-tx01-auto-copy-on.mjs),
[tx02-auto-copy-off](../app/mobile/e2e/flows/ios-transfer-tx02-auto-copy-off.mjs),
[tx03-placeholder-progress](../app/mobile/e2e/flows/ios-transfer-tx03-placeholder-progress.mjs),
[tx04-sheet-minimal](../app/mobile/e2e/flows/ios-transfer-tx04-sheet-minimal.mjs),
[tx05-auto-send-on](../app/mobile/e2e/flows/ios-transfer-tx05-auto-send-on.mjs),
[tx06-auto-send-off](../app/mobile/e2e/flows/ios-transfer-tx06-auto-send-off.mjs),
[tx07-concurrent-cancel](../app/mobile/e2e/flows/ios-transfer-tx07-concurrent-cancel.mjs),
[tx08-failed-retry](../app/mobile/e2e/flows/ios-transfer-tx08-failed-retry.mjs),
[tx09-list-layout](../app/mobile/e2e/flows/ios-transfer-tx09-list-layout.mjs),
[tx10-background-send](../app/mobile/e2e/flows/ios-transfer-tx10-background-send.mjs)
(`--case TX-10` with `--bin-dir` for P2P delivery or `--relay-lab` for offline Relay storage).

### [Image intake](../app/mobile/e2e/README.md#original-image-clipboard-intake)

[android-invalid-image](../app/mobile/e2e/flows/issue2738-android-invalid-image.mjs),
[ios-explicit-open](../app/mobile/e2e/flows/issue2738-ios-explicit-open.mjs),
[ios-explicit-upload](../app/mobile/e2e/flows/issue2738-ios-explicit-upload.mjs),
[ios-image](../app/mobile/e2e/flows/issue2738-ios-image.mjs),
[ios-invalid-image](../app/mobile/e2e/flows/issue2738-ios-invalid-image.mjs),
[ios-limit](../app/mobile/e2e/flows/issue2738-ios-limit.mjs).

### Shell, account, selection, pairing and clipboard fixtures

On iOS, `--suite account` also runs [Cloud reauthorization](../app/mobile/e2e/flows/ios-cloud-reauth.mjs)
in the demo build. Check the screenshots for a yellow dot on the Settings icon
from Clipboard, on Settings and after scrolling to collapse the bar. The dot
and its accessibility value must clear after signing out.

[account-deletion-disclosure](../app/mobile/e2e/flows/account-deletion-disclosure.mjs),
[android-pairing-sheet-keyboard](../app/mobile/e2e/flows/android-pairing-sheet-keyboard.mjs),
[developer-transport](../app/mobile/e2e/flows/developer-transport.mjs) (stable smoothness row, last channel and reset),
[ios-clipboard-fixture](../app/mobile/e2e/flows/ios-clipboard-fixture.mjs),
[search](../app/mobile/e2e/flows/search.mjs),
[selection](../app/mobile/e2e/flows/selection.mjs),
[shell](../app/mobile/e2e/flows/shell.mjs) (Android phone navigation and FAB shrink on scroll and expand on tap or reverse scroll).

## Specialist checks and support code

- Platform-specific acceptance includes the [Linux credential store](credentials/README.md),
  [Linux display](linuximage/main.go), [Wayland](waylandimage/main.go) and
  [Windows image](windowsimage/main_windows.go) probes. Confirm display isolation first.
- [Packaging](packaging/README.md) and [release acceptance](release/README.md)
  have separate build prerequisites. A passing check grants no release authorization.
- [Daily Alpha](release/daily_alpha.py) uses a temporary repository and a local GitHub
  fixture to check release selection, required checks and the exact PR commit.
  The [replay command](../docs/architecture/releases.md#daily-alpha-replay) saves
  each receipt in a fresh directory under `.artifacts/daily-alpha/`.
- [Android APK delivery](release/README.md#android-apk-delivery) covers build target
  selection, isolated Play prebuild, Play internal upload and closed Alpha promotion and a single update feed for ARM64, ARMv7 and x86_64.
- [PostHog](posthogcloud/main.go) and [trace acceptance](tracecloud/README.md)
  may use external services. Check authorization and billing limits before any live run.
- [Conflict relay probe](mobile-sync-conflict/relayprobe/main.go),
  [image database helper](original-image-v2-db/main.go), [source snapshot](sourcecapture/source.go)
  [loopback DERP](testderp/server.go) and [lab config](realconfig/config.go) support other suites.
- [Two-host reports](twohost/README.md) preserve earlier experiments.
  Use [Real sync](real/lab.twohost.example.toml) for all two-host runs.

## Open coverage

The indexed Windows combinations do not establish bidirectional automatic text and image
sync for every platform. For macOS → Android automatic copy, require the native receiver
clipboard, history delta and no reverse send over a bounded interval. The directory clipboard
and explicit send cases cannot close that gap. Physical lock, wake, background restrictions
and Wi-Fi to cellular transitions require dedicated E5 evidence.

## Catalog maintenance

[Catalog checker replay](../tools/docscheck/e2e-catalog.sh) exercises discovery,
missing and repeated entries, broken links and recovery in an isolated checkout.
See [maintenance instructions](README.md#maintain-the-index).

## Repository checks

Run these E1 replays from the repository root.

| Check | Command | Evidence |
| --- | --- | --- |
| PR description, tip trailers and merge preview | [`bash tools/docscheck/e2e-pr-review.sh`](../tools/docscheck/e2e-pr-review.sh) | Compare local and hosted decisions in `.artifacts/docscheck/pr-review.*/` and verify `SHA256SUMS`. |
| Required jobs and test receipts | [`python3 -B tools/ci/pr_evidence_e2e.py`](../tools/ci/pr_evidence_e2e.py) | Inspect the two-package replay under `.artifacts/0074/<revision>/`. Check that a copied success retains its receipt and adds no time. Reject new executions without fresh receipts, failed docs and abandoned memory jobs. |
| Ten merged PRs | [Batch replay](../tools/ci/pr_batch_e2e.py), `python3 -B tools/ci/pr_batch_e2e.py` | Interleave Desktop and Mobile records with an active batch and reject premature publication. Verify mobile and Desktop build dependencies, the seven required batch workflows, mandatory Desktop pixel evidence for full, desktop and joint acceptance, source-bound iOS pixel evidence for full, mobile and joint acceptance and PR-only React Doctor. Verify six parallel Linux PR jobs, first-parent thresholds and non-merges. Replay a manual recovery with an empty release source. Keep the first failure and issue through failed and cancelled attempts. Block unverified releases and the failed source until recovery, preserve earlier pins, record the successful attempt and advance only to the original tenth merge. Check daily exact-SHA reuse, a fresh ten-PR count, stale runs and mobile, desktop and joint packaging. Reject packaging-only evidence for a full batch. Verify a clean executable changelog before deletion. Inspect `.build/pr-batch-e2e.json`. |
| Merged PR audit | [`python3 -B .agents/skills/unic-pr-checks-audit/scripts/replay.py`](../.agents/skills/unic-pr-checks-audit/scripts/replay.py) | Inspect `.build/pr-audit-replay.json` for the preserved findings. The replay uses a local GitHub fixture. |
