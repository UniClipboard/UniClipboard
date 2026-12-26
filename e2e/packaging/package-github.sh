#!/usr/bin/env bash
# Exercise package submission with real Git and disposable GitHub stand-ins.
set -euo pipefail
unset BASH_ENV

publisher=$(cd "$(dirname "$0")/../.." && pwd)/tools/release/package-github.sh
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
export FIXTURE_DIR="$fixture"
export PRODUCT_VERSION=2.5.0 PRODUCT_BUILD=8 PACKAGE_FORK=release/Extras
branch=refs/heads/uniclipboard-2.5.0-build.8
package=bucket/uniclipboard.json

git init -q -b master "$fixture/upstream"
git -C "$fixture/upstream" config user.name Fixture
git -C "$fixture/upstream" config user.email fixture@example.test
cd "$fixture/upstream"
mkdir -p .github/workflows bucket
printf 'name: Package checks\n' > .github/workflows/checks.yml
printf '{"version":"2.4.0.6"}\n' > "$package"
git add .
git commit -qm 'Initial upstream'
git clone -q --bare . "$fixture/fork.git"
git clone -q --bare . "$fixture/behind.git"

printf 'upstream\n' > upstream-only
git add upstream-only
git commit -qm 'Advance upstream'
upstream_tip=$(git rev-parse HEAD)

git clone -q "$fixture/fork.git" "$fixture/fork-work"
git -C "$fixture/fork-work" config user.name Fixture
git -C "$fixture/fork-work" config user.email fixture@example.test
cd "$fixture/fork-work"
printf 'fork\n' > fork-only
git add fork-only
git commit -qm 'Advance fork independently'
git push -q origin master
fork_tip=$(git rev-parse HEAD)

cd "$fixture"
mkdir -p bin tools/release
printf '{"version":"2.5.0.8"}\n' > manifest.json
# Other process acceptance tests exercise the Stable selection check.
touch tools/release/package_channel.py
cat > bin/gh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
case "$1 $2" in
    'auth setup-git'|'pr list') ;;
    'repo view') echo master ;;
    'repo sync')
        echo sync >> "$FIXTURE_DIR/activity"
        git --git-dir="$FIXTURE_FORK" fetch "$FIXTURE_DIR/upstream" master:master
        ;;
    'pr create')
        echo pr >> "$FIXTURE_DIR/activity"
        echo 'https://example.test/package/pull/1'
        ;;
    *) exit 1 ;;
esac
EOF
chmod +x bin/gh
export PATH="$fixture/bin:$PATH"
export GIT_CONFIG_COUNT=2
export GIT_CONFIG_KEY_0="url.file://$fixture/upstream.insteadOf"
export GIT_CONFIG_VALUE_0=https://github.com/ScoopInstaller/Extras.git

submit() {
    export FIXTURE_FORK="$fixture/$1.git"
    export GIT_CONFIG_KEY_1="url.file://$FIXTURE_FORK.insteadOf"
    export GIT_CONFIG_VALUE_1=https://github.com/release/Extras.git
    bash "$publisher" pr ScoopInstaller/Extras 'Update Scoop manifest' "manifest.json=$package"
}

submit fork
[[ $(cat activity) == pr ]]
[[ $(git --git-dir=fork.git rev-parse master) == "$fork_tip" ]]
[[ $(git --git-dir=fork.git rev-parse "$branch^") == "$upstream_tip" ]]
[[ $(git --git-dir=fork.git diff-tree --no-commit-id --name-only -r "$branch") == "$package" ]]
git --git-dir=fork.git show "$branch:$package" | cmp - manifest.json
release_tip=$(git --git-dir=fork.git rev-parse "$branch")

printf 'name: Updated package checks\n' > upstream/.github/workflows/checks.yml
git -C upstream commit -qam 'Update upstream workflows'
# A retry reuses the pushed branch, even if the upstream workflow has since changed.
submit fork
[[ $(cat activity) == $'pr\npr' ]]
[[ $(git --git-dir=fork.git rev-parse "$branch") == "$release_tip" ]]

# If workflow files differ on a fast-forwardable fork, preserve the existing sync path.
submit behind
[[ $(cat activity) == $'pr\npr\nsync\npr' ]]
[[ $(git --git-dir=behind.git rev-parse master) == "$(git -C upstream rev-parse HEAD)" ]]
[[ $(git --git-dir=behind.git rev-parse "$branch^") == "$(git -C upstream rev-parse HEAD)" ]]

# The Windows publishers use GitHub Git data against the same diverged fork.
python3 "$(dirname "$publisher")/../../e2e/packaging/windows_submission.py"
