"""Single writer invoked by the per-issue Actions concurrency group."""

import json
import os
import re
import sys
from urllib.parse import quote

from devloop import HOLDS, MANAGED, MARKER, events_for, gh, inspect, labels, read_issue
from lifecycle import replay, require, transition


def project(issue, write):
    report = inspect(issue)
    drift = report["drift"]
    if drift["add"]:
        write("POST", "/labels", labels=drift["add"])
    for name in drift["remove"]:
        write("DELETE", "/labels/" + quote(name, safe=""))
    if drift["closure"]:
        require(report["state"]["closed"], "manual closure requires reconciliation")
        write("PATCH", "", state="closed")


def process(issue, request, actor, write):
    require(MANAGED in labels(issue), "issue not enrolled")
    require(not labels(issue) & HOLDS, "explicit hold")
    history = events_for(issue)
    state = replay(history)
    if request["action"] == "reconcile":
        require(request["revision"] == state["revision"], "stale reconciliation")
        project(issue, write)
        return
    require(
        set(request) == {"v", "id", "revision", "action", "data"},
        "unexpected request fields",
    )
    event = dict(request, issue=issue["number"], actor=actor)
    previous = next((e for e in history if e["id"] == event["id"]), None)
    if previous is not None:
        require(previous == event, "conflicting request")
        project(issue, write)
        return
    require(issue["state"] == "open", "issue is closed")
    require(
        request["action"]
        in {"create", "plan", "ready", "block", "unblock", "claim", "cancel"},
        "action requires additional evidence",
    )
    result = transition(history, event)
    payload = (
        json.dumps(event, sort_keys=True, ensure_ascii=True)
        .replace("<", "\\u003c")
        .replace(">", "\\u003e")
        .replace("-", "\\u002d")
    )
    body = f"@{actor} · {event['action']} · {state['phase'] or 'new'} → {result['phase']} · revision {result['revision']}\n\n{MARKER}{payload} -->"
    comment = write("POST", "/comments", body=body)
    issue["history"].append(comment)
    require(inspect(issue)["state"] == result, "unconfirmed comment")
    project(issue, write)


def main():
    repo = os.environ["GITHUB_REPOSITORY"]
    actor = os.environ["GITHUB_ACTOR"]
    number = os.environ["ISSUE"]
    require(re.fullmatch("[1-9][0-9]*", number), "invalid issue")
    path = f"repos/{repo}"
    permission = json.loads(gh("api", f"{path}/collaborators/{actor}/permission"))
    require(
        permission["permission"] in {"admin", "write", "maintain"}
        and permission["user"]["type"] == "User",
        "unauthorized actor",
    )

    def write(method, suffix, **fields):
        args = ["api", "-X", method, f"{path}/issues/{number}{suffix}"]
        for key, value in fields.items():
            if isinstance(value, list):
                for item in value:
                    args.extend(["-f", key + "[]=" + item])
            else:
                args.extend(["-f", key + "=" + value])
        return json.loads(gh(*args) or "null")

    process(
        read_issue(repo, int(number)), json.loads(os.environ["REQUEST"]), actor, write
    )


if __name__ == "__main__":
    try:
        main()
    except Exception:
        sys.exit("Transition failed. Inspect confirmed history before retrying.")
