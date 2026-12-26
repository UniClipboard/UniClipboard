#!/usr/bin/env bash
# The candidate has passed both Linux fetches. Keep the PR bound to its actual diff.
set -euo pipefail
branch="automation/aur-cli-$IDENTITY"
if git diff --quiet -- release/products.toml; then exit 0; fi
gh auth setup-git
base_sha=$(git rev-parse HEAD)
git add release/products.toml
tree=$(git write-tree)
git -c user.name="Unic Release" -c user.email=release@uniclipboard.app commit \
  -m "fix(desktop): refresh the rolling AUR CLI lock to $IDENTITY" \
  -m "Docs-Verified: docs/architecture/releases.md" -- release/products.toml
make docs-check
remote=$(git ls-remote --heads origin "refs/heads/$branch")
if [[ -n "$remote" ]]; then
  git fetch --no-tags origin "refs/heads/$branch"
  head=$(git rev-parse FETCH_HEAD)
  test "$(git merge-tree --write-tree "$base_sha" "$head")" = "$tree"
else
  git push origin "HEAD:refs/heads/$branch"
  head=$(git rev-parse HEAD)
fi
existing=$(gh pr list --base main --head "$branch" --state all --json headRefOid,state,url,isCrossRepository)
if jq -e 'length > 0' <<< "$existing" >/dev/null; then
  jq -er --arg head "$head" 'select(length==1) | .[0] | select(.headRefOid==$head and .state=="OPEN" and .isCrossRepository==false) | .url' <<< "$existing"
  exit 0
fi
gh pr create --base main --head "$branch" \
  --title "fix(desktop): refresh the rolling AUR CLI lock to $IDENTITY" \
  --body "Both Linux packages passed shared source and integrity checks. Review the Arch build before merging. Run $GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID.

Docs-Verified: docs/architecture/releases.md"
