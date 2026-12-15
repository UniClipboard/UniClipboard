"""Exercise the writer through a serialized, failure-injecting issue service."""

from concurrent.futures import ThreadPoolExecutor
from copy import deepcopy
import json
from threading import Lock
from datetime import datetime, timezone, timedelta
from urllib.parse import unquote

from authority import process
from devloop import inspect, labels
from recovery_e2e import fixture


def main():
    issue = fixture([])
    lock = Lock()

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
        elif method == "DELETE":
            issue["labels"].remove(dict(name=unquote(path.split("/")[-1])))
        else:
            raise AssertionError(path)

    now = datetime(2026, 12, 15, tzinfo=timezone.utc)

    def send(actor, action, revision, **data):
        with lock:
            process(
                deepcopy(issue),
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
            )

    fail = False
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
    print(json.dumps(inspect(issue), sort_keys=True))


if __name__ == "__main__":
    main()
