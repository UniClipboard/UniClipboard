"""Replay the public discovery CLI from mixed open and closed issue snapshots."""

import json
import subprocess
import tempfile
from pathlib import Path

from recovery_e2e import fixture


def row(n, *actions, labels=(), **kwargs):
    records = [
        dict(
            v=1,
            id=str(i),
            actor="fixture",
            revision=i,
            action=a,
            data=data,
            at="2026-12-16T01:00:00Z",
        )
        for i, (a, data) in enumerate(actions)
    ]
    issue = fixture(records, n)
    issue.update(kwargs)
    issue["labels"].extend(dict(name=name) for name in labels)
    return issue


def main():
    new = row(1)
    new["labels"] = []
    create = ("create", dict(required=["fix"], channels=[]))
    blocked = row(
        8,
        ("create", dict(required=["fix"], channels=[], dependencies=[7])),
        ("block", dict(reason="dependency")),
    )
    issues = [
        new,
        row(2, labels=["status:triage"]),
        row(3, create),
        row(4, created_at="2026-12-15T16:49:24Z"),
        row(5, labels=["blocked:decision"]),
        row(6, assignees=[{"login": "user"}]),
        row(7, create),
        blocked,
        row(9, create, ("block", dict(reason="decision"))),
        row(10, create, ("block", dict(reason="environment", recovery="capabilities"))),
        row(
            11,
            ("create", dict(required=["fix"], channels=[], capabilities=["git"])),
            ("block", dict(reason="environment", recovery="capabilities")),
        ),
        row(12, create, ("block", dict(reason="device", recovery_issue=7))),
        row(13, create, ("block", dict(reason="external"))),
        row(
            15,
            prs=[
                dict(
                    number=24,
                    title="",
                    body="Fixes https://github.com/test/repo/issues/15",
                    headRefName="branch",
                )
            ],
        ),
        row(
            16,
            prs=[
                dict(
                    number=25,
                    title="",
                    body="Fixes https://github.com/another/repo/issues/16",
                    headRefName="branch",
                )
            ],
        ),
        row(14, prs=[dict(number=24, title="Refs #14", body="", headRefName="branch")]),
    ]
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder) / "snapshot.json"

        def scan():
            path.write_text(json.dumps(issues))
            out = subprocess.check_output(
                ["./devloop", "--repo", "test/repo", "--fixture", str(path), "scan"]
            )
            return {str(r["number"]): r["actions"][0] for r in json.loads(out)}

        before = scan()
        assert before == {
            "1": "create",
            "16": "create",
            "2": "create",
            "3": "triage",
            "7": "triage",
            "11": "unblock",
        }, before
        # A closed GitHub issue without confirmed successful delivery does not suffice.
        issues[6]["state"] = "closed"
        assert "8" not in scan()
        events = json.loads(
            subprocess.check_output(["python3", "-B", "tools/issuebus/devloop_e2e.py"])
        )
        issues[6] = dict(fixture(events["release"], 7), state="closed")
        assert "12" not in scan()
        events["release"][-1]["at"] = "2026-12-17T01:00:00Z"
        issues[6] = dict(fixture(events["release"], 7), state="closed")
        after = scan()
        assert after.get("8") == after.get("12") == "unblock", after
        assert "13" not in after
        print(
            json.dumps(
                dict(discovery=before, closed_without_delivery="held", recovered=after)
            )
        )


if __name__ == "__main__":
    main()
