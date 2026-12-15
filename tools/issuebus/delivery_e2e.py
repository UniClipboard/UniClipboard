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

    def run(action, ok):
        try:
            validate_pr(
                "test/repo", 1, candidate, action, data, lambda *args: json.dumps(pr)
            )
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
    run("approve", True)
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
