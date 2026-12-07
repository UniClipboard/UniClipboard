## Semantic Change

- **Trigger**: <!-- What condition, user action, input, or schedule triggers this change? -->
- **Before**: <!-- Previous behavior -->
- **After**: <!-- New behavior -->

## Affected Subsystems & Living Docs

- [ ] Architecture pages updated ([docs/architecture/README.md](../docs/architecture/README.md))
- [ ] Contracts updated ([docs/contracts/README.md](../docs/contracts/README.md)) — or N/A
- [ ] User docs (`docs-site/`) reviewed via `docs-site-reviewer` — or N/A
- [ ] Lessons / standards updated ([LESSONS.md](../LESSONS.md) / [docs/guidelines/go-development.md](../docs/guidelines/go-development.md)) — or N/A

## Verification

- Commands run:
  - `go run ./tools/docscheck`
  - `TMPDIR=/private/tmp go test -race ./...`
- Checks not run (and why):
  - <!-- e.g. Real-machine E2E not run (docs/tooling-only change) -->

<!--
If this PR touches or reviews any architecture page or its tracked paths,
uncomment and add one trailer per reviewed page at the end of the PR body
after a blank line (and keep it in the squash/merge commit message):

Docs-Verified: docs/architecture/overview.md
-->
