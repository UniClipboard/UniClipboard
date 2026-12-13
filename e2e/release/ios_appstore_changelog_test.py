#!/usr/bin/env python3
"""Unit tests for LLM-synthesized iOS App Store version changelog tooling."""

import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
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

    def run_tool(self, *args, expect_error=None, input_text=None):
        result = subprocess.run(
            [sys.executable, "-B", str(TOOL), *args, "--repo-root", str(self.repo)],
            capture_output=True,
            input=input_text,
            text=True,
            timeout=15,
        )
        if expect_error is not None:
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn(expect_error, result.stderr)
            return None
        self.assertEqual(result.returncode, 0, result.stderr)
        return result.stdout

    def test_plan_requires_authoritative_baseline_and_crosses_skipped_versions(self):
        # Calling plan without ASC credentials or explicit baseline must fail closed.
        self.run_tool("plan", expect_error="baseline")

        # Add an unshipped 3.1.5 build between 3.1.0 (build 219) and 3.2.0 (build 220..224).
        changelogs = self.repo / "release/changelogs/ios"
        (changelogs / "v3.1.5-build.221.md").write_text(
            "## v3.1.5-build.221 (ios) - 2026-12-01\n\n### Features\n\n- Unified transfer center. (#2792)\n",
            encoding="utf-8",
        )
        (changelogs / "v3.1.5-build.221.zh.md").write_text(
            "## v3.1.5-build.221 (ios) - 2026-12-01\n\n### 新功能\n\n- 统一传输中心。(#2792)\n",
            encoding="utf-8",
        )
        subprocess.run(["git", "add", "."], cwd=self.repo, check=True)
        subprocess.run(["git", "commit", "-m", "add 3.1.5"], cwd=self.repo, check=True, capture_output=True)
        subprocess.run(["git", "tag", "ios/v3.1.5-build.221"], cwd=self.repo, check=True)

        # Explicit offline baseline mode resolves cross-version builds (221, 220, 224).
        out = self.run_tool("plan", "--previous-version", "3.1.0", "--previous-build", "219")
        plan = json.loads(out)
        self.assertEqual(plan["version"], "3.2.0")
        self.assertEqual(plan["branch"], "ios-appstore/v3.2.0")
        self.assertEqual(plan["previous_tag"], "ios/v3.1.0-build.219")
        self.assertEqual(plan["previous_version"], "3.1.0")
        self.assertEqual(plan["previous_build"], 219)
        self.assertEqual(plan["range_expression"], "ios/v3.1.0-build.219..HEAD")
        self.assertEqual(plan["build_numbers"], [221, 220, 224])
        self.assertEqual(
            [(b["version"], b["build_number"]) for b in plan["build_changelogs"]],
            [("3.1.5", 221), ("3.2.0", 220), ("3.2.0", 224)],
        )

        # ASC live query mode ignores non-shipped states (3.1.5 IN_REVIEW, 3.2.0 PREPARE_FOR_SUBMISSION)
        # and selects historical live 3.1.0 (REPLACED_WITH_NEW_VERSION, build 219).
        key = self.repo / "fixture.p8"
        subprocess.run(
            ["openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-out", key],
            check=True,
            capture_output=True,
        )

        class ASCHandler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path.startswith("/v1/apps?"):
                    payload = {"data": [{"id": "app-1", "attributes": {"bundleId": "app.uniclipboard.UniClipboard"}}]}
                elif self.path.startswith("/v1/apps/app-1/appStoreVersions"):
                    payload = {
                        "data": [
                            {
                                "id": "v-300",
                                "type": "appStoreVersions",
                                "attributes": {"platform": "IOS", "versionString": "3.0.0", "appStoreState": "REPLACED_WITH_NEW_VERSION"},
                                "relationships": {"build": {"data": {"type": "builds", "id": "b-217"}}},
                            },
                            {
                                "id": "v-310",
                                "type": "appStoreVersions",
                                "attributes": {"platform": "IOS", "versionString": "3.1.0", "appStoreState": "REPLACED_WITH_NEW_VERSION"},
                                "relationships": {"build": {"data": {"type": "builds", "id": "b-219"}}},
                            },
                            {
                                "id": "v-315",
                                "type": "appStoreVersions",
                                "attributes": {"platform": "IOS", "versionString": "3.1.5", "appStoreState": "IN_REVIEW"},
                                "relationships": {"build": {"data": {"type": "builds", "id": "b-221"}}},
                            },
                            {
                                "id": "v-320",
                                "type": "appStoreVersions",
                                "attributes": {"platform": "IOS", "versionString": "3.2.0", "appStoreState": "PREPARE_FOR_SUBMISSION"},
                                "relationships": {"build": {"data": {"type": "builds", "id": "b-224"}}},
                            },
                        ],
                        "included": [
                            {"id": "b-217", "type": "builds", "attributes": {"version": "217"}},
                            {"id": "b-219", "type": "builds", "attributes": {"version": "219"}},
                            {"id": "b-221", "type": "builds", "attributes": {"version": "221"}},
                            {"id": "b-224", "type": "builds", "attributes": {"version": "224"}},
                        ],
                    }
                else:
                    self.send_response(404)
                    self.end_headers()
                    return
                raw = json.dumps(payload).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

        server = ThreadingHTTPServer(("127.0.0.1", 0), ASCHandler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            asc_out = self.run_tool(
                "plan",
                "--key-id", "KEY123",
                "--issuer-id", "ISSUER456",
                "--key-path", str(key),
                "--api-base", f"http://127.0.0.1:{server.server_port}",
                "--fixture",
            )
        finally:
            server.shutdown()
            server.server_close()

        asc_plan = json.loads(asc_out)
        self.assertEqual(asc_plan["previous_tag"], "ios/v3.1.0-build.219")
        self.assertEqual(asc_plan["build_numbers"], [221, 220, 224])

        # Non-ancestor baseline tag must fail closed.
        subprocess.run(["git", "checkout", "-b", "side"], cwd=self.repo, check=True, capture_output=True)
        (self.repo / "side.txt").write_text("x", encoding="utf-8")
        subprocess.run(["git", "add", "side.txt"], cwd=self.repo, check=True)
        subprocess.run(["git", "commit", "-m", "side"], cwd=self.repo, check=True, capture_output=True)
        subprocess.run(["git", "tag", "ios/v3.1.2-build.219"], cwd=self.repo, check=True)
        subprocess.run(["git", "checkout", "main"], cwd=self.repo, check=True, capture_output=True)
        self.run_tool(
            "plan", "--previous-version", "3.1.2", "--previous-build", "219",
            expect_error="ancestor",
        )

    def test_removed_only_preorder_conflict_and_truncated_scan_fail_closed(self):
        key = self.repo / "fixture_removed.p8"
        subprocess.run(
            ["openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-out", key],
            check=True,
            capture_output=True,
        )
        changelogs = self.repo / "release/changelogs/ios"
        (changelogs / "v3.1.5-build.221.md").write_text(
            "## v3.1.5-build.221 (ios) - 2026-12-01\n\n### Features\n\n- Unified transfer center. (#2792)\n",
            encoding="utf-8",
        )
        (changelogs / "v3.1.5-build.221.zh.md").write_text(
            "## v3.1.5-build.221 (ios) - 2026-12-01\n\n### 新功能\n\n- 统一传输中心。(#2792)\n",
            encoding="utf-8",
        )
        subprocess.run(["git", "add", "."], cwd=self.repo, check=True)
        subprocess.run(["git", "commit", "-m", "add 3.1.5"], cwd=self.repo, check=True, capture_output=True)
        subprocess.run(["git", "tag", "ios/v3.1.5-build.221"], cwd=self.repo, check=True)

        asc_state = {
            "versions": [],
            "builds": [
                {"id": "b-219", "type": "builds", "attributes": {"version": "219"}},
                {"id": "b-221", "type": "builds", "attributes": {"version": "221"}},
                {"id": "b-224", "type": "builds", "attributes": {"version": "224"}},
            ],
            "meta": None,
        }

        class ASCHandler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path.startswith("/v1/apps?"):
                    payload = {"data": [{"id": "app-1", "attributes": {"bundleId": "app.uniclipboard.UniClipboard"}}]}
                elif self.path.startswith("/v1/apps/app-1/appStoreVersions"):
                    payload = {"data": asc_state["versions"], "included": asc_state["builds"]}
                    if asc_state["meta"] is not None:
                        payload["meta"] = asc_state["meta"]
                else:
                    self.send_response(404)
                    self.end_headers()
                    return
                raw = json.dumps(payload).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

        server = ThreadingHTTPServer(("127.0.0.1", 0), ASCHandler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            base = f"http://127.0.0.1:{server.server_port}"
            common = ["--key-id", "KEY123", "--issuer-id", "ISSUER456", "--key-path", str(key), "--api-base", base, "--fixture"]

            # 1. DEVELOPER_REMOVED_FROM_SALE on 3.1.5 does not displace confirmed 3.1.0 REPLACED_WITH_NEW_VERSION.
            asc_state["versions"] = [
                {
                    "id": "v-310",
                    "type": "appStoreVersions",
                    "attributes": {"platform": "IOS", "versionString": "3.1.0", "appVersionState": "REPLACED_WITH_NEW_VERSION"},
                    "relationships": {"build": {"data": {"type": "builds", "id": "b-219"}}},
                },
                {
                    "id": "v-315",
                    "type": "appStoreVersions",
                    "attributes": {"platform": "IOS", "versionString": "3.1.5", "appStoreState": "DEVELOPER_REMOVED_FROM_SALE"},
                    "relationships": {"build": {"data": {"type": "builds", "id": "b-221"}}},
                },
                {
                    "id": "v-320",
                    "type": "appStoreVersions",
                    "attributes": {"platform": "IOS", "versionString": "3.2.0", "appVersionState": "READY_FOR_DISTRIBUTION", "appStoreState": "READY_FOR_SALE"},
                    "relationships": {"build": {"data": {"type": "builds", "id": "b-224"}}},
                },
            ]
            plan = json.loads(self.run_tool("plan", *common))
            self.assertEqual(plan["previous_tag"], "ios/v3.1.0-build.219")
            self.assertEqual(plan["build_numbers"], [221, 220, 224])

            # 2. Removed-only / withdrawn pre-order without confirmed prior version must NOT allow --allow-initial-release.
            for uncertain_state in ("DEVELOPER_REMOVED_FROM_SALE", "REMOVED_FROM_SALE", "PREORDER_READY_FOR_SALE"):
                asc_state["versions"] = [
                    {
                        "id": "v-315",
                        "type": "appStoreVersions",
                        "attributes": {"platform": "IOS", "versionString": "3.1.5", "appStoreState": uncertain_state},
                        "relationships": {"build": {"data": {"type": "builds", "id": "b-221"}}},
                    },
                    {
                        "id": "v-320",
                        "type": "appStoreVersions",
                        "attributes": {"platform": "IOS", "versionString": "3.2.0", "appVersionState": "READY_FOR_DISTRIBUTION"},
                        "relationships": {"build": {"data": {"type": "builds", "id": "b-224"}}},
                    },
                ]
                self.run_tool("plan", "--allow-initial-release", *common, expect_error="uncertain")

            # 3. Conflicting appVersionState vs appStoreState fails closed.
            asc_state["versions"] = [
                {
                    "id": "v-310",
                    "type": "appStoreVersions",
                    "attributes": {
                        "platform": "IOS",
                        "versionString": "3.1.0",
                        "appVersionState": "DEVELOPER_REJECTED",
                        "appStoreState": "READY_FOR_SALE",
                    },
                    "relationships": {"build": {"data": {"type": "builds", "id": "b-219"}}},
                },
            ]
            self.run_tool("plan", "--allow-initial-release", *common, expect_error="conflict")

            # 4. Incomplete pagination (meta.paging.total > len(data) with no links.next) fails closed.
            asc_state["versions"] = []
            asc_state["meta"] = {"paging": {"total": 2, "limit": 200}}
            self.run_tool("plan", "--allow-initial-release", *common, expect_error="incomplete")
            asc_state["meta"] = None
        finally:
            server.shutdown()
            server.server_close()

    def test_render_prompt_includes_cross_version_builds(self):
        changelogs = self.repo / "release/changelogs/ios"
        (changelogs / "v3.1.5-build.221.md").write_text(
            "## v3.1.5-build.221 (ios) - 2026-12-01\n\n### Features\n\n- Unified transfer center. (#2792)\n",
            encoding="utf-8",
        )
        (changelogs / "v3.1.5-build.221.zh.md").write_text(
            "## v3.1.5-build.221 (ios) - 2026-12-01\n\n### 新功能\n\n- 统一传输中心。(#2792)\n",
            encoding="utf-8",
        )
        self.run_tool("init", "--version", "3.2.0", "--date", "2026-12-04")
        self.run_tool("validate", "--version", "3.2.0", expect_error="forbidden marker")

        prompt = self.run_tool(
            "render-prompt",
            "--version", "3.2.0",
            "--previous-tag", "ios/v3.1.0-build.219",
            "--previous-version", "3.1.0",
            "--previous-build", "219",
            "--range-expression", "ios/v3.1.0-build.219..HEAD",
            "--date", "2026-12-04",
        )
        self.assertNotIn("{{", prompt)
        self.assertIn("Unified transfer center.", prompt)
        self.assertIn("统一传输中心。", prompt)
        self.assertIn("Added Apple Shortcuts sync.", prompt)
        self.assertIn("新增 Apple 快捷指令同步。", prompt)

    def test_render_prompt_and_plan_reject_missing_or_blank_bilingual_build_inputs(self):
        changelogs = self.repo / "release/changelogs/ios"
        (changelogs / "v3.1.5-build.221.md").write_text(
            "## v3.1.5-build.221 (ios) - 2026-12-01\n\n### Features\n\n- Unified transfer center. (#2792)\n",
            encoding="utf-8",
        )
        (changelogs / "v3.1.5-build.221.zh.md").write_text(
            "## v3.1.5-build.221 (ios) - 2026-12-01\n\n### 新功能\n\n- 统一传输中心。(#2792)\n",
            encoding="utf-8",
        )

        prompt_args = (
            "render-prompt",
            "--version", "3.2.0",
            "--previous-tag", "ios/v3.1.0-build.219",
            "--previous-version", "3.1.0",
            "--previous-build", "219",
            "--range-expression", "ios/v3.1.0-build.219..HEAD",
            "--date", "2026-12-04",
        )

        # 1. Missing Chinese translation in range fails closed for both plan and render-prompt.
        zh_221 = changelogs / "v3.1.5-build.221.zh.md"
        zh_221_orig = zh_221.read_text(encoding="utf-8")
        zh_221.unlink()
        try:
            self.run_tool("plan", "--previous-version", "3.1.0", "--previous-build", "219", expect_error="incomplete bilingual")
            self.run_tool(*prompt_args, expect_error="incomplete bilingual")
        finally:
            zh_221.write_text(zh_221_orig, encoding="utf-8")

        # 2. Missing English file in range fails closed.
        en_220 = changelogs / "v3.2.0-build.220.md"
        en_220_orig = en_220.read_text(encoding="utf-8")
        en_220.unlink()
        try:
            self.run_tool("plan", "--previous-version", "3.1.0", "--previous-build", "219", expect_error="incomplete bilingual")
            self.run_tool(*prompt_args, expect_error="incomplete bilingual")
        finally:
            en_220.write_text(en_220_orig, encoding="utf-8")

        # 3. Whitespace-only or heading-only build changelog fails closed.
        for bad_text in ("   \n\t\n", "## v3.1.5-build.221 (ios) - 2026-12-01\n\n"):
            zh_221.write_text(bad_text, encoding="utf-8")
            try:
                self.run_tool("plan", "--previous-version", "3.1.0", "--previous-build", "219", expect_error="changelog")
                self.run_tool(*prompt_args, expect_error="changelog")
            finally:
                zh_221.write_text(zh_221_orig, encoding="utf-8")

    def test_paired_bilingual_deletion_fails_closed_for_tagged_and_untagged_builds_while_filtering_noise(self):
        with tempfile.TemporaryDirectory(prefix="unic-ios-discovery-") as tmp_dir:
            repo = Path(tmp_dir)
            subprocess.run(["git", "init", "-b", "main"], cwd=repo, check=True, capture_output=True)
            subprocess.run(["git", "config", "user.name", "Test"], cwd=repo, check=True)
            subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=repo, check=True)
            (repo / "release/changelogs/ios").mkdir(parents=True)

            def commit_step(ios_ver, ios_build, android_ver="3.3.0", android_build=229, msg="", write_notes=True, tag=None):
                (repo / "release/products.toml").write_text(
                    "schema = 1\n"
                    f'[products.android]\nversion = "{android_ver}"\nbuild_number = {android_build}\n'
                    'targets = ["android-apk-arm64"]\napplication_id = "app.uniclipboard.android"\nlegacy_build_floor = 204\n'
                    f'[products.ios]\nversion = "{ios_ver}"\nbuild_number = {ios_build}\n'
                    'targets = ["ios-arm64"]\napplication_id = "app.uniclipboard.UniClipboard"\nlegacy_build_floor = 204\n',
                    encoding="utf-8",
                )
                if write_notes:
                    (repo / f"release/changelogs/ios/v{ios_ver}-build.{ios_build}.md").write_text(
                        f"## v{ios_ver}-build.{ios_build} (ios) - 2026-12-08\n\n### Features\n\n- Build {ios_build} EN. (#1{ios_build})\n",
                        encoding="utf-8",
                    )
                    (repo / f"release/changelogs/ios/v{ios_ver}-build.{ios_build}.zh.md").write_text(
                        f"## v{ios_ver}-build.{ios_build} (ios) - 2026-12-08\n\n### 新功能\n\n- 构建 {ios_build} ZH。(#1{ios_build})\n",
                        encoding="utf-8",
                    )
                subprocess.run(["git", "add", "."], cwd=repo, check=True)
                subprocess.run(["git", "commit", "-m", msg or f"{ios_ver}-{ios_build}"], cwd=repo, check=True, capture_output=True)
                if tag:
                    subprocess.run(["git", "tag", tag], cwd=repo, check=True)

            # Baseline 233
            commit_step("3.3.0", 233, tag="ios/v3.3.0-build.233")
            # Tagged 234
            commit_step("3.4.0", 234, tag="ios/v3.4.0-build.234")
            # Unmerged side branch with ios/v3.4.1-build.234 tag (must NOT be included on main!)
            subprocess.run(["git", "checkout", "-b", "side"], cwd=repo, check=True, capture_output=True)
            commit_step("3.4.1", 234, msg="side branch", tag="ios/v3.4.1-build.234")
            subprocess.run(["git", "checkout", "main"], cwd=repo, check=True, capture_output=True)
            # Tagged 235, untagged 236 (skipped build 236 tag), Android-only commit (must NOT invent build), tagged 237 & 238 (skipping non-existent gap if any)
            commit_step("3.5.0", 235, tag="ios/v3.5.0-build.235")
            commit_step("3.5.0", 236, msg="untagged 236")
            commit_step("3.5.0", 236, android_ver="3.5.0", android_build=230, msg="android-only bump", write_notes=False)
            commit_step("3.5.0", 237, tag="ios/v3.5.0-build.237")
            commit_step("3.5.0", 238, tag="ios/v3.5.0-build.238")
            sha_238 = subprocess.check_output(["git", "-C", str(repo), "rev-parse", "HEAD"], text=True).strip()
            # Future 3.6.0-build.239 / 240 on a forward commit while testing at 238 checkout
            commit_step("3.6.0", 239, tag="ios/v3.6.0-build.239")
            commit_step("3.6.0", 240, tag="ios/v3.6.0-build.240")
            subprocess.run(["git", "-C", str(repo), "checkout", "--quiet", sha_238], check=True)

            # Full valid tree must discover 234..238 (including untagged 236, excluding side/android-only/239/240).
            ok_plan = subprocess.run(
                [
                    sys.executable, "-B", str(TOOL), "plan", "--repo-root", str(repo),
                    "--previous-version", "3.3.0", "--previous-build", "233",
                ],
                capture_output=True, text=True, check=True, timeout=15,
            )
            self.assertEqual(json.loads(ok_plan.stdout)["build_numbers"], [234, 235, 236, 237, 238])

            prompt_cmd = [
                sys.executable, "-B", str(TOOL), "render-prompt", "--repo-root", str(repo),
                "--version", "3.5.0", "--previous-tag", "ios/v3.3.0-build.233",
                "--previous-version", "3.3.0", "--previous-build", "233",
                "--range-expression", "ios/v3.3.0-build.233..HEAD", "--date", "2026-12-10",
            ]

            # Paired deletion of tagged 234 must fail closed (no silent shrink to 235..238).
            en_234 = repo / "release/changelogs/ios/v3.4.0-build.234.md"
            zh_234 = repo / "release/changelogs/ios/v3.4.0-build.234.zh.md"
            en_234_txt, zh_234_txt = en_234.read_text(encoding="utf-8"), zh_234.read_text(encoding="utf-8")
            en_234.unlink()
            zh_234.unlink()
            try:
                for cmd in (
                    [sys.executable, "-B", str(TOOL), "plan", "--repo-root", str(repo), "--previous-version", "3.3.0", "--previous-build", "233"],
                    prompt_cmd,
                ):
                    res = subprocess.run(cmd, capture_output=True, text=True, timeout=15)
                    self.assertNotEqual(res.returncode, 0, res.stdout)
                    self.assertEqual(res.stdout, "")
            finally:
                en_234.write_text(en_234_txt, encoding="utf-8")
                zh_234.write_text(zh_234_txt, encoding="utf-8")

            # Paired deletion of UNTAGGED 236 must also fail closed via products.toml history.
            en_236 = repo / "release/changelogs/ios/v3.5.0-build.236.md"
            zh_236 = repo / "release/changelogs/ios/v3.5.0-build.236.zh.md"
            en_236_txt, zh_236_txt = en_236.read_text(encoding="utf-8"), zh_236.read_text(encoding="utf-8")
            en_236.unlink()
            zh_236.unlink()
            try:
                for cmd in (
                    [sys.executable, "-B", str(TOOL), "plan", "--repo-root", str(repo), "--previous-version", "3.3.0", "--previous-build", "233"],
                    prompt_cmd,
                ):
                    res = subprocess.run(cmd, capture_output=True, text=True, timeout=15)
                    self.assertNotEqual(res.returncode, 0, res.stdout)
                    self.assertEqual(res.stdout, "")
            finally:
                en_236.write_text(en_236_txt, encoding="utf-8")
                zh_236.write_text(zh_236_txt, encoding="utf-8")

    def test_fixture_rejects_non_loopback_urls_and_redirects_before_transport(self):
        key = self.repo / "fixture_boundary.p8"
        subprocess.run(
            ["openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-out", key],
            check=True,
            capture_output=True,
        )
        guard_dir = self.repo / "transport-guard"
        guard_dir.mkdir()
        (guard_dir / "sitecustomize.py").write_text(
            "from urllib import request\n"
            "from urllib.error import URLError\n"
            "def deny(self, url, *args, **kwargs):\n"
            "    target = url if isinstance(url, str) else url.full_url\n"
            "    if not target.startswith('http://127.0.0.1:'):\n"
            "        raise URLError('TEST_TRANSPORT_BLOCK: ' + target)\n"
            "    return orig_open(self, url, *args, **kwargs)\n"
            "orig_open = request.OpenerDirector.open\n"
            "request.OpenerDirector.open = deny\n",
            encoding="utf-8",
        )
        import os
        guard_env = {**os.environ, "PYTHONPATH": str(guard_dir)}
        for bad_base in (
            "https://outside-fixture.invalid",
            "http://outside-fixture.invalid",
            "http://localhost:8080",
        ):
            res = subprocess.run(
                [
                    sys.executable, "-B", str(TOOL),
                    "plan", "--repo-root", str(self.repo), "--version", "3.2.0",
                    "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(key),
                    "--api-base", bad_base, "--fixture",
                ],
                env=guard_env,
                capture_output=True,
                text=True,
                timeout=15,
            )
            self.assertNotEqual(res.returncode, 0, res.stdout)
            self.assertNotIn("TEST_TRANSPORT_BLOCK", res.stderr)

        # Loopback fixture server returning HTTP 302 redirect to external host must be refused without dialing redirect target.
        class RedirectHandler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                self.send_response(302)
                self.send_header("Location", "https://outside-fixture.invalid/v1/apps")
                self.end_headers()

        server = ThreadingHTTPServer(("127.0.0.1", 0), RedirectHandler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            res = subprocess.run(
                [
                    sys.executable, "-B", str(TOOL),
                    "plan", "--repo-root", str(self.repo), "--version", "3.2.0",
                    "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(key),
                    "--api-base", f"http://127.0.0.1:{server.server_port}", "--fixture",
                ],
                env=guard_env,
                capture_output=True,
                text=True,
                timeout=15,
            )
            self.assertNotEqual(res.returncode, 0, res.stdout)
            self.assertNotIn("TEST_TRANSPORT_BLOCK", res.stderr)
        finally:
            server.shutdown()
            server.server_close()

        # Inherited HTTP proxy environment must NOT bypass loopback fixture boundary,
        # and cross-origin / cross-port / protocol-relative links.next pagination must fail before dialing.
        proxy_guard_dir = self.repo / "proxy-socket-guard"
        proxy_guard_dir.mkdir()
        (proxy_guard_dir / "sitecustomize.py").write_text(
            "import sys\n"
            "def hook(event, args):\n"
            "    if event == 'socket.connect':\n"
            "        addr = args[1]\n"
            "        host = addr[0] if isinstance(addr, tuple) and addr else str(addr)\n"
            "        if host != '127.0.0.1':\n"
            "            raise RuntimeError(f'SOCKET_NON_LOOPBACK:{host}')\n"
            "sys.addaudithook(hook)\n",
            encoding="utf-8",
        )
        proxy_env = {
            **os.environ,
            "PYTHONPATH": str(proxy_guard_dir),
            "http_proxy": "http://192.0.2.1:45124",
            "HTTP_PROXY": "http://192.0.2.1:45124",
            "https_proxy": "http://192.0.2.1:45124",
            "HTTPS_PROXY": "http://192.0.2.1:45124",
            "no_proxy": "",
            "NO_PROXY": "",
        }
        next_holder = {"next": None}

        class ProxyPaginationAscHandler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path.startswith("/v1/apps?"):
                    payload = {"data": [{"id": "app-1", "attributes": {"bundleId": "app.uniclipboard.UniClipboard"}}]}
                elif self.path.startswith("/v1/apps/app-1/appStoreVersions"):
                    payload = {
                        "data": [
                            {
                                "id": "v-310",
                                "type": "appStoreVersions",
                                "attributes": {"platform": "IOS", "versionString": "3.1.0", "appStoreState": "REPLACED_WITH_NEW_VERSION"},
                                "relationships": {"build": {"data": {"type": "builds", "id": "b-219"}}},
                            }
                        ],
                        "included": [{"id": "b-219", "type": "builds", "attributes": {"version": "219"}}],
                    }
                    if next_holder["next"] is not None:
                        payload["links"] = {"next": next_holder["next"]}
                else:
                    self.send_response(404)
                    self.end_headers()
                    return
                raw = json.dumps(payload).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

        asc_srv = ThreadingHTTPServer(("127.0.0.1", 0), ProxyPaginationAscHandler)
        threading.Thread(target=asc_srv.serve_forever, daemon=True).start()
        try:
            # Valid loopback plan succeeds despite proxy env vars.
            ok = subprocess.run(
                [
                    sys.executable, "-B", str(TOOL),
                    "plan", "--repo-root", str(self.repo), "--version", "3.2.0",
                    "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(key),
                    "--api-base", f"http://127.0.0.1:{asc_srv.server_port}", "--fixture",
                ],
                env=proxy_env,
                capture_output=True,
                text=True,
                timeout=15,
            )
            self.assertEqual(ok.returncode, 0, ok.stderr)
            self.assertNotIn("SOCKET_NON_LOOPBACK", ok.stderr)

            # Cross-origin, cross-port, and protocol-relative links.next must all fail closed without dialing.
            for bad_next in (
                "https://outside-fixture.invalid/v1/apps/app-1/appStoreVersions?cursor=2",
                "http://127.0.0.1:9999/v1/apps/app-1/appStoreVersions?cursor=2",
                "//outside-fixture.invalid/v1/apps/app-1/appStoreVersions?cursor=2",
            ):
                next_holder["next"] = bad_next
                bad = subprocess.run(
                    [
                        sys.executable, "-B", str(TOOL),
                        "plan", "--repo-root", str(self.repo), "--version", "3.2.0",
                        "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(key),
                        "--api-base", f"http://127.0.0.1:{asc_srv.server_port}", "--fixture",
                    ],
                    env=proxy_env,
                    capture_output=True,
                    text=True,
                    timeout=15,
                )
                self.assertNotEqual(bad.returncode, 0, bad.stdout)
                self.assertNotIn("SOCKET_NON_LOOPBACK", bad.stderr)
        finally:
            asc_srv.shutdown()
            asc_srv.server_close()

    def test_write_synthesis_validates_both_locales_before_replacing_skeletons(self):
        self.run_tool("init", "--version", "3.2.0", "--date", "2026-12-04")
        paths = [self.repo / "release/changelogs/ios" / name for name in ("v3.2.0.md", "v3.2.0.zh.md")]
        skeletons = [path.read_bytes() for path in paths]
        command = ("write-synthesis", "--version", "3.2.0", "--date", "2026-12-04")
        notes = {"en-US": "• Improved relay reconnects.", "zh-Hans": "• 改善中转重连。"}

        self.run_tool(*command, input_text='{"en-US":"Missing translation."}', expect_error="en-US and zh-Hans")
        self.run_tool(*command, input_text=json.dumps({**notes, "zh-Hans": "**无效文本**"}), expect_error="plain text")
        self.assertEqual([path.read_bytes() for path in paths], skeletons)

        self.run_tool(*command, input_text=json.dumps(notes))
        for path, text in zip(paths, notes.values(), strict=True):
            self.assertEqual(path.read_text(encoding="utf-8"), f"## v3.2.0 (ios-appstore) - 2026-12-04\n\n{text}\n")
        extracted = json.loads(self.run_tool("extract", "--version", "3.2.0"))
        self.assertEqual(extracted["whats_new"], notes)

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
