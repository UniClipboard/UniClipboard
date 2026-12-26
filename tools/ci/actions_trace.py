# /// script
# requires-python = ">=3.11"
# dependencies = ["perfetto==0.60.0", "protobuf>=6.31"]
# ///
"""Export one GitHub Actions attempt and summarize comparable pipeline runs."""

import argparse
import json
import math
import re
import subprocess
from collections import Counter
from datetime import datetime
from pathlib import Path

from perfetto.protos.perfetto.trace.perfetto_trace_pb2 import Trace, TrackEvent

RUN = re.compile(
    r"https://github\.com/([\w.-]+/[\w.-]+)/actions/runs/(\d+)(?:/attempts/(\d+))?/?(?:[?#].*)?"
)
SETUP = re.compile(
    r"^(?:Set up |Setup |Initialize containers|Checkout\b|Install |"
    r"Run (?:actions/(?:checkout|setup-|cache)|[^ ]+/setup-|bash tools/ci/install-))",
    re.I,
)


def api(repo, path):
    data = subprocess.check_output(
        ["gh", "api", "--hostname", "github.com", f"repos/{repo}/actions/{path}"]
    )
    return json.loads(data)


def seconds(value):
    dt = datetime.fromisoformat(value)
    if dt.tzinfo is None:
        raise ValueError("Include a UTC offset in timestamps")
    return int(dt.timestamp())


def load_jobs(repo, run):
    path = f"runs/{run['id']}/attempts/{run['run_attempt']}/jobs"
    jobs = {}
    page = 1
    while True:
        result = api(repo, f"{path}?per_page=100&page={page}")
        for job in result["jobs"]:
            jobs[job["id"]] = job
        if len(jobs) == result["total_count"]:
            return sorted(jobs.values(), key=lambda j: (j["created_at"], j["id"]))
        if len(result["jobs"]) < 100:
            raise ValueError(f"Incomplete job inventory for {path}")
        page += 1


def split_job(job):
    row = {
        key: job.get(key)
        for key in (
            "id",
            "name",
            "conclusion",
            "created_at",
            "started_at",
            "completed_at",
        )
    }
    row.update(queue_s=None, setup_s=None, execution_s=None, steps=[])
    if job["conclusion"] == "skipped" or not all(
        row[k] for k in ("created_at", "started_at", "completed_at")
    ):
        return row
    created, start, end = map(
        seconds, (job["created_at"], job["started_at"], job["completed_at"])
    )
    if not created <= start <= end:
        return row
    row["queue_s"] = start - created
    boundary = None
    for step in job.get("steps") or []:
        if (
            step["conclusion"] == "skipped"
            or not step["started_at"]
            or not step["completed_at"]
        ):
            continue
        left, right = seconds(step["started_at"]), seconds(step["completed_at"])
        if right < left:
            continue
        row["steps"].append(
            dict(
                name=step["name"], start=left, end=right, conclusion=step["conclusion"]
            )
        )
        if boundary is None and not SETUP.match(step["name"]):
            boundary = min(end, max(start, left))
    if row["steps"]:
        if boundary is None:
            boundary = end
        row.update(setup_s=boundary - start, execution_s=end - boundary)
    return row


def export_trace(path, run, rows, push):
    trace = Trace()
    track = 0

    def lane(name):
        nonlocal track
        track += 1
        desc = trace.packet.add().track_descriptor
        desc.uuid, desc.name = track, name

    def span(label, left, right):
        if right < left:
            return
        events = (
            [(left, TrackEvent.TYPE_INSTANT)]
            if left == right
            else [
                (left, TrackEvent.TYPE_SLICE_BEGIN),
                (right, TrackEvent.TYPE_SLICE_END),
            ]
        )
        for ts, kind in events:
            packet = trace.packet.add(
                timestamp=ts * 10**9, trusted_packet_sequence_id=1
            )
            event = packet.track_event
            event.track_uuid, event.type = track, kind
            if kind != TrackEvent.TYPE_SLICE_END:
                event.name = label

    created = seconds(run["created_at"])
    lane(f"00 {run['name']} #{run['id']} attempt {run['run_attempt']}")
    if push:
        span("Push to workflow creation", seconds(push), created)
    span(
        run["conclusion"],
        created,
        max(
            [created] + [seconds(j["completed_at"]) for j in rows if j["completed_at"]]
        ),
    )
    for index, row in enumerate(rows, 1):
        name = f"{index:03} {row['name']} ({row['conclusion']})"
        lane(name)
        if row["queue_s"] is None:
            ts = seconds(row["completed_at"] or row["created_at"] or run["created_at"])
            span(row["conclusion"] or "Unknown", ts, ts)
            continue
        start, end = seconds(row["started_at"]), seconds(row["completed_at"])
        span("Queue", seconds(row["created_at"]), start)
        if row["setup_s"] is None:
            span("Unclassified", start, end)
            continue
        boundary = start + row["setup_s"]
        span("Setup", start, boundary)
        span("Execution", boundary, end)
        lane(name + " / steps")
        for step in row["steps"]:
            span(f"{step['name']} ({step['conclusion']})", step["start"], step["end"])
    path.write_bytes(trace.SerializeToString())


def percentiles(samples):
    values = sorted(v for v in samples if v is not None)
    return {
        "n": len(values),
        **{
            f"p{p}_s": values[math.ceil(len(values) * p / 100) - 1] if values else None
            for p in (50, 95)
        },
    }


def measure(run, rows, push):
    result = {
        k: run[k]
        for k in (
            "id",
            "run_attempt",
            "head_sha",
            "conclusion",
            "created_at",
            "html_url",
        )
    }
    result.update(push_at=push, push_to_green_s=None, created_to_green_s=None)
    if run["conclusion"] != "success":
        return result
    active = [j for j in rows if j["conclusion"] != "skipped"]
    if not active or any(
        j["conclusion"] != "success" or not j["completed_at"] for j in active
    ):
        return result
    last = max(active, key=lambda j: j["completed_at"])
    finish = seconds(last["completed_at"])
    if finish < seconds(run["created_at"]):
        return result
    result.update(
        last_job=last["name"],
        green_at=last["completed_at"],
        created_to_green_s=finish - seconds(run["created_at"]),
    )
    if push:
        result["push_to_green_s"] = finish - seconds(push)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("url")
    parser.add_argument(
        "--push-at", help="Local git push start in ISO 8601, for this run only"
    )
    parser.add_argument(
        "--history",
        type=int,
        default=1,
        help="Latest runs of this workflow and event (1-100)",
    )
    args = parser.parse_args()
    match = RUN.fullmatch(args.url)
    if not match or not 1 <= args.history <= 100:
        parser.error("Expected a GitHub run URL and history size 1-100")
    repo, rid, attempt = match.groups()
    if any(part in {".", ".."} for part in repo.split("/")):
        parser.error("Invalid repository")
    run = api(repo, f"runs/{rid}" + (f"/attempts/{attempt}" if attempt else ""))
    if run["status"] != "completed":
        parser.error("Wait for the selected attempt to complete")
    out = Path(".artifacts/actions-trace") / repo
    out.mkdir(parents=True, exist_ok=True)
    stem = out / f"{rid}-{run['run_attempt']}"
    stamp = out / f"{rid}.push"
    if args.push_at:
        if seconds(args.push_at) > seconds(run["created_at"]):
            parser.error("Push must precede workflow creation")
        stamp.write_text(args.push_at)
    runs = [run]
    window = {run["id"]}
    if args.history > 1:
        history = api(
            repo,
            f"workflows/{run['workflow_id']}/runs?event={run['event']}&per_page={args.history}",
        )
        window = {r["id"] for r in history["workflow_runs"]}
        runs.extend(r for r in history["workflow_runs"] if r["id"] != run["id"])
    samples = []
    for item in runs:
        selected = item is run
        marker = out / f"{item['id']}.push"
        push = marker.read_text() if marker.exists() else None
        rows = []
        if selected or item["conclusion"] == "success":
            rows = [split_job(j) for j in load_jobs(repo, item)]
        if selected:
            export_trace(stem.with_suffix(".pftrace"), run, rows, push)
            jobs = rows
        samples.append(measure(item, rows, push))
    required = (
        repo.lower() == "uniclipboard/uniclipboard"
        and run["event"] == "pull_request"
        and run["path"] == ".github/workflows/pr-checks.yml"
    )
    selected_run = samples[0]
    samples = [s for s in samples if s["id"] in window]
    summary = dict(
        workflow=run["name"],
        event=run["event"],
        scope="DevLoop required workflow" if required else "single workflow",
        outcomes=dict(Counter(s["conclusion"] or "pending" for s in samples)),
        **{
            key: percentiles(s[key] for s in samples)
            for key in ("push_to_green_s", "created_to_green_s")
        },
    )
    report = dict(summary=summary, selected=selected_run, runs=samples, jobs=jobs)
    stem.with_suffix(".json").write_text(json.dumps(report, indent=2) + "\n")
    print(stem.with_suffix(".pftrace"))
    print(json.dumps(dict(selected=selected_run, summary=summary), indent=2))


if __name__ == "__main__":
    main()
