#!/usr/bin/env python3
"""Notify source issues for a published GitHub release. Read-only without --post."""

import argparse
import json
import re
import subprocess
import time
from urllib.parse import quote

from issue_guidance import guidance

REPO = "UniClipboard/UniClipboard"
QUERY = """
fragment SourceIssue on Issue {
  number repository { nameWithOwner } title body author { login }
  labels(first: 100) { nodes { name } }
}
query($number: Int!, $endCursor: String) {
  repository(owner: "UniClipboard", name: "UniClipboard") {
    issueOrPullRequest(number: $number) {
      __typename
      ...SourceIssue
      ... on PullRequest {
        merged body
        closingIssuesReferences(first: 100, after: $endCursor) {
          nodes { ...SourceIssue }
          pageInfo { hasNextPage endCursor }
        }
      }
    }
  }
}
"""

REFERENCE = re.compile(
    rf"(?<![a-z0-9_./-])(?:https://github\.com/{REPO}/(?:issues|pull)/|(?:{REPO})?#)([1-9][0-9]*)(?![a-z0-9_])",
    re.I,
)
# DevLoop uses Refs instead of closing keywords for release-bound issues.
LINK_LINE = re.compile(
    r"^\s*[-*+ ]*(?:ref(?:erence)?s?|fix(?:es|ed)?|close[sd]?|resolve[sd]?|"
    r"(?:related |linked |source )?issues?|related to|关联(?:问题)?|修复|解决)\b[\s*:：-]*",
    re.I,
)


def read(*args):
    command = ["gh", "api", *args]
    result = subprocess.run(command, text=True, capture_output=True, timeout=60)
    # Retry transient reads once. Never automatically retry a comment POST.
    if result.returncode and re.search(r"EOF|timed out|HTTP 5[0-9]{2}", result.stderr):
        time.sleep(1)
        result = subprocess.run(command, text=True, capture_output=True, timeout=60)
    if result.returncode:
        raise RuntimeError(result.stderr.strip())
    return json.loads(result.stdout)


def references(text, *, pull_request=False):
    text = re.sub(r"<!--.*?-->|```.*?```|`[^`\n]*`", "", text, flags=re.S)
    # Resolve Markdown links by destination, even when the label looks local.
    text = re.sub(r"\[[^\]\n]*\]\(([^)\n]+)\)", r"\1", text)
    for line in text.splitlines():
        if pull_request:
            line = line.replace("**", "")
            prefix = LINK_LINE.match(line)
            if prefix:
                line = line[prefix.end() :]
            elif not line.strip().lower().startswith(f"https://github.com/{REPO}/issues/".lower()):
                continue
            # Stop at prose so "Refs #1 (see also #2)" only links issue 1.
            while match := REFERENCE.match(line.strip()):
                yield int(match[1])
                line = re.sub(r"^[ ,、，&]*(?:and\s+)?", "", line.strip()[match.end() :])
            continue
        if re.match(
            r"^(?:\*\*(?:Source|Full Changelog|Changelog Files)\*\*|Changelog files ·|## New Contributors\b)",
            line,
            re.I,
        ):
            break
        for match in REFERENCE.finditer(line):
            yield int(match[1])


def source_issues(body):
    direct = set(references(body))
    issues = {}
    pending = set(direct)
    seen = set()

    def add(issue):
        if issue["repository"]["nameWithOwner"].lower() == REPO.lower():
            issues[issue["number"]] = issue

    while pending:
        number = pending.pop()
        if number in seen or number in issues:
            continue
        seen.add(number)
        pages = read("graphql", "--paginate", "--slurp", "-f", f"query={QUERY}", "-F", f"number={number}")
        for page in pages:
            item = page["data"]["repository"]["issueOrPullRequest"]
            if item["__typename"] == "Issue":
                add(item)
            elif number in direct and item["merged"]:
                for issue in item["closingIssuesReferences"]["nodes"]:
                    add(issue)
                pending.update(references(item["body"], pull_request=True))
    return issues


def message(release, issue):
    tag = release["tag_name"]
    label = re.sub(r"[^a-zA-Z0-9./_+-]", "", tag)
    link = f"[{label}]({release['html_url']})"
    chinese = re.search(r"[\u3400-\u9fff]", issue["title"])
    if release["prerelease"]:
        login = (issue["author"] or {}).get("login", "")
        mention = f"@{login} " if login and not login.endswith("[bot]") else ""
        ios = tag.startswith("ios/")
        if chinese:
            action = "通过 TestFlight 安装" if ios else "下载对应平台的版本"
            return f"{mention}预览版 {link} 已包含此问题的相关改动。请{action}并测试，欢迎在这里反馈结果。"
        action = "try it in TestFlight" if ios else "download the build for your platform and test it"
        return (
            f"{mention}The {link} preview includes the changes for this issue. "
            f"Please {action} and share your results here."
        )

    labels = {label["name"].lower() for label in issue["labels"]["nodes"]}
    if "bug" in labels:
        if chinese:
            return f"正式版 {link} 已包含此问题的修复。感谢反馈！"
        return f"The fix is available in the stable release {link}. Thanks for reporting it!"
    if "enhancement" in labels:
        if chinese:
            return f"你提出的功能已随正式版 {link} 发布。感谢建议！"
        return f"The requested feature is available in the stable release {link}. Thanks for the suggestion!"
    if chinese:
        return f"此问题的相关改动已随正式版 {link} 发布。感谢反馈！"
    return f"The changes for this issue shipped in the stable release {link}. Thanks for the feedback!"


def notify(tag, post):
    release = read(f"repos/{REPO}/releases/tags/{quote(tag, safe='')}")
    if release["tag_name"] != tag or release["draft"]:
        return
    stage = "preview" if release["prerelease"] else "stable"
    marker = f"<!-- unic-release:{release['id']}:{stage} -->"
    issues = source_issues(release["body"] or "")
    print(f"{stage}: {len(issues)} source issues")
    failures = []
    model_budget = 90.0
    for number, issue in sorted(issues.items()):
        endpoint = f"repos/{REPO}/issues/{number}/comments"
        try:
            pages = read(endpoint, "--paginate", "--slurp")
            if any(
                (c["user"] or {}).get("login") == "github-actions[bot]" and marker in c["body"]
                for page in pages
                for c in page
            ):
                print(f"Already notified #{number}")
                continue
            if not post:
                print(f"Would notify #{number}")
                continue
            tip = ""
            started = time.monotonic()
            try:
                tip = guidance(release, issue, min(20, int(model_budget)))
            except (OSError, ValueError, KeyError, TypeError, AttributeError, subprocess.SubprocessError):
                print(f"Optional documentation lookup unavailable for #{number}")
            model_budget -= time.monotonic() - started
            body = f"{message(release, issue)}{tip}\n\n{marker}"
            subprocess.run(
                ["gh", "api", endpoint, "--method", "POST", "-f", f"body={body}"],
                stdout=subprocess.DEVNULL,
                check=True,
                timeout=60,
            )
            print(f"Notified #{number}")
            time.sleep(1)  # Space writes to respect GitHub's secondary rate limits.
        except (RuntimeError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as error:
            print(f"Failed to notify #{number}: {error}")
            failures.append(number)
    if failures:
        raise SystemExit(f"Failed to notify issues {failures}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--post", action="store_true")
    args = parser.parse_args()
    notify(args.tag, args.post)
