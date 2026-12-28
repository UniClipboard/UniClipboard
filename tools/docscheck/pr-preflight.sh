#!/usr/bin/env bash
# Check the final PR body and the local tip without publishing anything.
set -euo pipefail

if [[ $# != 1 || ! -f $1 || ! -s $1 ]]; then
    echo "Usage: bash tools/docscheck/pr-preflight.sh <PR-body-file>" >&2
    exit 2
fi
body=$(cat -- "$1")
if [[ ! $body =~ [^[:space:]] ]]; then
    echo "The PR description is empty." >&2
    exit 2
fi

changes=$(git status --porcelain --untracked-files=normal)
if [[ -n $changes ]]; then
    echo "Run PR preflight from a clean checkout of the proposed branch tip." >&2
    exit 1
fi

git fetch --no-tags --no-recurse-submodules origin main
base=$(git rev-parse --verify FETCH_HEAD)
tip=$(git rev-parse --verify HEAD)
git diff --check "$base...$tip"
DOCSCHECK_PR_BODY="$body" go run ./tools/docscheck -pr-tip-base "$base"
printf 'PR preflight passed for %s against main at %s\n' "$tip" "$base"
