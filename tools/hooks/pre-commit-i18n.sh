#!/usr/bin/env bash
set -euo pipefail

catalogue=app/desktop/internal/i18n/locales.json
sources=':(glob)app/desktop/internal/desktopui/**/*.go'
if git diff --cached --quiet -- "$catalogue" "$sources" tools/i18ncheck tools/hooks/pre-commit-i18n.sh lefthook.yml; then
    exit 0
fi

snapshot=$(mktemp -d)
trap 'rm -rf -- "$snapshot"' EXIT
git ls-files -z -- "$catalogue" "$sources" |
    git checkout-index --stdin -z --prefix="$snapshot/"

go run ./tools/i18ncheck "$snapshot"
