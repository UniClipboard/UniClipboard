# Contributing

## Choose the code line

Use `v2` for active development. The retired implementation is preserved on `v1`.
Target v2 pull requests at `v2` until that branch is promoted to `main`.
Read [AGENTS.md](AGENTS.md) and the relevant
[architecture pages](docs/architecture/README.md) before editing.
Application-specific instructions live under `app/<platform>/`.

## Set up

Install the Go version declared in [go.mod](go.mod) and the native prerequisites
listed in the [desktop guide](app/desktop/README.md).

```sh
git clone --branch v2 https://github.com/UniClipboard/UniClipboard.git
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
Install the version in [.golangci-lint-version](.golangci-lint-version) for linting:

```sh
golangci-lint run ./...
golangci-lint fmt --diff
```

### Enable Git checks in worktrees

Set the hooks path once per clone or bare repository. Linked worktrees share
this setting and load the scripts from their own checkout.

```sh
git config --local core.hooksPath .githooks
```

If you use custom hooks, call `.githooks/pre-commit` and `.githooks/pre-push`
from the corresponding custom hooks. Pass the `pre-push` input and arguments
through. Remove any old call to `.githooks/post-commit` during migration.
Both scripts run in Bash and require the Go toolchain.

- The commit hook checks the staged content of changed Go files with `gofmt`.
  A format error blocks the commit. Format the listed files and stage the
  corrected changes before you commit again.
- The push hook runs `go run ./tools/docscheck` before lint and formatting
  checks. It checks each
  distinct commit that will become a remote branch tip in a detached worktree
  with access to its Git history. It uses the pinned linter and caches the
  binary under the shared Git directory when needed. A failed check blocks
  the push. The hook skips tag updates and branch deletions.

GitHub runs the same lint and formatting checks when you update a pull request.

## Submit a change

Run `make docs-check` from a clean checkout of the branch you intend to push
or use as the pull request head. Fix errors before proceeding. Run this
preflight before opening a pull request even if the branch is already on
GitHub. The release preparation workflow checks the finalized release branch
before it pushes the branch and opens the pull request.

Keep changes focused. Describe the problem, resulting behavior and checks run.
State checks that were not run. Update architecture pages or contracts when
behavior changes, and follow the verification-marker procedure in AGENTS.md.
Write new documentation in English. Keep secrets and local diagnostics out of
commits. Inspect log archives before attaching them to public issues.
Report vulnerabilities privately using [SECURITY.md](SECURITY.md).

## Branch promotion checklist

When `v2` becomes `main`, update the clone command and branch guidance in this
file. Remove both `target-branch: v2` entries from
[Dependabot configuration](.github/dependabot.yml) so updates follow the default
branch. CodeRabbit already accepts both `v2` and `main` as review targets.
