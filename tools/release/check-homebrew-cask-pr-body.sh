#!/usr/bin/env bash
# Check the proposed body with the same template and checker as Homebrew Cask.
set -euo pipefail

body=${1:?PR body path required}
title=${2:?PR title required}
: "${RUNNER_TEMP:?RUNNER_TEMP required}"
test -s "$body"

template="$RUNNER_TEMP/homebrew-pr-template.md"
checker="$RUNNER_TEMP/homebrew-check-template.rb"
gh api 'repos/Homebrew/homebrew-cask/contents/.github/PULL_REQUEST_TEMPLATE.md?ref=main' --jq .content |
  ruby -rbase64 -e 'STDOUT.write(Base64.decode64(STDIN.read))' > "$template"
gh api 'repos/Homebrew/.github/contents/.github/scripts/check_template.rb?ref=main' --jq .content |
  ruby -rbase64 -e 'STDOUT.write(Base64.decode64(STDIN.read))' > "$checker"

test "$(env -u GH_TOKEN ruby "$checker" pull-request "$body" "$template" "$title" Homebrew/homebrew-cask)" = true
test "$(env -u GH_TOKEN ruby "$checker" pull-request-description "$body" "$template" "$title" Homebrew/homebrew-cask)" = true
