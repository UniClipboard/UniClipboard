#!/usr/bin/env bash
# Exercise the real hook and Git worktrees without requiring a JVM or LAN.
set -euo pipefail
repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
mkdir -p "$repo/tools/hooks" "$repo/bin"
cp tools/hooks/pre-push.sh "$repo/tools/hooks/"
cd "$repo"
git init -q -b main
git config core.autocrlf false
git config user.email test@example.invalid
git config user.name Test
printf 'exit 0\n' >tools/hooks/golangci-lint.sh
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
git add .
git commit -qm base
base=$(git rev-parse HEAD)
git update-ref refs/remotes/origin/main "$base"
echo pushed >tracked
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
git update-ref -d refs/remotes/origin/main
if FAIL_FORMAL=1 bash tools/hooks/pre-push.sh <<<"HEAD $tip refs/heads/new $zero"; then
    exit 1
fi
[[ $(tail -1 "$log") == " $tip" ]]
[[ $(git worktree list --porcelain | grep -c '^worktree ') == 1 ]]
