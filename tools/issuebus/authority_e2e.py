"""Exercise the writer through a serialized, failure-injecting issue service."""

from concurrent.futures import ThreadPoolExecutor
from copy import deepcopy
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from threading import Lock
from datetime import datetime, timezone, timedelta
from urllib.parse import unquote
from unittest.mock import patch

from authority import process
from devloop import events_for, inspect, labels, read_issue
from devloop_e2e import evidence
from recovery_e2e import fixture


def batches(home):
    # Reuse the workflow service, with per-blob receipts and mid-batch failures.
    gh = home / "gh"
    gh.write_text(
        """#!/usr/bin/env python3
import base64, json, os, sys
from pathlib import Path
from workflow_e2e import fake

args = sys.argv[1:]
failure = os.environ["FAIL"]
if "/git/blobs/" in args[-1]:
    blob = args[-1].split("/")[-1]
    raw = Path(blob).read_bytes()
    if failure == blob:
        raw += b" "
    value = dict(content=base64.b64encode(raw).decode())
elif "/events?" in args[-1] and failure.startswith("opt-"):
    event = dict(event="labeled",label=dict(name="devloop-dispatch"),
                 actor=dict(login="maintainer",id=100,type="Bot" if failure=="opt-bot" else "User"))
    value = [[event],[dict(event,event="unlabeled")]] if failure=="opt-removed" else [[event]]
elif "/collaborators/maintainer/" in args[-1]:
    value = dict(permission="read" if failure=="opt-read" else "write" if failure in ("opt-maintain","opt-write") else "admin",
                 role_name="maintain" if failure=="opt-maintain" else "",
                 user=dict(type="User",id=101 if failure=="opt-mismatch" else 100))
elif failure == "permission" and "/collaborators/" in args[-1]:
    count = len(json.loads(Path("issue.json").read_text())["history"])
    value = dict(permission="read" if count else "write", user=dict(type="User"))
elif failure == "linked" and "pulls?state=open" in args[-1]:
    value = [[dict(number=23,title="",body="Fixes https://github.com/test/repo/issues/1",
                   head=dict(ref="branch"),updated_at="2026-12-16T01:00:00Z")]]
elif failure == "projection" and "labels[]=status:ready" in args:
    sys.exit(1)
else:
    value = fake(args)
print(json.dumps(value))
"""
    )
    gh.chmod(0o700)
    root = Path(__file__).resolve().parent
    path = home / "issue.json"
    path.write_text(json.dumps(fixture([])))

    def dispatch(batch, count, fail="", ok=True):
        result = subprocess.run(
            [sys.executable, "-B", root / "authority.py"],
            cwd=home,
            env=dict(
                PATH=str(home) + os.pathsep + os.environ["PATH"],
                PYTHONPATH=str(root),
                PYTHONDONTWRITEBYTECODE="1",
                GITHUB_ACTOR="worker",
                GITHUB_REPOSITORY="test/repo",
                ISSUE="1",
                REQUEST=json.dumps(batch),
                FAIL=fail,
            ),
            capture_output=True,
        )
        assert result.returncode == int(not ok), result.stderr
        issue = json.loads(path.read_text())
        assert len(events_for(issue)) == count
        return issue

    def request(i, action, **data):
        return dict(v=1, id=str(i), revision=i, action=action, data=data)

    create = request(0, "create", required=["app"], channels=[])
    start = dict(
        action="batch", requests=[create, request(1, "ready"), request(2, "claim")]
    )
    for extra in (
        dict(channels=["store"]),
        dict(required=["app", "web"]),
        dict(dependencies=[2]),
        dict(independent=True),
    ):
        invalid = deepcopy(start)
        invalid["requests"][0]["data"].update(extra)
        dispatch(invalid, 0, ok=False)
    dispatch(dict(start, actor="admin"), 0, ok=False)
    dispatch(dict(start, requests=start["requests"][:2]), 0, ok=False)
    dispatch(
        dict(start, requests=[create, request(1, "ready"), request(2, "cancel")]),
        0,
        ok=False,
    )
    for invalid_claim in (
        dict(request(2, "claim"), actor="admin"),
        request(3, "claim"),
        dict(request(2, "claim"), id=""),
    ):
        dispatch(
            dict(start, requests=[*start["requests"][:2], invalid_claim]), 0, ok=False
        )
    dispatch(
        request(0, "create", required=["app"], channels=[], capabilities=["darwin"]), 1
    )
    dispatch(request(1, "block", reason="environment", recovery="capabilities"), 2)
    dispatch(request(2, "unblock", reason="environment", automatic=True), 2, ok=False)
    recovered = dispatch(
        request(
            2, "unblock", reason="environment", automatic=True, capabilities=["darwin"]
        ),
        3,
    )
    assert labels(recovered) == {"bug", "devloop", "status:triage"}
    dispatch(request(3, "block", reason="decision"), 4)
    dispatch(request(4, "unblock", reason="decision", automatic=True), 4, ok=False)
    backlog = dict(fixture([]), created_at="2026-12-15T16:49:24Z")
    path.write_text(json.dumps(backlog))
    dispatch(start, 0, ok=False)
    backlog["labels"] = [dict(name="devloop-dispatch")]
    path.write_text(json.dumps(backlog))
    for failure in ("opt-write", "opt-read", "opt-bot", "opt-mismatch", "opt-removed"):
        dispatch(start, 0, failure, False)
    dispatch(start, 3, "opt-approved")
    path.write_text(json.dumps(backlog))
    dispatch(start, 3, "opt-maintain")
    path.write_text(json.dumps(dict(fixture([]), labels=[dict(name="bug")])))
    dispatch(start, 0, "linked", False)
    dispatch(start, 1, "permission", False)
    partial = dispatch(start, 2, "projection", False)
    assert inspect(partial)["drift"]["add"] == ["status:ready"]
    claimed = dispatch(start, 3)
    assert labels(claimed) == {"bug", "devloop", "status:in-progress"}
    assert dispatch(start, 3) == claimed

    head, base = "1" * 40, "a" * 40
    finish = dict(action="batch", requests=[])
    for gate, action in enumerate(("check", "verify", "approve"), 2):
        obs = dict(evidence(head), base=base, blob=str(gate) * 40)
        raw = json.dumps(dict(obs, issue=1, gate=gate)).encode()
        (home / obs["blob"]).write_bytes(raw)
        obs["sha256"] = hashlib.sha256(raw).hexdigest()
        item = request(gate + 1, action, generation=1, evidence=obs)
        if gate == 2:
            item["data"].update(pr=1, head=head, base=base, outcome="app")
        finish["requests"].append(item)

    conflict = deepcopy(start)
    conflict["requests"][0]["data"]["required"] = ["different"]
    dispatch(conflict, 3, ok=False)
    history = events_for(claimed)
    history[0]["data"]["independent"] = True
    restricted = dict(fixture(history), labels=claimed["labels"])
    path.write_text(json.dumps(restricted))
    dispatch(finish, 3, ok=False)
    path.write_text(json.dumps(claimed))
    dispatch(finish, 4, "3" * 40, False)
    verified = dispatch(finish, 6)
    assert dispatch(finish, 6) == verified
    assert inspect(verified)["state"]["phase"] == "verified"
    assert labels(verified) == {"bug", "devloop", "status:verified"}

    path.write_text(json.dumps(fixture([])))
    dispatch(start, 3)
    dispatch(finish, 6)


def main():
    with tempfile.TemporaryDirectory() as tmp:
        batches(Path(tmp))
    issue = fixture([])
    lock = Lock()
    events = []
    interrupt = None
    during_delete = None

    def write(method, path, **data):
        if path == "/comments":
            comment = dict(
                user=dict(login="uniclipboard-devloop[bot]", id=369410763, type="Bot"),
                performed_via_github_app=dict(id=6231015),
                created_at="t",
                updated_at="t",
                **data,
            )
            issue["history"].append(comment)
            return comment
        if path == "/labels":
            if fail:
                raise InterruptedError
            issue["labels"].extend(dict(name=n) for n in data["labels"])
            for name in data["labels"]:
                events.append(
                    dict(
                        id=len(events) + 1,
                        event="labeled",
                        label=dict(name=name),
                        actor=dict(id=369410763),
                        performed_via_github_app=None,
                    )
                )
        elif method == "DELETE":
            name = unquote(path.split("/")[-1])
            if name == interrupt:
                raise InterruptedError
            if name == during_delete:
                events.extend(
                    [
                        dict(human, event="unlabeled", id=99),
                        human,
                        dict(latest, id=101, event="unlabeled"),
                    ]
                )
            issue["labels"].remove(dict(name=name))
        elif method == "PATCH":
            issue.update(data)
        else:
            raise AssertionError(path)

    now = datetime(2026, 12, 15, tzinfo=timezone.utc)

    def send(actor, action, revision, repo=None, **data):
        with lock:
            process(
                read_issue(repo, 1) if repo else deepcopy(issue),
                dict(
                    v=1,
                    id=actor + str(revision),
                    revision=revision,
                    action=action,
                    data=data,
                ),
                actor,
                write,
                now,
                repo,
            )

    fail = False
    legacy = dict(
        user=dict(login="worker"),
        body='<!-- unic-bus: {"state":"claimed","owner":"worker"} -->',
    )
    repo = "example/project"

    def legacy_api(*args):
        if "pulls?state=open" in args[-1]:
            return "[[]]"
        path = f"repos/{repo}/issues/1"
        if args == ("api", path):
            return json.dumps(dict(issue, comments=len(issue["history"])))
        if args == ("api", "--paginate", "--slurp", path + "/comments?per_page=100"):
            return json.dumps([issue["history"]])
        for login, permission in (("reader", "read"), ("worker", "write")):
            if args == ("api", f"repos/{repo}/collaborators/{login}/permission"):
                return json.dumps(dict(permission=permission))
        raise AssertionError(args)

    with patch("devloop.gh", legacy_api), patch("authority.gh", legacy_api):
        for field, entry in (
            ("history", legacy),
            ("labels", dict(name="status:in-progress")),
        ):
            issue[field].append(entry)
            try:
                send("lead", "create", 0, repo, required=["app"], channels=[])
            except ValueError as err:
                assert "legacy" in str(err)
            else:
                raise AssertionError("enrolled a legacy issue")
            issue[field].pop()

        issue["history"].append(dict(legacy, user=dict(login="reader")))
        send("lead", "create", 0, repo, required=["app"], channels=[])
        send("lead", "ready", 1, repo)
        issue["history"].append(legacy)
        try:
            send("new", "claim", 2, repo)
        except ValueError as err:
            assert "legacy ownership" in str(err)
        else:
            raise AssertionError("ignored a legacy claim")
        issue["history"].pop()
        send("new", "claim", 2, repo)
        assert inspect(issue)["state"]["owner"] == "new"

    issue = fixture([])
    events.clear()
    send("lead", "create", 0, required=["app"], channels=[], capabilities=["go"])
    send("lead", "ready", 1)
    manual = dict(name="blocked:decision")
    issue["labels"].append(manual)
    assert not inspect(issue)["actions"] and not inspect(issue)["drift"]["remove"]
    try:
        send("early", "claim", 2)
    except ValueError as err:
        assert "hold" in str(err)
    else:
        raise AssertionError
    issue["labels"].remove(manual)
    try:
        send("missing", "claim", 2)
    except ValueError as err:
        assert "capability" in str(err)
    else:
        raise AssertionError("claimed without required tools")
    fail = True

    def claim(actor):
        try:
            send(actor, "claim", 2, capabilities=["go"])
        except InterruptedError:
            return actor
        except ValueError as err:
            assert "stale" in str(err)
            return None
        raise AssertionError

    with ThreadPoolExecutor(2) as pool:
        (winner,) = [a for a in pool.map(claim, ["one", "two"]) if a]
    assert inspect(issue)["drift"]["add"] == ["status:in-progress"]
    fail = False
    send(winner, "claim", 2, capabilities=["go"])
    send(winner, "claim", 2, capabilities=["go"])
    assert len(issue["history"]) == 3 and inspect(issue)["state"]["owner"] == winner
    assert labels(issue) == {"devloop", "bug", "status:in-progress"}
    send(winner, "renew", 3, generation=1)
    now += timedelta(minutes=30)
    issue["prs"] = [dict(number=2, body="Refs #1", updatedAt=now.isoformat())]
    try:
        send("lead", "warn", 4, generation=1)
    except ValueError as err:
        assert "active PR" in str(err)
    else:
        raise AssertionError("missed linked PR before Gate 2")
    now += timedelta(minutes=31)
    send("lead", "warn", 4, generation=1)
    now += timedelta(minutes=15)
    send("new", "takeover", 5, generation=1, capabilities=["go"])
    try:
        send(winner, "renew", 6, generation=1)
    except ValueError as err:
        assert "stale generation" in str(err)
    else:
        raise AssertionError("accepted stale owner")
    assert inspect(issue)["state"]["generation"] == 2
    report = inspect(issue)

    repo = "example/project"
    path = f"repos/{repo}/issues/1"
    reads = 0
    replacement = None

    def api(*args):
        nonlocal reads
        if args == ("api", path):
            return json.dumps(dict(issue, comments=len(issue["history"])))
        if args == ("api", "--paginate", "--slurp", path + "/comments?per_page=100"):
            return json.dumps([issue["history"]])
        assert args == ("api", "--paginate", "--slurp", path + "/events?per_page=100")
        reads += 1
        if replacement and reads == 2:
            events.append(replacement)
        return json.dumps([events[:1], events[1:]])

    with patch("devloop.gh", api):
        send("lead", "block", 6, repo, reason="decision")
        assert reads == 0
        blocked = deepcopy(issue)
        original = events[-1]
        for action in ("unblock", "cancel"):
            issue = deepcopy(blocked)
            events = [original]
            data = dict(reason="decision") if action == "unblock" else {}
            revision = 7
            if action == "cancel":
                send("lead", "block", revision, repo, reason="device")
                events[-1]["performed_via_github_app"] = dict(id=6231015)
                revision += 1
            interrupt = "blocked:device" if action == "cancel" else "blocked:decision"
            try:
                send("lead", action, revision, repo, **data)
            except InterruptedError:
                pass
            else:
                raise AssertionError("missing blocker deletion")
            assert len(issue["history"]) == revision + 1 and interrupt in labels(issue)
            if action == "cancel":
                assert "blocked:decision" not in labels(issue)
            name, interrupt = interrupt, None
            stale = deepcopy(issue)
            recorded = events[:]
            for retry in (True, False):
                issue = deepcopy(stale)
                reads = 0
                if retry:
                    send("lead", action, revision, repo, **data)
                else:
                    send("lead", "reconcile", revision + 1, repo)
                assert reads == 3 and name not in labels(issue)
                assert len(issue["history"]) == revision + 1
                assert issue["state"] == ("closed" if action == "cancel" else "open")

            latest = next(e for e in reversed(recorded) if e["label"]["name"] == name)
            human = dict(latest, id=100, actor=dict(id=42))
            for fail_restore in (False, True):
                issue = deepcopy(stale)
                events = recorded[:]
                during_delete = name
                fail = fail_restore
                try:
                    send("lead", "reconcile", revision + 1, repo)
                except (InterruptedError, ValueError):
                    pass
                else:
                    raise AssertionError("lost manual hold during deletion")
                fail = False
                during_delete = None
                assert name in inspect(read_issue(repo, 1))["holds"]
                try:
                    send("lead", "reconcile", revision + 1, repo)
                except ValueError as err:
                    assert "hold" in str(err)
                else:
                    raise AssertionError("removed restored hold")
                assert name in labels(issue) and issue["state"] == "open"
                assert name in inspect(read_issue(repo, 1))["holds"]
                events.append(dict(human, event="unlabeled", id=102))
                issue["labels"].remove(dict(name=name))
                assert not inspect(read_issue(repo, 1))["holds"]
            for change, replacement in (
                (human, None),
                (dict(latest, actor=None), None),
                (dict(latest, id=None), None),
                (dict(latest, event="unlabeled"), None),
                (dict(latest, performed_via_github_app=dict(id=42)), None),
                (None, human),
                (None, dict(latest, id=101)),
            ):
                issue = deepcopy(stale)
                events = recorded + [change] if change else recorded[:]
                reads = 0
                try:
                    send("lead", "reconcile", revision + 1, repo)
                except ValueError as err:
                    assert "hold" in str(err)
                else:
                    raise AssertionError("ignored a replacement or unknown hold")
                assert name in labels(issue) and issue["state"] == "open"
            replacement = None
    print(json.dumps(report, sort_keys=True))


if __name__ == "__main__":
    main()
