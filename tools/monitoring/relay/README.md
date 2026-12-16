# Cloud Relay quality

## Scope

Use this kit with a private, non-billable local collector. Production collection and paging remain disabled. The [telemetry contract](../../../docs/contracts/observability-contract.md#12-cloud-relay-quality) defines admission, labels and the release gate. A successful storage operation confirms sender-side Relay storage. The receive and automatic write panels show independent receiver populations. Offline catch-up, policy, missing consent and export loss can change these populations. Never divide their counts to estimate delivery or calculate a sender-to-clipboard duration.

## Local setup

1. Configure an isolated host with telemetry and metrics enabled and an HTTPS OTLP base URL on a literal loopback address. Use a trusted test certificate. Keep logs, traces and product analytics off. Use a collector that accepts OTLP HTTP protobuf on `/v1/metrics`. Keep the collector local and disable forwarding.
2. Expose cumulative counters and classic histograms through a Prometheus exporter with standard name and unit translation. Verify `unic_relay_operations_total`, `unic_relay_duration_seconds_bucket`, `unic_relay_duration_seconds_count` and `unic_relay_bytes_per_second_bucket`. Keep one writer per cumulative series. Use a separate scrape target per test client. Never attach installation identifiers. Run `increase` or `rate` before summing targets.
3. Import [dashboard.json](dashboard.json) into Grafana. Select the Prometheus data source. Filter by node, platform or size. Use the default All size selection for stages without byte counts. Directory lookups appear under unknown. The size filters use bytes observed at that stage.
4. Add [rules.yml](rules.yml) to Prometheus rule_files. Point Prometheus at a private Alertmanager. Use [alertmanager.yml](alertmanager.yml) only with a local receiver at `127.0.0.1:19094/relay`. The example groups by alert name, node and size class. It waits 30 seconds, groups updates for five minutes, repeats after four hours and sends recovery notifications. Set the deployment-specific dashboard and runbook links and an approved receiver before any production use.
5. Validate time series, resets, ingestion loss and clock alignment with an isolated replay before enabling alerts. Idle or absent clients cannot establish service health.

The [local Prometheus configuration](prometheus.yml) restricts scraping to Relay metric names. Use the following example with an OpenTelemetry Collector distribution that includes the Prometheus exporter. Supply a trusted certificate with a loopback IP SAN and its private key through local file paths. Bind the Prometheus and Alertmanager web listeners to loopback and disable Alertmanager clustering. Use separate storage directories for the drill.

```yaml
receivers:
  otlp:
    protocols:
      http:
        endpoint: 127.0.0.1:4318
        tls:
          cert_file: ${env:RELAY_CERT_FILE}
          key_file: ${env:RELAY_KEY_FILE}
exporters:
  prometheus:
    endpoint: 127.0.0.1:9464
service:
  pipelines:
    metrics:
      receivers: [otlp]
      exporters: [prometheus]
```

Set the host telemetry endpoint to `https://127.0.0.1:4318` before startup. Confirm that the first two scrapes contain samples before evaluating counter increases. New time series need a previous sample. A short session can therefore escape detection.

## Alert policy

Evaluate each official node every minute. The baseline is the median of qualifying ten-minute windows sampled every ten minutes over the previous seven days, excluding the last hour. Relative alerts require baseline data. The thresholds below are starting values for replay. Calibrate against representative traffic and export coverage before production.

| Rule | Trigger | Hold |
| --- | --- | --- |
| RelayStoreZero | At least 20 eligible attempts in ten minutes with zero successes, including a missing success series | 5 min |
| RelayStoreDegraded | At least 50 attempts in ten minutes, at least one success and a drop exceeding five percentage points from baseline | 10 min |
| RelayStoreSlow | At least 50 successful observations per size class in ten minutes and P95 above both one second and twice baseline | 10 min |
| RelaySignalMissing | No increase in heartbeat, connect, reconnect, store or receive counters for 15 minutes | 10 min |

All rules keep firing for five minutes after the expression clears. Missing traffic can clear a volume-based rule. Verify recovery with fresh successes before closing an incident. Low traffic with fresh heartbeats stays quiet. Missing signals also cover an empty client population. Keep the signal rule disabled for any region without expected active clients.

## Triage

1. Open the affected node. Check sample counts, scrape health, exporter failures and dropped records. Check other signals in the same time window. Confirm that active test clients exist.
2. Compare directory and credential results with connection errors. Inspect refresh, retries and fallback counts. Separate client cancellation and quota limits from service failures.
3. Compare creation, grant, upload, commit and publication latency within one size class. Inspect download and decryption separately. Check automatic writes only after confirming receipt. Exclude mixed paths from pure storage success.
4. Confirm recovery through fresh successful traffic and a resolved notification. Keep timestamps, aggregate counts and the test versions. Exclude raw requests, endpoints, keys and clipboard data.

## Reproduce

Use Prometheus 3.5.0 and Alertmanager 0.28.1 tools on PATH. Run from the repository root.

```sh
python3 tools/monitoring/relay/drill.py
go test -race ./engine -run '^Test(OfficialRelayFleetEndToEnd|HybridRelayLevel3MidTransferP2PHandoff|AutomaticClipboardIgnoresStaleReceiptFromAnotherPeerE2E)$' -count=1 -v -artifacts
go test -race ./internal/observability -run '^TestRelayQualityExportE2E$' -count=1 -v -artifacts
```

The rule fixtures exercise independent node failure, recovery, low traffic, missing signals, latency and success baselines. The separate notification replay posts the same synthetic China alert twice to a temporary Alertmanager and resolves it. Only the replay uses ephemeral ports and shortened grouping delays. Expect one firing and one resolved webhook. The Go artifacts contain aggregate counts. Run the exporter case again without -race for timing. It measures 200 warmed loopback commits with local aggregation enabled and then disabled. It excludes export time. Scheduling, the fixed order and connection reuse limit comparisons. Service-name fixtures exercise the shared exporter on the host platform. Native app validation and hosted delivery require separate evidence.
