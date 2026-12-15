#!/usr/bin/env python3
"""Replay the workflow integration step with a real signed-history reader and fake gh."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def fake(args):
    from workflow_e2e import fake as transport

    path = Path("issue.json")
    issue = json.loads(path.read_text())
    case = issue["case"]
    head, base = "1" * 40, "a" * 40
    merged = Path("merged")
    if args[:2] == ["pr", "merge"]:
        assert os.environ["GH_TOKEN"] == "executor"
        assert args[2:] == [
            "1",
            "--repo",
            "test/repo",
            "--squash",
            "--match-head-commit",
            head,
        ]
        merged.touch(exist_ok=False)
        return
    assert os.environ["GH_TOKEN"] == "writer"
    if args[:2] == ["pr", "view"]:
        pr = transport(args)
        pr.update(
            isDraft=case == "draft", baseRefOid="b" * 40 if case == "base" else base
        )
        if merged.exists():
            pr["state"] = "MERGED"
        if case == "failed":
            pr["statusCheckRollup"].append(dict(state="FAILURE"))
        pr["statusCheckRollup"][0].update(
            workflowName="PR checks",
            detailsUrl="https://github.com/test/repo/actions/runs/17/job/1",
        )
        return pr
    endpoint = args[-1]
    if endpoint.endswith("/reviews?per_page=100"):
        return [
            [
                dict(
                    user=dict(
                        login="reviewer" if case == "review" else "coderabbitai[bot]"
                    ),
                    state="CHANGES_REQUESTED",
                )
            ]
        ]
    if endpoint.endswith("/pulls/1"):
        return dict(
            user=dict(login="fixture"),
            changed_files=2 if case == "partial" else 1,
            base=dict(sha=base, ref="main"),
            head=dict(
                sha="0" * 40 if case == "head" else head,
                ref="fix",
                repo=dict(full_name="fork/repo" if case == "fork" else "test/repo"),
            ),
        )
    if endpoint.endswith("/files?per_page=100"):
        row = dict(filename=issue["file"], status="modified")
        if case == "rename":
            row.update(status="renamed", previous_filename="engine/api.go")
        return [[row]]
    if endpoint.endswith("/actions/runs/17"):
        return dict(
            event="pull_request",
            status="completed",
            conclusion="failure" if case == "ci" else "success",
            path=".github/workflows/pr-checks.yml",
            head_sha=head,
            pull_requests=[dict(number=1, head=dict(sha=head), base=dict(sha=base))],
        )
    if args[:2] == ["api", "graphql"]:
        contexts = dict(
            totalCount=1,
            pageInfo=dict(hasNextPage=False),
            nodes=[dict(state="SUCCESS")],
        )
        return [
            dict(
                data=dict(
                    repository=dict(
                        pullRequest=dict(
                            headRefOid=head,
                            commits=dict(
                                nodes=[
                                    dict(
                                        commit=dict(
                                            oid=head,
                                            statusCheckRollup=dict(contexts=contexts),
                                        )
                                    )
                                ]
                            ),
                        )
                    )
                )
            )
        ]
    if args[1:3] == ["-X", "PATCH"]:
        issue["state"] = "closed"
        path.write_text(json.dumps(issue))
        return issue
    return transport(args)


def run():
    from recovery_e2e import fixture
    from devloop import inspect

    here = Path(__file__).resolve().parent
    events = json.loads(
        subprocess.check_output([sys.executable, "-B", here / "devloop_e2e.py"])
    )["merge"][:-1]
    results = {}
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp)
        (home / "gh").symlink_to(Path(__file__).resolve())
        for case in (
            "L0",
            "L1",
            "L2",
            "L3",
            "declared",
            "self",
            "rename",
            "fork",
            "partial",
            "head",
            "base",
            "draft",
            "review",
            "failed",
            "ci",
            "hold",
            "stale",
            "recovery",
        ):
            events[0]["data"]["level"] = "L3" if case == "declared" else "L0"
            events[-2]["actor"] = "second" if case == "L2" else "fixture"
            file = {
                "L0": "README.md",
                "L2": "app/desktop/view.go",
                "self": "app/desktop/view.go",
                "L3": "engine/api.go",
            }.get(case, "internal/text/fix.go")
            issue = dict(fixture(events), case=case, file=file)
            issue["labels"].append(dict(name="status:verified"))
            if case == "recovery":
                issue["state"] = "closed"
            if case == "hold":
                issue["labels"].append(dict(name="blocked:decision"))
            path = home / "issue.json"
            path.write_text(json.dumps(issue))
            merged = home / "merged"
            merged.unlink(missing_ok=True)
            if case == "recovery":
                merged.touch()
            env = dict(
                os.environ,
                PATH=tmp + os.pathsep + os.environ["PATH"],
                GITHUB_ACTOR="fixture",
                GITHUB_REPOSITORY="test/repo",
                ISSUE="1",
                GH_TOKEN="writer",
                REPO_BOT_TOKEN="executor",
                REQUEST=json.dumps(
                    dict(events[-1], id="other") if case == "stale" else events[-1]
                ),
            )

            def execute():
                return subprocess.run(
                    [sys.executable, "-B", here / "integration.py"],
                    cwd=tmp,
                    env=env,
                    text=True,
                    capture_output=True,
                )

            def writer(request):
                payload = {
                    k: request[k] for k in ("v", "revision", "id", "action", "data")
                }
                return subprocess.run(
                    [sys.executable, "-B", here / "authority.py"],
                    cwd=tmp,
                    env=dict(env, REQUEST=json.dumps(payload)),
                    capture_output=True,
                ).returncode

            if case == "recovery":
                assert writer(events[-1]) == 0, case
            p = execute()
            auto = case in ("L0", "L1", "L2", "recovery")
            manual = case in ("L3", "declared", "rename")
            assert (p.returncode == 0) == (auto or manual), (case, p.stderr, p.stdout)
            assert merged.exists() == auto, case
            state = inspect(json.loads(path.read_text()))["state"]
            assert (
                state["closed"] == auto and (state["phase"] == "merged") == auto
            ), case
            if case == "L3":
                merged.touch()
                data = dict(generation=1, commit="b" * 40)
                manual_request = dict(
                    v=1, revision=len(events), id="manual", action="merge", data=data
                )
                assert writer(manual_request) != 0
                data["human_approval"] = "0" * 40
                assert writer(manual_request) != 0
                data["human_approval"] = "1" * 40
                assert writer(manual_request) == 0
                assert inspect(json.loads(path.read_text()))["state"]["closed"]
            if auto:
                assert execute().returncode == 0, case
            results[case] = "merged" if auto else "manual" if manual else "rejected"
    print(json.dumps(results, sort_keys=True))


if __name__ == "__main__":
    if Path(sys.argv[0]).name == "gh":
        print(json.dumps(fake(sys.argv[1:])))
    else:
        run()
