---
name: unic-android-ui-gate
description: Use for native Android Compose screens, dialogs, navigation, visual regressions, flicker, motion, and changes to pixel checks or their CI runner.
---

# Native Android pixel gate

Read [Android rules](../../../app/android/AGENTS.md) and [replay](../../../app/android/README.md#android-pixel-gate).
Use unic-e2e before changing acceptance and unic-bench when changing rendering.
The suite lives in [androidTest](../../../app/android/src/androidTest/java/AndroidDesignSpecTest.kt).
Run locally before review. CI executes the emulator in mobile release acceptance,
regular batches and scheduled or manual mobile checks. A green PR alone supplies no pixel evidence.
Keep production free of probes and use only synthetic data on a disposable emulator.

## Choose the invariant before the sample

| Law | What must hold under the stated event |
| --- | --- |
| Continuity | Visible content survives pending work and intermediate frames. A real empty result can remove it. |
| Authenticity | Display a known value accurately. Unknown values cannot masquerade as defaults. |
| Refresh | Equivalent snapshots preserve visible pixels during passive refresh. |
| Locality | An action may repaint only its intended region. Check even a one-pixel leak. |
| Idempotency | Repeating a completed selection creates no redundant read or navigation. |
| Motion | A transition traverses intermediate states, ends at its destination and respects its timing. |
| Geometry | Stable controls keep their bounds, shape and alignment. |
| Identity | Unchanged content retains its semantic nodes and subscriptions. |

1. Reproduce with a deterministic stimulus and specify the protected region and observation window. Preserve the first failing run. Distinguish legitimate user feedback, explicit loading and real data changes.
2. Extend the generic evaluator only for a new failure mechanism. Keep page names and labels in fixtures. Add a row to the [sample bank](../../../app/android/src/androidTest/assets/designspec/counterexamples.tsv) with a unique ID, exact law, fault, runnable test method and symptom. Include an accepted control and a rejected mutation in GateFaultTest. Failure for another law is insufficient.
3. Register roots in AppTab and settings in SettingPage. Both themes and every ordered root pair are enumerated. Supply meaningful fixture data and assert the destination. Other entry points such as dialogs, nested flows and gestures need a dedicated interaction case and sample. Never silently filter an unsupported route.
4. Pause the Compose clock, advance through the transition, measure the actual rendered region, then restore the clock in finally. Platform ripples use real time. Avoid full-screen masks, arbitrary percentage tolerances, reduced animation scale and endpoint-only evidence. Keep semantic checks for effects pixels cannot expose.
5. Run the full replay and the receipt verifier. Include the candidate revision, APK hashes, route counts and first failure with the review. Keep private content out of fixtures and artifacts. A synthetic mutation proves evaluator sensitivity only. Report untested device paths separately.
