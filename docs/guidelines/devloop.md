# UniClipboard DevLoop operations

## Install and verify

Use a clean checkout, Git, Go 1.26 or newer and gh. Run from the UniClipboard root.
The writer and review collector build UniClipboard/devloop from `main` on each run.
Protect that branch because its compiled code receives the state signing key.
The daily Alpha gate and its offline replay track DevLoop main and do not
consume issue state. Build the CLI from a fresh clone of `main` for the rehearsal below. Check the
[scheduler prerequisite](#signed-state-log) before installing a service.

```sh
set -eu
repo=$(git rev-parse --show-toplevel)
work=$(mktemp -d)
bin="$work/bin"
mkdir "$bin"
git clone --branch main --single-branch https://github.com/UniClipboard/devloop.git "$work/src"
rev=$(git -C "$work/src" rev-parse HEAD)
for tool in devloop devloopd; do
  GOWORK=off go -C "$work/src" build -trimpath -o "$bin/$tool" "./cmd/$tool"
  go version -m "$bin/$tool" | grep -F "vcs.revision=$rev"
  go version -m "$bin/$tool" | grep -F 'vcs.modified=false'
done
export PATH="$bin:$PATH"
devloop --help
devloop resource --help
devloop doctor
devloop create --template > "$work/template.json"
echo '{"title":"Offline preview","context":"Clean install","type":"documentation","expected":"Preview only","acceptance":["No network"]}' > "$work/draft.json"
devloop create "$work/draft.json" --dry-run
```

For persistent use, copy the verified binaries together into a versioned
directory on PATH. Configure an existing service to use that directory only
during authorized cutover. Never start a second scheduler. Run `devloop init`
only to install the discovery block. Repeat it to confirm unchanged content.

## Execution resources

Use a matching DevLoop CLI and daemon build with `devloop resource verify --help`
available before switching this checkout. See the [DevLoop resource guide](https://github.com/UniClipboard/devloop/blob/main/docs/resources.md).
Keep the private `resources.toml` in the DevLoop home next to the dispatcher
profile. Run `devloop resource init` once to initialize it. Grant each SSH node
only the authorized absolute Git common directories. Never commit the inventory.

1. Inspect `devloop resource list --json` for readiness and tools. Check source
   grants and device permissions separately. Use one execution account per host.
2. Confirm the target before sending any source. Even a tool check with
   `devloop resource run` transfers the checkout. Use `--node` to pin the same
   host across calls. Select a device or VM with `--kind`. The source includes
   tracked edits. Use `--include` for specific non-ignored untracked files.
   Symlinks and submodules are unsupported.
3. If no verification profile matches the candidate, skip steps 3–5. Continue
   the normal gate checks without a resource receipt. If profiles match, run `devloop resource verify --base "$BASE" --head "$HEAD_SHA" --gate gate2 --commands "$COMMANDS" --out "$RESULT"`.
   Use the trusted default-branch base and full candidate SHA. Supply a private JSON
   map from each matched profile ID to its approved command argument array.
   For independent verification use `gate3` from the verifier checkout. Use an
   offline environment for mobile profiles. Device permissions remain mandatory.
4. Use a new output directory. Write artifacts to `DEVLOOP_RESOURCE_OUT`.
   Standard output is not archived. Preserve `receipt.json` and failed outputs.
   Missing resources can leave completed jobs. Inspect failures and locks before
   resubmitting any command.
5. For resource-backed Gate 3, return the summary as the JSON string
   `resource_receipt`. The base, candidate, gate and profile set must match.
   Include the SHA-256 source digest. Each profile must report `passed` and exit 0.

For Windows visual validation, hold `devloop resource reserve --node NAME` for
the entire authorized interaction. Release on completion. Stop on lock loss.

## Signed state log

Replay from the repository root with the clean source and CLI from the install
steps, Python 3.10+, PyYAML and OpenSSL 3+. The driver uses a temporary home,
an offline gh replacement and disposable Ed25519 keys. Keep both receipts.

```sh
mkdir -p .artifacts/state-log
for attempt in 1 2; do
  out=$(mktemp .artifacts/state-log/replay.XXXXXX)
  git rev-parse HEAD > "$out"
  python3 -B e2e/devloop/state_log.py "$work/src" >> "$out" 2>&1 || { cat "$out"; exit 1; }
  cat "$out"
done
```

Require both fresh and legacy PASS lines per run. A visual block adds one
human notice. Replaying the same request must leave the comment IDs and
contents unchanged. Missing and mismatched public keys must fail.

Before enabling the policy, pause intake and drain requests as described
below. Complete these steps in order.

1. Create a dedicated Ed25519 key pair in a secure environment. Never reuse
   App or Gate keys. Restrict the GitHub environment `devloop-state` to the
   protected default branch only, excluding tags and PRs. Store the unencrypted
   PKCS#8 PEM in its secret `DEVLOOP_STATE_PRIVATE_KEY` and the matching
   OpenSSL `pkey -pubout` PEM in repository variable `DEVLOOP_STATE_PUBLIC_KEY`.
   Use LF line endings. Only the trusted transition, integration and late review
   jobs may sign. Never run candidate code in these jobs.
2. Provision the authenticated public PEM or its absolute file path as
   `DEVLOOP_STATE_PUBLIC_KEY` for every CLI, verifier, agent and scheduler.
   Configure each worker launcher separately. Never supply a private key.
   **Block rollout on devloopd ea876420.** Its `cmd/devloopd/policy.go`
   drops this variable before launching the sibling CLI. A launchd setting
   alone cannot fix it. Require a reviewed daemon release that passes the
   public key through while filtering private keys. Verify the matching CLI
   and daemon together against signed history in an authorized test repository.
   Require complete scans without diagnostics and compare revisions with
   direct CLI reads. Rehearse the three writer paths there.
3. Deploy policy and both writers together only after the reader checks pass.
   Keep legacy comments intact. Verify the first signed write and subsequent
   edit by ID with public-only readers before resuming intake. Preserve
   `human_only` and the existing artifact evidence policy.

Before any signed write, the policy and workflows can revert together after
draining. After a signed write, keep the signing pair, compatible readers and
single-comment policy. Stop writes and repair forward if replay fails or the
64,000-byte limit is reached. Appending legacy events would invalidate the
chain anchor. Never delete history, replace keys in place or downgrade readers.

## Cutover and rollback

1. Review the [acceptance record](../exec/3277.md). Rehearse in an explicitly
   authorized test repository first. Use its own App identity and cutoff per
   the [Action instructions](https://github.com/UniClipboard/devloop/blob/main/docs/actions.md).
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
5. On mismatch, pause intake and drain again. Reconcile every in-flight ID.
   Follow the [signed state rollback rules](#signed-state-log). Only restore
   prior clients and workflows if they can read and extend all histories.
   Compare the inventory again before resuming. Never run both writer versions
   concurrently.

## Repository policy

The UniClipboard App uses bot account 369410763 and App 6231015. The intake
cutoff is 2026-12-15T16:49:25Z. A verified maintainer dispatch label permits
intake only. Manual, decision and visual holds require explicit resolution.

Use ready same-repository PRs targeting main for automatic integration.
L0–L2 use CI alone at Gate 3. Explicit requests for independent verification
raise the minimum level to L3. For L3 and L4, exclude the owner, PR author
and Gate 2 submitter from independent verification.
For L3 (and any PR matching the `ui-visual-review` PR guard), a maintainer
submits explicit Gate 4 approval bound to the exact candidate head, after which
DevLoop executes the squash merge. For L4, obtain explicit human approval at
Gate 1 before implementation and at Gate 4 before manual merge: a human
administrator confirms the approved head in `merge.data.human_approval` and
records the actual commit. Daily Alpha standing approval covers only prepared
Desktop, Android or iOS Alpha candidates after both **PR checks** and
**Release checks** pass for the prepared head. On matching PRs the latter
runs only the Linux release metadata and branch validation. Issue
requests cannot select this operation.

## Delegate execution

DevLoop selects the executor through its dispatch configuration. After the App confirms the lease owner, generation and revision, the intake session coordinates a single dispatch. If DevLoop has already assigned the issue to your session, work in that session. Do not scan, claim or dispatch the issue again.

- Use a separate worktree and branch for each new worker. Keep the execution session associated with the issue for recovery and reporting.
- Send a self-contained brief with the issue, confirmed revision, generation, owner, reproduction, allowed paths, acceptance command, constraints and any checkpoint, PR or evidence links. Omit the intake transcript. Verify the source and lease before editing. Read [LESSONS.md](../../LESSONS.md) and the applicable architecture, contracts and platform instructions.
- Request only a final receipt. End the dispatch turn and resume on completion. Do not poll the executor or GitHub from the intake session. A dispatch acknowledgement cannot establish completion. Report a blocked dispatch without starting a duplicate worker.
- Reuse the original execution session, worktree and PR for recovery and repairs when available. Use the confirmed checkpoint if the session is unavailable. Preserve the first failure and identify any unverified work.

## Choose the execution level

| Level | Scope | Execution |
|---|---|---|
| L0 | Allowlisted documentation or translations | Use the short lane for eligible work. Verify content and applicable checks. DevLoop merges automatically after Gate 4. |
| L1 | Local fixes or CI repairs without contract changes or complex UI evidence | One worker writes a 3–5 line plan, implements and verifies inline. Follow the instructions in `devloop l1 --help` for eligible work. Never repeat an already confirmed claim. DevLoop merges automatically after Gate 4. |
| L2 | Cross-module fixes or UI interactions with unchanged contracts | Keep Gate 2 self-verification and required device evidence. Gate 3 uses CI without a separate verifier. DevLoop merges automatically unless a `pr_guards` rule (such as `ui-visual-review`) requires human Gate 4 approval. |
| L3 | High-sensitivity implementation (`relay`/`tailcat`/`metrics`/`otlp`), dependency updates, non-release CI/tooling, `AGENTS.md`, or large refactors (`>= 25` files) | The daemon runs implementation and independent Gate 3 verification to a ready PR without blocking Gate 1. A maintainer reviews and approves Gate 4 for the exact candidate head, then DevLoop squash-merges it. |
| L4 | Public contracts (`docs/{contracts,decisions}/**`), `engine/**` public SDK, security/crypto/pairing/billing/release boundaries, `release/*`, or DevLoop policy/workflows | Coordinator intake. Coordinate Planner, Implementer and Verifier. Obtain explicit human approval at Gate 1 before implementation and at Gate 4 before manual merge. Repeat implementation and verification for each independently testable slice. |

UI changes matching `pr_guards` (`ui-visual-review` in `.github/devloop.yml`) compose orthogonally onto any tier: they require uploaded screenshots or videos in the PR description (`gh pr create --attach` / `gh pr edit --attach`) and upgrade Gate 4 approval to `human` for manual visual verification without downgrading higher tiers.

Use the standard DevLoop process for dependencies, shared ownership, multiple outcomes, releases, independent approval or expanded scope. Reassess scope before continuing beyond the advisory budget. Keep unrelated defects out of the change.

Use the executor selected by DevLoop for each assigned role. Include the complete preceding handoff and relevant decisions. Resume the same role for rework. If the configured executor cannot meet a required gate or identity restriction, report the blocker and stop.

### Performance checks at every level

Apply the [unic-bench skill](../../.agents/skills/unic-bench/SKILL.md) within the selected level. L1 performs these steps inline. For delegated work, include them in the relevant handoff.

1. **Planner** — Identify a user-visible operation and a cost that could change. For performance bugs, specify how to reproduce the symptom before fixing it. Record the starting commit, existing edits, workload, success condition and any coverage gap.
2. **Implementer** — Preserve initial evidence. Reconcile the planned workloads with the actual diff before delivery, including after intermediate commits. Address lasting coverage gaps and run the smallest applicable authorized comparison. Include the manifest and first failure location.
3. **Verifier** — Check that the workload exercised the changed behavior, validated its result and measured the intended cost. Check both source identities, sample sufficiency and verdict. Report skipped or blocked work separately. A successful quick run cannot establish an improvement.

## CI and delivery gates

Keep automatic merging disabled in the executor. Where supported, enable automatic CI repair before editing and link the PR to the execution session. Verify these settings and report any configuration or linking failure. Route CI failures and actionable review feedback to the original execution session even when automation is unavailable.

1. **Gate 1 — Plan and approval.** The read-only Planner records invariants, failure modes, implementation steps, acceptance criteria and a verification matrix. Stop for unsafe reproduction, material design disagreements or `NEED_USER_DECISION`. Present reproduction evidence, affected clauses and the proposal before any public contract change. Wait for explicit user approval.
2. **Gate 2 — Implementation and preflight.** The Implementer follows the approved plan and reports the diff, build, applicable tests and evidence. Run affected Go packages with `-race`, run `go run ./tools/docscheck` and check the actual diff with `devloop check-escalation --base origin/main`. Use the higher of the planned and detected levels. Preserve all hooks. Return incomplete checks or unauthorized deviations to the Implementer.
3. **Gate 3 — Verification.** For L0–L2, the `ci_only` receipt skips the independent verifier. The receipt alone does not establish CI success. At approval and merge, block delivery if any required check on the candidate head is missing, pending or failed. For L3–L4, give the Verifier the failure modes, acceptance matrix and implementation report. Audit the diff and run the authorized platform E2E checks. Record reproducible evidence. Return failures and the first failure path to the Implementer. Require independent re-verification after each repair when a Verifier is assigned. Stop after two failed repair rounds or immediately on an architectural conflict. Return to the Planner or escalate to the user.
4. **Gate 4 — Visual approval and delivery.** For any UI change (Desktop or Mobile), attach screenshots or videos directly to the PR description (`gh pr create --attach` or `gh pr edit --attach`) per the [UI visual evidence rule](../../.agents/rules/pre-pr-ui-evidence.md). Show key screenshots inline when supported. Otherwise link to the PR attachments. Require explicit human Gate 4 acceptance for visual approval (`ui-visual-review` PR guard). Distinguish `PASS`, `FAIL` and `NOT_RUN`. A build cannot establish native or device acceptance. Confirm each gate separately against the candidate revision.

### Gate 4 handoff

DevLoop reads [repository prompts](https://github.com/UniClipboard/devloop/blob/9a5449c7d17fa79e2221b4f3ec44913f3b32f2c3/docs/dispatch.md#repository-prompts)
from the default branch. Verify activation in a fresh authorized session after
merge. Check recovered sessions separately. Never assume they loaded new text.

1. **Collect evidence at Gate 2.** Use the standard `check` request before
   waiting for PR CI when Gate 2 permits it. Send the review steps and
   results below through the authorized receipt channel. Include these
   instructions in delegated briefs. Keep independent verification separate.
   Respect enrollment stop points and receipt-only replies. Keep any required
   `DEVLOOP_IMPLEMENTED` line last. Never extend a turn to wait for Gate 3.
2. **Check eligibility.** On an authorized coordinator turn, read the trusted
   default branch's `.github/devloop.yml` and signed App state. Resolve the
   level and guards against the actual PR changes. Stop on disagreement.
   Require App confirmation of Gate 3 in the effective mode and verify required
   CI separately. Check that the PR is open and matches the signed candidate.
   If already merged outside DevLoop, report the discrepancy and stop without
   replaying approval or integration. Block delivery on missing or unsuccessful
   mandatory checks, coverage or evidence. Skip the human request for automatic
   approval.
3. **Present one request per candidate.** Only the coordinator asks, including
   when the same Orca session implemented the change. Reuse a pending request
   on recovery. Link an existing DevLoop approval card instead of asking again.
   Use the maintainer's language. Identify the issue, PR, full head, level,
   verification mode, result and rule requiring approval. Explain what to inspect
   and the expected outcome. Follow the UI evidence rule above. Remove private
   paths, credentials, clipboard contents and device details from shared evidence.
   List PASS, FAIL and NOT_RUN separately. Preserve first failures and explain
   retests. Report blockers and the missing evidence even when approval is blocked.
4. **Keep the issue pending.** Offer approval for this head, changes or deferral.
   Explain whether DevLoop will squash after validation or a human must integrate
   manually under the effective policy. Silence, comments and green CI grant no
   approval. Before submission, recheck signed revision, lease owner and expiry,
   generation, PR status, head, base, checks and evidence. A changed head invalidates
   the request. Repeat the applicable gates for the new candidate. Only an
   administrator may submit the human `approve` transition with
   `data.human_approval` equal to the full head. Stop on any rejected or
   unconfirmed transition. Leave notifications, recovery and integration to
   DevLoop and the authorized administrator.

Offline example with a simulated L2 policy and pre-merge state. Never submit it.

> **Gate 4 visual review · #3411 · [PR #3412 and media](https://github.com/UniClipboard/UniClipboard/pull/3412)**<br>
> L2 · `ui-visual-review` · `116284de6efceec2dfce0a68d048fc485b7febff`<br>
> Check that only valid actions are available for each instance and login state.
> Verify the result of each click in the recording.<br>
> **PASS** Gate 3 (`ci_only`), required CI and 71 native macOS steps.<br>
> **FAIL** None reported.<br>
> **NOT_RUN** Live login, native Windows and Linux, independent external service restart.<br>
> Approve this head in DevLoop, request changes or defer. After approval and
> validation, DevLoop will squash and merge.

### Reusable E2E evidence at each gate

For stateful protocols apply the [formal verification workflow](formal-verification.md#workflow)
in this plan. Keep F risk separate from the assigned DevLoop level and verification mode.

At Gate 2 skip TLC for F0 and ordinary F1. For modeled F1, F2 and F3,
run the [development command](../../formal/README.md#pr-ci) against the
starting commit or PR merge base. Attach the selection, gate report and
unresolved device observations to the verification record. At Gate 3
compare this evidence with the candidate revision and repeat affected
checks when evidence is missing or stale. Keep the required PR workflow
separate. Git hooks, PR checks and merge groups do not execute TLC.
The [full batch](../architecture/releases.md#ten-merged-prs) covers every
registered domain. Local and batch results leave LAN, device observations
and independent review to their respective owners.

Apply the [E2E standard](e2e-development.md) inside the existing plan and receipts.
Use the same checks inline for eligible short tasks. These instructions preserve
risk levels, identity restrictions, App transitions and human holds.

| Gate | Required handoff for behavior changes |
|---|---|
| 1 | Search the [catalog](../../e2e/CASES.md). Record the user action, forbidden outcomes, roles, evidence level, disposition and replay command for each claim. Include shared consumers even when no resource profile matches. |
| 2 | Capture baseline or reproduction limits. Exercise the checked-in scenario and adjacent regressions. Supply candidate identity, first failure, cleanup and replay evidence. Update the suite index. |
| 3 | Replay from a fresh environment where required. Review actual assertions, skipped cases, independence and repeatability. Return missing coverage for repair. A resource receipt alone cannot prove interaction between devices. |
| 4 | Reconcile planned claims with PASS, FAIL and NOT_RUN on the approved head. Keep mandatory gaps open. Retain redacted evidence and follow existing visual approval rules. |

### PR and merge rules

- Before any PR, including a draft, complete [documentation preflight](../../CONTRIBUTING.md#submit-a-change). Update live architecture or contracts for behavior changes. Include required `Docs-Verified` trailers. Use [unic-maintain-docs](../../.agents/skills/unic-maintain-docs/SKILL.md) for completed decisions. Run [docs-site-reviewer](../../.agents/agents/docs-site-reviewer.md) under the [site review rule](../../.agents/rules/pre-pr-docs-site-check.md).
- For [UI changes (Desktop and Mobile)](../../.agents/rules/pre-pr-ui-evidence.md), capture screenshots or videos before opening the PR and attach them directly to the **PR description** with `gh pr create --attach` or `gh pr edit --attach` for human visual verification. Keep the PR in draft if visual capture is blocked (`NOT_RUN`).
- Follow the [DevLoop merge policy](../architecture/overview.md). Declare the minimum level at enrollment. Use one ready PR after preflight for eligible short tasks. Reuse an existing PR. Include `Refs #NUMBER` and verification results. Avoid closing keywords. Only submit `approve` when ready for immediate delivery. DevLoop merges L0–L2 automatically (unless a `pr_guards` rule such as `ui-visual-review` requires human Gate 4 approval), merges L3 after explicit maintainer Gate 4 approval, and leaves L4 for explicit human approval and manual integration. The Daily Alpha workflow has standing approval. Never enable a separate automatic merge or use labels to request one.
- Watch the applicable CI run by ID. Preserve first-failure logs and artifacts. Do not wait for confirmed optional CodeRabbit checks. Address actionable feedback. Respect blocking reviews and required or unknown checks. Use the repository review trailers for repair commits.
- Before recording integration, verify the actual merge commit and refresh the required and optional job inventory. Reject missing, failed, cancelled or skipped required jobs. Record a policy and reason for each eligible optional skip, including newly observed jobs. Preserve approved entries. Never repeat a completed merge or publish automatically.
- Batch available evidence for the same issue with `devloop receipts`. Return one final receipt with the issue, confirmed state, source revisions, PR, verification results, evidence links, blockers and next action. Keep public issue replies brief, in the reporter's language, with an AI disclosure on the first line. Exclude internal logs and private data.
