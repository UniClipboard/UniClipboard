# End-to-end testing

Start with the [case index](CASES.md) and the [development standard](../docs/guidelines/e2e-development.md).
Search by action, direction and final observation. Read the suite guide before execution.
The [research report](../docs/exec/reusable-e2e-research.md) explains coverage gaps and deferred work.

Before editing tests or their infrastructure, follow
[unic-e2e](../.agents/skills/unic-e2e/SKILL.md) and read the
[mandatory design rules](../docs/guidelines/e2e-development.md#before-editing-e2e-tests).

Read the [architecture](../docs/architecture/e2e.md) and follow the
[closest runnable sample](samples/README.md) before designing a case.

## Find a replay

Run from the repository root unless the suite specifies another working directory.
These discovery commands do not deploy a worker or interact with devices.

```sh
rg -i 'clipboard|sync|paste' e2e/CASES.md e2e/cli/CASES.md app/desktop/e2e/CASES.md
make desktop-e2e-list SUITE=smoke
go run ./e2e/real plan --lab e2e/real/lab.example.toml
python3 -B e2e/ios-sync-latency/run.py --list-cases
```

Use the existing selector for the suite. For example, verify representation bytes in
isolated directories with the first command. Use the second for Desktop history interaction.
Read the [Desktop prerequisites](../app/desktop/e2e/README.md) before native execution.

```sh
UNIC_E2E=1 go test ./e2e/cli -run '^TestCLI$/^content-formats$' -count=1 -v
make desktop-e2e CASE=history-search-copy
```

For multi-device runs select a private lab and follow the [resource procedure](../docs/guidelines/devloop.md#execution-resources).
Do not deploy example addresses or use personal devices. Some flows reinstall apps or
replace clipboards. Confirm isolation, permission and ownership before any such step.
Use a fresh output directory for each run. Verify the selected case count, final assertions,
first failure and cleanup. Retain the suite report and checksums when supplied.
A listing, preflight, skipped test or successful build is insufficient evidence.

## Maintain the index

Use suite-qualified native selectors. Keep exact steps in the owning suite.

- For CLI or Desktop update the txtar header and regenerate its local index using
  the owning guide. Keep the root links to both catalogs.
- For a new top-level E2E directory add a local link in [CASES.md](CASES.md).
  Identify helpers and historical entries explicitly. For new mobile flows link each
  module under its owning scenario. A flow may be only one step.
- When adding a selectable scenario update its behavior, environment, entry and limits.
  Verify selector names against the runner and review any claims of physical coverage.
- Run `go run ./tools/docscheck`. It checks relative links, root directory coverage,
  mobile flow references and CLI/Desktop script membership. It does not execute cases,
  check prose against behavior or replace suite-specific catalog validation.
  Run these checks for the generated catalogs.

```sh
go test ./e2e/cli -run '^TestCatalog$' -count=1
python3 -B app/desktop/e2e/run.py catalog
```

To test the checker itself, stage the intended inputs or use a clean checkout.
Run `bash tools/docscheck/e2e-catalog.sh` from the root with Git, Go and shasum.
It builds the staged tree in a disposable local clone, introduces six catalog faults
and restores the catalogs. Inspect the printed directory under `.cache/` for the
source tree ID, accepted and rejected reports and SHA256SUMS.
