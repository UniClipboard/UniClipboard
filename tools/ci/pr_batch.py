#!/usr/bin/env python3
"""Count merged PRs in mainline order and claim one immutable ten-PR batch."""
import base64
import json
import os
from pathlib import Path
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / ".agents/skills/unic-pr-checks-audit/scripts"))
import ledger

SIZE = 10
STATE = "full-checks.json"
WORKFLOW = ".github/workflows/batch-checks.yml"


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def read():
    data = ledger.graphql("""
        query($branch: String!) {
          repository(owner: "UniClipboard", name: "UniClipboard") {
            ref(qualifiedName: $branch) { target { ... on Commit {
              oid
              tree { entries { name oid } }
            } } }
          }
        }""", branch="refs/heads/" + ledger.BRANCH)
    tip = data["repository"]["ref"]["target"]
    files = {e["name"]: e["oid"] for e in tip["tree"]["entries"]}
    if STATE not in files:
        return (tip["oid"], None), {}
    raw = subprocess.check_output(["gh", "api", f"repos/{ledger.REPO}/git/blobs/{files[STATE]}", "--jq", ".content"])
    state = json.loads(base64.b64decode(raw))
    if not state["cursor"] or not isinstance(state["completed"], int):
        raise ValueError("invalid full checks cursor")
    return (tip["oid"], files[STATE]), state


def save(snapshot, state):
    oid, previous = snapshot
    content = base64.b64encode((json.dumps(state, indent=2) + "\n").encode()).decode()
    change = dict(branch=dict(repositoryNameWithOwner=ledger.REPO, branchName=ledger.BRANCH),
                  expectedHeadOid=oid, message=dict(headline="ci(shared): record full checks batch"),
                  fileChanges=dict(additions=[dict(path=STATE, contents=content)]))
    mutation = """mutation($change: CreateCommitOnBranchInput!) {
        createCommitOnBranch(input: $change) { commit { oid } }
    }"""
    try:
        ledger.graphql(mutation, change=change)
    except (subprocess.CalledProcessError, RuntimeError):
        # The separate PR audit can commit to the same ledger concurrently.
        (current, blob), latest = read()
        if latest == state:
            return
        if previous != blob or current == oid:
            raise
        change["expectedHeadOid"] = current
        ledger.graphql(mutation, change=change)


def pulls(sha):
    path = f"repos/{ledger.REPO}/commits/{sha}/pulls?per_page=100"
    pages = json.loads(subprocess.check_output(["gh", "api", "--paginate", "--slurp", path]))
    return [pr for page in pages for pr in page if pr["merged_at"] and pr["base"]["ref"] == "main"
            and pr["base"]["repo"]["full_name"] == ledger.REPO and pr["merge_commit_sha"] == sha]


def next_batch(cursor, head):
    commits = git("rev-list", "--first-parent", "--reverse", f"{cursor}..{head}").splitlines()
    if head != cursor and (not commits or git("rev-parse", commits[0] + "^1") != cursor):
        raise ValueError("batch cursor is not on the main first-parent chain")
    batch = []
    for sha in commits:
        records = pulls(sha)
        if len(records) > 1:
            raise ValueError("ambiguous merge identity")
        if not records:
            continue
        batch.append(dict(number=records[0]["number"], sha=sha))
        if len(batch) == SIZE:
            if len({r["number"] for r in batch}) != SIZE:
                raise ValueError("duplicate merged PR")
            return batch
    print(f"Waiting for ten merged PRs ({len(batch)}/{SIZE})")
    return []


def emit(batch):
    with open(os.environ["GITHUB_OUTPUT"], "a") as f:
        for key in ("source", "base"):
            print(f"{key}={batch[key]}", file=f)
    print("Full checks", batch["source"], [pr["number"] for pr in batch["prs"]])


def claim(oid, state, run):
    # Even if pending push events were collapsed, replay every unseen first parent.
    head = git("rev-parse", "HEAD")
    if not state:
        first = git("log", "--first-parent", "--diff-filter=A", "--format=%H", "--", WORKFLOW).splitlines()[-1]
        state = dict(cursor=git("rev-parse", first + "^1"), completed=0)
    release = os.getenv("RELEASE_SOURCE")
    if release:
        from release_gate import green, require_source
        if os.environ["GITHUB_EVENT_NAME"] != "workflow_dispatch" or state.get("active"):
            raise RuntimeError("release checks cannot replace a batch or perform batch recovery")
        require_source(release)
        if green(state, release):
            return
        # Cover all unbatched changes, even when the release contains fewer
        # than ten merges. For an older candidate, request the broad fallback.
        base = state["cursor"]
        if git("merge-base", base, release) != base or release == base:
            base = ""
        gate = dict(source=release, base=base, run=run, status="running")
        state.setdefault("gates", {})[release] = gate
        save(oid, state)
        emit(dict(gate, prs=[]))
        return
    if state.get("last", {}).get("run") == run:
        print("Batch already completed")
        return
    batch = state.get("active")
    if batch:
        if batch["run"] == run:
            emit(batch)
            return
        if os.environ["GITHUB_EVENT_NAME"] != "workflow_dispatch":
            raise RuntimeError(f"Resolve batch run {batch['run']} before dispatching recovery on main")
        # Revalidate the repaired main tip, but never absorb subsequent PRs into this batch.
        git("merge-base", "--is-ancestor", batch["prs"][-1]["sha"], head)
        batch.update(source=head, run=run, status="recovering")
    else:
        prs = next_batch(state["cursor"], head)
        if not prs:
            return
        batch = dict(base=state["cursor"], source=prs[-1]["sha"], prs=prs, run=run, status="running")
        # A release can cover this range before its metadata PR becomes
        # merge ten. Only the same base and verified content can count.
        from release_gate import green, latest
        proof = latest(state, batch["source"])
        if proof and proof["base"] == batch["base"] and green(state, batch["source"]):
            batch.update(status="success", verified_by=proof["run"], verified_source=proof["source"])
            state.update(cursor=batch["source"], completed=state["completed"] + 1, last=batch)
            save(oid, state)
            return
        state["active"] = batch
    save(oid, state)
    emit(batch)


def finish(oid, state, run, success):
    release = os.getenv("RELEASE_SOURCE")
    batch = state["gates"][release] if release else state["active"]
    if release and (state.get("active") or release != batch["source"] or os.environ["GITHUB_EVENT_NAME"] != "workflow_dispatch"):
        raise ValueError("invalid release verification")
    if batch["run"] != run or batch["source"] != os.environ["SOURCE_SHA"]:
        raise ValueError("refusing to finalize a different batch")
    batch["status"] = "success" if success else "failure"
    state.setdefault("gates", {})[batch["source"]] = dict(
        source=batch["source"], base=batch["base"], run=run, status=batch["status"],
        controller=git("rev-parse", "HEAD"), attempt=int(os.environ.get("GITHUB_RUN_ATTEMPT", "1")))
    if success and not release:
        state["cursor"] = batch["prs"][-1]["sha"]
        state["completed"] += 1
        state["last"] = state.pop("active")
    save(oid, state)
    if not success:
        raise RuntimeError("full checks failed; inspect the first failed job before retrying")


def main():
    if os.environ["GITHUB_REPOSITORY"] != ledger.REPO:
        raise ValueError("unexpected repository")
    oid, state = read()
    run = os.environ["GITHUB_RUN_ID"]
    if sys.argv[1] == "guard":
        batch = state.get("active")
        if not batch or os.getenv("REPAIR") == "true":
            return
        if batch["status"] == "running":
            # Cancellation may prevent even an always() finalizer from starting.
            status = subprocess.check_output(["gh", "api", f"repos/{ledger.REPO}/actions/runs/{batch['run']}",
                                              "--jq", ".status"], text=True).strip()
            if status in {"queued", "in_progress", "waiting", "pending", "requested"}:
                return
        raise RuntimeError(f"Full checks failed: https://github.com/{ledger.REPO}/actions/runs/{batch['run']}")
    if os.environ["GITHUB_REF"] != "refs/heads/main":
        raise ValueError("only main can advance a batch")
    if sys.argv[1] == "claim":
        claim(oid, state, run)
    elif sys.argv[1] == "finish":
        finish(oid, state, run, os.environ["SUCCESS"] == "true")
    else:
        raise ValueError("unknown operation")


if __name__ == "__main__":
    main()
