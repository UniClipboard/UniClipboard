---
name: unic-e2e
description: Use before planning, writing, changing, consolidating or deleting UniClipboard E2E tests, fixtures, drivers or runners, including test-only tasks. Also use for runtime changes, device integration and independent replay. Use unic-bench as well for performance claims and unic-ui-gate for UI evidence.
---

# Reusable E2E delivery

Register native scenarios with the owning suite. Declare any new runtime
reads of shared files, cross-language fixtures and built subprocesses in
[the PR ownership manifest](../../../tools/ci/pr_owners.json). Include the
job that runs the workload. Keep unresolved inputs broad. Run
`python3 -B tools/ci/pr_selection_e2e.py` after changing these declarations.
Check the actual execution report for the expected workload and result.

Before any E2E edit, read all ten [design rules](../../../docs/guidelines/e2e-development.md#before-editing-e2e-tests).
Then read the [four responsibilities](../../../docs/architecture/e2e.md).
Before designing a case, open the matching row in the [samples](../../../e2e/samples/README.md)
and its linked implementation. Identify the Runner, Scenario, Driver and Lab.
Apply these rules even when production code is unchanged. In the existing plan, name
the owner, what to reuse or remove and how to prove any replacement equivalent.

1. Search the [suite index](../../../e2e/CASES.md) by behavior and both endpoint roles.
   Read the owning runner instructions and platform rules. Report existing coverage
   and the exact missing observation before writing a new case.
2. Fill the [handoff row](../../../docs/guidelines/e2e-development.md#handoff-template) in the existing DevLoop plan. Select REUSE,
   EXTEND, NEW or EXEMPT. Include a negative assertion and a bounded observation.
   Preserve the current role, approval and [resource limits](../../../docs/guidelines/devloop.md#execution-resources).
3. As implementer capture the baseline, exercise the focused case and related
   regressions, then update the owning catalog. Run `go run ./tools/docscheck`.
   Preserve the first failure, fresh-run evidence and cleanup status.
4. As verifier follow only the checked-in replay instructions on the candidate.
   Check that selected cases actually ran and establish the requested endpoint.
   Reject hidden state or weaker substitutions. Report missing permissions or
   resources as NOT_RUN for the affected claims.
5. Return the completed matrix, revision and artifact references through the existing
   handoff. Keep private lab data out of the repository and public receipts.
