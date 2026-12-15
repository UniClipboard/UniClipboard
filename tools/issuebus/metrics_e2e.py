"""Replay synthetic confirmed comments and local rollouts without real sessions."""

import json
import os
from pathlib import Path
from tempfile import TemporaryDirectory

from devloop import events_for
from devloop_e2e import evidence
from lifecycle import replay
from recovery_e2e import fixture


def at(second):
    return f"2026-12-15T00:00:{second:02d}Z"


def history(actions):
    return events_for(
        fixture(
            [
                dict(action=action, at=at(i), data={}, actor="private", id=str(i))
                for i, action in enumerate(actions.split())
            ]
        )
    )


def count(second, total, kind="event_msg"):
    return json.dumps(
        dict(
            type=kind,
            timestamp=at(second),
            payload=dict(
                type="token_count",
                info=dict(total_token_usage=dict(total_tokens=total)),
            ),
        )
    )


def main():
    with TemporaryDirectory() as folder:
        thread = "01912345-6789-7000-8000-0123456789ab"
        os.environ.update(CODEX_HOME=folder, CODEX_THREAD_ID=thread)
        from metrics import report

        day = Path(folder) / "sessions/2026/12/15"
        day.mkdir(parents=True)
        current = day / f"rollout-2026-12-15T00-00-00-{thread}.jsonl"
        current.write_text(
            "\n".join(
                [
                    count(0, 100),
                    count(1, 110),
                    count(2, 130),
                    count(2, 130),
                    count(3, 999, "response_item"),
                    '{"type":"event_msg","payload":{"type":"private"}}',
                    count(4, 150),
                    count(5, 155),
                    count(2, 130),
                    count(6, 3),
                    count(7, 10),
                    count(8, 10),
                    count(9, 14),
                    '{"incomplete":',
                ]
            )
        )
        child = day / f"rollout-other-{thread[:-1]}c.jsonl"
        child.write_text(count(1, 900) + "\n" + count(2, 907))
        events = history(
            "create plan ready claim check repair check verify approve merge"
        )
        result = report(events, [])
        assert result == dict(
            gates=[
                dict(gate=1, seconds=1, tokens=20, end="ready"),
                dict(gate=2, seconds=1, tokens=20, end="check"),
                dict(gate=3, seconds=1, tokens=5, end="repair"),
                dict(gate=2, seconds=1, tokens=3, end="check"),
                dict(gate=3, seconds=1, tokens=7, end="verify"),
                dict(gate=4, seconds=1, tokens=0, end="approve"),
            ],
            merge=[dict(seconds=1, tokens=4, end="merge")],
        )
        combined = report(events, [current, child, current])
        assert combined["gates"][0]["tokens"] == 27
        assert report(events, [child])["gates"][0]["tokens"] == 7
        assert report(events, [child])["gates"][1]["tokens"] is None
        assert report(history("create ready"), [child])["gates"][0]["tokens"] is None
        assert report(events, [day / "missing"])["merge"][0]["tokens"] is None
        os.environ["CODEX_THREAD_ID"] = "*"
        assert all(row["tokens"] is None for row in report(events)["gates"])
        del os.environ["CODEX_THREAD_ID"]
        other = history("create ready claim handoff resume takeover check requeue")
        rows = report(other)["gates"]
        assert [(r["gate"], r["end"]) for r in rows] == [
            (1, "ready"),
            (2, "handoff"),
            (2, "takeover"),
            (2, "check"),
            (3, "requeue"),
        ]
        assert all(r["seconds"] == 1 and r["tokens"] is None for r in rows)
        assert report(history("create ready claim"))["gates"][-1]["end"] is None

        reassigned = report(
            history(
                "create ready claim check takeover verify takeover approve takeover merge"
            )
        )
        assert [row["gate"] for row in reassigned["gates"]] == [1, 2, 3, 3, 4, 4]
        assert [row["end"] for row in reassigned["merge"]] == ["takeover", "merge"]
        attempts = history(
            "create ready claim evidence check evidence evidence verify evidence approve merge"
        )
        head, base = "b" * 40, "a" * 40
        for i, event in enumerate(attempts):
            event.update(v=1, revision=i)
            event["data"] = dict(generation=1, evidence=dict(evidence(head), base=base))
        attempts[0]["data"] = dict(required=["app"], channels=[])
        attempts[4]["data"].update(pr=1, outcome="app", head=head, base=base)
        attempts[-1]["data"]["commit"] = head
        for i, gate in ((3, 2), (5, 3), (6, 3), (8, 4)):
            attempts[i]["data"]["gate"] = gate
            attempts[i]["data"]["evidence"]["result"] = "failed"
        assert replay(attempts)["closed"]
        child.write_text("\n".join(count(i, i * 10) for i in range(len(attempts))))
        rows = report(attempts, [child])["gates"]
        assert [(r["gate"], r["end"]) for r in rows] == [
            (1, "ready"),
            (2, "failed"),
            (2, "check"),
            (3, "failed"),
            (3, "failed"),
            (3, "verify"),
            (4, "failed"),
            (4, "approve"),
        ], rows
        assert all(r["seconds"] == 1 and r["tokens"] == 10 for r in rows)
        assert report(attempts[:4], [child])["gates"] == rows[:2]
        attempts[5]["data"]["evidence"]["result"] = "running"
        attempts[7].update(action="repair", data=dict(generation=1, problem="test"))
        attempts[8].update(action="cancel", data={})
        assert replay(attempts[:9])["phase"] == "cancelled"
        retry = report(attempts[:9], [child])["gates"]
        assert retry[3:] == [
            dict(gate=3, seconds=2, tokens=20, end="failed"),
            dict(gate=2, seconds=1, tokens=10, end="cancel"),
        ]
        print(json.dumps(result, separators=(",", ":")))


if __name__ == "__main__":
    main()
