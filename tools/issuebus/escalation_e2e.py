"""Replay merge levels against an isolated Git worktree."""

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
            return subprocess.run(
                ["git", *args], cwd=root, check=True, capture_output=True, text=True,
            ).stdout.strip()

        def run(*args):
            return subprocess.run(
                [sys.executable, "-B", CLI, *args], cwd=root, capture_output=True, text=True,
            )

        def check(case, level, *paths, declared=None, explicit=False):
            args = ["check-escalation", "--base", base]
            if declared is not None:
                args.extend(["--level", declared])
            if explicit:
                args.extend(["--files", *paths])
            proc = run(*args)
            report = json.loads(proc.stdout)
            escalate = level in ("L2", "L3")
            expected = sorted(set(paths))
            results[case] = {
                "level": report["level"],
                "files": report["files"],
                "exit": proc.returncode,
                "passed": report["level"] == level and report["files"] == expected
                and report["file_count"] == len(expected)
                and report["escalate"] is escalate
                and any(reason.startswith("missing_nix_vendor_hash_update:")
                        for reason in report["reasons"]) == (case == "missing_hashes")
                and proc.returncode == (3 if escalate else 0),
            }

        git("init", "-q")
        git("config", "core.quotePath", "true")
        git("config", "diff.renames", "true")

        base = git("write-tree")
        check("empty", "L1")
        for name in ("go.mod", "go.sum", "nix/package.nix", "nix/unic.nix"):
            path = root / name
            path.parent.mkdir(exist_ok=True)
            path.touch()
            if name == "go.sum":
                check("missing_hashes", "L3", "go.mod", "go.sum")
        check("both_hashes", "L3", "go.mod", "go.sum", "nix/package.nix", "nix/unic.nix")
        git("add", ".")
        base = git("write-tree")

        ordinary = " 普通\r\n文件.md "
        (root / ordinary).write_text("ordinary\n")
        check("ordinary", "L1", ordinary)
        (root / ordinary).unlink()

        contract = "docs/contracts/中文.md"
        path = root / contract
        path.parent.mkdir(parents=True)
        path.write_text("original\n")
        check("untracked", "L3", contract)
        git("add", contract)
        base = git("write-tree")
        path.write_text("changed\n")
        check("tracked", "L3", contract)
        git("restore", contract)
        git("mv", contract, "outside.md")
        check("renamed_out", "L3", contract, "outside.md")

        git("mv", "outside.md", "docs/contracts/new.md")
        check("renamed_within", "L3", contract, "docs/contracts/new.md")
        git("mv", "docs/contracts/new.md", "outside.md")
        base = git("write-tree")
        git("mv", "outside.md", contract)
        check("renamed_in", "L3", "outside.md", contract)

        def files(case, level, *paths, declared=None):
            check(case, level, *paths, explicit=True, declared=declared)

        docs = ["LESSONS.md", "app/desktop/internal/i18n/locales.json",
                "app/expo/src/i18n/locales/en/common.json"]
        files("docs", "L0", *docs)
        files("docs_and_test", "L1", *docs, "internal/sync/retry_test.go")
        files("explicit_spaces", "L1", " README.md ", ordinary)
        page = "docs-site/content/docs/en/getting-started/quick-start.mdx"
        images = "docs-site/public/images/"
        files("screenshot", "L0", page, images + "docs/core-features/settings.png")
        files("script", "L1", page, images + "docs/embed.js")
        files("banner", "L1", page, images + "banner.png")
        fix = ["internal/history/cleanup.go", "internal/history/cleanup_test.go"]
        files("fix", "L1", *fix)
        files("missing_test", "L1", fix[0])
        files("duplicate", "L1", *fix * 5)
        files("cross_module", "L2", *fix, "internal/store/read.go")
        for count, level in ((4, "L1"), (5, "L2"), (8, "L2"), (24, "L2"), (25, "L3")):
            files(f"size_{count}", level, *(f"internal/history/{i}.go" for i in range(count)))
        for count, level in ((7, "L0"), (8, "L2"), (25, "L3")):
            files(f"docs_{count}", level, *(f"docs/guidelines/{i}.md" for i in range(count)))
        for path in (
            "app/desktop/internal/desktopui/settings.go", "app/desktop/boardui/view.go",
            "app/expo/src/i18n/locales/en/index.ts", "app/service/main.go",
            "engine/internal/history/store.go", "internal/ui/view.go", "src/page.tsx",
        ):
            files(path, "L2", path)
        for path in (
            "app/expo/modules/unic-engine/android/build.gradle", "app/mac/Package.swift",
            "app/expo/modules/unic-engine/ios/UnicEngine.podspec",
            contract, "docs/decisions/README.md", "docs/architecture/README.md",
            ".github/workflows/pr-checks.yml", ".github/actions/build/action.yml",
            "engine/engine.go", "engine/api/options.go", "internal/telemetry/reporter.go",
            "internal/pairing/approve.go", "SECURITY.md", "app/expo/package-lock.json",
            "nix/package.nix", "release/desktop.json", "tools/release/mobile.py",
            "tools/issuebus/shared.py", "devloop", ".agents/skills/dev-loop/SKILL.md",
            "AGENTS.md", "app/expo/AGENTS.md",
        ):
            files(path, "L3", path, fix[1])
        files("declared_fix", "L2", *fix, declared="L2")
        files("declared_ui", "L3", "app/service/main.go", declared="L3")
        files("cannot_lower_ui", "L2", "app/service/main.go", declared="L1")
        files("control_only", "L3", "tools/issuebus/DEVLOOP.md")
        files("non_doc", "L1", "docs/guidelines/script.py")
        for level in ("L0", "L1", "L2", "L3"):
            files("floor_" + level, level, *docs, declared=level)
            files("protected_" + level, "L3", contract, declared=level)
        for case, args in (
            ("invalid", ["check-escalation", "--level", "L4"]),
            ("lowercase", ["check-escalation", "--level", "l1"]),
            ("oversized", ["check-escalation", "--changed-lines", "301"]),
            ("release", ["check-automerge", "--head-ref", "release/desktop-v2.0.1"]),
            ("fork", ["check-automerge", "--external-fork"]),
            ("draft", ["check-automerge", "--draft"]),
            ("removed", ["check-automerge"]),
        ):
            proc = run(*args)
            results[case] = {"exit": proc.returncode, "passed": proc.returncode == 2}

    print(json.dumps(results, ensure_ascii=False, sort_keys=True))
    return int(not all(case["passed"] for case in results.values()))


if __name__ == "__main__":
    sys.exit(main())
