---
name: unic-knowledge-loop
description: Run the unic three-layer self-evolving knowledge loop — review recent commits/PRs for recurring agent mistakes, update LESSONS.md (Layer 1), promote Seen >= 3x entries to permanent standards (Layer 2), and harden repeatedly violated standards into automated guard tests or docscheck/lint rules (Layer 3). Use on nightly review schedules or when asked to run a commit retrospective / lessons audit.
---

# unic-knowledge-loop

Operate `unic`'s three-layer self-evolving knowledge loop:

```text
Nightly Review Agent (reviews last 24h commits, review-fix trailers & PR comments)
          │
          ▼
1. LESSONS.md (Layer 1: short-term memory, Rule + Why + Evidence + Seen N×)
          │  Same mistake class on 3 distinct dates (Seen ≥ 3×)
          ▼
2. Permanent Standards (Layer 2: docs/guidelines/{go,expo}-development.md, .agents/rules/, AGENTS.md)
          │  Still repeatedly violated after promotion
          ▼
3. Automated Guardrails (Layer 3: go test guard tests, tools/docscheck, .golangci-strict.yml, verify-shell.mjs)
```

## Procedure

### 1. Gather Recent Commits & Rework Signals (Dual-Channel, Squash-Merge Safe)

Inspect the review window (default: last 24 hours on the default branch, or the range specified by the caller):

**Channel A — Git history (direct commits, trailers & short-window churn):**

```sh
git fetch origin --prune
git log --since="24 hours ago" --grep="^Review-Source:" --stat
git log --since="24 hours ago" --first-parent --stat
git log --since="24 hours ago" --no-merges --oneline
```

**Channel B — GitHub PRs (captures pre-squash commits & CodeRabbit/human review comments):**

If `gh` is authenticated, inspect PRs merged in the last 24 hours so squash merges never hide in-PR rework:

```sh
gh pr list --state merged --limit 20 --json number,title,mergedAt,body
# For each PR merged within the window:
gh pr view <num> --json commits
gh api repos/{owner}/{repo}/pulls/<num>/comments --jq '.[] | {user: .user.login, path, line, body}'
```

Prioritize **high-signal rework candidates**, not ordinary feature commits:
1. **Explicit review-fix commits** carrying `Review-Source: coderabbit|human|verifier|ci` + `Review-Issue: ...` trailers (from either Git log or `gh pr view --json commits`).
2. **Accepted CodeRabbit (`coderabbitai[bot]`) or human inline review comments** that uncovered recurring correctness, boundary, lifecycle, or resource-ownership bugs.
3. **Short-window churn**: `fix(...)` or `revert(...)` commits modifying files touched within the preceding 72 hours.
4. **Gate & hygiene rework**: CI/lint/`docscheck`/`i18ncheck`/E2E retry fixes, dead code cleanup, unreleased-change migration removals, missing `Docs-Verified` trailers, or contract drift.

If there are **no** commits in the window or **no** generalizable, actionable lessons, stop and report "No new lessons" — do **not** open empty PRs or force-invent entries.

### 2. Classify Against Existing Layers

Read [LESSONS.md](../../../LESSONS.md), [docs/guidelines/go-development.md](../../../docs/guidelines/go-development.md), [docs/guidelines/expo-development.md](../../../docs/guidelines/expo-development.md), [.agents/rules/](../../../.agents/rules/), and [AGENTS.md](../../../AGENTS.md).

For each mistake found, decide its layer:
- **Already covered by Layer 2, yet violated again** → Candidate for **Layer 3 (Automated Guardrail)**. Check if it can be mechanically blocked via a `go test` guard test (like [engine/boundary_test.go](../../../engine/boundary_test.go)), a [tools/docscheck](../../../tools/docscheck/main.go) rule, `tools/i18ncheck`, [.golangci-strict.yml](../../../.golangci-strict.yml), or `app/expo/scripts/verify-shell.mjs`.
- **Matches an active entry in `LESSONS.md`** → Update that entry:
  - Append the new `<short-sha> (YYYY-MM-DD) — <summary>` (and `Review-Source` if applicable) to `Evidence`.
  - Add the commit's `YYYY-MM-DD` date to `Seen` **only if that date is not already listed** (same-day repeats do not increment `Seen`).
- **New generalizable mistake class** → Add a new `### L-NNN: <short imperative title>` entry under `## Active Lessons` in [LESSONS.md](../../../LESSONS.md) with `Rule`, `Why`, `Evidence`, and `Seen: 1× (YYYY-MM-DD)`.

### 3. Promote `Seen ≥ 3×` Entries (Layer 1 → Layer 2)

For any entry whose distinct-date `Seen` count reaches `3×` (note: `docscheck` rejects `Seen >= 3×` remaining in `LESSONS.md`):
1. Choose the single owning permanent doc:
   - Go core, service, Desktop UI, SQLite/I/O, Go testing/lint → [docs/guidelines/go-development.md](../../../docs/guidelines/go-development.md)
   - Expo React Native mobile shell, TypeScript/UI, `modules/unic-engine`, mobile lifecycle/E2E → [docs/guidelines/expo-development.md](../../../docs/guidelines/expo-development.md)
   - Mandatory cross-cutting agent workflow rules → `.agents/rules/<rule-name>.md` (and a one-line pointer in [AGENTS.md](../../../AGENTS.md))
   - Platform-specific shell constraints → `app/<platform>/AGENTS.md`
2. Distill the lesson into a crisp, durable rule in that Layer 2 doc (do not copy raw incident logs).
3. Remove the promoted entry from [LESSONS.md](../../../LESSONS.md).
4. **Feed the recall regression suite**: add a **Group B** regression question covering the promoted rule to `.agents/skills/unic-doc-recall-eval/suites/unic-core-v*.md` (keeping the suite ≤ 15 questions by retiring low-risk saturated items if needed, and updating `Verified`).

### 4. Prune Stale Lessons

Keep `LESSONS.md` lean (hard cap: **25 active entries**, enforced by `docscheck`):
- Remove `1×` entries whose last seen date is more than **60 days** old.
- Merge overlapping entries that describe the same root cause (keeping the union of distinct dates and evidence).

### 5. Harden Layer 3 Guardrails (When Applicable)

When a Layer 2 rule was violated despite being documented:
- If a small, self-contained guard test or `docscheck` check can catch it cleanly with zero false positives, implement it and add unit tests.
- If the guardrail requires broader architectural design or contract changes, record a concrete proposal in the review summary / PR body rather than making speculative changes.

### 6. Verify & Deliver

1. Run validation:
   ```sh
   go run ./tools/docscheck
   TMPDIR=/private/tmp go test -race ./tools/docscheck/...
   python3 .agents/skills/unic-doc-recall-eval/scripts/check_suite_staleness.py
   ```
   (Run additional `go test -race` packages or `cd app/expo && npm run type-check && npm run verify` if you added Layer 3 guardrails. If `check_suite_staleness.py` flags stale suite questions whose `Source docs` changed, update their assertions and `Verified` baseline.)
2. Verify **zero secrets** were written to any doc (no device addresses, pairing tickets, credentials, or clipboard content).
3. Commit using Conventional Commits (`docs(shared): nightly knowledge loop review YYYY-MM-DD` or `chore(shared): ...` if guard tests were added) and open a focused PR with the semantic change summary and any `Docs-Verified` trailers.
