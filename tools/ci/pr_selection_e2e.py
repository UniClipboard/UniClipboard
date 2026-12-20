#!/usr/bin/env python3
"""Exercise real Git merge previews, Go discovery and runtime ownership without a remote."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory

from pr_changes import ROOT


def exercise(repo):
    env = dict(os.environ, GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
               GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid",
               GITHUB_STEP_SUMMARY="", GITHUB_RUN_ID="12", GITHUB_RUN_ATTEMPT="1")
    env.pop("GITHUB_OUTPUT", None)

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repo, env=env, text=True, timeout=30).strip()

    git("clone", "-q", "--local", "--shared", str(ROOT), ".")
    revision = git("rev-parse", "HEAD")
    # Include pending selector edits for local replay before committing them.
    for path in ("tools/ci", ".github/workflows"):
        shutil.copytree(ROOT / path, repo / path, dirs_exist_ok=True)
    git("add", "--", "tools/ci", ".github/workflows")
    base = git("commit-tree", git("write-tree"), "-p", revision, "-m", "baseline")
    git("checkout", "--detach", "-q", base)
    plan = repo.parent / "plan.json"
    results = {}
    manifest = "tools/ci/pr_owners.json"
    schema = "app/mac/Sources/SettingsSchema/Resources/validation-cases.json"
    source = "app/desktop/internal/desktopui/view.go"

    def evaluate(name, path, wanted=(), *, replacement=None, rejected=""):
        git("checkout", "--detach", "-q", base)
        file = repo / path
        if replacement is None:
            replacement = file.read_text() + "\n"
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(replacement)
        git("add", "--", path)
        tree = git("write-tree")
        head = git("commit-tree", tree, "-p", base, "-m", "feature")
        candidate = git("commit-tree", tree, "-p", base, "-p", head, "-m", "preview")
        git("checkout", "-q", "--detach", candidate)
        python = [sys.executable, "-B"]
        subprocess.run([*python, "tools/ci/pr_changes.py", "--pull-request", "--base", base, "--pr-head", head,
                        "--head", candidate, "--changed-files", "1", "--plan", plan],
                       env=env, cwd=repo, check=True, timeout=30, stdout=subprocess.DEVNULL)
        run = subprocess.run([*python, "tools/ci/pr_evidence.py", "inventory", plan],
                             env=env, cwd=repo, timeout=180, capture_output=True, text=True)
        data = json.loads(plan.read_text())
        if rejected:
            if not run.returncode or rejected not in run.stderr:
                raise AssertionError((name, run.returncode, run.stderr[-600:]))
            results[name] = rejected
            return
        if run.returncode:
            raise AssertionError((name, run.stderr[-600:]))
        proposed = data["proposal"]
        observed = {p.split("/", 3)[-1] for p in proposed["affected"]}
        if not set(wanted) <= observed or data["candidate"] != candidate:
            raise AssertionError((name, set(wanted) - observed, proposed))
        results[name] = dict(candidate=candidate, scope=proposed["level"], affected=sorted(observed))

    evaluate("schema", schema, ["plugin/settings"])
    evaluate("recorder", source, ["tools/uipreview/cmd/recorder"])
    evaluate("go-build", "plugins/examples/linkpreview/main.go", ["engine"])
    evaluate("smoke-binary", "plugins/examples/loopback/cmd/plugin/main.go", ["job:desktop-e2e"])
    evaluate("service", "app/service/cmd/unic/cli.go", ["job:headless", "job:desktop-e2e", "e2e/cli"])
    evaluate("embed", "app/desktop/internal/i18n/locales.json", ["app/desktop/build", "app/desktop/internal/i18n"])
    evaluate("new-package", "tools/newpkg/public.go", ["tools/newpkg"], replacement="package newpkg\n")
    original = (repo / manifest).read_text()
    for name, key, rejection in (
        ("orphan", "plugin/settings", "missing test owner"),
        ("resource", schema, "missing runtime input"),
        ("binary", "app/service/cmd/unicd", "missing executable"),
        ("job", "job:headless", "missing job"),
    ):
        evaluate(name, manifest, replacement=original.replace('"' + key + '"', '"' + key + '-gone"'),
                 rejected=rejection)
    evidence = ROOT / ".artifacts/0074" / revision
    evidence.mkdir(exist_ok=True, parents=True)
    (evidence / "selection-e2e.json").write_text(json.dumps(results, indent=2))
    print(f"Verified {len(results)} ownership previews in {evidence}")


if __name__ == "__main__":
    with TemporaryDirectory() as directory:
        checkout = Path(directory) / "repo"
        checkout.mkdir()
        exercise(checkout)
