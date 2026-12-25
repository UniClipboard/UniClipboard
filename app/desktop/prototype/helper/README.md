# Standalone Helper on macOS

This macOS fixture uses the shared Desktop builder for macOS, Linux and
Windows. It adds a separate app identifier and an isolated measurement
environment. See the
[role map](../../../../docs/architecture/desktop-runtime.md) and the
[failure inventory](FAILURES.md).

## What stays resident

* `unic-helper` runs the native menu bar item, global shortcuts, notification
  policy and click handling, role IPC, service lifecycle, and the existing
  Cue and Stack controllers. It draws Cue on demand. It keeps the local settings manager, validation,
  crash and startup logs, and the resource reporting client.
* `unicd` keeps its own process and owns the clipboard adapter, history,
  synchronization, telemetry exporters and plugin execution.
* `unic-desktop` remains the launcher, login target and public command
  interface. It starts GUI, Quick Panel, standalone Cue, Stack and Update in separate
  processes when needed. A normal-mode copy can start a hidden Quick Panel
  for one idle minute. Lightweight mode can leave only the service after the
  windows close. Record those states separately.

The Helper runs an AppKit event loop with an NSStatusItem and a temporary
NSMenu for secondary clicks. The installed Helper links neither MyGo nor
BoardUI. The `production-boundary` case checks its linked modules and the
package graph under the installed build tags. Each window process retains
its normal application menu.
The builder compiles `cmd/unic-helper` separately from `cmd/unic-desktop`.
Only the launcher imports the window roles. The Helper uses `unic_client`
to select the client side of shared packages. The shared Engine types still
reach storage declarations. Only database hosts register the SQLite driver.
The Helper accesses history through the existing service API.
A temporary Go overlay compiles
the complete translation table and production tray rasters into the Helper.
The builder creates these assets from the current checkout on every build.
No installed cache or translation service is required.

The launcher sets `GOMAXPROCS=1` and requests `MallocSpaceEfficient=1`
and `MallocMaxMagazines=1` before starting the Helper. An explicit setting
wins. The Helper removes the injected variables before spawning other
processes. See [Go scheduling](https://pkg.go.dev/runtime#GOMAXPROCS) and
[Apple's allocator](https://github.com/apple-oss-distributions/libmalloc/blob/main/src/malloc.c).
Allocator hints can vary by OS version. Check the observed footprint on
the target machine. The Helper calls
[`debug.SetGCPercent(25)`](https://pkg.go.dev/runtime/debug#SetGCPercent)
only if `GOGC` is unset. This reduces the growth target for a small heap
with short-lived IPC allocations. It leaves the Go memory limit unchanged.
Measure CPU and latency with the same workload.

## Package and identity

Use a fresh output directory. The builder writes `Unic Helper Study.app`
with `Contents/Resources/unic-desktop.roles` inside. Move the entire bundle. Launch the main executable. The Helper is a private
role. The public `--role helper` and `--role tray` entry points reach it
through the launcher.

The builder signs the nested executables first and the enclosing bundle
last, following [Apple's signing order](https://developer.apple.com/library/archive/technotes/tn2206/).
It preserves the Desktop icon, license notices, the legacy `gui-go` launcher
alias and the production [local network declarations](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy).
These declarations do not grant permission. Leave any macOS prompts to the
owner of the test account.
Each invocation creates an ephemeral Ed25519 key. The two binaries embed the
public key. The 64-byte receipt authenticates the two build digests in
launcher and Helper order. The [digest implementation](../../internal/desktopimage/pair.go)
accounts for changes to the native signature when signing the outer bundle.
Private IPC still checks the final full-file SHA-256 values. Missing,
modified, symlinked or mixed members fail verification. Role checks also
require the expected executable, OS peer, live PID and canonical profile.
No service token is added to the receipt or command line.

This bundle uses ad hoc signing and a separate identifier. The receipt
binds the two executables to each other. It does not establish publisher
identity. Validate installer signing, notarization, launch at login, update and rollback
separately before distribution.
Keep the release signing identity and permission grants under user control.

## PR memory check

The [fixed macOS ARM64 check](../../../../docs/architecture/desktop-benchmark.md#macos-helper-memory-gate)
uses the configured fixture with a private pasteboard. Keep the system
clipboard unchanged and leave the test shortcut free. Run this from the
repository root with the prerequisites below. The local job uses the original
Git checkout so the benchmark can freeze its inputs and record the revision.

```sh
devloop resource list --json
devloop resource run --node here --os darwin --arch arm64 --tag go --gui \
  --out "$PWD/.build/helper-gate-$(date -u +%Y%m%dT%H%M%SZ)" -- \
  bash -ec '
    out=$(cd "$DEVLOOP_RESOURCE_OUT" && pwd -P)
    cd "$1"
    export TMPDIR=/private/tmp
    ./bench doctor desktop.helper-memory --json
    ./bench run desktop.helper-memory --output "$out/results" --json
  ' bash "$PWD"
```

Check `manifest.json` for the verdict. Verify the run directory with
`shasum -a 256 -c SHA256SUMS`. Use the longer workloads below for diagnosis.

## Reproduce

Use a logged-in macOS desktop with Go, Xcode Command Line Tools, Python 3.11 or later
and the repository's [DevLoop resource setup](../../../../docs/guidelines/devloop.md).
Select an available local resource. Run the following from the repository
root in zsh. Keep each output directory unique. Include new source files in
the resource snapshot while developing.

```zsh
devloop resource list --json
root="$PWD/.build/helper-$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$root"
extra=()
while IFS= read -r file; do
  [[ -n "$file" ]] && extra+=(--include "$file")
done < <(git ls-files --others --exclude-standard -- app/desktop internal)
function run_helper_check() {
  local name=$1
  shift
  devloop resource run --node here --os darwin --arch "$(uname -m)" --tag go --gui \
    --out "$root/$name" "${extra[@]}" -- "$@"
}
run_helper_check fixture go run ./app/desktop/prototype/helper -fixture
bundle="$root/fixture/Unic Helper Study.app"
verify=(python3 -B app/desktop/prototype/helper/verify.py "$bundle")
run_helper_check acceptance "${verify[@]}" acceptance
run_helper_check cue "${verify[@]}" cue
run_helper_check handoff "${verify[@]}" cue-handoff
run_helper_check views "${verify[@]}" views
run_helper_check idle "${verify[@]}" configured --seconds 360
run_helper_check standard "${verify[@]}" configured --dataset standard --seconds 360
run_helper_check reporting "${verify[@]}" reporting --seconds 360
run_helper_check hour "${verify[@]}" reporting --dataset startup-10k --seconds 3600
run_helper_check after "${verify[@]}" after-use --seconds 360
```

The fixture adds the repository's `unic_e2e` tag only to `unicd`. The
verifier requires this tag and the development bundle identity. It uses
short private profile paths, isolated discovery directories, no paired
devices, no login registration and a private named pasteboard. The view
cases display real windows and may take focus. The configured runs bind a
temporary shortcut. Avoid concurrent interaction. The verifier reads only
the change counter of the general pasteboard. It never restores or logs
the general pasteboard contents. Retain any run with a counter change and
flag it in comparisons.

Use `run_helper_check product go run ./app/desktop/prototype/helper` to build
with the regular daemon. To verify the exact Helper that you plan to use,
add `-also-regular` to the fixture build. This signs a second bundle under
`regular/` with the same Helper and an untagged daemon. Compare the two
`unic-helper` files with `cmp`. Keep each bundle with its own receipt because
the enclosing application signatures differ.

**Opening this bundle without isolation uses
the normal user profile and system pasteboard.** Keep it closed while a
regular installation is running. Use the fixture for the measurements.

## Evidence

* `acceptance` exercises Helper ownership, explicit tray entry, the legacy
  updater alias, duplicate launch, borrowed and owned services, recovery,
  setup, migration admission, shortcut reload, lightweight mode and damaged
  installations.
* `views` exercises normal and lightweight windows, panel reuse and standalone
  operation, Stack, Cue, restart and first-copy prewarming through retirement.
  The prewarm case writes to the named board as soon as the launcher returns.
  It samples the three processes together at panel readiness and again
  after 15 seconds. A second copy must keep that same hidden panel alive
  past its first deadline. The panel must then exit on its own.
  Select an individual case with `verify.py --help`.
* `cue` opens the native window six times and replaces one visible slot.
  It checks the frame ID, explicit `--cue` reuse and idempotent dismissal
  of the old ID. It checks Helper visibility reports and the absence of
  a standalone role after each close. It disables the temporary shortcut
  to isolate display costs. Check shortcut dispatch and native resource
  teardown separately.
* Inspect `cue_latency.met` for the sub-16 ms target, separately from the
  functional verdict. The case records cold, repeated and replacement times.
  A missing measurement fails verification. Both idle intervals have
  twenty seconds of settling and ten half-second samples. The receipt also
  records simultaneous process footprints during each display and after
  each dismissal. Use the same verifier with `cue-control` and the signed
  split bundle from the pre-change revision to include the old Cue PID.
  The single-image `-reference` build is a different comparison.
  See the [acceptance targets](../../../../docs/architecture/desktop-benchmark.md#helper-ui-idle-memory-checks).
* `cue-handoff` opens a standalone Cue against an independent daemon.
  It starts Helper, checks the matching slot after the standalone window
  exits and preserves the borrowed service generation.
* `memory` disables the test shortcut and notification setting. `configured`
  enables them. `reporting` also runs the normal 60-second resource sampler.
  It requires an empty endpoint and verifies that no export credential is
  configured. `after-use` exercises the UI and private copy before sampling.
  The optional `standard` and `startup-10k` datasets use the benchmark seed
  command and stop the seeding service before launch.
* Each case produces a JSON receipt. Sampling uses macOS `proc_pid_rusage`
  once per second. Inspect `ri_phys_footprint`, RSS, lifetime peak, CPU,
  Helper and service identities and simultaneous totals. Compare the last
  60 seconds of equal-length runs. Use decimal MB for the 15 MB target.
  The target applies to the visible Helper alone. Report service and
  combined memory separately. Check the first and last minute of the
  hour-long run for drift. Preserve failed cases and the raw samples.
* For an A/B control, build this directory's command once with `go build`
  and run that builder with `-fixture -reference -out DIR` from an exact
  baseline source tree. The reference builds the regular desktop without
  split tags, receipt or companion. Alternate fresh control and candidate
  profiles on the same host. Record the revision, build flags, binary
  hashes, workload, native load, and any external activity.

These checks do not prove physical key delivery, notification authorization
or clicks, accessibility grants, a real paste into another app, login after
reboot, production update signing, or cross-device behavior. Those checks
require a suitable authorized test device or account.
