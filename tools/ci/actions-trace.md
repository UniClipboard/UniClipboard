# GitHub Actions timing

Run from the repository root with authenticated GitHub CLI and uv.
For a completed workflow, paste its URL. Append `/attempts/N` to select an
attempt. The default is the latest attempt.

```sh
uv run tools/ci/actions_trace.py https://github.com/UniClipboard/UniClipboard/actions/runs/51844410405 --history 50
```

Open the binary `.pftrace` in [Perfetto](https://ui.perfetto.dev).
The adjacent JSON includes the selected attempt, job and step timings,
the sampled run IDs and heads, and nearest-rank p50 and p95 in seconds.
Both files live under `.artifacts/actions-trace/OWNER/REPO/RUN-ATTEMPT.*`.
Save the JSON before refreshing a rolling window. Treat job and step names
as repository data. The tool reads metadata only.

## Measure an authorized push

1. In the shell that will push, run `push_at=$(date -u +%FT%TZ)` immediately
   before the usual push. Keep the machine clock synchronized.
2. Confirm that the push updated the remote. Match the branch, head SHA
   and PR synchronization event to the run. PR edits can retrigger the same SHA.
3. Run `uv run tools/ci/actions_trace.py "$run_url" --push-at "$push_at" --history 50`.
   The timestamp persists locally by run ID across attempts. To correct a
   timestamp, supply it again. Use the same artifact directory across samples.

The current UniClipboard DevLoop policy requires one workflow, PR checks.
Recheck `ci.required_workflows` in `.github/devloop.yml` when policy changes.
The endpoint is the latest successful job completion in a successful run.
Conditional skips do not delay the endpoint. The result includes waiting
for reruns. Other workflow URLs measure only that workflow. A run URL alone
cannot recover the client push time. The report keeps push-to-green and
creation-to-green distributions separate. No push samples yields null percentiles.

History covers the latest 1–100 runs of the same workflow and event.
Without the flag the sample is the selected run alone. Each run counts
once, including distinct triggers for one SHA. An explicit attempt replaces
the latest attempt for that ID in the window. Failed, pending, cancelled,
all-skipped and incomplete results contribute no duration. Inspect counts
before interpreting the tail. With fewer than 20 successes p95 is the maximum.

## Read a job

- Queue spans job creation to start. This includes any dependency,
  approval or concurrency wait after creation. GitHub job metadata cannot
  isolate runner contention. Earlier workflow time stays outside this job.
- Setup spans job start through the initial sequence of recognized setup
  steps, including checkout, setup actions and dependency installation.
  Custom step names can change this estimate. Check the adjacent step track.
- Execution spans the first remaining step through job completion, including
  cleanup. Missing step timing leaves the split unknown. Skipped jobs appear
  as markers. Parallel jobs overlap, so their durations do not sum to latency.
