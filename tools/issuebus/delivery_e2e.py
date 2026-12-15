"""Replay the PR facts seen across a review and integration."""

import json
from delivery import validate_pr, publication


def main():
    candidate = dict(pr=1, base="a" * 40, head="b" * 40)
    pr = dict(
        baseRefName="main",
        headRefOid=candidate["head"],
        baseRefOid=candidate["base"],
        state="OPEN",
        reviewDecision="CHANGES_REQUESTED",
        isDraft=False,
        statusCheckRollup=[dict(state="SUCCESS")],
    )
    data = dict(commit="d" * 40)
    results = []

    def read(*args):
        if args[0] != "api":
            return json.dumps({k: pr[k] for k in args[-1].split(",") if k in pr})
        commit = dict(
            oid=pr["headRefOid"],
            statusCheckRollup=dict(
                contexts=dict(
                    totalCount=len(pr["statusCheckRollup"]),
                    nodes=pr["statusCheckRollup"],
                )
            ),
        )
        return json.dumps(
            [
                dict(
                    data=dict(
                        repository=dict(
                            pullRequest=dict(
                                headRefOid=commit["oid"],
                                commits=dict(nodes=[dict(commit=commit)]),
                            )
                        )
                    )
                )
            ]
        )

    def run(action, ok):
        try:
            validate_pr("test/repo", 1, candidate, action, data, read)
        except ValueError as error:
            assert not ok
            results.append(str(error))
        else:
            assert ok
            results.append(action)

    run("check", True)
    run("approve", False)
    pr.update(reviewDecision="APPROVED", headRefOid="c" * 40)
    run("approve", False)
    candidate["head"] = pr["headRefOid"]
    run("verify", True)
    # Only an optional success has reported. A missing required check blocks approval.
    for status in ("BLOCKED", "UNKNOWN", "UNSTABLE", None):
        pr["mergeStateStatus"] = status
        run("approve", False)
    del pr["mergeStateStatus"]
    run("approve", False)
    pr["mergeStateStatus"] = "HAS_HOOKS"
    run("approve", True)
    pr["mergeStateStatus"] = "CLEAN"
    run("approve", True)
    job = dict(
        name="advisory", status="COMPLETED", conclusion="NEUTRAL", isRequired=False
    )
    pr["statusCheckRollup"].append(job)
    run("approve", False)
    candidate["skips"] = {
        "advisory": dict(policy="optional test review", reason="quota")
    }
    run("approve", True)
    pr["mergeStateStatus"] = "BLOCKED"
    run("approve", False)
    pr["mergeStateStatus"] = "CLEAN"
    job["isRequired"] = True
    run("approve", False)
    job["conclusion"] = "SKIPPED"
    run("approve", False)
    job["isRequired"] = False
    run("approve", True)
    job["conclusion"] = "FAILURE"
    run("approve", False)
    pr["statusCheckRollup"].pop()
    del candidate["skips"]
    del pr["mergeStateStatus"]
    run("merge", False)
    pr.update(state="MERGED", mergeCommit={"oid": data["commit"]})
    run("merge", True)
    pr["state"] = "CLOSED"
    validate_pr(
        "test/repo",
        1,
        candidate,
        "requeue",
        data,
        lambda *args: json.dumps(pr),
        lambda path: [],
    )
    try:
        validate_pr(
            "test/repo",
            1,
            candidate,
            "requeue",
            data,
            lambda *args: json.dumps(pr),
            lambda path: [{"head": {"ref": "issue-1"}}],
        )
    except ValueError as err:
        results.append(str(err))
    else:
        raise AssertionError("ignored replacement")

    def published(cmd, path):
        if "/compare/" in path:
            return '{"status":"ahead"}'
        if "/releases/" in path:
            return json.dumps(
                dict(published_at="2026-12-15", draft=draft, tag_name="v2")
            )
        return json.dumps(dict(sha="a" * 40))

    for draft in (True, False):
        try:
            publication(
                "test/repo",
                dict(prs={"app": data}),
                dict(version="v2", source="a" * 40, provider="github"),
                published,
            )
        except ValueError as err:
            assert draft
            results.append(str(err))
        else:
            assert not draft
            results.append("published")
    print(json.dumps(results))


if __name__ == "__main__":
    main()
