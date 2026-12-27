#!/usr/bin/env python3
"""Exercise the package workflow's classifier against real merge previews."""

import json
import os
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/ci"))
from pr_changes import load_yaml, workflow_on  # noqa: E402

WORKFLOW = ".github/workflows/package-acceptance.yml"
DISPATCH = ".github/workflows/dispatch-package-releases.yml"
WINDOWS = "packaging/windows/installer.nsi"
MAC = "packaging/macos/dmg-background.svg"
LINUX = "packaging/linux/AppRun"
ALL = {"darwin", "windows", "linux"}


def main():
    workflow = load_yaml(ROOT / WORKFLOW)
    jobs = workflow["jobs"]
    script = next(step["run"] for step in jobs["changes"]["steps"] if step.get("id") == "classify")
    results = {}
    with TemporaryDirectory() as tmp:
        repo = Path(tmp)

        def git(*args):
            return subprocess.check_output(["git", *args], cwd=repo, text=True).strip()

        git("init", "-q")
        git("config", "user.name", "Fixture")
        git("config", "user.email", "fixture@example.invalid")
        (repo / WINDOWS).parent.mkdir(parents=True)
        (repo / WINDOWS).write_text("original")
        git("add", ".")
        git("commit", "-qm", "base")
        base = git("rev-parse", "HEAD")
        (repo / "tools").symlink_to(ROOT / "tools")

        def check(name, paths, expected, already_merged=None, invocation=None, **overrides):
            git("checkout", "-q", "--detach", base)
            for path in paths:
                target = repo / path
                target.parent.mkdir(parents=True, exist_ok=True)
                if path == MAC and WINDOWS in paths:
                    (repo / WINDOWS).rename(target)
                elif path != WINDOWS or MAC not in paths:
                    target.write_text("changed")
            git("add", "--", *paths)
            git("commit", "-qm", "feature")
            head = git("rev-parse", "HEAD")
            git("checkout", "-q", "--detach", base)
            if already_merged:
                (repo / already_merged).write_text("changed")
                git("add", already_merged)
                git("commit", "-qm", "same change on target branch")
            git("merge", "--no-ff", "-qm", "preview", head)
            output = repo / "output"
            output.write_text("")
            env = dict(os.environ, GITHUB_OUTPUT=str(output))
            if invocation:
                # Manual and reusable runs have no verified PR path set.
                if invocation not in workflow_on(workflow):
                    raise AssertionError(f"missing packaging trigger {invocation}")
                subprocess.run(["bash", "-eo", "pipefail", "-c", script], cwd=repo, env=env, check=True)
            else:
                # Exercise the classifier directly with a real merge preview.
                subprocess.run([
                    sys.executable, "tools/ci/pr_changes.py",
                    "--base", overrides.get("PR_BASE_SHA", git("rev-parse", "HEAD^1")),
                    "--head", overrides.get("HEAD_SHA", git("rev-parse", "HEAD")),
                    "--pr-head", overrides.get("PR_HEAD_SHA", head),
                    "--package-count", overrides.get("CHANGED_FILES", str(len(paths))),
                    "--github-output", str(output),
                ], cwd=repo, env=env, check=True)
            flags = dict(line.split("=", 1) for line in output.read_text().splitlines())
            targets = [row["target"] for row in json.loads(flags["native_matrix"])]
            if flags["run_linux"] == "true":
                targets.extend(row["target"] for row in jobs["linux"]["strategy"]["matrix"]["include"])
            wanted = {
                f"{platform}-{arch}"
                for platform in expected
                for arch in ("arm64", "amd64")
            }
            if sorted(targets) != sorted(wanted):
                raise AssertionError((name, targets, wanted))
            results[name] = targets

        legacy = "e2e/release/legacy_desktop_offer_test.py"
        if "pull_request" in workflow_on(workflow):
            raise AssertionError("packaging must not run independently on PRs")
        steps = jobs["github-release"]["steps"]
        if not any(legacy in step.get("run", "") for step in steps):
            raise AssertionError(f"packaging workflow excludes its own test {legacy}")
        check("legacy-offer", [legacy], ALL)
        check("3267", [DISPATCH, "docs/architecture/releases.md"], set())
        check("mixed", [DISPATCH, WINDOWS, LINUX], {"windows", "linux"})
        check("rename", [WINDOWS, MAC], {"windows", "darwin"}, CHANGED_FILES="1")
        check(
            "rename-with-divergent-base",
            [WINDOWS, MAC, "packaging/tools.json"],
            ALL,
            already_merged="packaging/tools.json",
            CHANGED_FILES="2",
        )
        check("shared", [DISPATCH, "packaging/tools.json"], ALL)
        check("unknown", [DISPATCH, "unknown"], ALL)
        check("incomplete", [DISPATCH], ALL, CHANGED_FILES="2")
        check("missing-count", [DISPATCH], ALL, CHANGED_FILES="")
        check("wrong-checkout", [DISPATCH], ALL, HEAD_SHA=base)
        check("wrong-head", [DISPATCH], ALL, PR_HEAD_SHA=base)
        check("wrong-base", [DISPATCH], ALL, PR_BASE_SHA="0" * 40)
        check("manual", [DISPATCH], ALL, invocation="workflow_dispatch")
        check("reusable", [DISPATCH], ALL, invocation="workflow_call")

    report = ROOT / ".cache/product-dispatch-e2e/package-scope.json"
    report.parent.mkdir(parents=True, exist_ok=True)
    report.write_text(json.dumps(results, indent=2) + "\n")
    print(report)


if __name__ == "__main__":
    main()
