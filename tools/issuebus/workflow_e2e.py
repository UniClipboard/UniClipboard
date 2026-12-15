#!/usr/bin/env python3
"""Exercise request dispatch, workflow execution and recovery using a local gh fixture."""

import base64
import hashlib
import json
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import sys
import tempfile
import time


def fake(args):
    root = Path.cwd()
    path = root / "issue.json"
    issue = json.loads(path.read_text())
    if args[:2] == ["workflow", "run"]:
        (root / "pending").write_text(args[-1].removeprefix("request="))
        return "https://github.com/test/repo/actions/runs/123"
    if args[:2] == ["run", "watch"]:
        assert args[2] == "123" and "--exit-status" in args
        if (root / "failed").exists():
            sys.exit(1)
        return
    if args[0] == "pr":
        return dict(
            headRefOid="1" * 40,
            baseRefName="main",
            mergeStateStatus="CLEAN",
            baseRefOid="a" * 40,
            reviewDecision="APPROVED",
            isDraft=False,
            closingIssuesReferences=issue.get("references", []),
            statusCheckRollup=[dict(state="SUCCESS")],
            state="MERGED" if issue["state"] == "closed" else "OPEN",
            mergeCommit=dict(oid="b" * 40),
        )
    assert args[0] == "api"
    if args[1] == "-X":
        method, endpoint = args[2:4]
        if endpoint.endswith("/comments"):
            comment = dict(
                user=dict(login="uniclipboard-devloop[bot]", id=369410763, type="Bot"),
                performed_via_github_app=dict(id=6231015),
                created_at="t",
                updated_at="t",
                body=args[-1].removeprefix("body="),
            )
            issue["history"].append(comment)
            result = comment
        elif method == "DELETE":
            from urllib.parse import unquote

            issue["labels"].remove(dict(name=unquote(endpoint.split("/")[-1])))
            result = issue["labels"]
        else:
            assert endpoint.endswith("/labels")
            issue["labels"].extend(
                dict(name=arg.split("=", 1)[1]) for arg in args[5::2]
            )
            result = issue["labels"]
        path.write_text(json.dumps(issue))
        return result
    endpoint = args[-1]
    if endpoint.endswith("/pulls/1"):
        return dict(
            user=dict(login="fixture"),
            changed_files=1,
            base=dict(ref="main"),
            head=dict(sha="1" * 40, ref="fix", repo=dict(full_name="test/repo")),
        )
    if endpoint.endswith("/files?per_page=100"):
        return [[dict(filename="internal/text/fix.go", status="modified")]]
    if "collaborators/" in endpoint:
        return dict(permission="admin", user=dict(type="User"))
    if "/commits/" in endpoint:
        if endpoint.endswith("/branches-where-head"):
            return [] if issue.get("detached") else [dict(name="checkpoint")]
        return dict(sha=endpoint.split("/")[-1])
    if "/git/trees/" in endpoint:
        return dict(
            truncated=issue.get("truncated", False),
            tree=[dict(type="blob", sha="c" * 40)],
        )
    if endpoint.endswith("git/blobs/" + "f" * 40) or endpoint.endswith(
        "git/blobs/" + "c" * 40
    ):
        return dict(sha=endpoint.split("/")[-1])
    if "git/blobs/" in endpoint:
        return dict(content=base64.b64encode((root / "receipt").read_bytes()).decode())
    if endpoint.endswith("pulls?state=open&per_page=100"):
        return [[]]
    if endpoint.endswith("issues?state=open&per_page=100"):
        return [[dict(number=n, labels=[dict(name="devloop")]) for n in (2, 1)]]
    if "/issues/2" in endpoint and (root / "dependency").exists():
        child = json.loads((root / "dependency").read_text())
        if "/events?" in endpoint:
            return [[]]
        if "/comments?" in endpoint:
            return [child["history"]]
        return dict(child, comments=len(child["history"]))
    if endpoint.endswith("/issues/2"):
        sys.exit(1)
    if endpoint.endswith("/events?per_page=100"):
        return [
            [
                dict(id=i, event="labeled", actor=dict(id=369410763), label=label)
                for i, label in enumerate(issue["labels"], 1)
            ]
        ]
    if endpoint.endswith("/issues/1"):
        race = root / "race"
        count = len(issue["history"])
        if race.exists():
            missing = int(race.read_text())
            race.write_text(str(max(0, missing - 1)))
            count -= int(missing > 0)
        return dict(issue, comments=count)
    if "/comments?" in endpoint:
        return [issue["history"]]
    assert endpoint == "repos/test/repo"
    return dict(default_branch="main")


def run():
    from recovery_e2e import fixture
    from lifecycle import GATES

    root = Path(__file__).resolve().parents[2]
    history = json.loads(
        subprocess.check_output(
            [sys.executable, "-B", str(root / "tools/issuebus/devloop_e2e.py")]
        )
    )["merge"]
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp)
        gh = home / "gh"
        shutil.copyfile(__file__, gh)
        gh.chmod(0o700)
        path = home / "issue.json"
        path.write_text(json.dumps(fixture([])))
        env = dict(
            PATH=str(home) + os.pathsep + os.environ["PATH"],
            GITHUB_REPOSITORY="test/repo",
            GITHUB_ACTOR="fixture",
            ISSUE="1",
        )

        def cli(*args):
            return json.loads(
                subprocess.check_output(
                    [root / "devloop", "--repo", "test/repo", *args], cwd=home, env=env
                )
            )

        def execute(event, bad=False, denied=False):
            data = event["data"]
            if "evidence" in data:
                obs = data["evidence"]
                receipt = dict(
                    obs, issue=1, gate=GATES.get(event["action"], data.get("gate"))
                )
                if receipt["gate"] == 2:
                    receipt["base"] = "f" * 40 if bad else obs["base"]
                elif bad:
                    receipt.update(result="failed", head="9" * 40)
                raw = json.dumps(receipt).encode()
                (home / "receipt").write_bytes(raw)
                obs["sha256"] = hashlib.sha256(raw).hexdigest()
            (home / "input").write_text(json.dumps(event))
            assert cli("request", "1", "input")["status"] == "pending"
            assert len(json.loads(path.read_text())["history"]) == event["revision"]
            result = subprocess.run(
                [sys.executable, "-B", root / "tools/issuebus/authority.py"],
                cwd=home,
                env=dict(env, REQUEST=(home / "pending").read_text()),
                capture_output=True,
            )
            assert result.returncode == int(bad or denied), (
                event["action"],
                result.stderr,
            )
            assert len(json.loads(path.read_text())["history"]) == event[
                "revision"
            ] + int(not (bad or denied))

        blocked = fixture(history[:3])
        blocked["labels"].extend(
            dict(name=name) for name in ("blocked:decision", "blocked:device")
        )
        path.write_text(json.dumps(blocked))
        holds = cli("summary", "1")["holds"]

        dependency = home / "dependency"
        dependency.write_text(json.dumps(dict(fixture(history, 2), state="closed")))
        ready = history[:6]
        ready[0] = dict(ready[0], data=dict(ready[0]["data"], dependencies=[2]))
        row = fixture(ready)
        row["labels"].append(dict(name="status:ready"))
        path.write_text(json.dumps(row))
        request = {k: v for k, v in ready[-1].items() if k not in ("actor", "at")}
        (home / "input").write_text(json.dumps(request))
        waited = cli("request", "1", "input", "--wait")
        summary = cli("summary", "1")
        assert summary["pending_dependencies"] == [] and summary["actions"] == ["claim"]
        assert (
            holds == ["blocked:decision", "blocked:device"]
            and waited["pending_dependencies"] == summary["pending_dependencies"]
            and waited["actions"] == summary["actions"]
        ), (holds, waited["pending_dependencies"], waited["actions"])
        dependency.unlink()
        path.write_text(json.dumps(fixture([])))

        for item in history:
            del item["actor"], item["at"]
            if item["action"] in ("check", "verify"):
                execute(item, True)
            if item["action"] == "check":
                from devloop import events_for

                saved = path.read_text()
                failed = dict(
                    item,
                    action="evidence",
                    data=dict(
                        generation=1,
                        gate=2,
                        evidence=dict(item["data"]["evidence"], result="failed"),
                    ),
                )
                execute(failed, bad=True)
                execute(failed)
                path.write_text(saved)
                row = json.loads(saved)
                handoff = dict(
                    v=1,
                    id="handoff",
                    action="handoff",
                    revision=item["revision"],
                    data=dict(head="e" * 40, blob="f" * 40, generation=1),
                )
                execute(handoff, denied=True)
                handoff["data"]["blob"] = "c" * 40
                path.write_text(json.dumps(dict(row, truncated=True)))
                execute(handoff, denied=True)
                path.write_text(saved)
                execute(handoff)
                resume = dict(
                    v=1,
                    id="resume",
                    action="resume",
                    revision=item["revision"] + 1,
                    data=dict(head="e" * 40),
                )
                published = path.read_text()
                path.write_text(json.dumps(dict(json.loads(published), detached=True)))
                execute(resume, denied=True)
                path.write_text(published)
                execute(resume)
                multi = events_for(row)
                multi[0]["data"]["required"].append("ios")
                for owner, name, denied in (
                    ("Test", "Repo", True),
                    ("other", "repo", False),
                    ("test", "elsewhere", False),
                ):
                    row = fixture(multi)
                    row["references"] = [
                        dict(
                            number=1,
                            repository=dict(owner=dict(login=owner), name=name),
                        )
                    ]
                    path.write_text(json.dumps(row))
                    execute(item, denied=denied)
                path.write_text(saved)
            if item["action"] == "merge":
                path.write_text(
                    json.dumps(dict(json.loads(path.read_text()), state="closed"))
                )
                assert cli("next", "1") == ["merge"]
            execute(item)
            if item["action"] == "ready":
                mixed = subprocess.run(
                    [root / "devloop", "--repo", "test/repo", "scan"],
                    cwd=home,
                    env=env,
                    text=True,
                    capture_output=True,
                    check=True,
                )
                assert [row["number"] for row in json.loads(mixed.stdout)] == [1]
                assert json.loads(mixed.stderr) == {
                    "number": 2,
                    "error": "GitHub request failed",
                }
        snapshot = home / "snapshot.json"
        snapshot.write_text(json.dumps([json.loads(path.read_text())]))
        report = cli("status", "1")
        summary = cli("summary", "1")
        assert (
            summary["phase"] == "merged"
            and "state" not in summary
            and summary["actions"] == []
        )
        assert len(cli("metrics", "1")["gates"]) == 4
        confirmed = cli("request", "1", "input", "--wait")
        assert confirmed["metrics"]["merge"][-1]["end"] == "merge"
        assert confirmed["status"] == "confirmed" and confirmed["revision"] == len(
            history
        )
        (home / "failed").touch()
        failed = subprocess.run(
            [
                root / "devloop",
                "--repo",
                "test/repo",
                "request",
                "1",
                "input",
                "--wait",
            ],
            cwd=home,
            env=env,
            capture_output=True,
        )
        assert failed.returncode == 1 and b"confirmed" not in failed.stdout
        assert report["state"]["closed"] and report["state"]["phase"] == "merged"
        # A writer can append a comment between the issue and comments GETs.
        race = home / "race"
        race.write_text("1")
        assert cli("status", "1") == report
        race.write_text("3")
        unstable = subprocess.run(
            [root / "devloop", "--repo", "test/repo", "status", "1"],
            cwd=home,
            env=env,
            capture_output=True,
            text=True,
        )
        assert unstable.returncode == 1
        assert json.loads(unstable.stdout)["error"] == "issue changed during read"
        assert race.read_text() == "1"
        assert json.loads(path.read_text()) == json.loads(snapshot.read_text())[0]
        timings = []
        for _ in range(7):
            start = time.monotonic()
            assert cli("--fixture", snapshot, "status", "1") == report
            timings.append(round((time.monotonic() - start) * 1000, 2))
        print(
            json.dumps(
                dict(
                    events=len(history),
                    concurrent_reads=["recovered", "rejected persistent drift"],
                    phase="merged",
                    receipt_mismatch="rejected",
                    milliseconds=timings,
                    median=statistics.median(timings),
                    snapshot_sha256=hashlib.sha256(snapshot.read_bytes()).hexdigest(),
                )
            )
        )


if __name__ == "__main__":
    if Path(sys.argv[0]).name == "gh":
        value = fake(sys.argv[1:])
        print(value if isinstance(value, str) else json.dumps(value))
    else:
        run()
