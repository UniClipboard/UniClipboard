#!/usr/bin/env bash
set -euo pipefail

root=$(git rev-parse --show-toplevel)
cd "$root"
# Git sets GIT_DIR for the hook. Keep nested Go modules in the same worktree
# when golangci-lint reads the staged diff.
export GIT_WORK_TREE="$root"
export GOWORK=off
# Git can export a relative worktree path to hooks. Preserve the diff base
# when the linter runs inside a nested Go module.
export GIT_WORK_TREE="$root"
args=(run -c "$root/.golangci-strict.yml" --allow-serial-runners)
if git rev-parse --verify HEAD >/dev/null 2>&1; then
    args+=(--new-from-rev=HEAD)
fi

# Process each staged package once and run it from its owning Go module.
packages=()
modules=()
while IFS= read -r -d '' path; do
    package=$(dirname "$path")
    for existing in "${packages[@]+"${packages[@]}"}"; do
        [[ "$existing" != "$package" ]] || continue 2
    done
    packages+=("$package")
    module=$package
    while [[ "$module" != "." && ! -f "$module/go.mod" ]]; do
        module=$(dirname "$module")
    done
    modules+=("$module")
done < <(git diff --cached --name-only --diff-filter=ACMR -z -- '*.go' ':!internal/luavm/**')

checked=()
for module in "${modules[@]+"${modules[@]}"}"; do
    for existing in "${checked[@]+"${checked[@]}"}"; do
        [[ "$existing" != "$module" ]] || continue 2
    done
    checked+=("$module")
    targets=()
    for index in "${!packages[@]}"; do
        [[ "${modules[index]}" == "$module" ]] || continue
        package=${packages[index]}
        if [[ "$package" == "$module" ]]; then
            targets+=(".")
        elif [[ "$module" == "." ]]; then
            targets+=("./$package")
        else
            targets+=("./${package#"$module"/}")
        fi
    done
    (cd "$module" && bash "$root/tools/hooks/golangci-lint.sh" "${args[@]}" "${targets[@]}")
done
