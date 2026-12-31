#!/usr/bin/env python3
"""Run the PR workflow's detection and result steps in disposable Git previews."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory

from pr_changes import ROOT, load_yaml, workflow_on

WORKFLOW = ROOT / ".github/workflows/full-checks.yml"
VIEW = "app/desktop/internal/desktopui/live.go"
KIT = "app/desktop/internal/desktopkit/button.go"
PAGE = "docs/architecture/desktop-runtime.md"
CASE = "app/desktop/e2e/cases/sheet-motion.txtar"
DESKTOP = "lint test desktop_ui full_designspec desktop_idle_memory"
FULL = DESKTOP + " desktop_e2e headless unicd_memory"


def exercise(repo, results):
    workflow = load_yaml(WORKFLOW)
    jobs = workflow["jobs"]
    triggers = workflow_on(workflow)
    if set(triggers) != {"workflow_dispatch", "workflow_call", "schedule"}:
        raise AssertionError("full checks require manual, nightly and reusable dispatch")
    for job in jobs.values():
        if "uses" in job and "source_sha" not in job["with"]:
            raise AssertionError("unbound reusable workflow")
        for step in job.get("steps", []):
            if step.get("uses", "").startswith("actions/checkout@") and step["with"]["ref"] != "${{ inputs.source_sha || github.sha }}":
                raise AssertionError("unbound checkout")
    missing = set(jobs) - {"report"} - set(jobs["report"]["needs"])
    if missing:
        raise AssertionError(f"report cannot read results for {sorted(missing)}")
    if jobs["audit"]["if"] != "${{ !cancelled() && needs.changes.outputs.audit == 'true' }}":
        raise AssertionError("the independent race job must follow the plan")
    if jobs["controls"]["if"] != jobs["compare"]["if"] or "needs" in jobs["rules"]:
        raise AssertionError("rule checks must be independent and controls must follow comparison")
    detect = next(s["run"] for s in jobs["changes"]["steps"] if s.get("id") == "classify")
    # This tiny tree has no buildable apps. pr_selection_e2e.py runs discovery on a real checkout.
    detect = detect.replace("--discover ", "")
    # Never contact GitHub from a fixture.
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
    for path in ("e2e/run.py", "e2e/CASES.md"):
        put(str(desktop / path), (ROOT / desktop / path).read_bytes())
    # The Desktop runner checks every registry, including nested workspace packages.
    for source in (ROOT / desktop).rglob("acceptance_test.go"):
        put(str(source.relative_to(ROOT)), source.read_bytes())
    put("tools/ci/pr_changes.py", (ROOT / "tools/ci/pr_changes.py").read_bytes())
    for name in ("full-checks.yml", "docs-check.yml", "check-linux-metadata.yml", "release-checks.yml"):
        put(".github/workflows/" + name, (WORKFLOW.parent / name).read_bytes())
    git("add", ".")
    git("commit", "-qm", "base")
    base = git("rev-parse", "HEAD")

    def preview(changes, *, mode=False, link=False, replace=None, advance=False, sampled=False):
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
        tree = git("write-tree")
        for index in range(512):
            head = git("commit-tree", tree, "-p", base, "-m", f"feature {index}")
            if head.endswith("0") == sampled:
                break
        else:
            raise AssertionError("could not create the requested PR head sample")
        count = git("diff", "--name-only", "-M", "-z", base, head).count("\0")
        if replace:
            git("restore", "--staged", "--worktree", "--source", base, "--", *changes)
            for path, value in replace.items():
                put(path, value)
            git("add", "-A", "--", *replace)
        target = base
        if advance:
            git("restore", "--staged", "--worktree", "--source", base, "--", *changes)
            put("upstream.md")
            git("add", "upstream.md")
            target = git("commit-tree", git("write-tree"), "-p", base, "-m", "advance")
            git("restore", "--staged", "--worktree", "--source", head, "--", *changes)
        candidate = git("commit-tree", git("write-tree"), "-p", target, "-p", head, "-m", "preview")
        git("checkout", "-q", "--detach", candidate)
        return dict(HEAD_SHA=candidate, PR_BASE_SHA=target, PR_HEAD_SHA=head, CHANGED_FILES=str(count))

    def check(name, event, expected, *, extra="", **overrides):
        env = dict(PATH=os.environ["PATH"], HOME=str(repo), RUNNER_TEMP=str(repo), EVENT_NAME="pull_request",
                   GITHUB_REPOSITORY="owner/project", GITHUB_RUN_ID="42", GITHUB_RUN_ATTEMPT="2",
                   PR_BASE_REF="main", GROUP_BASE=base, BATCH_BASE=base, GITHUB_OUTPUT=str(output),
                   GITHUB_STEP_SUMMARY=str(summary), RULES="[]", PYTHONDONTWRITEBYTECODE="1", **event)
        env.update(overrides)
        output.write_text("")
        summary.write_text("")
        plan.unlink(missing_ok=True)
        run = subprocess.run(["bash", "-eo", "pipefail", "-c", detect], cwd=repo, env=env,
                             text=True, capture_output=True, timeout=30)
        if expected is None:
            if not run.returncode or plan.exists() or output.stat().st_size:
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
        if report["tree"] != git("rev-parse", "HEAD^{tree}") or report["attempt"] != "2":
            raise AssertionError(f"{name} is bound to the wrong tree or attempt")
        if report["run"] != env["GITHUB_RUN_ID"] or set(report["jobs"]) != set(jobs):
            raise AssertionError(f"{name} has an incomplete plan")
        if report["jobs"]["audit"]["scope"] != ("run" if "audit" in wanted else "off"):
            raise AssertionError(f"{name} has the wrong independent race scope")
        if "FORGED" in summary.read_text().splitlines() or "<details>" in summary.read_text():
            raise AssertionError(f"{name} has incomplete or unsafe summary")
        results[name] = report

    release = {"release/products.toml": "edit", "release/changelogs/android/v3.8.0-build.263.md": "edit",
               "release/changelogs/android/v3.8.0-build.263.zh.md": "edit"}
    branch = "release/android-alpha-v3.8.0-build.263"
    check("release-metadata", preview(release), "", GITHUB_HEAD_REF=branch)
    check("sampled-docs", preview({PAGE: "edit"}, sampled=True), "")
    check("release-code", preview({**release, "engine/options.go": "edit"}),
          "lint test desktop_ui desktop_idle_memory desktop_e2e headless unicd_memory audit", GITHUB_HEAD_REF=branch)
    check("sampled-code", preview({KIT: "edit"}, sampled=True), DESKTOP + " desktop_race_only audit")
    check("release-preflight", preview({KIT: "edit"}), DESKTOP + " desktop_e2e",
          GITHUB_HEAD_REF=branch, RULES='[{"type":"merge_queue"}]')
    for path, expected in (
        (".golangci-strict.yml", "lint"),
        ("app/desktop/e2e/install-ubuntu-deps.sh", "test desktop_ui full_designspec desktop_e2e desktop_idle_memory"),
        ("e2e/cli/plugin_install_e2e_test.go", "lint test headless"),
        ("e2e/cli/e2e_test.go", "lint test headless"),
        ("e2e/cli/fixture_initialization_test.go", "lint test headless"),
        ("e2e/testderp/server.go", "lint test headless unicd_memory"),
        ("e2e/sourcecapture/source.go", "lint test unicd_memory desktop_idle_memory"),
        ("plugins/examples/texttools/spec.toml", "lint test headless"),
        ("plugins/examples/texttools/cmd/texttools/main.go", "lint test headless"),
        ("plugins/examples/texttools/texttools_test.go", "lint test headless"),
        ("plugins/examples/loopback/settings.schema.json", "lint test desktop_e2e"),
        ("plugins/examples/loopback/cmd/plugin/main.go", "lint test desktop_e2e"),
        ("app/mac/Sources/SettingsSchema/Resources/validation-cases.json", "test"),
        ("app/mac/Sources/SettingsSchema/Resources/settings-demo.schema.json", "test"),
        ("app/mac/Sources/SettingsSchema/View.swift", ""),
        ("tools/uipreview/plan.mjs", "lint test"),
        ("tools/uipreview/cmd/recorder/contract_test.go", "lint test"),
        ("e2e/packaging/legacy-alpha-install.go", "lint test"),
        ("docs/contracts/vectors/identity-v1.json", FULL),
        ("docs/contracts/protocol/plugin-rpc-v1.vectors.json", FULL),
        ("tools/i18ncheck/main.go", "lint test desktop_e2e"),
        ("app/service/cmd/unic/cli.go", "lint test headless unicd_memory desktop_e2e"),
        ("app/service/cmd/unic/history_test.go", "lint test headless unicd_memory"),
        ("internal/testboard/dir.go", FULL),
        ("internal/relayclient/client.go", "lint test headless unicd_memory desktop_ui"),
        ("internal/relaycrypto/crypto.go", "lint test headless unicd_memory desktop_ui"),
        ("internal/rendezvous/rendezvous.go", "lint test headless unicd_memory desktop_ui"),
        ("tools/bench/internal/report/assets/dashboard.css", "lint test unicd_memory desktop_idle_memory"),
        ("cmd/unic-relay/main.go", "lint test"),
        ("bindings/code.go", ""),
        ("tools/ci/unknown.sh", FULL),
        (".github/workflows/desktop-designspec.yml", "full_designspec"),
    ):
        check(path, preview({path: "edit"}), expected)
    batch = FULL + " compare audit docs_site linux_metadata release"
    check("push-recorder", preview({"tools/uipreview/plan.mjs": "edit"}), batch, EVENT_NAME="push")
    planner = "tools/ci/pr_changes.py"
    check("planner", preview({planner: (ROOT / planner).read_text() + "\n"}), FULL + " compare audit")
    root = DESKTOP + " desktop_e2e"
    direct = root + " desktop_race_only"
    check("component", preview({KIT: "edit"}), DESKTOP + " desktop_race_only")
    check("component-page", preview({KIT: "edit", PAGE: "edit"}), direct)
    check("mixed", preview({VIEW: "edit", PAGE: "edit", "engine/options.go": "edit"}), FULL)
    check("fixture-and-view", preview({VIEW: "edit", "plugins/examples/loopback/loopback.go": "edit"}), root)
    check("rename", preview({VIEW: None, "cmd/moved.go": "original"}), root)
    check("binary", preview({VIEW: "edit", PAGE: b"a\0b"}), root)
    check("binary-preview", preview({VIEW: "edit", PAGE: "edit"}, replace={VIEW: "edit", PAGE: b"a\0b"}), root)
    check("mode", preview({VIEW: "edit", PAGE: "edit"}, mode=True), root)
    check("symlink", preview({VIEW: "edit", PAGE: "edit"}, link=True), root)
    for name, path, value in (("add", "docs/architecture/new.md", "new"),
                              ("delete", PAGE, None), ("nested", "docs/architecture/nested/page.md", "edit")):
        check(name, preview({VIEW: "edit", path: value}), root)
    check("rename-page", preview({VIEW: "edit", PAGE: None, "docs/architecture/b.md": "original"}), root)
    check("empty", preview({}), "")
    check("late-path", preview({**{f"docs/{i}.md": "x" for i in range(3100)}, "tools/extra.go": "x"}),
          "lint test")
    check("special-path", preview({"tools/tab\t|\nFORGED\n<details>.sh": "x"}), FULL)
    advanced = preview({KIT: "edit", PAGE: "edit"}, advance=True)
    check("base-advance", advanced, direct)
    check("edited", advanced, direct, GITHUB_RUN_ID="43")
    check("stale-base", advanced, None, PR_BASE_SHA=base)
    case = (repo / CASE).read_text() + "\n"
    check("removed-registered", preview({CASE: None}), None)
    check("extra", preview({CASE: case}), "desktop_e2e desktop_idle_memory", extra="sheet-motion")
    # A stale purpose still selects the correct case. Smoke alone cannot detect the stale table.
    catalog = next(s["run"] for s in jobs["rules"]["steps"] if s.get("id") == "catalog")
    subprocess.run(["bash", "-ec", catalog], cwd=repo, timeout=10, check=True)
    check("stale-catalog", preview({CASE: case.replace("# Purpose:", "# Purpose: Changed", 1), PAGE: "edit"}),
          "desktop_e2e desktop_idle_memory", extra="sheet-motion")
    stale = subprocess.run(["bash", "-ec", catalog], cwd=repo, text=True, capture_output=True, timeout=10)
    if not stale.returncode or "CASES.md is stale" not in stale.stderr:
        raise AssertionError("missed stale Desktop catalogue")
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
    check("empty-rules-response", event, None, RULES="")
    check("multiple-rules-responses", event, None, RULES="[]\n[]")
    check("empty-rule-type", event, None, RULES='[{"type":""}]')
    check("bad-group", event, None, EVENT_NAME="merge_group", GROUP_BASE="0" * 40)
    isolated = ",".join(sorted(p.stem for p in (repo / CASE).parent.glob("*.txtar")
                               if not any(line.startswith("# Environment:") and line.strip() != "# Environment: isolated"
                                          for line in p.read_text().splitlines())))
    for name, trigger, boundary in (("manual", "workflow_dispatch", ""), ("schedule", "schedule", ""),
                                    ("push-no-base", "push", "0" * 40), ("push-bad-base", "push", "1" * 40)):
        expected = batch.replace(" audit", "") if trigger == "schedule" else batch
        check(name, event, expected, EVENT_NAME=trigger, BATCH_BASE=boundary, extra=isolated)
        if results[name]["base"]:
            raise AssertionError("unverified boundary passed to lint")
    # A later merge restores the first case. Endpoint-only diffs would lose it.
    second = CASE.replace("sheet-motion", "sheet-exit-stability")
    git("restore", "--source", base, "--staged", "--worktree", "--", CASE)
    put(second, (repo / second).read_text() + "\n")
    git("add", second)
    tip = git("commit-tree", git("write-tree"), "-p", event["HEAD_SHA"], "-m", "next PR")
    git("checkout", "--detach", "-q", tip)
    for trigger in ("push", "schedule", "workflow_dispatch"):
        check(trigger + "-batch", dict(HEAD_SHA=tip), batch, EVENT_NAME=trigger,
              extra="sheet-exit-stability,sheet-motion")
        check(trigger + "-acceptance", {"HEAD_SHA": tip},
              "test desktop_ui headless desktop_e2e linux_metadata release",
              EVENT_NAME=trigger, BATCH_ACCEPTANCE="true", extra="sheet-exit-stability,sheet-motion")
        gate = results[trigger + "-acceptance"]
        disabled = {k for k, v in gate["jobs"].items() if v["scope"] == "off"}
        assert disabled == {"rules", "controls", "repository_docs", "codeql", "lint_runner", "lint",
                            "audit", "compare", "desktop_designspec", "bench_memory", "memory_platforms", "quick_panel_memory", "docs_site"}, disabled
        assert gate["jobs"]["test_core"]["scope"] == "root"
        full = results[trigger + "-batch"]
        off = {k for k, v in full["jobs"].items() if v["scope"] == "off"}
        if (full["base"] != base or full["jobs"]["test_core"]["scope"] != "root"
                or off != (set() if trigger == "push" else {"lint_runner"})
                or json.loads(full["outputs"]["codeql_languages"]) !=
                ["csharp", "go", "java-kotlin", "javascript-typescript", "python"]):
            raise AssertionError(f"incomplete {trigger} batch")
    for name, before, after in (
        ("wrong-output", "steps.classify.outputs.test ", "steps.classify.outputs.lint "),
        ("missing-shard", "shard: [1, 2, 3, 4]", "shard: [1, 2, 3]"),
        ("duplicate-ui-shard", "shard: remaining", "shard: A-H"),
    ):
        path = ".github/workflows/full-checks.yml"
        check(name, preview({path: WORKFLOW.read_text().replace(before, after)}), None)
    matched = {"docs_site": "docs-site/site\nname.ts", "release": "release/file", "linux_metadata": "packaging/linux/AppRun"}
    check("group-workflows", preview(dict.fromkeys(matched.values(), "x")),
          "docs_site linux_metadata release", EVENT_NAME="merge_group")
    group = results["group-workflows"]
    if any(path not in group["jobs"][job]["reason"] for job, path in matched.items()):
        raise AssertionError("missing input in the merge group summary")

    for name, change, structural in (
        ("new-package", {"new/model.go": "package model"}, []),
        ("moved-source", {VIEW: None, "new/view.go": "original"}, [VIEW]),
        ("deleted-source", {VIEW: None}, [VIEW]),
        ("build-change", {VIEW: "//go:build windows\n\npackage view"}, [VIEW]),
    ):
        check(name, preview(change), "lint test" if name == "new-package" else
              DESKTOP + " desktop_e2e" + ("" if name == "moved-source" else " desktop_race_only"))
        if results[name]["structural"] != structural:
            raise AssertionError((name, results[name]["structural"]))

    step = jobs["test"]["steps"][0]
    for state in ("success", "skipped", "cancelled", "failure", ""):
        env = dict(CORE_EXPECTED="skipped", CORE_RESULT="skipped", DESKTOP_UI_EXPECTED="skipped",
                   DESKTOP_UI_RESULT="skipped", DESIGNSPEC_EXPECTED="success", DESIGNSPEC_RESULT=state)
        run = subprocess.run(["bash", "-ec", step["run"]], cwd=repo, env=env, timeout=10)
        if (run.returncode == 0) != (state == "success"):
            raise AssertionError(f"incorrect DesignSpec-only verdict for {state!r}")


def exercise_packages(repo):
    """Run the workflow package selector with a real, offline Go module."""
    steps = load_yaml(WORKFLOW)["jobs"]["test_core"]["steps"]
    select = next(s["run"] for s in steps if s.get("id") == "packages")
    (repo / "go.mod").write_text("module example.org/checks\n\ngo 1.22\n")
    recorder = "tools/uipreview/cmd/recorder"
    desktop = ["app/desktop/view", recorder]
    root = sorted(desktop + ["internal/core"])
    for name in root + ["app/desktop/internal/desktopui"]:
        (repo / name).mkdir(parents=True)
        (repo / name / "app.go").write_text("package demo\n")
    results = {}

    def check(name, scope, expected):
        env = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", RUNNER_TEMP=str(repo),
                   GITHUB_STEP_SUMMARY=str(repo / "summary"), DESKTOP_RACE_ONLY=scope)
        run = subprocess.run(["bash", "-eo", "pipefail", "-c", select], env=env, cwd=repo,
                             text=True, capture_output=True, timeout=30)
        packages = (repo / "go-packages.txt").read_text().splitlines()
        if expected is None:
            if not run.returncode:
                raise AssertionError(f"{name} accepted an invalid selection")
        elif run.returncode or packages != ["example.org/checks/" + p for p in expected]:
            raise AssertionError((name, packages, run.stderr[-500:]))
        results[name] = packages if not run.returncode else "rejected"

    check("desktop", "true", desktop)
    check("root", "false", root)
    (repo / recorder / "app.go").unlink()
    check("missing-recorder", "true", None)
    (repo / recorder / "app.go").write_text("package demo\n")
    for kind, file, package in (("test", "use_test.go", "demo"), ("external", "use_test.go", "demo_test"),
                                ("ordinary", "use.go", "demo")):
        source = repo / "internal/core" / file
        source.write_text(f'package {package}\nimport _ "example.org/checks/app/desktop/view"\n')
        check(kind, "true", root)
        source.unlink()
    check("missing-scope", "", None)
    (repo / "internal/core/app.go").write_text('package demo\nimport _ "example.org/checks/missing"\n')
    check("incomplete", "true", None)
    (repo / "internal/core/app.go").write_text("package demo\n")
    (repo / "app/desktop/view/app.go").unlink()
    check("empty-desktop", "true", None)
    return results


def exercise_retry(repo):
    """Retry a failing test with a frozen build, including colliding package names."""
    tool = ROOT / "tools/ci/pr_test_build.py"
    env = {**os.environ, "GOWORK": "off", "GOPROXY": "off", "GITHUB_RUN_ID": "42", "GITHUB_RUN_ATTEMPT": "1"}
    for name in ("first/same", "second/same", "empty"):
        path = repo / name
        path.mkdir(parents=True)
        (path / "app.go").write_text("package example\n")
        if name != "empty":
            (path / "app_test.go").write_text(
                'package example\nimport ("os"; "testing")\n'
                'func TestRetry(t *testing.T) { if os.Getenv("FAIL_RETRY") == "1" { t.Fatal("first") } }\n')
    (repo / "go.mod").write_text("module example.org/retry\n\ngo 1.22\n")
    for cmd in (["init", "-q"], ["add", "."], ["-c", "user.name=CI", "-c", "user.email=ci@example.org",
                                            "commit", "-qm", "fixture"]):
        subprocess.run(["git", *cmd], cwd=repo, env=env, check=True)
    out = repo / "binaries"

    def execute(action, success, **overrides):
        result = subprocess.run([sys.executable, "-B", tool, action, out, "./..."], cwd=repo,
                                env={**env, **overrides}, text=True, capture_output=True, timeout=120, check=False)
        assert (result.returncode == 0) == success, result.stderr[-1000:]
        return [json.loads(line) for line in result.stdout.splitlines()] if action == "run" else []

    execute("build", True)
    assert len(list(out.rglob("*.test"))) == 2
    failed = execute("run", False, FAIL_RETRY="1")
    assert any(e["Action"] == "fail" and e.get("Test") == "TestRetry" for e in failed)
    passed = execute("run", True, GITHUB_RUN_ATTEMPT="2")
    assert sum(e["Action"] == "pass" and e.get("Test") == "TestRetry" for e in passed) == 2
    assert any(e["Action"] == "skip" and e["Package"].endswith("/empty") for e in passed)
    assert not execute("run", False, GITHUB_RUN_ID="43")
    next(out.rglob("*.test")).write_bytes(b"damaged")
    assert not execute("run", False)


def main():
    results = {}
    report = ROOT / ".build/pr-checks-e2e.json"
    report.parent.mkdir(exist_ok=True)
    with TemporaryDirectory() as directory:
        exercise(Path(directory), results)
    with TemporaryDirectory() as directory:
        packages = exercise_packages(Path(directory))
    with TemporaryDirectory() as directory:
        exercise_retry(Path(directory))
    files = (Path(__file__), WORKFLOW, ROOT / "tools/ci/pr_changes.py", ROOT / "tools/ci/pr_test_build.py")
    evidence = {"sha256": {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in files},
                "cases": results, "packages": packages}
    report.write_text(json.dumps(evidence, indent=2) + "\n")
    print(f"Verified {len(results)} plans and rejections, {len(packages)} package selections and result checks. Evidence in {report}")


if __name__ == "__main__":
    main()
