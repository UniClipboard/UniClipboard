#!/usr/bin/env python3
"""Admit only a verified main revision or a metadata-only descendant."""
import json
import os
import re
import subprocess
import sys
import time
import tomllib
from pathlib import Path

from pr_batch import WORKFLOW, git, ledger, read, release_intent

PRODUCTS = "release/products.toml"
PLATFORMS = {"cli", "desktop", "android", "ios"}
API = f"repos/{ledger.REPO}/actions"


def require_source(sha):
    if not re.fullmatch("[0-9a-f]{40}", sha) or git("rev-parse", sha + "^{commit}") != sha:
        raise ValueError("expected an immutable release commit")
    git("merge-base", "--is-ancestor", sha, "HEAD")


def metadata(sha):
    data = tomllib.loads(git("show", sha + ":" + PRODUCTS))
    allowed = {PRODUCTS}
    for name in PLATFORMS:
        product = data["products"][name]
        version = product.pop("version")
        build = product.pop("build_number")
        if (not isinstance(version, str) or not re.fullmatch(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}", version)
                or type(build) is not int or not 1 <= build <= (65535 if name in {"desktop", "cli"} else 999999999)):
            raise ValueError("invalid release version or build")
        identity = f"v{version}-build.{build}"
        for suffix in (".md", ".zh.md"):
            allowed.add(f"release/changelogs/{name}/{identity}{suffix}")
        if name == "desktop":
            allowed.add(f"release/promotions/desktop/{identity}.md")
        if name == "android":
            for locale in ("en-US", "zh-CN"):
                allowed.add(f"fastlane/metadata/android/{locale}/changelogs/{build}.txt")
    # Canonical serialization also distinguishes true, 1 and 1.0.
    return json.dumps(data, sort_keys=True, allow_nan=False), allowed


def equivalent(verified, source):
    if not re.fullmatch("[0-9a-f]{40}", verified):
        raise ValueError("invalid verification source")
    if verified == source:
        return True
    if git("merge-base", verified, source) != verified:
        return False
    raw = subprocess.check_output(["git", "diff", "--raw", "--no-renames", "-z", "--no-ext-diff",
                                   "--no-textconv", "--ignore-submodules=none", verified, source, "--"])
    if not raw:
        return True
    if not raw.endswith(b"\0"):
        raise ValueError("truncated release diff")
    changes = raw[:-1].split(b"\0")
    if len(changes) % 2:
        raise ValueError("incomplete release diff")
    current, allowed = metadata(source)
    for header, path in zip(changes[::2], changes[1::2]):
        old, new, _, _, status = header.split()
        if (old, new, status) not in {(b":000000", b"100644", b"A"), (b":100644", b"100644", b"M")}:
            return False
        if os.fsdecode(path) not in allowed:
            return False
    return metadata(verified)[0] == current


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
        for scope in (intent, "both"):
            if scope in scopes:
                proof = scopes[scope]
                if proof["source"] != sha or proof["intent"] != scope:
                    raise ValueError("invalid package verification scope")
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


def green(state, source, intent="full"):
    proof = latest(state, source, intent)
    if state.get("active") or not proof or proof["status"] != "success":
        return False
    if not equivalent(proof["source"], source):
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


def wait(run):
    print(f"Waiting for https://github.com/{ledger.REPO}/actions/runs/{run}", flush=True)
    deadline = time.monotonic() + 110 * 60
    while time.monotonic() < deadline:
        result = workflow(run)
        if not result:
            raise RuntimeError("verification run disappeared")
        if result["status"] == "completed":
            if result["conclusion"] != "success":
                raise RuntimeError(f"verification {run} ended with {result['conclusion']}")
            return
        time.sleep(20)
    raise TimeoutError("verification did not complete within 110 minutes")


def approved_december_alpha(source, intent):
    """One maintainer-authorized publication of #3638 and #3639, never batch recovery."""
    mobile = "20a4d37751ccbe2dca033b16e4a133f0d2aeac1c"
    desktop = "7f58ff984dcaac6669942eae9ff19edd84cce015"
    if ((intent, source) not in {("mobile", mobile), ("desktop", desktop)}
            or os.getenv("GITHUB_EVENT_NAME") != "workflow_dispatch"
            or os.getenv("GITHUB_ACTOR_ID") != "56359329"
            or time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()) >= "2026-12-29T01:19:07Z"):
        return False
    inputs = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())["inputs"]
    if inputs.get("channel") != "alpha" or inputs.get("expected_source") != source:
        return False
    run_id = os.environ["GITHUB_RUN_ID"]
    run = api(f"runs/{run_id}")
    if (not run or str(run["id"]) != run_id or run["repository"]["full_name"] != ledger.REPO
            or run["event"] != "workflow_dispatch" or run["head_branch"] != "main"
            or run["head_sha"] != git("rev-parse", "HEAD") or run["actor"]["id"] != 56359329
            or (run.get("triggering_actor") or {}).get("id") != 56359329):
        return False
    if source == mobile:
        if (run["path"] not in {".github/workflows/release-android.yml", ".github/workflows/release-ios.yml"}
                or str(inputs.get("publish")).lower() != "true"):
            return False
    else:
        prefix = f"joint-release/alpha/v2.9.0/{run_id}-"
        if (run["path"] != ".github/workflows/release-cli.yml" or inputs.get("version") != "2.9.0"
                or not re.fullmatch(re.escape(prefix) + r"[0-9]+-3", git("tag", "--list", prefix + "*"))):
            return False

    verified = "efd03228041f587c6e9bbfdbd7c04b3a9bce0c2a"
    docs = "b1a93bc0ca4b6dc25b739e04bfc57d4714532ed3"
    if (git("diff", "--name-only", verified, docs, "--") != "docs/architecture/pipeline.md"
            or not equivalent(docs, source)):
        raise RuntimeError("Alpha approval does not cover these product changes")
    # Read the original full receipt without modifying the live failed batch.
    record = "3d0c256f43a66da5af6368d2a44c8f481acfec60"
    state = json.loads(subprocess.check_output([
        "gh", "api", f"repos/{ledger.REPO}/contents/full-checks.json?ref={record}",
        "-H", "Accept: application/vnd.github.raw+json",
    ], timeout=45))
    proof = state.get("gates", {}).get(verified, {})
    if (proof.get("run") != "52181352118" or proof.get("attempt") != 1
            or proof.get("controller") != verified or proof.get("formal") is not True
            or not green(state, verified)):
        raise RuntimeError("approved full verification is unavailable")
    message = f"Maintainer-approved Alpha exception for {source}. Batch #3637 remains independent."
    print(message, flush=True)
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as summary:
            print(message, file=summary)
    return True


def ensure(source, intent):
    require_source(source)
    if approved_december_alpha(source, intent):
        return
    _, state = read()
    pending = state.get("active") or latest(state, source, intent)
    if pending and pending["status"] in ("running", "recovering"):
        # A cancelled release may never have reached its finalizer. A new
        # request can run fresh checks, but cannot clear a failed PR batch.
        previous = workflow(pending["run"])
        if previous and previous["status"] != "completed":
            wait(pending["run"])
        _, state = read()
    if batch := state.get("active"):
        link = f"https://github.com/{ledger.REPO}/actions/runs/{batch['run']}"
        if batch.get("repair_issue"):
            link += f" (repair https://github.com/{ledger.REPO}/issues/{batch['repair_issue']})"
        raise RuntimeError(f"Unresolved ten-PR batch {link}. Recover it on main before publishing.")
    if green(state, source, intent):
        return
    # The controller double-checks after acquiring its shared concurrency slot.
    inputs = {"release_source": source, "release_intent": intent}
    result = api("workflows/batch-checks.yml/dispatches", {"ref": "main", "inputs": inputs})
    wait(str(result["workflow_run_id"]))
    if not green(read()[1], source, intent):
        raise RuntimeError("no successful package acceptance for this release source")


if __name__ == "__main__":
    if os.environ["GITHUB_REPOSITORY"] != ledger.REPO or os.environ["GITHUB_REF"] != "refs/heads/main":
        raise ValueError("release verification must run from the trusted main workflow")
    ensure(sys.argv[1], release_intent(sys.argv[2]))
