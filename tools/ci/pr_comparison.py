"""Reconcile current and reused execution attempts with a paired Go run."""

from datetime import datetime
import json
import os
from pathlib import Path


def job_name(shard):
    if shard.startswith("ui-"):
        return f"Desktop UI race tests ({shard[3:]})"
    if shard.startswith("design-"):
        return f"desktop_designspec / Desktop design specification ({shard[7:]})"
    if shard.startswith("smoke-"):
        return f"Desktop E2E smoke ({shard[6:]})"
    return {"audit": "audit / Independent root race", "core": "Go race tests", "compare": "Compare proposed race packages",
            "plan": "Detect affected checks"}[shard]


def attempts(report):
    inputs = os.getenv("JOBS_JSON")
    if not inputs:
        return
    rows = json.loads(Path(inputs).read_text())
    prefix = os.getenv("FULL_JOB_PREFIX", "")
    if prefix:
        rows = [dict(row, name=row["name"].removeprefix(prefix))
                for row in rows if row["name"].startswith(prefix)]
    current = int(report["attempt"])
    completed = {}
    elapsed, runner, queued = [], 0, 0
    for row in sorted(rows, key=lambda r: r["run_attempt"]):
        attempt = row["run_attempt"]
        if attempt > current:
            continue
        name = row["name"]
        previous = completed.get(name)
        # GitHub copies successful dependencies into partial reruns with a new
        # creation time. Only the original execution owns the receipt and time.
        if (previous and previous["run_attempt"] < attempt
                and row["conclusion"] == previous["conclusion"] == "success"
                and row["started_at"] and row["started_at"] == previous["started_at"]
                and row["completed_at"] and row["completed_at"] == previous["completed_at"] < row["created_at"]):
            continue
        if not previous or previous["run_attempt"] < attempt:
            completed[name] = row
        if attempt != current or row["conclusion"] in (None, "skipped") or not row["started_at"]:
            continue
        created, start, end = (datetime.fromisoformat(row[key].replace("Z", "+00:00"))
                               for key in ("created_at", "started_at", "completed_at"))
        elapsed.extend([created, end])
        runner += max(0, (end - start).total_seconds())
        queued += max(0, (start - created).total_seconds())
    # A reporter-only retry can reuse all completed dependencies.
    if not elapsed and (current == 1 or not rows):
        raise ValueError("no completed jobs in this attempt")
    report["timing"] = {"runner": runner, "queue": queued,
                        "elapsed": (max(elapsed) - min(elapsed)).total_seconds() if elapsed else 0}
    for shard, evidence in dict(report["results"], plan=report["plan"]).items():
        job = completed.get(job_name(shard), {})
        if (job.get("conclusion") != "success" or job.get("run_attempt") != int(evidence["attempt"])):
            report["errors"].append(f"{shard}: receipt does not match last successful job attempt")


def check_audit(report):
    results = report["results"]
    if "audit" not in results:
        return
    audit = results["audit"]
    core = results.get("core", {})
    selected = set(core.get("packages", {}))
    outside = sorted(p for p, result in audit["packages"].items() if result == "fail" and p not in selected)
    changed = sorted(p for p in selected if (
        audit["packages"].get(p) != core["packages"][p] or
        audit["tests"].get(p, {}) != core["tests"].get(p, {})))
    report["audit"] = {"outside_failures": outside, "changed": changed,
                       "additional": len(audit["packages"].keys() - selected)}
    if outside or changed:
        report["errors"].append(f"independent run: {len(outside)} possible omissions, {len(changed)} differences")


def compare(report):
    plan = report["plan"]
    if "comparison" not in plan:
        return
    actual = report["results"]
    if not all(name in actual for name in ("core", "compare")):
        report["errors"].append("missing paired race results")
        return
    full, sample = actual["core"], actual["compare"]
    proposal = plan["comparison"]
    retained = set(proposal["selected"])
    excluded = set(proposal["excluded"])
    if not retained or not excluded or retained & excluded or retained | excluded != full["packages"].keys():
        report["errors"].append("proposed packages and exclusions do not partition the broad run")
    if sample["packages"].keys() != retained:
        report["errors"].append("comparison did not run the proposed package list")
    changed = {}
    for pkg in sorted(retained):
        left, right = (r["tests"].get(pkg, {}) for r in (full, sample))
        tests = sorted(t for t in left.keys() | right.keys() if left.get(t) != right.get(t))
        if tests or full["packages"].get(pkg) != sample["packages"].get(pkg):
            changed[pkg] = tests
    lost = sorted(p for p in excluded if full["packages"].get(p) not in ("skip", "pass"))
    report["comparison"] = {"changed": changed, "excluded_failures": lost,
                            "retained": len(retained), "excluded": len(excluded),
                            "tests": sum(len(v) for v in sample["tests"].values())}
    if changed or lost:
        report["errors"].append(f"paired outcome mismatch in {len(changed)} packages, {len(lost)} excluded failures")
