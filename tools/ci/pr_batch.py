#!/usr/bin/env python3
"""Count merged PRs in mainline order and claim one immutable ten-PR batch."""
import base64
import json
import os
import subprocess
import sys
from pathlib import Path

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
    change = {
        "branch": {"repositoryNameWithOwner": ledger.REPO, "branchName": ledger.BRANCH},
        "expectedHeadOid": oid,
        "message": {"headline": "ci(shared): record full checks batch"},
        "fileChanges": {"additions": [{"path": STATE, "contents": content}]},
    }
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


def commits_since(cursor, head):
    commits = git("rev-list", "--first-parent", "--reverse", f"{cursor}..{head}").splitlines()
    if commits and git("rev-parse", commits[0] + "^1") != cursor:
        raise ValueError("batch cursor is not on the main first-parent chain")
    return commits


def next_batch(cursor, head):
    batch = []
    for sha in commits_since(cursor, head):
        records = pulls(sha)
        if len(records) > 1:
            raise ValueError("ambiguous merge identity")
        if not records:
            continue
        batch.append({"number": records[0]["number"], "sha": sha})
        if len(batch) == SIZE:
            if len({r["number"] for r in batch}) != SIZE:
                raise ValueError("duplicate merged PR")
            return batch
    print(f"Waiting for ten merged PRs ({len(batch)}/{SIZE})")
    return []


# The same plan drives scheduling and validation of the completed jobs.
MOBILE = ("ios", "android", "harmonyos")
PRODUCTS = ("cli", "desktop", *MOBILE)
SCOPES = {**{p: (p,) for p in PRODUCTS}, "mobile": MOBILE, "both": PRODUCTS, "full": PRODUCTS}


def release_intent(value):
    if value not in SCOPES or value == "full":
        raise ValueError("unknown release product")
    return value


def plan(intent):
    products = SCOPES[intent]
    platforms = [p for p in products if p in ("ios", "android")]
    jobs = [p for p in products if p in ("cli", "harmonyos")]
    if platforms:
        jobs.append("mobile")
    if "desktop" in products:
        jobs.extend(("desktop_designspec", "packages", "nix", "vendor"))
    if intent == "full":
        jobs.extend(("full", "formal"))
    return jobs, platforms


def daily_check():
    return os.environ["GITHUB_EVENT_NAME"] == "schedule" and os.getenv("DAILY") == "true"


def emit(batch):
    batch = {"intent": "full", **batch}
    jobs, platforms = plan(batch["intent"])
    with open(os.environ["GITHUB_OUTPUT"], "a") as f:
        print("checks=" + json.dumps(jobs), file=f)
        print("platforms=" + json.dumps(platforms), file=f)
        for key in ("source", "base", "intent"):
            print(f"{key}={batch[key]}", file=f)
    print("Verification", batch["intent"], batch["source"], [pr["number"] for pr in batch["prs"]])


def wait_for_recovery(oid, state):
    batch = state["active"]
    if batch["status"] in ("running", "recovering"):
        # A cancelled run may never have started its always() finalizer.
        from release_gate import workflow
        previous = workflow(batch["run"])
        if previous and previous["status"] != "completed":
            return
        batch["status"] = "failure"
        batch.setdefault("first_failure", {"run": batch["run"], "source": batch["source"]})
        save(oid, state)
    print(f"::warning::Batch {batch['run']} blocks new acceptance. Dispatch recovery on main after repair.")
    if batch["status"] == "failure" and not batch.get("repair_issue"):
        with open(os.environ["GITHUB_OUTPUT"], "a") as f:
            print("repair=true", file=f)


def repair(oid, state):
    batch = state.get("active")
    if not batch or batch["status"] != "failure" or batch.get("repair_issue"):
        return
    # Recovery changes the run and source, but never the original tenth merge.
    last = batch["prs"][-1]
    marker = f"<!-- ten-merged-prs:{last['sha']} -->"
    issues = f"repos/{ledger.REPO}/issues"
    # Reconcile a lost POST response or ledger write, even for a closed issue.
    pages = json.loads(subprocess.check_output([
        "gh", "api", "--paginate", "--slurp", f"{issues}?state=all&creator=github-actions%5Bbot%5D&per_page=100",
    ]))
    issue = next((item for page in pages for item in page if "pull_request" not in item
                  and item["user"]["login"] == "github-actions[bot]" and marker in (item["body"] or "")), None)
    if not issue:
        failure = batch.get("first_failure", batch)
        url = f"https://github.com/{ledger.REPO}/actions/runs/{failure['run']}"
        if failure.get("attempt"):
            url += f"/attempts/{failure['attempt']}"
        prs = ", ".join(f"#{pr['number']}" for pr in batch["prs"])
        failed = ", ".join(failure.get("checks", [])) or "No successful final result"
        payload = {
            "title": f"Repair main verification for the batch through #{last['number']}",
            "body": (
                f"{marker}\n\nMerged PRs: {prs}\n\nBatch: `{batch['base']}..{last['sha']}`\n\n"
                f"Inspect [the failed run]({url}) and reproduce the failing checks on `{failure['source']}`.\n\n"
                f"{failed}. This batch blocks new acceptance. Earlier verified releases keep their source.\n\n"
                "## Acceptance criteria\n\n"
                "- Preserve the first failure and verify the fix with a regression test.\n"
                "- Dispatch Ten merged PRs on main with release_source empty and confirm successful recovery.\n"
                "- All required acceptance checks pass on repaired main. Ordinary PRs continue to run their own checks."
            ),
            "labels": ["bug", "status:triage", "ci:batch-repair"],
        }
        issue = json.loads(subprocess.check_output(["gh", "api", issues, "--method", "POST", "--input", "-"],
                                                   input=json.dumps(payload).encode()))
    batch["repair_issue"] = issue["number"]
    save(oid, state)
    print(f"Batch repair: https://github.com/{ledger.REPO}/issues/{issue['number']}")


def claim(oid, state, run):
    # Even if pending push events were collapsed, replay every unseen first parent.
    head = git("rev-parse", "HEAD")
    if not state:
        first = git("log", "--first-parent", "--diff-filter=A", "--format=%H", "--", WORKFLOW).splitlines()[-1]
        state = {"cursor": git("rev-parse", first + "^1"), "completed": 0}
    release = os.getenv("RELEASE_SOURCE")
    if release:
        from release_gate import green, require_source
        if os.environ["GITHUB_EVENT_NAME"] != "workflow_dispatch":
            raise RuntimeError("release checks require manual dispatch")
        anchor = require_source(release)
        intent = release_intent(os.environ["RELEASE_INTENT"])
        if green(state, release, intent, anchor):
            return
        if state.get("active") and state["active"]["status"] != "running":
            raise RuntimeError("release checks cannot replace a batch or perform batch recovery")
        gate = {"source": release, "base": "", "run": run, "status": "running", "intent": intent}
        scopes = state.setdefault("packages", {}).setdefault(release, {})
        # Superseded finalizers may still record outcomes for audit.
        for name, older in scopes.items():
            if set(SCOPES[name]) < set(SCOPES[intent]):
                older["superseded_by"] = run
        scopes[intent] = gate
        save(oid, state)
        emit(dict(gate, prs=[]))
        return
    batch = state.get("active")
    if batch and batch["run"] != run and os.environ["GITHUB_EVENT_NAME"] != "workflow_dispatch":
        wait_for_recovery(oid, state)
        return
    if daily_check():
        from release_gate import green
        if state.get("active"):
            raise RuntimeError("resolve the active ten-PR batch before daily verification")
        # An older scheduled checkout can reach the queue after a newer batch.
        base = state["cursor"] if state["cursor"] != head else ""
        if base and not commits_since(base, head):
            print("Daily source already behind the batch cursor")
            return
        # Daily coverage requires the exact tip, even for a metadata-only change.
        gates = state.setdefault("gates", {})
        if gates.get(head, {}).get("formal") is True and green(state, head):
            if base:
                state["cursor"] = head
                save(oid, state)
            return
        gate = {"source": head, "base": base, "run": run, "status": "running"}
        gates[head] = gate
        save(oid, state)
        emit(dict(gate, prs=[]))
        return
    if state.get("last", {}).get("run") == run:
        print("Batch already completed")
        return
    if batch:
        if batch["run"] == run:
            emit(batch)
            return
        # Revalidate the repaired main tip, but never absorb subsequent PRs into this batch.
        git("merge-base", "--is-ancestor", batch["prs"][-1]["sha"], head)
        batch.update(source=head, run=run, status="recovering")
    else:
        prs = next_batch(state["cursor"], head)
        if not prs:
            return
        batch = {"base": state["cursor"], "source": prs[-1]["sha"], "prs": prs, "run": run, "status": "running"}
        # Reuse prior full coverage only when the batch boundaries match.
        from release_gate import green, latest
        proof = latest(state, batch["source"])
        if proof and proof.get("formal") is True and proof["base"] == batch["base"] and green(state, batch["source"]):
            batch.update(status="success", verified_by=proof["run"], verified_source=proof["source"])
            state.update(cursor=batch["source"], completed=state["completed"] + 1, last=batch)
            save(oid, state)
            return
        state["active"] = batch
    save(oid, state)
    emit(batch)


def finish(oid, state, run):
    release = os.getenv("RELEASE_SOURCE")
    intent = release_intent(os.environ["RELEASE_INTENT"]) if release else "full"
    daily = daily_check()
    if daily:
        if state.get("active") or os.environ["SOURCE_SHA"] != git("rev-parse", "HEAD"):
            raise ValueError("invalid daily verification")
        batch = state["gates"][os.environ["SOURCE_SHA"]]
        if state["cursor"] not in (batch["base"], batch["source"]):
            raise ValueError("daily verification no longer matches the batch cursor")
    elif release:
        batch = state.get("packages", {}).get(release, {}).get(intent)
        if not batch:
            raise ValueError("package claim superseded by newer verification")
    else:
        batch = state["active"]
    if release and (release != batch["source"] or os.environ["GITHUB_EVENT_NAME"] != "workflow_dispatch"):
        raise ValueError("invalid release verification")
    if batch["run"] != run or batch["source"] != os.environ["SOURCE_SHA"]:
        raise ValueError("refusing to finalize a different batch")
    checks = json.loads(os.getenv("CHECK_RESULTS", "{}"))
    required, platforms = plan(intent)
    success = all(checks.get(job, {}).get("result") == ("success" if job in required else "skipped")
                  for job in plan("full")[0])
    pixels = checks.get("desktop_designspec", {}).get("result") == "success"
    mobile = checks.get("mobile", {})
    ios_pixels = mobile.get("outputs", {}).get("ios_pixels") if mobile.get("result") == "success" else None
    if "ios" in platforms:
        success = success and ios_pixels == batch["source"]
    batch["status"] = "success" if success else "failure"
    if not success and not daily and not release:
        batch.setdefault("first_failure", {
            "source": batch["source"], "run": run, "attempt": int(os.environ.get("GITHUB_RUN_ATTEMPT", "1")),
            "checks": [f"{name} ({job['result']})" for name, job in checks.items() if job["result"] != "success"],
        })
    if release:
        if "desktop" in SCOPES[intent]:
            batch["desktop_designspec"] = pixels
        if "ios" in platforms:
            batch["ios_pixels"] = ios_pixels
        # Only evidence that predates this boundary can use the earlier-pin exception.
        if active := state.get("active"):
            batch["overlap"] = active["prs"][-1]["sha"]
        batch.update(checks=required, controller=git("rev-parse", "HEAD"), attempt=int(os.environ.get("GITHUB_RUN_ATTEMPT", "1")))
    else:
        state.get("packages", {}).pop(batch["source"], None)
        state.setdefault("gates", {})[batch["source"]] = {
            "source": batch["source"], "base": batch["base"], "run": run, "status": batch["status"],
            "checks": required, "formal": success, "desktop_designspec": pixels, "ios_pixels": ios_pixels,
            "controller": git("rev-parse", "HEAD"), "attempt": int(os.environ.get("GITHUB_RUN_ATTEMPT", "1")),
        }
    if success and daily:
        # Count only merges after the checked commit. Keep the ten-PR audit intact.
        state["cursor"] = batch["source"]
    elif success and not release:
        state["cursor"] = batch["prs"][-1]["sha"]
        state["completed"] += 1
        state["last"] = state.pop("active")
    save(oid, state)
    if not success:
        raise RuntimeError("verification failed; inspect the first failed job before retrying")


def main():
    if os.environ["GITHUB_REPOSITORY"] != ledger.REPO:
        raise ValueError("unexpected repository")
    if os.environ["GITHUB_REF"] != "refs/heads/main":
        raise ValueError("only main can advance a batch")
    oid, state = read()
    run = os.environ["GITHUB_RUN_ID"]
    if sys.argv[1] == "claim":
        claim(oid, state, run)
    elif sys.argv[1] == "finish":
        finish(oid, state, run)
    elif sys.argv[1] == "repair":
        repair(oid, state)
    else:
        raise ValueError("unknown operation")


if __name__ == "__main__":
    main()
