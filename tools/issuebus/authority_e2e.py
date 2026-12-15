"""Exercise the writer through a serialized, failure-injecting issue service."""

from concurrent.futures import ThreadPoolExecutor
from copy import deepcopy
import json
from threading import Lock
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
                user=dict(login="github-actions[bot]"),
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
            )

    fail = False
    send("lead", "create", 0, required=["app"], channels=[])
    send("lead", "ready", 1)
    fail = True

    def claim(actor):
        try:
            send(actor, "claim", 2)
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
    send(winner, "claim", 2)
    send(winner, "claim", 2)
    assert len(issue["history"]) == 3 and inspect(issue)["state"]["owner"] == winner
    assert labels(issue) == {"devloop", "bug", "status:in-progress"}
    print(json.dumps(inspect(issue), sort_keys=True))


if __name__ == "__main__":
    main()
