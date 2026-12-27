#!/usr/bin/env bash
# Exercise the real hook and Git worktrees without requiring a JVM or LAN.
set -euo pipefail
repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
mkdir -p "$repo/tools/hooks" "$repo/bin"
cp tools/hooks/{pre-push,pre-commit-lint,lint-files}.sh "$repo/tools/hooks/"
cd "$repo"
git init -q -b main
git config core.autocrlf false
git config user.email test@example.invalid
git config user.name Test
export LINT_LOG="$repo/lint.log"
cat >tools/hooks/golangci-lint.sh <<'SH'
#!/usr/bin/env bash
if [[ $1 == --push-fingerprint ]]; then echo pinned >>"$LINT_LOG.go"; echo pinned; exit 0; fi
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
touch go.mod .golangci-lint-version unchanged.ts deleted.swift old.kt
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

# A non-Go push must not even resolve or install the pinned Go linter.
git mv old.kt "new name.kt"
git rm -q deleted.swift
touch page.ts component.tsx script.mjs new.swift build.kts run.sh check.py
git add -- page.ts component.tsx script.mjs new.swift build.kts run.sh check.py
git commit -qm languages
languages=$(git rev-parse HEAD)
git update-ref refs/remotes/origin/main "$tip"
for tool in oxlint swiftlint ktlint ruff shellcheck; do
    cat >"bin/$tool" <<'SH'
#!/usr/bin/env bash
printf '%s' "${0##*/}" >>"$LINT_LOG.files"
printf ' <%s>' "$@" >>"$LINT_LOG.files"
echo >>"$LINT_LOG.files"
exit "${FAIL_FILES:-0}"
SH
    chmod +x "bin/$tool"
done
: >"$LINT_LOG.go"
bash tools/hooks/pre-push.sh --prepare "$languages"
bash tools/hooks/pre-push.sh <<<"HEAD $languages refs/heads/new $tip"
[[ ! -s "$LINT_LOG.go" ]]
diff - "$LINT_LOG.files" <<'EOF'
oxlint <./component.tsx> <./page.ts> <./script.mjs>
swiftlint <lint> <--no-cache> <./new.swift>
ktlint <./build.kts> <./new name.kt>
ruff <check> <./check.py>
shellcheck <./run.sh>
EOF
if FAIL_FILES=1 bash tools/hooks/pre-push.sh <<<"HEAD $languages refs/heads/new $tip"; then
    exit 1
fi
# An unavailable tool warns without suppressing other languages.
function type() {
    if [[ $2 == swiftlint ]]; then return 1; fi
    builtin type "$@"
}
export -f type
: >"$LINT_LOG.files"
bash tools/hooks/lint-files.sh "$tip" HEAD check 2>warning
grep -F 'swiftlint not found' warning
[[ $(wc -l <"$LINT_LOG.files") == 4 ]]
