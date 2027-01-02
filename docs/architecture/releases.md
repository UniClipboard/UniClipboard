---
paths:
  - .gitattributes
  - release
  - tools/package
  - packaging
  - nix/package.nix
  - e2e/packaging
  - app/desktop/internal/appicons
  - app/desktop/boardui/assets
  - app/desktop/internal/appupdates
  - app/desktop/internal/cliinstall
  - app/desktop/internal/desktopapp/commands
  - app/desktop/internal/desktopapp/update
  - app/desktop/internal/desktopui/internal/settings/settings_cli.go
  - internal/downloadproxy
  - internal/desktopupdate
  - app/service/cmd/unicd/update.go
  - app/desktop/e2e/updateprobe
  - internal/localconfig
  - app/desktop/build
  - app/desktop/internal/desktopimage
  - app/desktop/cmd/unic-desktop
  - app/desktop/cmd/unic-helper
  - app/desktop/internal/desktophost
  - app/desktop/internal/helper
  - tools/release
  - .github/release-notes
  - internal/releaseinfo
  - app/service/cmd/unic
  - internal/localpaths
  - internal/v1migration
  - e2e/release
  - .github/workflows/build-cli.yml
  - .github/workflows/build-desktop.yml
  - .github/workflows/build-desktop-test.yml
  - .github/workflows/package-acceptance.yml
  - .github/workflows/pr-checks.yml
  - .github/workflows/batch-checks.yml
  - .github/workflows/formal-checks.yml
  - .github/workflows/release-gate.yml
  - .github/workflows/full-checks.yml
  - .github/workflows/docs-check.yml
  - .github/workflows/go-race-audit.yml
  - app/desktop/e2e/install-ubuntu-deps.sh
  - .github/workflows/pr-checks-audit.yml
  - .agents/skills/unic-pr-checks-audit
  - .github/workflows/react-doctor.yml
  - .github/workflows/desktop-designspec.yml
  - .github/workflows/desktop-e2e-nightly.yml
  - .github/workflows/codeql.yml
  - .github/workflows/release-desktop.yml
  - .github/workflows/deploy-docs-cloudflare.yml
  - .github/workflows/record-desktop-acceptance.yml
  - .github/workflows/prepare-legacy-desktop-alpha.yml
  - .github/workflows/native-desktop-acceptance.yml
  - app/desktop/e2e/run.py
  - .github/workflows/sandbox-acceptance.yml
  - .github/workflows/publish-desktop.yml
  - .github/workflows/release-cli.yml
  - .github/workflows/dispatch-package-releases.yml
  - .github/actions/package-release
  - .github/workflows/release-aur.yml
  - .github/workflows/release-chocolatey.yml
  - .github/workflows/release-copr.yml
  - .github/workflows/release-flatpak.yml
  - .github/workflows/check-linux-metadata.yml
  - .github/workflows/release-homebrew-cask.yml
  - .github/workflows/release-homebrew-tap.yml
  - .github/workflows/release-nix.yml
  - .github/workflows/release-pacman.yml
  - .github/workflows/release-scoop.yml
  - .github/workflows/release-snap.yml
  - .github/workflows/release-winget.yml
  - .github/workflows/promote.yml
  - .github/workflows/check-mobile.yml
  - .github/workflows/mobile-native.yml
  - .github/workflows/native-desktop-target.yml
  - .github/workflows/release-harmonyos.yml
  - app/harmonyos/build-release.sh
  - app/harmonyos/sign-release.sh
  - app/harmonyos/invite-test.mjs
  - .github/workflows/release-android.yml
  - bindings/scripts/build-mobile.sh
  - app/android/build-fdroid.sh
  - .github/workflows/submit-fdroid.yml
  - tools/release/fdroid_submit.py
  - release/fdroid/app.uniclipboard.android.yml
  - .github/workflows/release-ios.yml
  - .github/workflows/promote-ios-stable.yml
  - .github/workflows/prepare-ios-appstore-notes.yml
  - .github/workflows/submit-ios-appstore.yml
  - .github/workflows/prepare-release.yml
  - .github/workflows/daily-alpha.yml
  - .github/workflows/release-on-merge.yml
  - .github/workflows/release-checks.yml
  - .github/workflows/release-issue-notices.yml
  - .github/prompts/release-issue-guidance.md
  - .github/workflows/repo-docs-check.yml
  - .github/workflows/check-nix.yml
  - .github/workflows/check-nix-vendor.yml
  - .github/prompts/prepare-release-changelog.codex.md
  - .github/prompts/ios-appstore-changelog.codex.md
  - tools/ci
  - app/android/build.gradle
---
# Product builds and CLI releases

<a id="native-application-updates"></a>
<a id="mobile-candidates"></a>

See [native application updates](../contracts/release-desktop-contract.md#native-application-updates)
and [mobile candidates](../contracts/release-mobile-contract.md#mobile-candidates) for platform-specific delivery.

| Task | Start here |
|---|---|
| Product identity, channels, release PR and changelog | [Release contract](../contracts/release-contract.md) · [Prepare Release](../contracts/release-contract.md#prepare-release-and-automatic-merge-dispatch) |
| CLI, Desktop, package managers | [Independent delivery](../contracts/release-contract.md#independent-cli-and-desktop-delivery) · [Distribution](../contracts/release-contract.md#package-manager-distribution) |
| Desktop staging, native updates, legacy upgrades | [Desktop packages](../contracts/release-desktop-contract.md) |
| Android, F-Droid, iOS, TestFlight retry | [Mobile candidates](../contracts/release-mobile-contract.md) · [TestFlight](../contracts/release-mobile-contract.md#testflight-upload-and-retry) |
| PR checks and merge groups | [Trigger boundaries](#pr-check-trigger-boundaries) · [Retrying a test](#retrying-a-failed-test) |
| `ci-audit-state` | [Ten merged PRs · `full-checks.json`](#ten-merged-prs) · [Independent audit · `cursor.json`](#independent-merged-pr-audit) |
| Acceptance evidence | [Verification](#verification) · [Daily Alpha replay](#daily-alpha-replay) · [Gaps](#gaps) |

## Current implementation

`release/products.toml` owns the standalone product metadata and declares each product’s build targets and Desktop update key. CLI and Desktop have separate build and delivery controllers. Each product selects its own version and publishes independently. Android and iOS have independent release workflows and metadata.

Engine owns the baseline sync compatibility version. CLI native smoke reads it from the archived `unicd` before recording it in the target receipt, and Desktop consumes that exact CLI build. Android and iOS candidate generation reads the compiled value in the native Engine libraries inside each packaged app. The [release contract](../contracts/release-contract.md) defines artifact evidence and channel validation.

Use the [product manifest](../../release/products.toml) for the build numbers configured at this revision. Use [npm dist-tags](https://www.npmjs.com/package/@uniclipboard/cli) for CLI channel availability and [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases) for public Desktop preview installers. A checked-in build number is a build input. A Desktop release can allocate a higher number.

New GitHub Release drafts use `Unic Desktop <version> (build <number>)`, `Unic Android <version> (build <number>)`, or `Unic iOS <version> (build <number>)`. Release matching also recognizes existing Desktop and Android titles with the legacy `UniClipboard` prefix and preserves the title of an existing release.

### CLI targets

All runtime programs handle `--version` and `--version --json` before initialization. Release builds embed version, build number and source SHA. Development builds report `dev` unless packaging supplies metadata.

CLI assembly uses the existing npm main/platform-package model. `@uniclipboard/cli` pins every optional platform package to the exact `<version>-build.<number>` registry version. Both npm CLI command names use one launcher. The package also exposes `unicd` through a dedicated service entrypoint. [CLI login startup](headless.md#command-surface-and-temporary-transfer) registers the resolved installed `unicd` path. Run `unic service enable` again if that executable moves. The launcher executes the real CLI beside its sibling service. Alpha selects the npm `alpha` dist-tag. Stable selects `latest`. Channel names do not enter package versions.

The declared CLI matrix covers macOS, Linux, Windows and FreeBSD on amd64 and arm64. Linux runners cross-compile FreeBSD binaries. Matching FreeBSD 15.2 guests run the archive smoke checks before assembly. Desktop uses only the macOS, Linux and Windows targets. The Windows arm64 target passed native hosted executable acceptance in distribution run 43408274394. Each target runs its own executable identity acceptance. The CLI smoke retries temporary executable cleanup for a bounded Windows sharing violation after the native processes exit; a persistent lock still fails acceptance. Linux amd64 also runs production headless and packaged release/upgrade process acceptance. Remote native acceptance passed for all five targets in run 42777109814. The [remote verification receipt](../exec/0018-cli-remote-verification.md) records exact source, artifacts and the observed headless retry.

## CLI initialization and v1 migration

The [migration resilience runner](../../e2e/release/MIGRATION_RESILIENCE.md) checks the target read-only after the importer exits. When neither a WAL nor a rollback journal exists, it opens the offline database as immutable so macOS SQLite can verify it without creating a WAL. When a journal exists, normal read-only access preserves visibility of committed WAL records. The runner closes each connection before restarting the importer or service.

CLI business commands call `climigration.Required` before service acquisition. An uninitialized profile exits **6**; JSON mode writes `reason: migration_required` to stderr. Initialize explicitly with `unic init` or import v1 history with `unic migrate`. CLI and Desktop share readiness through `cli-migration.json`. Help, version and diagnostic/management exceptions remain available; see the [initialization contract](../contracts/local-service-config-contract.md#explicit-cli-migration-initialization) for the exact rules.

`unic migrate --help` prints a concise read-only guide before opening any profile, while bare `unic migrate` runs offline import directly using the default v1 source and active target. Custom and portable v1 sources outside the known discovery locations require explicit `--source` selection.

CLI archives and npm platform packages include the migration importer within `unic`. Explicit migration runs in-process without starting the service. The importer keeps source data unchanged, verifies reopened target content and resumes by record identity. Partial migration returns 3. The importer fills unset display name, theme, anonymous usage-event, and tag presentation settings. All peers must use v2 and pair again with new device identities and trust relationships. See the [preference contract](../contracts/history-contract.md#v1-preference-preservation).

The importer encodes Windows drive paths as absolute SQLite file URIs (`file:///C:/...`), retaining read-only/query-only access. A drive letter must not become the URI authority. The [unsigned Windows receipt](../exec/0018-unsigned-windows-acceptance.md) records the native replacement and frozen-history acceptance boundary.

The packaged-process E2E uses a temporary home, pseudoterminals and fixed encrypted Rust fixtures. It checks state-free version output with or without known v1 paths, explicit-initialization guidance, JSON output, offline help, read-only preflight, partial results, source hashes and idempotent repair/retry. It never reads a personal v1 profile or system credential.

## Build, publication and promotion

Git attributes require LF checkout bytes for release TOML metadata on every platform. Metadata digests cover the original file bytes. The real Git checkout regression enables `core.autocrlf=true` and verifies that checkout preserves the canonical metadata bytes before building candidates.

`build-cli.yml` runs on scoped pushes to `main` and accepts manual dispatches and reusable release calls. Explicit distribution builds import the existing Apple certificate into a temporary keychain, sign CLI executables before hashing and remove the keychain after construction. Its callers provide an exact source SHA. It checks the metadata digest, source identity, required target set and native executable receipts before `npm pack`. CI builds do not publish.

### PR check trigger boundaries

The [PR checks workflow](../../.github/workflows/pr-checks.yml) runs six groups of Linux checks for
pull requests and merge groups. Repository docs verification also runs on
PR description edits. React Doctor scans the full project. The docs-site job
uses a sparse checkout of `docs-site/` on PRs and merge groups. It checks
deployment configuration, content and types, then builds the site. Batch
and release runs retain the full checkout.
The schema job verifies released SQLite fingerprints. Fast Go lint runs
the pinned linter with `--fast-only` and checks formatting and imports.
Full lint and strict changed-line checks remain in the full workflow.

The target for all PR checks is 120 seconds from workflow creation to the last
successful job, including queue and cache delays.

[Formal verification](../../formal/README.md#pr-ci) runs during development
for modeled F1 changes and all F2 and F3 changes. The developer supplies
the risk and starting revision. The command fails if no model is selected.
Review the selection against each affected guarantee.
The [registry](../../formal/registry.yaml) selects affected models and local
regressions. Changes to the LAN invitation catalog, shared runners or invitation
drivers select the full invitation domain. Unrelated E2E files, such as Windows
installer tests, neither trigger this domain nor expand a narrower selection.
LAN and native acceptance remain separate. Git hooks, PR checks and merge
groups do not run TLC.

**Linux fast checks** has a five-minute limit. PRs and merge groups run
their own checks regardless of the last batch result. They never query the
batch ledger or require a repair label. Label changes alone do not trigger
the PR checks workflow.
[The quick runner](../../tools/ci/pr_quick.py) verifies the checkout and
PR preview parents, compares the original and preview path sets and checks
the event file count. A mismatch fails the check. Refresh the preview
before retrying. Merge groups use the diff from their verified base.

Every quick run verifies Go modules, the Desktop translation catalogue and
Desktop E2E catalogue. It checks whitespace, Go formatting and Python and
Bash syntax. Changed JSON, TOML and YAML files must parse. ShellCheck checks
changed `.sh` and `.bash` files. actionlint checks changed workflow files.
Version 1.7.12 ignores two unsupported diagnostics for `concurrency.queue`
and the `xcode-27` runner label.

Paths select the Engine boundary test and short Go tests. CI changes
exercise classification, workflow selection, batch scheduling and Go impact
analysis. Mobile changes run flow discovery without devices. Packaging changes
exercise channel renderers. Release changes replay preparation, merge dispatch
and stable promotion changelogs without publishing.
Inspect `quick-checks-<attempt>/quick-checks.json` for revision IDs, counts
and selected checks. The job conclusion includes the subsequent actionlint
and mobile steps.
PR checks remain required. They run no macOS jobs and produce no full
test or memory report.

For PRs matching the paths in [Release checks](../../.github/workflows/release-checks.yml),
that workflow runs only `release-preview` on Ubuntu. It validates release
metadata and the branch name within three minutes. This independent check
preserves the Daily Alpha merge gate. The complete release suite and AUR builds
remain outside PR checks.
[AI UI Preview](../../.github/workflows/ui-preview.yml) is manual.

#### Ten merged PRs

[Ten merged PRs](../../.github/workflows/batch-checks.yml) checks for work
on pushes to `main`, hourly at minute 17 UTC and on manual dispatch on
`main`. The [batch controller](../../tools/ci/pr_batch.py) records the ten
distinct PRs, source, run and cursor in **`full-checks.json`** on the
`ci-audit-state` branch. Writes require the branch tip the controller read.
The [independent PR audit](#independent-merged-pr-audit) owns `cursor.json`
on the same branch.

The controller walks first-parent history from the cursor, oldest first. The initial cursor
is the parent of the commit that added the workflow. The rollout merge
counts as PR 1. Only merged PRs targeting this repository's `main` with
a matching merge SHA count. Direct commits do not count. A normal run
claims one group of ten or exits if fewer are available. The tenth merge
is the source even if later PRs have landed.

#### Full check concurrency and recovery

The batch, recovery and daily runs share the ten-PR queue. Release-only
dispatches have one queue per intent. Desktop and Mobile checks can run
concurrently. The claim, record and repair jobs share the
`full-checks-ledger` concurrency group across all queues. They read the
latest state inside the group and retain the expected-head check. Long
build and test jobs do not hold that group. Each reusable package workflow
queues callers for the same SHA. All waits share a 110-minute deadline.
A broader claim supersedes narrower claims without deleting them.
After each run finishes, the gate rereads the ledger and waits for any
replacement under the original deadline, including a platform run
superseded first by mobile and then by all products.
Their finalizers may still record their own results. A later joint failure
prevents reuse of those older receipts.

An exact in-flight full check can supply release evidence. During a normal
batch, another source can start package checks. A package result recorded
under an active batch carries the original tenth merge in `overlap`.
That result cannot authorize publication while the same boundary is active,
including failed and recovering states. The release gate rereads the
ledger after waiting. Recovery and failure block new claims. Full results
supersede package records at their own source. A late finalizer cannot
replace a newer claim or move the cursor. See the bounded
[concurrency model](../../formal/release-acceptance/README.md).

- The workflow runs [Full checks](../../.github/workflows/full-checks.yml),
  [Formal checks](../../.github/workflows/formal-checks.yml), package
  acceptance, mobile acceptance, Nix flake and vendor checks against that
  source, alongside the full [Desktop DesignSpec pixel suite](../../.github/workflows/desktop-designspec.yml).
  All seven workflow calls must succeed. DesignSpec builds its own race
  binaries under a separate artifact name so it can run alongside Full checks.
- Formal checks verify every registered model, replay expected traces and run
  local protocol regressions on Linux. The workflow retains reports and
  failure evidence for 14 days. A manual run of **Formal checks** verifies
  the chosen revision without advancing the batch cursor.
- On protected upstream `main`, batch pushes, schedules and manual dispatches
  use disposable MacBook VMs for ARM64 packaging and signed-update acceptance
  checks. Manual runs of the package and full workflows use the
  same roles. Each job checks out the selected source. The controller admits
  one job per run, attempt and role (`pkg`, `updates` or `memory`). Packaging
  uses a headless guest. Updates use a graphical login so LaunchServices
  can reopen the restored app. The update test uses fixture keys. Batch jobs never receive distribution signing or publication credentials. Set
  `UNIC_MACBOOK=off` to select hosted runners for new jobs.
- A failed batch stays active and blocks new release acceptance.
  [Release Gate](../../tools/ci/release_gate.py) checks existing evidence
  before waiting on an active batch. A previously verified source can
  proceed when the batch covers a later merge. The original tenth merge
  remains the boundary during recovery. The gate still checks the recorded
  workflow and attempt. It preserves the failed batch and cursor.
  Ordinary PRs and repair PRs can still merge.
  A separate job on `main` opens a GitHub issue with the ten PRs, failed run
  and recovery instructions. It labels the issue `ci:batch-repair`, `bug`
  and `status:triage`.
- The original tenth merge identifies the issue across recovery attempts.
  The controller stores its number in the batch. If publication is interrupted,
  subsequent pushes and scheduled runs look for the marker in open and closed
  issues created by `github-actions[bot]` before retrying. They also detect a
  stopped run that missed its finalizer.
  Neither an issue API failure nor closing the issue clears the release block.
- After merging the repair, dispatch **Ten merged PRs** on `main` with
  `release_source` empty. Recovery checks the repaired tip. Success clears
  the active batch and advances the cursor only to the original tenth merge.
  Later PRs, including the repair, count toward the next batch. Dispatching
  **Full checks** alone cannot update the ledger.
- To confirm recovery, check the ledger revision written by the successful
  `record` job. `last.first_failure` and `last.repair_issue` retain the original
  failure and issue. The `gates` entry for the repaired tip identifies the
  successful run and attempt, even when GitHub reruns only failed jobs.

At 16:00 UTC daily (00:00 Asia/Shanghai), the same controller checks the
scheduled `main` SHA, even below ten merges. It skips all seven workflows when
`gates` has a successful record including formal checks, Desktop DesignSpec and iOS pixel evidence for that exact SHA and GitHub confirms the
trusted run, controller SHA and attempt. A packaging record, an ancestor with
identical content or an unsuccessful run cannot satisfy this daily check.
A standalone **Full checks** run covers only one of the seven workflows.
Daily Alpha remains scheduled for 01:00 Asia/Shanghai. Each product reuses
a verified full result for the same SHA without dispatching packaging again.
Scheduling times do not guarantee that the earlier run has finished.

The daily run uses the batch cursor as its comparison base and requests all
checks if the cursor equals the tip. A successful daily run or verified reuse
of the exact SHA advances the cursor to that checked commit. The next batch
counts ten merges after it, including merges that landed while the daily
checks ran. This reset preserves the completed batch count and the last
ten-PR audit record. A stale run cannot move the cursor backwards.

An unresolved batch pauses the daily run and new batch claims. Daily
failures and cancellations leave the cursor unchanged and remain eligible
for a later retry. Only a failed ten-PR batch opens a batch repair issue.

Release workflows call **Release Gate** with the candidate SHA and packaging
intent. The gate emits the exact accepted `source_sha`. An explicit
`release_source` on **Prepare Release** can reuse that SHA after later merges.
The gate rejects stale or superseded workflow attempts. When no verified result covers the request, [the gate](../../tools/ci/release_gate.py)
dispatches `batch-checks.yml` on `main` with `release_source` and `release_intent`.

The [batch controller](../../tools/ci/pr_batch.py) selects the jobs from the
product chosen in Prepare Release. The merge workflow reads the same product
from the validated release branch. Publication and promotion use that product
again when checking the source.

| Intent | Callers | Required checks |
|---|---|---|
| `cli` | CLI release and promotion | CLI packaging, upgrade, local npm publication and headless E2E |
| `desktop` | Desktop release and legacy upgrades | Package acceptance, Desktop DesignSpec, Nix flake and vendor checks |
| `ios` | iOS release, promotion and App Store submission | Mobile preflight and iOS native tests with a source-bound pixel receipt |
| `android` | Android release and F-Droid submission | Mobile preflight and Android native tests including emulator pixels |
| `harmonyos` | HarmonyOS invitation release | Invitation release preparation and metadata validation |
| `mobile` | Combined mobile release | Both native platforms and HarmonyOS invitation checks |
| `both` | Manual acceptance with a release SHA and no product selection | All products |

The native matrix contains only the selected platforms. Its preflight collects
tests for those platforms. Only iOS runs the iOS coverage check. Each selected
job must succeed and each unselected job must be skipped. Desktop requires
`desktop_designspec: true`. iOS requires `ios_pixels` equal to the verified
source SHA. Combined releases require all evidence for the selected products.
The global batch block applies to every row, including CLI.

The iOS pixel and native suites run sequentially on separate fresh simulators
with the same verified application. This avoids relying on Settings to rediscover
the paste permission entry after an uninstall and reinstall.
The native iOS artifact includes `interactions.json` next to `pixels.json`
so offline replay can verify the interaction inventory digest.

The acceptance subset of Full checks, Formal checks and the standalone mobile Engine
job run in ten-PR batches and daily verification. A dispatch without a release SHA always uses
the batch rules, including during recovery. Release checks leave the cursor
and count unchanged. Only a full record with `formal: true`, `desktop_designspec: true`, the same batch base and
verified source or metadata-only descendant can satisfy a ten-PR batch.
An hourly or push run that exits below ten merges supplies no evidence.

Replay the batch transitions and Linux trigger checks offline with
`python3 -B tools/ci/pr_batch_e2e.py`. Inspect `.build/pr-batch-e2e.json`.

#### Retrying a failed test

Use **Re-run failed jobs** on the original run to keep successful builds.
The test job downloads its dependencies from that run and executes the
selected tests again. Review the original failure alongside the new evidence.
A new run or a different source requires a fresh build. If an artifact expired,
rerun its producer and dependent jobs. Never substitute an artifact from
another run.

The [Go test builder](../../tools/ci/pr_test_build.py) compiles the planned
root race packages once for core and selection comparison. The independent
audit compiles its own inventory. Each execution verifies the run, source,
toolchain and binary hashes, starts fresh processes in the package directories
and records test2json events. Go still handles packages without test files.
Desktop UI and DesignSpec share test executables. Each native target and
the six nightly isolated shards use the Desktop runner's verified build.
Headless tests keep the production and tagged fixture programs separate.
Tests of packaging, alternate build tags and synthetic protocol versions
still construct their own inputs.

#### Full checks and independent workflows

The [planner](../../tools/ci/pr_changes.py) requests broad coverage for
every batch. It includes intermediate changes even when later commits
restore the file. Desktop smoke adds affected isolated cases to the
curated suite. Without a verified batch range it includes all isolated
cases. See the [Desktop E2E contract](../contracts/desktop-e2e-contract.md).

Ten-PR batches, recovery and daily verification call Full checks with
`acceptance: true`. Schema validation, root Go race tests, Desktop UI race
tests, headless and Desktop smoke E2E, Linux metadata, release checks and
their evidence report remain required. The plan marks excluded jobs as
skipped. Missing required receipts or failed product tests block acceptance.

Standalone Full checks run nightly at 19:43 UTC and on demand. They also
check workflow rules, test selection, lint, docs, CodeQL, DesignSpec and
[memory and latency](desktop-benchmark.md#fixed-native-memory-checks).
Either Desktop or daemon memory selection also starts the Windows
[Quick Panel gate](desktop-benchmark.md#fixed-native-memory-checks).
The evidence job checks its outcome and the workflow retains the
`quick-panel-memory` artifact even on failure. Release acceptance skips it.
The daemon memory selection also runs a Linux, macOS and Windows matrix
for isolated clipboard capture, allocation budgets, API submissions and
automatic clipboard-to-clipboard sync. Scheduled runs exercise both sync
paths for at least 30 minutes each. Linux also exercises the shared
mobile bindings on the host.
Nightly strict lint compares against the first-parent revision from 48 hours
earlier to cover scheduling delays. Manual runs include the independent race audit. The nightly run relies on
its separate daily schedule. These runs report failures independently and
cannot update the batch ledger. React Doctor stays in PR checks. Use the [timing guide](../../tools/ci/actions-trace.md) to separate
queue time from execution.

Independent triggers still apply. Repository docs run on `main` pushes.
Build CLI and Release checks retain their path filters on `main` pushes
and support manual dispatch. CodeQL also runs weekly and on demand. Mobile and Nix flake checks retain weekly runs.
The [race audit](../../.github/workflows/go-race-audit.yml) also runs daily
at 18:23 UTC and on demand. Nightly Desktop acceptance, scheduled benchmarks
and release-specific gates keep their own schedules or release events.

The [Ubuntu preparation action](../../tools/ci/pr_linux/action.yml) reuses
downloaded packages by hosted image version, architecture, dependency profile
and installer revision. The nightly Desktop suite and independent race audit
populate the desktop and font caches on the default branch. An installed
profile requires no network. The batch smoke builder primes the cache for its
consumers. On a hit the installer verifies archive checksums, installs the
local files with dpkg and checks the complete requested profile. A cold or
unusable cache uses bounded mirror downloads. The shared installer is a root race input even though it lives in
the Desktop tree.

Full checks compile the Desktop UI race test executable once per candidate.
The UI and DesignSpec shards download it from the same workflow run, start
separate processes in the package directory and stream results through
`go tool test2json`. Standalone DesignSpec shards share one compilation from their selected
source. Batch smoke builds the race-enabled Desktop pair, CLI and fixture daemon
once. Each shard verifies the source, toolchain and binary identities, then
copies programs into private installations. Different tag sets still build
independently. The smoke timing table assigns each selected case to exactly
one nonempty shard. Receipts must agree on the shared binary digests.

Go receipts record package and top-level test seconds. The
[Engine executor](../../tools/ci/pr_engine.py) enumerates the compiled
binary and partitions its tests over three processes. The slowest tests
in the [timing sample](../../tools/ci/pr_engine_timings.json) go first.
New tests receive a one-second weight. The wrapper preserves detector and
timeout flags, forwards every worker's output to the Go test driver and
fails on any worker failure. The independent audit checks each worker's
read log and combines observed inputs. Scheduled audits retain the original
single-process execution. No selection approval follows from timing data.

The [UI build](../../.github/workflows/full-checks.yml) compiles the main
window and Quick Panel race binaries together. Their DesignSpec tests run
in separate processes from their own package directories. The popup
contracts belong to the main window. Core selection includes the ordinary
Quick Panel tests. Each design receipt accounts for every participating
package and shares one set of interaction IDs.

The [DesignSpec partitioner](../../tools/ci/pr_design.py) assigns each
registered contrast scene with both themes to one of three contrast shards.
The [scene timing sample](../../tools/ci/pr_design_timings.json) sums both
themes per scene. A new scene gets the largest recorded weight. The interaction shard runs all remaining
contracts. The evidence checker reconciles scenario IDs and pass outcomes
with the registry. It records scenario times without exporting arbitrary
subtest names.

##### Test receipts and partial reruns

The [inventory](../../tools/ci/pr_inventory.py) reads the Go race build inputs and
uses the Go parser to enumerate top-level tests. The Desktop runner owns
case IDs and shard assignment. The [report](../../tools/ci/pr_evidence.py)
checks Go JSON results and Desktop smoke manifests against that inventory
and verifies dependency job outcomes. Each report shows the planned shards, observed results and missing outcomes. Missing or unexpected tests fail
verification. Explicit test skips are separate from missing results. Other
jobs retain job-level evidence.

A partial rerun can carry a successful receipt from the same candidate and
workflow run. The [receipt check](../../tools/ci/pr_comparison.py) requires
both records to show success with identical job names, start times and finish
times. The original execution must have finished before GitHub created the
copied record. Keep the original receipt and exclude the copy from rerun
timings. A new execution needs its own receipt. See the Actions summary and
`pr-test-report-<attempt>` for the JSON and Markdown results. Run `python3 -B tools/ci/pr_evidence_e2e.py` to replay the local report
checks on two real packages.

Use the [runtime inputs](../../tools/ci/pr_owners.json) for tests that read
files outside their package or build executables. Each owner is a package
directory, `job:headless`, `job:desktop-e2e`, `job:bench_memory` or `job:quick_panel_memory`. `inputs` are tracked files or trees with a
trailing slash. `builds` are executable package directories. Changes to a
binary's production dependencies reach its process consumers. The existing
Desktop registry owns scenario IDs. Run
`python3 -B tools/ci/pr_selection_e2e.py` to replay ownership checks.

The [source scanner](../../tools/ci/testinventory/inputs.go) inspects active
Go test files. Resolvable cross-package paths and build targets require an
owner. A parent test that opens a nested package's files must declare the
dependency. A tree declaration covers the directory and its contents.
Unknown file reads and commands retain the consuming package within
the existing scope. The report records source locations. An invalid declaration
requests broad execution and fails verification. Unbuildable inventories and
inconsistent native catalogues fail detection. Source scanning cannot infer
the meaning of assertions or every runtime read through a helper.

The [Engine review](../../tools/ci/pr_engine.py) binds all top-level
`engine/*_test.go` sources to the declared runtime files and build
targets. Review includes test helpers, the `go list -deps .` boundary
check, child copies of the test executable, private temporary files
and environment-gated workers. The package graph includes the real
Link Preview executable and its imports. The input list includes its
schema, the Lua examples and the original-image fixtures, which also
belong to `internal/nativeboard`.

During an independent full run, the Go test driver records Engine file
operations in a private temporary directory. Every declared input group
must be opened. An unexpected repository read or missing evidence fails
the audit. Publish only the declared groups and counts. The Go log
cannot observe arbitrary system calls or child-process reads. Keep
process targets explicit and verify their callers separately.

The [impact calculation](../../tools/ci/pr_impact.py) tracks production
imports through callers. Test imports and test embeds stop at their owner.
The comparison checks a subset against broad coverage on the same candidate.
Review excluded failures and differences in test results and skips.
Run `python3 -B tools/ci/pr_impact_e2e.py` to check compiler inputs against
test binary dependencies. Run `python3 -B tools/ci/pr_checks_e2e.py` to replay
workflow selection.

#### Independent merged PR audit

The [PR checks audit](../../.github/workflows/pr-checks-audit.yml) and [manual skill](../../.agents/skills/unic-pr-checks-audit/SKILL.md) share the [ci-audit-state ledger](https://github.com/UniClipboard/UniClipboard/tree/ci-audit-state). On main pushes, daily and on dispatch, automation checks for the next multiple of ten merged PRs. Manual runs can review part of that group early. Both take the oldest unreviewed main merges in merge-time and PR-number order. Three early reviews leave seven for the automatic run.

The ledger branch contains only audit data. Each write requires its previously read branch tip. The collector reserves the PR numbers in `cursor.json` before requesting diffs. An abandoned claim expires after 30 minutes. A saved review resumes without calling the model. Issue publication requires a separate reservation and checks the batch marker across open and closed reports. An uncertain submission without a matching issue requires manual reconciliation as described in the skill. The final commit advances the cursor and adds `batches/NNNNNN.json` together, including PR numbers, head SHAs, run attempts, review time, findings and optional issue URL. Restore a missing branch from its confirmed tip before resuming. Labels carry no progress data.

The workflow sends bounded diff excerpts, final-head job attempts, current CI rules and triage context to the configured Responses endpoint using `CODEX_API_KEY`, optional `CODEX_API_ENDPOINT` and `CODEX_MODEL`. The model has no tools. Validated findings produce one triage issue per batch with `ci:pr-checks`, `enhancement` and `status:triage`. Clean reviews advance without an issue. Temporary evidence artifacts expire after 30 days. Run `python3 .agents/skills/unic-pr-checks-audit/scripts/replay.py` for an offline replay and inspect `.build/pr-audit-replay.json`.

### Package and security checks

Package process acceptance runs the GitHub, R2 transport, and 11-channel `dispatch-package-releases.yml` step replay (via `e2e/packaging/product_dispatch.py` with an isolated `gh` shim validating run/attempt inputs, AUR-only `publish_binary=true`, and failure propagation) on the Ubuntu runner with GitHub CLI installed. It uploads the transport receipt with the GitHub release checks. The Linux containers run format construction and package lifecycle checks when selected.

The repository CodeQL workflow uses the `code-quality` query suite for C#, Go, Java, JavaScript/TypeScript, and Python. Go uses autobuild. Buildless Java analysis excludes Kotlin. Review its SARIF results in GitHub Code scanning. Keep GitHub-hosted Code Quality disabled while this workflow is active to avoid duplicate analysis.

### CLI publication and promotion

CLI assembly copies the [npm README](../../tools/release/npm/README.md) into the root of `@uniclipboard/cli` before running `npm pack`. Platform packages contain the native binaries and omit this README.

`release-cli.yml` supports alpha and direct stable publication. When `candidate_run_id` is supplied, the CLI record job acquires the canonical candidate directly. Otherwise the workflow checks for a durable record for the selected version/build and restores its exact package files when it exists. It awaits the reusable build when no record exists. It stages the manifest and packages in a draft GitHub release before publishing to npm. The product tag is `cli/v<version>-build.<number>` and must reference the accepted source SHA. Existing assets are compared and never overwritten. Incomplete staging fails before npm publication, and recovery requires the original candidate artifacts.

Public npm operations require clean source, GitHub Actions OIDC and npm with dist-tag OIDC support. Every package must authorize the exact release and promotion workflow identities. Packages may require an initial owner-controlled bootstrap before trusted publishing can be configured. Configuration is a deployment prerequisite, not proof supplied by local acceptance.

Publication validates every local archive and every existing registry version before the first mutation. Up to three platform npm mutations (`publish` or `dist-tag`) run concurrently, while all platform packages poll registry read-back concurrently so asynchronous registry processing does not block remaining uploads. The main package runs only after every platform's integrity and tag pass registry read-back. A tag write is required only if the tag differs from the selected build. Platform worker results are recorded in manifest order. A durable record becomes public only after a real availability receipt passes validation.

`promote.yml` currently offers CLI only. It downloads the requested durable manifest, verifies all existing npm package integrity values and moves the exact package set to `latest`. It does not rebuild, pack or upload. It retains alpha. Both mutating workflows share one CLI concurrency group.

Registry reads request cache revalidation. The controller polls for each package
version and each required tag update with a separate 15-minute deadline.
A visible package version with conflicting integrity fails immediately.

Retries preserve exact identity and reject integrity conflicts. An older build cannot replace a newer selected build. Known v1 alpha/beta/rc tags may advance only to a strictly higher product version. Unknown or same-base legacy tags require review. npm changes across packages are not atomic; a partial failure has a failed receipt and can be retried with the same candidate. External writers outside the workflow concurrency group remain an operational constraint because npm does not expose a compare-and-swap tag API.

### Alpha release timing and caches

Measure each product from its own dispatch to its public read-back. Include runner queues, retries and required upgrade acceptance in the P95 target of under 20 minutes. Desktop Alpha includes its private six-target build of `unic` and `unicd`, signing and legacy upgrade checks. Standalone CLI timing includes FreeBSD VM startup and npm read-back.


CLI assembly, publication and promotion share the pinned npm download cache. Desktop delivery uses the pip cache keyed by its requirements. Linux Desktop packaging restores downloads per target and tool lock, reusing entries for unchanged SHA-256 values. The installer checks every download against the current lock, including cache hits, and replaces corrupt entries with verified bytes. Publication still uses the accepted immutable candidates and destination read-back.

## Accepted CLI acquisition

`tools/release/cli_candidate.py` acquires the exact `cli-npm-candidate` artifact from a successful canonical Build CLI run in this repository. It checks workflow identity, source SHA, product identity, the complete declared matrix, native receipts and [package digests in the CLI manifest](../contracts/release-contract.md#cli-manifest-and-receipt-fields) before changing a Desktop lock. `--require-macos-signing` rejects unsigned macOS component builds.
The optional `cli_artifact_run_id` records the immutable acquisition source for pre-publication construction. Desktop channel promotion requires its own delivery and acceptance evidence.

## Invariants

- Product version and build number identify immutable bytes. Channel selection is external metadata.
- A CLI candidate contains the complete declared target set before publication.
- Required packages have exact dependencies and verified SHA-256/SHA-512 identities.
- Missing, conflicting or incomplete candidates fail before a main package channel advances.
- CLI never registers with FlareRelease.
- Promotion never reconstructs accepted packages.
- Production availability requires destination read-back. A local fixture is separate evidence.
- PostHog linker values and release credentials retain the existing host/token validation.

## Code map

| Path | Responsibility |
|---|---|
| `release/products.toml` | Product metadata and CLI target matrix. |
| `internal/releaseinfo` | Early executable build identity output. |
| `app/service/cmd/unic/main.go`, `app/service/cmd/unic/init.go` | Business-command initialization gate and explicit profile initialization. |
| `app/service/cmd/unic/migrate.go` | Offline help and in-process history import. |
| `internal/localpaths` | Shared v1 source location without directory creation. |
| `tools/package` | Go CLI builds/aliases, exact Desktop staging, native formats, channel definitions and repository construction. |
| `tools/release/release.py` | Assembly, native smoke, npm publish/promote and durable build records. |
| `.github/workflows/build-cli.yml` | Native CLI target construction and acceptance. |
| `.github/workflows/publish-desktop.yml` | Desktop planning, bundled binaries, delivery and promotion. |
| `.github/workflows/release-cli.yml` | Candidate recovery, reusable build and npm publication. |
| `.github/workflows/promote.yml` | Exact npm build promotion. |
| `e2e/release` | Real Go/npm processes, disposable registry and GitHub command fixture. |

## Verification

Use Node 22.23.4 or a supported newer version, Python 3.11+ and the Go version from `go.mod`.

```sh
python3 e2e/release/run.py
cd .cache/release-e2e
shasum -a 256 -c SHA256SUMS
```

The report records source hashes, process observations and assertions. Acceptance keeps no installed package or binary archive. The GitHub command fixture verifies orchestration order and exact-byte recovery; it does not verify real GitHub API behavior.

### Daily Alpha replay

From the repository root, replay the daily Alpha decision and PR merge gate
with a local Git repository and GitHub command fixture. Each run saves a
separate JSON receipt.

```sh
mkdir -p .artifacts/daily-alpha &&
  out=$(mktemp -d .artifacts/daily-alpha/run.XXXXXX) &&
  python3 -B e2e/release/daily_alpha.py --receipt "$out/receipt.json"
```

## Gaps

A PR preview cannot verify batch ledger writes or recovery on `main`. Static discovery cannot prove coverage of every
dynamic process or the adequacy of assertions. See the [execution evidence](../exec/0074-test-selection.md).

Stable advancement requires the exact Desktop acceptance and publication receipts described above. Each distribution format has its own availability and acceptance evidence. Native sandbox GUI, package refresh and real-OS clipboard, file and network acceptance remain separate checks.

Mobile candidate builds, simulator runs, production signing, Store upload and rollout each have their own acceptance gate. The [mobile release preparation receipt](../exec/0031-mobile-m5-receipt.md) records candidate builds and simulator observations. The [iPhone receipt](../exec/0031-mobile-m2-receipt.md#ios-physical-device-acceptance) records the physical-device scenarios tested so far.

Exact interface requirements are in the [release contract](../contracts/release-contract.md). Process ownership remains in the [headless architecture](headless.md).
