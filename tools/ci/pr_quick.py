#!/usr/bin/env python3
"""Bounded Linux checks on the verified PR preview. Full coverage belongs to each batch."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys

from pr_changes import read_event


def run(*args, cwd=None):
    print("+", *args[:5], flush=True)
    subprocess.run(args, check=True, cwd=cwd)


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
        for path in files:
            if path.endswith(".py"):
                compile(Path(path).read_bytes(), path, "exec")
            if path.endswith(".sh") and b"bash" in Path(path).read_bytes().split(b"\n", 1)[0]:
                run("bash", "-n", "./" + path)
        # Keep UI runtimes, native fixtures and the full Engine graph out of the fast test binaries.
        if any(p.startswith(("engine/", "internal/", "plugin/", "plugins/")) or p in ("go.mod", "go.sum") for p in paths):
            run("go", "test", "-count=1", "boundary_test.go", cwd="engine")
        if any(p.startswith(("app/desktop/", "tools/ci/")) for p in paths):
            run(sys.executable, "-B", "app/desktop/e2e/run.py", "catalog", "--check")
        if any(p.startswith(("tools/ci/", ".github/workflows/")) for p in paths):
            run(sys.executable, "-B", "-m", "unittest", "tools/ci/pr_changes_test.py")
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
