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
