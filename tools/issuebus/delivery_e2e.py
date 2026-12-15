"""Replay the PR facts seen across a review and integration."""

import json
from delivery import validate_pr, publication


def replay_coderabbit():
    candidate = dict(pr=3243, base="a" * 40, head="b" * 40)
    data = dict(commit="d" * 40)
    passed = dict(name="CI", status="COMPLETED", conclusion="SUCCESS", isRequired=True)
    pending = dict(
        creator=dict(databaseId=136622811),
        context="CodeRabbit",
        state="PENDING",
        isRequired=False,
    )
    running = dict(
        checkSuite=dict(app=dict(slug="coderabbitai")),
        name="CodeRabbit",
        status="IN_PROGRESS",
        conclusion=None,
        isRequired=False,
    )
    results = {}

    def replay(label, checks, ok, readiness="UNSTABLE", review="APPROVED", fault=None):
        for action in ("approve", "merge"):
            if action == "merge" and (
                fault == "absent" or readiness in ("UNKNOWN", "BLOCKED")
            ):
                continue  # Merged PRs have no approval readiness gate.
            merging = action == "merge"
            pr = dict(
                baseRefName="main",
                headRefOid=candidate["head"],
                baseRefOid=candidate["base"],
                state="MERGED" if merging else "OPEN",
                mergeCommit=dict(oid=data["commit"]),
                reviewDecision=review,
                isDraft=False,
                mergeStateStatus=readiness,
                statusCheckRollup=[
                    {k: v for k, v in check.items() if k != "isRequired"}
                    for check in checks[:100]
                ],
            )

            def read(*args):
                if args[0] == "pr":
                    return json.dumps(
                        {k: pr[k] for k in args[-1].split(",") if k in pr}
                    )
                if args[-1].endswith("/rules/branches/main"):
                    return json.dumps(
                        [
                            [
                                dict(
                                    type="required_status_checks",
                                    parameters=dict(
                                        required_status_checks=[dict(context="missing")]
                                    ),
                                )
                            ]
                        ]
                        if fault == "absent"
                        else [[]]
                    )
                if args[1].endswith("/branches/main"):
                    return json.dumps(
                        dict(protection=dict(required_status_checks=dict(contexts=[])))
                    )
                assert (
                    "--paginate" in args and "--slurp" in args and "number=3243" in args
                )
                pages = []
                for start in range(0, len(checks), 100):
                    more = start + 100 < len(checks)
                    contexts = dict(
                        totalCount=len(checks),
                        nodes=checks[start : start + 100],
                        pageInfo=dict(hasNextPage=more, endCursor=str(start + 100)),
                    )
                    oid = "e" * 40 if start and fault == "head" else candidate["head"]
                    commit = dict(oid=oid, statusCheckRollup=dict(contexts=contexts))
                    pull = dict(
                        headRefOid=oid, commits=dict(nodes=[dict(commit=commit)])
                    )
                    pages.append(dict(data=dict(repository=dict(pullRequest=pull))))
                return json.dumps(pages[:1] if fault == "missing" else pages)

            try:
                validate_pr("test/repo", 1, candidate, action, data, read)
            except ValueError as error:
                assert not ok, (label, action, str(error))
                outcome = str(error)
            else:
                assert ok, (label, action)
                outcome = "passed"
            results.setdefault(label, {})[action] = outcome

    replay("impostor", [passed, dict(pending, creator=dict(databaseId=42))], False)
    replay("unrelated check", [passed, dict(running, checkSuite=None)], False)
    replay(
        "unreported", [dict(passed, isRequired=False), pending], False, fault="absent"
    )
    replay("3243", [passed, pending], True)
    replay("blocked", [passed, pending], False, readiness="BLOCKED")
    replay("unknown readiness", [passed, pending], False, readiness="UNKNOWN")
    replay("clean", [passed, pending], True, readiness="CLEAN")
    replay("required CI", [pending, dict(passed, conclusion="FAILURE")], False)
    replay(
        "unknown conclusion",
        [passed, pending, dict(running, status="COMPLETED", conclusion="UNKNOWN")],
        False,
    )
    replay("run", [passed, running], True)
    replay("failed", [passed, dict(pending, state="FAILURE")], True)
    replay("required", [passed, dict(pending, isRequired=True)], False)
    replay(
        "missing requirement",
        [passed, dict(context="CodeRabbit", state="PENDING")],
        False,
    )
    replay("unknown requirement", [passed, dict(running, isRequired=None)], False)
    replay("unknown state", [passed, dict(pending, state="UNKNOWN")], False)
    replay("unknown run", [passed, dict(running, status="UNKNOWN")], False)
    replay("other", [passed, pending, dict(pending, context="CodeRabbit CI")], False)
    replay("review", [passed, pending], False, review="CHANGES_REQUESTED")
    replay("no success", [pending], False)
    crowded = [pending] + [dict(passed, name=f"CI {i}") for i in range(99)]
    replay(
        "late failure",
        crowded[1:] + [passed, dict(passed, name="late", conclusion="FAILURE")],
        False,
        readiness="CLEAN",
    )
    replay("two pages", crowded + [running], True)
    replay("same name required", crowded + [dict(running, isRequired=True)], False)
    replay("missing page", crowded + [running], False, fault="missing")
    replay("changed head", crowded + [running], False, fault="head")
    return results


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
                    pageInfo=dict(hasNextPage=False),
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
    # Closing a PR can add conditional jobs after Gate 4 has been recorded.
    job.update(name="conditional-release", conclusion="SKIPPED", isRequired=False)
    pr["statusCheckRollup"].append(job)
    run("merge", False)
    data["skips"] = {job["name"]: dict(policy="release only", reason="")}
    run("merge", False)
    data["skips"][job["name"]]["reason"] = "no release requested"
    run("merge", True)
    job["isRequired"] = True
    run("merge", False)
    job["isRequired"] = False
    for conclusion in ("FAILURE", "CANCELLED"):
        job["conclusion"] = conclusion
        run("merge", False)
    del data["skips"]
    pr["statusCheckRollup"].pop()
    pr["state"] = "CLOSED"
    opened = [{"head": {"ref": "unrelated"}}]
    links = {"totalCount": 1}
    response = dict(
        data=dict(repository=dict(issue=dict(closedByPullRequestsReferences=links)))
    )

    def read_requeue(*args):
        if args[0] == "pr":
            return read(*args)
        assert args[:2] == ("api", "graphql")
        assert "number=1" in args and "closedByPullRequestsReferences" in " ".join(args)
        return json.dumps(response)

    def requeue(ok):
        try:
            validate_pr(
                "test/repo",
                1,
                candidate,
                "requeue",
                data,
                read_requeue,
                lambda path: opened,
            )
        except ValueError as err:
            assert not ok
            results.append(str(err))
        else:
            assert ok, "ignored replacement or unavailable links"
            results.append("requeue")

    requeue(False)  # Linked only through the Development sidebar.
    links["totalCount"] = 0
    requeue(True)
    opened.append({"head": {"ref": "issue-1"}})
    requeue(False)
    opened.pop()
    for ref, ok in (
        ("other/repo#1", True),
        ("https://github.com/test/other/issues/1", True),
        ("test/repo#10", True),
        ("test/repo#1", False),
        ("https://github.com/test/repo/issues/1", False),
        ("Test/Repo#1", False),
        ("#1", False),
    ):
        for prefix in ("Refs ", "Refs: ", ""):
            opened[0]["body"] = prefix + ref
            requeue(ok)
    del opened[0]["body"]
    response["errors"] = [{"message": "partial result"}]
    requeue(False)
    del response["errors"]
    links.clear()
    requeue(False)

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
    results.append(replay_coderabbit())
    print(json.dumps(results))


if __name__ == "__main__":
    main()
