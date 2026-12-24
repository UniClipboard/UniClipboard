#!/usr/bin/env python3
"""Run the release workflows against a temporary GitHub CLI."""

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

from prepare_release_test import ROOT, load_yaml, run_bash, workflow_on, workflow_step

REPO = "UniClipboard/UniClipboard"
WORKFLOWS = ROOT / ".github/workflows"


def exercise(root):
    shutil.copyfile(Path(__file__).with_name("github_fixture.py"), root / "gh")
    (root / "gh").chmod(0o755)
    (root / "tools").symlink_to(ROOT / "tools")
    env = {
        "PATH": f"{root}:{os.environ['PATH']}",
        "UNIC_GITHUB_FIXTURE": str(root),
        "GITHUB_REPOSITORY": REPO,
        "GH_TOKEN": "fixture",
    }
    state_path = root / "state.json"
    workflow = load_yaml(WORKFLOWS / "release-issue-notices.yml")
    triggers = workflow_on(workflow)
    assert set(triggers["release"]["types"]) == {"published", "released"}
    notify = workflow_step(workflow, "notify", "Notify source issues")["run"]
    publishers = {
        "release-desktop": ("deliver", "github-page/github-receipt.json"),
        "release-android": ("deliver", "github-page/github-receipt.json"),
        "release-ios": ("deliver", "github-receipt.json"),
        "promote-ios-stable": ("promote", "ios-github-receipt.json"),
        "release-cli": ("publish", "npm/release-manifest.json"),
    }
    for name, (job, receipt) in publishers.items():
        platform = "ios" if name.startswith("promote") else name.split("-")[1]
        tag = f"{platform}/v2.7.0-build.9"
        path = root / "dist" / receipt
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps({"tag": tag, "version": "2.7.0", "build_number": 9}))
        step = workflow_step(load_yaml(WORKFLOWS / f"{name}.yml"), job, "Dispatch release issue notices")
        run_bash(root, step["run"], env)
        event = json.loads(state_path.read_text())["dispatch"]
        assert event["event_type"] in triggers["repository_dispatch"]["types"]
        assert event["client_payload"]["tag"] == tag

    tag = "desktop/v2.7.0-build.9"
    local = {"nameWithOwner": REPO}
    release = {
        "id": 77,
        "tag_name": tag,
        "draft": True,
        "prerelease": True,
        "html_url": f"https://github.com/{REPO}/releases/tag/{tag}",
        "body": f"""### Features
- Add support (#3492) (#11) and https://github.com/{REPO}/pull/22
- See [#12](https://github.com/other/project/issues/12), other/project#13, `#14`
- Fix https://github.com/{REPO}/issues/15
### 修复
- 修复（#3492）
## New Contributors
- First contribution in https://github.com/{REPO}/pull/16""",
    }
    nodes = {
        str(n): {
            "__typename": "Issue",
            "number": n,
            "repository": local,
            "author": {"login": f"user{n}"},
            "labels": {"nodes": []},
            "title": "测试" if n == 3489 else "Bug",
        }
        for n in (11, 15, 17, 3489)
    }
    nodes["3489"]["labels"] = {"nodes": [{"name": "enhancement"}]}
    nodes["15"]["labels"] = {"nodes": [{"name": "bug"}]}
    nodes["3492"] = {
        "__typename": "PullRequest",
        "merged": True,
        "body": "Refs #3489, #11 (see also #20)\nSee also #20\n<!-- Fixes #21 -->\nRefs other/repo#23",
        "closingIssuesReferences": {
            "nodes": [{**nodes["17"]}, {"number": 18, "repository": {"nameWithOwner": "other/repo"}}]
        },
    }
    nodes["22"] = {"__typename": "PullRequest", "merged": False, "body": "Fixes #24"}
    state = {"release": release, "nodes": nodes, "comments": {}}

    def run(failure=""):
        state_path.write_text(json.dumps(state))
        try:
            run_bash(root, notify, {**env, "TAG": tag})
        except subprocess.CalledProcessError as error:
            if not failure or failure not in error.stderr:
                raise RuntimeError(error.stderr) from error
        else:
            assert not failure
        state.update(json.loads(state_path.read_text()))

    run("HTTP 404")
    assert not state["comments"]
    state["release"]["draft"] = False
    state["transient"] = True
    state["fail"] = "15"
    run("HTTP 403")
    assert not state["transient"] and len(state["comments"]["11"]) == 1
    del state["fail"]
    run()
    run()
    expected = {"11", "15", "17", "3489"}
    assert set(state["comments"]) == expected
    for number, comments in state["comments"].items():
        assert len(comments) == 1
        preview = comments[0]["body"]
        assert f"@user{number}" in preview and release["html_url"] in preview
        assert ("测试" if number == "3489" else "test") in preview
    state["release"]["prerelease"] = False
    run()
    run()
    for number, comments in state["comments"].items():
        assert len(comments) == 2
        stable = comments[1]["body"]
        assert ("正式版" if number == "3489" else "stable") in stable
        assert release["html_url"] in stable
    assert "fix" in state["comments"]["15"][1]["body"]
    assert "功能" in state["comments"]["3489"][1]["body"]
    desktop_comments = state["comments"]
    tag = "ios/v3.8.0-build.262"
    state["release"].update(
        id=78,
        tag_name=tag,
        prerelease=True,
        body="### Fixes\n- Fix #15",
        html_url=f"https://github.com/{REPO}/releases/tag/{tag}",
    )
    state["comments"] = {}
    run()
    assert set(state["comments"]) == {"15"}
    assert "TestFlight" in state["comments"]["15"][0]["body"]
    return {"publishers": list(publishers), "comments": desktop_comments, "ios": state["comments"]}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--receipt", type=Path, required=True)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        result = exercise(Path(tmp))
    result["revision"] = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    args.receipt.parent.mkdir(parents=True, exist_ok=True)
    args.receipt.write_text(json.dumps(result, indent=2, ensure_ascii=False) + "\n")
    print("PASS release issue notices", args.receipt)
