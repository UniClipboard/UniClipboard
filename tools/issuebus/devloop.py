"""Inspect managed GitHub issues without persistent local state."""

import argparse
import json
import re
import shutil
import subprocess
import sys
from datetime import timedelta
from functools import lru_cache
from pathlib import Path

from lifecycle import ACQUIRE, BLOCKERS, EDGES, TOOLS, replay, require
from shared import (
    DEFAULT_GRACE_MINUTES,
    STATUS_LABELS,
    DEFAULT_LEASE_MINUTES,
    has_recent_pr_activity,
    linked_prs_for_issue,
    parse_rfc3339,
    utc_now,
)


@lru_cache(maxsize=1)
def doctor():
    return dict(
        platform=sys.platform,
        python=sys.version.split()[0],
        tools={name: bool(shutil.which(name)) for name in TOOLS},
    )


def missing_capabilities(required):
    if not required:
        return []
    available = doctor()
    return sorted(
        name
        for name in required
        if name != available["platform"] and not available["tools"].get(name)
    )


def open_pulls(repo):
    return [
        dict(
            number=p["number"],
            title=p["title"],
            body=p["body"],
            headRefName=p["head"]["ref"],
            updatedAt=p["updated_at"],
        )
        for p in pages(f"repos/{repo}/pulls?state=open&per_page=100")
    ]


def active_pr(state, issue, prs, now, repo=None):
    # No PR snapshot means progress is unknown. Never recommend takeover on it.
    if prs is None:
        return True
    candidate = state.get("candidate", {}).get("pr")
    related = linked_prs_for_issue(issue["number"], prs, repo)
    related.extend(p for p in prs if candidate and p["number"] == candidate)
    if any(not parse_rfc3339(p.get("updatedAt")) for p in related):
        return True
    minutes = (
        DEFAULT_GRACE_MINUTES if state.get("takeover_at") else DEFAULT_LEASE_MINUTES
    )
    since = max(parse_rfc3339(state["activity"]), now - timedelta(minutes=minutes))
    return has_recent_pr_activity(related, since)


MARKER = "<!-- unic-devloop: "
MANAGED = "devloop"
DISPATCH = "devloop-dispatch"
BOT_ID = 369410763
APP_ID = 6231015
PHASES = {"triage", "cancelled"} | {dest for _, dest in EDGES.values()}
LABELS = {"status:" + name for name in PHASES} | {
    "blocked:" + name for name in BLOCKERS
}
HOLDS = {
    "status:blocked",
    "status:needs-decision",
    "status:ready-for-test",
    "duplicate",
    "wontfix",
}


def gh(*args, payload=None):
    result = subprocess.run(
        ["gh", *args],
        input=json.dumps(payload) if payload is not None else None,
        capture_output=True,
        text=True,
        timeout=60,
    )
    require(result.returncode == 0, "GitHub request failed")
    return result.stdout


def pages(path):
    return [
        item
        for page in json.loads(gh("api", "--paginate", "--slurp", path))
        for item in page
    ]


def events_for(issue):
    events = []
    for comment in issue["history"]:
        body = comment["body"]
        author = comment["user"]
        if author["login"] != "uniclipboard-devloop[bot]" or MARKER not in body:
            continue
        require(
            # Pin both GitHub.com identities independently of the issue content.
            author.get("type") == "Bot"
            and author.get("id") == BOT_ID
            and (comment.get("performed_via_github_app") or {}).get("id") == APP_ID
            and body.count(MARKER) == 1
            and body.endswith(" -->")
            and comment["created_at"] == comment["updated_at"],
            "ambiguous control comment",
        )
        event = json.loads(body.split(MARKER)[1][:-4])
        require(event["issue"] == issue["number"], "wrong issue")
        events.append(event)
    return events


def labels(issue):
    return {label["name"] for label in issue["labels"]}


def blocker_events(repo, number):
    latest = {}
    manual = set()
    for event in pages(f"repos/{repo}/issues/{number}/events?per_page=100"):
        if event["event"] not in {"labeled", "unlabeled"}:
            continue
        name = event["label"]["name"]
        if not name.startswith("blocked:") or name not in LABELS:
            continue
        latest.pop(name, None)
        app = event.get("performed_via_github_app")
        # A bot removal or restoration cannot clear a concurrent human hold.
        bot = (event.get("actor") or {}).get("id") == BOT_ID and (
            app is None or app.get("id") == APP_ID
        )
        if not bot:
            if event["event"] == "labeled":
                manual.add(name)
            else:
                manual.discard(name)
        elif (
            event["event"] == "labeled"
            and type(event.get("id")) is int
            and event["id"] > 0
        ):
            latest[name] = event["id"]
    return latest, sorted(manual)


def maintainer_dispatch(repo, number):
    latest = None
    for event in pages(f"repos/{repo}/issues/{number}/events?per_page=100"):
        if event["event"] in {"labeled", "unlabeled"} and (
            event.get("label") or {}
        ).get("name") == DISPATCH:
            latest = event
    if not latest or latest["event"] != "labeled":
        return False
    actor = latest.get("actor") or {}
    login = actor.get("login")
    if (
        actor.get("type") != "User"
        or type(actor.get("id")) is not int
        or not login
        or not re.fullmatch(r"[a-zA-Z0-9-]+", login)
    ):
        return False
    permission = json.loads(gh("api", f"repos/{repo}/collaborators/{login}/permission"))
    user = permission.get("user") or {}
    return (
        user.get("id") == actor["id"]
        and user.get("type") == "User"
        and (
            permission.get("permission") in {"admin", "maintain"}
            or (permission.get("permission") == "write" and permission.get("role_name") == "maintain")
        )
    )


def read_issue(repo, number):
    path = f"repos/{repo}/issues/{number}"
    # A comment can land between GETs. Never combine old labels with new history.
    for _ in range(2):
        issue = json.loads(gh("api", path))
        require("pull_request" not in issue, "expected issue")
        issue["history"] = pages(path + "/comments?per_page=100")
        if len(issue["history"]) == issue["comments"]:
            if DISPATCH in labels(issue) and not fresh(issue) and not events_for(issue):
                issue["maintainer_dispatch"] = maintainer_dispatch(repo, number)
            if any(
                name.startswith("blocked:") for name in labels(issue) & LABELS
            ) or any(event["action"] == "block" for event in events_for(issue)):
                issue["blocker_events"], issue["manual"] = blocker_events(repo, number)
            return issue
    raise ValueError("issue changed during read")


def dependencies(number, deps, lookup):
    pending = set()
    stack = {number}
    visited = set()

    def visit(child):
        require(child not in stack, "dependency cycle")
        if child in visited:
            return
        issue = lookup(child)
        history = events_for(issue)
        state = replay(history)
        require(state["revision"], "unmanaged dependency")
        if (
            not state["closed"]
            or state["phase"] == "cancelled"
            or issue["state"] != "closed"
            or holds_for(issue, history)
        ):
            pending.add(child)
        stack.add(child)
        for nested in state["dependencies"]:
            visit(nested)
        stack.remove(child)
        visited.add(child)

    for child in deps:
        visit(child)
    return sorted(pending)


def holds_for(issue, history):
    actual = labels(issue)
    blocked = {name for name in actual if name.startswith("blocked:")}
    holds = (actual & HOLDS) | set(issue.get("manual", []))
    if not blocked:
        return holds
    # A recorded blocker can outlive unblock/cancel, or be replaced by a human.
    recorded = {
        "blocked:" + event["data"]["reason"]
        for event in history
        if event["action"] == "block"
    }
    managed = recorded & issue.get("blocker_events", {}).keys()
    return (blocked - managed) | holds


def merge_recovery(issue, state):
    return (
        issue["state"] == "closed"
        and state["phase"] == "verified"
        and not state["channels"]
        and len(state["prs"]) + 1 == len(state["required"])
        and not state["blockers"]
    )


def inspect(issue, lookup=None, pull_snapshot=None, repo=None):
    actual = labels(issue)
    history = events_for(issue)
    state = replay(history)
    require(state["revision"], "no confirmed history")
    desired = set(state["labels"]) | {MANAGED}
    holds = sorted(holds_for(issue, history))
    missing = sorted(set(state["channels"]) - state["published"].keys())
    actions = ["merge"] if not holds and merge_recovery(issue, state) else []
    if not state["closed"] and not holds and issue["state"] == "open":
        if state["blockers"]:
            actions = ["unblock"]
        else:
            actions = [
                key for key, (origins, _) in EDGES.items() if state["phase"] in origins
            ]
            if missing and state["phase"] == "merged":
                actions = ["publish"]
    pending = (
        dependencies(issue["number"], state["dependencies"], lookup)
        if lookup
        else state["dependencies"]
    )
    if state["phase"] == "ready" and "claim" in actions:
        actions = ["resume" if "checkpoint" in state else "claim"]
    unavailable = missing_capabilities(state["capabilities"])
    if actions and state.get("owner") and not state["blockers"] and lookup:
        deadline = state.get("takeover_at") or state["until"]
        now = utc_now()
        if now >= parse_rfc3339(deadline):
            prs = pull_snapshot() if pull_snapshot else issue.get("prs")
            if not active_pr(state, issue, prs, now, repo):
                actions.append("takeover" if state.get("takeover_at") else "warn")
    if pending:
        actions = [a for a in actions if a not in ACQUIRE | {"merge", "release"}]
    if unavailable:
        actions = [a for a in actions if a not in ACQUIRE]
    return dict(
        pending_dependencies=pending,
        missing_capabilities=unavailable,
        number=issue["number"],
        state=state,
        holds=holds,
        actions=actions,
        missing_channels=missing,
        drift=dict(
            add=sorted(desired - actual),
            remove=sorted((actual & LABELS) - desired - set(holds)),
            closure=state["closed"] != (issue["state"] == "closed"),
        ),
    )


INPUT_ERRORS = (
    OSError,
    subprocess.TimeoutExpired,
    KeyError,
    ValueError,
    TypeError,
    IndexError,
    AttributeError,
)


def diagnostic(error):
    return str(error) if type(error) is ValueError else "invalid or unavailable input"


def compact(report):
    state = report["state"]
    candidate = state.get("candidate") or {}
    return dict(
        number=report["number"],
        phase=state["phase"],
        revision=state["revision"],
        generation=state.get("generation"),
        owner=state.get("owner"),
        until=state.get("until"),
        pr=candidate.get("pr"),
        head=candidate.get("head"),
        base=candidate.get("base"),
        actions=report["actions"],
        holds=sorted(
            set(report["holds"]) | {"blocked:" + b for b in state["blockers"]}
        ),
        drift=report["drift"],
        pending_dependencies=report["pending_dependencies"],
        missing_capabilities=report["missing_capabilities"],
    )


def completion(repo, number, payload, run):
    # Let gh handle the wait. Never choose the latest run from a shared queue.
    try:
        result = subprocess.run(
            [
                "gh",
                "run",
                "watch",
                run,
                "--repo",
                repo,
                "--exit-status",
                "--interval",
                "8",
            ],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            timeout=3600,
        )
    except subprocess.TimeoutExpired:
        raise ValueError(
            f"timed out waiting for workflow run {run}, inspect it before retrying"
        ) from None
    require(result.returncode == 0, f"inspect workflow run {run} before retrying")
    issue = read_issue(repo, number)
    history = events_for(issue)
    for item in payload.get("requests", [payload]):
        if item["action"] == "reconcile":
            continue
        require(
            any(
                all(e[k] == item[k] for k in ("id", "action", "revision", "data"))
                for e in history
            ),
            "unconfirmed request",
        )
    report = inspect(
        issue, lambda n: read_issue(repo, n), lambda: open_pulls(repo), repo
    )
    require(not any(report["drift"].values()), "projection incomplete")
    from metrics import report as measure

    return dict(
        compact(report),
        status="confirmed",
        run=run,
        id=payload.get("id"),
        metrics=measure(history),
    )


def dispatch(repo, number, payload, wait=True):
    if payload["action"] in ACQUIRE:
        require(
            not missing_capabilities(payload["data"].get("capabilities", [])),
            "local capability unavailable",
        )
    branch = json.loads(gh("api", "repos/" + repo))["default_branch"]
    dispatched = gh(
        "workflow",
        "run",
        "devloop.yml",
        "--repo",
        repo,
        "--ref",
        branch,
        "-f",
        f"issue={number}",
        "-f",
        "request=" + json.dumps(payload),
    )
    url = dispatched.strip()
    run = re.fullmatch(
        "https://github.com/" + re.escape(repo) + r"/actions/runs/([0-9]+)",
        url,
        re.I,
    )
    if wait and run:
        return completion(repo, number, payload, run[1])
    return dict(
        status="pending",
        number=number,
        id=payload.get("id"),
        run=run[1] if run else None,
    )


# GitHub creation time of the cutover task (#3259).
CUTOVER = parse_rfc3339("2026-12-15T16:49:25Z")


def fresh(issue):
    created = parse_rfc3339(issue.get("created_at"))
    return created is not None and created >= CUTOVER


def enrollable(issue):
    names = labels(issue)
    return (
        (fresh(issue) or (
            DISPATCH in names
            and parse_rfc3339(issue.get("created_at")) is not None
            and issue.get("maintainer_dispatch") is True
        ))
        and issue["state"] == "open"
        and not issue.get("assignees")
        and not issue.get("locked")
        and not holds_for(issue, [])
        and not (names & ((set(STATUS_LABELS) | LABELS) - {"status:triage"}))
        and ((issue.get("user") or {}).get("type") != "Bot" or MANAGED in names)
    )


def recovery(issue, report, lookup):
    state = report["state"]
    if report["holds"] or not state["blockers"] or state["closed"]:
        return
    for reason in state["blockers"]:
        if (
            reason == "dependency"
            and state["dependencies"]
            and not report["pending_dependencies"]
        ):
            return reason
        if reason not in {"environment", "device", "external"}:
            continue
        block = next(
            e
            for e in reversed(events_for(issue))
            if e["action"] == "block" and e["data"]["reason"] == reason
        )
        data = block["data"]
        if (
            reason == "environment"
            and data.get("recovery") == "capabilities"
            and state["capabilities"]
            and not report["missing_capabilities"]
        ):
            return reason
        proof = data.get("recovery_issue")
        if (
            type(proof) is int
            and proof > 0
            and not dependencies(issue["number"], [proof], lookup)
            and parse_rfc3339(events_for(lookup(proof))[-1]["at"])
            > parse_rfc3339(block["at"])
        ):
            return reason


def offer(issue, lookup, snapshot, repo):
    if issue["state"] != "open":
        return
    names = labels(issue)
    if not events_for(issue):
        require(parse_rfc3339(issue.get("created_at")), "invalid creation time")
        if not enrollable(issue) or (issue.get("user") or {}).get("id") == BOT_ID:
            return
        prs = snapshot() if snapshot else issue.get("prs")
        if prs is None or linked_prs_for_issue(issue["number"], prs, repo):
            return
        return dict(number=issue["number"], actions=["create"], revision=0)
    if MANAGED not in names:
        raise ValueError("missing enrollment label")
    row = inspect(issue, lookup, snapshot, repo)
    if row["state"]["blockers"]:
        reason = recovery(issue, row, lookup)
        if not reason:
            return
        row["reason"] = reason
    elif row["state"]["phase"] == "triage" and "ready" in row["actions"]:
        row["actions"] = ["triage"]
    return row


def issue_payload(path, fields):
    data = json.loads(path.read_text(encoding="utf-8"))
    require(
        isinstance(data, dict) and not data.keys() - fields.keys(),
        "unknown issue fields",
    )
    values = fields | data
    checks = values.pop("acceptance")
    require(all(isinstance(v, str) for v in values.values()), "expected text fields")
    values = {k: v.strip() for k, v in values.items()}
    kind = values.pop("type")
    require(kind in {"bug", "enhancement", "documentation"}, "unsupported issue type")
    title = values.pop("title")
    require(
        title and len(title.splitlines()) == 1 and len(title) <= 256,
        "invalid issue title",
    )
    for key in ["context", "expected"] + (
        ["reproduction", "actual"] if kind == "bug" else []
    ):
        require(values[key], "missing " + key)
    require(
        isinstance(checks, list)
        and checks
        and all(
            isinstance(x, str) and x.strip() and len(x.strip().splitlines()) == 1
            for x in checks
        ),
        "expected single-line acceptance criteria",
    )
    sections = [
        f"## {key.capitalize()}\n\n{text}" for key, text in values.items() if text
    ]
    sections.append(
        "## Acceptance criteria\n\n" + "\n".join("- [ ] " + x.strip() for x in checks)
    )
    body = "\n\n".join(sections)
    require(len(body) <= 65536, "issue body too long")
    return dict(title=title, body=body, labels=[MANAGED, "status:triage", kind])


def create_issue(repo, payload):
    try:
        row = json.loads(
            gh(
                "api",
                "--method",
                "POST",
                f"repos/{repo}/issues",
                "--input",
                "-",
                payload=payload,
            )
        )
        number = row["number"]
    except INPUT_ERRORS as error:
        raise ValueError(
            "creation unconfirmed, check GitHub before retrying"
        ) from error
    missing = set(payload["labels"]) - labels(row)
    require(
        not missing,
        f"created #{number}, missing labels {sorted(missing)}, do not recreate",
    )
    return dict(number=number, url=row["html_url"], labels=sorted(labels(row)))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--fixture", type=Path, help="read a synthetic issue array offline"
    )
    parser.add_argument("--repo")
    commands = parser.add_subparsers(dest="cmd", required=True)
    commands.add_parser("doctor")
    commands.add_parser("scan")
    create = commands.add_parser(
        "create", help="Open a labeled Issue from the agent template"
    )
    source = create.add_mutually_exclusive_group(required=True)
    source.add_argument("--template", action="store_true")
    source.add_argument("file", type=Path, nargs="?")
    create.add_argument("--dry-run", action="store_true")
    commands.add_parser("recover").add_argument("number", type=int)
    submit = commands.add_parser("request")
    submit.add_argument("number", type=int)
    submit.add_argument("file", type=Path)
    submit.add_argument("--wait", action="store_true")
    batch = commands.add_parser("receipts")
    batch.add_argument("number", type=int)
    batch.add_argument("files", type=Path, nargs="+")
    stats = commands.add_parser("metrics")
    stats.add_argument("number", type=int)
    stats.add_argument("--usage-log", action="append", type=Path)
    for name in ("status", "next", "reconcile", "summary"):
        commands.add_parser(name).add_argument("number", type=int)
    lane = commands.add_parser("l1").add_subparsers(dest="stage", required=True)
    start = lane.add_parser("start")
    start.add_argument("number", type=int)
    start.add_argument("--plan", required=True)
    start.add_argument("--paths", nargs="+", required=True)
    finish = lane.add_parser("finish")
    finish.add_argument("number", type=int)
    finish.add_argument("--pr", required=True, type=int)
    finish.add_argument("--test", nargs=argparse.REMAINDER)
    cost = commands.add_parser("budget")
    cost.add_argument("number", type=int)
    cost.add_argument("--usage-log", action="append", type=Path)
    args = parser.parse_args()
    if args.cmd == "doctor":
        return doctor()
    if args.cmd == "create":
        fields = json.loads(Path(__file__).with_name("issue-template.json").read_text())
        if args.template:
            return fields
        draft = issue_payload(args.file, fields)
        if args.dry_run:
            return draft
    number = getattr(args, "number", None)
    require(
        args.cmd not in {"request", "receipts", "l1", "recover", "create"}
        or not args.fixture,
        "offline inputs are read only",
    )
    repo = None
    if args.fixture:
        issues = json.loads(args.fixture.read_text())
        numbers = [i["number"] for i in issues]
    else:
        repo = (
            args.repo
            or gh(
                "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner"
            ).strip()
        )
        require(re.fullmatch(r"[\w.-]+/[\w.-]+", repo), "invalid repository")
        if args.cmd == "create":
            return create_issue(repo, draft)
        if args.cmd == "receipts":
            from receipts import publish

            return publish(repo, number, args.files)
        if args.cmd == "request":
            payload = json.loads(args.file.read_text())
            return dispatch(repo, number, payload, args.wait)
        if args.cmd == "l1":
            from fastlane import execute

            return execute(repo, args)
        numbers = (
            [number]
            if number is not None
            else [
                item["number"]
                for item in pages(f"repos/{repo}/issues?state=open&per_page=100")
                if "pull_request" not in item
                and (
                    (MANAGED in labels(item) and item.get("comments", 1))
                    or DISPATCH in labels(item)
                    or enrollable(item)
                )
            ]
        )
        issues = []
    index = {i["number"]: i for i in issues}

    def lookup(n):
        if n not in index and not args.fixture:
            index[n] = read_issue(repo, n)
        return index[n]

    @lru_cache(maxsize=1)
    def pulls():
        return open_pulls(repo)

    snapshot = pulls if repo else None
    if args.cmd == "recover":
        issue = lookup(number)
        report = inspect(issue, lookup)
        reason = recovery(issue, report, lookup)
        require(
            reason and MANAGED in labels(issue) and issue["state"] == "open",
            "no verified recovery",
        )
        revision = report["state"]["revision"]
        return dispatch(
            repo,
            number,
            dict(
                v=1,
                id=f"recover-{number}-{revision}-{reason}",
                revision=revision,
                action="unblock",
                data=dict(
                    reason=reason,
                    automatic=True,
                    capabilities=(
                        report["state"]["capabilities"]
                        if not report["missing_capabilities"]
                        else []
                    ),
                ),
            ),
        )
    if args.cmd == "scan":
        priority = (
            "warn",
            "takeover",
            "resume",
            "unblock",
            "claim",
            "triage",
            "create",
        )
        rows = []
        for n in numbers:
            try:
                issue = lookup(n)
                row = offer(issue, lookup, snapshot, args.repo or repo)
                if not row:
                    continue
            except INPUT_ERRORS as error:
                print(
                    json.dumps(dict(number=n, error=diagnostic(error))), file=sys.stderr
                )
                continue
            for rank, action in enumerate(priority):
                if action in row["actions"]:
                    rows.append((rank, row))
                    break
        return [row for _, row in sorted(rows, key=lambda item: item[0])]
    require(numbers.count(number) == 1, "expected one issue")
    if args.cmd == "budget":
        from metrics import budget

        issue = lookup(number)
        return budget(issue["created_at"], args.usage_log, issue.get("closed_at"))
    result = inspect(lookup(number), lookup, snapshot, args.repo or repo)
    if args.cmd == "summary":
        return compact(result)
    if args.cmd == "metrics":
        from metrics import report

        return report(events_for(lookup(number)), args.usage_log)
    if args.cmd == "status":
        return result
    return result["actions" if args.cmd == "next" else "drift"]


if __name__ == "__main__":
    try:
        print(json.dumps(main(), sort_keys=True, ensure_ascii=False))
    except INPUT_ERRORS as error:
        print(json.dumps({"error": diagnostic(error)}))
        sys.exit(1)
