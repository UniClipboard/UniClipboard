"""Single writer invoked by the per-issue Actions concurrency group."""

import json
import hashlib
import base64
import os
import re
import sys
from urllib.parse import quote

from devloop import (
    holds_for,
    MANAGED,
    MARKER,
    dependencies,
    events_for,
    gh,
    inspect,
    labels,
    merge_recovery,
    read_issue,
)
from delivery import validate_pr, publication
from issuebus import utc_now, format_rfc3339, parse_rfc3339, has_recent_pr_activity
from lifecycle import GATES, sha, replay, require, transition


def verify_blob(repo, evidence):
    sha(evidence["blob"])
    blob = json.loads(gh("api", f"repos/{repo}/git/blobs/{evidence['blob']}"))
    require(
        hashlib.sha256(base64.b64decode(blob["content"])).hexdigest()
        == evidence["sha256"],
        "receipt mismatch",
    )
    return base64.b64decode(blob["content"])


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


def process(issue, request, actor, write, now=None, repo=None):
    require(MANAGED in labels(issue), "issue not enrolled")
    history = events_for(issue)
    state = replay(history)
    require(not holds_for(labels(issue), state), "explicit hold")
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
        require(previous == dict(event, at=previous["at"]), "conflicting request")
        project(issue, write)
        return
    require(
        issue["state"] == "open"
        or (request["action"] == "merge" and merge_recovery(issue, state)),
        "issue is closed",
    )
    require(
        request["action"]
        in {
            "create",
            "plan",
            "ready",
            "block",
            "unblock",
            "claim",
            "handoff",
            "resume",
            "cancel",
            "warn",
            "renew",
            "takeover",
            "check",
            "verify",
            "repair",
            "evidence",
            "approve",
            "merge",
            "requeue",
            "publish",
            "release",
        },
        "action requires additional evidence",
    )
    event["at"] = format_rfc3339(now or utc_now())
    if request["action"] in {"warn", "takeover"} and state.get("candidate"):
        require(
            not has_recent_pr_activity(issue["prs"], parse_rfc3339(state["activity"])),
            "active PR",
        )
    result = transition(history, event)
    action = event["action"]
    if action in ("create", "claim", "resume", "merge", "release"):
        pending = dependencies(
            issue["number"], result["dependencies"], lambda n: read_issue(repo, n)
        )
        require(action == "create" or not pending, "pending dependency")
    if action in {"check", "verify", "approve", "merge", "requeue"}:
        candidate = (
            result["candidate"]
            if action in {"check", "approve"}
            else state["candidate"]
        )
        pr = validate_pr(repo, issue["number"], candidate, action, event["data"])
        if action != "requeue" and (result["channels"] or len(result["required"]) > 1):
            require(
                all(
                    item["number"] != issue["number"]
                    for item in pr["closingIssuesReferences"]
                ),
                "premature closing reference",
            )
    if action in ("handoff", "resume"):
        checkpoint = result["checkpoint" if action == "handoff" else "resumed"]
        for kind, key in (("commits", "head"), ("git/blobs", "blob")):
            obj = json.loads(gh("api", f"repos/{repo}/{kind}/{checkpoint[key]}"))
            require(obj["sha"] == checkpoint[key], "unavailable checkpoint")
    if action in ("publish", "release"):
        entries = (
            [event["data"]] if action == "publish" else result["published"].values()
        )
        for entry in entries:
            publication(repo, result, entry)
            if action == "release":
                verify_blob(repo, entry["evidence"])
    if "evidence" in event["data"]:
        evidence = event["data"]["evidence"]
        contents = verify_blob(repo, evidence)
        receipt = json.loads(contents)
        if action in GATES or action == "evidence":
            gate = GATES.get(action, event["data"].get("gate"))
            require(
                receipt["issue"] == issue["number"]
                and receipt["gate"] == gate
                and all(
                    receipt[key] == evidence[key]
                    for key in (
                        "head",
                        "result",
                        "time",
                        "environment",
                        "execution",
                        "harness",
                    )
                ),
                "gate receipt mismatch",
            )
        if action in ("release", "publish"):
            keys = (
                ["product", "platform", "channel", "source", "version", "provider"]
                if action == "publish"
                else ["versions"]
            )
            require(
                receipt["action"] == action
                and receipt["result"] == "passed"
                and receipt["issue"] == issue["number"]
                and all(receipt[key] == event["data"][key] for key in keys),
                "receipt scope mismatch",
            )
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
    if action == "unblock":
        name = "blocked:" + event["data"]["reason"]
        if name in labels(issue):
            write("DELETE", "/labels/" + quote(name, safe=""))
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

    issue = read_issue(repo, int(number))
    request = json.loads(os.environ["REQUEST"])
    if request["action"] in {"publish", "release", "cancel"}:
        require(permission["permission"] == "admin", "maintainer confirmation required")
    if request["action"] in {"warn", "takeover"}:
        candidate = replay(events_for(issue)).get("candidate")
        if candidate:
            pr = json.loads(gh("api", f"{path}/pulls/{candidate['pr']}"))
            issue["prs"] = (
                [dict(updatedAt=pr["updated_at"])] if pr["state"] == "open" else []
            )
    process(issue, request, actor, write, repo=repo)


if __name__ == "__main__":
    try:
        main()
    except Exception:
        sys.exit("Transition failed. Inspect confirmed history before retrying.")
