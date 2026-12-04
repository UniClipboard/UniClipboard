# 0045 Phase 2 acceptance

This receipt covers local audit evidence and management. See the
[pipeline architecture](../architecture/pipeline.md#local-audit-log) and the
[local service contract](../contracts/local-service-contract.md#local-audit-log).

## Reproduce

Run on macOS from the repository root. Each scenario uses an isolated profile
and synthetic data. The software-view case uses the production Desktop
renderer and service with an injected export destination.

```sh
audit_receipts=$(mktemp -d /private/tmp/unic-audit-phase2.XXXXXX)
TMPDIR=/private/tmp UNIC_HEADLESS_E2E=1 UNIC_HEADLESS_ARTIFACTS="$audit_receipts" \
  go test -race ./e2e/headless -run '^TestProductionHeadless$' -count=1 -v

action_receipts=$(mktemp -d /private/tmp/unic-audit-action.XXXXXX)
TMPDIR=/private/tmp UNIC_ACTION_RECEIPTS="$action_receipts" \
  go test -race ./e2e/actioncontent -count=1 -v

channel_receipts=$(mktemp -d /private/tmp/unic-audit-channel.XXXXXX)
TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_ARTIFACTS="$channel_receipts" \
  go test ./e2e/cli -run '^TestMarketplaceLivePluginUpdate$' -count=1 -v

make desktop-e2e CASE=data-binding
```

The headless manifest records the source commit, source-file checksums,
binary checksums, and assertions. The headless receipt includes filtered JSONL
and CSV exports, trace details, and a synthetic slow export with 400 traces.
The first run stopped after the burst fixture failed to reach its expected
trace count. The paced fixture requires each group of 40 traces to commit
before adding the next group. The first paced run timed out with a reduced
Unix socket receive buffer. The final run passed with the normal socket
settings and paused reads after the first export bytes. The exact cause of
the reduced-buffer timeout remains unverified.

The final macOS ARM64 process run verified rollback after an injected SQLite
failure, retained history after clear, and a rejected late audit write. The
slow export ended with a generation conflict. The observed submission and
clear took 18 ms and 95 ms in that run.

The Action receipt uses a real plugin subprocess. The plugin writes a fixture
marker before cancellation and can return an ordinary URL as text. The audit
record keeps the source and result relationship and the local outcome. The
current Action contract carries text alone. The audit record reports a possible
external effect as unknown and omits the URL.

The channel receipt records successful add, policy change, and removal through
the service. The scenario checks that a stale revision adds no removal event
and that provider metadata stays outside the audit record.

The Desktop software-view case passed export, retention, clear confirmation,
and service restart. The unchanged history count confirmed the separation
between the audit and history stores. Linux ARM64 and Windows ARM64 Desktop
builds passed.

## Acceptance limits

Native Desktop save dialogs and system clipboard behavior remain unverified
in this receipt. The headless application check uses a separate adapter
process and a directory-backed clipboard fixture. The slow export exercises
functional isolation and generation change. The matched latency workloads,
near-capacity clear, and disk high-water measurement remain open. The writer
prunes against its disk target. SQLite journals can grow during a clear
transaction before checkpointing.

Docs-Verified: docs/architecture/pipeline.md
Docs-Verified: docs/architecture/desktop-runtime.md
