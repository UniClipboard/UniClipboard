---
name: unic-doc-recall-eval
description: Measure recall and reading cost before and after refactoring docs, contracts, AGENTS.md or skills. Use when splitting pages over 800 lines, redesigning generated indexes such as CASES.md, or checking that shared rules remain discoverable.
---

# unic-doc-recall-eval

Compare **Red (before)** and **Green (after)** with isolated, low-cost read-only agents. Test whether a reader can find the relevant section and retain shared rules across pages.

## Choose the scope

- For routine edits, follow the five steps below. Select questions that exercise changed claims, navigation and shared rules. Use open-ended answers to check real browsing and explanation quality.
- For a formal acceptance decision on the architecture and contracts collection, use the [paired acceptance protocol](references/acceptance.md). It freezes two snapshots, 40 questions including six sealed holdouts, independent sources, a retrieval budget and the scoring program. Run the offline checks first. Keep results from assisted search separate from free browsing.

## Choose the evaluator before Red

Check the models available to the current runner. Honor an explicit user choice first.

- On Codex, select the newest available **Luna** model. Resolve the version from the current model list.
- For other or unknown providers, or when Luna is unavailable, use the **cheapest available model** that can read the repository. If the runner takes a natural-language instruction, say “Use the cheapest available model with read-only repository access.”
- Pass the model ID or the selection instruction explicitly for every question. Use low reasoning effort when supported. Never silently inherit the parent model. If the runner cannot select a low-cost model, report the limitation and continue the structural checks.
- Record the provider, exact model ID and reasoning effort when available. Keep them fixed across both runs. If the model changes, repeat the baseline before comparing scores. If the runner hides the model identity, disclose that the comparison is unverified.
- Set a total reader budget before starting. Count failed and discarded calls separately. Use offline checks on disclosed examples first. Stop when the budget is exhausted and report uncovered questions.

## Core Principles

1. **Freeze before Red**. Record the prompts and objective boolean assertions in a scratch rubric before the baseline. Keep them unchanged for Green.
2. **Strict blindness**. Use a fresh read-only agent per question with no shared history, phase hints or new file names.
3. **Measured telemetry**. Use `scripts/parse_eval.py` for `transcript_full.jsonl`. For other runners, use equivalent recorded metrics and mark missing fields unavailable. Never substitute agent estimates or treat missing data as zero.

## 5-Step SOP

### Step 1: Freeze questions by coverage

Inventory the changed pages, planned destinations and corrected claims. Reuse matching core questions, then add only the missing scenarios to a temporary rubric. Size the run by coverage. A question can cover related pages if it actually asks for their rules.

- Target every new or substantially reorganized page with at least one realistic question. For an index, ask the reader to navigate from it. Explain minor edits such as link-only changes separately.
- Freeze 3–5 boolean assertions per question. Map every substantive specification correction to at least one assertion. Check facts against code and tests independently of recall.
- Give cross-page security, permission and lifecycle rules explicit Group B questions with separate assertions for each boundary. Include both the local action and the shared constraint.
- Use the applicable groups below. Freeze the [coverage matrix](#coverage-matrix) with the rubric before Red. Keep both out of the reader's prompt.

| Group | Purpose | What to Target |
| --- | --- | --- |
| **A: Tail Blind-Spot** | Catch >800-line `read_file` truncation blind spots | Clauses located past line 800 of the original document |
| **B: Global Invariant Regression** | **Hard anti-regression guard** against losing shared rules after splitting | Questions that require BOTH local sub-domain rules AND shared global invariants (transport, auth, privacy, lifecycle, reconciliation) |
| **C: Index / Catalog Lookup** | Measure index discoverability & noise reduction | Finding a specific item's ID, run command, expected/forbidden rules, or listing all items matching a prefix/category |
| **D: Cross-Chunk Multi-Hop** | Verify multi-hop navigation does not degrade | Questions spanning two related sub-topics or combining init/export/lifecycle rules |

**Prompt template rules**:
- Ask natural engineering questions ("请查阅仓库文档，回答…").
- End with: `只基于仓库文档作答，并列出你实际读取的文件路径。`
- For high-stakes **B-group** questions, you may freeze `N=2` or `N=3` repeats per phase to distinguish summarization variance from structural regressions.

Save the frozen rubric to the conversation scratch directory (e.g. `<artifactDir>/scratch/eval-rubric.md`).

#### Coverage matrix

Run [coverage_matrix.py](scripts/coverage_matrix.py) from the repository root. The default scope is `docs/architecture` and `docs/contracts`. Pass `--scope` once per file or directory to replace it for other tasks, including skills, indexes and `AGENTS.md`. Git changes since the starting commit include uncommitted edits and untracked Markdown. Declare future destinations in the plan before creating them.

```bash
python3 .agents/skills/unic-doc-recall-eval/scripts/coverage_matrix.py \
  --base "$base" --plan "$scratch/plan.json"
```

The example maps a rule to the second assertion of B4. Use an empty list for an unassigned page and `null` for an unassigned rule. Only minor edits to existing pages may go in `reviewed`, with a reason.

```json
{
  "pages": {"docs/contracts/example.md": ["B4"]},
  "rules": {"Reject a stale approval": "B4.2"},
  "reviewed": {"docs/architecture/example.md": "Only a link moved"}
}
```

After scoring, rerun with `--results "$scratch/green.json"` using one entry per question, for example `{"B4":{"score":"1011","sources":["docs/contracts/example.md"]}}`. Each digit records one frozen assertion in order. Record only repository-relative paths cited in that answer. Keep repetitions in separate result files. Save the Markdown output with the report.

Exit 1 flags missing assignments, targets or answers. Exit 2 indicates invalid input. Resolve assignment gaps before Red. After Green, investigate uncited targets, unexpected new pages and missed assertions. A correct answer from another source leaves the intended route unverified. Report page citations, assertion recall and static checks separately. A citation alone never establishes correctness.

### Step 2: Run Red Baseline (Unmodified Workspace)

1. Confirm `git status` is clean (or at the exact pre-refactor state).
2. Launch independent questions in parallel with the [selected evaluator](#choose-the-evaluator-before-red). Track `Red Eval <ID>` outside the prompt.
3. Once all subagents return:
   - Score every answer strictly against the frozen boolean assertions (no partial credit fudging).
   - For compatible transcripts, extract objective metrics with the parser.
     ```bash
     python3 .agents/skills/unic-doc-recall-eval/scripts/parse_eval.py \
       --json /tmp/red.json \
       A1=<convId> A2=<convId> ...
     ```
4. Save the baseline table and failure/bottleneck notes before modifying any repo files.

### Step 3: Execute Refactor & Structural Gates

When splitting long documents or slimming generated indexes:
- **Chunk sizing**: Keep every resulting doc in the **150–600 line** sweet spot (well under the 800-line `read_file` window). Avoid tiny <50-line fragments.
- **Hub routing table**: Place a compact routing table at the top of the Hub doc and directory `README.md` with **concrete trigger keywords** (route prefixes, filenames, exit codes, DTO names), not vague headings.
- **Inherited Global Invariants callout**: Put a 3–5 line callout at the top of every sub-document linking back to the Hub and restating mandatory cross-cutting invariants.
- **Generated indexes (`CASES.md`, etc.)**: Keep the generator's source validation intact, render a lightweight index table with direct relative links to source files (`*.txtar`, etc.), and include run-command templates at the top.
- **Update all living anchor links** across non-archive docs and pass all structural gates:
  - `go run ./tools/docscheck` (0 errors, 0 broken links)
  - Relevant catalog / unit tests (e.g. `go test ./e2e/cli -run TestCatalog`, `python3 app/desktop/e2e/run.py catalog`)

### Step 4: Run Green Re-Test (Post-Refactor)

1. Launch the **exact same prompts** word-for-word in fresh agents with the recorded Red settings. Track `Green Eval <ID>` outside the prompt.
2. Score strictly against the **frozen** assertions.
3. Compare the available metrics. For compatible transcripts, run the comparison parser.
   ```bash
   python3 .agents/skills/unic-doc-recall-eval/scripts/parse_eval.py \
     --json /tmp/green.json \
     --compare /tmp/red.json \
     A1=<convId> A2=<convId> ...
   ```

If gaps emerge after Green, freeze a separate supplement and run only the uncovered scenarios and explicit rechecks. Report these as current-state observations. Preserve the first scores and never add unpaired results to a Red/Green comparison.

### Step 5: Evaluate Against Acceptance Gates & Report

Present a transparent Red vs Green comparison table covering:
- **L1 Structural metrics**: max file lines, count of docs > 800 / > 1000 lines, `docscheck` & test status.
- **L2 Agent metrics**: total assertion recall, B-group global-invariant recall, `TotInTok`, `Turns`, `Tools`, `Cmds`, `RespLines`, `ReadTrunc` vs `CmdTrunc`.
- **Honest attribution**: explicitly distinguish **structural regressions** (agent failed to find a split file or missed a global invariant) from **weak-model summarization variance** (agent read the exact target file cleanly without truncation but omitted one local bullet).

#### Default Acceptance Thresholds
- **Hard gates**:
  - Each new or substantially reorganized page has a question. Each corrected rule has an assertion. Report gaps if a run is incomplete.
  - All refactored target docs ≤ 800 lines; `docscheck` & catalog tests pass with 0 errors.
  - Zero structural regressions on B-group global invariants.
  - `ReadTrunc` on refactored target docs = 0.
- **Efficiency targets**:
  - Meaningful reduction in `TotInTok` and `RespLines` (typically ≥ 25–40%).
  - Equal or lower `Tools` / `Turns`.

## Suite Lifecycle & Maintenance

Choose the applicable [versioned suite](suites/) and record its version before Red. Each suite lists its coverage and source documents.

Check that every scored detail is requested and that each reader can reach the sources. The permanent suite also uses repository instructions, lessons, rules, guidelines and the E2E catalog. The paired architecture and contracts runner snapshots only its two documentation directories. Keep broader suite checks separate. For offline diagnostics use one shared collection across questions and pass only the prompt to search. Report missing source pages separately from missing passages on retrieved pages. A missed excerpt may have an equivalent source elsewhere. Do not infer answer accuracy from passage visibility.

Run the staleness & long-doc check at any time (also invoked by `unic-maintain-docs` audit and `unic-knowledge-loop` nightly verification):

```bash
python3 .agents/skills/unic-doc-recall-eval/scripts/check_suite_staleness.py
```

- **Event-driven updates only** (update a suite when one of these 4 events occurs):
  1. A contract or architecture PR changes semantics covered by a question's `Source docs` → update the affected Ground-Truth assertions in the same PR.
  2. A recurring agent mistake lands in `LESSONS.md` or gets promoted to Layer 2 → add a **Group B** regression question (integrate with `unic-knowledge-loop`).
  3. A living doc is queued for splitting or rerouting → cover each destination in a temporary rubric before Red.
  4. A feature is deprecated or a decision is archived → remove obsolete questions (never link `docs/decisions/archive/`).
- **Mid-A/B freeze rule**: Never modify prompts or assertions between Red and Green of the same evaluation run.
- **Versioned comparability**: Bump the suite version (`v1` → `v2`) whenever questions or assertions change; only compare Red vs Green within the same suite version.
- **Keep core suites lean**. Aim for 10–15 durable questions. Rotate obsolete or overlapping scenarios out before adding more. This target applies only to the permanent suite.
