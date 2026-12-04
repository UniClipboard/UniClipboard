#!/usr/bin/env bash
set -euo pipefail

failed=0
while IFS= read -r -d '' path; do
    if ! output=$(git cat-file blob ":$path" | gofmt -l); then
        printf 'pre-commit: could not format staged file %s\n' "$path" >&2
        failed=1
    elif [[ -n "$output" ]]; then
        printf 'pre-commit: staged file needs gofmt: %s\n' "$path" >&2
        failed=1
    fi
done < <(git diff --cached --name-only --diff-filter=ACMR -z -- '*.go' ':!internal/luavm/**')

if [[ "$failed" -ne 0 ]]; then
    printf 'Run gofmt on the listed files and stage the corrected changes.\n' >&2
fi
exit "$failed"
