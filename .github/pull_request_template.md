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
  - `DOCSCHECK_PR_BODY="$(cat "$body")" go run ./tools/docscheck -pr-tip-base origin/main`
  - `TMPDIR=/private/tmp go test -race ./...`
- Checks not run (and why):
  - <!-- e.g. Real-machine E2E not run (docs/tooling-only change) -->

<!--
Set body to the file containing this final description. Fetch origin/main
before checking it. Copy one trailer per reviewed page from the branch tip
commit to the end of the description, outside this comment, after a blank
line. Keep those trailers in the squash or merge message.

Example trailer: Docs-Verified: docs/architecture/overview.md
-->
