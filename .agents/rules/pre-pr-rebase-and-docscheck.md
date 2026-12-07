# Pre-PR Rebase `origin/main` & `docscheck` Gate

Before creating any Pull Request (running `gh pr create`, opening a Draft PR, or submitting a PR on GitHub), you **MUST** rebase onto the latest `origin/main` and run the PR-mode `docscheck` gate locally.

## Why

In parallel multi-agent / multi-branch development, opening a PR from a stale base frequently causes:
1. Decision numbering collisions in `docs/decisions/proposed/` and `docs/decisions/README.md`.
2. Stale architecture docs or broken cross-references under `docscheck -pr-base`.
3. Cross-layer API/binding drift (e.g. Go mobile bindings vs. Expo/Android Kotlin callers).
4. Missing `Docs-Verified:` trailer in the **PR body** (CI checks `DOCSCHECK_PR_BODY`, not only commit messages).

## Required Steps Before `gh pr create`

1. **Fetch and rebase onto latest `origin/main`**:
   ```bash
   git fetch origin main
   git rebase origin/main
   ```
   - Resolve any conflicts cleanly (never drop upstream changes from `origin/main`).
   - If a newly added decision ID in `docs/decisions/proposed/` collides with `origin/main`, renumber it to the next unused ID and update `docs/decisions/README.md`.

2. **Re-run affected tests after rebase**:
   - At minimum, re-run the test suite / type-check covering the packages touched by the branch.

3. **Run PR-mode `docscheck` locally with the exact PR body**:
   ```bash
   DOCSCHECK_PR_BODY="<exact PR body>" go run ./tools/docscheck -pr-base origin/main
   ```
   - Whenever the branch modifies any living architecture page (`docs/architecture/*.md`) or code covered by one, include `Docs-Verified: <path>` in the **PR description body** (in addition to commit trailers).

4. **Complete the `docs-site` check**:
   - Run `docs-site-reviewer` per [`pre-pr-docs-site-check.md`](pre-pr-docs-site-check.md) against the rebased `origin/main...HEAD` diff before creating the PR.

## Opt-Out

Only skip rebasing onto `origin/main` when the PR intentionally targets a non-`main` base branch (in which case rebase onto that target base branch instead) or when the user explicitly instructs otherwise.
