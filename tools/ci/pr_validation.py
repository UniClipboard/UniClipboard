#!/usr/bin/env python3
"""Read-only health gate for incremental PR execution."""

from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
from urllib.parse import quote
import subprocess
import sys

from pr_changes import GLOBAL_ALL_FILES, git

MAX_AGE = timedelta(hours=36)


def timestamp(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def runs(name, filters):
    repo = os.environ["GITHUB_REPOSITORY"]
    url = f"repos/{repo}/actions/workflows/{name}/runs?per_page=100&{filters}"
    result = json.loads(subprocess.check_output(["gh", "api", url], timeout=30, stderr=subprocess.DEVNULL))
    if result["total_count"] > len(result["workflow_runs"]) and name == "pr-checks.yml":
        raise ValueError("incomplete PR audit history")
    return result["workflow_runs"]


def status():
    branch = os.environ["DEFAULT_BRANCH"]
    base = os.environ["PR_BASE_SHA"]
    if os.environ["PR_BASE_REF"] != branch:
        return "non-default PR base"
    now = datetime.now(timezone.utc)
    audits = runs("go-race-audit.yml", "branch=" + quote(branch, safe=""))
    latest = next((r for r in audits if r["event"] in ("schedule", "workflow_dispatch")
                   and r["head_branch"] == branch and r["status"] == "completed"), None)
    if not latest or latest["conclusion"] != "success":
        return "full audit missing or unsuccessful"
    validated = latest["head_sha"]
    started = timestamp(latest["created_at"])
    if not timedelta(0) <= now - started <= MAX_AGE:
        return "full audit expired"
    git("merge-base", "--is-ancestor", validated, base)
    policy = sorted(GLOBAL_ALL_FILES | {"tools/ci/testinventory", "tools/ci/pr_owners.json"})
    if git("diff", "--name-only", validated, base, "--", *policy):
        return "selection policy changed since full audit"
    # A failed sample (including an outcome mismatch in the final reporter)
    # requires a later independent success. No PR receives write access.
    date = (started - MAX_AGE).date().isoformat()
    for row in runs("pr-checks.yml", f"event=pull_request&created=%3E%3D{date}"):
        if (row["status"] == "completed" and (row["conclusion"] != "success" or row["run_attempt"] > 1)
                and (row["head_sha"].endswith("0") or row["head_branch"].startswith("release/"))
                and timestamp(row["updated_at"]) >= started):
            return "unsuccessful sample since full audit"
    return ""


if __name__ == "__main__":
    try:
        reason = status()
    except (KeyError, ValueError, TypeError, OSError, subprocess.SubprocessError, AttributeError):
        reason = "audit history unavailable"
    Path(sys.argv[1]).write_text(reason or "verified")
    print(reason or "Independent audit is current")
