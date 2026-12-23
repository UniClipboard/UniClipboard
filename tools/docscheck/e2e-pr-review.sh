#!/usr/bin/env bash
# Compare the local body preflight with the hosted two-parent checkout.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
mkdir -p .artifacts/docscheck
out=$(mktemp -d "$PWD/.artifacts/docscheck/pr-review.XXXXXX")
echo "$out"
go build -o "$out/check" ./tools/docscheck
git rev-parse HEAD > "$out/base"
checkout=$(mktemp -d)
git worktree add --detach --quiet "$checkout" HEAD
trap 'git worktree remove "$checkout"' EXIT
(
    cd "$checkout"
    export GIT_AUTHOR_NAME=Fixture GIT_AUTHOR_EMAIL=fixture@example.invalid
    export GIT_COMMITTER_NAME=Fixture GIT_COMMITTER_EMAIL=fixture@example.invalid
    base=$(git rev-parse HEAD)
    page=docs/architecture/overview.md
    printf '\nReview fixture.\n' >> "$page"
    git add -- "$page"
    tree=$(git write-tree)
    git restore --staged --worktree -- "$page"
    trailer="Docs-Verified: $page"
    tip=$(git commit-tree "$tree" -p "$base" -m "Review" -m "$trailer")
    missing=$(git commit-tree "$tree" -p "$base" -m "No review")
    printf '\nChanged tracked input.\n' >> docs/guidelines/devloop.md
    git add -- docs/guidelines/devloop.md
    advanced=$(git commit-tree "$(git write-tree)" -p "$base" -m "Concurrent update")
    git restore --staged --worktree -- docs/guidelines/devloop.md
    printf '\nConflicting review.\n' >> "$page"
    git add -- "$page"
    conflicting=$(git commit-tree "$(git write-tree)" -p "$base" -m "Concurrent page edit")
    git restore --staged --worktree -- "$page"

    exercise() {
        local name=$1 head=$2 target=$3 body=$4 expect=$5 preview status
        preview=$(git commit-tree "$(git merge-tree --write-tree "$target" "$head")" \
            -p "$target" -p "$head" -m "Merge preview")
        export DOCSCHECK_PR_BODY="$body"
        for mode in tip preview; do
            if [[ $mode == tip ]]; then
                git checkout -q --detach "$head"
                set -- -pr-tip-base "$target"
            else
                git checkout -q --detach "$preview"
                set -- -pr-base "$target"
            fi
            status=0
            "$out/check" "$@" > "$out/$name-$mode.log" 2>&1 || status=$?
            if [[ $expect == "docscheck: ok" ]]; then
                test "$status" = 0
            else
                test "$status" = 1
            fi
            grep -F "$expect" "$out/$name-$mode.log"
        done
    }
    body=$(printf 'Review\n\n%s\n' "$trailer")
    exercise body-missing "$tip" "$base" "Review" "add Docs-Verified to the PR body"
    exercise tip-missing "$missing" "$base" "$body" "copy the Docs-Verified trailer"
    exercise stale "$tip" "$advanced" "$body" "differs from the merge preview"
    exercise valid "$tip" "$base" "$body" "docscheck: ok"
    git checkout -q --detach "$tip"
    reject() {
        local name=$1 expected=$2 reason=$3 status=0
        shift 3
        "$out/check" "$@" > "$out/$name.log" 2>&1 || status=$?
        test "$status" = "$expected"
        grep -F "$reason" "$out/$name.log"
    }
    reject conflict 1 "cannot preview the merge" -pr-tip-base "$conflicting"
    reject unknown 1 "resolve PR target" -pr-tip-base 0000000000000000000000000000000000000000
    reject mixed 2 "cannot be combined" -pr-tip-base "$base" -pr-base "$base"
    test "$(git rev-parse HEAD)" = "$tip"
    test -z "$(git status --porcelain)"
)
cd "$out"
shasum -a 256 base check ./*.log > SHA256SUMS
shasum -a 256 -c SHA256SUMS
