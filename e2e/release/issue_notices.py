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
        "CODEX_API_KEY": "",
        "CODEX_API_ENDPOINT": "https://fixture.invalid/v1/responses",
        "CODEX_MODEL": "fixture-model",
    }
    (root / ".github").symlink_to(ROOT / ".github")
    state_path = root / "state.json"
    workflow = load_yaml(WORKFLOWS / "release-issue-notices.yml")
    triggers = workflow_on(workflow)
    assert set(triggers["release"]["types"]) == {"published", "released"}
    notify = workflow_step(workflow, "notify", "Notify source issues")["run"]
    publishers = {
        "release-desktop": ("deliver", "github-page/github-receipt.json"),
        "release-android": ("deliver", "github-page/github-receipt.json"),
        "release-cli": ("publish", "npm/release-manifest.json"),
    }
    # The iOS publisher uses a dedicated token. GitHub emits the release event
    # itself, so a repository_dispatch would run the same notification twice.
    for name, job, step_name in (
        ("release-ios", "deliver", "Publish signed IPA"),
        ("promote-ios-stable", "promote", "Upgrade GitHub Release to Stable"),
    ):
        publisher = load_yaml(WORKFLOWS / f"{name}.yml")
        delivery = publisher["jobs"][job]
        assert delivery["environment"] == "Production"
        assert delivery["permissions"]["contents"] == "read"
        assert workflow_step(publisher, job, step_name)["env"]["GH_TOKEN"] == "${{ secrets.IOS_RELEASE_TOKEN }}"
        assert all(step.get("name") != "Dispatch release issue notices" for step in delivery["steps"])
        checkouts = [s["with"] for s in delivery["steps"] if s.get("uses", "").startswith("actions/checkout@")]
        assert checkouts[0]["ref"] == "${{ github.sha }}" and checkouts[0]["sparse-checkout"] == "tools"
        assert checkouts[1]["path"] == "candidate-source"
        assert all(step["persist-credentials"] is False for step in checkouts)
        assert delivery["env"]["UNIC_RELEASE_SOURCE_ROOT"] == "${{ github.workspace }}/candidate-source"
        if name == "release-ios":
            assert checkouts[1]["ref"] == "${{ needs.build.outputs.source_sha }}"
            assert "publisher-access" in publisher["jobs"]["release-gate"]["needs"]
            assert "release-gate" in publisher["jobs"]["build"]["needs"]
            assert "IOS_RELEASE_TOKEN" not in json.dumps(publisher["jobs"]["build"])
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
    result = {"publishers": list(publishers), "comments": desktop_comments, "ios": state["comments"]}

    # Execute the production command with a disposable tagged docs tree.
    tag = release["tag_name"]
    state["release"] = {**release, "draft": False, "body": "- Quick Panel (#3492)"}
    state["nodes"]["3492"]["body"] = "Refs #3489"
    state["nodes"]["3492"]["closingIssuesReferences"]["nodes"] = []
    state["nodes"]["3489"].update(title="怎么打开快捷面板的双击粘贴？", body="private-body-marker")
    page = root / "release-docs/docs-site/content/docs/zh/core-features/quick-panel.mdx"
    page.parent.mkdir(parents=True)
    instruction = "要用鼠标直接粘贴，请在 **设置 → 快捷面板 → 面板行为 → 双击行为** 中选择 **粘贴并关闭**。"
    page.write_text(f"---\ntitle: 快捷面板\n---\n## 双击粘贴\n\n{instruction}\n")
    fake = root / "curl"
    fake.write_text("""#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
request = json.load(sys.stdin)
assert request["model"] == "fixture-model" and not request["store"]
assert "GH_TOKEN" not in os.environ and "private-body-marker" not in request["input"]
assert "快捷面板" in request["input"] and "粘贴并关闭" in request["input"]
assert "fixture.invalid" in sys.argv[-1] and "fixture-key" not in str(sys.argv)
with Path("calls").open("a") as log:
    print("call", file=log)
mode = Path("mode").read_text()
if mode == "timeout":
    sys.exit(28)
answer = {"ok": "1", "unknown": "42", "skip": "0", "unsafe": "@someone https://invalid.example"}[mode]
print(json.dumps({"status":"completed", "output":[{"type":"message",
    "content":[{"type":"output_text", "text":answer}]}]}))
""")
    fake.chmod(0o755)
    env["CODEX_API_KEY"] = "fixture-key"
    baseline = desktop_comments["3489"][0]["body"]
    for mode in ("timeout", "unknown", "skip", "unsafe", "ok"):
        (root / "mode").write_text(mode)
        state["comments"] = {}
        run()
        body = state["comments"]["3489"][0]["body"]
        if mode != "ok":
            assert body == baseline, mode
    assert (
        instruction in body and "https://preview.docs.uniclipboard.app/zh/core-features/quick-panel" in body
    )
    assert baseline.split("\n")[0] in body and body.endswith("<!-- unic-release:77:preview -->")
    run()
    assert len((root / "calls").read_text().splitlines()) == 5
    result["guidance"] = body
    return result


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
