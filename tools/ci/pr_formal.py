"""Export the same verified GitHub preview diff used by Linux fast checks."""
import argparse
import json
import os
import sys
from pathlib import Path

from pr_changes import read_event


def history(path):
    """Bad timing hints must never change coverage or prevent cold planning."""
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {}
    if not isinstance(data, dict):
        return {}
    return {k: v for k, v in data.items() if type(v) is int and 0 < v <= 480_000}


def update_times(previous, reports):
    """Only called after the full join. Retain unselected groups on narrow PRs."""
    times = previous.copy()
    for path in reports:
        report = json.loads(path.read_text(encoding="utf-8"))
        for result in report["results"]:
            key = report["domain"] + "/" + result["id"]
            seconds = result["seconds"]
            if result["status"] == "TRACE":
                replay = path.parents[1] / "replays" / result["id"] / "report.json"
                seconds += json.loads(replay.read_text(encoding="utf-8"))["results"][0]["seconds"]
            sample = max(1, round(1000 * seconds))
            times[key] = (previous.get(key, sample) + sample + 1) // 2
    return times


def export(temp):
    pr = os.environ["GITHUB_EVENT_NAME"] == "pull_request"
    event = argparse.Namespace(paths=[], head=os.environ["GITHUB_SHA"], base=os.environ["BASE_SHA"],
                               pr_head=os.getenv("PR_HEAD"), changed_files=os.getenv("CHANGED_FILES"),
                               all=False, batch=False, pull_request=pr, merge_group=not pr, package_count=None)
    diff = read_event(event)
    data = dict(candidate=diff.candidate, tree=diff.tree, base=diff.base, paths=diff.paths, fallback=diff.fallback)
    data["timings"] = history(Path("formal/timings.json")) | history(temp / "formal-times.json")
    (temp / "formal-event.json").write_text(json.dumps(data), encoding="utf-8")


if __name__ == "__main__":
    root = Path(os.environ["RUNNER_TEMP"])
    if sys.argv[1:] == ["--record"]:
        hints = json.loads(
            (root / "plan/formal-event.json").read_text(encoding="utf-8"))["timings"]
        reports = (root / "formal").glob("tlc-*/*/tlc/report.json")
        (root / "formal-times.json").write_text(json.dumps(update_times(hints, reports), sort_keys=True), encoding="utf-8")
    else:
        export(root)
