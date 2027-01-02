---
paths:
  - tools/bench/internal/mobilebench
  - tools/bench/build-ios-welcome.sh
  - app/mobile/e2e/perf/flows/welcome-memory.mjs
  - app/mobile/e2e/flows/ios-native-history.mjs
---
# iOS welcome memory

`mobile.ios.welcome-memory` measures the host process of a Release development
app after a restart on the first onboarding slide. D0 has no account or history.
The result describes this simulator and page only. It cannot establish physical
device usage, launch latency, sync cost or steady-state history memory.

## Build and replay

Use an idle Apple silicon Mac on AC power with nominal thermal state, Xcode,
the iOS 26.5 simulator runtime, Go, Node, Bun and CocoaPods. Use the same network
and display settings throughout. Disable Simulator clipboard sharing. The
runner checks that `defaults read com.apple.iphonesimulator PasteboardAutomaticSync`
returns `0` before creating a simulator and on both sides of sampling. Run one
benchmark at a time. The lab creates an iPhone 16 Pro and accepts no existing
device ID. `UNIC_IOS_LAB=create` explicitly authorizes creation and deletion.
Leave the device untouched. The runner requests Simplified Chinese.

From the runner checkout, choose the product commits independently of the
harness. These examples reproduce the first SwiftUI control and Expo baseline.
Use trusted clean local clones and fresh, separate build directories. The
helper runs each revision's binding build and Xcode project. Expo also needs
its npm dependencies, prebuild and pods. Keep the generated `.app.json`
beside the app. The local receipt binds the commit and Release executable
digest. It is developer build evidence, not a signed store attestation.

```bash
set -eu
id=mobile.ios.welcome-memory
new=65f57eb1f9101e8b1ad5d5af7ae0d8c8ad5a4413
old=ios/v3.9.0-build.272
lab=$(mktemp -d /private/tmp/welcome.XXXXXXXX)
out="$PWD/.artifacts/mobile-performance"
mkdir -p "$out"
(cd e2e/mobile && bun install --frozen-lockfile)
git clone --local --no-checkout . "$lab/new"
git -C "$lab/new" checkout --detach "$new"
git clone --local --no-checkout . "$lab/old"
git -C "$lab/old" checkout --detach "$old"
bash tools/bench/build-ios-welcome.sh "$lab/new" "$lab/native"
bash tools/bench/build-ios-welcome.sh "$lab/old" "$lab/expo"
```

Existing control builds can be reused with their adjacent receipts. Set `lab`
to the same private parent directory. Run from the candidate harness checkout.

```bash
export UNIC_IOS_LAB=create
export UNIC_IOS_APP="$lab/native/Build/Products/Release-iphonesimulator/Unic.app"
export UNIC_IOS_BASE_APP="$UNIC_IOS_APP"
./bench list --json
./bench plan "$id" --json
./bench doctor "$id" --json
./bench run "$id" --quick --candidate "$new" --output "$out" --json
./bench compare "$id" --base "$new" --candidate "$new" --output "$out" --json
export UNIC_IOS_BASE_APP="$lab/expo/Build/Products/Release-iphonesimulator/UniClipboardUIShell.app"
./bench compare "$id" --base "$old" --candidate "$new" --output "$out" --json
```

The candidate defaults to committed `HEAD`. Missing or mismatched build
receipts block measurement. The [unified runner](desktop-benchmark.md#unified-benchmarks)
freezes the current flow and sampler for both products. Standard discards
round zero and reverses side order each round. Use `--repetitions 8` for a
longer comparison. Quick runs one exploratory round. Soak and mixed selections
are unsupported. The self-pair shows noise before comparing revisions.

## Evidence

The driver prepares a separate observer session on the fresh simulator.
Both products share a bundle ID. Before each subsequent round the lab removes
the previous installation so no round upgrades or downgrades an existing
profile. Each round installs the selected app, checks its executable, verifies
a separate diagnostic welcome launch and terminates it. Both launches use
`zh-Hans` with locale `zh_CN`. Time zero is the return of the second `simctl launch`.
Outside the 5–20 second window, observe-only accessibility snapshots must
show the foreground development bundle, first slide title and both enabled
welcome controls without activation or an alert. Video stays off. Darwin
`proc_pid_rusage` supplies footprint and resident bytes with the process
start tick. Each read must finish within 250 ms of its target. A changed PID
or start tick, a missing counter, an invalid page or failed cleanup stops
publication. Retain the first run directory and stderr before investigating.

Use the returned `artifacts.directory` as `dir`. Check `complete`, `mobile.cleaned`,
the expected order and empty `skipped` in `manifest.json`. Inspect
`raw/flow.json` in each round for build, process, timing and termination.
For every `raw/memory.jsonl`, verify targets 5, 6, 7 and 20 in order. Sort
the first three byte values per counter and take the middle value. Keep the
fourth separately. Divide by 1,048,576 to match `samples.json`. Each launch
contributes one observation per metric. Compare the median and range of
measured rounds with `report.md` or `report.html`.

```bash
(cd "$dir" && shasum -a 256 -c SHA256SUMS)
./bench compare "$dir/base.json" "$dir/candidate.json" --json
go test ./tools/bench/...
```

Offline comparisons require both sides of the same paired run. Verify
checksums before use. Quick returns `insufficient_evidence`. Standard pairs
report `unassessed` without a regression threshold. RSS is diagnostic only.
