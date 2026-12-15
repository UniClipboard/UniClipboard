"""Check current integration facts without merging or publishing."""

import json
from devloop import gh, pages
from issuebus import linked_prs_for_issue
from lifecycle import require


def validate_pr(repo, number, candidate, action, data, read=gh, list_open=pages):
    pr = json.loads(
        read(
            "pr",
            "view",
            str(candidate["pr"]),
            "--repo",
            repo,
            "--json",
            "baseRefName,headRefOid,baseRefOid,reviewDecision,statusCheckRollup,state,mergeCommit,isDraft,closingIssuesReferences",
        )
    )
    if action == "requeue":
        require(pr["state"] == "CLOSED", "not closed unmerged")
        opened = [
            dict(item, headRefName=item["head"]["ref"])
            for item in list_open(f"repos/{repo}/pulls?per_page=100")
        ]
        require(not linked_prs_for_issue(number, opened), "active replacement")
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
        checks = pr["statusCheckRollup"]
        skips = candidate.get("skips", {})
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
                    c.get("conclusion") == "SKIPPED"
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
