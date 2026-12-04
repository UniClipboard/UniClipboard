# Audit Log service benchmark

This runner compares three isolated `unicd` processes. The pre-Audit arm measures
the feature delta. The current audit-disabled control measures the recorder and
its storage work against the current production build.

Build the two production binary pairs and the audit-disabled control with the
same Go toolchain. The overlay changes only the existing Engine option for the
control binary. The runner checks the embedded Go version and build settings
of all three daemons before starting.

```sh
repo=$(pwd)
fixtures=$(mktemp -d /tmp/unic-audit-bench.XXXXXX)
mkdir -p "$fixtures/baseline" "$fixtures/pre-audit" "$fixtures/current"
git archive 263a55098 | tar -x -C "$fixtures/baseline"
(
  cd "$fixtures/baseline"
  go build -trimpath -buildvcs=false -ldflags='-s -w' \
    -o "$fixtures/pre-audit/" ./app/service/cmd/unic ./app/service/cmd/unicd
)
go build -trimpath -buildvcs=false -ldflags='-s -w' \
  -o "$fixtures/current/" ./app/service/cmd/unic ./app/service/cmd/unicd
python3 "$repo/tools/bench/cmd/unic-audit-service-bench/control_overlay.py" \
  "$repo" "$fixtures/audit-off-overlay"
go build -trimpath -buildvcs=false -ldflags='-s -w' \
  -overlay "$fixtures/audit-off-overlay/overlay.json" \
  -o "$fixtures/unicd-audit-off" ./app/service/cmd/unicd
go run ./tools/bench/cmd/unic-audit-service-bench \
  --baseline-bin "$fixtures/pre-audit" \
  --current-bin "$fixtures/current" \
  --audit-off "$fixtures/unicd-audit-off" \
  --output "$fixtures/report"
```

Each arm uses a fresh profile with sync and telemetry disabled. A real local
service request commits each distinct 1 KiB synthetic text. The runner takes
native per-process samples before, during and after the workload at a target
100 ms interval. It rotates the arm order for successive rounds. Run this
benchmark without overlapping GUI measurements or builds on the same host.

The report records the daemon and CLI binary hashes and Go build metadata,
process IDs, actual sample intervals, cumulative CPU time, physical footprint,
submission latency and start lag. It also records Audit list and detail request
latencies after recovery, and SQLite file sizes before and after daemon shutdown.
An arm verifies all History IDs. The enabled arm also verifies every Audit trace,
checks for dropped or incomplete records, and validates the returned detail.

The report is at `service-report.json` in the new output directory. Each
completed or failed arm is saved with its daemon log. Keep that output when
retrying and supply a new output directory. Record the source revisions and any
worktree patch beside the report when a binary comes from a source snapshot.

The default workload uses 400 submissions at 20 per second in each arm, three
rounds, and an eight-second idle window. The workload measures local submission
and Audit database activity. It excludes peer transfer and clipboard capture.
