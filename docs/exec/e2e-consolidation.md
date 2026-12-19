# E2E consolidation plan

Apply the [ten rules](../guidelines/e2e-development.md#before-editing-e2e-tests)
and [ownership boundaries](../architecture/e2e.md) throughout. Keep the existing
DevLoop plan and handoff as historical records. See the
[final migration scope](#final-migration-scope) for current commands.
Record one row per claim.

## Sample acceptance gate

1. Replay each [sample](../../e2e/samples/README.md) from the candidate.
   Inspect the named endpoint, negative assertion, selected child, native
   artifacts and cleanup. Record the source, build and lab identity privately.
2. Exercise failure paths. Reject empty selection, skipped required children,
   stale evidence, cleanup failure and a nonzero child exit after partial success.
   Missing lab permission must stop before device interaction.
3. Require two independent fresh runs for changed multi-device workflows.
   Retain the first failure. Keep missing resources as NOT_RUN.
4. Present the matrix for review. Wait for sample acceptance and an explicit
   migration decision. Keep all existing paths until equivalent coverage is proven.

See the [M0 handoff](#m0-handoff) for the baseline and the
[M1 handoff](#m1-handoff) for the runner checks.

## Ordered implementation

Start with M0. The sample acceptance gate above controls entry to M1.
Deliver M0 through M8 in [one PR](https://github.com/UniClipboard/UniClipboard/pull/3356).
Review and revert independent changes by commit. The maintainer directed the
remaining migration to proceed outside DevLoop. Keep the historical gate
records and evidence. No intermediate verification authorizes a merge.
Keep each working path available until its replacement passes the comparison below.

| Batch | Work and owner | Exit evidence |
|---|---|---|
| M0 · Baseline | Pin one candidate for all 20 automated samples. Inventory selectors and callers from the [suite catalog](../../e2e/CASES.md), Make, CI, benchmarks and replay instructions. | Present a same-revision matrix. Repeat multi-device samples twice with fresh state. Track the supervised physical replay separately. Missing hardware blocks retirement of the affected path. |
| M1 · Runner reliability | Check Make pipelines with a failing child before `tee`, CLI locks, directory selection, service shutdown and mobile teardown. | Demonstrate failure propagation for every failure path in the sample gate. Check resource release after success, failure and timeout. |
| M2 · Mobile Driver | Move shared Flow execution, version and device checks out of the cross-app controller first. Then share pairing and fingerprint verification. Switch Conflict, Transfer UX and cross-app callers. | Remove dynamic imports of the cross-app controller after replaying affected iOS and Android flows, TX01–TX09, Paint and Safari. Preserve explicit approval and native input. |
| M3 · Lab | Bind sender, receiver and consumer roles using existing lab configuration. Reuse source capture, profile setup and DERP fixtures where compatible. Keep resource allocation in DevLoop. | Swap an eligible device without changing assertions. Verify clipboard isolation, build and driver provenance, network controls and cleanup. |
| M4.1–2 · Paint | Establish one PNG scenario for single, batch and sample execution. Then apply it to JPEG, TIFF, GIF, HEIC, HEIF and WebP with the existing format-specific expectations. | Compare original export digest, actual Paint paste, saved dimensions and decoded pixels. Require one delivery and one history entry over the original observation window. |
| M4.3 · Cross-app delivery | Migrate iOS and Android text and image delivery to Windows, then Windows to iOS Safari. Share delivery checks where equivalent. | Preserve MIME, digest, duplicate and echo checks where applicable. Verify real Safari paste separately from baseline delivery. |
| M4.4 · Mobile scenarios | Migrate conflict, transfer UX, image intake, permissions, history, migration, partial repair and restart by group. Distinguish business cases from steps and fixtures. | Each independently selectable case owns one set of assertions. Retain setup dependencies and failure capture. |
| M5 · Multi-host Runner | Compare [Twohost](../../e2e/twohost/README.md) with [Real](../../e2e/real/README.md). Move callers only after matching the workload below. | Compare both directions, HTML representation order, restart, historical replay, timing boundaries, binary hashes and cleanup. Verify benchmark and CI callers. |
| M6 · Native suites | Align CLI and Desktop selection, lifecycle and reporting. Share repeated Desktop operations. Keep testscript, native windows, software views and platform-specific fixtures in their owners. | Replay affected selectors through local and CI paths. Preserve native input, process isolation and capture. Keep Engine, network, bindings, plugin, browser, trace, packaging and release checks in their existing frameworks. |
| M7 · Discovery | Expose list, plan, doctor and run through one entry backed by existing suite catalogs. Delegate execution to the owning runner. | An agent can find and replay a single case or batch. Planning and diagnostics perform no test actions. No mirrored registry or second scheduler is needed. |
| M8 · Retirement | Audit remaining callers and remove verified transition code. Point sample documentation at the formal selectors. | Retire sample-only execution once all samples replay through the shared entry. Preserve historical evidence. Report every unresolved comparison. |

### Comparison for each replacement

1. In the existing DevLoop handoff, record each original selector, caller,
   endpoint, owner and proposed replacement. Choose retain, extract, combine,
   replace or retire. Mark blocked comparisons explicitly. Count independent
   scenarios separately from files, steps and fixtures.
2. Capture the original run before editing. If the old command has drifted,
   use the last compatible revision and record the difference. An unavailable
   baseline blocks deletion.
3. Run the smallest complete replacement with equivalent inputs, platform,
   build, topology and timing bounds. Compare positive and forbidden outcomes,
   native artifacts, failure propagation and cleanup. Keep the first failure.
   Require two fresh runs for changed multi-device workflows.
4. Switch every caller and delete the superseded path in the same batch once
   parity is proven. Have the verifier replay from the candidate using only
   checked-in instructions. If parity fails, restore the working path and
   keep the batch open.
5. Update the owning catalog and report remaining blockers, controller count,
   duplicated operations, setup and execution time, intermittent failures and
   cleanup failures. Expand coverage only after the workflow is consolidated.

### Twohost comparison workload

Use the original macOS and Windows roles. In each direction send text at
1 B, 1 KiB, 64 KiB and 1 MiB, square PNGs at 16, 256 and 1024 pixels per
side, and files at 0 B, 1 KiB, 1 MiB, 16 MiB and 100 MiB. Three repetitions
per cell give 72 transfers. Require a fresh history item and matching export
digest for each transfer. Keep fixture upload and connection setup outside
the timed interval. Check the additional M5 behaviors separately.

## M0 handoff

**Accepted for the passing samples on 2026-12-19.** The candidate is `0fe4f1bc0794553deccc226f60cabd14d6529def`
(tree `9626aaac4d48317d235369fefa691609a7f759b4`). **15 of 20** automated
selectors passed across 21 successful attempts. Five are NOT_RUN.
Physical case 03 is separate. The maintainer approved entry to M1.
Keep the five NOT_RUN selectors and case 03 open. The following results
describe the original revision. Keep all original callers and selectors.

### Replay and evidence

The following command belongs to the pinned M0 revision only.

Start from a clean checkout of the candidate. Follow the
[sample prerequisites](../../e2e/samples/README.md) and
[resource procedure](../guidelines/devloop.md#execution-resources).
Run from the repository root with Python 3.11 or later. Set `sample` to an
automated selector in the first column. Use fresh state for each attempt.

```sh
set -eu
test "$(git rev-parse HEAD)" = 0fe4f1bc0794553deccc226f60cabd14d6529def
test -z "$(git status --porcelain)"
python3 -B e2e/samples/run.py "$sample"
```

For a restricted row, first verify the named lab, grants and locks. Only then
append `--lab-ready`. For Web, set `UC_WEBSITE` to a clean local checkout of
`UniClipboard/uc-website` at `a4def237bc718badbb4b46b549d3334e9a204687`.
Use Bun 1.4.2 and the checked-in Tailcat build `83921d71`. Use synthetic
content only. Do not run the physical incident through the launcher.

The original suite owns each check below (REUSE). Retain each selector.
A proposed extraction or replacement in the caller table requires its own
comparison. Times are launcher seconds in run order, including builds.
Different hosts and caches prevent a performance comparison. Each passing
attempt had a clean tree, the same launcher digest, the required child or
receipt and `scratch_removed=true`. Keep `result.json` and the native records
together. All 18 entries in the native checksum files matched. Two macOS
arm64 hosts used Go 1.27.4. Commands ran serially on each host. Web and the
first archive build overlapped work on the other host. A fresh serial archive
replay passed after that work ended. The first local reservation was
unavailable and ran no test.
No independent Gate 3 or hosted CI run is claimed. The launcher records
test identity for every row. Keep binary digests where the owner supplies
them. A Go case name alone cannot identify the temporary executable.

| Sample | Owner and native selector | Endpoint and forbidden outcome | Result and evidence |
|---|---|---|---|
| engine | Engine · `TestClipboardEchoE2E/verified-image-write` | Synthetic peers. Four marked variants, including the 3.1 s delayed input, produce four audit blocks with no extra send or history. Changed content is admitted. | PASS 27.544 / 8.839 · parent and child |
| pasteboard | Native board · `TestNativeImageEchoE2E` | Private named macOS board. Four marked writes preserve history. Five independent writes must be observed within 8 s each. | PASS 7.420 · native readback, no system board claim |
| cli | CLI · `TestCLI/content-formats` | E1 alpha → beta directory boards. Require both text and HTML bytes within the 40 s board waits. | PASS 39.741 / 28.008 · script manifests |
| cli | Same script | PNG bytes and image origin survive delivery. Reject transcoding. | PASS both · same child |
| cli | Same script | The 300000-byte file arrives intact with the expected history type and origin. | PASS both · same child |
| headless | Headless · `TestProductionMigrationTags` | E1 legacy fixture → service. Tag associations survive retry and restart without cross-tag contamination. Four-minute context. | PASS 43.022 · 10 checks, source unchanged, profiles removed |
| plugin | Action content · `TestContentProcessE2E` | E1 text, image and files precede `early-close-and-cancel-preserve-process`. Cancellation after admission must preserve PID and audit lineage within the 45 s parent context. | PASS 5.094 · four children and audit receipt |
| bindings | Mobile bindings · `go -C bindings run ./e2e/local-commit` | E1 writer → reader. Four items reopen with identical PNG and file bytes, no send and no duplicate on retry. | PASS 8.489 · process result |
| network | Sync path · `TestTailcatReconnectAfterListenerRestart` | Local DERP only. Reject a dial through the 2 s outage. Preserve client identity on redial and listener restart. | PASS 14.625 / 12.822 · exact Go case |
| relay | Sync path · `TestTailcatSameRelayPeerIsolation` | Two listeners on one relay. A push reaches the first tunnel within 2 s while the second remains open. | PASS 20.304 / 20.342 · exact Go case |
| trace | Trace cloud · `--local` | E1 production commands → local TLS receiver. Four commands yield three correlated root/child pairs. Reject private canaries. | PASS 64.065 · six decoded spans, service reaped, workspace removed |
| desktop-view | Desktop · `sidebar-collapse` | Software view. Closing, reopening and reversal preserve geometry. No native window claim. | PASS 42.064 · 12 geometry samples and one 1100 × 720 PNG |
| desktop-process | Desktop · `audit-management` | E1 private service. Cancel preserves the trace. Confirm clears it. The receipt and retention survive restart. | PASS 56.980 · three scenario checks and cleanup |
| packaging | Package CI · `package_scope.py` | Temporary Git previews. Exclude irrelevant paths and include all four expected mixed targets. Reject stale reports. | PASS 5.013 · fresh `package-scope.json` |
| archive | Desktop package · `test_package.py` | Build an unsigned native archive. Verify packaged CLI bytes and reject modified and extra files. No installation. | PASS 44.891 / 42.226 · 20 checks, archive digest and workspace cleanup |
| release | Release · `PrepareReleaseScriptTests.test_changelog_init_render_validate_and_parse_branch` | Temporary Git fixture. Require exactly one completed changelog lifecycle. No publication. | PASS 1.307 · one selected check |
| web | Web interop · `TestBrowserInterop/page-to-unic` | Bun modules → CLI over the public network. Require text, identical 64 KiB file and one external history item without device attribution. | PASS twice · 6194 / 7634 ms in direction receipts |
| web | Web interop · `TestBrowserInterop/unic-to-page` | CLI → Bun modules. Require one matching text item and sender delivery. Link discovery bounded at 60 s. No browser UI claim. | PASS twice · 11467 / 12527 ms, whole runs 29.923 / 30.559 s |
| desktop-native | Desktop · `desktop-native-processes` | E3 native windows. Require distinct roles, panel copy to a private board, GUI exit, retained history on reopen and continuous recording. | NOT_RUN · no dedicated interactive desktop confirmed |
| mobile | Expo · `--suite shell --flow search` | E3 demo simulator. Require one result, an empty state and restoration after close, with three screenshots. | NOT_RUN · no dedicated simulator and verified demo build |
| real | Real sync · `pairwise` | E2 A → B. Require one matching 96-byte text delivery within 60 s across distinct machines. | NOT_RUN 0/2 · no authorized two-host inventory |
| real | Real sync · `pairwise` | E2 B → A. Reject duplicate delivery or a mismatched export. | NOT_RUN 0/2 · same missing inventory |
| ios-pair | Real iOS · `hybrid_commit_tail` | E4 dedicated simulators. Require one matching PNG before the authenticated receipt and no Relay transfer requests. | NOT_RUN 0/2 · missing simulator lab and verified paced build |
| paint | Cross-app · `--pairs ios --paint-formats png` | E4 iOS → Windows. Require one delivery within 45 s, identical export and a single history delta after the 5 s duplicate window. | NOT_RUN 0/2 · no reserved Windows VM and isolated simulator pair |
| paint | Same selector | Paste through Paint, save the file and compare dimensions and RGBA digest. A history export alone cannot pass. | NOT_RUN 0/2 · same missing pair and fixtures |
| Physical 03 | [Image echo](../../e2e/image-echo/README.md) · supervised | E5 original iPhone → Windows PC. Browse Quick Panel three times without copying, reopen iOS history and observe at 0, 3, 12, 30 and 60 s. Require one item per device and zero return sends. | NOT_RUN · original pair and supervision unavailable |

### Runner failure evidence

The process probes ran in disposable copies. The launcher was unchanged.
The synthetic child checks exercise verdict handling. For permission checks,
omit `--lab-ready` twice per restricted selector. First unset the inputs.
Then set every required key to a nonempty placeholder in a disposable
environment with only Git on PATH. Expect no scratch directory, no driver
and an empty missing-key list on the second run. The first isolated PATH
also prevented Git from starting (exit 127). Restoring the Git wrapper's
dependencies for the two read-only Git calls allowed all six checks to run.
For the separate real worker
checks, replay [TestHarnessProcesses](../../e2e/real/README.md#harness-process-acceptance).

| Input | Required result | Observation |
|---|---|---|
| Omit the argument | Reject before dispatch | PASS · exit 2, no receipt |
| CLI child exits 0 with no selected events | Reject an empty selection | PASS · FAIL, exit 1 |
| CLI child skips `TestCLI/content-formats` and passes its parent | Keep the claim open | PASS · NOT_RUN, exit 2 |
| A no-op package child leaves an old, structurally valid scope report | Refuse stale evidence | PASS · FAIL, exit 1 |
| A passing migration child reports `temporary_profiles_removed=false` | Reject failed cleanup | PASS · FAIL, exit 1 |
| CLI child prints both pass events then exits 23 | Propagate failure | PASS · FAIL, exit 1 |
| `desktop-native` without lab confirmation | Stop before desktop control or recording | PASS · NOT_RUN twice, exit 2 |
| `mobile` without lab confirmation | Stop before simulator control | PASS · NOT_RUN twice, exit 2 |
| `web` without lab confirmation | Stop before network access | PASS · NOT_RUN twice, exit 2 |
| `real` without lab confirmation | Stop before contacting either host | PASS · NOT_RUN twice, exit 2 |
| `ios-pair` without lab confirmation | Stop before simulator setup | PASS · NOT_RUN twice, exit 2 |
| `paint` without lab confirmation | Stop before interacting with either endpoint | PASS · NOT_RUN twice, exit 2 |
| Successful Real doctor | Remove private output and retain the public receipt | PASS · local process check only |
| Real doctor with explicit retention | Keep the requested private profiles and snapshot | PASS · local process check only |
| Real worker reaches its one-second receive timeout | Observe the deadline and reject the receive | PASS · 1002 ms in `TestHarnessProcesses` |
| End the Real control stream | Release the owned PID, profile and socket | PASS · local process check only |
| Use two aliases for the same machine | Reject the topology and clean up on failure | PASS · duplicate identity rejected, cleanup checked |
| Failed Real doctor with explicit retention | Retain the requested failure evidence | PASS · local process check only |
| Expand a four-node Real plan | List six pairs and twelve directions without execution | PASS · no multi-host transfer claimed |
| `sync-observability-e2e` | Propagate exit 23 after all three pass lines | **FAIL** · exit 0 |
| `sync-path-e2e` | Stop on the first failing pipeline | **FAIL** · both children ran, exit 0 |
| `logs-export-e2e` | Propagate exit 23 after the export pass line | **FAIL** · exit 0 |
| `service-lifecycle-e2e` | Propagate exit 23 after the lifecycle pass line | **FAIL** · exit 0 |
| `service-lifecycle-bench` | Propagate exit 23 after the resource pass line | **FAIL** · exit 0 |
| `web-interop-e2e` in a clean copy | Reach the intended child verdict | **FAIL** · missing `.cache/0022` caused a separate `tee` failure, exit 2 |
| `web-interop-e2e` with the log directory present | Propagate exit 23 after the interop pass line | **FAIL** · exit 0 |
| `transfer-e2e` | Propagate exit 23 after the parent pass line | **FAIL** · exit 0 |

The [Make recipes](../../Makefile) check output with `rg` after a pipeline.
The shell returns the status of `tee`. A preceding successful test line can
therefore hide a later nonzero Go exit. For each recipe the fixture returned
0 for builds and printed the pass lines matched by its `rg` commands before
exiting 23 from `go test`. No live Web transfer was used for these controls.

Reproduce the hidden Go exit offline from the candidate root. Use a new
directory, the original Makefile and a disposable command on PATH. This
example selects only the transfer recipe. A zero Make exit reproduces the bug.

```sh
(
  set -eu
  probe=$(mktemp -d)
  trap 'rm -rf "$probe"' EXIT
  cp Makefile "$probe/"
  cd "$probe"
  printf '%s\n' '#!/bin/sh' 'echo "--- PASS: TestCLI (0.01s)"' 'exit 23' > go
  chmod 700 go
  PATH="$PWD:$PATH" make transfer-e2e
)
```

### Caller inventory and comparison decisions

Counts describe the pinned catalogs. Reference hits include selectors, trigger
filters and replay instructions. Only an executed selector supplies evidence.
The sample launcher has 14 isolated and six restricted choices. No selector
was switched. All replacement comparisons are pending.

| Owner and original selection | Callers and boundaries | Decision for the migration |
|---|---|---|
| [CLI](../../e2e/cli/CASES.md) · 52 testscript selectors | `UNIC_E2E=1` and `TestCLI/<stem>`. The Make transfer target selects three stems. [PR checks](../../.github/workflows/pr-checks.yml) select a separate plugin test. [Lifecycle benchmarks](../../tools/bench/internal/servicebench/service.go) call `TestServiceLifecycleResources`. | Retain testscript. Align selection and reporting in M6. Keep explicit opt-ins, private profiles and child checks. |
| [Desktop](../../app/desktop/e2e/CASES.md) · 109 selectors | 44 view, 31 process and 34 native. [Runner](../../app/desktop/e2e/run.py) has 11 smoke defaults. Make forwards suite, include list, case, shard and guest inputs. PR smoke, [nightly shards](../../.github/workflows/desktop-e2e-nightly.yml) and [native acceptance](../../.github/workflows/native-desktop-acceptance.yml) select different sets. | Extract repeated operations in M6. Retain mode, guest eligibility, recording, input and timing obligations. |
| [Mobile](../../e2e/mobile/README.md) · [Expo](../../app/expo/e2e/run.mjs) | Seven suite names including the composite `native`. Only `shell`, `search` and `selection` are direct shell flows. [Expo CI](../../.github/workflows/check-expo.yml) checks flows, native suites, Android shell and local bindings. The package scripts select v1. | Retain setup order and native verification. Count the 40 Expo and eight cross-app flow modules separately from business scenarios. Keep [image intake](../../app/expo/e2e/README.md#original-image-clipboard-intake) with its platform controllers. |
| [Conflict](../../app/expo/e2e/conflict/run.py) · E2E-01–03 | Three selectable cases. E2E-02 can report PARTIAL. The controller leaves installed fixtures on the disposable device. | Extract shared flow, version and pairing operations in M2. Preserve the partial verdict and retention policy. |
| [Transfer UX](../../app/expo/e2e/transfer-ux/run.py) · TX-01–09 | Nine selectable cases. Both this controller and Conflict dynamically import the cross-app controller. Both also define process helpers and ticket handling. | Extract virtual-device checks and shared operations in M2. Retain fingerprint comparison, approval, checkpoint order and retry observations. |
| [Cross-app](../../e2e/mobile-to-desktop/README.md) · `--pairs`, `--paint-formats`, `--safari-formats`, `lan-paste` | One controller plus the two importers above. Baseline delivery has four mobile → Windows cases. Seven Paint formats, Safari paste and supervised physical LAN have separate consumer checks. | Combine identical single and batch assertions only after the original app endpoints pass. Keep format-specific checks and physical controls. |
| [Real](../../e2e/real/README.md) · ten sync scenario names and five iOS cases | Make `real-e2e` and `real-e2e-doctor`, direct plan/run, [iOS driver](../../e2e/ios-sync-latency/README.md), [sync.local and sync.devices](../../tools/bench/internal/servicebench/sync.go). The local benchmark cannot establish distinct hosts. | Retain Real. Reuse eligible lab fixtures in M3. Preserve machine and binary identity, timing and cleanup. |
| [Twohost](../../e2e/twohost/README.md) · `run.py`, `html.py`, `finish.py`, `summarize.py` | Historical production, HTML, recovery and report commands. No direct Twohost workflow or benchmark invocation found. | Replace execution only after M5. NOT_RUN for the 72 transfers and supplemental behaviors. Preserve historical readers and receipts. |
| Engine, native board, plugin and network | The full Go package sweep includes ungated cases. The macOS board and opt-in sync path have platform or environment requirements. Make `sync-path-e2e` also selects passive paths. | Retain native Go frameworks and explicit fixtures. |
| Headless, trace and Web | `headless-e2e` and [CLI CI](../../.github/workflows/build-cli.yml) use the headless suite. PR checks opt into migration separately. `traces-e2e` also runs CLI tracing. `web-interop-e2e` requires a website checkout. | Retain each process boundary. Repair Make failure propagation before relying on these wrappers. |
| Bindings, packaging and release | Expo CI runs the binding program. [Package CI](../../.github/workflows/package-acceptance.yml) calls both package scripts. [Release checks](../../.github/workflows/release-checks.yml) run the wider release module. | Retain each owner and its existing CI selectors. |

Desktop reported 25.006 s for the view case inside 41.930 s of suite time,
and 41.208 s for the process case inside 56.854 s. The remaining time includes
setup and cleanup. Other launchers do not consistently separate those phases.
No passing attempt reported a cleanup error. Unobserved cleanup and missing
lab runs remain open. These small samples do not estimate intermittency.

## M1 handoff

**Open.** The maintainer accepted the passing M0 rows and authorized M1.
The Make failure-propagation repair passed independent offline replay.
Both sync targets and the original directory race passed after repair.
See the [candidate replay](#m1-candidate-replay) for the separate pairing
failure. The [CLI process replay](#m1-process-replay) covers child exit
and manifest failures. Native mobile teardown and formal verification
remain outstanding.
No caller has switched and no path has been retired.

### Make pipelines

**EXTEND** the seven original Make runners. Reproduce from the repository
root with GNU Make, Bash, Git, ripgrep and shasum. Run
`bash e2e/make-pipelines.sh`, then run `shasum -a 256 -c SHA256SUMS`
from the directory it prints. The E1 control copies the Makefile into
temporary directories and runs the recipes with synthetic Go commands.
It uses the real log writer and injects exit 31 after a successful write.
No lab, production payload or benchmark measurement is involved.

| Original caller | Failure on `d85eac765` with prepared log directories | Candidate observation |
|---|---|---|
| `make sync-observability-e2e` | Make returned 0 after three pass lines and exit 23 | PASS · Make returned 2 |
| `make sync-path-e2e` first pipeline | The second test invocation ran | PASS · Make returned 2 after one invocation |
| `make sync-path-e2e` second pipeline | Make returned 0 | PASS · Make returned 2 after two invocations |
| `make logs-export-e2e` | Make returned 0 | PASS · Make returned 2 |
| `make service-lifecycle-e2e` | Make returned 0 | PASS · Make returned 2 |
| `make service-lifecycle-bench BASELINE_SRC=.` | Make returned 0 | PASS · Make returned 2 |
| `make web-interop-e2e UC_WEBSITE=.` inside the offline fixture | Make returned 0 | PASS · Make returned 2 and preserved the log |
| Web in a clean directory | The log writer failed before checking the verdict | PASS · creates the log directory and accepts both directions |
| `make transfer-e2e` | Make returned 0 | PASS · Make returned 2 |

All seven positive controls returned 0. Each target rejected empty output,
a skipped required test after a previous successful run and a failing log
writer. Both the terminal and the log retained the partial-success marker.
Passive paths, Web and CLI transfer now check their selected children as
well as the parent. Preserve the original suite receipts for endpoint claims.

### Process replay

The Make fault control passed all 36 checks at `fce12e7a1`. Independent
replay at `1a69d6117` identified two control gaps. At `b6f8d4323`, the
expanded checks exercise all 18 required Make pass lines individually and
both sync log writers. Independent replay passed all 48 checks and verified
51 checksum entries. Run each real target separately in a clean checkout.
Whole-target durations include builds. Individual case times come from
Go test. These are single observations. Retain the
first failure even when the wrapper now propagates it correctly.

| Original caller | Revision | Outcome |
|---|---|---|
| `make web-interop-e2e` | `fce12e7a1` | PASS in 31 s. Both directions ran with synthetic data and the M0 website revision. |
| `make transfer-e2e` | `fce12e7a1` | PASS in 41 s. All three scripts passed. |
| `make sync-path-e2e` direct | `fce12e7a1` | FAIL in 120.84 s. Submit returned a URL error at the fixture deadline. |
| `make sync-path-e2e` forced DERP | `fce12e7a1` | FAIL in 120.28 s. Receiver history did not satisfy the content check before timeout. |
| `make sync-path-e2e` reconnect and isolation | `fce12e7a1` | NOT_RUN through Make. The first pipeline failed and Make returned 2. |
| `TestTailcatReconnectAfterListenerRestart` | `b6f8d4323` | PASS in 8.51 s when invoked separately. |
| `TestTailcatSameRelayPeerIsolation` | `b6f8d4323` | PASS in 16.92 s in the same separate invocation. |
| `make logs-export-e2e` | `fce12e7a1` | PASS in 39 s. |
| `make sync-observability-e2e` connection logs | `fce12e7a1` | PASS in 7.41 s. |
| `make sync-observability-e2e` normal metrics | `fce12e7a1` | PASS in 28.66 s. |
| `make sync-observability-e2e` partial body | `fce12e7a1` | FAIL in 85.25 s waiting for 17 outgoing failed bytes. Make returned 2. The fault suite did not complete. |

To check the second pipeline independently, run its Go command from the
[Makefile](../../Makefile) with the same three environment settings.
These rows record the first failures. The [repair evidence](#m1-repair-evidence)
explains the observations and records the unchanged thresholds.

### Directory selection

**EXTEND** the [frozen runner](../../tools/directorye2e/run.py). Use a new
output directory per row. Run `python3 tools/directorye2e/run.py --output DIR
--run SELECTOR`. Keep `UNIC_LAN_E2E` unset. Check each `SHA256SUMS`.
Go owns script discovery. The default batch excludes the separate opt-in
LAN case and records the omission.

| Selector | Original observation | Candidate at `16b8050b2` |
|---|---|---|
| `^TestCLI$/^directory-no-such-case$` | `d85eac765` returned 0 with only parent and package passes | FAIL, exit 1 in 24.309 s |
| `^TestCLI$/^directory-lan-direct$` | `fce12e7a1` returned 0 after SKIP | NOT_RUN, exit 2 in 21.428 s |
| `^TestCLI$/^directory-cli-export$` | `d85eac765` passed in 47.791 s | PASS, exit 0 in 72.135 s |
| `sh DIR/replay.sh NEW_DIR` from the export run | Previous replay dropped the selector | PASS, same script and build inputs in 71.773 s |

All four focused candidate receipts report unchanged frozen source and successful
private cleanup. Hosts differed between the original export and candidate.
Compare verdicts only. No performance or native clipboard claim follows.

Run the default batch without `--run`. At `1a69d6117` it returned 1 in
289.699 s. Frozen source and private cleanup checks passed. All 15 checksum
entries verified. The [earlier CLI comparison](0067-engine-refactoring.md)
also records this script failing. See [repair evidence](#m1-repair-evidence) for the cause.

| Default batch claim | Observation |
|---|---|
| Isolated scripts | 19 of 20 passed. |
| [Receive race](../../e2e/cli/testdata/directory-receive-race.txtar) | FAIL at line 21 waiting for the receiver apply gate. The later copy-precedence assertion was not reached. |
| LAN delivery | NOT_RUN. No LAN opt-in was supplied. |

### Service lifecycle

**EXTEND** the [CLI lifecycle runner](../../e2e/cli/lifecycle_e2e_test.go)
and the [headless process fixture](../../e2e/headless/headless_test.go).
Use fresh isolated profiles. Keep native clipboard activation disabled.
Use `make service-lifecycle-e2e` and `make headless-e2e` for complete
acceptance. Check `.cache/0021/acceptance/SHA256SUMS` in its own directory
before any benchmark adds a receipt.

| Claim | First observation | Candidate evidence |
|---|---|---|
| C02 matches the human and JSON command catalogs | `d85eac765` failed. At `fce12e7a1` the machine catalog listed Cloud and top-level help omitted it. | Restore the existing Cloud command in grouped help. Keep both catalog assertions. |
| C20 rejects clipboard operations without an adapter | The first driver injected a directory clipboard. Removing that override passed C20 on `fce12e7a1`. | The case now explicitly clears the mock adapter. |
| C27 holds an invitation until interruption | The original test expected obsolete wording. | Require the notice and invitation to announce the same expiry, keep both processes alive and confirm shutdown after SIGINT. Preserve the persistent-owner check. |
| C03 rejects an inaccessible transition lock | `fce12e7a1` recorded successful acquisition with a directory in place of the lock file. | `1323ca919` failed C03 and the parent. No successful lock receipt was emitted. |
| Filtered lifecycle claims cannot pass | The C03-only run on `fce12e7a1` claimed all 30 requirements passed. | The same control on `1323ca919` recorded one failure and 37 NOT_RUN, including the eight deliberate omissions. |
| Full lifecycle suite | The first run on `d85eac765` failed C02, C20 and C27. | PASS on `1e748b1a1` in 171 s. All 30 requirements passed. Eight remain explicitly NOT_RUN in this suite. |
| Cleanup after CLI use | The previous lock probe accepted open failures. | Ten receipts confirm process exit, socket removal and lock reacquisition. All nine lifecycle checksum entries verified. |
| `make service-lifecycle-bench BASELINE_SRC=DIR` | Use a clean checkout of `d85eac765` for DIR. | PASS on `1e748b1a1` in 22 s, same toolchain, production builds. Both warm medians were 10 ms. Candidate cold median was 64 ms. Sixteen concurrent calls took 788 ms with at most one daemon observed. |

The benchmark exercised 30 additional cold calls and checked process,
socket and log residue. It measures only the candidate cold path. Its legacy
baseline cold-status label is not an observation about this baseline.
The CLI help change matched five benchmark selectors. The lifecycle check
covers command startup and teardown. Idle, image, memory and local sync
benchmarks were not run. No performance improvement is claimed.

### Headless shutdown

**EXTEND** the production Headless runner in `TestProductionHeadless`.
Keep the existing CLI, daemon, plugin, directory clipboard and adapter
crash scenarios. Reuse the local service generation and stop APIs.
Require the matching daemon to exit within five seconds. Inspect its
private plugin staging area before removing the fixture, including after
a failed assertion. Preserve the native manifest and the first failure.

| Claim | Baseline | Required result |
|---|---|---|
| Successful restart and teardown | Independent replay at `086385a3a` returned 0 from Make but left two Text Tools executables totaling 10,256,836 bytes. Both SHA-256 values matched the native manifest. | No staged copies after either restart or final shutdown. |
| Pre-PR source | At `9a2e3b623` the focused production case passed 24 checks and left the same number of copies and bytes. | Keep all 24 checks and fail the runner on residue. |
| Failure during the scenario | A separate host at `9a2e3b623` failed at pairing and retained one matching staged copy. Pairing on that host remains unresolved. | Clean up after early failure without losing the scenario error. |

The old runner killed the daemon while its Text Tools process was
active. The plugin driver removes the verified executable after waiting
for that process. Killing the daemon prevented that cleanup. Use
`Service` and `StopService` for the observed process and generation.
Keep the forced stop for adapter crashes and failed daemon shutdown.

Use a clean checkout with a fresh private `TMPDIR`. Run
`make headless-e2e`. For a focused comparison run
`UNIC_HEADLESS_E2E=1 UNIC_HEADLESS_ARTIFACTS="$OUT" go test -race
./e2e/headless -count=1 -v -run '^TestProductionHeadless$'` with a
fresh absolute output directory. For Make, use
`OUT="$PWD/.cache/0015-acceptance"`. Inspect the 24 checks in
`$OUT/manifest.json`. Require four true `daemon_cleanup` entries for
`node-0`, `node-1`, `text-tools-enabled` and `restart`. Observe
the Text Tools child during execution. Verify that no child or
`unic-plugin-*` staging directory remains under the private temporary
root after exit. For the original run compare each residual executable
with `binary_sha256["example.texttools"]` before isolating the files.

For each control, use a fresh Go test overlay of
[`headless_test.go`](../../e2e/headless/headless_test.go) and add
`-overlay "$OVERLAY"` to the focused command. Leave the tracked source
and the five-second stop deadline unchanged. Check exit 1, the native
`failed` verdict, the diagnostic and absence of staged copies after
fixture cleanup.

| Control | Injection | Expected observation |
|---|---|---|
| Early failure | Call `t.Fatal` immediately before `a.ExportTicket(ctx)`, after the Text Tools action. | The original failure survives. All three started generations clean up. |
| Shutdown deadline | Also delay `close(p.done)` by six seconds only for `text-tools-enabled.log`. | Both failures survive. Only `text-tools-enabled` reports false. |
| Wrong process | With the early failure, replace the observed PID with -1 only for `text-tools-enabled.log` before the PID check. | Reject the mismatch before requesting service shutdown. Reap the owned process. |
| Staging residue | Without an early failure create an empty `unic-plugin-residue` directory in the `restart` temporary root immediately before `p.shutdown`. | All 24 checks finish. Only `restart` reports false. |

| Claim | Original at `1323ca919` | Candidate at `1a69d6117` |
|---|---|---|
| Delayed adapter exit confirmation | The reconnect case passed after a six-second delay exceeded its five-second stop budget. | FAIL, exit 1. Retain the handle for cleanup. |
| Production external API | PASS | PASS in 34.91 s |
| Production headless operations | PASS | PASS in 58.36 s |
| Production reconnect catch-up | PASS | PASS in 46.99 s |
| Production sync compatibility | PASS | PASS in 70.21 s |

The full headless target took 208 s before the change and 215 s afterwards.
All four manifest digests verified on both runs. Opt-in migration and update
scenarios remain NOT_RUN in this comparison. The adapter subprocess helper
is a fixture.

To reproduce the two negative process controls, use Go test overlays in
disposable checkouts. Preserve the original tracked files and run each
control separately from a clean acceptance attempt.

1. Build the lifecycle binaries with the recipe's race and fixture flags.
   In C03 immediately before `assertStopped`, replace only that temporary
   lab's `service-transition.lock` file with an empty directory. Use
   `-run '^TestServiceLifecycle$/^C03$'` and a fresh artifact directory.
   Check the child failure and the cleanup receipt separately from the
   incomplete suite verdict.
2. In the headless process waiter, delay `close(p.done)` for six seconds
   after the fixture adapter exits. Restrict the delay to the child with
   argument `-test.run=^TestAdapterProcess$`. Run the headless recipe's
   environment and race flags with `-run '^TestProductionReconnectCatchup$'`.
   Expect a shutdown failure. Do not change the five-second stop budget.

### Mobile teardown

**EXTEND** the [cross-app controller](../../e2e/mobile-to-desktop/run.py).
All original delivery selectors, VM operations and approval steps remain.
The offline controls below exercise the cleanup block with synthetic
operation results in a temporary copy and a private local child. They do
not exercise pairing, platform drivers or application delivery. The device
checks remain mandatory in a real run.

| Claim | Original at `1323ca919` | Offline at `1a69d6117` |
|---|---|---|
| Successful cleanup | Exit 0 | Exit 0 |
| Explicit private retention | Exit 0 | Exit 0 with no removal claim |
| Shell uninstall returns false | Exit 0 | Exit 1 and failed uninstall recorded |
| Shell uninstall times out | Exit 1 with no uninstall result | Exit 1 with failed uninstall recorded |
| Launch fails after shell installation | No uninstall observation | Exit 1 and uninstall attempted |
| Launch and uninstall both fail | Only launch error retained | Original failure retained and uninstall failure recorded |
| Windows stop fails | Exit 1 | Exit 1 and uninstall attempted |
| iOS fixture uninstall fails | Exit 1 | Exit 1 |
| Private staging remains | Exit 0 | Exit 1 |
| Relay ignores termination | Recorded success before reaping | Exit 1, timeout recorded and child reaped after kill |

The first control wrote its own process log into the checksum directory.
The final print changed that file after sealing. Moving capture outside the
output directory preserved all ten verdicts and all checksums verified.
The integration with current main retains its platform-specific app IDs.

| Remaining claim | Evidence |
|---|---|
| Missing lab permission | At `1a69d6117` all five restricted sample commands without `--lab-ready` returned 2 with NOT_RUN before test actions. |
| Mobile teardown on dedicated devices | NOT_RUN. Require two independent fresh runs with authorized simulators or emulators and a Windows guest. Inspect each uninstall, Windows stop, relay exit and private staging result. |
| Supervised physical case 03 | NOT_RUN. The supervised pair remains unavailable. |
| Independent candidate verification | See the [independent results](#m1-candidate-replay). Formal DevLoop Gate 3 remains blocked. |

### M1 failure investigation

Start from `61b13fba6`. Keep the original failures above and use a new
checkout and private output for each attempt. The three repairs and the pairing control use E1 fixtures.
No system clipboard, external collector or physical device is required.

| Action and forbidden outcome | Roles and disposition | Replay from the repository root |
|---|---|---|
| Copy text while a received tree waits for its final read. Reject an older tree and leaked staging. | REUSE the CLI script with a managed receiver and two directory boards. | `python3 tools/directorye2e/run.py --output DIR --run '^TestCLI$/^directory-receive-race$'` and the same command without `--run` in a fresh directory. |
| Interrupt a clip after 17 payload bytes. Require 17 failed bytes on each side and no remote application. | EXTEND the existing partial-write fixture and audit both session counters. | `make sync-observability-e2e` and `TestSendFaults` with the same binaries. |
| Deliver over each passive route. Require known and unknown samples, forbid direct traffic under forced DERP and prove delivery after relay shutdown in direct mode. | EXTEND the current two-service workload and retain its production transport, polling deadlines and local OTLP sink. | `make sync-path-e2e`, including reconnect and isolation. |
| Diagnose a nonzero pairing command before directory capture. Reject a successful verdict and disclosure of pairing arguments or output. | EXTEND the existing CLI pair command for the same two isolated nodes. Retain negative approvals and fingerprint checks. | Run the directory selector above with `directory-source-metadata`. For the failure control in a disposable checkout, replace only the `device addr` argument pair in `node.unic` with `device test-only-invalid-verb`. Inspect line 17 in the receipt. |

### M1 repair evidence

Keep the original run logs and digests above. Each reproduction used a new
private output directory. The diagnostic build at `61b13fba6` added only
elapsed times, delivery counts and finite OTLP labels and values to the test output.
It used unchanged services and the original deadlines.

| Claim | Original evidence | Repair and observation |
|---|---|---|
| Managed tree application | The focused run on `61b13fba6` failed at the same wait on line 21 after 44.78 s of script execution. The default receive destination supplies host references. It bypasses the temporary view that arms the read gate. | Select the existing `managed-cache` receiver for this lease scenario. At `3ce973d1d` the script passed in 37.18 s. Both boards retained the newer text. The tree stayed absent and staging was released after dismissal. The frozen input and cleanup checks passed. |
| Failed send | The framed socket wrote 17 bytes including the four-byte length. The writer returned on error before accounting for the accepted payload. The outgoing failed counter was 0. | Exclude framing and account for the write result before returning its error. The injector now cuts the stream after 17 payload bytes. Outgoing failed bytes equalled 17 on `3ce973d1d`. |
| Failed receive | The receiver observed only 13 payload bytes. | Incoming failed bytes equalled 17. The receiver reported zero remote applications. The partial-body case passed in 0.63 s. |
| Failure reporting | The partial-body timeout prevented completion of the fault suite. | On `3ce973d1d` all three Make parents passed, including all four fault scenarios. `TestSendFaults` preserved the local commit, reported failure and returned CLI exit 4. Eight service cleanup records passed and 124 checksum entries verified. |
| Active paths | With traffic every two seconds, both services reported only direct in direct mode and only DERP in forced mode. Each direction exported six samples in its first batch. The client now exposes passive status. | The real client and server must each export a positive count for the selected path. The workload spans the ten-second sampling interval and then leaves the connection idle. |
| Idle path | Continuous delivery kept LastWrite fresh. No unknown series appeared. At the 120 s deadline, either submission or the next receiver history check could fail. | Require a positive outgoing unknown sample after traffic stops. Observe the ordinary export and verify a fresh delivery after the quiet interval. Keep the 120 s fixture deadline, explicit approvals and all content checks. |
| Plugin cancellation | [PR race job](https://github.com/UniClipboard/UniClipboard/actions/runs/50457695487/job/155690046576) failed in `TestContentProcessE2E/text` at the post-cancel marker check. A diagnostic overlay on `3ce973d1d` delayed the helper's write by 100 ms after file creation and reproduced that failure. | At `f14f5ffa1` wait for the complete action name before cancellation. Both the same delay control and the unmodified action suite passed with the original 45 s parent deadline. The post-cancel marker, process reuse and audit checks remain. |

To replay the adjacent send failure, run the following after the observability
target in the same checkout. Give each execution a fresh output directory.

```sh
TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_BIN="$PWD/.cache/0020/bin" \
  UNIC_E2E_ARTIFACTS="$PWD/.cache/0020/send-fault-replay" \
  go test -race -count=1 -v ./e2e/cli -run '^TestSendFaults$'
```

For the plugin control, use a Go test overlay of
[`action_test.go`](../../e2e/actioncontent/action_test.go). In the helper's
`mark` function, only for `waitcancel`, create the empty admission file
with mode 0600 and wait 100 ms before the existing write. Run
`go test -race -overlay "$OVERLAY" -count=1 -v ./e2e/actioncontent -run '^TestContentProcessE2E$'`.
Run `go test -race -count=1 ./e2e/actioncontent` without the overlay as well.

### M1 candidate replay

Use the commands in [M1 failure investigation](#m1-failure-investigation).
Run the default directory batch in a fresh directory with `UNIC_LAN_E2E`
unset. Retain each receipt separately. Each row below is a process check.
No row proves native clipboard behavior or a distinct-device topology.

| Claim | Revision | Result |
|---|---|---|
| Direct path | `6407e936d` | PASS in 62.26 s. The receiver reported six direct samples. The sender reported five direct samples and one unknown. History matched after the idle interval and again after shutdown of the only relay. |
| Forced DERP | `6407e936d` | PASS in 61.14 s. The receiver reported six DERP samples. The sender reported five DERP samples and one unknown. Neither service reported direct. History matched after the idle interval. |
| Path evidence | `6407e936d` | PASS. Verified each manifest, service digest, checksum list and decoded OTLP series. Transport versions come from the service build information. |
| Listener restart | `6407e936d` | PASS in 8.36 s through the second Make pipeline. |
| Relay isolation | `6407e936d` | PASS in 16.75 s through the same pipeline. |
| Default batch receive race | `f14f5ffa1` | PASS in 37.94 s. This claim also passed in the focused replay. |
| Default batch pairing | `f14f5ffa1` | FAIL in [directory-source-metadata](../../e2e/cli/testdata/directory-source-metadata.txtar) at line 17 after 15.20 s. The pair command returned exit 1 before the first capture. The receipt cannot identify the failing CLI operation. No provenance assertion ran. |
| Default batch result | `f14f5ffa1` | FAIL. 19 of 20 scripts passed in 296.937 s. Frozen input and private cleanup passed. All 14 checksum entries verified. |
| Source metadata | `6407e936d` | PASS in 48.15 s. The receiver retained the icon and source identifier after restart. The next automatic transfer had a new source and no stale icon. The final copy restored the icon. |
| Default batch replay | `6407e936d` | PASS. All 20 scripts ran in 292.724 s. The receive race passed in 37.26 s. The selected cases and the two binary digests matched the preceding batch. Frozen inputs and private cleanup passed. All 15 checksum entries verified. This does not resolve the earlier pairing failure. |
| Pairing evidence control | `610cfe6db` | The invalid-verb control above returned CLI exit 2 at the same line. The receipt omitted the operation. This reproduces the evidence gap only. The original exit was 1. |
| Pairing evidence after repair | `9d3e5f59e` | PASS. The same control produced `pair alpha address: exit status 2` at line 17. The runner failed with exit 1. The receipt omitted the invalid argument and CLI output. The original pairing cause remains unconfirmed. |
| Default batch after pairing diagnostics | `9d3e5f59e` | PASS. All 20 scripts ran in 287.256 s with the same binary digests. The receive race passed in 37.37 s. Source metadata passed in 52.77 s. Frozen input and private cleanup passed. All 15 checksum entries matched. |
| Directory LAN opt-in | All three default batches | NOT_RUN. Each receipt lists the separate opt-in case. It is outside the 20 selected scripts. |
| Race checks | `6407e936d` | PASS for wire, session, unicd, CLI and syncpath. The tagged unicd package passed separately. The untagged Go package check does not exercise opt-in E2E cases. |
| Local 1 KiB text, node 1 to node 2 | `61b13fba6` → `6407e936d` | Median time to verification was 281.29 ms and 265.73 ms respectively. |
| Local 1 KiB text, node 2 to node 1 | Same comparison | Median time to verification was 271.86 ms and 252.07 ms respectively. |
| Independent Make controls | `6407e936d` | PASS. All 48 controls and 51 checksum entries verified. |
| Independent plugin cancellation | `6407e936d` | PASS. The action suite passed under the race detector. |
| Independent direct replay | `6407e936d` | PASS in 62.09 s. Delivery succeeded after the only relay stopped. |
| Independent forced DERP replay | `6407e936d` | PASS in 61.01 s. No direct sample appeared. |
| Independent reconnect | `6407e936d` | PASS in 8.33 s. |
| Independent relay isolation | `6407e936d` | PASS in 16.59 s. |
| Independent observability replay | `6407e936d` | PASS. All three Make parents passed, including the partial-body case in 0.29 s. |
| Independent directory replay | `6407e936d` | PASS. The receive race passed in 37.37 s. The focused run took 54.583 s including setup and cleanup. |
| Independent cleanup | `6407e936d` | PASS. Each of the three runs left zero new private directories and zero test services. All 87 entries of the independent checksum list matched. |
| Independent source metadata | `9d3e5f59e` | PASS. The isolated selection completed in 61.603 s with private cleanup. |
| Independent pairing evidence control | `9d3e5f59e` | PASS. The controlled child exited 2 and the runner exited 1. The receipt named the address step without the supplied argument. Neither replay left new private directories. All 21 checksum entries matched. |

Run `./bench compare sync.local --base 61b13fba6 --candidate 6407e936d --output DIR --json`.
Both revisions used a single host, one warmup and three measured rounds.
All 62 checksum entries matched. The tool returned `unassessed`. The small
sample does not establish a performance change. Format selection, idle
memory, image workloads and startup were outside this payload-write comparison.

Keep the original selectors and all three mobile controllers. No caller
switched. No duplicate operation was retired. The five restricted samples
and supervised physical case 03 remain NOT_RUN. Formal DevLoop Gate 3
requires a registered issue and an eligible independent verifier. PR
[#3356](https://github.com/UniClipboard/UniClipboard/pull/3356) has no
confirmed issue binding. Keep M1 open and defer M2.

### M1 independent review follow-up

The independent runs above passed. Review found four gaps in the checks.
Keep the original runs as evidence for the original predicates only.
Use the same E1 runners and fresh directories for the checks below.

| Owner and disposition | Missing observation | Replay and forbidden outcome |
|---|---|---|
| Passive paths · EXTEND | One cumulative batch could include an early unknown sample. Shutdown could publish a late direct sample. | Run `make sync-path-e2e`. Require active traffic through the first export, a later increase in outgoing unknown samples and no forced direct sample through shutdown. |
| CLI transfer · EXTEND | Failed bytes alone do not exclude a second success. | Run `make sync-observability-e2e` and `TestSendFaults`. Reject a successful transfer or receiver clipboard change before the next intentional submission. |
| CLI directory · EXTEND | The fixture can block a read after the write. | Run the receive race. Reject files already on the held clipboard and require a deferred directory before dismissal. |
| CLI pairing · EXTEND | The generic online wait can print device details. | Run the metadata case and the failure control. Reject failed list commands and require safe diagnostics on a missing online peer. |

In the first follow-up replay, each daemon exported both directions under
forced DERP. Keep each cumulative stream separate in the local collector.
Require known samples from both peers before going idle. Compare the sum
of their latest outgoing unknown counts through shutdown.

### M1 verification after review

Use the four selectors above. Check the normal pairing flow and repeat
the metadata selector in two disposable copies. In `pairOutput` only on
the second fixture node at the online step, first substitute the invalid
device verb used in the earlier control. In the other copy return a fixed
nonmatching list after the successful CLI call. Keep the first peer online
and the original 40 s deadline. Both controls must reject the run without
recording command arguments, the peer ID or the returned list.

| Claim | Revision | Evidence |
|---|---|---|
| Directory state at the read gate | `795cead35` | PASS. No files selection existed before the newer text copy. The receipt list contained exactly one directory in the deferred state. The script passed in 39.24 s. All four checksum entries and private cleanup passed. |
| Passive replay on the first host | `c92840750` | NOT_RUN. The resource command stopped at the ripgrep prerequisite before launching Make. |
| Passive path closeout | `199c4f5fa` | PASS. Direct ran in 104.28 s. The outgoing unknown count rose from 0 to 2. History matched after removing the only relay. |
| Forced path closeout | `199c4f5fa` | PASS. Forced DERP ran in 103.05 s. The outgoing unknown count rose from 0 to 1. No direct sample appeared in the four exports. Both peers reported both directions, so using only direction and path as a key could overwrite one peer's cumulative count. |
| Listener restart | `199c4f5fa` | PASS in 8.36 s. |
| Relay isolation | `199c4f5fa` | PASS in 16.47 s. |
| Fault metrics | `860bd755a` | PASS in the Go selection from the Make recipe on a host without ripgrep. Both failed byte counts were 17. Neither peer reported a successful transfer or extra payload. The receiver clipboard, application count and daily event remained unchanged through recovery. |
| Send fault | `860bd755a` | PASS in 5.43 s. The CLI reported a committed submission and failed delivery with exit 4. The receiver clipboard stayed unchanged across the original three-second window. All eight cleanup records passed and 124 checksum entries matched across the two commands. |
| Online list failure | `860bd755a` | PASS. The child exited 2. The runner returned 1 with `pair beta online: exit status 2`. Private cleanup passed. |
| Online peer absent | `860bd755a` | PASS. The original 40 s wait expired. The runner returned 1 with `pair beta online: timed out waiting for peer`. No raw list, peer ID or command arguments appeared in either failure message. Private cleanup passed. |
| Package race checks | `85973eb65` | PASS for CLI and syncpath with the review changes. |
| Default directory batch | `85973eb65` | PASS. All 20 selected scripts ran in 289.961 s. The script names and both binary digests matched the failed batch at `f14f5ffa1`. Frozen inputs, private cleanup and all 15 checksum entries passed. |
| Directory receive race in batch | `85973eb65` | PASS in 37.54 s, including the held clipboard and deferred receipt checks. |
| Source metadata in batch | `85973eb65` | PASS in 45.02 s. The earlier exit 1 remains unexplained. |
| Optional directory LAN | `85973eb65` | NOT_RUN. Outside the selected default batch. |
| Independent direct | `860bd755a` | PASS in 106.30 s. |
| Independent forced DERP | `860bd755a` | PASS in 105.17 s. |
| Independent reconnect | `860bd755a` | PASS in 8.39 s. |
| Independent isolation | `860bd755a` | PASS in 16.90 s. |
| Independent observability | `860bd755a` | PASS. All three Make parents completed. The partial body passed in 0.38 s and recovery passed in 15.37 s. |
| Independent send fault | `860bd755a` | PASS in 5.11 s. The CLI returned exit 4 with the local commit and failed delivery. |
| Independent receive race | `860bd755a` | PASS in 50.403 s including setup and cleanup. |
| Independent source metadata | `860bd755a` | PASS in 60.965 s including setup and cleanup. |
| Independent address failure | `860bd755a` | PASS. The failed child returned 2. The runner returned 1. The console and receipt matched without command or output disclosure. |
| Independent cleanup | `860bd755a` | PASS. Each of the six runs left zero new private directories and zero test services. All 124 checksum entries matched. |
| Make pipeline controls | `85973eb65` | PASS. Seven normal runs returned 0. All 18 required skips, seven empty selections, eight failing children and eight failing log writers returned Make exit 2. All 51 checksum entries matched. |
| Original evidence | Before repair | All 1,066 original checksum entries still matched. No failed run was overwritten. |
| Direct with separate counters | `85973eb65` | PASS in 106.16 s. Both exporters had a known path before idle. Outgoing unknown rose from 0 to 1. Fresh content arrived after closing the only relay. |
| Forced DERP with separate counters | `85973eb65` | PASS in 104.89 s. Both exporters had a known path before idle. Outgoing unknown rose from 0 to 1. No direct sample appeared through shutdown. |
| Passive path evidence | `85973eb65` | PASS. Recomputed cumulative totals from four OTLP exports per mode, grouped by the two distinct start times. Verified both directions, service digest, source revision and per-mode checksums. Used the Go selection from Make on the host without ripgrep. |
| Independent direct with separate counters | `85973eb65` | PASS through Make in 104.33 s. Outgoing unknown rose from 0 to 1. The post-relay payload arrived. |
| Independent forced DERP with separate counters | `85973eb65` | PASS through Make in 103.45 s. Outgoing unknown rose from 0 to 1. All four exports excluded direct. |
| Independent reconnect after counter change | `85973eb65` | PASS in 8.35 s. |
| Independent isolation after counter change | `85973eb65` | PASS in 16.69 s. |
| Independent path cleanup | `85973eb65` | PASS. The checkout stayed clean. No new private directories or test services remained. The service digest and all 24 checksum entries matched. |
| Independent overlap check | `199c4f5fa` trace, `85973eb65` aggregation | PASS. In the first DERP export pair, one service reported five incoming and one outgoing sample. The other reported one incoming and five outgoing samples. The old calculation kept only one and five. Grouping by stream gave six in each direction. The final live runs did not reproduce overlapping directions. |
| Independent review archives | `860bd755a` and `85973eb65` | PASS. Including the analysis and run receipts, 146 and 40 entries verified respectively. All 201 entries from the original review still matched. |

These E1 replays cover isolated services. They do not confer lab permission
or a DevLoop Gate 3 decision. Keep the first metadata pairing failure open.
Retain the five NOT_RUN samples and supervised physical case 03. Leave all
existing callers in place until the [M1 handoff](#m1-handoff) is complete.

### M1 CLI process cleanup

**EXTEND** the [CLI testscript runner](../../e2e/cli/e2e_test.go). Keep
the daemon launch, background CLI commands, two directory clipboards and
all scenario assertions in their current owners. Use the E1 directory
runner from the repository root. No device or native clipboard is needed.

| Claim | Baseline at `f3f942718` | Required result |
|---|---|---|
| Normal teardown | PASS in 13.17 s. | Reap both services before exit. |
| Late daemon exit confirmation | Incorrect PASS in 18.08 s. The five-second timeout returned without recording a failure. | Fail the child and runner. Continue cleanup of every other child. |
| Late background CLI exit confirmation | Incorrect PASS in 13.17 s. The deferred kill did not wait for the command. | Fail the child and runner if the waiter misses the same deadline. |
| Scenario failure during failed cleanup | FAIL in 18.09 s. Only the file assertion survived. | Keep both failures in the receipt. |

To replay the controls, use a clean disposable checkout. Create four
scripts in `e2e/cli/testdata` named `cleanup-ok.txtar`, `cleanup-node.txtar`,
`cleanup-node-both.txtar` and `cleanup-async.txtar`. Start each with
`node-start alpha` and `node-start beta` on separate lines. Append
`! exists beta/config.toml` only to the third and `u-async inspect alpha status`
only to the fourth. In that copy of `e2e/cli/e2e_test.go`, delay the
`cmdNodeStart` waiter for six seconds after `cmd.Wait()` and before
`close(done)` only for alpha in the two `cleanup-node` scripts. Delay the
`cmdUAsync` waiter for seven seconds after `cmd.Wait()` and before
`close(run.done)` in `cleanup-async`. Keep all stop deadlines unchanged.

Run `python3 tools/directorye2e/run.py --output DIR --run '^TestCLI$/^cleanup-'`.
Inspect individual results and failures, the runner exit, private cleanup
and `SHA256SUMS`. The batch already failed on the baseline due to the
deliberate file assertion. Use the single delayed selectors separately
to verify exit propagation. Run the unchanged default directory batch
in a fresh checkout for normal pairing, transfer, cancellation and restart.

Also compare the native script manifest against each Go child result.
On `c8b6fb065`, both delayed-only cases still wrote `passed: true`
before reporting the teardown error. The primary failure and normal
cases agreed. Preserve that failed comparison. For a direct check,
run the same four controls with `UNIC_E2E=1 UNIC_E2E_ARTIFACTS="$DIR"
go test -race -count=1 -v ./e2e/cli -run '^TestCLI$/^cleanup-'`
using an absolute private output path. Inspect `script-*/manifest.json`
there. Only `cleanup-ok` may report success. Keep this private
artifact check separate from the frozen runner's receipt.

### M1 process replay

These controls exercise the isolated E1 runner. A PASS for a negative
control means the selected child failed as required. The temporary
directory cleanup field was PASS for both control batches. The baseline
and candidate controls used different hosts. Compare verdicts only.

| Claim | Revision | Observation |
|---|---|---|
| Unmodified source metadata | `f3f942718` | PASS in 48.81 s, 74.614 s including setup and cleanup. Both executable digests matched the original failed batch. |
| Pairing prefix with normal exit timing | `f3f942718` | All eight isolated prefixes completed in 30.12–32.92 s each. All 96 observed commands returned successfully. |
| Pairing prefix with no race detector exit delay | `f3f942718` | All 16 isolated prefixes completed in 12.31–14.18 s each. All 249 observed commands returned successfully. This diagnostic changes process timing. |
| Original metadata pairing | `f14f5ffa1` | FAIL remains open. No new run reproduced the original exit 1. Elapsed time alone cannot identify the failed operation. |
| Normal CLI cleanup | `c8b6fb065` | PASS in 13.83 s. |
| Delayed daemon waiter | `c8b6fb065` | PASS. The child failed in 18.85 s and named the daemon and five-second budget. |
| Delayed background waiter | `c8b6fb065` | PASS. The child failed in 18.86 s and named the background command and five-second budget. |
| Combined failure | `c8b6fb065` | PASS. The child failed in 18.85 s. The receipt retained both the line 3 file assertion and the daemon timeout. |
| Control batch | `c8b6fb065` | PASS. The runner exited 1 in 41.872 s. Exactly one child passed and three failed. Four checksums matched. |
| CLI package race check | `c8b6fb065` | PASS with `TMPDIR=/private/tmp go test -race -count=1 ./e2e/cli` without test opt-in. |
| Default directory batch | `c8b6fb065` | PASS. 20 of 20 in 285.585 s including setup. Script selection and both executable digests matched the failed batch on `f14f5ffa1`. All 15 checksum entries, frozen source and private cleanup passed. |
| Bidirectional approval and text | `c8b6fb065` | PASS in 45.94 s, including no delivery before approval. |
| Source metadata | `c8b6fb065` | PASS in 44.87 s. |
| Directory receive race | `c8b6fb065` | PASS in 38.65 s. |
| Directory source recovery | `c8b6fb065` | PASS in 38.33 s. |
| Directory history cancellation | `c8b6fb065` | PASS in 41.86 s. |
| Independent control batch | `c8b6fb065` | PASS for exit propagation in 32.841 s. The file assertion and the delayed daemon confirmation both appeared. |
| Independent daemon timeout alone | `c8b6fb065` | PASS. The isolated runner returned 1 in 28.912 s. |
| Independent command timeout alone | `c8b6fb065` | PASS. The isolated runner returned 1 in 25.255 s. |
| Independent second instance refusal | `c8b6fb065` | PASS in 34.07 s. The original daemon remained usable. |
| Independent directory cancellation | `c8b6fb065` | PASS in 41.41 s. |
| Independent resource release | `c8b6fb065` | PASS for all four runs. The sampled child processes exited. Temporary directories and per-script roots were removed. All 17 receipt checksums matched. |
| Native daemon timeout manifest | `c8b6fb065` | FAIL. The manifest reported success for a failing script. |
| Native command timeout manifest | `c8b6fb065` | FAIL. The manifest also missed the background timeout. The exporter ran before the test failure was recorded. |
| First transfer reservation | `d51e64121` | NOT_RUN. The host was occupied by verification. No Make recipe started. |
| CLI package race check | `ce5ceb04a` | PASS. The same package command completed after moving export into deferred cleanup. |
| Normal native manifest | `ce5ceb04a` | PASS. The script passed in 2.45 s and the manifest reported true. |
| Delayed daemon manifest | `ce5ceb04a` | PASS. The script failed in 7.47 s and the manifest reported false. |
| Delayed background manifest | `ce5ceb04a` | PASS. The script failed in 7.50 s and the manifest reported false. |
| Combined failure manifest | `ce5ceb04a` | PASS. The script failed in 7.48 s. Both errors survived and the manifest reported false. |
| Successful Make controls | `ce5ceb04a` | PASS. All seven original targets returned 0. |
| Empty Make selections | `ce5ceb04a` | PASS. All seven Make invocations returned 2. |
| Required child skips | `ce5ceb04a` | PASS. All 18 Make invocations returned 2 despite prior successful output. |
| Partial-success child exit | `ce5ceb04a` | PASS. All eight child exits of 23 produced Make exit 2. |
| Failed log writer | `ce5ceb04a` | PASS. All eight exits of 31 produced Make exit 2. All 51 control checksum entries verified. |
| Independent cleanup batch | `ce5ceb04a` | PASS. In 30.138 s only the normal control passed. The runner returned 1. |
| Independent daemon timeout | `ce5ceb04a` | PASS. This script alone failed the child, parent and package. The runner returned 1 in 29.274 s. |
| Independent background timeout | `ce5ceb04a` | PASS. This script alone failed the child, parent and package. The runner returned 1 in 25.553 s. |
| Independent fault receipts | `ce5ceb04a` | PASS. All three runs verified frozen inputs and private cleanup. All 12 checksum entries matched. |
| Independent native manifests | `ce5ceb04a` | PASS. All four Go outcomes agreed with the manifests. Source revision, executable hashes and manifest checksums matched. |
| Independent transfer code | `ce5ceb04a` | PASS through `make transfer-e2e` in 14.32 s. |
| Independent send to device | `ce5ceb04a` | PASS in 17.39 s. |
| Independent temporary transfer | `ce5ceb04a` | PASS in 22.78 s. |
| Transfer cleanup | `ce5ceb04a` | PASS. Make returned 0. No observed test process, script root or temporary binary directory remained. |
| Default directory batch after export change | `ce5ceb04a` | PASS. 20 of 20 in 297.517 s including setup and cleanup. Both executable digests and the script selection matched the original failed batch. The source remained frozen. Private cleanup and 15 checksum entries passed. |
| Bidirectional approval and text | `ce5ceb04a` | PASS in 45.57 s. |
| Source metadata | `ce5ceb04a` | PASS in 46.45 s. The earlier pairing failure remains open. |
| Directory receive race | `ce5ceb04a` | PASS in 37.17 s. |
| Directory source recovery | `ce5ceb04a` | PASS in 38.65 s. |
| Directory history cancellation | `ce5ceb04a` | PASS in 42.52 s. |
| Independent catalog replay | `b4cfa2a27` | PASS. The [receive race command](../../e2e/CASES.md) selected only `TestCLI/directory-receive-race`. It passed in 37.30 s, 51.078 s including setup and cleanup. Frozen source, private cleanup and four checksum entries passed. |

For the pairing investigation, use a disposable checkout of `f3f942718`
and the [metadata script](../../e2e/cli/testdata/directory-source-metadata.txtar).
First run the original selector. For the two diagnostic batches, make
16 copies named `probe-pair-01.txtar` through `probe-pair-16.txtar`.
Keep lines 1–17 and the file section starting at `-- content.txt --`.
In `pairOutput` collect only fixture name, step, elapsed milliseconds and
success of `n.unic`. Use the directory runner with
`--run '^TestCLI$/^probe-pair-0[1-8]$'` and then with
`GORACE=atexit_sleep_ms=0` and `--run '^TestCLI$/^probe-pair-'` in new
directories. Keep all four parallel slots and all original test deadlines.
These probes end after approval and online checks. Only the complete
script covers source metadata. Retain the original failure independently.

The [suite catalog](../../e2e/CASES.md) now lists the existing receive
race and export selectors separately. No production behavior or caller
changed. No controller or repeated operation was removed. The benchmark
catalog selected no workload for the four changed test and documentation
files. The timings above describe test execution only.

The original evidence and the previous repair archive still matched all
1,066 and 1,068 checksum entries respectively. The five restricted samples,
opt-in LAN delivery and supervised case 03 remain NOT_RUN. PR #3356 still
has no confirmed issue binding. The independent E1 replay cannot record
formal Gate 3. Keep M1 open and defer M2.

### M1 simulator cleanup controls

Use the [mobile teardown](#mobile-teardown) offline fixture. In a private
copy, retain the real `verify_virtual_device`, `uninstall_shell`, normal
stop block and finalization. Simulate a completed iOS installation with
one passed case. Replace the Windows stop with a successful response.
Stub only the external process calls for device validation, termination
and removal. Use an empty executable search path. Keep process logs
outside the checksum directory. No simulator or VM is involved.

| Control | Required observation |
|---|---|
| Normal iOS cleanup | Device check, terminate, uninstall. Exit 0. |
| Terminate exceeds 30 seconds | Raise `TimeoutExpired`. Require one uninstall with a 60-second budget. Record the failed termination even if removal succeeds. Exit 1. |
| Launch failure followed by termination timeout | Use the same fault during finalization. Retain the first launch error and the removal result. Exit 1. |
| Both operations time out | Record failed termination and unsuccessful removal. Exit 1. |
| Removal returns nonzero after termination timeout | Record both failures. Exit 1. |
| Terminate cannot start | Inject `OSError`. Require one uninstall and exit 1. |
| Failed device check | No termination or removal. Exit 1. |
| Shell already stopped | A nonzero terminate exit still permits successful uninstall. Exit 0. |
| Before installation | Inject the termination timeout before installation. Require removal and stop before launching an install. |
| Android cleanup | Validate the emulator and issue one uninstall. No simulator command. |

### M1 review replay

The [offline simulator controls](#m1-simulator-cleanup-controls) use
the original controller through shutdown and checksum creation. Use
`e6e7175d6` for the original simulator behavior. That controller digest
matches `e01e9a938`. In the revised controls, inspect the two separate
manifest fields `ios_terminate_failed` and `ios_app_uninstalled` together
with the process exit code and the order of the simulated operations.

| Claim | Revision | Observation |
|---|---|---|
| Original iOS termination timeout | `e6e7175d6` | FAIL. The normal path stopped after terminate. No uninstall was attempted. |
| Original launch failure with termination timeout | `e6e7175d6` | FAIL. The fallback also skipped uninstall. The launch error was retained. |
| Successful iOS cleanup | `d22702114` | PASS. One check, one terminate and one uninstall. Exit 0. |
| Termination timeout | `d22702114` | PASS. One bounded uninstall succeeded. Both observations survived. Exit 1. |
| Launch failure with termination timeout | `d22702114` | PASS. The launch error survived. The timeout and successful uninstall were recorded. Exit 1. |
| Terminate and uninstall time out | `d22702114` | PASS. Both failures were recorded. Exit 1. |
| Termination timeout followed by rejected removal | `d22702114` | PASS. Both failures were recorded. Exit 1. |
| Rejected removal alone | `d22702114` | PASS. Uninstall was false. Exit 1. |
| Removal timeout alone | `d22702114` | PASS. The uninstall deadline remained 60 seconds. Exit 1. |
| Terminate cannot start | `d22702114` | PASS. Removal succeeded. Termination failed. Exit 1. |
| Device validation fails | `d22702114` | PASS. No termination or uninstall was attempted. Exit 1. |
| Already stopped shell | `d22702114` | PASS. Nonzero terminate followed by successful removal. Exit 0. |
| Termination timeout before installation | `d22702114` | PASS. Removal ran. Installation did not start. Exit 1. |
| Android cleanup | `d22702114` | PASS. Only emulator validation and uninstall ran. Exit 0. |
| Prior teardown regressions | `d22702114` | PASS. All ten original verdicts matched. All 22 checksum entries verified. |
| Restricted dispatch | `d22702114` | PASS for the guard. Each of desktop-native, mobile, real, ios-pair and paint returned 2 before dispatch. All five device claims remain NOT_RUN. |
| CLI and syncpath package checks | `d22702114` | PASS with `TMPDIR=/private/tmp go test -race -count=1 ./e2e/syncpath ./e2e/cli` without E2E opt-in. |

For the [passive paths](../../e2e/CASES.md), set `TMPDIR` to a new
short private directory. Run `make sync-path-e2e`. Observe one distinct
`usp*/s0` socket under that directory per mode. Confirm both roots
disappear after exit. Compare the two cumulative streams with the
[previous replay](#m1-verification-after-review). The original
`85973eb65` recipe and test matched `e01e9a938`. They placed both roots
under a fixed macOS path. Keep the service shutdown and relay shutdown
observations separate.

| Claim | Revision | Observation |
|---|---|---|
| Temporary sockets | `e6e7175d6` | PASS. Two distinct socket roots appeared under the private `TMPDIR`. Both disappeared. The empty parent was removed. |
| Direct delivery | `e6e7175d6` | PASS in 106.11 s. The outgoing unknown count increased from 0 to 1. The receiver got the final payload after closing the only relay. |
| Forced DERP | `e6e7175d6` | PASS in 104.94 s. The outgoing unknown count increased from 0 to 1. Both services flushed without direct samples. The relay stayed available through the flush. |
| Passive evidence | `e6e7175d6` | PASS with the Go selection from Make. Verified both directions, four exports per mode, the binary digest, source revision and 12 checksums. |
| Independent direct | `e6e7175d6` | PASS through Make in 104.40 s. Unknown increased from 0 to 1. Delivery succeeded with the relay closed. |
| Independent forced DERP | `e6e7175d6` | PASS in 103.53 s. Unknown increased from 0 to 1. No direct samples appeared in the four exports. |
| Independent listener restart | `e6e7175d6` | PASS in 8.36 s. |
| Independent relay isolation | `e6e7175d6` | PASS in 16.68 s. |
| Independent temporary roots | `e6e7175d6` | PASS. Both `s0` and `s1` appeared in each mode. No fixture roots or processes remained. All 12 passive checksums matched. |
| Independent simulator control replay | `d22702114` | PASS. All ten documented controls matched the expected command order and manifest. All 20 checksums verified. The isolated checkout stayed clean and scratch was removed. |

The temporary directory replay used macOS with an explicit short
`TMPDIR`. Linux execution of this workload remains NOT_RUN. None of
the simulator controls interacted with a device. Retain the two-run
device requirement, the original pairing failure and the formal Gate 3
blocker. No selector, caller or controller was retired.

## Consolidation handoff after M1

The comparison baseline for these changes is `2d0f9e49b`. M1 technical
re-verification passed. Formal Gate 3 was not submitted. Preserve both
historical pairing failures and the initial two staged plugin files.
The inventory above describes the original callers.

| Batch and owner | Decision and comparison | Evidence and limits |
|---|---|---|
| M2 · Python mobile drivers | EXTRACT the Flow subprocess, version, target and receipt checks into [driver.py](../../e2e/mobile/driver.py). Keep the three original commands. | CLI help and installed version match the baseline. Three callers use one driver. No controller imports another controller. |
| M2 · Pairing | EXTRACT the existing socket handshake without changing the native Flow or approval callbacks. | Offline process comparison covered success, mismatched fingerprint, changed revision, denied confirmation, early exit, wrong target and exit 23 after writing a receipt. Both versions rejected all six negative controls. |
| M2 · Teardown | REUSE the simulator-only check and shell removal. | Ten offline process controls matched. The first isolated harness copied only the controller and failed to import the driver. Replay with the repository layout and both modules. |
| M2 · Device acceptance | RETAIN the existing installers, platform input and individual suite selectors. | NOT_RUN for iOS, Android, TX-01–09, Conflict, Paint and Safari. Offline checks do not establish device parity. |
| M3 · Local peers | EXTRACT profile isolation, source identity, subprocess cleanup and DERP setup for Conflict and Transfer UX. | Preserve the original command deadlines, polling intervals and profile overrides. The bridge DERP server requires a routable address and stays separate. |
| M3 · Device roles | REUSE existing platform, app and VM arguments. Bind device and build digest together. Record sender, receiver and consumer per case. | The selected build is checked again before install. Device swap, native isolation and network verification remain NOT_RUN. |
| M4.1 · PNG | COMBINE single, batch and sample Paint verdicts in the cross-app owner. | The sample also requires the original digest, dimensions, MIME and both deltas. Native paste NOT_RUN. |
| M4.2 · Formats | REUSE the original image and first-frame expectations for JPEG, TIFF, GIF, HEIC, HEIF and WebP. | One format list drives the two consumer selectors. Native comparisons NOT_RUN. |
| M4.3 · Windows | EXTRACT the Windows history baseline, export, UIA and duplicate checks. Select text or PNG independently or keep the batch. | Preserve the post-import baseline on iOS and the complete observation window. Both platforms NOT_RUN. |
| M4.3 · Safari | REUSE original fixture preparation. RETAIN the Safari paste and echo checks separately. | Reverse delivery NOT_RUN. |
| M4.4 · Conflict | REUSE the same three case IDs for discovery, validation and execution. | E2E-02 retains partial coverage. E2E-04 remains NOT_RUN. |
| M4.4 · Transfer UX | RETAIN all nine case owners and their file preparation requirements. | Listing reads the same case tuple. Device replay NOT_RUN. |
| M4.4 · Mobile UI | COMBINE suite selection and receipt tracking. Keep setup, permissions, history, partial repair and restart with their prerequisites. | Read-only discovery passed. Android fixture cleanup failure now fails execution. Native verification NOT_RUN. |
| M4.4 · Image intake | REUSE the thirteen Android input names. Reject missing, repeated or incomplete selections. | Keep the negative MIME check with its required setup. Device replay NOT_RUN. |
| M5 · Real | REUSE pairwise execution with the dedicated two-node workload. | The read-only plan returned 72 measurements across two directions and twelve cells. The local production process harness passed. Physical replay NOT_RUN. |
| M5 · Twohost | RETAIN the production CLI runner and record history IDs, nominal sizes and export digests. Compare private manifests with the Real receipts. | Missing input and unrelated doctor reports cannot certify transfers. Two-host hashes, delivery timing and cleanup NOT_RUN. |
| M5 · Callers | RETAIN both benchmark paths, CI, HTML, restart and historical replay. | No equivalent two-host run exists for removal. Platform comparison NOT_RUN. |
| M6 · CLI | EXTRACT the sample process and verdict handling. REUSE testscript with an exact set of script IDs and per-script source evidence. | Keep Make, CI, testscript and the directory runner. The original content-formats replay passed. |
| M6 · Desktop | REUSE one snapshot and one result reader for multiple exact IDs in the existing runner. | Listing matches the previous catalogue. Native input, recording, guest and platform-specific replay remain NOT_RUN. |
| M7 · Discovery | REUSE CLI files, Desktop metadata, Expo groups, controller lists and the existing sample map for list, plan, doctor and run. | Read-only inventory found 52 CLI scripts, 109 Desktop cases and 20 sample selectors. Group counts include aliases and are not scenario totals. |
| M8 · Sample callers | COMBINE the original launcher and the shared entry. Keep the original command as a caller for historical instructions. | Replay all twenty selectors with the same evidence checks. Keep unavailable prerequisites as NOT_RUN. |
| M8 · Retirement | RETAIN workflows with missing comparisons. | No removal of Twohost, platform-specific drivers, mobile groups, supervised case 03, benchmark or native CI paths. |

### Shared entry comparison

These rows describe the first full shared-entry run on `eb7d78bcb`.
Later attempts have their own revision-bound receipts. Setup and execution
are included in the measured wall time. No per-stage performance claim
follows from these timings.

| Claim | Evidence | Remaining comparison |
|---|---|---|
| Isolated selection | All fourteen local sample names passed on a clean checkout. Each result confirmed scratch removal. | Native Desktop and devices require separate permission. |
| Browser | Both directions passed with synthetic input and the M0 website sources. | Public network availability is external. |
| Permission | Five restricted samples returned NOT_RUN. Sixteen selections with populated inputs stopped before test execution without permission. | Physical replay 03 is supervised separately. |
| Timing | Twenty serial attempts took 387 seconds in total. | Setup and execution were not separately instrumented. |
| Failure propagation | The offline Go process controls rejected no selected child, a required skip, exit 23 after success, failed cleanup and a stale report. | Retain both earlier pairing failures and the plugin cleanup failure. No failure was erased by a later pass. |
| Desktop | A single snapshot ran audit-management and sidebar-collapse and matched their independent results. | Native CI and guest replay remain separate. |
| Mobile execution | Three Python controllers use one Flow driver and one pairing implementation. Two of them share local DERP setup and process teardown. | Hardware parity and two fresh runs remain NOT_RUN. |
| Twohost evidence | One synthetic matrix was accepted. Nine malformed variants were rejected. | This checks the comparison process only. No physical or timing parity is claimed. |
| Benchmark | The local two-node quick workload completed. | Interactive Desktop measurements were not authorized. The edits change test orchestration only. |

## Final migration scope

The maintainer requested removal of the duplicate execution paths in
PR #3356 outside DevLoop. This supersedes the earlier retention decision
for those paths. The comparison base is `266952ef88e0e4dc94a6b7775560cc119b52cfbe`.
Keep the M0 and M1 records, the first pairing failures and the plugin
cleanup failure. Device coverage remains NOT_RUN until measured.

| Previous owner | Current replay and evidence |
|---|---|
| Sample launcher and aliases | Each row in the [sample map](../../e2e/samples/README.md) uses a suite and native selection. CLI and Desktop still support batches. The entry checks the selected platform, child receipts, revision and cleanup. |
| Mobile image controllers | The Android foreground and Shizuku cases share fixture and SQLite access. iOS uses the common Flow driver and retains the 35-second history window. The unused combined setup and approval Flow is retired. Transfer UX runs setup before the fingerprint-checked handshake. |
| Fixed macOS and Windows controllers | [Real](../../e2e/real/lab.twohost.example.toml) owns the contract, 72 CLI sends, 18 HTML sends, restart and revocation. [Offline replay](../../e2e/twohost/README.md) preserves the old reports and revision-specific recovery instructions. |
| Original production callers | CI, Make, benchmarks and supervised incident 03 keep their existing entry points and assertions. No active caller invokes the retired launcher or fixed-host controller. |

### Process comparison

For a local control, replace only the Windows transport with `local` and
remove its SSH alias in a private copy. Run the following command twice
with fresh output directories. The role names identify directions only.
Both processes run on the same machine.

```sh
go run ./e2e/real run --allow-shared-hosts --lab "$LOCAL_LAB" --out "$FRESH_OUTPUT"
(cd "$FRESH_OUTPUT/public" && shasum -a 256 -c SHA256SUMS)
```

The first migration run timed out waiting for disconnect after unilateral
removal. The removing peer had already dropped trust. The other endpoint
still reported a connection four seconds later. Explicit refresh exposed
the disconnect. Keep both endpoint checks and the four-second observation
of the revoked receiver after a fresh local submission.

Physical macOS and Windows parity, mobile devices, native Desktop input,
Paint, Safari and the supervised incident remain NOT_RUN. A shared-host
control cannot establish cross-platform timing or device coverage.
