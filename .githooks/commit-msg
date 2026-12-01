#!/usr/bin/env bash
set -euo pipefail

message=$(git stripspace --strip-comments < "$1")
subject=${message%%$'\n'*}

types='feat|fix|docs|refactor|perf|test|build|ci|chore|revert|release|style'
scopes='android|ios|mobile|desktop|cli|shared'
pattern="^(${types})\((${scopes})\)!?: [^[:space:]].*$"

if [[ $subject =~ $pattern ]]; then
    exit 0
fi

printf '%s\n' \
    'commit-msg: expected type(scope): summary or type(scope)!: summary' \
    "Types: ${types//|/, }" \
    'Scopes: android, ios, mobile (Android and iOS), desktop, cli (headless), shared (multiple product families or repository-wide).' \
    'Example: fix(android): restore history deletion' >&2
exit 1
