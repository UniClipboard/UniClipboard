"""Inspect managed GitHub issues without persistent local state."""

import argparse
import json
import re
import shutil
import subprocess
import sys
from pathlib import Path

from lifecycle import BLOCKERS, EDGES, replay, require

MARKER = "<!-- unic-devloop: "
MANAGED = "devloop"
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


def gh(*args):
    result = subprocess.run(["gh", *args], capture_output=True, text=True, timeout=60)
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
        if comment["user"]["login"] != "github-actions[bot]" or MARKER not in body:
            continue
        require(
            body.count(MARKER) == 1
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


def read_issue(repo, number):
    path = f"repos/{repo}/issues/{number}"
    # A comment can land between GETs. Never combine old labels with new history.
    for _ in range(2):
        issue = json.loads(gh("api", path))
        require("pull_request" not in issue, "expected issue")
        issue["history"] = pages(path + "/comments?per_page=100")
        if len(issue["history"]) == issue["comments"]:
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
        state = replay(events_for(issue))
        require(state["revision"], "unmanaged dependency")
        if (
            not state["closed"]
            or state["phase"] == "cancelled"
            or issue["state"] != "closed"
            or holds_for(labels(issue), state)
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


def holds_for(actual, state):
    manual = {
        name
        for name in actual
        if name.startswith("blocked:") and name not in state.get("labels", [])
    }
    return manual | (actual & HOLDS)


def merge_recovery(issue, state):
    return (
        issue["state"] == "closed"
        and state["phase"] == "verified"
        and not state["channels"]
        and len(state["prs"]) + 1 == len(state["required"])
        and not state["blockers"]
    )


def inspect(issue, lookup=None):
    actual = labels(issue)
    state = replay(events_for(issue))
    require(state["revision"], "no confirmed history")
    desired = set(state["labels"]) | {MANAGED}
    holds = sorted(holds_for(actual, state))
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
    if pending:
        actions = [
            a for a in actions if a not in {"claim", "resume", "merge", "release"}
        ]
    return dict(
        pending_dependencies=pending,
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


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--fixture", type=Path, help="read a synthetic issue array offline"
    )
    parser.add_argument("--repo")
    commands = parser.add_subparsers(dest="cmd", required=True)
    commands.add_parser("doctor")
    commands.add_parser("scan")
    submit = commands.add_parser("request")
    submit.add_argument("number", type=int)
    submit.add_argument("file", type=Path)
    for name in ("status", "next", "reconcile"):
        commands.add_parser(name).add_argument("number", type=int)
    args = parser.parse_args()
    if args.cmd == "doctor":
        return dict(
            platform=sys.platform,
            python=sys.version.split()[0],
            tools={
                name: bool(shutil.which(name)) for name in ("gh", "git", "go", "bun")
            },
        )
    number = getattr(args, "number", None)
    require(args.cmd != "request" or not args.fixture, "offline inputs are read only")
    if args.fixture:
        issues = json.loads(args.fixture.read_text())
    else:
        repo = (
            args.repo
            or gh(
                "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner"
            ).strip()
        )
        require(re.fullmatch(r"[\w.-]+/[\w.-]+", repo), "invalid repository")
        if args.cmd == "request":
            payload = json.loads(args.file.read_text())
            branch = json.loads(gh("api", "repos/" + repo))["default_branch"]
            gh(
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
            return dict(status="pending", number=number, id=payload.get("id"))
        numbers = (
            [number]
            if number
            else [
                item["number"]
                for item in pages(f"repos/{repo}/issues?labels={MANAGED}&per_page=100")
                if "pull_request" not in item
            ]
        )
        issues = [read_issue(repo, n) for n in numbers]
    index = {i["number"]: i for i in issues}

    def lookup(n):
        if n not in index and not args.fixture:
            index[n] = read_issue(repo, n)
        return index[n]

    if args.cmd == "scan":
        return [
            row
            for issue in issues
            if MANAGED in labels(issue)
            and issue["state"] == "open"
            and {"claim", "resume"}.intersection(
                (row := inspect(issue, lookup))["actions"]
            )
        ]
    matches = [item for item in issues if item["number"] == number]
    require(len(matches) == 1, "expected one issue")
    result = inspect(matches[0], lookup)
    if args.cmd == "status":
        return result
    return result["actions" if args.cmd == "next" else "drift"]


if __name__ == "__main__":
    try:
        print(json.dumps(main(), sort_keys=True))
    except (
        OSError,
        subprocess.TimeoutExpired,
        KeyError,
        ValueError,
        TypeError,
        IndexError,
        AttributeError,
    ) as error:
        print(
            json.dumps(
                {
                    "error": str(error)
                    if type(error) is ValueError
                    else "invalid or unavailable input"
                }
            )
        )
        sys.exit(1)
