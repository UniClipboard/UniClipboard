"""Replay complete, synthetic issue histories. No GitHub writes."""

import json
from lifecycle import replay, transition


def evidence(head):
    return dict(
        result="passed",
        head=head,
        blob="d" * 40,
        sha256="e" * 64,
        environment="fixture",
        execution="replay",
        harness="test",
        time="2026-12-15T01:00:00Z",
    )


def main():
    events = []
    rejected = []

    def send(action, deny=False, **data):
        before = replay(events)
        if action in ("verify", "approve", "repair", "requeue", "merge"):
            data["generation"] = before.get("generation")
        request = dict(
            v=1,
            id=str(len(events) + 1),
            revision=len(events),
            actor="fixture",
            at="2026-12-15T01:00:00Z",
            action=action,
            data=data,
        )
        try:
            result = transition(events, request)
        except ValueError as err:
            if not deny:
                raise
            rejected.append(str(err))
            assert before == replay(events)
            return
        assert not deny, action
        events.append(request)
        assert transition(events, request) == result == replay(events)
        return result

    def start(channels):
        send(
            "create",
            channels=channels,
            required=["desktop", "ios"] if channels else ["desktop"],
        )
        send("verify", deny=True)
        send("block", reason="device")
        send("block", reason="decision")
        state = send("unblock", reason="device")
        assert state["labels"] == ["status:triage", "blocked:decision"]
        send("ready", deny=True)
        send("unblock", reason="decision")
        if channels:
            send("plan")
        send("ready", plan="test plan", evidence=evidence("a" * 40))

    def deliver(pr):
        before_claim = send("claim")
        send(
            "check",
            evidence=dict(evidence(str(pr) * 40), base="a" * 40),
            outcome="ios" if pr == 3 else "desktop",
            pr=pr,
            generation=before_claim["generation"],
            head=str(pr) * 40,
            base="a" * 40,
        )
        send("verify", deny=True, evidence=evidence("f" * 40))
        send("verify", evidence=evidence(str(pr) * 40))
        send("approve", evidence=evidence(str(pr) * 40))
        return send("merge", commit="b" * 40)

    start([])
    send("claim")
    for attempt in range(3):
        head = str(attempt + 1) * 40
        send(
            "evidence",
            gate=2,
            generation=1,
            evidence=dict(evidence(head), result="failed", base="a" * 40),
        )
        state = send(
            "check",
            outcome="desktop",
            pr=1,
            generation=1,
            head=head,
            base="a" * 40,
            evidence=dict(evidence(head), base="a" * 40),
        )
        assert state["first_failure"]["2"]["head"] == "1" * 40
        state = send("repair", problem="render")
        assert state["observations"]["2"]["result"] == "stale"
    assert state["phase"] == "planning"
    events.clear()
    start([])
    assert deliver(1)["closed"]
    small = events.copy()
    events.clear()
    start(["desktop/stable", "ios/stable"])
    assert deliver(2)["phase"] == "ready"
    send("release", deny=True)
    assert not deliver(3)["closed"]

    def published(platform):
        send(
            "publish",
            channel=platform + "/stable",
            version="2.0",
            product="unic",
            platform=platform,
            source="b" * 40,
            provider="attested",
            evidence=evidence("b" * 40),
        )

    published("desktop")
    send("release", deny=True)
    published("ios")
    assert send(
        "release",
        versions={"desktop/stable": "2.0", "ios/stable": "2.0"},
        evidence=evidence("b" * 40),
    )["closed"]
    print(
        json.dumps(
            {"merge": small, "release": events, "rejections": rejected},
            sort_keys=True,
            indent=2,
        )
    )


if __name__ == "__main__":
    main()
