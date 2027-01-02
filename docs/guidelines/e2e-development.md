# Reusable end-to-end development

Use this standard for E2E work, runtime changes and device integration.
For prose-only changes check links and instructions. For tooling exercise the actual
command, including its failure path, without allocating unrelated devices.

## Before editing E2E tests

Read these rules before adding, changing or removing cases, fixtures, drivers,
runners or orchestration, including test-only work in platform or Engine packages.

1. Reuse existing code and remove proven redundancy first. Modify what remains
   before adding code. Apply rule 9 to every removal.
2. Give each capability one owning module. Use that owner from other suites.
3. Maintain one set of core acceptance assertions per user scenario. Run the
   same assertions for a single case and a batch.
4. Keep platform-specific operations in platform drivers. Make genuine differences
   in product behavior explicit in the expected results.
5. Define scenarios by roles such as sender and receiver. Bind roles to devices
   and private lab settings at execution time.
6. Preserve specialized capabilities of mature runners, including native input,
   actual paste, failure capture, cleanup and CI selection.
7. Add no configuration layer or abstraction without a demonstrated need.
8. Keep one controller for each workflow. Limit parallel implementations to
   equivalence checks during migration. Retire the old path once verified.
9. Before deletion, map each old case and caller to its replacement. Run both on
   equivalent inputs and compare endpoints, positive and forbidden outcomes,
   artifacts and cleanup. If a required comparison fails or cannot run, keep the
   original path and record the gap.
10. Consolidate the affected workflow before expanding its coverage. Reuse the
    verified path for new platform combinations.

Before choosing an implementation, map the change to the
[Runner, Scenario, Driver and Lab](../architecture/e2e.md). Inspect the
[nearest sample](../../e2e/samples/README.md) and its owning suite. Use the
[sample acceptance gate](../exec/e2e-consolidation.md) before migrating cases.

## Plan against the user action

Search [the catalog](../../e2e/CASES.md), the owning suite and the relevant contract
before editing. Trace shared code to its consumers. Include the reported platform,
direction, payload, settings and environment. Record observable success and forbidden
effects. Select one disposition per gap in the existing verification matrix.

| Disposition | When | Delivery |
|---|---|---|
| REUSE | A case already proves the entire claim | Cite its suite, selector and replay command |
| EXTEND | A case lacks a direction, fixture, failure or assertion | Add just that coverage in the owner |
| NEW | No existing case can express the behavior | Add the smallest runnable case using existing drivers |
| EXEMPT | Automation is infeasible or has no meaningful repeatable assertion | Document the limitation, manual steps, expected result, residual risk and required review |

Prefer the rows in order. Multi-device work defaults to a checked-in replayable case.
A busy host, missing permission, unavailable build or failed setup cannot justify EXEMPT.
Record the unexecuted claim as NOT_RUN with its blocker. Keep mandatory acceptance open.
Temporary exploration may establish a reproducer. Transfer repeatable steps to the suite
before delivery. An exemption never waives a mandatory check or human approval.

### Select the least costly environment that proves the claim

| Level | Required observation | Typical entry | Boundary |
|---|---|---|---|
| E1 | Isolated processes on one host | CLI, Headless | A directory clipboard says nothing about OS paste |
| E2 | Service traffic across distinct hosts | Real sync | Confirm machine count and path. No native UI claim |
| E3 | An installed app or native integration on one endpoint | Desktop native or Mobile | Software views and demo data alone cannot prove live integration |
| E4 | Both ends of an app workflow | Mobile-to-Desktop, two iOS simulators | Name actual device types, direction and final consumer |
| E5 | A property specific to physical devices or networks | Authorized dedicated lab | Require evidence of the physical transition and the resulting behavior |

Use several rows when the claims differ. A mocked node, an offline profile or two jobs
running separately cannot prove a live cross-device transfer. If a platform behaves
differently, preserve its contract in a separate expectation.

### Handoff template

For a [formal property](formal-verification.md#traceability), prefix the action
with its stable ID. Include the model case, Go selector and observable endpoint
in the existing row or link its verification matrix. Report model and endpoint
results separately. A TLC trace alone cannot satisfy an E2E claim.

Use the existing plan and receipt. Record one row per claim. Keep machine-specific
values in the private lab. Include the working directory, prerequisites, selector,
build choice and a copyable command using private variable names.

| Action and forbidden effects | Level, roles and input | Disposition, suite and command | Baseline and adjacent cases | Candidate result and evidence |
|---|---|---|---|---|
| Cancel directory preparation. No partial delivery | E2, two hosts and a directory fixture | REUSE, [directory catalog](../../e2e/real/README.md#directory-cli-catalog), run from root with the private lab below | Record first failure or baseline. Include fresh recovery | NOT_RUN until stage, cancellation, recovery and cleanup are observed |

For that example configure `scenarios = ["pairwise", "directory"]` and the required
directory sizes per the linked catalog. Confirm grants, permissions and exclusive access
before running preflight or deploying software.

```sh
go run ./e2e/real plan --lab "$LAB"
make real-e2e-doctor LAB="$LAB"
make real-e2e LAB="$LAB"
```

## Implement and exercise the case

1. Check source grants, device permissions and locks for every participant.
   Respect offline profiles. Use
   the suite's private lab inventory for coordinated hosts. Stop on lost locks.
   If safe exclusive access cannot be established, report the blocker.
2. Identify the candidate, installed binaries and roles. Use isolated profiles and
   deterministic synthetic fixtures. Preserve explicit pairing approval. Never reset
   a personal device or replace a user's clipboard to prepare a test.
3. For a fix capture the first failure on the base when safe. If the case is new,
   record the test patch separately from the product revision. For a feature record
   current behavior and new expectations. For refactors compare the same workload.
   Apply [benchmark guidance](benchmark-development.md) for performance claims.
4. Iterate through the suite's normal entry point. Wait for each observable transition
   with a deadline. For absence checks specify the observation window, initial state
   and event or count delta. A fixed delay cannot establish readiness. Require the
   expected cases to execute. Inspect skips and child results even on exit zero.
   Before a native tap or long press, wait for a departing sheet, toast or overlay
   to stop covering the target. Confirm the target is reachable in the current
   viewport and locale after dismissal; visibility alone is insufficient.
5. Run directly related regressions, including shared consumers and recovery paths.
   Preserve first failure evidence before cleanup. Stop owned processes and release
   locks on every exit. Record cleanup errors and deliberate retention. Isolate any
   retained fixture so another attempt cannot consume it. Identify owned resources
   before setup and check their state after an uncertain operation result. Give
   cleanup its own bounded context when the scenario context may have expired.
   Re-identify the active process after restart, then confirm process exit or bundle
   removal before deleting fixture state.
6. For new or materially changed multi-device cases require two independent clean
   executions by default. Use fresh outputs and initial state each time. Independent replay
   can supply the second. Explain any shortfall. For intermittent failures define the
   workload and sample count separately. Preserve every attempt and limit retries. A successful retry alone cannot
   close an unexplained failure.

## Review and retain

The verifier starts from the candidate and checked-in instructions without inherited
processes, personal paths or undocumented steps. Check the actual endpoint, negative
assertions, portability, independence and cleanup. Return missing coverage for repair.
Follow existing independent identity and re-verification requirements.

Keep scenarios, deterministic fixture generators, example configuration, replay steps
and catalog changes in Git. Retain the following in the existing run report or receipt.

- Case and run IDs, timestamp, base and candidate SHA, source and build digests.
- Role, OS, device type, workload, network conditions, time bounds and observed assertions.
- PASS for complete evidence, FAIL for a failed assertion or execution, NOT_RUN for an
  unexecuted claim. Include blocked and skipped rows separately.
- First failure location, attempts, elapsed time, cleanup and redacted artifact references.

Use `UNIC_E2E_OUT` for private output from the shared runner.
Follow the [UI evidence rule](../../.agents/rules/pre-pr-ui-evidence.md)
when applicable. Review screenshots and logs before publication. Never record clipboard
bodies, device addresses, credentials or pairing tickets in evidence. Keep device IDs,
private inventory and recovery data local.

Update [the catalog](../../e2e/README.md#maintain-the-index) with the change. Select
focused cases during development, related cases before delivery and suitable stable
regressions for existing CI or nightly suites. Record remaining coverage explicitly.
