---
name: unic-maintain-docs
description: Operate the unic documentation loop — propose a decision, land a finished decision into living docs (docs/architecture, docs/contracts, AGENTS.md), archive it, supersede it, or audit stale pages. Use when a decision is implemented, when asked to "落地/归档 decision", to write or refresh an architecture page, or when `go run ./tools/docscheck` reports stale/broken docs.
---

# unic-maintain-docs

Rules of the loop (authoritative text: `docs/decisions/README.md`):

- Living docs = `docs/architecture/` (what the system is now) + `docs/contracts/` (exact specs) + the 约定 in `AGENTS.md`. They are the **only** thing code, READMEs and agents may cite.
- Decisions answer "why". `proposed/` = in flight / not yet landed. `archive/` = landed, read-only, **never linked** from anything live.
- A decision may only move to `archive/` after its conclusions live in living docs, verified against code.
- Finish with `go run ./tools/docscheck`. Resolve errors and review stale pages. Verification is recorded in Git history. For an uncommitted change, report outstanding warnings and supply the reviewed `Docs-Verified` trailers for the next authorized commit.

Pick the operation from the user's request. If ambiguous, run `go run ./tools/docscheck` and `git status` first to see the state.

## Operation: audit

1. `go run ./tools/docscheck` — list errors and `stale` warnings.
2. `python3 .agents/skills/unic-doc-recall-eval/scripts/check_suite_staleness.py` — check whether any `unic-doc-recall-eval` suite questions became stale due to `Source docs` edits, and identify living docs exceeding 800 lines.
3. For stale pages, inspect `git diff <verified>..HEAD -- <paths>`. Check current entry points, signatures, defaults and examples against implementation and tests. Record any discrepancy that would require a public contract decision.
4. Follow common tasks from the index to their answers. Look for competing descriptions, obsolete instructions, scattered prerequisites, broken anchors and oversized sections, including pages without warnings. Keep one authoritative description per rule and link other entry points to it.
5. Before splitting a long page or reorganizing navigation, follow [unic-doc-recall-eval](../unic-doc-recall-eval/SKILL.md). [Select a low-cost evaluator](../unic-doc-recall-eval/SKILL.md#choose-the-evaluator-before-red) and freeze the [coverage matrix](../unic-doc-recall-eval/SKILL.md#coverage-matrix) with the baseline. After editing, check incoming and moved links. Report missing questions, uncited pages and missed rules separately. For formal acceptance of the whole architecture and contracts collection, use the [paired protocol](../unic-doc-recall-eval/references/acceptance.md).
6. Recheck stale suite assertions against their `Source docs`, update affected source paths and refresh `Verified` to the reviewed commit. Report changes still in the working tree separately.
7. Record each reviewed page following [the verification workflow](../../../docs/architecture/README.md#verification). Repeat both checks and report coverage and gaps.

## Operation: propose

1. Next number = highest in `docs/decisions/proposed/` + `archive/` + 1. File `docs/decisions/proposed/NNNN-<slug>.md`, status `- 状态：草案` or `已采纳，待实现`. Cover context, options, the choice and why.
2. Add a row to the ledger table in `docs/decisions/README.md` (target page column = the architecture page that will absorb it).
3. Record the decision in `docs/decisions/README.md` (single ledger; do not duplicate into `AGENTS.md`). Progress tracking goes in `docs/exec/`, not in the decision.

## Operation: land (decision implemented → living docs)

Precondition: implementation and its tests are done. If something is unimplemented, it goes in the page's 缺口 section, not into 现状.

1. **Gather**: read the decision, the contracts it names, `docs/exec/` plan if any, and the ledger's target page(s). Identify what is still true, what was cancelled/changed during implementation (the status line and dated notes usually say), and the hard rules.
2. **Draft from code, not from the decision**: for each claim, locate the code and confirm. Write/extend `docs/architecture/<topic>.md` following the template in `docs/architecture/README.md` (front matter `paths`, 现状, 不变量, 代码地图, 规格与背景, 缺口). Short, factual, one screen and a half. Link contracts with relative links; do **not** link the decision. Don't copy rationale — only invariants a newcomer must respect.
3. **Independent fact-check**. Use a fresh read-only agent with the [low-cost evaluator selection](../unic-doc-recall-eval/SKILL.md#choose-the-evaluator-before-red). Provide the draft and code paths. Withhold the decision's conclusions. Ask the agent to identify wrong, unverifiable or missing claims, including stale names, entry points and invariants violated by code. Resolve the findings. Keep this check for every non-trivial page.
4. **Move contract-level detail and hard rules**: exact DTOs/protocols → `docs/contracts/` (update the existing contract, don't duplicate into the page). Cross-cutting rules every contributor must follow → `AGENTS.md` 约定 (sparingly, one line each).
5. **Repoint references**: grep the repo for the decision's number/path (`grep -rn "NNNN-" --exclude-dir=.git .`) in code comments, READMEs, contracts, `docs/exec/`, AGENTS.md; replace each with the architecture page or contract that now carries the fact. Contract "依据" lines that cite the decision should cite the page/contract instead.
6. Register the page in the 索引 list of `docs/architecture/README.md` (and update `docs/contracts/README.md` if a contract was added).
7. Record a `Docs-Verified` trailer for the reviewed page in the PR description and final commit message.
8. Continue with **archive**.

## Operation: archive

Precondition: land is complete (page exists, docscheck passes with no reference to the decision from live files).

1. `git mv docs/decisions/proposed/NNNN-*.md docs/decisions/archive/`.
2. In that file: change the status line to `- 状态：已归档（YYYY-MM-DD）`; add a `- 落地：` line directly below it with at least one existing architecture or contract page. At the top of the body, note any parts that were cancelled or changed since (e.g. "自动写回已取消，见…"). Don't rewrite the historical reasoning.

   ```markdown
   - 落地：[<页名>](../../architecture/<页>.md)、[<契约名>](../../contracts/<x>.md)
   ```
3. Update the ledger row in `docs/decisions/README.md`: link → `archive/…`, state → `archive`.
4. Run `go run ./tools/docscheck`; fix anything it reports (live docs still linking the archived file are the usual cause — repoint them, don't allow-list).
5. Report to the user: pages written/updated, references repointed, what was left in 缺口.

## Operation: supersede / change of mind

- Behaviour change with the same rationale: edit the living docs and record a `Docs-Verified` trailer — no new decision.
- Rationale reversed: write a new decision in `proposed/` that names the old one; when it lands, mark the old archived file's status `已归档，被 NNNN 取代` and mention it in the new page's 规格与背景 only if newcomers need the history.

## Guardrails

- Never put "已实现/未做" progress lines into decisions or architecture 现状; gaps go to 缺口, progress to `docs/exec/`.
- Don't archive drafts or decisions whose implementation is partial: land the finished part (gaps stay listed) and keep the decision in `proposed/` until the whole decision is done, unless the user explicitly says the remainder is a separate effort — then split the remainder into a new proposed decision.
- Don't edit decision reasoning to "fix" history; only status, 落地 and a note on what changed.
- Unclear intent: if code and decision disagree and the code's intent is unclear, ask the user rather than pick one.
