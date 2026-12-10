#!/usr/bin/env bash
set -euo pipefail

common_dir=$(git rev-parse --path-format=absolute --git-common-dir)

check_commit() (
    commit=$1
    snapshot=$(mktemp -d "${TMPDIR:-/tmp}/unic-pre-push.XXXXXX")
    # Windows cannot remove the worktree while it is this shell's working directory.
    trap 'cd "$common_dir" && git --git-dir="$common_dir" worktree remove --force "$snapshot"' EXIT
    git -c core.hooksPath=/dev/null worktree add --quiet --detach "$snapshot" "$commit"

    while IFS= read -r var; do
        unset "$var"
    done < <(git rev-parse --local-env-vars)
    cd "$snapshot"
    export GOWORK=off

    printf 'pre-push: checking %s with docscheck\n' "$commit"
    go run ./tools/docscheck

    printf 'pre-push: checking %s with golangci-lint\n' "$commit"
    # cgo's generated sources retain absolute paths. Keep the snapshot path
    # in Go's cache keys so lint cannot load sources from a deleted snapshot.
    goflags=$(go env GOFLAGS)
    GOFLAGS="${goflags:+$goflags }-trimpath=false" \
        bash tools/hooks/golangci-lint.sh run --allow-serial-runners ./...
    bash tools/hooks/golangci-lint.sh fmt --diff --diff-colored=false
)

# Each input line identifies a ref this push would update.
checked=' '
while read -r local_ref local_oid remote_ref _remote_oid; do
    [[ "$remote_ref" == refs/heads/* && "$local_ref" != '(delete)' ]] || continue
    case "$checked" in
        *" $local_oid "*) continue ;;
    esac
    check_commit "$local_oid" </dev/null
    checked+="$local_oid "
done
