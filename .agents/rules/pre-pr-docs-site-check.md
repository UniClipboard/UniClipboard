# Pre-PR `docs-site` Consistency Check

Before creating any Pull Request (running `gh pr create`, opening a Draft PR, or submitting a PR on GitHub), you **MUST** run the `docs-site-reviewer` subagent defined in [`.agents/agents/docs-site-reviewer.md`](../agents/docs-site-reviewer.md) to verify external user documentation consistency.

## How to Trigger

1. Read `.agents/agents/docs-site-reviewer.md`.
2. Gather the branch diff context (`git merge-base HEAD origin/main`, `git log --oneline <base>...HEAD`, `git diff --stat <base>...HEAD`, and `git status --short`).
3. Launch a read-only subagent using the body of `.agents/agents/docs-site-reviewer.md`:
   - In Antigravity: call `define_subagent` (`Name: "docs-site-reviewer"`, `EnableWriteTools: false`, `SystemPrompt`: body of `.agents/agents/docs-site-reviewer.md`) and `invoke_subagent`, passing the target PR base branch, current branch, and the gathered `git log` / `git diff --stat` / `git status` output in `Prompt`.
   - In harnesses that auto-discover subagents: invoke `docs-site-reviewer` directly with the same branch and diff context.
4. Wait for its **docs-site Pre-PR Audit Report** before running `gh pr create`.

## Acting on the Report

- **`PASS_NO_IMPACT` / `PASS_SYNCED`**: Proceed to create the PR.
- **`NEEDS_UPDATE` with `P0` or `P1` text / behavior / flow / terminology / bilingual / MDX findings**:
  1. Update both `docs-site/content/docs/zh/` and `docs-site/content/docs/en/` (and `meta.json` if pages were added/renamed).
  2. Run `cd docs-site && bun run check:docs` (plus `bun run types:check` and `bun run build` if MDX structure or components changed).
  3. Commit the doc updates, then create the PR.
- **`SCREENSHOT_STALE` findings**: Never fabricate screenshots. If you cannot recapture them in the current environment, report the stale screenshot paths and outdated UI elements clearly to the user (and note them in the PR description) before proceeding.

## Opt-Out

Only skip this check if the user explicitly instructs you to skip the `docs-site` review for this PR.
