#!/usr/bin/env bash
set -euo pipefail

message=$(git stripspace --strip-comments < "$1")
subject=${message%%$'\n'*}

types='feat|fix|docs|refactor|perf|test|build|ci|chore|revert|release|style'
scopes='android|ios|mobile|desktop|cli|shared'
pattern="^(${types})\((${scopes})\)!?: [^[:space:]].*$"

if [[ ! $subject =~ $pattern ]]; then
    printf '%s\n' \
        'commit-msg: expected type(scope): summary or type(scope)!: summary' \
        "Types: ${types//|/, }" \
        'Scopes: android, ios, mobile (Android and iOS), desktop, cli (headless), shared (multiple product families or repository-wide).' \
        'Example: fix(android): restore history deletion' >&2
    exit 1
fi

summary=${subject#*: }
if printf '%s\n' "$summary" | grep -iqE '^((address|fix|apply|handle|resolve|incorporate)[[:space:]]+.*(coderabbit|review|pr)[[:space:]]*(comment|feedback|suggestion|issue|nit|review)s?|(coderabbit|review)[[:space:]]*(fix|fixes|feedback|comments?))$'; then
    printf '%s\n' \
        'commit-msg: avoid generic review-fix subjects; describe the concrete fix and attach trailers:' \
        '  Review-Source: coderabbit   # coderabbit | human | verifier | ci' \
        '  Review-Issue: <one-line root cause>' >&2
    exit 1
fi

trailers=$(printf '%s\n' "$message" | git interpret-trailers --parse)
sources=$(printf '%s\n' "$trailers" | sed -nE 's/^[Rr]eview-[Ss]ource:[[:space:]]*(.*)$/\1/p')
issues=$(printf '%s\n' "$trailers" | sed -nE 's/^[Rr]eview-[Ii]ssue:[[:space:]]*(.*)$/\1/p')

if [[ -n "$sources" ]]; then
    while IFS= read -r src; do
        [[ -z "$src" ]] && continue
        if ! printf '%s\n' "$src" | grep -qE '^(coderabbit|human|verifier|ci)$'; then
            printf 'commit-msg: invalid Review-Source %q (expected coderabbit, human, verifier, or ci)\n' "$src" >&2
            exit 1
        fi
    done <<< "$sources"
    if [[ -z "$(printf '%s' "$issues" | tr -d '[:space:]')" ]]; then
        printf '%s\n' 'commit-msg: Review-Source requires a non-empty Review-Issue trailer' >&2
        exit 1
    fi
elif [[ -n "$issues" ]]; then
    printf '%s\n' 'commit-msg: Review-Issue requires a Review-Source trailer (coderabbit | human | verifier | ci)' >&2
    exit 1
fi

exit 0
