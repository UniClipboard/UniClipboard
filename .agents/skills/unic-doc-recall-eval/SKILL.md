---
name: unic-doc-recall-eval
description: Run a reproducible Red-vs-Green A/B recall and token-efficiency evaluation for documentation, contract, index, AGENTS.md, or skill refactors. Use when splitting long documents (>800-1000 lines), redesigning generated indexes (such as CASES.md), or proving with objective evidence that a knowledge-structure change reduces token overhead and truncations without hurting agent recall of global invariants.
---

# unic-doc-recall-eval

Evaluate documentation or index refactors using a controlled **Red (pre-change) vs Green (post-change)** benchmark driven by isolated, weak/fast read-only subagents (`Model: "flash_lite"`). Using `flash_lite` deliberately stress-tests document discoverability, chunk boundaries, and global-invariant retention.

## Core Principles

1. **Freeze before Red**: All prompts and objective boolean assertions must be frozen in a scratch rubric before running the Red baseline, and never relaxed for Green.
2. **Strict Blindness**: Every question runs in a fresh `research` subagent with zero shared history, no hints about whether files were split, and no leaked new file names.
3. **Weak-Model Stress Test**: Default to `Model: "flash_lite"` (`TypeName: "research"`). Weak models expose truncation blind spots and noisy contexts immediately.
4. **Objective Transcript Telemetry**: Never rely on self-reported token or line estimates. Always parse each subagent's `transcript_full.jsonl` with `scripts/parse_eval.py`.

## 5-Step SOP

### Step 1: Design & Freeze the Rubric (4-Quadrant Template)

Build 8–12 realistic engineering questions (3–5 objective boolean assertions each: exact routes, exit codes, field names, limits, file paths, or invariants) covering 4 quadrants:

| Group | Purpose | What to Target |
| --- | --- | --- |
| **A: Tail Blind-Spot** | Catch >800-line `read_file` truncation blind spots | Clauses located past line 800 of the original document |
| **B: Global Invariant Regression** | **Hard anti-regression guard** against losing shared rules after splitting | Questions that require BOTH local sub-domain rules AND shared global invariants (transport, auth, privacy, lifecycle, reconciliation) |
| **C: Index / Catalog Lookup** | Measure index discoverability & noise reduction | Finding a specific item's ID, run command, expected/forbidden rules, or listing all items matching a prefix/category |
| **D: Cross-Chunk Multi-Hop** | Verify multi-hop navigation does not degrade | Questions spanning two related sub-topics or combining init/export/lifecycle rules |

**Prompt template rules**:
- Ask natural engineering questions ("请查阅仓库文档，回答…").
- End with: `只基于仓库文档作答，并列出你实际读取的文件路径。`
- For high-stakes **B-group** questions, you may run `N=2` or `N=3` repeats to separate occasional `flash_lite` summarization variance from real structural regressions.

Save the frozen rubric to the conversation scratch directory (e.g. `<artifactDir>/scratch/eval-rubric.md`).

### Step 2: Run Red Baseline (Unmodified Workspace)

1. Confirm `git status` is clean (or at the exact pre-refactor state).
2. Launch all rubric questions in parallel via `invoke_subagent`:
   - `TypeName: "research"`
   - `Model: "flash_lite"`
   - `Role: "Red Eval <ID>"`
3. Once all subagents return:
   - Score every answer strictly against the frozen boolean assertions (no partial credit fudging).
   - Extract objective metrics from transcripts:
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

1. Launch the **exact same prompts** word-for-word via fresh `invoke_subagent` calls (`TypeName: "research"`, `Model: "flash_lite"`, `Role: "Green Eval <ID>"`).
2. Score strictly against the **frozen** assertions.
3. Run the comparison parser:
   ```bash
   python3 .agents/skills/unic-doc-recall-eval/scripts/parse_eval.py \
     --json /tmp/green.json \
     --compare /tmp/red.json \
     A1=<convId> A2=<convId> ...
   ```

### Step 5: Evaluate Against Acceptance Gates & Report

Present a transparent Red vs Green comparison table covering:
- **L1 Structural metrics**: max file lines, count of docs > 800 / > 1000 lines, `docscheck` & test status.
- **L2 Agent metrics**: total assertion recall, B-group global-invariant recall, `TotInTok`, `Turns`, `Tools`, `Cmds`, `RespLines`, `ReadTrunc` vs `CmdTrunc`.
- **Honest attribution**: explicitly distinguish **structural regressions** (agent failed to find a split file or missed a global invariant) from **weak-model summarization variance** (agent read the exact target file cleanly without truncation but omitted one local bullet).

#### Default Acceptance Thresholds
- **Hard gates**:
  - All refactored target docs ≤ 800 lines; `docscheck` & catalog tests pass with 0 errors.
  - Zero structural regressions on B-group global invariants.
  - `ReadTrunc` on refactored target docs = 0.
- **Efficiency targets**:
  - Meaningful reduction in `TotInTok` and `RespLines` (typically ≥ 25–40%).
  - Equal or lower `Tools` / `Turns`.

## Suite Lifecycle & Maintenance

Reusable suites live under `.agents/skills/unic-doc-recall-eval/suites/` (currently `suites/unic-core-v11.md`, 15 questions / 61 assertions).

Run the staleness & long-doc check at any time (also invoked by `unic-maintain-docs` audit and `unic-knowledge-loop` nightly verification):

```bash
python3 .agents/skills/unic-doc-recall-eval/scripts/check_suite_staleness.py
```

- **Event-driven updates only** (update a suite when one of these 4 events occurs):
  1. A contract or architecture PR changes semantics covered by a question's `Source docs` → update the affected Ground-Truth assertions in the same PR.
  2. A recurring agent mistake lands in `LESSONS.md` or gets promoted to Layer 2 → add a **Group B** regression question (integrate with `unic-knowledge-loop`).
  3. A living doc grows past 800 lines and is queued for splitting → add 2–4 targeted questions (or a temporary `suite-<topic>.md`) before running Red.
  4. A feature is deprecated or a decision is archived → remove obsolete questions (never link `docs/decisions/archive/`).
- **Mid-A/B freeze rule**: Never modify prompts or assertions between Red and Green of the same evaluation run.
- **Versioned comparability**: Bump the suite version (`v1` → `v2`) whenever questions or assertions change; only compare Red vs Green within the same suite version.
- **Keep core suites lean**: Cap permanent regression suites at 10–15 questions so a full `flash_lite` run completes in under a minute.
