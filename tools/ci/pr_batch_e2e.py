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
import base64, json, os, subprocess, sys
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
    if "--jq" in sys.argv:
        print("completed")
    else:
        run = sys.argv[2].split("/")[-1]
        proofs = json.loads(state.read_text())["gates"].values()
        proof = next(row for row in proofs if row["run"] == run)
        if os.getenv("MISSING_RUN") == run:
            print(json.dumps(dict(status="404")))
            sys.exit(1)
        print(json.dumps(dict(id=int(run), path=os.getenv("FIXTURE_PATH", ".github/workflows/batch-checks.yml"), event="workflow_dispatch",
                              head_sha=proof.get("controller", "0"*40), head_branch="main", status="completed",
                              conclusion=os.getenv("FIXTURE_RESULT", proof["status"]), html_url="fixture",
                              repository=dict(full_name="UniClipboard/UniClipboard"),
                              run_attempt=int(os.getenv("FIXTURE_ATTEMPT", proof.get("attempt", 1))))))
elif sys.argv[2].endswith("/batch-checks.yml/dispatches"):
    data = json.load(sys.stdin)
    assert data["ref"] == "main" and "--method" in sys.argv
    log = Path("dispatches")
    source = data["inputs"]["release_source"]
    with log.open("a") as stream:
        print(source, file=stream)
    run = 100 + len(log.read_text().splitlines())
    env = dict(os.environ, RELEASE_SOURCE=source, GITHUB_EVENT_NAME="workflow_dispatch",
               GITHUB_RUN_ID=str(run), SOURCE_SHA=source, SUCCESS=os.getenv("FIXTURE_SUCCESS", "true"))
    cmd = [sys.executable, "-B", env["CONTROLLER"]]
    Path(env["GITHUB_OUTPUT"]).write_text("")
    subprocess.run(cmd + ["claim"], env=env, check=True, stdout=sys.stderr)
    outputs = dict(row.split("=", 1) for row in Path(env["GITHUB_OUTPUT"]).read_text().splitlines())
    assert outputs["source"] == source
    subprocess.run(cmd + ["finish"], env=env, check=env["SUCCESS"] == "true", stdout=sys.stderr)
    print(json.dumps(dict(workflow_run_id=run)))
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
    for k in ("GH_TOKEN", "GITHUB_TOKEN", "REPAIR", "GITHUB_STEP_SUMMARY", "RELEASE_SOURCE"):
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

    def release(label, source, dispatch, ok=True, **overrides):
        log = repo / "dispatches"
        before = log.read_text() if log.exists() else ""
        result = subprocess.run([sys.executable, "-B", SCRIPT.with_name("release_gate.py"), source],
                                cwd=repo, env=dict(env, CONTROLLER=str(SCRIPT), **overrides),
                                capture_output=True, text=True, timeout=45)
        after = log.read_text() if log.exists() else ""
        if (result.returncode == 0) != ok or after != before + (source + "\n" if dispatch else ""):
            raise AssertionError((label, result.stderr[-700:], result.stdout[-350:]))
        results[label] = dict(source=source, dispatched=dispatch, accepted=ok)

    git("init", "-q", "-b", "main")
    products = repo / "release/products.toml"
    products.parent.mkdir()
    products.write_text((ROOT / "release/products.toml").read_text())
    git("add", "release/products.toml")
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
        if n == 10:
            (repo / "main.go").write_text("package main\n")
            git("add", "main.go")
        git("commit", "-qm", f"merge {n}", "--allow-empty")
        merges[git("rev-parse", "HEAD")] = n
    (repo / "merges.json").write_text(json.dumps(merges))
    tips = list(merges)
    git("checkout", "-q", "--detach", tips[8])
    assert not invoke("nine", "claim", 1)
    release("early-release", tips[8], True)
    release("same-source", tips[8], False)
    release("wrong-workflow", tips[8], False, False, FIXTURE_PATH="another.yml")
    release("deleted-result", tips[8], True, MISSING_RUN="101")
    # The tenth PR can itself be a release metadata change. The evidence
    # covers all nine preceding merges and the same range start.
    saved = (repo / "ledger.json").read_bytes()
    git("commit", "-qm", "metadata only", "--allow-empty")
    marker = git("rev-parse", "HEAD")
    (repo / "merges.json").write_text(json.dumps({**merges, marker: 22}))
    assert not invoke("ten-with-early-gate", "claim", 72)
    completed = json.loads((repo / "ledger.json").read_text())
    assert completed["cursor"] == marker and completed["last"]["verified_source"] == tips[8]
    (repo / "ledger.json").write_bytes(saved)
    (repo / "merges.json").write_text(json.dumps(merges))
    assert json.loads((repo / "ledger.json").read_text())["cursor"] == start
    git("checkout", "-q", "--detach", tips[9])
    first = dict(source=tips[9], base=start)
    assert invoke("ten", "claim", 2) == first
    assert invoke("same-run", "claim", 2) == first
    invoke("cancelled-before-record", "guard", 3, False)
    invoke("old-run", "finish", 1, False, SOURCE_SHA=tips[9], SUCCESS="true")
    invoke("wrong-source", "finish", 2, False, SOURCE_SHA=tips[8], SUCCESS="true")
    invoke("failed", "finish", 2, False, SOURCE_SHA=tips[9], SUCCESS="false")
    invoke("blocked", "guard", 3, False)
    release("failed-batch-blocks-release", tips[9], False, ok=False)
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
    release("normal-batch-reuse", tips[20], False)

    def edit(path, content):
        target = repo / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)
        git("add", "--", path)
        git("commit", "-qm", "release fixture")
        return git("rev-parse", "HEAD")

    import tomllib
    original = products.read_text()
    android = tomllib.loads(original)["products"]["android"]
    build = android["build_number"] + 1
    start_text, rest = original.split("[products.android]", 1)
    target = start_text + "[products.android]" + rest.replace(
        f"build_number = {build - 1}", f"build_number = {build}", 1)
    edit("release/products.toml", target)
    stem = f"release/changelogs/android/v{android['version']}-build.{build}"
    edit(stem + ".md", "release notes")
    edit(stem + ".zh.md", "release notes")
    head = edit(f"fastlane/metadata/android/en-US/changelogs/{build}.txt", "notes")
    release("metadata-only", head, False)
    bad = edit("engine/core.go", "package engine")
    release("mixed-change", bad, True)
    protected = edit("release/products.toml", target.replace("cli_manifest_sha256 = \"", "cli_manifest_sha256 = \"0"))
    release("cli-lock", protected, True)
    wrong = edit("release/changelogs/android/v0.0.0-build.1.md", "unrelated")
    release("unrelated-notes", wrong, True)
    key = edit("release/products.toml", products.read_text().replace('update_public_key = "', 'update_public_key = "changed'))
    release("signing-key", key, True)
    mode = repo / (stem + ".md")
    mode.chmod(0o755)
    git("add", stem + ".md")
    git("commit", "-qm", "mode change")
    release("executable-changelog", git("rev-parse", "HEAD"), True)
    git("rm", "-q", stem + ".md")
    git("commit", "-qm", "deletion")
    release("deleted-changelog", git("rev-parse", "HEAD"), True)
    failed = edit("source.go", "package main")
    release("failed-verification", failed, True, False, FIXTURE_SUCCESS="false")
    release("future-revision", "0"*40, False, False)
    release("historical-candidate", bad, False)
    release("cancelled-evidence", bad, True, False, FIXTURE_RESULT="cancelled")
    state = json.loads((repo / "ledger.json").read_text())
    assert state["completed"] == 2 and state["cursor"] == tips[19]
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
    calls = {"repository_docs": "repo-docs-check", "react": "react-doctor", "docs_site": "docs-check"}
    assert set(quick) == {"quick", "lint", "schema_check", "formal_plan", "formal_part", "formal", *calls}
    assert quick["formal_part"]["needs"] == "formal_plan"
    assert quick["formal"]["needs"] == ["formal_plan", "formal_part"]
    for key, job in quick.items():
        if key not in ("formal_part", "formal"):
            assert "needs" not in job and "if" not in job, key
        if key in calls:
            name = calls[key] + ".yml"
            assert job["uses"] == "./.github/workflows/" + name
            children = load_yaml(workflows / name)["jobs"].values()
            assert children and all(j["runs-on"].startswith("ubuntu-") for j in children)
        else:
            assert job["runs-on"].startswith("ubuntu-")
    lint = quick["lint"]["steps"]
    assert any(step.get("with", {}).get("args") == "--fast-only" for step in lint)
    assert any("golangci-lint fmt --diff" in step.get("run", "") for step in lint)
    assert any("TestReleasedSchemaSteps" in step.get("run", "") for step in quick["schema_check"]["steps"])
    jobs = load_yaml(ROOT / BATCH)["jobs"]
    assert set(jobs["record"]["needs"]) == set(jobs) - {"record"}
    for key in set(jobs) - {"claim", "record"}:
        assert jobs[key]["with"]["source_sha"] == "${{ needs.claim.outputs.source }}"
    # Check every writer, including the alternate trigger and candidate paths.
    for filename, consumers in {
        "prepare-release": ["changelog", "publish"],
        "release-on-merge": ["dispatch"],
        "release-cli": ["stage_cli", "publish"],
        "release-desktop": ["deliver"],
        "prepare-legacy-desktop-alpha": ["sign", "stage"],
        "promote": ["promote"],
        "promote-ios-stable": ["promote"],
        "release-ios": ["build"],
        "release-android": ["build"],
        "submit-ios-appstore": ["submit"],
        "submit-fdroid": ["submit"],
    }.items():
        graph = load_yaml(workflows / (filename + ".yml"))["jobs"]
        gate, = [key for key, job in graph.items() if job.get("uses") == "./.github/workflows/release-gate.yml"]
        assert graph[gate]["permissions"] == {"contents": "read", "actions": "write"}
        for key in consumers:
            job = graph[key]
            assert gate in job["needs"], (filename, key)
            if "cancelled()" in job.get("if", ""):
                assert f"needs.{gate}.result == 'success'" in job["if"], (filename, key)
    with TemporaryDirectory() as temp:
        results = exercise(Path(temp))
    out = ROOT / ".build/pr-batch-e2e.json"
    out.parent.mkdir(exist_ok=True)
    out.write_text(json.dumps(results, indent=2) + "\n")
    print(f"Verified {len(results)} transitions and Linux-only PR dispatch. Evidence in {out}")


if __name__ == "__main__":
    main()
