#!/usr/bin/env python3
"""Admit only a verified main revision or a metadata-only descendant."""
import json
import os
import re
import subprocess
import sys
import time
from pathlib import Path

from pr_batch import MOBILE, SCOPES, WORKFLOW, git, ledger, read, release_intent

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "release"))
from release_source import BRANCH_RE, check_release_base, equivalent, require_source  # noqa: E402

API = f"repos/{ledger.REPO}/actions"


def api(path, payload=None):
    cmd = ["gh", "api", f"{API}/{path}", "-H", "X-GitHub-Api-Version: 2026-03-10"]
    if payload is not None:
        cmd += ["--method", "POST", "--input", "-"]
    result = subprocess.run(cmd, input=json.dumps(payload).encode() if payload else None,
                            stdout=subprocess.PIPE, timeout=45, check=False)
    if result.returncode and not payload and json.loads(result.stdout).get("status") == "404":
        return None  # Deleted evidence cannot authorize a release.
    result.check_returncode()
    return json.loads(result.stdout)


def workflow(run):
    if not re.fullmatch("[1-9][0-9]*", run):
        raise ValueError("invalid verification run")
    result = api(f"runs/{run}")
    if result is None:
        return None
    if (str(result["id"]) != run or result["path"] != WORKFLOW or result["head_branch"] != "main"
            or result["repository"]["full_name"] != ledger.REPO
            or result["event"] not in {"workflow_dispatch", "push", "schedule"}):
        raise ValueError("untrusted verification workflow")
    return result


def latest(state, source, intent="full"):
    # Stable promotion may address an older immutable build. Never borrow
    # verification from a descendant, a sibling branch or a superseded run.
    gates = state.get("gates", {})
    packages = state.get("packages", {}) if intent != "full" else {}
    def lookup(sha):
        scopes = packages.get(sha, {})
        candidates = (intent, "mobile", "both") if intent in MOBILE else (intent, "both")
        for scope in candidates:
            if scope in scopes:
                proof = scopes[scope]
                if proof["source"] != sha or proof["intent"] != scope:
                    raise ValueError("invalid package verification scope")
                if "superseded_by" in proof:
                    if not any(set(SCOPES[scope]) < set(SCOPES[owner])
                               and row["run"] == proof["superseded_by"] for owner, row in scopes.items()):
                        raise ValueError("invalid joint verification owner")
                    continue
                return proof
        proof = gates.get(sha)
        if proof and (proof["source"] != sha or "intent" in proof):
            raise ValueError("invalid full verification record")
        return proof

    exact = lookup(source)
    if exact or not (gates or packages):
        return exact
    for sha in git("rev-list", "--first-parent", "--skip=1", source).splitlines():
        if proof := lookup(sha):
            return proof
    return None


def later_batch(batch, verified, source):
    # Recovery moves source to a repair commit. Only the original tenth
    # merge tells us whether the batch covers work after the accepted code.
    boundary = batch["prs"][-1]["sha"]
    if (not re.fullmatch("[0-9a-f]{40}", boundary) or boundary in (verified, source)
            or batch["source"] in (verified, source)):
        return False
    if subprocess.run(["git", "cat-file", "-e", boundary + "^{commit}"], stderr=subprocess.DEVNULL).returncode == 0:
        return git("merge-base", verified, boundary) == verified
    # The batch may have started after this runner fetched main.
    path = f"repos/{ledger.REPO}/compare/{verified}...{boundary}"
    comparison = json.loads(subprocess.check_output(["gh", "api", path], timeout=45))
    return comparison["status"] == "ahead" and comparison["behind_by"] == 0


def green(state, source, intent="full", anchor=None):
    proof = latest(state, source, intent)
    if not proof or proof["status"] != "success":
        return False
    # A historical joint run did not exercise the standalone package jobs.
    products = SCOPES[intent]
    for product in ("cli", "harmonyos"):
        if product in products and product not in proof.get("checks", []):
            return False
    if "desktop" in products and proof.get("desktop_designspec") is not True:
        return False
    if "ios" in products and proof.get("ios_pixels") != proof["source"]:
        return False
    if not equivalent(proof["source"], source):
        return False
    if batch := state.get("active"):
        # An exact PR head can be outside main's history after a squash.
        # Use its authenticated merge only to order the batch, never as code.
        boundary = anchor if anchor and proof["source"] == source else proof["source"]
        if proof.get("overlap") == batch["prs"][-1]["sha"]:
            return False
        if intent == "full" or not later_batch(batch, boundary, source):
            return False
    result = workflow(proof["run"])
    if (not result or result["head_sha"] != proof["controller"] or result["run_attempt"] != proof["attempt"]
            or result["status"] != "completed" or result["conclusion"] != "success"):
        return False
    message = f"{intent} verification for `{source}` covered by `{proof['source']}` in {result['html_url']}"
    print(message, flush=True)
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as summary:
            print(message, file=summary)
    return True


def wait(run, deadline):
    print(f"Waiting for https://github.com/{ledger.REPO}/actions/runs/{run}", flush=True)
    while time.monotonic() < deadline:
        result = workflow(run)
        if not result:
            raise RuntimeError("verification run disappeared")
        if result["status"] == "completed":
            # Only the subsequent ledger read can authorize the source.
            # A joint receipt may have replaced a failed single-product run.
            return result["conclusion"]
        time.sleep(20)
    raise TimeoutError("verification did not complete within 110 minutes")


def wait_for_current(run, deadline, source, intent, anchor):
    outcome = wait(run, deadline)
    state = read()[1]
    # A joint claim can replace either an existing run or our own dispatch.
    proof = latest(state, source, intent)
    if proof and proof["status"] == "running" and proof["run"] != run:
        run = proof["run"]
        outcome = wait(run, deadline)
        state = read()[1]
    if outcome != "success" and not green(state, source, intent, anchor):
        raise RuntimeError(f"verification {run} ended with {outcome}")
    return state


def ensure(source, intent):
    deadline = time.monotonic() + 110 * 60
    anchor = require_source(source)
    if os.getenv("GITHUB_EVENT_NAME") == "pull_request":
        check_release_base(source, os.environ["RELEASE_MERGE"])
    _, state = read()
    if green(state, source, intent, anchor):
        return
    batch = state.get("active")
    # Let an exact full check supply the evidence. Other sources can build
    # concurrently, but cannot publish on the strength of overlapping work.
    pending = latest(state, source, intent)
    if batch and (batch["source"] == source or batch["status"] != "running"):
        pending = batch
    if pending and pending["status"] in ("running", "recovering"):
        # A cancelled release may never have reached its finalizer. A new
        # request can run fresh checks, but cannot clear a failed PR batch.
        previous = workflow(pending["run"])
        if previous and previous["status"] != "completed":
            state = wait_for_current(pending["run"], deadline, source, intent, anchor)
        else:
            _, state = read()
        if green(state, source, intent, anchor):
            return
    if (batch := state.get("active")) and (batch["status"] != "running" or batch["source"] == source):
        link = f"https://github.com/{ledger.REPO}/actions/runs/{batch['run']}"
        if batch.get("repair_issue"):
            link += f" (repair https://github.com/{ledger.REPO}/issues/{batch['repair_issue']})"
        raise RuntimeError(f"Unresolved ten-PR batch {link}. Recover it on main before publishing.")
    # The claim job checks again under the ledger lock.
    inputs = {"release_source": source, "release_intent": intent}
    result = api("workflows/batch-checks.yml/dispatches", {"ref": "main", "inputs": inputs})
    state = wait_for_current(str(result["workflow_run_id"]), deadline, source, intent, anchor)
    if (batch := state.get("active")) and batch["status"] in ("running", "recovering"):
        if green(state, source, intent, anchor):
            return
        wait(batch["run"], deadline)
        state = read()[1]
    if not green(state, source, intent, anchor):
        raise RuntimeError("no successful package acceptance for this release source")


if __name__ == "__main__":
    if os.environ["GITHUB_REPOSITORY"] != ledger.REPO or os.environ["GITHUB_REF"] != "refs/heads/main":
        raise ValueError("release verification must run from the trusted main workflow")
    requested = sys.argv[2]
    if os.environ["GITHUB_EVENT_NAME"] == "pull_request":
        branch = BRANCH_RE.fullmatch(requested)
        if not branch:
            raise ValueError("invalid release branch")
        requested = branch["platform"]
    ensure(sys.argv[1], release_intent(requested))
