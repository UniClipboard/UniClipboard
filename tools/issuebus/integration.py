"""Apply the confirmed Gate 4 decision inside the serialized App workflow."""

import argparse
import sys
from pathlib import Path
import json
import os
import subprocess

from authority import issue_writer, process
from delivery import decision, checks_with_requirements, validate_pr
from devloop import events_for, gh, inspect, pages, read_issue
from fastlane import ci_run, ci_runs, conditional_skips
from lifecycle import require


def squash(repo, pr, head, *, token=None, daily=False):
    subprocess.run(
        [
            "gh",
            "pr",
            "merge",
            str(pr),
            "--repo",
            repo,
            *(["--auto"] if daily else []),
            "--squash",
            "--match-head-commit",
            head,
        ],
        check=True,
        env=dict(os.environ, GH_TOKEN=token) if token else None,
    )


def daily_alpha():
    # Only the trusted release workflow invokes this mode. No issue field selects it.
    sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "release"))
    from prepare_release import check_daily_alpha

    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["daily-alpha"])
    for flag in ("repo", "pr", "branch", "head", "base"):
        parser.add_argument("--" + flag, required=True)
    args = parser.parse_args()
    require(args.base == "main", "daily Alpha requires main")
    check_daily_alpha(args)
    squash(args.repo, args.pr, args.head, daily=True)


def main():
    token = os.environ.pop("REPO_BOT_TOKEN", "")
    repo = os.environ["GITHUB_REPOSITORY"]
    n = int(os.environ["ISSUE"])
    actor = os.environ["GITHUB_ACTOR"]
    payload = json.loads(os.environ["REQUEST"])
    approval = payload["requests"][-1] if payload["action"] == "batch" else payload
    issue = read_issue(repo, n)
    history = events_for(issue)
    matching = [e for e in history if e["id"] == approval["id"]]
    require(
        len(matching) == 1
        and matching[0]["action"] == "approve"
        and matching[0]["actor"] == actor,
        "unconfirmed approval",
    )
    report = inspect(issue, lambda other: read_issue(repo, other))
    state = report["state"]
    if state["phase"] == "merged":
        return
    require(
        state["phase"] == "verified"
        and "merge" in report["actions"]
        and next(e for e in reversed(history) if e["action"] == "approve")
        == matching[0],
        "stale approval",
    )
    c = state["candidate"]
    level = decision(repo, state, state["observations"]["3"]["actor"])
    if level == "L3":
        print("L3 requires explicit human approval and manual integration.")
        return

    def current():
        return json.loads(
            gh(
                "pr",
                "view",
                str(c["pr"]),
                "--repo",
                repo,
                "--json",
                "state,mergeCommit",
            )
        )

    if current()["state"] == "OPEN":
        latest = {}
        for review in pages(f"repos/{repo}/pulls/{c['pr']}/reviews?per_page=100"):
            user = review["user"]["login"]
            if user != "coderabbitai[bot]" and review["state"] not in {
                "COMMENTED",
                "PENDING",
            }:
                latest[user] = review["state"]
        require("CHANGES_REQUESTED" not in latest.values(), "requested changes")
        view = validate_pr(repo, n, c, "approve", {})
        _, facts = ci_run(repo, c["pr"], c["head"], c["base"], ci_runs(repo, view))
        require(
            facts["status"] == "completed" and facts["conclusion"] == "success",
            "PR checks incomplete",
        )
        fresh = inspect(read_issue(repo, n), lambda other: read_issue(repo, other))
        require(
            fresh["state"] == state
            and "merge" in fresh["actions"]
            and not any(fresh["drift"].values()),
            "issue changed",
        )
        require(token, "missing merge executor")
        squash(repo, c["pr"], c["head"], token=token)
    merged = current()
    require(merged["state"] == "MERGED", "integration pending")
    extra = conditional_skips(checks_with_requirements(repo, c, gh))
    data = dict(
        commit=merged["mergeCommit"]["oid"],
        generation=state["generation"],
        skips={k: v for k, v in extra.items() if k not in c["skips"]},
    )
    request = dict(
        v=1,
        id=f"integration-{state['revision']}",
        revision=state["revision"],
        action="merge",
        data=data,
    )
    process(read_issue(repo, n), request, actor, issue_writer(repo, n), repo=repo)
    print(f"{level} integration confirmed for PR #{c['pr']}")


if __name__ == "__main__":
    if len(sys.argv) > 1:
        daily_alpha()
    else:
        main()
