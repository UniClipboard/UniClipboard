# UniClipboard DevLoop operations

## Install and verify

Use a clean checkout, Git, Go 1.26 or newer and gh. Run from the UniClipboard root.
The writer, review collector, release gate and release replay must use the same
commit. Check all four workflows before changing the pin.

```sh
set -eu
repo=$(git rev-parse --show-toplevel)
rev=c022bdd553de0d981117dd061b880877e5eccdbb
work=$(mktemp -d)
bin="$work/bin"
mkdir "$bin"
git clone https://github.com/UniClipboard/devloop.git "$work/src"
git -C "$work/src" checkout --detach "$rev"
test "$(git -C "$work/src" rev-parse HEAD)" = "$rev"
for tool in devloop devloopd; do
  GOWORK=off go -C "$work/src" build -trimpath -o "$bin/$tool" "./cmd/$tool"
  go version -m "$bin/$tool" | grep -F "vcs.revision=$rev"
  go version -m "$bin/$tool" | grep -F 'vcs.modified=false'
done
export PATH="$bin:$PATH"
devloop --help
devloop doctor
devloop create --template > "$work/template.json"
echo '{"title":"Offline preview","context":"Clean install","type":"documentation","expected":"Preview only","acceptance":["No network"]}' > "$work/draft.json"
devloop create "$work/draft.json" --dry-run
```

For persistent use, copy the verified binaries together into a versioned
directory on PATH. Configure an existing service to use that directory only
during authorized cutover. Never start a second scheduler. Run `devloop init`
only to install the discovery block. Repeat it to confirm unchanged content.

## Cutover and rollback

1. Review the [acceptance record](../exec/3277.md). Rehearse in an explicitly
   authorized test repository first. Use its own App identity and cutoff per
   the [Action instructions](https://github.com/UniClipboard/devloop/blob/c022bdd553de0d981117dd061b880877e5eccdbb/docs/actions.md).
   Confirm real App events, one linked worker, no second scan, an actual test
   merge and late review recovery. Keep production unchanged until this passes.
2. Pause the existing scheduler and new requests. Drain both workflow queues.
   Check pending run IDs and uncertain requests against confirmed event IDs
   and payloads. Keep original IDs for retries. A successful dispatch alone
   cannot establish ownership. Stop on incomplete reads or conflicting state.
3. Inventory open managed issues, outstanding handoffs and release work.
   Compare both readers on identical histories. Check `summary`, `status`
   and `reconcile` for revision, owner, generation, expiry, candidate, evidence,
   blockers and label drift. Verify label event provenance before clearing
   any blocker. Preserve manual holds. Never rewrite historical events.
4. Switch the default branch workflows together. Keep the existing App as
   sole state writer and the separate merge executor. Replace both local
   binaries together. Repeat the inventory before resuming one existing
   intake path. Resume only the confirmed checkpoint. Never reclaim on expiry
   alone. Recheck PR activity and the pending queue.
5. On mismatch, pause intake and drain again. Reconcile every in-flight ID
   before reverting the integration change as a unit through normal review.
   Restore the prior client and service configuration. Compare the inventory
   again before resuming. Never run both writer versions concurrently.

## Repository policy

The UniClipboard App uses bot account 369410763 and App 6231015. The intake
cutoff is 2026-12-15T16:49:25Z. A verified maintainer dispatch label permits
intake only. Manual, decision and visual holds require explicit resolution.

Use ready same-repository PRs targeting main for automatic integration.
At Gate 3 for L2, exclude the owner, PR author and Gate 2 submitter. For L3,
obtain explicit human approval before manual merge. A human administrator
confirms the approved head in `merge.data.human_approval` and records the
actual commit. Daily Alpha standing approval covers only prepared Desktop,
Android or iOS Alpha candidates after PR and release checks. Issue requests
cannot select this operation.

## Delegate execution

After acquiring the lease, delegate the selected issue to an independent Lody child session. The intake session handles coordination only. A worker or role with an assigned issue must not scan or claim again.

- For a new worker, use `lody_session_create` with `modelId: "gpt-6.3-astra"` and `reasoningEffort: "medium"`. Use a separate worktree and branch. Keep the child linked to the parent for its final receipt. Do not use a shared-directory Tab or a standalone session for this worker.
- Send a self-contained brief with the issue, confirmed revision, generation, owner, reproduction, allowed paths, acceptance command, constraints and any checkpoint, PR or evidence links. Omit the parent transcript. Verify the source and lease before editing. Read [LESSONS.md](../../LESSONS.md) and the applicable architecture, contracts and platform instructions.
- Request only a final receipt. End the dispatch turn and resume on completion. Do not poll Lody or GitHub. A dispatch acknowledgement cannot establish completion. Report a blocked dispatch without starting a duplicate worker.
- Reuse the original execution session, worktree and PR for recovery and repairs when available. Use the confirmed checkpoint if the session is unavailable. Preserve the first failure and identify any unverified work.

## Choose the execution level

| Level | Scope | Execution |
|---|---|---|
| L0 | Allowlisted documentation or translations | Use the short lane for eligible work. Verify content and applicable checks. |
| L1 | Local fixes or CI repairs without contract changes or complex UI evidence | One worker writes a 3–5 line plan, implements and verifies inline. Follow the instructions in `devloop l1 --help` for eligible work. Never repeat an already confirmed claim. |
| L2 | Cross-module fixes or UI interactions with unchanged contracts | The worker plans and implements. Require a different authorized GitHub identity for Gate 3. |
| L3 | Decisions, public contracts, major cross-platform work or escalation | The worker coordinates Planner, Implementer and Verifier. Obtain user approval at Gate 1. Repeat implementation and verification for each independently testable slice. |

Use the standard DevLoop process for dependencies, shared ownership, multiple outcomes, releases, independent approval or expanded scope. Reassess scope before continuing beyond the advisory budget. Keep unrelated defects out of the change.

For role delegation, read Lody help and resolve role IDs with `lody_catalog(action="agent_roles")`. Use `lody_session_create` with `agentRoleId`. Roles that need the worker's uncommitted changes may share its worktree with `useCurrentSessionAsParent: true` and no `workContext`. Include the complete preceding handoff and relevant decisions. Resume the same role with `lody_session_chat` for rework.

### Performance checks at every level

Apply the [bench skill](../../.agents/skills/bench/SKILL.md) within the selected level. L1 performs these steps inline. For delegated work, include them in the relevant handoff.

1. **Planner** — Identify a user-visible operation and a cost that could change. For performance bugs, specify how to reproduce the symptom before fixing it. Record the starting commit, existing edits, workload, success condition and any coverage gap.
2. **Implementer** — Preserve initial evidence. Reconcile the planned workloads with the actual diff before delivery, including after intermediate commits. Address lasting coverage gaps and run the smallest applicable authorized comparison. Include the manifest and first failure location.
3. **Verifier** — Check that the workload exercised the changed behavior, validated its result and measured the intended cost. Check both source identities, sample sufficiency and verdict. Report skipped or blocked work separately. A successful quick run cannot establish an improvement.

## CI and delivery gates

Before editing, configure `lody_automation` in the execution session. Set `autoDeliver.fixCi: true` and `autoDeliver.merge: false`. Confirm both with `settings`. Link the PR to that session with `lody_session_manage` using `pr_link` if needed. Report any configuration or linking failure. Resume that session for CI failures and actionable review feedback.

1. **Gate 1 — Plan and approval.** The read-only Planner records invariants, failure modes, implementation steps, acceptance criteria and a verification matrix. Stop for unsafe reproduction, material design disagreements or `NEED_USER_DECISION`. Present reproduction evidence, affected clauses and the proposal before any public contract change. Wait for explicit user approval.
2. **Gate 2 — Implementation and preflight.** The Implementer follows the approved plan and reports the diff, build, applicable tests and evidence. Run affected Go packages with `-race`, run `go run ./tools/docscheck` and check the actual diff with `devloop check-escalation --base origin/main`. Use the higher of the planned and detected levels. Preserve all hooks. Return incomplete checks or unauthorized deviations to the Implementer.
3. **Gate 3 — Verification.** Give the Verifier the failure modes, acceptance matrix and implementation report. Audit the diff and run the authorized platform E2E checks. Record reproducible evidence. Return failures and the first failure path to the Implementer. Require independent re-verification after each repair when a Verifier is assigned. Stop after two failed repair rounds or immediately on an architectural conflict. Return to the Planner or escalate to the user.
4. **Gate 4 — Visual approval and delivery.** Show key screenshots inline with `lody_upload` using `kind: "images"`. Require explicit user acceptance for visual approval. Distinguish `PASS`, `FAIL` and `NOT_RUN`. A build cannot establish native or device acceptance. Confirm each gate separately against the candidate revision.

### PR and merge rules

- Before any PR, including a draft, complete [documentation preflight](../../CONTRIBUTING.md#submit-a-change). Update live architecture or contracts for behavior changes. Include required `Docs-Verified` trailers. Use [maintain-docs](../../.agents/skills/maintain-docs/SKILL.md) for completed decisions. Run [docs-site-reviewer](../../.agents/agents/docs-site-reviewer.md) under the [site review rule](../../.agents/rules/pre-pr-docs-site-check.md).
- For [mobile UI changes](../../.agents/rules/pre-pr-mobile-ui-evidence.md), capture local simulator or device evidence before opening the PR. Attach it immediately afterward with `gh pr comment PR --attach FILE`. Keep the PR in draft pending visual approval.
- Follow the [DevLoop merge policy](../architecture/overview.md). Declare the minimum level at enrollment. Use one ready PR after preflight for eligible short tasks. Reuse an existing PR. Include `Refs #NUMBER` and verification results. Avoid closing keywords. Only submit `approve` when ready for immediate delivery. DevLoop merges L0–L2. Leave L3 for explicit human approval and manual integration. The Daily Alpha workflow has standing approval. Never enable a separate automatic merge or use labels to request one.
- Watch the applicable CI run by ID. Preserve first-failure logs and artifacts. Do not wait for confirmed optional CodeRabbit checks. Address actionable feedback. Respect blocking reviews and required or unknown checks. Use the repository review trailers for repair commits.
- Before recording integration, verify the actual merge commit and refresh the required and optional job inventory. Reject missing, failed, cancelled or skipped required jobs. Record a policy and reason for each eligible optional skip, including newly observed jobs. Preserve approved entries. Never repeat a completed merge or publish automatically.
- Batch available evidence for the same issue with `devloop receipts`. Return one final receipt to the parent with the issue, confirmed state, source revisions, PR, verification results, evidence links, blockers and next action. Keep public issue replies brief, in the reporter's language, with an AI disclosure on the first line. Exclude internal logs and private data.
