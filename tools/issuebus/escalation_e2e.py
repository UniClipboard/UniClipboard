"""Replay escalation and auto-merge classification against an isolated Git worktree."""

import json
import subprocess
import sys
import tempfile
from pathlib import Path

CLI = Path(__file__).resolve().with_name("shared.py")


def main() -> int:
    results = {}
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)

        def git(*args):
            subprocess.run(["git", *args], cwd=root, check=True, capture_output=True)

        def check(case, tier, *paths):
            proc = subprocess.run(
                [sys.executable, "-B", CLI, "check-escalation", "--base", "HEAD"],
                cwd=root, capture_output=True, text=True,
            )
            report = json.loads(proc.stdout)
            results[case] = {
                "tier": report["tier"],
                "files": report["files"],
                "exit": proc.returncode,
                "passed": report["tier"] == tier and report["files"] == sorted(paths)
                and proc.returncode == (3 if tier == "L3" else 0),
            }

        def automerge(case, tier, paths, lines=5, ref="fix/example", *flags):
            proc = subprocess.run(
                [sys.executable, "-B", CLI, "check-automerge", "--head-ref", ref,
                 "--changed-lines", str(lines), *flags, "--files", *paths],
                cwd=root, capture_output=True, text=True,
            )
            report = json.loads(proc.stdout)
            eligible = tier != "manual"
            results[case] = {
                "tier": report["tier"],
                "exit": proc.returncode,
                "passed": report["tier"] == tier and report["eligible"] == eligible
                and proc.returncode == (0 if eligible else 4),
            }

        git("init", "-q")
        git("config", "core.quotePath", "true")
        git("config", "diff.renames", "true")

        def commit():
            git("-c", "user.name=Replay", "-c", "user.email=replay@example.invalid",
                "commit", "-qm", "Fixture", "--allow-empty", "--no-gpg-sign")

        commit()
        for name in ("go.mod", "go.sum", "nix/package.nix", "nix/unic.nix"):
            path = root / name
            path.parent.mkdir(exist_ok=True)
            path.touch()
            if name == "go.sum":
                check("missing_hashes", "L3", "go.mod", "go.sum")
        check("both_hashes", "L1", "go.mod", "go.sum", "nix/package.nix", "nix/unic.nix")
        git("add", ".")
        commit()

        ordinary = "普通\n文件.md"
        (root / ordinary).write_text("ordinary\n")
        check("ordinary", "L1", ordinary)
        (root / ordinary).unlink()

        contract = "docs/contracts/中文.md"
        path = root / contract
        path.parent.mkdir(parents=True)
        path.write_text("original\n")
        check("untracked", "L3", contract)
        git("add", contract)
        commit()
        path.write_text("changed\n")
        check("tracked", "L3", contract)
        git("restore", contract)
        git("mv", contract, "outside.md")
        check("renamed_out", "L3", contract, "outside.md")

        docs = ["LESSONS.md"]
        automerge("docs", "tier0", docs + [
            "app/desktop/internal/i18n/locales.json", "internal/sync/retry_test.go",
        ])
        page = "docs-site/content/docs/en/getting-started/quick-start.mdx"
        images = "docs-site/public/images/"
        automerge("screenshot", "tier0", [page, images + "docs/core-features/settings.png"])
        automerge("script", "manual", [page, images + "docs/embed.js"])
        automerge("banner", "manual", [page, images + "banner.png"])
        fix = ["internal/history/cleanup.go", "internal/history/cleanup_test.go"]
        automerge("fix", "tier1", fix, 42)
        automerge("oversized", "manual", fix, 301)
        automerge("missing_test", "manual", fix[:1])
        automerge("release", "manual", docs, 5, "release/desktop-v2.0.1")
        automerge("fork", "manual", docs, 5, "fix/docs", "--external-fork")
        automerge("draft", "manual", docs, 5, "fix/docs", "--draft")
        for denied in (
            contract, ".github/workflows/pr-checks.yml", "engine/engine.go",
            "internal/telemetry/reporter.go", "internal/pairing/approve.go",
            "app/desktop/internal/desktopui/settings.go",
        ):
            automerge(denied, "manual", [denied, fix[1]])

    print(json.dumps(results, ensure_ascii=False, sort_keys=True))
    return int(not all(case["passed"] for case in results.values()))


if __name__ == "__main__":
    sys.exit(main())
