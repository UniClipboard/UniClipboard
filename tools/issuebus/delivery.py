"""Check current integration facts without merging or publishing."""

import json
from devloop import gh, pages
from issuebus import linked_prs_for_issue
from lifecycle import require, skip_policies


# gh pr view omits whether branch rules require each check. Fetch this only
# when a result would otherwise need an explicit skip decision.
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
            ... on CheckRun { name conclusion status isRequired(pullRequestNumber:$number) }
            ... on StatusContext { context state isRequired(pullRequestNumber:$number) }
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
    for page in pages:
        pr = page["data"]["repository"]["pullRequest"]
        commit = pr["commits"]["nodes"][0]["commit"]
        require(
            pr["headRefOid"] == commit["oid"] == candidate["head"], "changed PR head"
        )
        contexts = commit["statusCheckRollup"]["contexts"]
        checks.extend(contexts["nodes"])
    require(len(checks) == contexts["totalCount"], "incomplete check list")
    return checks


OPEN_LINKS = """
query($owner:String!, $name:String!, $number:Int!) {
  repository(owner:$owner,name:$name) {
    issue(number:$number) {
      closedByPullRequestsReferences(first:1,includeClosedPrs:false) { totalCount }
    }
  }
}
"""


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
        if action == "approve":
            # The rollup omits required checks that have not reported yet.
            require(
                pr.get("mergeStateStatus") in ("CLEAN", "HAS_HOOKS"),
                "merge readiness unconfirmed",
            )
        checks = pr["statusCheckRollup"]
        skips = candidate.get("skips", {})
        if action == "merge":
            # PR closure can create conditional jobs after approval.
            extra = skip_policies(data)
            require(not skips.keys() & extra.keys(), "duplicate skip policy")
            skips = skips | extra
        if skips:
            checks = checks_with_requirements(repo, candidate, read)
        require(
            any(
                c.get("conclusion") == "SUCCESS" or c.get("state") == "SUCCESS"
                for c in checks
            ),
            "no passed checks",
        )
        require(
            checks
            and all(
                (c.get("conclusion") == "SUCCESS" and c.get("status") == "COMPLETED")
                or c.get("state") == "SUCCESS"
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
