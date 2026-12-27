#!/usr/bin/env bash
# Exercise the real hook and Git worktrees without requiring a JVM or LAN.
set -euo pipefail
repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
mkdir -p "$repo/tools/hooks" "$repo/bin"
cp tools/hooks/{pre-push,pre-commit-lint}.sh "$repo/tools/hooks/"
cd "$repo"
git init -q -b main
git config core.autocrlf false
git config user.email test@example.invalid
git config user.name Test
export LINT_LOG="$repo/lint.log"
cat >tools/hooks/golangci-lint.sh <<'SH'
#!/usr/bin/env bash
if [[ $1 == --push-fingerprint ]]; then echo pinned; exit 0; fi
printf '%s %s\n' "${PWD##*/}" "$*" >>"$LINT_LOG"
exit "${FAIL_LINT:-0}"
SH
cat >bin/go <<'SH'
#!/usr/bin/env bash
set -eu
if [[ $1 == run && $2 == ./tools/formalcheck ]]; then
    [[ $3 == verify && $4 == --affected && $5 == --base && $7 == --jobs && $8 == 4 ]]
    [[ $(cat tracked) == pushed && ! -e dirty ]]
    mkdir -p "$UNIC_FORMAL_OUT"
    echo "$6 $(git rev-parse HEAD)" >>"$UNIC_FORMAL_OUT/log"
    exit "${FAIL_FORMAL:-0}"
fi
SH
chmod +x bin/go
export PATH="$repo/bin:$PATH"
echo base >tracked
touch go.mod .golangci-lint-version
mkdir -p pkg nested/sub unrelated internal/luavm
touch pkg/old.go pkg/keep.go nested/go.mod unrelated/skip.go
git add .
git commit -qm base
base=$(git rev-parse HEAD)
git update-ref refs/remotes/origin/main "$base"
echo pushed >tracked
git mv pkg/old.go "nested/sub/new name.go"
touch pkg/new.go internal/luavm/excluded.go
git add pkg nested internal
git commit -qam tip
tip=$(git rev-parse HEAD)
echo dirty >tracked
touch dirty
zero=$(printf '%040d' 0)
bash tools/hooks/pre-push.sh <<EOF
HEAD $tip refs/heads/new $zero
HEAD $tip refs/heads/other $base
HEAD $tip refs/heads/third $tip
HEAD $tip refs/tags/test $zero
(delete) $zero refs/heads/deleted $base
EOF
log=.artifacts/formalcheck/log
printf '%s %s\n' "$base" "$tip" "$tip" "$tip" | diff - "$log"
[[ $(wc -l <"$LINT_LOG") == 3 ]]
grep -F 'fmt --diff --diff-colored=false ./nested/sub/new name.go ./pkg/new.go' "$LINT_LOG"
grep -F -- "--new-from-rev=$base ./pkg" "$LINT_LOG"
grep -F -- "--new-from-rev=$base ./sub" "$LINT_LOG"
if FAIL_LINT=1 bash tools/hooks/pre-push.sh <<<"HEAD $tip refs/heads/new $base"; then
    exit 1
fi
# A prepared success covers only its own base and tip, once.
: >"$LINT_LOG"
bash tools/hooks/pre-push.sh --prepare "$tip"
[[ $(wc -l <"$LINT_LOG") == 3 ]]
bash tools/hooks/pre-push.sh <<<"HEAD $tip refs/heads/new $base"
[[ $(wc -l <"$LINT_LOG") == 3 ]]
[[ ! -e .git/unic-push.ready ]]
# Prepare a no-change range, then offer the same tip against the earlier base.
git update-ref refs/remotes/origin/main "$tip"
bash tools/hooks/pre-push.sh --prepare "$tip"
[[ $(wc -l <"$LINT_LOG") == 3 ]]
bash tools/hooks/pre-push.sh <<<"HEAD $tip refs/heads/new $base"
[[ $(wc -l <"$LINT_LOG") == 6 ]]
git update-ref -d refs/remotes/origin/main
if FAIL_FORMAL=1 bash tools/hooks/pre-push.sh <<<"HEAD $tip refs/heads/new $zero"; then
    exit 1
fi
[[ $(tail -1 "$log") == " $tip" ]]
[[ $(git worktree list --porcelain | grep -c '^worktree ') == 1 ]]
