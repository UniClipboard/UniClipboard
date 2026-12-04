#!/usr/bin/env bash
set -euo pipefail

# Collect unique package directories containing staged Go files (excluding internal/luavm).
pkgs=()
while IFS= read -r -d '' path; do
    dir=$(dirname "$path")
    pkg="./$dir"
    if [[ "$dir" == "." ]]; then
        pkg="."
    fi
    found=0
    for existing in "${pkgs[@]+"${pkgs[@]}"}"; do
        if [[ "$existing" == "$pkg" ]]; then
            found=1
            break
        fi
    done
    if [[ "$found" -eq 0 ]]; then
        pkgs+=("$pkg")
    fi
done < <(git diff --cached --name-only --diff-filter=ACMR -z -- '*.go' ':!internal/luavm/**')

if [[ "${#pkgs[@]}" -eq 0 ]]; then
    exit 0
fi

export GOWORK=off
args=(run -c .golangci-strict.yml --allow-serial-runners)
if git rev-parse --verify HEAD >/dev/null 2>&1; then
    args+=(--new-from-rev=HEAD)
fi
args+=("${pkgs[@]}")

exec bash tools/hooks/golangci-lint.sh "${args[@]}"
