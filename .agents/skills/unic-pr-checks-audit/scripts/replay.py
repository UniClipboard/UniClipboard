#!/usr/bin/env python3
"""Replay the audit CLI with local GitHub and model fixtures."""
import base64
from contextlib import chdir
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
STATE = Path("state.json")
REPORT = "Verify PR test evidence"
DOCS = "repository_docs / Repository docs lifecycle check"
MEMORY = "Bench memory (macOS ARM64)"
# PRs 1 and 21 are successful. Only the first two failures are pure upstream errors.
CASES = dict(enumerate((
    "docs", "unassigned", "mixed", "wrong-attempt", "wrong-head", "missing-test", "successful-docs",
    "no-report", "expired", "assigned", "damaged", "different-candidate", "invalid-errors", "disabled",
    "missing-shard", "missing-package", "future-plan", "oversized", "failed-upload",
), start=2))


def report_zip(n):
    case = CASES[n]
    name, status = ("bench_memory", "abandoned") if case in ("unassigned", "assigned") else ("repository_docs", "failure")
    data = dict(run=str(n), attempt="1", candidate="a" * 40, tree="b" * 40,
                plan=dict(run=str(n), attempt="1", head=f"{n:040x}", candidate="a" * 40, tree="b" * 40,
                          jobs={name: dict(scope="run")}, expected={}), results={},
                counts={"pass": 20, "skip": 1, "missing": 0, "fail": 0}, missing_packages=0,
                jobs={name: status}, errors=[f"{name} expected success, observed {status}"])
    if case == "mixed":
        data["errors"].append("missing or stale evidence for private-shard")
    if case == "wrong-attempt":
        data["attempt"] = "2"
    if case == "wrong-head":
        data["plan"]["head"] = "f" * 40
    if case == "missing-test":
        data["counts"]["missing"] = 1
    if case == "damaged":
        sys.stdout.buffer.write(b"damaged archive")
        return
    if case == "different-candidate":
        data["plan"]["candidate"] = "c" * 40
    if case == "invalid-errors":
        data["errors"] = dict.fromkeys(data["errors"])
    if case == "disabled":
        data["plan"]["jobs"][name]["scope"] = "off"
    if case == "missing-shard":
        data["plan"]["expected"] = {"core": {}}
    if case == "missing-package":
        data["missing_packages"] = 1
    if case == "future-plan":
        data["plan"]["attempt"] = "2"
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as archive:
        archive.writestr("report.json", json.dumps(data))
    sys.stdout.buffer.write(buf.getvalue())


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
        result = dict(workflow_runs=[dict(id=n, head_sha=f"{n:040x}", run_attempt=1, pull_requests=[dict(number=n)],
                                         created_at="2026-12-16T00:00:00Z", status="completed",
                                         conclusion="failure" if n in CASES else "success")])
    elif path.endswith("/jobs"):
        n = int(path.split("/")[2])
        job = dict(name="Test", conclusion="success", started_at="2026-12-16T00:00:00Z",
                   completed_at="2026-12-16T00:08:00Z")
        result = dict(jobs=[job])
        if n in CASES:
            case = CASES[n]
            memory = case in ("unassigned", "assigned")
            result["jobs"].extend([
                dict(job, name=MEMORY if memory else DOCS, runner_id=0 if case == "unassigned" else 1, steps=[],
                     conclusion="cancelled" if memory else "success" if case == "successful-docs" else "failure"),
                dict(job, name=REPORT, conclusion="failure",
                     steps=[dict(name="Check job outcomes, shards and tests", conclusion="failure")]),
            ])
            if case == "failed-upload":
                result["jobs"][-1]["steps"].append(dict(name="Upload report", conclusion="failure"))
    elif path.endswith("/artifacts"):
        n = int(path.split("/")[2])
        case = CASES[n]
        assert case != "failed-upload" and "name=pr-test-report-1" in sys.argv[4]
        size = 2_000_001 if case == "oversized" else 1000
        result = dict(artifacts=[] if case == "no-report" else [dict(id=n, size_in_bytes=size, expired=case == "expired")])
    elif path.endswith("/zip"):
        report_zip(int(path.split("/")[2]))
        return
    elif path == "issues" and method == "GET":
        result = state["issues"]
    elif path == "issues" and method == "POST":
        assert set(data) == {"title", "body", "labels"}
        assert data["title"].startswith("PR checks audit through #")
        result = dict(state="open", body=data["body"], labels=[dict(name=n) for n in data["labels"]], html_url="offline")
        state["issues"].append(result)
    else:
        raise RuntimeError(path)
    STATE.write_text(json.dumps(state))
    print(json.dumps(result))


def run():
    dest = Path.cwd() / ".build/pr-audit-replay.json"
    dest.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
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

        def repair(n):
            return dict(finding, pr=n, run=n, job=REPORT, kind="repair")

        review.write_text(json.dumps(dict(reviewed=first, findings=[repair(2), repair(3)])))
        cli("preview")
        assert json.loads(Path("out/draft.json").read_text()) is None
        review.write_text(json.dumps(dict(reviewed=first, findings=[finding, repair(2), repair(3),
                                                                    dict(repair(2), job=DOCS)])))
        cli("record")
        cli("publish", FAIL_CHECKPOINT="1", fail=True)
        state = json.loads(STATE.read_text())
        assert len(state["issues"]) == 1
        body = state["issues"][0]["body"]
        assert DOCS in body and REPORT not in body
        assert "Scope tests" in body and "Preserve coverage" in body and "<!-- pr-checks-audit:" in body
        state["count"] = 21
        STATE.write_text(json.dumps(state))
        cli("publish", fail=True)  # Previous local claim is stale.
        assert collect("--pending") == first
        cli("review", CODEX_API_KEY="")  # Durable review must suppress a fresh model call.
        cli("publish")
        retained = []
        for group in (list(range(4, 11)), list(range(11, 21))):
            assert collect("--pending") == group
            assert "private-shard" not in batch.read_text()
            for n in group:
                review.write_text(json.dumps(dict(reviewed=group, findings=[repair(n)])))
                cli("preview")
                draft = json.loads(Path("out/draft.json").read_text())
                assert draft and REPORT in draft["title"], CASES[n]
                retained.append(CASES[n])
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
        assert [item["job"] for item in files["batches/000001.json"]["findings"]] == ["Test", DOCS]
        assert [p["pr"] for i in range(1, 5) for p in files[f"batches/{i:06d}.json"]["prs"]] == list(range(1, 22))
        assert len(state["issues"]) == 1
        assert {x["name"] for x in state["issues"][0]["labels"]} == {"ci:pr-checks", "status:triage", "enhancement"}
        state["retained_repairs"] = retained
        dest.write_text(json.dumps(state, indent=2))
        print(dest)


if __name__ == "__main__":
    fake_gh() if Path(sys.argv[0]).name == "gh" else run()
