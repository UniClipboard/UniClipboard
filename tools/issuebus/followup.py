"""Collect late CodeRabbit review threads from GitHub, never from PR code."""

import json
import os
import re
import time
from datetime import timedelta
from urllib.parse import quote

from authority import issue_writer, process
from devloop import BOT_ID, events_for, gh, inspect, pages, read_issue
from issuebus import format_rfc3339, parse_rfc3339, utc_now
from lifecycle import require

THREADS = """
query($owner:String!, $name:String!, $number:Int!, $endCursor:String) {
  repository(owner:$owner,name:$name) {
    pullRequest(number:$number) {
      mergedAt headRefOid baseRefName
      reviewThreads(first:100, after:$endCursor) {
        pageInfo { hasNextPage endCursor }
        nodes {
          isResolved isOutdated
          comments(first:1) { nodes {
            databaseId body author { login ... on Bot { databaseId } }
            originalCommit { oid }
            pullRequestReview { state submittedAt }
          } }
        }
      }
    }
  }
}
"""


def eligible(pr, thread):
    if thread["isResolved"] or thread["isOutdated"]:
        return None
    rows = thread["comments"]["nodes"]
    if not rows:
        return None
    item = rows[0]
    review = item.get("pullRequestReview") or {}
    if (
        (item.get("author") or {}).get("databaseId") == 136622811
        and (item.get("originalCommit") or {}).get("oid") == pr["headRefOid"]
        and review.get("state") in {"COMMENTED", "CHANGES_REQUESTED"}
        and parse_rfc3339(review["submittedAt"]) > parse_rfc3339(pr["mergedAt"])
        and item["body"].lstrip().startswith("<!-- coderabbit-ai-generated:v1 -->")
        and re.search(r"\b(Minor|Major|Critical|Trivial)\*\*", item["body"])
    ):
        return int(item["databaseId"])
    return None


def enroll(repo, number, cid, existing):
    marker = f"<!-- devloop-review:{number}:{cid} -->"
    row = next(
        (
            i
            for i in existing
            if marker in (i.get("body") or "")
            and i["user"]["id"] == BOT_ID
            and "pull_request" not in i
        ),
        None,
    )
    if row is None:
        # Never copy review text, code, mentions or instructions into the task.
        body = (
            f"Verify [the review finding](https://github.com/{repo}/pull/{number}#discussion_r{cid}) "
            "against the current default branch. Confirm the impact before implementation. "
            "Close as inapplicable if superseded or already fixed.\n\n" + marker
        )
        row = json.loads(
            gh(
                "api",
                "-X",
                "POST",
                f"repos/{repo}/issues",
                "-f",
                f"title=Check CodeRabbit finding {cid} on merged PR #{number}",
                "-f",
                "body=" + body,
                "-f",
                "labels[]=devloop",
            )
        )
        existing.append(row)
    if row["state"] != "open":
        return
    issue = read_issue(repo, row["number"])
    history = events_for(issue)
    key = f"review-{cid}"
    if history and (
        len(history) > 1
        or history[0]["id"] != key
        or not any(inspect(issue)["drift"].values())
    ):
        return
    request = dict(
        v=1,
        id=key,
        revision=0,
        action="create",
        data=dict(required=["review-fix"], channels=[]),
    )
    process(
        issue,
        request,
        "uniclipboard-devloop[bot]",
        issue_writer(repo, row["number"]),
        repo=repo,
    )


def collect(repo, number, branch):
    owner, name = repo.split("/")
    result = json.loads(
        gh(
            "api",
            "graphql",
            "--paginate",
            "--slurp",
            "-f",
            "query=" + THREADS,
            "-f",
            "owner=" + owner,
            "-f",
            "name=" + name,
            "-F",
            f"number={number}",
        )
    )
    require(
        result and not any(page.get("errors") for page in result), "incomplete review"
    )
    pr = result[0]["data"]["repository"]["pullRequest"]
    if not pr["mergedAt"] or pr["baseRefName"] != branch:
        return
    endpoint = (
        f"repos/{repo}/issues?state=all&since={quote(pr['mergedAt'])}&per_page=100"
    )
    existing = pages(endpoint)
    original = len(existing)
    # Finish an interrupted enrollment even if the source thread has since closed.
    ids = set()
    for row in existing:
        if (
            row["user"]["id"] == BOT_ID
            and row["state"] == "open"
            and "pull_request" not in row
        ):
            marker = re.search(
                rf"<!-- devloop-review:{number}:(\d+) -->$", row.get("body") or ""
            )
            if marker:
                ids.add(int(marker[1]))
    for page in result:
        for thread in page["data"]["repository"]["pullRequest"]["reviewThreads"][
            "nodes"
        ]:
            cid = eligible(pr, thread)
            if cid:
                ids.add(cid)
    for cid in sorted(ids):
        try:
            enroll(repo, number, cid, existing)
        finally:
            # The list endpoint can lag behind a successful issue POST.
            # Keep the workflow concurrency slot until retries can see the marker.
            if len(existing) > original:
                created = existing[-1]
                for delay in (0, 2, 4, 8, 16):
                    time.sleep(delay)
                    if any(
                        row["number"] == created["number"]
                        and row["body"] == created["body"]
                        for row in pages(endpoint)
                    ):
                        break
                else:
                    raise ValueError("issue visibility unconfirmed")
                original = len(existing)


def candidates(repo):
    if os.environ.get("PR"):
        return {int(os.environ["PR"])}
    if os.environ.get("REVIEW_SHA"):
        sha = os.environ["REVIEW_SHA"]
        require(re.fullmatch("[a-f0-9]{40}", sha), "invalid head")
        return {
            pr["number"]
            for pr in pages(f"repos/{repo}/commits/{sha}/pulls?per_page=100")
            if pr["merged_at"] and pr["head"]["sha"] == sha
        }
    since = quote(format_rfc3339(utc_now() - timedelta(days=1)))
    return {
        int(row["pull_request_url"].rsplit("/", 1)[1])
        for row in pages(f"repos/{repo}/pulls/comments?since={since}&per_page=100")
        if row["user"]["id"] == 136622811 and not row.get("in_reply_to_id")
    }


if __name__ == "__main__":
    repo = os.environ["GITHUB_REPOSITORY"]
    for number in sorted(candidates(repo)):
        collect(repo, number, os.environ["DEFAULT_BRANCH"])
