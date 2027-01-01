# iOS image send latency

Run the iOS Shell on two dedicated simulators. The mobile E2E flow long-presses a synthetic
PNG in the sender's History and taps Send To. The seed disables LAN direct on both simulators so a same-host transfer cannot bypass the Tailcat path under test. The receiver runs its own native
Engine and writes to a separate profile. The test verifies the sender's
authenticated `remote_received` audit record and reads the receiver's stored
PNG to verify its size, SHA-256, and single history entry.

The [real E2E harness](../real/README.md#ios-simulator-image-send) provides
lab inventory, preflight, source snapshot, and receipt management for this
suite. Use the steps below to prepare its App and simulator inputs or run the
driver directly while investigating an individual case.

## Run the simulator comparison

Use an Apple silicon Mac with Xcode, an installed iOS runtime, Go, Python 3.11
or later, Node.js, and Bun. Install the [mobile E2E dependencies](../mobile/README.md)
with `(cd e2e/mobile && bun install --frozen-lockfile)` from the repository root.
Run `node e2e/mobile/run-flow.mjs --version` in the same source tree as the
driver. A frozen source tree also needs the runner, its installed dependencies,
and the source revision for the flow receipt.

Disable clipboard sharing with the host before running the clipboard case.
Create and boot two dedicated simulators once. These
commands use the iOS 26.3 runtime and iPhone 17 Pro device type from the baseline.

```sh
latency_build_dir=$(mktemp -d /private/tmp/unic-ios-latency.XXXXXXXX)
latency_sender=$(xcrun simctl create "Unic Latency Sender" \
  com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro com.apple.CoreSimulator.SimRuntime.iOS-26-3)
latency_receiver=$(xcrun simctl create "Unic Latency Receiver" \
  com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro com.apple.CoreSimulator.SimRuntime.iOS-26-3)
xcrun simctl boot "$latency_sender"
xcrun simctl boot "$latency_receiver"
xcrun simctl bootstatus "$latency_receiver" -b
IOS_OPEN_SIMULATOR=0 IOS_SIM_UDID="$latency_sender" IOS_DERIVED_DATA="$latency_build_dir/DerivedData" make run-ios
printf '%s\n' "$latency_sender" > "$latency_build_dir/sender.uuid"
printf '%s\n' "$latency_receiver" > "$latency_build_dir/receiver.uuid"
```

Prepare a copy of the simulator app with body pacing. The script
rebuilds its Engine library with a Go overlay and signs the simulator app
copy. The overlay paces ordinary parts in `internal/clipstream` and hybrid chunks in
`internal/session` before progress observation. Only the selected endpoint reads at the configured rate.
The simulator overlay also enables local audit in the two disposable profiles.
The driver uses the sender's attempt start time and authenticated receipt from
that audit. Production Mobile leaves local audit off by default. Rebuild both
apps when testing new source.

```sh
bash e2e/ios-sync-latency/prepare-paced-app.sh \
  "$latency_build_dir/DerivedData/Build/Products/Release-iphonesimulator/Unic.app" \
  "$latency_build_dir/paced-app"
```

Reuse the same simulator UUIDs for subsequent runs. From the repository root,
run the comparison. The runner installs the test app on both simulators and
checks the installed artifact hashes. Use a fresh output directory for each
run. Pass `--case hybrid_commit_tail` to select one case. The runner preserves
earlier runs and returns a nonzero status if a case fails.

```sh
latency_output=$(mktemp -d /private/tmp/unic-ios-latency-replay.XXXXXXXX)/run
python3 e2e/ios-sync-latency/run.py \
  --app "$latency_build_dir/paced-app/Unic.app" \
  --sender "$(cat "$latency_build_dir/sender.uuid")" \
  --receiver "$(cat "$latency_build_dir/receiver.uuid")" \
  --output "$latency_output"
(cd "$latency_output" && shasum -a 256 -c SHA256SUMS)
```

| Case | Unic Relay | P2P body rate | Final Relay commit delay |
| --- | --- | ---: | ---: |
| `p2p_healthy` | Disabled | Unshaped | 0 |
| `hybrid_healthy` | Enabled | Unshaped | 0 |
| `p2p_paced` | Disabled | 300 KiB/s | 0 |
| `p2p_long` | Disabled | 35 KiB/s at the sender | 0 |
| `p2p_clipboard` | Disabled | 140 KiB/s at the receiver | 0 |
| `hybrid_paced` | Enabled | 300 KiB/s | 0 |
| `hybrid_commit_tail` | Enabled | 300 KiB/s | 20.5 s |

The two Engines use a local DERP map for peer rendezvous. Unic Relay is a
separate local service. The receiver-paced cases limit reads of the P2P body in the
receiver Engine for both ordinary parts and encrypted hybrid chunks. Control messages and Relay HTTP use their normal paths. The
measurement starts at the sender's manual send attempt. It excludes profile
setup, image generation, and simulator startup. The receiver timestamp comes
from its history row. The sender timestamp comes from its receipt audit record.
All simulator cases assert a P2P receipt and zero transfer-scoped Relay
requests. Both paced hybrid cases have continuing receive progress. In
`hybrid_commit_tail` the slow-commit fault is armed on the local Relay and
the test asserts zero invocations. The process test below also exercises
real P2P silence and a slow cleanup after Relay has started.

The `p2p_clipboard` case copies the generated image in the sender app and uses
Add → Clipboard. It opens the transfer center after a background round trip,
checks that the transfer is still pending and waits for delivery.
The `p2p_long` case limits sender reads so the socket buffer cannot consume
the receipt timeout. The tile must still report progress or confirmation
after 61 seconds. Both cases verify one matching receiver image and an
authenticated receipt. Rebuild the paced app before replaying these cases.

The runner saves `manifest.json`, `cases.csv`, each case's `receipt.json`,
body read samples, screenshots, and `send.mjs` artifacts in each case's `mobile/`
directory. The manifest records the
source baseline and the executable, asset catalog and embedded Engine
hashes. Share the checked receipt files and screenshots. The local fixture
profiles contain test device identities and pairing state.

### Simulator baseline before the change

Two iPhone 17 Pro simulators ran iOS 26.3.1. Each case has one send of the same
2,397,790-byte PNG. All five verified one receiver history entry with the
fixture SHA-256 and the sender's authenticated remote receipt. The first paced
P2P attempt stopped at onboarding. The harness now initializes the completed
setup state. A separate replay of that case used the same app hashes.

| Case | Receiver history | Sender receipt | Route |
| --- | ---: | ---: | --- |
| `p2p_healthy` | 86 ms | 114 ms | P2P |
| `hybrid_healthy` | 123 ms | 134 ms | P2P |
| `p2p_paced` | 7.828 s | 7.832 s | P2P |
| `hybrid_paced` | 3.100 s | 3.109 s | Relay |
| `hybrid_commit_tail` | 23.624 s | 23.687 s | Relay |

Both paced hybrid cases switched while their receivers were reading the first
P2P chunk. In the fast-commit case the last sample before Relay create showed
888,276 of 1,048,592 ciphertext bytes 107 ms earlier. In the slow-commit case
the corresponding sample showed 897,716 bytes 78 ms earlier. The injected
delay in the final Relay chunk was 20.503 s. The slower commit added 20.578 s
to the sender receipt in this comparison.

### Simulator retest after the change

The same two simulators and PNG passed all five cases. Each receiver wrote
one history entry with the same SHA-256 and each sender received its
authenticated receipt. The three cases below used the same 300 KiB/s pacing.

| Case | Sender receipt before | Sender receipt after | Relay creates after |
| --- | ---: | ---: | ---: |
| `p2p_paced` | 7.832 s | 7.830 s | 0 |
| `hybrid_paced` | 3.109 s | 7.932 s | 0 |
| `hybrid_commit_tail` | 23.687 s | 7.960 s | 0 |

The two healthy scenarios also completed over P2P, in 90 and 131 ms.

## Reproduce the Engine timing

This companion test covers an initial P2P pause, about 256 KiB/s continuous
throughput, a real stop that needs Relay, and resumption of the original
P2P window during a slow or failed Relay commit. It records receiver socket
reads, negotiated progress, the independent history commit, the authenticated
receipt, and Relay activity. The slow-commit recovery also holds the sender's
Relay DELETE response and checks that durable delivery is visible during cleanup.

```sh
latency_engine_output=$(mktemp -d /private/tmp/unic-engine-latency.XXXXXXXX)
TMPDIR=/private/tmp GOWORK=off UNIC_0042_LATENCY_RESULTS="$latency_engine_output/receipt.ndjson" \
  go test -race -count=1 -timeout=4m -v -run '^TestPhase2RouteLatencyE2E$' ./engine \
  > "$latency_engine_output/race.log" 2>&1
shasum -a 256 "$latency_engine_output/receipt.ndjson" "$latency_engine_output/race.log"
```

The seven-case baseline used one 2,562,001-byte PNG. The receiver committed
each send once. The verified SHA-256
`1b895f58eb23570514cfb41e1cc33621a5cdf9f8804155378325e0f0ed7939ba` matched.

| P2P body condition | P2P only | Hybrid, fast commit | Hybrid, slow commit |
| --- | ---: | ---: | ---: |
| First chunk paused for 4.25 s | 4.909 s | 5.789 s | 27.110 s |
| Continuous pacing | 9.985 s | — | 25.921 s |

In the paced hybrid case, the sender started Relay at 3.062 s. By then the
receiver had read 786,540 bytes from the socket. Its last read was 82 ms before
Relay create. The first complete chunk ACK arrived at 4.114 s. The sender
scheduled only P2P chunk zero for this three-chunk delivery. The same
authenticated session remained available. The injected final commit delay was
20.538 s.

## Finding and current behavior

The original sender renewed the three-second inactivity timer after a newly
verified chunk ACK. A 1 MiB chunk needs four seconds of body time at 256 KiB/s.
The timer could expire during continuous receive traffic, ending P2P scheduling
and making delivery wait for Relay's last missing chunk.
The [continuation sender](../../engine/internal/delivery/relay_continuation.go) and the process
receipt show both steps.

A device export recorded a 27.563 s authenticated image receipt with zero
queue time. It entered Relay at 3.746 s. A commit HTTP call consumed 20.869 s.
Matching Worker requests corroborated a roughly 20.5 s commit duration. The
device export recorded complete chunk acknowledgements. Earlier socket
progress and the exact Worker storage stage remain undetermined for that send.

Negotiated receiver byte progress renews the inactivity timer. Complete
verified chunks renew the separate verification budget and update the resume
bitmap. If an inactivity window expires, the Engine starts one Relay attempt
and leaves the P2P window active. Relay begins with the missing chunks outside
the window and checks the latest verified bitmap before each upload. A receiver
receipt settles the delivery result. If P2P wins, the sender can publish
that receipt while the Engine completes bounded Relay cleanup.

The Relay Worker has an opt-in local diagnostic for presigned commits. It
measures staging HEAD, conditional snapshot copy, Durable Object transaction
and persistence, and notification phases. The production configuration keeps
this diagnostic disabled. The simulator fault values describe deliberate
injection. The attached physical-device sample locates a production delay
within the commit request as a whole.
