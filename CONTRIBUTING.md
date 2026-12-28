# Contributing

## Choose the code line

Use `main` for active development. The retired implementation is preserved on `v1`.
Target pull requests at `main`.
For agent-assisted work, give the desired outcome and how far to take it
in [one request](AGENTS.md#development-workflow). For example, “Fix the
crash in #123 and open a PR” includes testing and following up on CI.
Read [AGENTS.md](AGENTS.md) and the relevant
[architecture pages](docs/architecture/README.md) before editing.
Application-specific instructions live under `app/<platform>/`.

## Set up

Install the Go version declared in [go.mod](go.mod) and the native prerequisites
listed in the [desktop guide](app/desktop/README.md).

```sh
git clone --branch main https://github.com/UniClipboard/UniClipboard.git
cd UniClipboard
go mod download
make build
```

`make build` writes binaries to `dist/`. The CLI and service can also be built
without the graphical host using `make build-headless`.
Rust, Bun and Wails are not prerequisites for this code line.

## Validate changes

Use the existing checks appropriate to the change:

```sh
go test -race ./...
UNIC_E2E=1 go test ./e2e/cli -v
go run ./tools/docscheck
```

Prefer end-to-end acceptance for behavior changes and retain a reproducible
acceptance receipt. The [CLI case catalog](e2e/cli/CASES.md) documents existing
coverage. Native visual acceptance is separate from build and process checks.
Install the version in [.golangci-lint-version](.golangci-lint-version) for linting, and follow the [Go development guidelines](docs/guidelines/go-development.md):

```sh
golangci-lint run ./...
golangci-lint fmt --diff
```

### Enable Git checks with Lefthook

Git hooks are managed by [Lefthook](https://lefthook.dev) via [lefthook.yml](lefthook.yml)
and scripts under `tools/hooks/`. Install Lefthook once, then activate hooks in
your clone (linked worktrees share the installed hooks automatically):

```sh
git config --local --unset-all core.hooksPath 2>/dev/null || true
lefthook install
```

The hooks run in Bash and require the Go toolchain:

- `pre-commit` runs these checks in parallel:
  - `gofmt` verifies staged formatting. Format the listed files and stage the changes before committing again.
  - `golangci-lint-strict` runs the pinned `golangci-lint` with [.golangci-strict.yml](.golangci-strict.yml) and `--new-from-rev=HEAD` on staged packages in their owning Go modules. The hook uses the same pinned linter and strict configuration for the root module and nested modules such as `bindings/`.
  - `desktop-i18n` checks staged Desktop UI sources and the translation catalogue for missing keys, missing translations, and changed format arguments. Run `go run ./tools/i18ncheck` to check the working tree. The Go format and lint checks exclude `internal/luavm/`.
- `commit-msg` rejects subjects that do not follow the Conventional Commits format below.
- `post-commit` starts verification of the new commit in the background.
  In a clean detached checkout, `go run ./tools/docscheck` runs alongside
  incremental Go checks. The pinned formatter checks added and modified Go
  files. Lint runs once per owning module, on affected packages only, and
  reports issues introduced since the base. Renames include both packages
  when they still contain Go files. Changes outside Go skip both tools.
  The existing `internal/luavm/` exclusion applies. Without Go changes,
  the hook also skips resolving and installing the pinned Go linter.
  For other languages, the hook passes only added or modified regular files
  to tools on `PATH`. Renames use the new path. Missing tools print a warning
  and skip that language without installing anything. A lint failure blocks
  the push.

  | Changed files | Command |
  | --- | --- |
  | TypeScript and JavaScript including JSX, TSX, ESM and CommonJS | `oxlint` |
  | Swift | `swiftlint lint --no-cache` |
  | Kotlin and Kotlin scripts | `ktlint` |
  | Python and type stubs | `ruff check` |
  | Shell scripts (`.sh`, `.bash`) | `shellcheck` |

- `pre-push` checks each distinct base and tip pair, skipping tags and deletions.
  Existing branches compare against the old remote commit. New branches use
  the merge base with local `origin/main`. If the base is unavailable, fetch
  the remote branch or `origin/main` before retrying. The hook waits for pending
  verification and can consume a successful result once within ten minutes
  for the same base, tip, worktree, hook scripts,
  selected linter binaries and Go environment. A missing, expired or mismatched
  result requires the same checks synchronously. An immediate push or a
  cold build can take longer. The hook prints the original check output.
  Run `lefthook install` to update an existing installation. Inspect
  `$(git rev-parse --absolute-git-dir)/unic-push.failed` for the last
  failed background check.

Run [risk-based formal checks](formal/README.md#pr-ci) during development for
modeled F1 changes and all F2 and F3 changes. Git hooks and PR checks do
not require TLC. The full batch verifies every registered model, replays
traces and runs local protocol regressions. LAN and physical device tests
are separate acceptance steps.

GitHub runs [Linux fast checks](docs/architecture/releases.md#pr-check-trigger-boundaries)
on pull requests. Run affected suites locally. The [ten-PR batch](docs/architecture/releases.md#ten-merged-prs)
runs repository-wide lint, strict lint across the batch and full integration checks.

## Submit a change

Before pushing, run `make docs-check` from a clean checkout or use the PR
preflight below, which includes the same checks. Fix any errors first.
Before opening any PR, including a draft, agents run the
[user documentation check](.agents/rules/pre-pr-docs-site-check.md).
For UI changes, [attach screenshots or video](.agents/rules/pre-pr-ui-evidence.md)
in the PR description.

Save the [final description](.github/pull_request_template.md) outside the
checkout and set `body` to its path. For each [reviewed architecture page](docs/architecture/README.md#verification),
put the same `Docs-Verified` trailer at the end of the description and the tip
commit message after a blank line. Run the preflight from the repository root
even if the branch is already on GitHub.

```sh
bash tools/docscheck/pr-preflight.sh "$body"
```

The [preflight](tools/docscheck/pr-preflight.sh) checks for a clean checkout,
fetches `main`, checks changed lines for whitespace errors and runs docscheck
against the proposed body, tip and merge preview. Use that exact description.
Repeat after editing it or updating either branch. Resolve conflicts on the
PR branch and review affected pages again if the preview changes tracked paths.

Follow the PR with `gh pr checks --watch` on its branch and inspect review
threads. Check that the expected jobs ran for the latest head. Fix failures
and valid findings on the same branch, rerun affected checks and follow the
new revision. Report any required human decision or unavailable check explicitly.
When authorized to merge, verify the current head and target, required approvals
and CI results. Preserve the review trailers and confirm the PR was merged.

Keep changes focused. Describe the problem, resulting behavior and checks run.
State checks that were not run. Update architecture pages or contracts when
behavior changes, and follow the verification-marker procedure in AGENTS.md.
Write new documentation in English. Keep secrets and local diagnostics out of
commits. Inspect log archives before attaching them to public issues.
Report vulnerabilities privately using [SECURITY.md](SECURITY.md).

### Commit subjects

Start each commit message with `type(scope): summary`. Use
`type(scope)!: summary` for a breaking change. The summary must be nonempty.
The allowed types are `feat`, `fix`, `docs`, `refactor`, `perf`, `test`,
`build`, `ci`, `chore`, `revert`, `release`, and `style`.

| Scope | Use |
| --- | --- |
| `android` | Android only |
| `ios` | iOS only |
| `mobile` | Android and iOS |
| `desktop` | Desktop only |
| `cli` | CLI or headless service only |
| `shared` | Multiple product families or repository-wide work |

Choose the scope by the products affected. For example, use
`fix(android): restore history deletion` for an Android-only fix and
`fix(shared): preserve history during profile migration` for a fix that affects
both CLI and Desktop. Use the same format when editing an autogenerated merge
or revert subject. For squash merges on GitHub, use this format in the pull
request title or edit the squash subject before merging.

#### Review-fix commits (CodeRabbit / human / verifier / CI)

When committing a fix triggered by CodeRabbit, human review, Verifier bounce-back, or CI:

- Keep the commit single-topic (do not mix unrelated refactors or new features).
- Write the concrete engineering fix in the subject — generic subjects such as `fix(shared): address coderabbit comments` are rejected by `commit-msg`.
- Append structured trailers after a blank line so the nightly knowledge loop ([.agents/skills/unic-knowledge-loop/SKILL.md](.agents/skills/unic-knowledge-loop/SKILL.md)) can index the mistake cleanly even after squash merges:

```text
Review-Source: coderabbit
Review-Issue: missing rows.Err check after scanning query results
```

Allowed `Review-Source` values: `coderabbit`, `human`, `verifier`, `ci`. Keep `Review-Issue` free of secrets or clipboard content.

## Branch promotion status

`v2` has been promoted to `main`, the current default and development branch.
[Dependabot configuration](.github/dependabot.yml) still targets `v2`; its
configuration update remains pending.
