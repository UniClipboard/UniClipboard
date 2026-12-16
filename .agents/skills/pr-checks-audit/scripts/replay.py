#!/usr/bin/env python3
"""Offline CLI replay. Replace gh and model output, keep the real DevLoop renderer."""
import base64
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
STATE = Path("state.json")


def fake_gh():
    state = json.loads(STATE.read_text())
    if sys.argv[2] == "graphql":
        variables = json.load(sys.stdin)["variables"]
        if "change" in variables:
            change = variables["change"]
            if change["expectedHeadOid"] != state["tip"] or os.getenv("LOSE_RACE"):
                sys.exit(1)
            for f in change["fileChanges"]["additions"]:
                if f["path"].startswith("batches/"):
                    if os.getenv("FAIL_CHECKPOINT") or f["path"] in state["files"]:
                        sys.exit(1)
                state["files"][f["path"]] = json.loads(base64.b64decode(f["contents"]))
            state["tip"] += "a"
            STATE.write_text(json.dumps(state))
            result = dict(createCommitOnBranch=dict(commit=dict(oid=state["tip"])))
        else:
            text = json.dumps(state["files"]["cursor.json"])
            target = dict(oid=state["tip"], file=dict(object=dict(text=text)))
            result = dict(repository=dict(ref=dict(target=target)))
        print(json.dumps(dict(data=result)))
        return
    _, _, method, path, *_ = sys.argv[1:]
    path = path.split("?", 1)[0].removeprefix("repos/UniClipboard/UniClipboard/")
    data = json.load(sys.stdin) if method != "GET" else None
    if path == "pulls" and "state=open" in sys.argv[4]:
        result = []
    elif path == "pulls":
        result = [dict(number=n, merged_at=f"2026-12-17T00:00:{n:02}Z", updated_at="2026-12-18T00:00:00Z",
                       created_at="2026-12-10T00:00:00Z", head=dict(sha=f"{n:040x}"))
                  for n in range(state["count"], 0, -1)]
    elif path.endswith("/files"):
        result = [dict(filename="tools/ci/example.py", changes=1, patch="+example", status="added")]
    elif path.endswith("/runs"):
        n = int(sys.argv[4].split("head_sha=")[1].split("&")[0], 16)
        result = dict(workflow_runs=[dict(id=n, run_attempt=1, pull_requests=[dict(number=n)],
                                         created_at="2026-12-16T00:00:00Z", status="completed", conclusion="success")])
    elif path.endswith("/jobs"):
        result = dict(jobs=[dict(name="Test", conclusion="success", started_at="2026-12-16T00:00:00Z",
                                 completed_at="2026-12-16T00:08:00Z")])
    elif path == "issues" and method == "GET":
        result = state["issues"]
    elif path == "issues" and method == "POST":
        result = dict(state="open", body=data["body"], labels=[dict(name=n) for n in data["labels"]], html_url="offline")
        state["issues"].append(result)
    else:
        raise RuntimeError(path)
    STATE.write_text(json.dumps(state))
    print(json.dumps(result))


def run():
    dest = Path.cwd() / ".build/pr-audit-replay.json"
    dest.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        os.chdir(tmp)
        gh = Path(tmp) / "gh"
        gh.write_text(Path(__file__).read_text())
        gh.chmod(0o700)
        env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"], GH_TOKEN="offline")

        def cli(*args, fail=False, out="out", **extra):
            proc = subprocess.run([sys.executable, str(HERE / "audit.py"), *args, "--out", out],
                                  env={**env, **extra}, capture_output=True, text=True)
            assert bool(proc.returncode) == fail, proc.stderr
        batch = Path("out/batch.json")
        review = Path("out/review.json")

        def collect(*args):
            cli("collect", *args)
            return [p["pr"] for p in json.loads(batch.read_text())["prs"]] if batch.exists() else []

        cursor = dict(through=["2026-12-16T00:00:00Z", 0], count=0, batches=0, active=None)
        STATE.write_text(json.dumps(dict(count=3, issues=[], tip="a", files={"cursor.json": cursor})))
        assert not collect("--pending")
        cli("collect", LOSE_RACE="1", fail=True)
        assert not batch.exists()
        first = collect()
        assert first == [1, 2, 3]
        cli("collect", "--pending", out="other")
        assert not Path("other/batch.json").exists()
        finding = dict(kind="optimization", pr=1, run=1, attempt=1, job="Test", evidence="480s",
                       change="Scope tests", verify="Preserve coverage")
        review.write_text(json.dumps(dict(reviewed=first, findings=[dict(finding, run=999)])))
        cli("publish", fail=True)
        assert not json.loads(STATE.read_text())["issues"]
        review.write_text(json.dumps(dict(reviewed=first, findings=[finding])))
        cli("record")
        cli("publish", FAIL_CHECKPOINT="1", fail=True)
        state = json.loads(STATE.read_text())
        assert len(state["issues"]) == 1
        state["count"] = 21
        STATE.write_text(json.dumps(state))
        cli("publish", fail=True)  # Previous local claim is stale.
        assert collect("--pending") == first
        cli("review", CODEX_API_KEY="")  # Durable review must suppress a fresh model call.
        cli("publish")
        for group in (list(range(4, 11)), list(range(11, 21))):
            assert collect("--pending") == group
            review.write_text(json.dumps(dict(reviewed=group, findings=[])))
            cli("publish")
        assert not collect("--pending")
        assert collect() == [21]
        state = json.loads(STATE.read_text())
        state["files"]["cursor.json"]["active"]["claimed"] = "2000-01-01T00:00:00+00:00"
        STATE.write_text(json.dumps(state))
        assert collect("--pending") == [21]
        review.write_text(json.dumps(dict(reviewed=[21], findings=[])))
        cli("publish")
        assert not collect()
        state = json.loads(STATE.read_text())
        files = state["files"]
        assert files["cursor.json"]["count"] == 21
        assert [p["pr"] for i in range(1, 5) for p in files[f"batches/{i:06d}.json"]["prs"]] == list(range(1, 22))
        assert len(state["issues"]) == 1
        assert {x["name"] for x in state["issues"][0]["labels"]} == {"ci:pr-checks", "status:triage", "enhancement"}
        dest.write_text(json.dumps(state, indent=2))
        print(dest)


if __name__ == "__main__":
    fake_gh() if Path(sys.argv[0]).name == "gh" else run()
