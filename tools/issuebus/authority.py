"""Single writer invoked by the per-issue Actions concurrency group."""

import json
import hashlib
import base64
import os
import re
import sys
from urllib.parse import quote

from devloop import (
    active_pr,
    enrollable,
    recovery,
    BOT_ID,
    blocker_events,
    open_pulls,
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
from delivery import decision, validate_pr, publication
from shared import linked_prs_for_issue, extract_markers, utc_now, format_rfc3339
from lifecycle import GATES, sha, replay, require, string, transition


REQUEST_FIELDS = {"v", "id", "revision", "action", "data"}


def verify_blob(repo, evidence):
    sha(evidence["blob"])
    blob = json.loads(gh("api", f"repos/{repo}/git/blobs/{evidence['blob']}"))
    require(
        hashlib.sha256(base64.b64decode(blob["content"])).hexdigest()
        == evidence["sha256"],
        "receipt mismatch",
    )
    return base64.b64decode(blob["content"])


def preserve_holds(manual, actual, write):
    missing = sorted(set(manual) - actual)
    if missing:
        write("POST", "/labels", labels=missing)
    require(not manual, "explicit hold")


def project(issue, write, repo):
    report = inspect(issue)
    drift = report["drift"]
    if drift["add"]:
        write("POST", "/labels", labels=drift["add"])
    for name in drift["remove"]:
        if name.startswith("blocked:"):
            current, manual = blocker_events(repo, issue["number"])
            require(not manual, "explicit hold")
            require(current.get(name) == issue["blocker_events"][name], "explicit hold")
        write("DELETE", "/labels/" + quote(name, safe=""))
        if name.startswith("blocked:"):
            _, manual = blocker_events(repo, issue["number"])
            preserve_holds(manual, labels(issue) - {name}, write)
    if drift["closure"]:
        require(report["state"]["closed"], "manual closure requires reconciliation")
        write("PATCH", "", state="closed")


def process(issue, request, actor, write, now=None, repo=None):
    history = events_for(issue)
    require(
        MANAGED in labels(issue)
        or (request["action"] == "create" and not history)
        or (history and request["action"] == "reconcile"),
        "issue not enrolled",
    )
    if not history:
        # Only the serialized collector can enroll an issue created by this App.
        if (issue.get("user") or {}).get("id") == BOT_ID:
            require(actor == "uniclipboard-devloop[bot]", "reserved App enrollment")
        require(enrollable(issue), "legacy status or ineligible issue")
        if repo and (issue.get("user") or {}).get("id") != BOT_ID:
            require(
                not linked_prs_for_issue(issue["number"], open_pulls(repo), repo),
                "linked PR",
            )
    if not history or request["action"] in {"claim", "resume", "takeover"}:
        authors = {
            comment["user"]["login"]
            for comment in issue["history"]
            if extract_markers(comment["body"])
        }
        for login in authors:
            require(repo, "unconfirmed legacy ownership")
            path = f"repos/{repo}/collaborators/{quote(login, safe='')}/permission"
            permission = json.loads(gh("api", path))["permission"]
            require(permission in {"read", "triage", "none"}, "legacy ownership")
    state = replay(history)
    preserve_holds(issue.get("manual", []), labels(issue), write)
    require(not holds_for(issue, history), "explicit hold")
    if request["action"] == "reconcile":
        require(request["revision"] == state["revision"], "stale reconciliation")
        project(issue, write, repo)
        return
    require(
        set(request) == REQUEST_FIELDS,
        "unexpected request fields",
    )
    event = dict(request, issue=issue["number"], actor=actor)
    previous = next((e for e in history if e["id"] == event["id"]), None)
    if previous is not None:
        require(previous == dict(event, at=previous["at"]), "conflicting request")
        # A closing reference can land before the writer records the commit.
        if request["action"] == "approve" and merge_recovery(issue, state):
            return
        project(issue, write, repo)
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
    now = now or utc_now()
    event["at"] = format_rfc3339(now)
    result = transition(history, event)
    if request["action"] in {"warn", "takeover"}:
        prs = open_pulls(repo) if repo else issue.get("prs")
        require(
            not active_pr(state, issue, prs, now, repo),
            "active PR or unavailable snapshot",
        )
    action = event["action"]
    if action == "unblock" and event["data"].get("automatic"):

        def lookup(n):
            return read_issue(repo, n)

        report = inspect(issue, lookup)
        # As with claim, the authenticated caller declares the worker's
        # capabilities. The Linux runner is not the execution machine.
        offered = event["data"].get("capabilities", [])
        require(isinstance(offered, list), "invalid capabilities")
        report["missing_capabilities"] = set(state["capabilities"]) - set(offered)
        require(
            recovery(issue, report, lookup) == event["data"]["reason"],
            "unverified recovery",
        )
    if action in ("create", "claim", "resume", "takeover", "merge", "release"):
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
                    or (
                        item["repository"]["owner"]["login"]
                        + "/"
                        + item["repository"]["name"]
                    ).casefold()
                    != repo.casefold()
                    for item in pr["closingIssuesReferences"]
                ),
                "premature closing reference",
            )
    if action in ("handoff", "resume"):
        checkpoint = result["checkpoint" if action == "handoff" else "resumed"]
        head = checkpoint["head"]
        branches = json.loads(
            gh("api", f"repos/{repo}/commits/{head}/branches-where-head")
        )
        require(isinstance(branches, list) and branches, "unpublished checkpoint")
        tree = json.loads(gh("api", f"repos/{repo}/git/trees/{head}?recursive=1"))
        require(
            tree["truncated"] is False
            and any(
                entry["type"] == "blob" and entry["sha"] == checkpoint["blob"]
                for entry in tree["tree"]
            ),
            "unreachable checkpoint evidence",
        )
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
                and (gate != 2 or receipt.get("base") == evidence["base"])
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
    project(issue, write, repo)


def issue_writer(repo, number):
    path = f"repos/{repo}"

    def write(method, suffix, **fields):
        args = ["api", "-X", method, f"{path}/issues/{number}{suffix}"]
        for key, value in fields.items():
            if isinstance(value, list):
                for item in value:
                    args.extend(["-f", key + "[]=" + item])
            else:
                args.extend(["-f", key + "=" + value])
        return json.loads(gh(*args) or "null")

    return write


def batch_requests(payload):
    require(set(payload) == {"action", "requests"}, "unexpected batch fields")
    items = payload["requests"]
    require(isinstance(items, list) and len(items) == 3, "invalid batch size")
    require(
        all(isinstance(item, dict) and set(item) == REQUEST_FIELDS for item in items),
        "unexpected request fields",
    )
    actions = tuple(item["action"] for item in items)
    require(
        actions in (("create", "ready", "claim"), ("check", "verify", "approve")),
        "invalid batch sequence",
    )
    start = items[0]["revision"]
    require(
        type(start) is int
        and start >= 0
        and all(
            type(item["revision"]) is int
            and item["revision"] == start + index
            and string(item["id"])
            and type(item["v"]) is int
            and item["v"] == 1
            and isinstance(item["data"], dict)
            for index, item in enumerate(items)
        )
        and len({item["id"] for item in items}) == len(items),
        "invalid batch requests",
    )
    return items


def main():
    repo = os.environ["GITHUB_REPOSITORY"]
    actor = os.environ["GITHUB_ACTOR"]
    number = os.environ["ISSUE"]
    require(re.fullmatch("[1-9][0-9]*", number), "invalid issue")
    payload = json.loads(os.environ["REQUEST"])
    batch = payload["action"] == "batch"
    requests = batch_requests(payload) if batch else [payload]
    write = issue_writer(repo, number)
    for request in requests:
        permission = json.loads(
            gh("api", f"repos/{repo}/collaborators/{actor}/permission")
        )
        require(
            permission["permission"] in {"admin", "write", "maintain"}
            and permission["user"]["type"] == "User",
            "unauthorized actor",
        )
        if request["action"] in {"publish", "release", "cancel"}:
            require(
                permission["permission"] == "admin", "maintainer confirmation required"
            )
        issue = read_issue(repo, int(number))
        if batch and request["action"] in {"create", "check"}:
            scope = (
                request["data"]
                if request["action"] == "create"
                else replay(events_for(issue))
            )
            require(
                len(scope["required"]) == 1
                and scope["channels"] == []
                and scope.get("dependencies", []) == []
                and scope.get("independent", False) is False,
                "batch requires L1 scope",
            )
        if request["action"] in {"verify", "merge", "ready"}:
            state = replay(events_for(issue))
            if request["action"] == "ready" and state["phase"] == "triage":
                require(state["level"] != "L3", "L3 requires an approved plan")
            if request["action"] == "verify" and state["phase"] == "verifying":
                decision(repo, state, actor)
            if request["action"] == "merge" and state["phase"] == "verified":
                level = decision(repo, state, state["observations"]["3"]["actor"])
                if level == "L3":
                    require(
                        permission["permission"] == "admin"
                        and request["data"].get("human_approval")
                        == state["candidate"]["head"],
                        "maintainer must confirm the approved head",
                    )
        process(issue, request, actor, write, repo=repo)
    if requests[-1]["action"] == "approve" and "GITHUB_OUTPUT" in os.environ:
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            print("integrate=true", file=output)


if __name__ == "__main__":
    try:
        main()
    except Exception:
        sys.exit("Transition failed. Inspect confirmed history before retrying.")
