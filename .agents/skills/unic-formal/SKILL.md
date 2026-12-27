---
name: unic-formal
description: Assess UniClipboard state-machine risk and verify TLA+ properties against Go and E2E evidence. Use for competing callbacks, cancellation, retries, multi-path delivery, durable commits, crash recovery, pairing, revocation, model changes or counterexample analysis. Skip purely visual or wording edits with unchanged behavior.
---

# UniClipboard formal verification

Read the [project standard](../../../docs/guidelines/formal-verification.md) and the affected contract. Follow the current DevLoop assignment and user scope. For model-only work, stop at the requested design evidence. Keep production changes and device execution out of that scope.

## Decide what needs checking

- Describe one concrete event order and its forbidden effect. Classify each guarantee F0–F3 by impact. Use the highest applicable level. Keep the existing DevLoop tier and E2E observation level.
- Search `formal/`, the owning Go package, [case catalog](../../../e2e/CASES.md) and prior verification matrix for matching behavior. Reuse IDs, models, drivers and test selectors. For F0 continue the ordinary workflow. For F1 add a deterministic regression and explain the model choice.
- In the existing plan identify affected guarantees, safety, progress assumptions, bounds and observation points. Follow [DevLoop gates](../../../docs/guidelines/devloop.md#ci-and-delivery-gates). A read-only planner reports the plan. Preserve required approvals for changes to public behavior.

## Verify the design

For F2/F3 and any modeled F1 use [formalcheck](../../../formal/README.md) and the domain replay instructions. See the [LAN walkthrough](../../../docs/guidelines/formal-verification.md#replay-the-lan-example) for a working example.

1. Separate volatile state, durable decisions and in-flight messages. Identify every real commit boundary, crash cut and stale result. Show that success and challenged states are reachable.
2. Run the correct bounded model and inspect completion, properties, fairness and queue status. Record tool version, parameters, generated and distinct states and omissions. A previous run only covers its recorded inputs.
3. For F2/F3 run focused mutations. Match each expected violation and event trace. Distinguish an expected mutant TRACE from a correct-model failure. Preserve the first unexpected trace and fix its cause before proceeding.
4. Reduce a counterexample to actions and allowed observations. Retain a regression at the lowest layer that can control the order. If production has extra intermediate states, describe how they map to model states.

## Hand off evidence

At Gate 2 use the [development command](../../../formal/README.md#pr-ci) for F2, F3 and modeled F1. Run `go run ./tools/formalcheck dev --risk LEVEL --base BASE` with the chosen risk and starting commit. Add `--modeled` for F1. F0 and ordinary F1 skip TLC. Check that the selected domains cover every affected guarantee. Resolve omissions in `formal/registry.yaml` or the matrix and rerun. Retain the report with the tested revision and input identity.

At Gate 3 check that evidence against the candidate. Repeat affected checks for missing, stale or changed inputs. Git hooks, PR checks and merge groups do not run TLC. The ten-PR batch verifies every registered domain independently. LAN acceptance remains separate. Preserve pending native observations and record the machine verdict separately.

For manual evidence collection in matrix mode, run `go run ./tools/formalcheck matrix DOMAIN --snapshot` before tests. Follow the [matrix instructions](../../../formal/README.md#检查验证追踪矩阵) to join saved results. Keep the pre-change matrix report and compare Go declarations with `--baseline`. Review receiver, signature and call-order findings. Report gaps by guarantee ID and keep physical claims separate from local results.

Use [unic-e2e](../unic-e2e/SKILL.md) before runtime changes or E2E planning. Put each property ID in the existing handoff. Name the contract, model action, Go transaction or guard, test selector, device roles, bounded positive and negative assertions, and replay command. Follow existing lab authorization and cleanup rules.

Report PASS, FAIL or NOT_RUN per layer with tested revision, working-tree identity, redacted evidence and unresolved gaps. F3 needs independent protocol review and physical verification of device claims. If access is missing, continue independent checks and leave the affected observations open. Route failures back through the [feedback rules](../../../docs/guidelines/formal-verification.md#feedback-from-failures).
