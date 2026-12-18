---
name: unic-e2e
description: Plan, implement or independently replay UniClipboard end-to-end tests for runtime changes, device integration and regressions. Skip prose-only edits. Use unic-bench as well for performance claims and unic-ui-gate for UI evidence.
---

# Reusable E2E delivery

1. Read the [standard](../../../docs/guidelines/e2e-development.md) and
   [suite index](../../../e2e/CASES.md). Search by behavior and both endpoint roles.
   Read the owning runner instructions and platform rules. Report existing coverage
   and the exact missing observation before writing a new case.
2. Fill the standard's handoff row in the existing DevLoop plan. Select REUSE,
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
