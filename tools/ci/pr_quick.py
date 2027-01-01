#!/usr/bin/env python3
"""Bounded Linux checks on the verified PR preview. Full coverage belongs to each batch."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tomllib

from pr_changes import load_yaml, merge_workflows, read_event


def run(*args, cwd=None):
    print("+", *args[:5], flush=True)
    subprocess.run(args, check=True, cwd=cwd)


def check_files(files):
    workflows = []
    for path in files:
        file = Path(path)
        try:
            if path.endswith(".json"):
                json.loads(file.read_bytes())
            elif path.endswith(".toml"):
                tomllib.loads(file.read_text(encoding="utf-8"))
            elif path.endswith((".yml", ".yaml")):
                load_yaml(file)
                if file.parent == Path(".github/workflows"):
                    workflows.append(path)
            elif path.endswith(".py"):
                compile(file.read_bytes(), path, "exec")
            elif path.endswith((".sh", ".bash")):
                if b"bash" in file.read_bytes().split(b"\n", 1)[0]:
                    run("bash", "-n", "./" + path)
                run("shellcheck", "./" + path)
        except Exception:
            print("Failed validation:", path, file=sys.stderr)
            raise
    return workflows


def main():
    pr = os.environ["GITHUB_EVENT_NAME"] == "pull_request"
    event = argparse.Namespace(paths=[], head=os.environ["GITHUB_SHA"], base=os.environ["BASE_SHA"],
                               pr_head=os.getenv("PR_HEAD"), changed_files=os.getenv("CHANGED_FILES"),
                               all=False, batch=False, pull_request=pr, merge_group=not pr, package_count=None)
    diff = read_event(event)
    report = dict(base=diff.base, head=diff.head, candidate=diff.candidate, tree=diff.tree,
                  original=diff.original, preview=diff.preview, files=diff.files, error=diff.fallback,
                  status="failed")
    try:
        if diff.fallback:
            raise ValueError(diff.fallback + "; refresh the merge preview before retrying")
        paths = diff.paths
        files = [p for p in paths if Path(p).is_file() and not Path(p).is_symlink()]
        go = ["./" + p for p in files if p.endswith(".go") and not p.startswith("internal/luavm/")]
        report["formatted_files"] = len(go)
        run("git", "diff", "--check", diff.base, diff.candidate, "--")
        if go:
            dirty = subprocess.check_output(["gofmt", "-l", *go])
            if dirty:
                raise ValueError("run gofmt on the changed Go files")
        workflows = check_files(files)
        affected = merge_workflows(paths)
        mobile = any(p.startswith(("app/android/", "app/ios/", "app/harmonyos/", "app/mobile/", "app/.nvmrc", "bindings/", "e2e/mobile/", "e2e/mobile-to-desktop/",
                                   "e2e/ios-sync-latency/")) or p in (".github/workflows/check-mobile.yml",
                                                                  ".github/workflows/mobile-native.yml") for p in paths)
        packaging = bool(affected["linux_metadata"]) or any(p.startswith((
            "tools/package/", "tools/release/package_", "packaging/", "e2e/packaging/",
            ".github/workflows/package-", ".github/workflows/dispatch-package-")) for p in paths)
        release = bool(affected["release"]) or any(p.startswith((
            "tools/release/", "e2e/release/", ".github/workflows/release-", ".github/workflows/promote")) for p in paths)
        ci = any(p.startswith(("tools/ci/", ".github/workflows/", ".github/actions/")) for p in paths)
        report.update(workflows=workflows, mobile=mobile, packaging=packaging, release=release, ci=ci)
        if os.getenv("GITHUB_OUTPUT"):
            with open(os.environ["GITHUB_OUTPUT"], "a") as outputs:
                print("mobile=" + str(mobile).lower(), file=outputs)
                print("workflows=" + str(bool(workflows)).lower(), file=outputs)
        run("go", "mod", "verify")
        run("go", "run", "./tools/i18ncheck")
        run(sys.executable, "-B", "app/desktop/e2e/run.py", "catalog", "--check")
        if packaging:
            run(sys.executable, "-B", "e2e/packaging/channels.py")
        if release:
            run(sys.executable, "-B", "-m", "unittest", "e2e/release/prepare_release_test.py",
                "e2e/release/stable_promotion_changelog_test.py")
        # Keep UI runtimes, native fixtures and the full Engine graph out of the fast test binaries.
        if any(p.startswith(("engine/", "internal/", "plugin/", "plugins/")) or p in ("go.mod", "go.sum") for p in paths):
            run("go", "test", "-count=1", "boundary_test.go", cwd="engine")
        if ci:
            run(sys.executable, "-B", "-m", "unittest", "tools/ci/pr_changes_test.py")
            # Each replay owns a separate fixture and evidence path.
            with ThreadPoolExecutor(max_workers=3) as pool:
                replays = [pool.submit(run, sys.executable, "-B", f"tools/ci/{suite}_e2e.py")
                           for suite in ("pr_checks", "pr_batch", "pr_impact")]
                for replay in replays:
                    replay.result()
        selected = [p for p in ("internal/clip", "internal/identity", "plugin/settings", "tools/docscheck",
                                "app/desktop/internal/i18n") if any(Path(f).parent == Path(p) for f in paths)]
        report["fast_packages"] = selected
        if selected:
            run("go", "test", "-short", "-count=1", "-timeout=60s", *("./" + p for p in selected))
        report["status"] = "passed"
    finally:
        (Path(os.environ["RUNNER_TEMP"]) / "quick-checks.json").write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    main()
