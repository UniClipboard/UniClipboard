# 0043 · Quick Panel Telemetry Execution Plan & Acceptance Receipt

- Decision: [0043-quick-panel-telemetry.md](../decisions/proposed/0043-quick-panel-telemetry.md)
- Contracts: [observability-contract.md](../contracts/observability-signals-contract.md#16-quick-panel-latency-and-reliability-telemetry), [local-service-contract.md](../contracts/local-service-contract.md)
- Status: Engineering & real-process OTLP/HTTP acceptance passed (native OS focus/present timing `QP-T6` remains `NOT_RUN`).

The process acceptance sends synthetic samples to the real `unicd` local API
and verifies export through a controlled local receiver. Native keyboard input
and display presentation require separate acceptance. Fleet-wide billing-limit
acceptance remains open and gates release or remote enablement.

## Acceptance Scenarios (defined prior to implementation)

| ID | Scenario | Expected Verification | Result |
|---|---|---|---|
| QP-T1 | Real-process OTLP/HTTP export via `POST /v1/diagnostics/quick-panel-sample` | The local receiver decodes points for all 10 Quick Panel instruments, including at least three open-duration points. It checks the four Resource keys. | `PASS` (`TestQuickPanelObservability`) |
| QP-T2 | Reject invalid sample payloads | The service returns HTTP `400` for the exercised unknown and duplicate fields, oversized payload, invalid enum values even in optional fields, invalid durations, and missing fields. | `PASS` (`TestQuickPanelObservability`, `TestValidateQuickPanelSample`) |
| QP-T3 | Disable barrier and temporary CLI isolation | The enabled standalone service exports the submitted sample. The service accepts the same sample with HTTP `204` when metrics are disabled or when it runs as a temporary service. The temporary service stays alive with an active exporter during the observation window and sends no Quick Panel metrics to its dedicated receiver. The reporter test covers in-flight IPC cancellation. | `PASS` (`TestQuickPanelObservability`, `TestReporterDisableCancelsInFlightAndDrains`) |
| QP-T4 | Local-only `desktop.quick_panel` debug log | The process test finds the debug record in local JSONL and finds no matching entry in received OTLP logs. | `PASS` (`TestQuickPanelObservability`, `TestRecordDesktopQuickPanelSampleLocalDebugLogAndCLITemporary`) |
| QP-T5 | Desktop Quick Panel end-to-end instrumentation (unit & controller/view tests) | `quickpanel.Controller` emits `prepare`/`apply`/`focus_return`/`total` action telemetry (`dispatched` for paste, `succeeded` for copy, `FailureCode` on failure); `quickpanelreport.Reporter` enforces 64-item nonblocking bound and immediate cancel on `SetEnabled(false)`. | `PASS` (`TestControllerTelemetryPasteCopyAndFailure`, `TestQPTelemetryMilestonesSearchPreviewAndSession`, `TestReporterSubmitDisableAndBounds`) |
| QP-T6 | Real-machine native focus/present timing on macOS / Windows / Linux | Physical/VM desktop session timing acceptance. | `NOT_RUN` |

## Execution Receipt

- Date: `2026-12-02`
- Commands:
  - `go test -race ./internal/observability/... ./app/service/internal/server/... ./app/desktop/internal/quickpanelreport/... ./app/desktop/internal/quickpanel/... ./app/desktop/internal/desktopui/... -run "TestValidateQuickPanel|TestRecordDesktopQuickPanel|TestReporter|TestControllerTelemetry|TestQPTelemetry" -v` -> `PASS`
  - `UNIC_E2E=1 go test ./e2e/cli -run TestQuickPanelObservability -v` -> `PASS` (`3.66s`)
  - `go run ./tools/docscheck` -> `ok`

Run the following command from the repository root to reproduce the process
acceptance and retain its manifest, binary hashes, scenarios and decoded OTLP.

```sh
UNIC_E2E_ARTIFACTS="$PWD/.build/quick-panel-pr" UNIC_E2E=1 \
  go test -count=1 ./e2e/cli -run '^TestQuickPanelObservability$' -v
```
