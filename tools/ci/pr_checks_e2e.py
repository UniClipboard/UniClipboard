#!/usr/bin/env python3
"""Run the PR workflow's detection and result steps in disposable Git previews."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
from tempfile import TemporaryDirectory

from pr_changes import ROOT, load_yaml

WORKFLOW = ROOT / ".github/workflows/pr-checks.yml"
VIEW = "app/desktop/internal/desktopui/live.go"
KIT = "app/desktop/internal/desktopkit/button.go"
PAGE = "docs/architecture/desktop-runtime.md"
CASE = "app/desktop/e2e/cases/sheet-motion.txtar"
DESKTOP = "lint test desktop_ui full_designspec desktop_idle_memory"
FULL = DESKTOP + " desktop_e2e headless unicd_memory"


def exercise(repo, results):
    jobs = load_yaml(WORKFLOW)["jobs"]
    detect = next(s["run"] for s in jobs["changes"]["steps"] if s.get("id") == "classify")
    # Only the branch-rules response is synthetic. Never contact GitHub from a fixture.
    detect = 'gh() { printf "%s\\n" "$RULES"; }\n' + detect
    required = set(jobs["changes"]["outputs"])
    output, summary, plan = (repo / n for n in ("outputs", "summary", "pr-checks-plan.json"))

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repo, text=True, timeout=15).strip()

    def put(path, data="changed"):
        file = repo / path
        file.parent.mkdir(parents=True, exist_ok=True)
        if data is None:
            file.unlink()
        elif isinstance(data, bytes):
            file.write_bytes(data)
        else:
            file.write_text(data)

    git("init", "-q")
    git("config", "user.name", "Fixture")
    git("config", "user.email", "fixture@example.invalid")
    for path in (VIEW, KIT, PAGE, "engine/options.go", "bindings/go.mod", "bindings/code.go"):
        put(path, "original")
    put("go.mod", "module example.org/checks\n")
    put("docs/architecture/nested/page.md", "nested")
    put("docs/architecture/link.md", "regular")
    desktop = Path("app/desktop")
    shutil.copytree(ROOT / desktop / "e2e/cases", repo / desktop / "e2e/cases")
    for path in ("e2e/run.py", "e2e/acceptance_test.go", "internal/desktopui/acceptance_test.go",
                 "internal/quickpanel/acceptance_test.go", "cmd/unic-desktop/acceptance_test.go",
                 "boardui/e2e/acceptance_test.go", "internal/desktopkit/acceptance_test.go"):
        put(str(desktop / path), (ROOT / desktop / path).read_bytes())
    put("tools/ci/pr_changes.py", (ROOT / "tools/ci/pr_changes.py").read_bytes())
    for name in ("pr-checks.yml", "docs-check.yml", "check-linux-metadata.yml", "release-checks.yml"):
        put(".github/workflows/" + name, (WORKFLOW.parent / name).read_bytes())
    git("add", ".")
    git("commit", "-qm", "base")
    base = git("rev-parse", "HEAD")

    def preview(changes, *, mode=False, link=False, replace=None):
        git("checkout", "-q", "--detach", base)
        for path, value in changes.items():
            put(path, value)
        if mode:
            (repo / PAGE).chmod(0o755)
        if link:
            (repo / PAGE).unlink()
            (repo / PAGE).symlink_to("link.md")
        if changes:
            git("add", "-A", "--", *changes)
        head = git("commit-tree", git("write-tree"), "-p", base, "-m", "feature")
        count = git("diff", "--name-only", "-M", "-z", base, head).count("\0")
        if replace:
            git("restore", "--staged", "--worktree", "--source", base, "--", *changes)
            for path, value in replace.items():
                put(path, value)
            git("add", "-A", "--", *replace)
        candidate = git("commit-tree", git("write-tree"), "-p", base, "-p", head, "-m", "preview")
        git("checkout", "-q", "--detach", candidate)
        return dict(HEAD_SHA=candidate, PR_BASE_SHA=base, PR_HEAD_SHA=head, CHANGED_FILES=str(count))

    def check(name, event, expected, *, extra="", **overrides):
        env = dict(PATH=os.environ["PATH"], HOME=str(repo), RUNNER_TEMP=str(repo), EVENT_NAME="pull_request",
                   GITHUB_REPOSITORY="owner/project", GITHUB_RUN_ID="42", GITHUB_RUN_ATTEMPT="2",
                   PR_BASE_REF="main", GROUP_BASE=base, PUSH_BEFORE=base, GITHUB_OUTPUT=str(output),
                   GITHUB_STEP_SUMMARY=str(summary), RULES="[]", PYTHONDONTWRITEBYTECODE="1", **event)
        env.update(overrides)
        output.write_text("")
        summary.write_text("")
        plan.unlink(missing_ok=True)
        run = subprocess.run(["bash", "-eo", "pipefail", "-c", detect], cwd=repo, env=env,
                             text=True, capture_output=True, timeout=30)
        if expected is None:
            if not run.returncode or plan.exists():
                raise AssertionError(f"{name} accepted an invalid event")
            results[name] = "rejected"
            return
        if run.returncode:
            raise AssertionError((name, run.stderr[-600:]))
        lines = output.read_text().splitlines()
        flags = dict(line.split("=", 1) for line in lines)
        wanted = set(expected.split())
        wanted.add("preflight" if env["RULES"] != "[]" else "integration")
        enabled = {key for key, value in flags.items() if value == "true"}
        if len(flags) != len(lines) or set(flags) != required or enabled != wanted:
            raise AssertionError((name, flags, wanted))
        if flags["desktop_e2e_extra_cases"] != extra:
            raise AssertionError((name, flags["desktop_e2e_extra_cases"], extra))
        report = json.loads(plan.read_text())
        if report["outputs"] != flags or report["candidate"] != env["HEAD_SHA"] or not summary.stat().st_size:
            raise AssertionError(f"{name} has stale or missing evidence")
        if set(report["jobs"]) != set(jobs) or "FORGED" in summary.read_text().splitlines():
            raise AssertionError(f"{name} has incomplete or unsafe summary")
        results[name] = report
        return report

    for path, expected in (
        (".golangci-strict.yml", "lint"),
        ("tools/ci/install-cjk-fonts.sh", "test desktop_ui full_designspec"),
        ("e2e/cli/plugin_install_e2e_test.go", "lint test headless"),
        ("cmd/unic-relay/main.go", "lint test"),
        ("bindings/code.go", ""),
        ("tools/ci/unknown.sh", FULL),
        (".github/workflows/desktop-designspec.yml", "full_designspec"),
    ):
        check(path, preview({path: "edit"}), expected)
    planner = "tools/ci/pr_changes.py"
    check("planner", preview({planner: (ROOT / planner).read_text() + "\n"}), FULL)
    direct = DESKTOP + " desktop_e2e desktop_race_only"
    root = DESKTOP + " desktop_e2e"
    check("component", preview({KIT: "edit"}), DESKTOP + " desktop_race_only")
    check("component-page", preview({KIT: "edit", PAGE: "edit"}), direct)
    check("mixed", preview({VIEW: "edit", PAGE: "edit", "engine/options.go": "edit"}), FULL)
    check("rename", preview({VIEW: None, "cmd/moved.go": "original"}), root)
    check("binary", preview({VIEW: "edit", PAGE: b"a\0b"}), root)
    check("mode", preview({VIEW: "edit", PAGE: "edit"}, mode=True), root)
    check("symlink", preview({VIEW: "edit", PAGE: "edit"}, link=True), root)
    for name, path, value in (("add", "docs/architecture/new.md", "new"),
                              ("delete", PAGE, None), ("nested", "docs/architecture/nested/page.md", "edit")):
        check(name, preview({VIEW: "edit", path: value}), root)
    check("rename-page", preview({VIEW: "edit", PAGE: None, "docs/architecture/b.md": "original"}), root)
    check("empty", preview({}), "")
    check("late-path", preview({**{f"docs/{i}.md": "x" for i in range(3100)}, "tools/extra.go": "x"}),
          "lint test")
    check("special-path", preview({"docs/tab\t|\nFORGED\n<details>.md": "x"}), "")
    case = (repo / CASE).read_text() + "\n"
    check("removed-registered", preview({CASE: None}), None)
    check("extra", preview({CASE: case}), "desktop_e2e desktop_idle_memory", extra="sheet-motion")
    check("divergent", preview({CASE: case}, replace={VIEW: "edit"}), FULL, extra="sheet-motion")
    event = preview({VIEW: "edit", PAGE: "edit", CASE: case})
    check("desktop-page", event, direct, extra="sheet-motion")
    check("count", event, FULL, CHANGED_FILES="", extra="sheet-motion")
    check("queue", event, root, RULES='[{"type":"merge_queue"}]', extra="sheet-motion")
    check("group", event, root, EVENT_NAME="merge_group", extra="sheet-motion")
    check("wrong-base", event, None, PR_BASE_SHA=event["PR_HEAD_SHA"])
    check("wrong-head", event, None, PR_HEAD_SHA=base)
    check("wrong-checkout", event, None, HEAD_SHA=base)
    check("bad-rules", event, None, RULES="null")
    check("bad-group", event, None, EVENT_NAME="merge_group", GROUP_BASE="0" * 40)
    check("manual", event, FULL, EVENT_NAME="workflow_dispatch")
    check("push-no-base", event, FULL, EVENT_NAME="push", PUSH_BEFORE="0" * 40)
    check("push-bad-base", event, FULL, EVENT_NAME="push", PUSH_BEFORE="1" * 40)
    check("group-workflows", preview({"docs-site/site.ts": "x", "release/file": "x",
                                      "packaging/linux/AppRun": "x"}),
          "docs_site linux_metadata release", EVENT_NAME="merge_group")

    step = jobs["test"]["steps"][0]
    for state in ("success", "skipped", "cancelled", "failure", ""):
        env = dict(CORE_EXPECTED="skipped", CORE_RESULT="skipped", DESKTOP_UI_EXPECTED="skipped",
                   DESKTOP_UI_RESULT="skipped", DESIGNSPEC_EXPECTED="success", DESIGNSPEC_RESULT=state)
        run = subprocess.run(["bash", "-ec", step["run"]], cwd=repo, env=env, timeout=10)
        if (run.returncode == 0) != (state == "success"):
            raise AssertionError(f"incorrect DesignSpec-only verdict for {state!r}")


def main():
    results = {}
    report = ROOT / ".build/pr-checks-e2e.json"
    report.parent.mkdir(exist_ok=True)
    with TemporaryDirectory() as directory:
        exercise(Path(directory), results)
    files = (Path(__file__), WORKFLOW, ROOT / "tools/ci/pr_changes.py")
    evidence = {"sha256": {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in files},
                "cases": results}
    report.write_text(json.dumps(evidence, indent=2) + "\n")
    print(f"Verified {len(results)} plans and rejections plus result checks. Evidence in {report}")


if __name__ == "__main__":
    main()
