#!/usr/bin/env bash
set -euo pipefail

root=$(git rev-parse --show-toplevel)
cd "$root"
# Git sets GIT_DIR for the hook. Keep nested Go modules in the same worktree
# when golangci-lint reads the staged diff.
export GIT_WORK_TREE="$root"
export GOWORK=off
# Use a file so a failed git diff cannot look like an empty change set.
paths=$(mktemp)
trap 'rm -f "$paths"' EXIT
pathspec=('*.go' ':!internal/luavm/**')
if [[ ${1:-} == --push ]]; then
    base=${2:?missing push base}
    git diff --no-renames --name-only -z "$base" HEAD -- "${pathspec[@]}" >"$paths"
    args=(run -c "$root/.golangci.yml" --allow-parallel-runners --new-from-rev="$base")
    goflags=$(go env GOFLAGS)
    export GOFLAGS="${goflags:+$goflags }-trimpath=false"
else
    git diff --cached --name-only --diff-filter=ACMR -z -- "${pathspec[@]}" >"$paths"
    args=(run -c "$root/.golangci-strict.yml" --allow-serial-runners)
    if git rev-parse --verify HEAD >/dev/null 2>&1; then
        args+=(--new-from-rev=HEAD)
    fi
fi

# Group packages by their nearest Go module. A rename can affect both packages.
files=()
packages=()
modules=()
while IFS= read -r -d '' path; do
    package=$(dirname "$path")
    if [[ ${1:-} == --push ]]; then
        if [[ -f $path && ! -L $path ]]; then
            files+=("./$path")
        elif ! compgen -G "$package/*.go" >/dev/null; then
            continue
        fi
    fi
    for existing in "${packages[@]+"${packages[@]}"}"; do
        [[ "$existing" != "$package" ]] || continue 2
    done
    module=$package
    while [[ "$module" != "." && ! -f "$module/go.mod" ]]; do
        module=$(dirname "$module")
    done
    if [[ ${1:-} == --push && ! -f $module/go.mod ]]; then
        continue
    fi
    packages+=("$package")
    modules+=("$module")
done <"$paths"

if (( ${#files[@]} )); then
    bash tools/hooks/golangci-lint.sh fmt --diff --diff-colored=false "${files[@]}"
fi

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
