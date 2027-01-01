# 0043 · Quick Panel interaction latency and reliability telemetry

- Status: Adopted. See the [execution receipt](../../exec/0043-quick-panel-telemetry.md) for implementation and acceptance.
- Date: 2026-12-02.
- Related decisions: [0014 Client observability](0014-client-observability-otlp.md), [0033 Standalone Quick Panel](0033-standalone-quick-panel.md), [0037 Resource and mobile power telemetry](0037-resource-and-power-telemetry.md).
- Landing targets: [Observability architecture](../../architecture/observability.md), [observability contract](../../contracts/observability-contract.md), [local service contract](../../contracts/local-service-contract.md), and [Quick Panel contract](../../contracts/desktop-quick-panel-contract.md).

## Context

Quick Panel runs in its own process. A global shortcut, double-tap modifier, tray menu, main-window button, or `unic-desktop --quick-panel` can open it.

Main-window startup metrics and periodic resource samples cannot describe Quick Panel activation. The offline IPC benchmark covers a narrower path and cannot show distributions across client platforms, window placement modes, or cold and warm activation. Diagnosis needs to distinguish first view composition, keyboard readiness, and initial history loading. It also needs to distinguish paste dispatch from target-application insertion.

## Decision

Reuse `unicd` as the sole Desktop OTLP exporter. Send fixed-schema records through the private local service socket using a bounded, nonblocking queue. Reuse the resource metrics transport pattern, the existing metrics preferences, and the disable barrier. A separate OTLP exporter in the panel would duplicate connection pools and shutdown work, and increase the panel's resident memory.

Combine monotonic durations from the activator and the panel instead of subtracting wall-clock timestamps. The activator measures target capture and process acquisition before IPC. The panel measures from activation receipt. This avoids errors from clock adjustments. It omits time before activation handling, one-way local IPC transit, and display presentation after view composition.

Use three milestones to distinguish view composition (`first_frame`), keyboard readiness (`input_ready`), and initial history loading (`history_ready`). The panel currently uses native window focus as the keyboard-readiness signal. Native acceptance must verify actual first-keystroke delivery. Future native presentation callbacks could narrow the interval between composition and display presentation.

Use bounded OTLP histograms and counters for activation stages, action dispatch outcomes, sessions, search, and preview latency. Use finer buckets between 100 and 500 milliseconds so changes around typical interaction times are distinguishable. Keep categorical diagnostic records in the local `desktop.quick_panel` debug log for investigations of individual sessions. Log placement mode and fallback category only. Paste dispatch may report `dispatched` or a finite failure reason. The target application owns insertion, so the client cannot claim insertion success.

Avoid per-activation PostHog product events. Their frequency would increase billable usage and a paste-success event would exceed what the client can observe. Do not add per-activation OTLP traces. The existing trace sample rate would give much smaller samples for stage distributions and would require propagating trace context across a separate process boundary.

Keep the existing export cadence and control switches. Drop work when the bounded queue is full. Reject unknown or invalid fields and keep identities, content, text, and raw errors out of both metrics and local diagnostic records. Verify usage and spend limits before remote enablement or release. See the [billing safeguards](../../contracts/observability-contract.md#11-telemetry-billing-safeguards) and the [instrument catalog](../../contracts/observability-signals-contract.md#16-quick-panel-latency-and-reliability-telemetry).

## Acceptance boundary

Verify the local service route and OTLP/HTTP export with real processes and a controlled local receiver. Check the sample schema, disable barrier, and separation between local logs and remote signals. Verify native focus and display timing independently on macOS, Windows, and Linux. Report those results in the execution receipt.
