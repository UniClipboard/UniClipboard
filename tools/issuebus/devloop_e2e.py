"""Replay complete, synthetic issue histories. No GitHub writes."""

import json
from lifecycle import replay, transition


def main():
    events = []
    rejected = []

    def send(action, deny=False, **data):
        before = replay(events)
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
        send("ready")

    def deliver(pr):
        before_claim = send("claim")
        send(
            "check",
            outcome="ios" if pr == 3 else "desktop",
            pr=pr,
            generation=before_claim["generation"],
            head=str(pr) * 40,
            base="a" * 40,
        )
        send("verify")
        send("approve")
        return send("merge", commit="b" * 40)

    start([])
    assert deliver(1)["closed"]
    small = events.copy()
    events.clear()
    start(["desktop/stable", "ios/stable"])
    assert deliver(2)["phase"] == "ready"
    send("release", deny=True)
    assert not deliver(3)["closed"]
    send("publish", channel="desktop/stable", version="2.0")
    send("release", deny=True)
    send("publish", channel="ios/stable", version="2.0")
    assert send("release")["closed"]
    print(
        json.dumps(
            {"merge": small, "release": events, "rejections": rejected},
            sort_keys=True,
            indent=2,
        )
    )


if __name__ == "__main__":
    main()
