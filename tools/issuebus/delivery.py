"""Check current integration facts without merging or publishing."""

import json
from devloop import gh, pages
from shared import linked_prs_for_issue, merge_level
from lifecycle import require, skip_policies


# gh pr view omits whether branch rules require each check. Fetch this only
# for exceptions or a potentially truncated rollup.
CHECKS = """
query($owner:String!, $name:String!, $number:Int!, $endCursor:String) {
  repository(owner:$owner,name:$name) {
    pullRequest(number:$number) {
      headRefOid
      commits(last:1) { nodes { commit {
        oid
        statusCheckRollup { contexts(first:100,after:$endCursor) {
          totalCount
          pageInfo { hasNextPage endCursor }
          nodes {
            ... on CheckRun { name conclusion status checkSuite { app { slug } } isRequired(pullRequestNumber:$number) }
            ... on StatusContext { context state creator { ... on Bot { databaseId } } isRequired(pullRequestNumber:$number) }
          }
        } }
      } } }
    }
  }
}
"""


def checks_with_requirements(repo, candidate, read):
    owner, name = repo.split("/")
    pages = json.loads(
        read(
            "api",
            "graphql",
            "--paginate",
            "--slurp",
            "-f",
            "query=" + CHECKS,
            "-f",
            "owner=" + owner,
            "-f",
            "name=" + name,
            "-F",
            f"number={candidate['pr']}",
        )
    )
    require(pages, "missing check details")
    checks = []
    for index, page in enumerate(pages):
        require(not page.get("errors"), "incomplete check list")
        pr = page["data"]["repository"]["pullRequest"]
        commit = pr["commits"]["nodes"][0]["commit"]
        require(
            pr["headRefOid"] == commit["oid"] == candidate["head"], "changed PR head"
        )
        contexts = commit["statusCheckRollup"]["contexts"]
        if index == 0:
            total = contexts["totalCount"]
        require(contexts["totalCount"] == total, "changed check count")
        require(
            contexts["pageInfo"]["hasNextPage"] is (index + 1 < len(pages)),
            "incomplete check list",
        )
        checks.extend(contexts["nodes"])
    require(len(checks) == total, "incomplete check list")
    return checks


def check_passed(check):
    return check.get("state") == "SUCCESS" or (
        check.get("status") == "COMPLETED" and check.get("conclusion") == "SUCCESS"
    )


def confirm_required_checks(repo, checks, read):
    # An unstable rollup alone cannot prove that every required job reported.
    branch = json.loads(read("api", f"repos/{repo}/branches/main"))
    required = set(branch["protection"]["required_status_checks"]["contexts"])
    pages = json.loads(
        read("api", "--paginate", "--slurp", f"repos/{repo}/rules/branches/main")
    )
    require(pages, "missing branch rules")
    for page in pages:
        for rule in page:
            require(rule["type"] != "workflows", "workflow readiness unconfirmed")
            if rule["type"] == "required_status_checks":
                required.update(
                    item["context"]
                    for item in rule["parameters"]["required_status_checks"]
                )
    reported = {
        c.get("name") or c.get("context")
        for c in checks
        if c.get("isRequired") is True and check_passed(c)
    }
    require(required <= reported, "required checks missing")


def async_review(check):
    # A StatusContext and a CheckRun can share a name but have different rules.
    if check.get("isRequired") is not False:
        return False
    if "context" in check:
        return (
            (check.get("creator") or {}).get("databaseId") == 136622811
            and check["context"] == "CodeRabbit"
            and check.get("state")
            in {
                "PENDING",
                "ERROR",
                "FAILURE",
            }
        )
    if (
        check.get("name") != "CodeRabbit"
        or ((check.get("checkSuite") or {}).get("app") or {}).get("slug")
        != "coderabbitai"
    ):
        return False
    if check.get("status") == "COMPLETED":
        return check.get("conclusion") in {
            "ACTION_REQUIRED",
            "CANCELLED",
            "FAILURE",
            "NEUTRAL",
            "SKIPPED",
            "STALE",
            "STARTUP_FAILURE",
            "TIMED_OUT",
        }
    return check.get("status") in {
        "IN_PROGRESS",
        "PENDING",
        "QUEUED",
        "REQUESTED",
        "WAITING",
    } and check.get("conclusion") in (None, "")


OPEN_LINKS = """
query($owner:String!, $name:String!, $number:Int!) {
  repository(owner:$owner,name:$name) {
    issue(number:$number) {
      closedByPullRequestsReferences(first:1,includeClosedPrs:false) { totalCount }
    }
  }
}
"""


def decision(repo, state, verifier):
    c = state["candidate"]
    path = f"repos/{repo}/pulls/{c['pr']}"
    pr = json.loads(gh("api", path))
    require(
        pr["head"]["sha"] == c["head"] and pr["base"]["ref"] == "main", "changed PR"
    )
    require(
        (pr["head"]["repo"] or {}).get("full_name", "").casefold() == repo.casefold(),
        "foreign PR",
    )
    files = pages(path + "/files?per_page=100")
    require(0 < len(files) == pr["changed_files"] <= 3000, "incomplete PR files")
    paths = {row["filename"] for row in files}
    require(len(paths) == len(files), "duplicate PR file")
    paths.update(
        row["previous_filename"] for row in files if row["status"] == "renamed"
    )
    floor = state["level"]
    if state["independent"] or len(state["required"]) > 1 or state["channels"]:
        floor = max(floor, "L2")
    if pr["head"]["ref"].startswith("release/"):
        floor = "L3"
    level = merge_level(paths, floor)
    if level == "L2":
        verifier = verifier.casefold()
        require(
            verifier
            not in {
                pr["user"]["login"].casefold(),
                c["author"].casefold(),
                state["owner"].casefold(),
            },
            "independent Gate 3 required",
        )
    return level


def validate_pr(repo, number, candidate, action, data, read=gh, list_open=pages):
    pr = json.loads(
        read(
            "pr",
            "view",
            str(candidate["pr"]),
            "--repo",
            repo,
            "--json",
            "baseRefName,headRefOid,baseRefOid,reviewDecision,statusCheckRollup,state,mergeCommit,isDraft,closingIssuesReferences"
            + (",mergeStateStatus" if action == "approve" else ""),
        )
    )
    if action == "requeue":
        require(pr["state"] == "CLOSED", "not closed unmerged")
        opened = [
            dict(item, headRefName=item["head"]["ref"])
            for item in list_open(f"repos/{repo}/pulls?per_page=100")
        ]
        require(not linked_prs_for_issue(number, opened, repo), "active replacement")
        owner, name = repo.split("/")
        result = json.loads(
            read(
                "api",
                "graphql",
                "-f",
                "query=" + OPEN_LINKS,
                "-f",
                "owner=" + owner,
                "-f",
                "name=" + name,
                "-F",
                f"number={number}",
            )
        )
        require(not result.get("errors"), "unconfirmed PR links")
        try:
            links = result["data"]["repository"]["issue"][
                "closedByPullRequestsReferences"
            ]
            count = links["totalCount"]
        except (KeyError, TypeError):
            raise ValueError("unconfirmed PR links") from None
        require(type(count) is int and count >= 0, "unconfirmed PR links")
        require(count == 0, "active replacement")
        return
    require(
        pr["headRefOid"] == candidate["head"] and pr["baseRefName"] == "main",
        "wrong PR source",
    )
    if action != "merge":
        require(
            pr["state"] == "OPEN" and pr["baseRefOid"] == candidate["base"],
            "changed base or closed PR",
        )
    if action in {"approve", "merge"}:
        require(
            not pr["isDraft"] and pr["reviewDecision"] in ("APPROVED", "", None),
            "review unresolved",
        )
        unstable = action == "approve" and pr.get("mergeStateStatus") == "UNSTABLE"
        if action == "approve":
            # The rollup omits required checks that have not reported yet.
            require(
                unstable or pr.get("mergeStateStatus") in ("CLEAN", "HAS_HOOKS"),
                "merge readiness unconfirmed",
            )
        checks = pr["statusCheckRollup"]
        skips = candidate.get("skips", {})
        if action == "merge":
            # PR closure can create conditional jobs after approval.
            extra = skip_policies(data)
            require(not skips.keys() & extra.keys(), "duplicate skip policy")
            skips = skips | extra
        if (
            skips
            or unstable
            or len(checks) >= 100
            or any(
                not check_passed(c)
                and "CodeRabbit" in (c.get("name"), c.get("context"))
                for c in checks
            )
        ):
            checks = checks_with_requirements(repo, candidate, read)
        require(any(map(check_passed, checks)), "no passed checks")
        if unstable:
            require(any(map(async_review, checks)), "merge readiness unconfirmed")
            confirm_required_checks(repo, checks, read)
        require(
            all(
                check_passed(c)
                or async_review(c)
                or (
                    c.get("conclusion") in {"SKIPPED", "NEUTRAL"}
                    and c.get("isRequired") is False
                    and c.get("status") == "COMPLETED"
                    and c["name"] in skips
                )
                for c in checks
            ),
            "checks unresolved",
        )
    if action == "merge":
        require(
            pr["state"] == "MERGED" and pr["mergeCommit"]["oid"] == data["commit"],
            "unconfirmed merge",
        )
    return pr


def publication(repo, state, entry, read=gh):
    """Recheck integration ancestry and published GitHub records at closure."""
    from urllib.parse import quote

    path = f"repos/{repo}"
    source = entry["source"]
    for item in state["prs"].values():
        comparison = json.loads(
            read("api", f"{path}/compare/{item['commit']}...{source}")
        )
        require(comparison["status"] in {"identical", "ahead"}, "missing integration")
    if entry["provider"] == "github":
        tag = quote(entry["version"], safe="")
        release = json.loads(read("api", f"{path}/releases/tags/{tag}"))
        require(
            release["published_at"]
            and not release["draft"]
            and release["tag_name"] == entry["version"],
            "unpublished tag",
        )
        commit = json.loads(read("api", f"{path}/commits/{tag}"))
        require(commit["sha"] == source, "different release source")
    else:
        require(entry["provider"] == "attested", "unexpected provider")
