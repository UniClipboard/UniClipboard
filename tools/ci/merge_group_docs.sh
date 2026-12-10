#!/usr/bin/env bash
set -euo pipefail

base=$(jq -er '.merge_group.base_sha' "$GITHUB_EVENT_PATH")
base_ref=$(jq -er '.merge_group.base_ref' "$GITHUB_EVENT_PATH")
candidate=$(jq -er '.merge_group.head_sha' "$GITHUB_EVENT_PATH")
head_ref=$(jq -er '.merge_group.head_ref' "$GITHUB_EVENT_PATH")
branch=${base_ref#refs/heads/}
queue_prefix="refs/heads/gh-readonly-queue/$branch/"
queue_entry=${head_ref#"$queue_prefix"}
if [[ "$base_ref" != refs/heads/* || "$head_ref" != "$queue_prefix"* ||
      ! "$queue_entry" =~ ^pr-([1-9][0-9]*)(-|$) ]]; then
  echo "Could not identify a pull request in the merge queue ref." >&2
  exit 1
fi
pr_number=${BASH_REMATCH[1]}

if [[ ! "$base" =~ ^[0-9a-f]{40}$ || "$candidate" != "$(git rev-parse HEAD)" ]] ||
   ! git merge-base --is-ancestor "$base" "$candidate"; then
  echo "The checked-out tree does not match the merge group event." >&2
  exit 1
fi

# The ref supplies a lookup key only. GitHub must bind the PR to this exact
# candidate before its review trailers or head SHA can be used.
query=$(cat <<'GRAPHQL'
query($owner: String!, $repo: String!, $pr: Int!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $pr) {
      number
      state
      baseRefName
      headRefOid
      body
      mergeQueueEntry { headCommit { oid } }
    }
  }
}
GRAPHQL
)
pr_json=$(
  for delay in 0 1 3; do
    sleep "$delay"
    if gh api graphql -f query="$query" -f owner="${GITHUB_REPOSITORY%/*}" \
        -f repo="${GITHUB_REPOSITORY#*/}" -F pr="$pr_number" |
        jq -ec --arg branch "$branch" --arg candidate "$candidate" --argjson pr "$pr_number" '
          .data.repository.pullRequest
          | select(.number == $pr and .state == "OPEN" and .baseRefName == $branch
                   and .mergeQueueEntry.headCommit.oid == $candidate
                   and (.body | type == "string")
                   and (.headRefOid | test("^[0-9a-f]{40}$")))
        '; then
      exit 0
    fi
  done
  echo "The GitHub merge queue entry does not match candidate $candidate for PR #$pr_number." >&2
  exit 1
)

reviewed_head=$(jq -er '.headRefOid' <<<"$pr_json")
if ! git cat-file -e "$reviewed_head^{commit}" 2>/dev/null; then
  git fetch --no-tags origin "refs/pull/$pr_number/head"
  if [[ "$(git rev-parse FETCH_HEAD)" != "$reviewed_head" ]]; then
    echo "The source commit for PR #$pr_number changed during candidate validation." >&2
    exit 1
  fi
fi

DOCSCHECK_PR_BODY=$(jq -r '.body' <<<"$pr_json")
export DOCSCHECK_PR_BODY
go run ./tools/docscheck -push-base "$base" -pr-head "$reviewed_head"
