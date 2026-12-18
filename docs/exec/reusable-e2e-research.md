# Reusable end-to-end testing in UniClipboard

Research snapshot, 2026-12-18. The inspected checkout was `c4a46a9ae91c78854c78cfd18f116910a96061dd`.
The local main tracking ref was one change ahead at `a0e0ec823`, including Desktop Helper and test changes.
The inventory below describes the checkout. It records source inspection and a read-only
resource probe. No device scenario was executed for this study.

## Decision and motivation

A successful one-off integration session can leave the next maintainer with only screenshots
and a description of the steps. The next regression then requires someone to reconstruct
the environment, actions and verdict. Make the scenario part of the change. The next
maintainer should be able to locate it, supply a private lab, run it on another revision
and determine the outcome without the original conversation.

Keep the existing runners and four DevLoop gates. Use the [development standard](../guidelines/e2e-development.md)
for decisions and the [catalog](../../e2e/CASES.md) to find the owning suite.
A common driver would duplicate platform code and obscure differences between a service
receipt, a clipboard write and a successful paste.

## Evidence from the repository

| Existing asset | What to reuse | Limit on the claim |
|---|---|---|
| [CLI](../../e2e/cli/README.md) and [case matrix](../../e2e/cli/MATRIX.md) | Real binaries, independent daemons, generated catalog with positive and forbidden outcomes | Directory clipboard on one host |
| [Headless](../../e2e/headless) and [Make targets](../../Makefile) | Production lifecycle, reconnect, upgrades and compatibility | Each opt-in platform test has separate prerequisites |
| [Desktop](../../app/desktop/e2e/README.md) | Named cases, smoke selection, timing-based shards, HTML evidence and recordings | View, process and native-window modes establish different facts |
| [Mobile driver](../../e2e/mobile/README.md) and [Expo](../../app/expo/e2e/README.md) | Explicit devices, isolated Release builds, deterministic locators, per-flow evidence | A demo flow cannot establish live delivery or physical background behavior |
| [Real harness](../architecture/real-machine-testing.md) and [prior acceptance](real-machine-harness.md) | Local, SSH and Parallels workers, frozen inputs, binary hashes, distinct-host checks, failure injection and cleanup | The sync suite uses CLI and service processes. Shared-host mode cannot establish physical diversity |
| [iOS latency](../../e2e/ios-sync-latency/README.md) | Two simulator roles, paced transfers, installed build verification and receipt timing | Foreground history sends on one Mac |
| [Mobile and Windows](../../e2e/mobile-to-desktop/README.md) | Pairing checks, mobile text and PNG, optional Paint and Safari paths, checksummed evidence | Specific disposable simulators and Windows ARM64 guest. Direction and application matter |
| [Sync path](../../e2e/syncpath) and [older two-host runs](../../e2e/twohost/README.md) | Reconnect and relay probes, historical receipts | Prefer the real harness for new host combinations |

The real harness already separates planning, preflight and execution. Its public manifest,
results, outcomes, report and checksums can survive cleanup. Keep the private recovery
inventory local. Preserve failed runs and distinguish interrupted cleanup from a successful teardown.

## Resource and delivery findings

The read-only probe reported two ready macOS hosts, one ready Windows host and one
unavailable entry. It listed UTM and Parallels guests, iOS simulators, an Android emulator
and physical mobile devices. This snapshot grants no access and predicts no future availability.

[DevLoop policy](../../.github/devloop.yml) selects three desktop and two mobile profiles
by path. A shared Engine change can affect all five platforms without matching any profile.
Each profile selects one capable host. Two independent jobs cannot demonstrate a transfer
between them. Let the plan specify behavior, DevLoop allocate eligible execution resources
and the lab controller coordinate participants. Preserve the private inventory and locks.

[PR checks](../../.github/workflows/pr-checks.yml) already include headless and conditional
Desktop smoke coverage. [Desktop nightly](../../.github/workflows/desktop-e2e-nightly.yml)
runs broader shards and collects timings. [Expo checks](../../.github/workflows/check-expo.yml)
include mobile preflight and emulator work. None of these jobs alone demonstrates every
cross-device path.

## Gaps and proposed workflow

The existing gates request evidence but did not consistently require coverage discovery,
a durable replay entry or review of test independence. Separate catalogs make duplicate
scripts likely. Fixed device assumptions, hidden setup, ambiguous acceptance levels,
uncoordinated device use and missing regression selection can make a passing run hard to reuse.

1. At Gate 1 identify the user action, failures, platforms and observable endpoint.
   Reuse, extend or add a durable case. Explain exceptional manual coverage.
2. At Gate 2 capture a baseline, iterate with the same case, run adjacent regressions
   and retain the first failure. Reset owned state and check replay in a fresh run.
3. At Gate 3 verify both product behavior and portability using the candidate revision.
   An independent replay can supply the second clean run.
4. At Gate 4 deliver product changes, reusable test assets and revision-bound evidence.
   Keep private inputs separate and retain the existing approval policy.

For example, a macOS copy that creates duplicate Android history entries needs a native
receiver check, an exact history delta and an observation window for reverse sends.
A service-level delivery receipt helps locate the defect but leaves those assertions open.
Parameterize sender and receiver only where product contracts agree.

## Rollout and cost

| Phase | Deliverable | Acceptance |
|---|---|---|
| 1 | Agent rule, operating guide, skill and gate instructions | A planner can specify coverage and a verifier can reject incomplete evidence |
| 2 | Cross-suite discovery and catalog checks | A maintainer can find existing assets, their boundaries and gaps. Stale references fail validation |
| 3, deferred | Extend actual cross-device coverage as changes need it | Prioritize bidirectional text and images, automatic versus explicit sends, echoes, reconnect, path changes, sleep and restarts. Coordinate exclusive access before adding shared labs |
| 4, deferred | Automatic impact selection and scheduled regression | Measure stability, runtime, capacity and missed cases before enforcing new blocking checks |

During development run the focused case. Use related regressions at Gate 2 and independent
risk-based replay at Gate 3. Keep cheap deterministic checks on PRs. Consider rotating
expensive platform combinations nightly, reserving physical network and long-running
workloads for dedicated windows and critical user paths for release candidates.
A future selector could combine changed files, behavior, incident history and platform
contracts, then invoke existing runners. No new scheduler, device pool or automatic selector
is assumed here.
