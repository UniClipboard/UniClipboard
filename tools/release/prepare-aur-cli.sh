#!/usr/bin/env bash
# Request preparation only. A release PR still requires checks and review.
set -euo pipefail
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
open=$(gh pr list --base main --state open --limit 100 --json headRefName,isCrossRepository,url |
  jq -r --arg v "$VERSION" '.[] | select(.isCrossRepository==false and (.headRefName|startswith("release/cli-alpha-v"+$v+"-build."))) | .url')
if [[ -n "$open" ]]; then
  printf 'CLI Alpha preparation already open: %s\n' "$open"
  exit 0
fi
runs=$(gh run list --branch main --limit 100 --json displayTitle,status,url |
  jq -r --arg v "$VERSION" '.[] | select(.status!="completed" and
    (.displayTitle=="prepare-release-cli-alpha-"+$v or
    (.displayTitle|startswith("release-on-merge-release/cli-alpha-v"+$v+"-build.")))) | .url')
if [[ -n "$runs" ]]; then
  printf 'Release in progress: %s\n' "$runs"
  exit 0
fi
building=$(gh api "repos/{owner}/{repo}/actions/workflows/release-cli.yml/runs?branch=main&event=workflow_dispatch&per_page=50" |
  jq -r --arg v "$VERSION" '.workflow_runs[] | select(.status!="completed" and
    ((.head_commit.message // "") | startswith("release(cli): v"+$v+"-build."))) | .html_url')
if [[ -n "$building" ]]; then
  printf 'CLI publication in progress: %s\n' "$building"
  exit 0
fi
gh workflow run prepare-release.yml --ref main -f platform=cli -f channel=alpha -f version="$VERSION" -f base_branch=main
