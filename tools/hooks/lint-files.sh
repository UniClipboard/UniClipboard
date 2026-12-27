#!/usr/bin/env bash
# Use the same selection for the cache key and the detached checkout.
set -euo pipefail
base=$1
tip=$2
mode=$3
paths=$(mktemp)
trap 'rm -f "$paths"' EXIT
git diff --no-renames --diff-filter=AM --name-only -z "$base" "$tip" >"$paths"

js=() swift=() kotlin=() python=() shell=()
while IFS= read -r -d '' path; do
    if [[ $mode == check && ( ! -f $path || -L $path ) ]]; then continue; fi
    case "$path" in
        *.ts|*.tsx|*.mts|*.cts|*.js|*.jsx|*.mjs|*.cjs) js+=("./$path") ;;
        *.swift) swift+=("./$path") ;;
        *.kt|*.kts) kotlin+=("./$path") ;;
        *.py|*.pyi) python+=("./$path") ;;
        *.sh|*.bash) shell+=("./$path") ;;
    esac
done <"$paths"

lint() {
    local tool=$1 binary
    shift
    if ! binary=$(type -P "$tool"); then
        if [[ $mode == fingerprint ]]; then
            printf '%s missing\n' "$tool"
        else
            printf 'pre-push: %s not found on PATH, skipping its changed files\n' "$tool" >&2
        fi
        return 0
    fi
    if [[ $mode == fingerprint ]]; then
        if [[ $OSTYPE == msys* && $binary != *.exe && -f $binary.exe ]]; then
            binary+=.exe
        fi
        printf '%s %s\n' "$tool" "$binary"
        git hash-object --no-filters "$binary"
    else
        "$binary" "$@"
    fi
}

# Never invoke a linter with an empty list (many default to the whole tree).
if (( ${#js[@]} )); then lint oxlint "${js[@]}"; fi
if (( ${#swift[@]} )); then lint swiftlint lint --no-cache "${swift[@]}"; fi
if (( ${#kotlin[@]} )); then lint ktlint "${kotlin[@]}"; fi
if (( ${#python[@]} )); then lint ruff check "${python[@]}"; fi
if (( ${#shell[@]} )); then lint shellcheck "${shell[@]}"; fi
