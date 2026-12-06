#!/usr/bin/env bash
set -euo pipefail

# Locate or install the pinned golangci-lint binary from .golangci-lint-version,
# then exec it with all arguments.

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
# A commit hook exports repository paths for its own working directory.
# Let the linter discover the same worktree from the selected Go module.
unset GIT_DIR GIT_WORK_TREE GIT_PREFIX
common_dir=$(git -C "$root" rev-parse --path-format=absolute --git-common-dir)
pin=$(cat "$root/.golangci-lint-version")
version=${pin#v}

lint=golangci-lint
if ! "$lint" --version 2>/dev/null | grep -Fq "version $version "; then
    cache="$common_dir/unic-tools/golangci-lint/$pin"
    lint="$cache/golangci-lint$(go env GOEXE)"
    if [[ ! -x "$lint" ]]; then
        printf 'hooks: installing golangci-lint %s\n' "$pin" >&2
        mkdir -p "$cache"
        GOBIN="$cache" go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$pin"
    fi
fi

exec "$lint" "$@"
