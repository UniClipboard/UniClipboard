# Pre-PR `docs-site` Update & Consistency Check

Before creating any Pull Request (running `gh pr create`, opening a Draft PR, or submitting a PR on GitHub), you **MUST** invoke the `docs-site` updater subagent so external user documentation (`docs-site/content/docs/{zh,en}/`) stays accurate, beginner-friendly, and verified against the branch changes:

- **Codex CLI**: spawn the custom subagent `docs_site_updater` defined in [`.codex/agents/docs_site_updater.toml`](../../.codex/agents/docs_site_updater.toml) (auto-discovered from `.codex/agents/` and configured in [`.codex/config.toml`](../../.codex/config.toml)).
- **Antigravity / other harnesses**: invoke `docs-site-updater` defined in [`.agents/agents/docs-site-updater.md`](../agents/docs-site-updater.md) with write tools enabled (`EnableWriteTools: true`).
- **Read-only fallback**: only when write-capable subagent delegation is unavailable (or when the user asks for an audit without edits), run the read-only [`docs-site-reviewer`](../agents/docs-site-reviewer.md) subagent and apply its `P0`/`P1` findings yourself before creating the PR.

## How to Trigger

1. Gather the branch diff context (`git merge-base HEAD origin/main`, `git log --oneline <base>...HEAD`, `git diff --stat <base>...HEAD`, and `git status --short`).
2. Delegate the `docs-site` update to the updater subagent, passing the target PR base branch, current branch, and the gathered `git log` / `git diff --stat` / `git status` output:
   - **In Codex CLI**: invoke the `docs_site_updater` custom subagent (`.codex/agents/docs_site_updater.toml`). It directly edits `docs-site/content/docs/{zh,en}/` (and `meta.json` when needed) and runs `bun run check:docs` (plus `bun run types:check && bun run build` when structure/MDX changes).
   - **In Antigravity**: read `.agents/agents/docs-site-updater.md`, call `define_subagent` (`Name: "docs-site-updater"`, `EnableWriteTools: true`, `SystemPrompt`: body of `.agents/agents/docs-site-updater.md`), and call `invoke_subagent` with the branch and diff context.
   - **In other harnesses with auto-discovery**: invoke `docs-site-updater` directly with the same branch and diff context (or fall back to read-only `docs-site-reviewer` when write delegation is unsupported).
3. Wait for its **docs-site Pre-PR Update Report** before running `gh pr create`.

## Acting on the Report

- **`NO_DOCS_IMPACT`**: Proceed to create the PR.
- **`UPDATED`**:
  1. Review the subagent's changes under `docs-site/` (`git diff docs-site/`).
  2. Confirm `cd docs-site && bun run check:docs` (plus `bun run types:check && bun run build` when MDX structure, frontmatter, headings, or `meta.json` changed) passed.
  3. Commit the `docs-site/` updates, then create the PR.
  4. If any `SCREENSHOT_STALE` items were reported, capture updated screenshots when possible or note the stale screenshot paths and changed UI elements in the PR description.
- **`BLOCKED_SCREENSHOTS`**:
  - Never fabricate screenshots or leave placeholder callouts (`待截图占位符` / `Screenshot Placeholder`).
  - Review and keep valid text updates, recapture the listed `SCREENSHOT_STALE` assets in a real environment if available, or report the exact stale screenshot paths and outdated UI elements clearly to the user (and note them in the PR description) before proceeding.
- **Read-only fallback (`docs-site-reviewer`)**:
  - **`PASS_NO_IMPACT` / `PASS_SYNCED`**: Proceed to create the PR.
  - **`NEEDS_UPDATE` with `P0` or `P1` findings**: Update both `docs-site/content/docs/zh/` and `docs-site/content/docs/en/` (and `meta.json` if pages were added/renamed), run `cd docs-site && bun run check:docs` (plus `bun run types:check && bun run build` if structure/components changed), commit the doc updates, and create the PR. Report any `SCREENSHOT_STALE` items honestly without fabricating screenshots.

## Opt-Out

Only skip this check if the user explicitly instructs you to skip the `docs-site` update/review for this PR.
