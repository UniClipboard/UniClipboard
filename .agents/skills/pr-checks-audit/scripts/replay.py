#!/usr/bin/env python3
"""Offline CLI replay. Replace gh and model output, keep the real DevLoop renderer."""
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
    _, _, method, path, *_ = sys.argv[1:]
    path = path.split("?", 1)[0].removeprefix("repos/UniClipboard/UniClipboard/")
    data = json.load(sys.stdin) if method != "GET" else None
    if path == "labels" and method == "GET":
        result = state["labels"]
    elif path == "pulls" and "state=open" in sys.argv[4]:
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
    elif path == "labels" and method == "POST":
        state["labels"].append(data)
        result = data
    elif path == "issues" and method == "POST":
        result = dict(state="open", body=data["body"], labels=[dict(name=n) for n in data["labels"]], html_url="offline")
        state["issues"].append(result)
    elif path == "labels/ci:pr-checks" and method == "PATCH":
        if os.getenv("FAIL_CHECKPOINT"):
            sys.exit(1)
        state["labels"][0].update(data)
        result = state["labels"][0]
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
        def cli(*args, fail=False, **extra):
            proc = subprocess.run([sys.executable, str(HERE / "audit.py"), *args, "--out", "out"],
                                  env={**env, **extra}, capture_output=True, text=True)
            assert bool(proc.returncode) == fail, proc.stderr
        batch = Path("out/batch.json")
        review = Path("out/review.json")
        def collect(count):
            cli("collect", "--pending")
            if count < 10:
                assert not batch.exists()
                return []
            return [p["pr"] for p in json.loads(batch.read_text())["prs"]]
        STATE.write_text(json.dumps(dict(count=9, issues=[], labels=[])))
        collect(9)
        STATE.write_text(json.dumps(dict(count=10, issues=[], labels=[])))
        first = collect(10)
        assert first == list(range(1, 11))
        finding = dict(kind="optimization", pr=1, run=1, attempt=1, job="Test", evidence="480s",
                       change="Scope tests", verify="Preserve coverage")
        review.write_text(json.dumps(dict(reviewed=first, findings=[dict(finding, run=999)])))
        cli("publish", fail=True)
        assert not json.loads(STATE.read_text())["issues"]
        review.write_text(json.dumps(dict(reviewed=first, findings=[finding])))
        cli("publish", FAIL_CHECKPOINT="1", fail=True)
        state = json.loads(STATE.read_text())
        assert len(state["issues"]) == 1
        state["count"] = 21
        STATE.write_text(json.dumps(state))
        assert collect(21) == first
        review.write_text(json.dumps(dict(reviewed=first, findings=[finding])))
        cli("publish")
        second = collect(11)
        assert second == list(range(11, 21))
        review.write_text(json.dumps(dict(reviewed=second, findings=[])))
        cli("publish")
        collect(1)
        cli("collect")
        assert [p["pr"] for p in json.loads(batch.read_text())["prs"]] == list(range(12, 22))
        state = json.loads(STATE.read_text())
        assert len(state["issues"]) == 1
        assert {x["name"] for x in state["issues"][0]["labels"]} == {"ci:pr-checks", "status:triage", "enhancement"}
        dest.write_text(json.dumps(dict(batches=[first, second], remaining=1, state=state), indent=2))
        print(dest)


if __name__ == "__main__":
    fake_gh() if Path(sys.argv[0]).name == "gh" else run()
