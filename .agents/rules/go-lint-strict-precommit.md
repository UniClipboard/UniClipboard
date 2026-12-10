# Strict Go Best-Practices Pre-Commit Rule

All new and modified Go code is gated at `git commit` time by [lefthook.yml](../../lefthook.yml) using [.golangci-strict.yml](../../.golangci-strict.yml) (`--new-from-rev=HEAD`) and `gofmt`, and in PR CI against the first parent of the tested merge preview. Merge queue CI uses the fixed base SHA from the merge group event.

## Mandatory Agent Behavior

- **Never bypass hooks**: Do **not** pass `--no-verify` (`-n`) to `git commit` or `git push`, and do not set `LEFTHOOK=0` to skip checks.
- **Fix the root cause, not the warning**: When `golangci-lint-strict` flags dead code (`unused`, `unparam`, `unconvert`, `wastedassign`), complexity (`gocognit`, `nestif`), resource leaks (`sqlclosecheck`, `rowserrcheck`, `bodyclose`), or style/idiom issues (`revive`, `gocritic`, `modernize`, `errorlint`, `nilerr`, `perfsprint`), refactor the code cleanly to satisfy the rule.
- **No blanket `//nolint`**: Do **not** add `//nolint` to silence a real issue. Only use a specific `//nolint:<linter> // <concrete justification>` when a rule is genuinely inapplicable (enforced by `nolintlint`).

Queue and PR checks select the same fixed diff base as classification.
