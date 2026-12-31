#!/usr/bin/env bash
# Exercise the staged tree (HEAD on a clean checkout) without changing the user's files.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
mkdir -p .cache
out=$(mktemp -d "$PWD/.cache/catalog-proof.XXXXXX")
echo "$out"
sandbox=$(mktemp -d)
trap 'rm -rf "$sandbox"' EXIT

git rev-parse HEAD > "$out/base"
git write-tree > "$out/tree"
git clone -q --shared --no-checkout "$PWD" "$sandbox"
git checkout-index -a --prefix="$sandbox/"
cd "$sandbox"
git read-tree "$(cat "$out/tree")"
go build -o "$sandbox/check" ./tools/docscheck
./check > "$out/clean.log"

# Break discovery, membership, uniqueness and link resolution in one pass.
cp e2e/CASES.md "$out/index.md"
mkdir e2e/missing-case
touch e2e/missing-case/run.go
sed '/m2d-setup.mjs/d' "$out/index.md" > e2e/CASES.md
printf '\n[duplicate](../app/mobile/e2e/flows/search.mjs)\n[broken](absent.md)\n' >> e2e/CASES.md
touch e2e/cli/testdata/unregistered.txtar app/desktop/e2e/cases/unregistered.txtar
if ./check > "$out/rejected.log"; then
    echo "Expected invalid catalogs to fail" >&2
    exit 1
fi
for needle in 'missing suite e2e/missing-case' 'm2d-setup.mjs, found 0' \
    'search.mjs, found 2' 'broken link absent.md' \
    'testdata/unregistered.txtar, found 0' 'cases/unregistered.txtar, found 0'; do
    grep -F "$needle" "$out/rejected.log"
done

cp "$out/index.md" e2e/CASES.md
rm e2e/missing-case/run.go e2e/cli/testdata/unregistered.txtar app/desktop/e2e/cases/unregistered.txtar
./check > "$out/restored.log"
cd "$out"
shasum -a 256 base tree index.md ./*.log > SHA256SUMS
shasum -a 256 -c SHA256SUMS
