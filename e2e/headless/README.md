# Headless acceptance

## v1 migration tag acceptance

Run the production CLI migration and daemon restart scenario with:

```sh
TMPDIR=/private/tmp UNIC_MIGRATION_TAGS_E2E=1 \
UNIC_MIGRATION_TAGS_ARTIFACTS=/private/tmp/unic-migration-tags \
go test ./e2e/headless -run '^TestProductionMigrationTags$' -count=1 -v
```

The scenario uses synthetic data only. It checks custom assignments, canonical
built-ins, unassigned definitions, name collisions, actual history/search filters,
restart persistence, automatic repair, target edits/deletions, unrelated history,
and damaged assignments. It also verifies persisted v1 favorites, stale or
missing favorite index rows, and the cleanup exclusion for old favorites
through daemon startup and restart. `receipt.json` binds source and binary
identities, fixture checksums and expected/actual mappings. `SHA256SUMS` checks
the receipt. Profiles, binaries and raw process logs are temporary.
Native GUI acceptance is outside this scenario.

The same scenario checks v1 palette/hex colors, default built-in colors,
protection of existing target overrides, automatic color completion and persistence
through the real service configuration API. Missing colors and color failures
must report partial completion.

## macOS daemon clipboard acceptance

```sh
UNIC_MACOS_CLIPBOARD_ARTIFACTS="$(mktemp -d /tmp/unic-macos-clipboard.XXXXXX)" \
go test -tags unic_e2e ./e2e/headless -run '^TestMacOSDaemonClipboard$' -count=1 -v
```

Run this from the active macOS desktop user's session. The test uses a private
named pasteboard and isolated daemon profiles. It checks headless startup,
explicit Desktop opt-in on an existing standalone generation, duplicate adapter
rejection, native content transfer, tracked application and lifecycle handoff. The daemon runs as a secondary
executable in a signed test bundle to verify notification ownership admission.
It also writes the concealed text format used by Bitwarden. It checks that
the service skips history and sync for the marked copy, records the local
block, preserves explicit clipboard access, and resumes ordinary capture.
The receipt binds source and binary hashes. The general pasteboard and native
application focus remain outside this test.

## macOS daemon update acceptance

```sh
UNIC_MACOS_UPDATE_ARTIFACTS="$(mktemp -d /tmp/unic-macos-update.XXXXXX)" \
go test -race ./e2e/headless -run '^TestMacOSDaemonUpdate$' -count=1 -v
```

The runner starts a real daemon and an isolated loopback release feed with an
ephemeral signing key. It checks scheduling without Desktop, overlapping manual
and automatic checks, cached selection, preference persistence, and the sibling
Update role handoff through a process fixture. It also checks numbered selection,
localized notes, tamper rejection, and verified transfer across daemon exit.
Check that the patch route rejects an unknown token and hands off only the signed bytes for the registered base. Verify a separate mirror lookup by patch digest. This checks transport only.

Reuse the same cached selection for each mirror lookup. Expect a probe and
download only for the enabled mirror. Confirm that disabling it, replaying a
response or supplying an expired, misbound, unsafe or incorrectly signed list
produces zero mirror requests and still delivers the verified origin bytes.
The receipt binds source and binary hashes. Native window behavior and
installation require separate acceptance.

## External HTTP and SSE acceptance

Run the feature-specific production test with:

```sh
TMPDIR=/private/tmp UNIC_HEADLESS_E2E=1 \
UNIC_HEADLESS_ARTIFACTS=/private/tmp/unic-external-api \
go test -race ./e2e/headless -run '^TestProductionExternalAPI$' -count=1 -v
```

The test builds the production CLI and daemon. It uses isolated profiles,
loopback sockets, two paired daemons, and the production adapter IPC with a
synthetic directory clipboard. It covers runtime configuration and lifecycle,
request security, clipboard representations, file streaming, retry semantics,
and SSE delivery and replay. The `external-api/manifest.json` and `SHA256SUMS`
files identify the source and binaries and record the completed checks. The
process logs and profiles are temporary. Native clipboard and settings-window
acceptance require a separate interactive session.
