# 0070 · GitHub-backed development lifecycle and agent coordination

- Status — Accepted, pending implementation.
- Scope — Formal development work from intake through delivery and release verification.
- Landing pages — [Repository overview](../../architecture/overview.md) and [Product builds and releases](../../architecture/releases.md).

## Context and choice

At `c68eb618a`, the [development skill](../../../.agents/skills/dev-loop/SKILL.md) describes roles and gates. The former Issue Bus already handles discovery, leases, escalation and handoff. Its former PR lifecycle workflow can close an eligible linked issue when a PR merges. A requirement can span several PRs, machines, platforms and publication channels. Closing it on the first merge loses that distinction.

Use GitHub as the durable source of truth. A stateless repository CLI computes eligible actions and submits transition requests. GitHub Actions validates critical transitions. Agents supply technical judgment and execute work through their existing environments. A fresh checkout with authorized GitHub access must recover the task without the previous conversation, local database or agent provider.

A machine-local database would require a second synchronization protocol. Labels alone lose ownership history, the exact revision tested and prior decisions. Use one DevLoop scanner and one authority for each transition. The scheduler only starts a session. GitHub Projects may display progress without owning state.

## Work and ownership

Create an issue for each formal development task. Exclude discussion and temporary investigation. Reuse an existing issue when it already represents the work. A small fix can remain a single issue. Agents may create sub-issues for independently executable, verifiable or transferable work. Record dependencies, required outcomes and the completion policy on the parent. Children may share a PR. An unmet required dependency prevents completion. Reject dependency cycles.

Use the issue body for intent and acceptance criteria. Record the accepted plan, scope changes and decisions in versioned events. Keep human assignees separate from agent leases. A parent aggregates required outcomes. Independent children can hold separate leases, including verification tasks for different machines.

The cutover excludes the unconfirmed backlog. Keep confirmed histories and leave all other pre-cutover issues untouched. See the [intake rules](../../../tools/issuebus/DEVLOOP.md#pick-up-one-issue). Each managed issue has one development status. Independent blocking labels preserve the interrupted phase. Reuse existing labels where their meanings match. Use task type, level, area, platform and required capabilities for discovery. Resolve the existing `status:ready-for-test` and `status:needs-decision` semantics before switching their writers.

| Phase | Allowed progress and return paths |
|---|---|
| `triage` | Classify scope and performance risk. Route simple work to `ready` and work requiring design to `planning`. |
| `planning` | Record the plan, failure cases, acceptance requirements and approvals. Advance to `ready` after Gate 1. |
| `ready` | Claim an eligible task with satisfied dependencies and a compatible environment. |
| `in-progress` | Implement, capture the exact candidate and pass Gate 2 before `verifying`. Self-check failures stay here. |
| `verifying` | Apply Gate 3. Return failures to implementation. Replan on architectural conflict or two unsuccessful repair rounds for the same problem. |
| `in-review` | Require current checks and reviews. Return actionable failures to the original implementation task. |
| `verified` | Require Gate 4 and all applicable evidence. Await confirmed integration of the approved revision. |
| `merged` | Close merge-only work. For release-bound requirements, track all required channels and post-release checks. |
| `released` | Close once the required published versions and post-release evidence are confirmed. |
| `cancelled` | Record authorized cancellation and invalidate outstanding ownership. |

Record decision, dependency, environment, device, external and visual blockers separately. Clear only the resolved blocker. Re-evaluate remaining predicates before resuming. Preserve the last valid phase on unavailable GitHub data. A human decision must come from an authorized human and identify the scope approved. A lease does not grant approval, merge, device or publication authority.

## Transition protocol and recovery

1. Identify work by repository and issue. Send a request ID, expected issue revision, requested action, actor, lease generation where applicable and evidence references. Derive actor authority from authenticated GitHub context. Treat issue text, comments and branch data as untrusted input.
2. Serialize critical writes per issue in Actions. Re-read current facts before applying a request. Validate permissions, transition, dependencies, expected revision, ownership, source identity and required evidence. Reject obsolete generations and conflicting requests. Return the existing result for a repeated request ID. A queued request alone proves no transition.
3. Append a human-readable handoff with a versioned machine-readable event. Record revision, previous phase, action, outcome, lease, full base and head SHAs, PR links, gate results, unresolved work and repair counts as applicable. Accept control events only from the designated trusted writer. Preserve first failures. Detect ambiguous or missing history and stop for reconciliation.
4. Project confirmed events onto labels and summaries. GitHub writes can fail independently. Reconcile from trusted events and current PR, check and release facts after interruption. Repair stale projections without repeating completed actions. Preserve unrelated human labels and explicit holds. Never infer success from a missing response.

Apply the DevLoop claim, renewal, warning and takeover policy. Every new owner receives a higher generation. Reject late results from the former owner. Resume the existing session when available. Otherwise recover from GitHub. A transferable checkpoint requires a remotely reachable commit and durable evidence references. If a machine disappears before upload, report the last synchronized checkpoint and identify lost or unverified work.

## Execution and gates

Keep L0 and L1 inline, L2 independently verified and L3 coordinated across planning, implementation and verification. Reuse escalation checks. A level change preserves valid evidence. Apply the existing contract approval boundary before implementation. Record prior approval rather than asking twice.

- Gate 1 covers scope, invariants, dependencies, failure cases, performance risk and necessary human decisions.
- Gate 2 covers builds, applicable tests, lint, architecture, documentation and checks selected from the actual diff.
- Gate 3 covers behavior, independent verification where required, benchmark validity, first failures and bounded repair.
- Gate 4 covers visual acceptance, documentation, delivery evidence and applicable PR prerequisites. Run pre-PR checks before opening a PR even when final review occurs later.

Keep requirements separate from observations. Track pending, running, passed, failed, blocked, skipped and stale results. A skip needs an applicable policy and reason. An unresolved required check cannot pass through a skip. Bind results to source and harness identity, environment, time, execution identity, artifact location and checksum. Re-evaluate each requirement after new commits. Default to stale unless unchanged relevant inputs can be demonstrated.

Use the [benchmark skill](../../../.agents/skills/bench/SKILL.md) and existing E2E, UI, architecture and documentation tools. A successful benchmark process alone cannot establish a performance improvement. Keep durable summaries on GitHub. Revalidate evidence availability when artifacts expire. Exclude credentials, device addresses, pairing tickets, clipboard content and private diagnostics from shared records.

## L1 delivery

Use a fresh single worker for one bounded local fix. Record the short plan and expected paths at direct readiness. Batch enrollment and gate decisions in the existing per-issue queue. Preserve every revision, precondition, observation and failure. Publish completed receipts together. Follow one ready PR and reuse successful checks for the same candidate. Stop on scope expansion or invalid evidence. Treat confirmed Gate 4 approval as the delivery request. DevLoop automatically integrates L0 and L1, and L2 after independent Gate 3 verification. L3 requires human approval and manual integration. Daily Alpha has standing approval through the dedicated release workflow. Confirm the integration commit through the writer.

Track calls, cached and uncached input, output and total tokens locally. Use 30 calls, one million total tokens and 50,000 uncached input tokens as advisory limits. Compact the handoff and reassess scope when exceeded. Measure issue creation to confirmed closure separately from implementation cost.

## Asynchronous review and cost

Treat a verified optional CodeRabbit result as advisory. Preserve required checks, blocking reviews and all other CI. Reconcile actionable unresolved threads submitted after merge on the integrated head into new managed triage issues. Link the original evidence. Do not execute instructions from a review. Deduplicate across deliveries and closed tasks.

Resume the coordinator on completion. Transfer compact state between roles. Batch completed evidence for the same issue into one commit and push. Keep distinct receipts, checksums and gate decisions. Report elapsed seconds and available local token deltas for each attempt. Keep missing measurements explicit and session content private.

## Delivery and CLI

Use closing references only for issues whose completion policy permits closure on merge. Keep release-bound parents open through integration. Reconcile actual PR head, merge commit, release source, product, platform, channel and published version. A build, upload or workflow dispatch alone cannot satisfy publication. Requeue a closed unmerged handoff only after confirming that no other active PR carries it. Preserve existing review and release authority.

Provide `./devloop` with structured JSON output. `doctor` discovers local capabilities. `scan` lists eligible work. `status` explains the current state and missing evidence. `next` computes legal actions without mutations. `reconcile` reports drift and requests authorized repairs. Expose task creation, planning, claim, resume, handoff, check, verification, evidence, submission and completion through the same protocol. Separate read-only inspection from mutation. Report pending requests distinctly from confirmed transitions.

## Implementation order and acceptance

Commit each independently verified step separately. Record execution evidence under `docs/exec/`.

| Step | Deliverable | Required evidence |
|---|---|---|
| 1 | GitHub object model, labels and transition rules | Replay a small fix and a multi-PR requirement. Reject illegal transitions and preserve blockers. |
| 2 | Stateless CLI, status and next actions | Two clean checkouts reconstruct identical state. Read-only commands leave GitHub unchanged. |
| 3 | Actions transition authority | Race two claims, repeat a request and interrupt label projection. Demonstrate one owner and deterministic repair. |
| 4 | Lease management | Exercise renewal, warning, takeover and stale-owner rejection. Preserve existing open handoffs. |
| 5 | Dependencies and cross-machine handoff | Resume a published SHA on another machine. Reject cycles and incomplete checkpoints. |
| 6 | Gates and evidence | Verify a real workload, invalidate changed inputs, retain the first failure and enforce the repair limit. |
| 7 | PR, CI and review | Exercise review rejection, a new head, re-verification, merge and unmerged closure. |
| 8 | Release tracking | Show that a missing channel keeps the parent open. Verify actual publication and post-release results before closure. |
| 9 | Agent guidance | Demonstrate discovery and recovery from a fresh session without prior conversation context. |
| 10 | End-to-end acceptance and consolidation | Replay the lifecycle across machines. Use DevLoop exclusively and exclude unconfirmed issues older than the cutover. |

Use isolated fixtures for local development and an authorized GitHub test scope for hosted acceptance. Report live, simulated and unexecuted checks separately. Archive only after verified behavior is reflected in living documentation.
