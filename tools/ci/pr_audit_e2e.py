#!/usr/bin/env python3
"""Prove independent discovery and validation suspension with real test packages."""

from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory

from pr_changes import ROOT


def exercise(root):
    repo = root / "repo"
    repo.mkdir()
    env = dict(os.environ, GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
               GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid",
               GITHUB_STEP_SUMMARY="", GITHUB_RUN_ID="19", GITHUB_RUN_ATTEMPT="1",
               DEFAULT_BRANCH="main", PR_BASE_REF="main", GITHUB_REPOSITORY="fixture/project",
               PATH=str(root) + os.pathsep + os.environ["PATH"])
    for name in ("GH_TOKEN", "GITHUB_TOKEN", "JOBS_JSON", "NEEDS_JSON"):
        env.pop(name, None)

    def run(*args, success=True):
        completed = subprocess.run(args, cwd=repo, env=env, capture_output=True, text=True, timeout=180)
        if (completed.returncode == 0) != success:
            raise AssertionError((args, completed.stderr[-600:], completed.stdout[-300:]))
        return completed.stdout.strip()

    for path in ("go.mod", "go.sum", "docs/contracts/vectors/identity-v1.json",
                 "plugins/examples/settingsdemo/settings.schema.json"):
        (repo / path).parent.mkdir(exist_ok=True, parents=True)
        shutil.copyfile(ROOT / path, repo / path)
    resources = Path("app/mac/Sources/SettingsSchema/Resources")
    for directory in ("tools/ci", resources, "internal/identity", "plugin/settings"):
        shutil.copytree(ROOT / directory, repo / directory)
    for package in ("plugins/examples/settingsdemo", "plugin", "plugin/rpc", "internal/clip", "sourceapp"):
        (repo / package).mkdir(parents=True, exist_ok=True)
        for path in (ROOT / package).glob("*.go"):
            if not path.name.endswith("_test.go"):
                shutil.copyfile(path, repo / package / path.name)
    ui = repo / "app/desktop/internal/desktopui"
    ui.mkdir(parents=True)
    (ui / "ui.go").write_text("package desktopui\n")
    (repo / resources / "validation-cases.json").write_text("{}\n")
    run("git", "init", "-q")
    run("git", "add", ".")
    run("git", "commit", "-qm", "broken test resource")
    base = run("git", "rev-parse", "HEAD")
    env["PR_BASE_SHA"] = base
    python = [sys.executable, "-B"]
    receipts = root / "receipts"
    receipts.mkdir()
    # No plan exists when the audit starts. It must still find the omitted consumer.
    run(*python, "tools/ci/pr_audit.py", receipts / "audit.json", success=False)
    audit = json.loads((receipts / "audit.json").read_text())
    consumer, = [p for p in audit["packages"] if p.endswith("/plugin/settings")]
    other, = [p for p in audit["packages"] if p.endswith("/internal/identity")]
    if audit["tests"][consumer]["TestSharedVectors"] != "fail" or audit["packages"][other] != "pass":
        raise AssertionError("independent discovery did not expose the failing consumer")
    run(*python, "tools/ci/pr_evidence.py", "go", "core", receipts / "core.json", other)
    expected = {p: sorted(audit["tests"].get(p, {})) for p in audit["packages"]}
    plan = {k: audit[k] for k in ("run", "attempt", "target", "tree", "candidate")}
    plan["expected"] = {"core": {other: expected[other]}, "audit": expected}
    (receipts / "pr-checks-plan.json").write_text(json.dumps(plan))
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    evidence = ROOT / ".artifacts/0074" / revision / "independent-audit"
    run(*python, "tools/ci/pr_evidence.py", "report", receipts, evidence, success=False)
    report = json.loads((evidence / "report.json").read_text())
    if report["audit"] != dict(outside_failures=[consumer], changed=[], additional=len(expected) - 1):
        raise AssertionError(report["audit"])

    # Read-only Actions endpoint responses for the same checkout and a later revalidation.
    gh = root / "gh"
    gh.write_text('''#!/usr/bin/env python3
import json, pathlib, re, sys
url = sys.argv[2]
if "/jobs?" in url:
    skipped = "/runs/42/jobs?" in url
    rows = [dict(id=42, name="audit / Independent root race", conclusion="skipped" if skipped else "failure")]
    print(json.dumps([dict(total_count=1, jobs=rows)]))
    sys.exit(0)
rows = json.loads(pathlib.Path("audit.raw" if "go-race-audit.yml" in url else "checks.raw").read_text())
if "/runs?" in url:
    dates = re.search(r"created=([0-9-]+)[.][.]([0-9-]+)", url)
    rows = [r for r in rows if dates[1] <= r["created_at"][:10] <= dates[2]]
pages = [dict(total_count=len(rows), workflow_runs=rows[i:i+100]) for i in range(0, len(rows) or 1, 100)]
print(json.dumps(pages if "--slurp" in sys.argv else pages[0]))
''')
    gh.chmod(0o755)
    now = datetime.now(timezone.utc)
    row = dict(id=1, event="schedule", head_branch="main", status="completed", head_sha=base,
               conclusion="success", created_at=(now - timedelta(hours=4)).isoformat(), run_attempt=1,
               updated_at=(now - timedelta(hours=3)).isoformat())
    bad = dict(row, head_sha="f" * 39 + "0", conclusion="failure", event="pull_request",
               updated_at=(now - timedelta(hours=2)).isoformat())
    old = dict(bad, created_at=(now - timedelta(days=28)).isoformat(), run_attempt=2)
    clean = [dict(bad, conclusion="success", id=n+2) for n in range(105)]
    verdicts = {}
    for name, recent, samples, valid in (
        ("prior-miss", [row], [bad], False),
        ("skipped-sha", [row], [dict(bad, id=42)], True),
        ("skipped-release", [row], [dict(bad, id=42, head_branch="release/mobile", head_sha="f" * 40)], True),
        ("late-retry", [row], [old], False),
        ("late-retry-passed", [row], [dict(old, conclusion="success")], False),
        ("selector-sample", [row], [dict(bad, head_sha="f" * 40)], False),
        ("next-page", [row], clean + [bad], False),
        ("complete-pages", [row], clean, True),
        ("retried-audit", [dict(row, run_attempt=2)], [], False),
        ("failed-audit", [dict(row, conclusion="failure")], [], False),
        ("stale", [dict(row, created_at=(now - timedelta(days=2)).isoformat())], [], False),
        ("missing", [], [], False),
        ("revalidated", [dict(row, created_at=now.isoformat())], [bad], True),
    ):
        for filename, rows in (("audit.raw", recent), ("checks.raw", samples)):
            (repo / filename).write_text(json.dumps(rows))
        verdicts[name] = run(*python, "tools/ci/pr_validation.py")
        if (verdicts[name] == "verified") != valid:
            raise AssertionError((name, verdicts[name]))
    (evidence / "health.json").write_text(json.dumps(verdicts, indent=2))
    print(f"Detected the missing package and verified suspension and recovery in {evidence}")


if __name__ == "__main__":
    with TemporaryDirectory() as directory:
        exercise(Path(directory))
