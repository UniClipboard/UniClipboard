"""Replay path escalation against an isolated Git worktree."""

import json
import subprocess
import sys
import tempfile
from pathlib import Path

CLI = Path(__file__).resolve().with_name("issuebus.py")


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

        git("init", "-q")
        git("config", "core.quotePath", "true")
        git("config", "diff.renames", "true")

        def commit():
            git("-c", "user.name=Replay", "-c", "user.email=replay@example.invalid",
                "commit", "-qm", "Fixture", "--allow-empty", "--no-gpg-sign")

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

    print(json.dumps(results, ensure_ascii=False, sort_keys=True))
    return int(not all(case["passed"] for case in results.values()))


if __name__ == "__main__":
    sys.exit(main())
