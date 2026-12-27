#!/usr/bin/env bash
set -euo pipefail

# Locate or install the pinned golangci-lint binary from .golangci-lint-version,
# then exec it with all arguments.

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
pin=$(cat "$root/.golangci-lint-version")
version=${pin#v}

lint=golangci-lint
if ! "$lint" --version 2>/dev/null | grep -Fq "version $version "; then
    common_dir=$(git -C "$root" rev-parse --path-format=absolute --git-common-dir)
    cache="$common_dir/unic-tools/golangci-lint/$pin"
    lint="$cache/golangci-lint$(go env GOEXE)"
    if [[ ! -x "$lint" ]]; then
        printf 'hooks: installing golangci-lint %s\n' "$pin" >&2
        mkdir -p "$cache"
        GOBIN="$cache" go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$pin"
    fi
fi

if [[ ${1:-} == --push-fingerprint ]]; then
    binary=$(command -v "$lint")
    # Git Bash resolves .exe implicitly, but git hash-object needs the actual path.
    if [[ $OSTYPE == msys* && $binary != *.exe && -f $binary.exe ]]; then
        binary+=.exe
    fi
    exec git hash-object --no-filters "$binary"
fi

exec "$lint" "$@"
