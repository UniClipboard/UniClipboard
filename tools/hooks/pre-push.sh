#!/usr/bin/env bash
set -euo pipefail

dirs=$(git rev-parse --path-format=absolute --git-common-dir --absolute-git-dir)
common_dir=${dirs%%$'\n'*}
state=${dirs#*$'\n'}/unic-push
export GOWORK=off

# Only local, short-lived results for the exact commit and tools can be used.
go_fingerprint() {
    if git diff --quiet --no-ext-diff "$2" "$1" -- '*.go' ':!internal/luavm/**'; then
        return 0
    else
        [[ $? == 1 ]] || return 1
    fi
    bash tools/hooks/golangci-lint.sh --push-fingerprint
}

fingerprint() {
    {
        printf '%s\n' "$1" "$2" &&
        git hash-object --no-filters tools/hooks/{pre-push,pre-commit-lint,golangci-lint,lint-files}.sh .golangci-lint-version &&
        go_fingerprint "$1" "$2" &&
        bash tools/hooks/lint-files.sh "$2" "$1" fingerprint &&
        # Go adds a fresh temporary build directory to GOGCCFLAGS on every call.
        go env -json | sed -E '/"GOGCCFLAGS":/s@go-build[0-9]+=/tmp/go-build@go-build=/tmp/go-build@g'
    } | git hash-object --stdin
}

check_commit() (
    commit=$1
    root=$(git rev-parse --show-toplevel)
    # Git may set a temporary index for commit hooks.
    while IFS= read -r var; do
        unset "$var"
    done < <(git rev-parse --local-env-vars)
    # Reuse the path, never the checkout. Concurrent pushes get separate snapshots.
    snapshot="$common_dir/unic-pre-push"
    if ! mkdir "$snapshot" 2>/dev/null; then
        snapshot=$(mktemp -d "$common_dir/unic-pre-push.XXXXXX")
    fi
    # Windows cannot remove the worktree while it is this shell's working directory.
    trap 'cd "$common_dir" && git --git-dir="$common_dir" worktree remove --force "$snapshot"' EXIT
    git -c core.hooksPath=/dev/null worktree add --quiet --detach "$snapshot" "$commit"

    cd "$snapshot"

    if [[ ${2:-} == --formal ]]; then
        # Write evidence outside the disposable checkout, including on failure.
        export UNIC_FORMAL_OUT="$root/.artifacts/formalcheck"
        # Git Bash prepends its own tools. Keep the selected MinGW tools
        # together so Windows race binaries can map the TSan shadow memory.
        if [[ $OSTYPE == msys* ]] && compiler=$(command -v "${CC:-gcc}"); then
            PATH="$(dirname "$compiler"):$PATH"
        fi
        printf 'pre-push: selecting formal checks for %s..%s\n' "${3:-full}" "$commit"
        go run ./tools/formalcheck verify --affected --base "$3" --jobs 4
        exit 0
    fi

    printf 'pre-push: checking documentation and changed code in %s..%s\n' "$2" "$commit"
    go run ./tools/docscheck &
    docs=$!
    status=0
    bash tools/hooks/pre-commit-lint.sh --push "$2" || status=$?
    bash tools/hooks/lint-files.sh "$2" HEAD check || status=$?
    wait "$docs" || status=$?
    exit "$status"
)

# Start after commit, overlapping the normal clean-checkout documentation
# preflight. Never publish a partial log as a successful result.
if [[ ${1:-} == --start ]]; then
    tip=$(git rev-parse HEAD)
    umask 077
    nohup bash "$0" --prepare "$tip" </dev/null >"$state.worker" 2>&1 &
    exit 0
fi

if [[ ${1:-} == --prepare ]]; then
    umask 077
    rm -f "$state.ready"
    log=$(mktemp "$state.XXXXXX")
    pending="$state.$2.pending"
    trap 'rm -f "$pending"; if [[ -f "$log" ]]; then mv "$log" "$state.failed"; fi' EXIT
    printf '%s\n' "$$" >"$pending"
    branch=$(git symbolic-ref -q --short HEAD || true)
    if [[ -n $branch ]] && git show-ref --verify --quiet "refs/remotes/origin/$branch"; then
        base=$(git rev-parse "refs/remotes/origin/$branch")
    else
        base=$(git merge-base refs/remotes/origin/main "$2") || exit 0
    fi
    key=$(fingerprint "$2" "$base")
    check_commit "$2" "$base" >"$log" 2>&1
    printf '\n%s %s %s\n' "$2" "$key" "$(date +%s)" >>"$log"
    mv "$log" "$state.ready"
    exit 0
fi

verify_tip() {
    local tip=$1 pending pid key stamp now actual
    if [[ -f "$state.$tip.pending" ]] && read -r pid <"$state.$tip.pending" &&
        [[ "$pid" =~ ^[0-9]+$ ]]; then
        local deadline=$((SECONDS + 300))
        while [[ -f "$state.$tip.pending" ]] && kill -0 "$pid" 2>/dev/null && ((SECONDS < deadline)); do
            sleep 1
        done
    fi
    # Atomically claim a single-use result. Another push may have consumed it.
    if [[ -f "$state.ready" ]] && mv "$state.ready" "$state.claim.$$" 2>/dev/null; then
        now=$(date +%s)
        if read -r pending key stamp < <(tail -1 "$state.claim.$$") &&
            [[ "$pending" == "$tip" && "$stamp" =~ ^[0-9]+$ ]] &&
            ((now >= stamp && now - stamp <= 600)) &&
            actual=$(fingerprint "$tip" "$2") && [[ -n "$key" && "$key" == "$actual" ]]; then
            printf 'pre-push: verified after commit %s\n' "$tip"
            sed '$d' "$state.claim.$$"
            rm -f "$state.claim.$$"
            return
        fi
        rm -f "$state.claim.$$"
    fi
    check_commit "$tip" "$2"
}

# Each input line identifies a ref this push would update.
checked=' '
while read -r local_ref local_oid remote_ref remote_oid; do
    [[ "$remote_ref" == refs/heads/* && "$local_ref" != '(delete)' ]] || continue
    # Existing refs can have different old trees even for the same new tip.
    # For a new branch prefer its fork point. Empty/unreadable bases select all.
    base=$remote_oid
    if [[ "$base" =~ ^0+$ ]]; then
        base=$(git merge-base refs/remotes/origin/main "$local_oid") || base=''
    fi
    if [[ "$checked" != *" $base:$local_oid "* ]]; then
        if [[ -n $base ]] && git cat-file -e "$base^{commit}" 2>/dev/null; then
            verify_tip "$local_oid" "$base" </dev/null
        else
            # Preserve full formal verification without guessing a lint range.
            check_commit "$local_oid" --formal "" </dev/null
            echo "pre-push: fetch the remote branch or origin/main to establish the diff" >&2
            exit 1
        fi
        check_commit "$local_oid" --formal "$base" </dev/null
        checked+="$base:$local_oid "
    fi
done
