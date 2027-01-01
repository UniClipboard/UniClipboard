#!/usr/bin/env python3
"""Replay daily Alpha planning and the merge gate against an isolated Git fixture."""

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
TOOL = ROOT / "tools/release/prepare_release.py"
REPO = "UniClipboard/UniClipboard"
PREVIOUS = {
    "desktop": ("2.4.7", 6, False),
    "ios": ("3.5.7", 239, False),
    "android": ("3.6.0", 239, True),
}
EXPECTED = {"desktop": "v2.5.0-build.1", "ios": "v3.6.0-build.240", "android": "v3.6.0-build.240"}


def exercise(directory):
    repo = directory / "repo"
    repo.mkdir()
    metadata = repo / "release/products.toml"
    metadata.parent.mkdir()
    shutil.copyfile(ROOT / "release/products.toml", metadata)
    response = directory / "github.json"
    merge_log = directory / "merge.json"
    fake = directory / "gh"
    fake.write_text('''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
args = sys.argv[1:]
data = json.loads(Path(os.environ["DAILY_ALPHA_FIXTURE"]).read_text())
if args[0] == "api":
    endpoint = next(arg for arg in args if "repos/" in arg)
    if "/releases?" in endpoint:
        result = [data["releases"]]
    elif "/commits/" in endpoint and "/pulls?" in endpoint:
        result = [data["merged"]]
    elif "/pulls?" in endpoint:
        result = [data.get("pulls", [])]
    elif "/matching-refs/" in endpoint:
        result = [[]]
    elif "/actions/runs?" in endpoint:
        result = [{"workflow_runs": data["checks"]}]
    else:
        raise AssertionError(args)
elif args[:2] == ["run", "list"]:
    result = data.get("runs", {}).get(args[args.index("--workflow") + 1], [])
elif args[:2] == ["pr", "view"]:
    result = data["pr"]
elif args[:2] == ["pr", "merge"]:
    Path(os.environ["DAILY_ALPHA_MERGE_LOG"]).write_text(json.dumps(args))
    result = {}
else:
    raise AssertionError(args)
print(json.dumps(result))
''', encoding="utf-8")
    fake.chmod(0o755)
    env = {**os.environ, "PATH": f"{directory}{os.pathsep}{os.environ['PATH']}",
           "UNIC_RELEASE_SOURCE_ROOT": str(repo), "DAILY_ALPHA_FIXTURE": str(response),
           "DAILY_ALPHA_MERGE_LOG": str(merge_log)}

    def command(*args, check=True):
        result = subprocess.run(args, cwd=repo, env=env, text=True, capture_output=True, timeout=20)
        if check and result.returncode:
            raise RuntimeError(result.stderr)
        return result

    def commit(message):
        command("git", "add", ".")
        command("git", "-c", "commit.gpgsign=false", "commit", "-m", message)
        return command("git", "rev-parse", "HEAD").stdout.strip()

    command("git", "init", "-b", "main")
    command("git", "config", "user.name", "Release fixture")
    command("git", "config", "user.email", "release@example.test")
    data = {"releases": []}
    for platform, (version, build, prerelease) in PREVIOUS.items():
        command(sys.executable, str(TOOL), "bump", "--platform", platform, "--channel", "alpha",
                "--version", version, "--build-number", str(build))
        tag = f"{platform}/v{version}-build.{build}"
        data["releases"].append({"tag_name": tag, "draft": False, "prerelease": prerelease,
                                 "published_at": "2026-12-01T00:00:00Z"})
    base = commit("previous published product builds")
    for release in data["releases"]:
        command("git", "tag", "-a", release["tag_name"], "-m", "Published build")
    data["releases"].append({"tag_name": "desktop/v4.0.0-build.1", "draft": True,
                             "prerelease": True, "published_at": None})

    def plan(platform):
        response.write_text(json.dumps(data), encoding="utf-8")
        output = command(sys.executable, str(TOOL), "plan", "--daily-alpha",
                         "--repo", REPO, "--channel", "alpha", "--platform", platform).stdout
        return json.loads(output)

    cases = {
        "docs-and-tests": (["docs/notes.md", "engine/content_test.go"], set()),
        "desktop-only": (["app/desktop/internal/settings.go"], {"desktop"}),
        "ios-only": (["app/ios/Unic/Chrome.swift"], {"ios"}),
        "android-only": (["app/android/host/src/main/java/app/uniclipboard/engine/UnicEngineHost.kt"], {"android"}),
        "android-ui": (["app/android/src/main/java/HistoryCards.kt"], {"android"}),
        "mobile-shared": (["app/mobile/locales/en/common.json"], {"ios", "android"}),
        "engine-shared": (["internal/store/entry.go"], set(PREVIOUS)),
    }
    evidence = {}
    for case, (files, expected_platforms) in cases.items():
        command("git", "switch", "-C", "fixture", base)
        for filename in files:
            path = repo / filename
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture\n", encoding="utf-8")
        head = commit(case)
        decisions = {platform: plan(platform) for platform in PREVIOUS}
        actual = {platform: decision["identity"] for platform, decision in decisions.items() if "identity" in decision}
        assert actual == {platform: EXPECTED[platform] for platform in expected_platforms}, decisions
        evidence[case] = {platform: decision.get("identity", decision.get("skip_reason"))
                          for platform, decision in decisions.items()}

    data["pulls"] = [{"number": 12, "head": {"repo": {"full_name": REPO},
                                             "ref": "release/mobile-alpha-v3.6.0-build.240"}}]
    assert "#12" in plan("ios")["skip_reason"]
    data.pop("pulls")
    data["runs"] = {"release-android.yml": [{"status": "in_progress", "headBranch": "main"}]}
    assert "active" in plan("android")["skip_reason"]
    data.pop("runs")
    data["releases"][0]["prerelease"] = True
    assert plan("desktop")["identity"] == "v2.4.7-build.7"
    evidence["in-flight"] = "existing joint mobile PR and active Android run both blocked preparation"
    evidence["desktop-alpha"] = "v2.4.7-build.7"

    branch = f"release/ios-alpha-{EXPECTED['ios']}"
    pr = f"https://github.com/{REPO}/pull/42"
    data["checks"] = [
        {"path": f".github/workflows/{path}.yml", "head_sha": head, "head_branch": branch,
         "id": index, "status": "completed", "conclusion": "success", "html_url": f"{pr}/checks"}
        for index, path in enumerate(("pr-checks", "release-checks"), 1)
    ]
    data["pr"] = {"headRefOid": head, "headRefName": branch, "baseRefName": "main", "state": "OPEN",
                  "isDraft": False, "isCrossRepository": False, "reviewDecision": ""}
    merge = (sys.executable, str(TOOL), "merge-daily-alpha", "--repo", REPO,
             "--pr", "42", "--branch", branch, "--head", head)

    for target, field, invalid, message in (
        (data["checks"][0], "conclusion", "failure", "pr-checks.yml concluded failure"),
        (data["checks"][1], "conclusion", "skipped", "release-checks.yml concluded skipped"),
        (data["pr"], "headRefOid", base, "PR cannot be merged"),
        (data["pr"], "baseRefName", "other", "PR cannot be merged"),
        (data["pr"], "isCrossRepository", True, "PR cannot be merged"),
        (data["pr"], "isDraft", True, "PR cannot be merged"),
        (data["pr"], "reviewDecision", "CHANGES_REQUESTED", "PR cannot be merged"),
    ):
        original = target[field]
        target[field] = invalid
        response.write_text(json.dumps(data), encoding="utf-8")
        result = command(*merge, check=False)
        assert result.returncode and message in result.stderr and not merge_log.exists(), result.stderr
        target[field] = original

    response.write_text(json.dumps(data), encoding="utf-8")
    command(*merge)
    assert json.loads(merge_log.read_text(encoding="utf-8")) == [
        "pr", "merge", "42", "--repo", REPO, "--auto", "--merge", "--match-head-commit", head,
    ]
    evidence["merge-gate"] = "failed checks and changed head blocked merge; passing checks requested merge at the pinned head"
    # The next release must still notice the code that landed after acceptance.
    # The prior tag points at the prepared release, even after a squash.
    command("git", "switch", "-c", branch, base)
    command(sys.executable, str(TOOL), "bump", "--platform", "ios", "--channel", "alpha",
            "--version", "3.6.0", "--build-number", "240")
    pinned = commit("pinned iOS release metadata")
    tag = "ios/v3.6.0-build.240"
    command("git", "tag", tag, pinned)
    command("git", "switch", "fixture")
    command("git", "merge", "--squash", branch)
    squash = commit("squash the release PR")
    data["releases"].append({"tag_name": tag, "draft": False, "prerelease": True,
                              "published_at": "2026-12-02T00:00:00Z"})
    data["merged"] = [dict(merged_at="2026-12-02T00:00:00Z", merge_commit_sha=squash,
                           head=dict(sha=pinned, ref=branch, repo=dict(full_name=REPO)),
                           base=dict(ref="main", repo=dict(full_name=REPO)))]
    decision = plan("ios")
    assert decision["identity"] == "v3.6.0-build.241" and decision["previous_tag"] == tag, decision
    evidence["after-squash"] = dict(pinned=pinned, merged=squash, following=decision["identity"])
    return evidence


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--receipt", type=Path, required=True)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="unic-daily-alpha-") as temporary:
        results = exercise(Path(temporary))
    args.receipt.write_text(json.dumps(results, indent=2, sort_keys=True) + "\n", encoding="utf-8")
