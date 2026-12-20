#!/usr/bin/env python3
"""Read-only health gate for incremental PR execution."""

from datetime import datetime, timedelta, timezone
import json
import os
from urllib.parse import quote
import subprocess
import sys
import time

from pr_changes import GLOBAL_ALL_FILES, SELECTOR_PREFIXES, git
from pr_comparison import job_name
from pr_engine import UPSTREAM_CHANGED

MAX_AGE = timedelta(hours=36)
RETRY_WINDOW = timedelta(days=30)


def timestamp(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def pages(path, key, deadline):
    repo = os.environ["GITHUB_REPOSITORY"]
    url = f"repos/{repo}/actions/{path}&per_page=100"
    response = json.loads(subprocess.check_output(["gh", "api", url, "--paginate", "--slurp"],
                          timeout=max(0, deadline - time.monotonic()), stderr=subprocess.DEVNULL))
    rows = [row for page in response for row in page[key]]
    if (not response or any(page["total_count"] != len(rows) for page in response)
            or len({r["id"] for r in rows}) != len(rows)):
        raise ValueError("incomplete Actions history")
    return rows


def sampled(row, deadline):
    if row["head_sha"].endswith("0") or row["head_branch"].lower().startswith("release/"):
        return True
    # A selector edit also runs an audit, regardless of its branch and SHA.
    jobs = pages(f"runs/{row['id']}/jobs?filter=all", "jobs", deadline)
    return any(j["name"] in (job_name("audit"), job_name("compare")) and
               j["conclusion"] != "skipped" for j in jobs)


def status():
    branch = os.environ["DEFAULT_BRANCH"]
    base = os.environ["PR_BASE_SHA"]
    if os.environ["PR_BASE_REF"] != branch:
        return "non-default PR base"
    now = datetime.now(timezone.utc)
    deadline = time.monotonic() + 90
    earliest = (now - MAX_AGE - RETRY_WINDOW).date()
    audits = pages("workflows/go-race-audit.yml/runs?branch=" + quote(branch, safe="") +
                   f"&created={earliest}..{now.date()}", "workflow_runs", deadline)
    latest = max((r for r in audits if r["event"] in ("schedule", "workflow_dispatch")
                  and r["head_branch"] == branch and r["status"] == "completed"),
                 key=lambda r: timestamp(r["updated_at"]), default=None)
    if not latest or latest["conclusion"] != "success" or latest["run_attempt"] != 1:
        return "full audit missing or unsuccessful"
    validated = latest["head_sha"]
    started = timestamp(latest["created_at"])
    if not timedelta(0) <= now - started <= MAX_AGE:
        return "full audit expired"
    git("merge-base", "--is-ancestor", validated, base)
    policy = sorted(GLOBAL_ALL_FILES | {prefix + "*" for prefix in SELECTOR_PREFIXES})
    if git("diff", "--name-only", validated, base, "--", *policy):
        return "selection policy changed since full audit"
    # GitHub filters by creation date even after a retry. Read the full rerun
    # window in bounded ranges to stay below its 1,000-result search limit.
    end = now.date()
    while end >= earliest:
        begin = max(earliest, end - timedelta(days=7))
        path = f"workflows/pr-checks.yml/runs?event=pull_request&exclude_pull_requests=true&created={begin}..{end}"
        for row in pages(path, "workflow_runs", deadline):
            if (timestamp(row["updated_at"]) >= started and (row["run_attempt"] > 1 or
                    (row["status"] == "completed" and row["conclusion"] != "success")) and sampled(row, deadline)):
                return "unsuccessful or retried sample since full audit"
        end = begin - timedelta(days=1)
    if "--engine" in sys.argv:
        changed = git("diff", "--no-renames", "--name-only", "-z", validated, base, "--")
        if any(p and not p.startswith((b"app/desktop/", b"docs/", b"docs-site/")) for p in changed.split(b"\0")):
            return UPSTREAM_CHANGED
    return ""


if __name__ == "__main__":
    try:
        reason = status()
    except (KeyError, ValueError, TypeError, OSError, subprocess.SubprocessError, AttributeError):
        reason = "audit history unavailable"
    print(reason or "verified")
