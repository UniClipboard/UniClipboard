#!/usr/bin/env python3
"""Unit tests for LLM-synthesized iOS App Store version changelog tooling."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
TOOL = ROOT / "tools/release/ios_appstore_changelog.py"


class IosAppStoreChangelogTest(unittest.TestCase):
    def setUp(self):
        self.tempdir = tempfile.TemporaryDirectory(prefix="unic-ios-appstore-notes-")
        self.repo = Path(self.tempdir.name)
        subprocess.run(["git", "init", "-b", "main"], cwd=self.repo, check=True, capture_output=True)
        subprocess.run(["git", "config", "user.name", "Test"], cwd=self.repo, check=True)
        subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=self.repo, check=True)

        release = self.repo / "release"
        changelogs = release / "changelogs" / "ios"
        changelogs.mkdir(parents=True)
        (release / "products.toml").write_text(
            'schema = 1\n[products.ios]\nversion = "3.2.0"\n'
            'build_number = 224\napplication_id = "app.uniclipboard.UniClipboard"\n'
            'targets = ["ios-arm64"]\nlegacy_build_floor = 204\n',
            encoding="utf-8",
        )
        (changelogs / "v3.2.0-build.220.md").write_text(
            "## v3.2.0-build.220 (ios) - 2026-12-02\n\n### Fixes\n\n- Improved relay reconnects. (#2626)\n",
            encoding="utf-8",
        )
        (changelogs / "v3.2.0-build.220.zh.md").write_text(
            "## v3.2.0-build.220 (ios) - 2026-12-02\n\n### 修复\n\n- 提升中转重连稳定性。(#2626)\n",
            encoding="utf-8",
        )
        (changelogs / "v3.2.0-build.224.md").write_text(
            "## v3.2.0-build.224 (ios) - 2026-12-04\n\n### Features\n\n- Added Apple Shortcuts sync. (#2660)\n",
            encoding="utf-8",
        )
        (changelogs / "v3.2.0-build.224.zh.md").write_text(
            "## v3.2.0-build.224 (ios) - 2026-12-04\n\n### 新功能\n\n- 新增 Apple 快捷指令同步。(#2660)\n",
            encoding="utf-8",
        )
        subprocess.run(["git", "add", "."], cwd=self.repo, check=True)
        subprocess.run(["git", "commit", "-m", "initial"], cwd=self.repo, check=True, capture_output=True)
        subprocess.run(["git", "tag", "ios/v3.0.0-build.217"], cwd=self.repo, check=True)
        subprocess.run(["git", "tag", "ios/v3.1.0-build.219"], cwd=self.repo, check=True)
        subprocess.run(["git", "tag", "ios/v3.2.0-build.220"], cwd=self.repo, check=True)
        subprocess.run(["git", "tag", "ios/v3.2.0-build.224"], cwd=self.repo, check=True)

    def tearDown(self):
        self.tempdir.cleanup()

    def run_tool(self, *args, expect_error=None):
        result = subprocess.run(
            [sys.executable, "-B", str(TOOL), *args, "--repo-root", str(self.repo)],
            capture_output=True,
            text=True,
            timeout=15,
        )
        if expect_error is not None:
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn(expect_error, result.stderr)
            return None
        self.assertEqual(result.returncode, 0, result.stderr)
        return result.stdout

    def test_plan_resolves_previous_version_and_sorted_builds(self):
        out = self.run_tool("plan")
        plan = json.loads(out)
        self.assertEqual(plan["version"], "3.2.0")
        self.assertEqual(plan["branch"], "ios-appstore/v3.2.0")
        self.assertEqual(plan["previous_tag"], "ios/v3.1.0-build.219")
        self.assertEqual(plan["previous_version"], "3.1.0")
        self.assertEqual(plan["range_expression"], "ios/v3.1.0-build.219..HEAD")
        self.assertEqual(plan["build_numbers"], [220, 224])

    def test_init_render_prompt_and_validate_rejects_skeleton(self):
        self.run_tool("init", "--version", "3.2.0", "--date", "2026-12-04")
        self.run_tool("validate", "--version", "3.2.0", expect_error="forbidden marker")

        prompt = self.run_tool(
            "render-prompt",
            "--version", "3.2.0",
            "--previous-tag", "ios/v3.1.0-build.219",
            "--previous-version", "3.1.0",
            "--range-expression", "ios/v3.1.0-build.219..HEAD",
            "--date", "2026-12-04",
        )
        self.assertNotIn("{{", prompt)
        self.assertIn("Added Apple Shortcuts sync.", prompt)
        self.assertIn("新增 Apple 快捷指令同步。", prompt)
        self.assertIn("do NOT mechanically concatenate", prompt)

    def test_validate_and_extract_enforces_appstore_plain_text_rules(self):
        en_path = self.repo / "release/changelogs/ios/v3.2.0.md"
        zh_path = self.repo / "release/changelogs/ios/v3.2.0.zh.md"

        en_body = (
            "Unic 3.2 brings one-tap Apple Shortcuts syncing and smoother sync reliability.\n\n"
            "What's New:\n"
            "• Sync clipboard items in the background with Apple Shortcuts.\n\n"
            "Improvements & Fixes:\n"
            "• Improved relay reconnect stability."
        )
        zh_body = (
            "Unic 3.2 带来全新的快捷指令一键同步与更稳定的同步体验。\n\n"
            "【新功能】\n"
            "• 新增 Apple 快捷指令动作，支持后台一键同步剪贴板。\n\n"
            "【优化与修复】\n"
            "• 提升中转连接恢复后的同步稳定性。"
        )
        en_path.write_text(f"## v3.2.0 (ios-appstore) - 2026-12-04\n\n{en_body}\n", encoding="utf-8")
        zh_path.write_text(f"## v3.2.0 (ios-appstore) - 2026-12-04\n\n{zh_body}\n", encoding="utf-8")

        extracted = json.loads(self.run_tool("extract", "--version", "3.2.0"))
        self.assertEqual(extracted["version"], "3.2.0")
        self.assertEqual(extracted["whats_new"]["en-US"], en_body)
        self.assertEqual(extracted["whats_new"]["zh-Hans"], zh_body)

        # Reject PR numbers in App Store copy.
        en_path.write_text(f"## v3.2.0 (ios-appstore) - 2026-12-04\n\n• Shortcuts sync (#2660)\n", encoding="utf-8")
        self.run_tool("validate", "--version", "3.2.0", expect_error="PR references")

        # Reject Markdown headings in App Store copy.
        en_path.write_text(f"## v3.2.0 (ios-appstore) - 2026-12-04\n\n### Features\n\n• Shortcuts sync\n", encoding="utf-8")
        self.run_tool("validate", "--version", "3.2.0", expect_error="Markdown headings")

        # Reject Markdown bold/code in App Store copy.
        en_path.write_text(f"## v3.2.0 (ios-appstore) - 2026-12-04\n\n• **Shortcuts** sync\n", encoding="utf-8")
        self.run_tool("validate", "--version", "3.2.0", expect_error="plain text")

        # Reject overlong UTF-8 body.
        en_path.write_text(f"## v3.2.0 (ios-appstore) - 2026-12-04\n\n{en_body}\n", encoding="utf-8")
        zh_path.write_text(f"## v3.2.0 (ios-appstore) - 2026-12-04\n\n" + ("猫" * 1334) + "\n", encoding="utf-8")
        self.run_tool("validate", "--version", "3.2.0", expect_error="UTF-8 bytes (limit 4000)")


if __name__ == "__main__":
    unittest.main()
