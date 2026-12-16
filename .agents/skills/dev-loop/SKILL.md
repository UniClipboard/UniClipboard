---
name: dev-loop
description: Use DevLoop for opening GitHub issues, manual and scheduled task pickup, recovery, implementation, verification and PR delivery in unic. Route one issue through L0, L1, L2 or L3.
---

# DevLoop

## Create a development issue

Follow [Create an issue](../../../tools/issuebus/DEVLOOP.md#create-an-issue). Fill the [agent template](../../../tools/issuebus/issue-template.json) in the reporter's language. Choose the type from the requested outcome. Preview the payload and use `./devloop create` to submit once. Return the URL and confirmed labels. For a creation-only request, stop here.

## Pick up one item

Run `./devloop scan` first. Use GPT-6 Luna (`gpt-6-luna`) for scheduled triggers. Never use the retired Issue Bus scanner, skill, comments or transitions, even if DevLoop fails.

1. If the scan returns `[]`, exit immediately. Report any scan diagnostics without exploring the repository or searching GitHub for more work. A partial scan cannot establish that the queue is idle.
2. Select at most one eligible item in scan order. Do not batch warnings, dispatch multiple issues or scan again for another item in this session. Only process a pre-cutover intake when the scanner verifies the current maintainer dispatch label. Never backfill or relabel issues yourself.
3. Follow the [DevLoop command guide](../../../tools/issuebus/DEVLOOP.md) for requests, confirmation, recovery, budgets, metrics and evidence. Check the issue scope, holds and required capabilities. A pending request does not confer ownership. Stop on conflicting or unavailable state.

| Scan action | Scope |
|---|---|
| `create`, `triage` | Use the guide to classify the report. Run L1 start once for fresh eligible work. Continue existing confirmed triage without creating another issue. |
| `unblock` | Run `./devloop recover NUMBER` once for the verified condition. Preserve manual holds and other blockers. |
| `warn` | Warn the current owner. Leave the lease with that owner. |
| `takeover`, `resume`, `claim` | Complete the indicated operation in the current session. Confirm the owner, revision and generation before dispatch. Recover the exact checkpoint on resume. |

## Delegate execution

After acquiring the lease, delegate the selected issue to an independent Lody child session. The intake session handles coordination only. A worker or role with an assigned issue must not scan or claim again.

- For a new worker, use `lody_session_create` with `modelId: "gpt-6.3-astra"` and `reasoningEffort: "medium"`. Use a separate worktree and branch. Keep the child linked to the parent for its final receipt. Do not use a shared-directory Tab or a standalone session for this worker.
- Send a self-contained brief with the issue, confirmed revision, generation, owner, reproduction, allowed paths, acceptance command, constraints and any checkpoint, PR or evidence links. Omit the parent transcript. Verify the source and lease before editing. Read [LESSONS.md](../../../LESSONS.md) and the applicable architecture, contracts and platform instructions.
- Request only a final receipt. End the dispatch turn and resume on completion. Do not poll Lody or GitHub. A dispatch acknowledgement cannot establish completion. Report a blocked dispatch without starting a duplicate worker.
- Reuse the original execution session, worktree and PR for recovery and repairs when available. Use the confirmed checkpoint if the session is unavailable. Preserve the first failure and identify any unverified work.

## Choose the execution level

| Level | Scope | Execution |
|---|---|---|
| L0 | Allowlisted documentation or translations | Use the short lane for eligible work. Verify content and applicable checks. |
| L1 | Local fixes or CI repairs without contract changes or complex UI evidence | One worker writes a 3–5 line plan, implements and verifies inline. Follow the [L1 fast track](../../../tools/issuebus/DEVLOOP.md#l1-fast-track) for eligible work. Never repeat an already confirmed claim. |
| L2 | Cross-module fixes or UI interactions with unchanged contracts | The worker plans and implements. Require a different authorized GitHub identity for Gate 3. |
| L3 | Decisions, public contracts, major cross-platform work or escalation | The worker coordinates Planner, Implementer and Verifier. Obtain user approval at Gate 1. Repeat implementation and verification for each independently testable slice. |

Use the standard DevLoop process for dependencies, shared ownership, multiple outcomes, releases, independent approval or expanded scope. Reassess scope before continuing beyond the advisory budget. Keep unrelated defects out of the change.

For role delegation, read Lody help and resolve role IDs with `lody_catalog(action="agent_roles")`. Use `lody_session_create` with `agentRoleId`. Roles that need the worker's uncommitted changes may share its worktree with `useCurrentSessionAsParent: true` and no `workContext`. Include the complete preceding handoff and relevant decisions. Resume the same role with `lody_session_chat` for rework.

### Performance checks at every level

Apply the [bench skill](../bench/SKILL.md) within the selected level. L1 performs these steps inline. For delegated work, include them in the relevant handoff.

1. **Planner** — Identify a user-visible operation and a cost that could change. For performance bugs, specify how to reproduce the symptom before fixing it. Record the starting commit, existing edits, workload, success condition and any coverage gap.
2. **Implementer** — Preserve initial evidence. Reconcile the planned workloads with the actual diff before delivery, including after intermediate commits. Address lasting coverage gaps and run the smallest applicable authorized comparison. Include the manifest and first failure location.
3. **Verifier** — Check that the workload exercised the changed behavior, validated its result and measured the intended cost. Check both source identities, sample sufficiency and verdict. Report skipped or blocked work separately. A successful quick run cannot establish an improvement.

## CI and delivery gates

Before editing, configure `lody_automation` in the execution session. Set `autoDeliver.fixCi: true` and `autoDeliver.merge: false`. Confirm both with `settings`. Link the PR to that session with `lody_session_manage` using `pr_link` if needed. Report any configuration or linking failure. Resume that session for CI failures and actionable review feedback.

1. **Gate 1 — Plan and approval.** The read-only Planner records invariants, failure modes, implementation steps, acceptance criteria and a verification matrix. Stop for unsafe reproduction, material design disagreements or `NEED_USER_DECISION`. Present reproduction evidence, affected clauses and the proposal before any public contract change. Wait for explicit user approval.
2. **Gate 2 — Implementation and preflight.** The Implementer follows the approved plan and reports the diff, build, applicable tests and evidence. Run affected Go packages with `-race`, run `go run ./tools/docscheck` and check the actual diff with `python3 -B tools/issuebus/shared.py check-escalation --base origin/main`. Use the higher of the planned and detected levels. Preserve all hooks. Return incomplete checks or unauthorized deviations to the Implementer.
3. **Gate 3 — Verification.** Give the Verifier the failure modes, acceptance matrix and implementation report. Audit the diff and run the authorized platform E2E checks. Record reproducible evidence. Return failures and the first failure path to the Implementer. Require independent re-verification after each repair when a Verifier is assigned. Stop after two failed repair rounds or immediately on an architectural conflict. Return to the Planner or escalate to the user.
4. **Gate 4 — Visual approval and delivery.** Show key screenshots inline with `lody_upload` using `kind: "images"`. Require explicit user acceptance for visual approval. Distinguish `PASS`, `FAIL` and `NOT_RUN`. A build cannot establish native or device acceptance. Confirm each gate separately against the candidate revision.

### PR and merge rules

- Before any PR, including a draft, complete [documentation preflight](../../../CONTRIBUTING.md#submit-a-change). Update live architecture or contracts for behavior changes. Include required `Docs-Verified` trailers. Use [maintain-docs](../maintain-docs/SKILL.md) for completed decisions. Run [docs-site-reviewer](../../agents/docs-site-reviewer.md) under the [site review rule](../../rules/pre-pr-docs-site-check.md).
- For [mobile UI changes](../../rules/pre-pr-mobile-ui-evidence.md), capture local simulator or device evidence before opening the PR. Attach it immediately afterward with `gh pr comment PR --attach FILE`. Keep the PR in draft pending visual approval.
- Follow the [DevLoop merge policy](../../../tools/issuebus/DEVLOOP.md#merge-policy). Declare the minimum level at enrollment. Use one ready PR after preflight for eligible short tasks. Reuse an existing PR. Include `Refs #NUMBER` and verification results. Avoid closing keywords. Only submit `approve` when ready for immediate delivery. DevLoop merges L0–L2. Leave L3 for explicit human approval and manual integration. The Daily Alpha workflow has standing approval. Never enable a separate automatic merge or use labels to request one.
- Watch the applicable CI run by ID. Preserve first-failure logs and artifacts. Do not wait for confirmed optional CodeRabbit checks. Address actionable feedback. Respect blocking reviews and required or unknown checks. Use the repository review trailers for repair commits.
- Before recording integration, verify the actual merge commit and refresh the required and optional job inventory. Reject missing, failed, cancelled or skipped required jobs. Record a policy and reason for each eligible optional skip, including newly observed jobs. Preserve approved entries. Never repeat a completed merge or publish automatically.
- Batch available evidence for the same issue as the guide specifies. Return one final receipt to the parent with the issue, confirmed state, source revisions, PR, verification results, evidence links, blockers and next action. Keep public issue replies brief, in the reporter's language, with an AI disclosure on the first line. Exclude internal logs and private data.
