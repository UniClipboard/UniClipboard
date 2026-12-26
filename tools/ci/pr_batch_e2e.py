#!/usr/bin/env python3
"""Exercise the batch CLI with real first-parent history and an offline GitHub transport."""
import json
import os
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory

from pr_changes import ROOT, load_yaml, workflow_on

BATCH = ".github/workflows/batch-checks.yml"
SCRIPT = ROOT / "tools/ci/pr_batch.py"
GH = r'''#!/usr/bin/env python3
import base64, json, sys
from pathlib import Path
state = Path("ledger.json")
if sys.argv[2] == "graphql":
    data = json.load(sys.stdin)
    if "mutation" in data["query"]:
        req = data["variables"]["change"]
        assert req["branch"]["branchName"] == "ci-audit-state"
        assert req["expectedHeadOid"] == "current"
        file, = req["fileChanges"]["additions"]
        assert file["path"] == "full-checks.json"
        state.write_bytes(base64.b64decode(file["contents"]))
        print('{"data":{}}')
    else:
        files = [{"name":"full-checks.json","oid":"blob"}] if state.exists() else []
        tip = {"oid":"current","tree":{"entries":files}}
        print(json.dumps({"data":{"repository":{"ref":{"target":tip}}}}))
elif "/actions/runs/" in sys.argv[2]:
    print("completed")
elif "/git/blobs/blob" in sys.argv[2]:
    print(base64.b64encode(state.read_bytes()).decode())
else:
    sha = sys.argv[-1].split("/")[-2]
    number = json.load(open("merges.json")).get(sha)
    row = dict(merged_at="2026-01-01T00:00:00Z", number=number, merge_commit_sha=sha,
               base=dict(ref="main", repo=dict(full_name="UniClipboard/UniClipboard")))
    print(json.dumps([[dict(row, merged_at=None), dict(row, merge_commit_sha="other")], [row] if number else []]))
'''


def exercise(repo):
    env = dict(os.environ, PATH=str(repo) + os.pathsep + os.environ["PATH"],
               GITHUB_REPOSITORY="UniClipboard/UniClipboard", GITHUB_REF="refs/heads/main",
               GITHUB_EVENT_NAME="push", GITHUB_OUTPUT=str(repo / "output"),
               GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="ci@example.invalid",
               GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="ci@example.invalid")
    for k in ("GH_TOKEN", "GITHUB_TOKEN", "REPAIR", "GITHUB_STEP_SUMMARY"):
        env.pop(k, None)
    (repo / "gh").write_text(GH)
    (repo / "gh").chmod(0o700)
    results = {}

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repo, env=env, text=True).strip()

    def invoke(label, command, run, ok=True, **kwargs):
        (repo / "output").write_text("")
        result = subprocess.run([sys.executable, "-B", SCRIPT, command], cwd=repo,
                                env=dict(env, GITHUB_RUN_ID=str(run), **kwargs), capture_output=True,
                                text=True, timeout=45)
        if (result.returncode == 0) != ok:
            raise AssertionError((label, result.stderr[-700:]))
        outputs = dict(row.split("=", 1) for row in (repo / "output").read_text().splitlines())
        results[label] = dict(accepted=ok, outputs=outputs)
        return outputs

    git("init", "-q", "-b", "main")
    git("commit", "-qm", "before activation", "--allow-empty")
    start = git("rev-parse", "HEAD")
    path = repo / BATCH
    path.parent.mkdir(parents=True)
    path.write_text((ROOT / BATCH).read_text())
    git("add", BATCH)
    merges = {}
    for n in range(1, 22):
        if n == 3:
            git("commit", "-qm", "direct push", "--allow-empty")
        git("commit", "-qm", f"merge {n}", "--allow-empty")
        merges[git("rev-parse", "HEAD")] = n
    (repo / "merges.json").write_text(json.dumps(merges))
    tips = list(merges)
    git("checkout", "-q", "--detach", tips[8])
    assert not invoke("nine", "claim", 1)
    git("checkout", "-q", "--detach", tips[9])
    first = dict(source=tips[9], base=start)
    assert invoke("ten", "claim", 2) == first
    assert invoke("same-run", "claim", 2) == first
    invoke("cancelled-before-record", "guard", 3, False)
    invoke("old-run", "finish", 1, False, SOURCE_SHA=tips[9], SUCCESS="true")
    invoke("wrong-source", "finish", 2, False, SOURCE_SHA=tips[8], SUCCESS="true")
    invoke("failed", "finish", 2, False, SOURCE_SHA=tips[9], SUCCESS="false")
    invoke("blocked", "guard", 3, False)
    invoke("repair", "guard", 3, REPAIR="true")
    git("checkout", "-q", "--detach", tips[10])
    invoke("no-auto-retry", "claim", 4, False)
    assert invoke("recovery", "claim", 5, GITHUB_EVENT_NAME="workflow_dispatch")["source"] == tips[10]
    invoke("recovering", "guard", 6, False)
    invoke("pass", "finish", 5, SOURCE_SHA=tips[10], SUCCESS="true")
    invoke("resumed", "guard", 6)
    assert not invoke("eleven", "claim", 7)
    git("checkout", "-q", "--detach", tips[-1])
    assert invoke("backlog", "claim", 8) == dict(base=tips[9], source=tips[19])
    invoke("complete", "finish", 8, SOURCE_SHA=tips[19], SUCCESS="true")
    assert not invoke("duplicate", "claim", 8)
    assert not invoke("twenty-one", "claim", 9)
    state = json.loads((repo / "ledger.json").read_text())
    assert state["completed"] == 2 and [r["number"] for r in state["last"]["prs"]] == list(range(11, 21))
    return results


def main():
    workflows = ROOT / ".github/workflows"
    for path in workflows.glob("*.yml"):
        data = load_yaml(path)
        trigger = workflow_on(data)
        if "pull_request" in trigger and (trigger["pull_request"] or {}).get("types") != ["closed"]:
            assert path.name in ("pr-checks.yml", "release-checks.yml"), path
            if path.name == "release-checks.yml":
                for key, job in data["jobs"].items():
                    if key == "release-preview":
                        assert job["runs-on"].startswith("ubuntu-") and job["if"] == "github.event_name == 'pull_request'"
                    else:
                        assert "github.event_name != 'pull_request'" in job["if"]
    quick = load_yaml(workflows / "pr-checks.yml")["jobs"]
    assert set(quick) == {"quick", "repository_docs"}
    assert quick["quick"]["runs-on"].startswith("ubuntu-")
    assert quick["repository_docs"]["uses"] == "./.github/workflows/repo-docs-check.yml"
    assert all(j["runs-on"].startswith("ubuntu-") for j in load_yaml(workflows / "repo-docs-check.yml")["jobs"].values())
    jobs = load_yaml(ROOT / BATCH)["jobs"]
    assert set(jobs["record"]["needs"]) == set(jobs) - {"record"}
    for key in set(jobs) - {"claim", "record"}:
        assert jobs[key]["with"]["source_sha"] == "${{ needs.claim.outputs.source }}"
    with TemporaryDirectory() as temp:
        results = exercise(Path(temp))
    out = ROOT / ".build/pr-batch-e2e.json"
    out.parent.mkdir(exist_ok=True)
    out.write_text(json.dumps(results, indent=2) + "\n")
    print(f"Verified {len(results)} transitions and Linux-only PR dispatch. Evidence in {out}")


if __name__ == "__main__":
    main()
