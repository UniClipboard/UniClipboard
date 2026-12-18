# E2E consolidation plan

Apply the [ten rules](../guidelines/e2e-development.md#before-editing-e2e-tests)
and [ownership boundaries](../architecture/e2e.md) throughout. Keep the existing
DevLoop plan and handoff. Record one row per claim.

## Sample acceptance gate

1. Replay each [sample](../../e2e/samples/README.md) from the candidate.
   Inspect the named endpoint, negative assertion, selected child, native
   artifacts and cleanup. Record the source, build and lab identity privately.
2. Exercise failure paths. Reject empty selection, skipped required children,
   stale evidence, cleanup failure and a nonzero child exit after partial success.
   Missing lab permission must stop before device interaction.
3. Require two independent fresh runs for changed multi-device workflows.
   Retain the first failure. Keep missing resources as NOT_RUN.
4. Present the matrix for review. Wait for sample acceptance and an explicit
   migration decision. Keep all existing paths until equivalent coverage is proven.

## Ordered implementation

| Step | Scope | Exit evidence |
|---|---|---|
| 3.1 Runner reliability and baseline | Inventory selectors and callers. Check Make pipelines, CLI locks, process shutdown, directory test selection and mobile teardown. | A failed child, missing case or failed cleanup cannot produce PASS. |
| 3.2 Driver | Reuse mobile flow, pairing and identity checks across conflict, transfer and cross-app runs. Share repeated Desktop operations. | Same approval, fingerprint, privacy and native input checks without loading a foreign controller. |
| 3.3 Lab | Bind roles independently of hardware. Share DERP fixtures and source capture where compatible. | Swapping an eligible device leaves business assertions unchanged. Verify build and driver provenance. |
| 3.4 Scenario | Start with PNG to Paint. Reuse common delivery assertions for individual and batch runs. Preserve platform-specific paste, MIME, no-duplicate and no-echo observations where applicable. | Compare the same payload, endpoint, timing bounds, forbidden effects and evidence before and after. |
| 3.5 Runner | Consolidate lifecycle and build ownership. Compare Twohost with Real, including HTML order, restart and historical replay. | Verify all callers including benchmarks and CI. Retire a controller only after parity. |
| 3.6 Discovery | Reuse suite catalogs, align Desktop and CI selection and expose list, plan, doctor and run through one entry. | An agent can find and replay one case without duplicating suite metadata. |

Keep release, packaging, Engine internals and platform-specific fixtures in
their owning suites. Verify a replacement against the last compatible revision
if the old command has drifted. An unavailable baseline keeps deletion blocked.
