#!/usr/bin/env python3
"""Unit and workflow-step tests for prepare-release and release-on-merge."""

import base64
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import tomllib
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))
import prepare_release  # noqa: E402

PREPARE_WORKFLOW = ROOT / ".github/workflows/prepare-release.yml"
MERGE_WORKFLOW = ROOT / ".github/workflows/release-on-merge.yml"
RELEASE_CLI_WORKFLOW = ROOT / ".github/workflows/release-cli.yml"
RELEASE_DESKTOP_WORKFLOW = ROOT / ".github/workflows/release-desktop.yml"
LEGACY_ALPHA_WORKFLOW = ROOT / ".github/workflows/prepare-legacy-desktop-alpha.yml"
PROMPT_TEMPLATE = ROOT / ".github/prompts/prepare-release-changelog.codex.md"


def load_yaml(path):
    try:
        import yaml  # type: ignore
    except ImportError:
        out = subprocess.check_output(
            [
                "ruby",
                "-ryaml",
                "-rjson",
                "-e",
                "puts JSON.generate(YAML.load_file(ARGV[0], aliases: true))",
                str(path),
            ],
            text=True,
        )
        return json.loads(out)
    return yaml.safe_load(path.read_text(encoding="utf-8"))


def workflow_on(workflow):
    for key in ("on", True, "true"):
        if key in workflow:
            return workflow[key]
    raise KeyError("workflow is missing 'on' trigger block")


def workflow_step(workflow, job, step_name):
    for step in workflow["jobs"][job]["steps"]:
        if step.get("name") == step_name:
            return step
    raise AssertionError(f"missing step {job}/{step_name}")


def run_bash(cwd, script, env):
    full_env = {**os.environ, **env}
    # Prevent host BASH_ENV hooks from prepending real binaries ahead of fake test shims.
    full_env.pop("BASH_ENV", None)
    full_env.pop("ENV", None)
    return subprocess.run(
        ["bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", script],
        cwd=cwd,
        env=full_env,
        text=True,
        capture_output=True,
        check=True,
    )


def run_git(cwd, *args):
    return subprocess.check_output(
        ["git", *args], cwd=cwd, text=True, stderr=subprocess.PIPE
    ).strip()


FIXTURE_PRODUCTS_TOML = """schema = 1

[products.cli]
version = "2.0.0"
build_number = 7
targets = ["darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64", "windows-amd64", "windows-arm64"]

[products.desktop]
version = "2.0.0"
build_number = 8
targets = ["darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64", "windows-amd64", "windows-arm64"]
cli_version = "2.0.0"
cli_build_number = 3
cli_manifest_sha256 = "e09cf4ed4ca6c357c585d11660ca64583d565901af64e15c5a6a8ca8e46fbdc4"

cli_artifact_run_id = 45138690798
# Configure the durable raw Ed25519 public key before enabling in-app updates.
update_public_key = "4/pGKRfV8KGneAnMEci+DnpdrnoFLM5uVhDq0Kp/pvk="

[products.android]
version = "3.0.0"
build_number = 205
targets = ["android-apk-arm64", "android-aab"]
application_id = "app.uniclipboard.android"
legacy_build_floor = 204

[products.harmonyos]
version = "0.1.0"
build_number = 3
targets = ["harmonyos-arm64"]
application_id = "app.uniclipboard.huawei"
legacy_build_floor = 0

[products.ios]
version = "3.0.0"
build_number = 205
targets = ["ios-arm64"]
application_id = "app.uniclipboard.UniClipboard"
legacy_build_floor = 204
"""


class PrepareReleaseScriptTests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="unic-prepare-release-test-"))
        self.repo = self.tmp / "repo"
        self.repo.mkdir()
        run_git(self.repo, "init", "-b", "main")
        run_git(self.repo, "config", "user.name", "Release Test")
        run_git(self.repo, "config", "user.email", "release@example.test")
        (self.repo / "release").mkdir(parents=True)
        (self.repo / "release/products.toml").write_text(
            FIXTURE_PRODUCTS_TOML, encoding="utf-8", newline="\n"
        )
        run_git(self.repo, "add", ".")
        run_git(self.repo, "commit", "-m", "initial")

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def write_inventory(self, data):
        path = self.tmp / "inventory.json"
        path.write_text(json.dumps(data), encoding="utf-8")
        return path

    def run_cli(self, *args, input_text=None):
        return subprocess.check_output(
            [sys.executable, str(ROOT / "tools/release/prepare_release.py"), *args],
            cwd=self.repo,
            input=input_text,
            text=True,
        )

    def test_plan_desktop_alpha_respects_tags_and_reservations(self):
        inv = self.write_inventory(
            {
                "tags": [
                    "desktop/v2.0.0-build.11",
                    "joint-release/alpha/v2.0.0/45810962595-11-12",
                ],
                "releases": [
                    {
                        "tag_name": "desktop/v2.0.0-build.11",
                        "draft": False,
                        "prerelease": True,
                    }
                ],
                "npm_cli_builds": [],
            }
        )
        out = json.loads(
            self.run_cli(
                "plan",
                "--platform",
                "desktop",
                "--channel",
                "alpha",
                "--metadata",
                str(self.repo / "release/products.toml"),
                "--repo-root",
                str(self.repo),
                "--offline-inventory",
                str(inv),
            )
        )
        self.assertEqual(out["version"], "2.0.0")
        self.assertEqual(out["build_number"], 13)
        self.assertEqual(out["branch"], "release/desktop-alpha-v2.0.0-build.13")
        self.assertEqual(out["previous_tag"], "desktop/v2.0.0-build.11")
        self.assertNotIn("desktop_notes", out)
        self.assertEqual(out["needs_acceptance"], "false")

    def test_plan_desktop_stable_picks_highest_accepted_or_warns(self):
        inv_accepted = self.write_inventory(
            {
                "tags": [
                    "v1.6.2",
                    "desktop/v2.0.0-build.11",
                    "joint-release/accepted/v2.0.0-build.10",
                    "joint-release/accepted/v2.0.0-build.11",
                ],
                "releases": [
                    {"tag_name": "v1.6.2", "draft": False, "prerelease": False},
                    {
                        "tag_name": "desktop/v2.0.0-build.11",
                        "draft": False,
                        "prerelease": True,
                    },
                ],
            }
        )
        out = json.loads(
            self.run_cli(
                "plan",
                "--platform",
                "desktop",
                "--channel",
                "stable",
                "--version",
                "v2.0.0",
                "--metadata",
                str(self.repo / "release/products.toml"),
                "--repo-root",
                str(self.repo),
                "--offline-inventory",
                str(inv_accepted),
            )
        )
        self.assertEqual(out["build_number"], 11)
        self.assertEqual(out["branch"], "release/desktop-stable-v2.0.0-build.11")
        self.assertEqual(out["previous_tag"], "v1.6.2")
        self.assertEqual(out["needs_acceptance"], "false")

        inv_unaccepted = self.write_inventory(
            {
                "tags": ["desktop/v2.0.0-build.11"],
                "releases": [],
            }
        )
        out2 = json.loads(
            self.run_cli(
                "plan",
                "--platform",
                "desktop",
                "--channel",
                "stable",
                "--version",
                "2.0.0",
                "--metadata",
                str(self.repo / "release/products.toml"),
                "--repo-root",
                str(self.repo),
                "--offline-inventory",
                str(inv_unaccepted),
            )
        )
        self.assertEqual(out2["needs_acceptance"], "true")

    def test_plan_cli_respects_npm_builds_and_new_version(self):
        inv = self.write_inventory(
            {
                "tags": ["cli/v2.0.0-build.10"],
                "releases": [
                    {
                        "tag_name": "cli/v2.0.0-build.10",
                        "draft": False,
                        "prerelease": True,
                    }
                ],
                "npm_cli_builds": [9, 10, 11],
            }
        )
        out = json.loads(
            self.run_cli(
                "plan",
                "--platform",
                "cli",
                "--channel",
                "alpha",
                "--version",
                "2.0.0",
                "--metadata",
                str(self.repo / "release/products.toml"),
                "--repo-root",
                str(self.repo),
                "--offline-inventory",
                str(inv),
            )
        )
        self.assertEqual(out["build_number"], 12)
        self.assertEqual(out["previous_tag"], "cli/v2.0.0-build.10")

        out_new = json.loads(
            self.run_cli(
                "plan",
                "--platform",
                "cli",
                "--channel",
                "stable",
                "--version",
                "2.1.0",
                "--metadata",
                str(self.repo / "release/products.toml"),
                "--repo-root",
                str(self.repo),
                "--offline-inventory",
                str(self.write_inventory({"tags": [], "releases": [], "npm_cli_builds": []})),
            )
        )
        self.assertEqual(out_new["version"], "2.1.0")
        self.assertEqual(out_new["build_number"], 1)

    def test_plan_mobile_advances_monotonically_across_versions(self):
        inv = self.write_inventory(
            {
                "tags": ["android/v2.5.0-build.205", "harmonyos/v0.1.0-build.208"],
                "releases": [],
                "npm_cli_builds": [],
            }
        )
        out = json.loads(
            self.run_cli(
                "plan",
                "--platform",
                "mobile",
                "--channel",
                "alpha",
                "--version",
                "2.6.0",
                "--metadata",
                str(self.repo / "release/products.toml"),
                "--repo-root",
                str(self.repo),
                "--offline-inventory",
                str(inv),
            )
        )
        self.assertEqual(out["version"], "2.6.0")
        self.assertEqual(out["build_number"], 209)
        self.assertEqual(out["branch"], "release/mobile-alpha-v2.6.0-build.209")
        self.assertEqual(out["previous_tag"], "android/v2.5.0-build.205")
        self.assertEqual(
            out["changelog_files"].splitlines(),
            [
                "release/changelogs/android/v2.6.0-build.209.md",
                "release/changelogs/android/v2.6.0-build.209.zh.md",
                "release/changelogs/ios/v2.6.0-build.209.md",
                "release/changelogs/ios/v2.6.0-build.209.zh.md",
                "release/changelogs/harmonyos/v2.6.0-build.209.md",
                "release/changelogs/harmonyos/v2.6.0-build.209.zh.md",
            ],
        )
        self.assertEqual(out["ios_previous_tag"], run_git(self.repo, "rev-parse", "HEAD"))

        self.assertEqual(out["harmonyos_previous_tag"], "harmonyos/v0.1.0-build.208")

    def test_harmonyos_invitation_lifecycle(self):
        target = ["--platform", "harmonyos"]
        root = ["--repo-root", str(self.repo)]
        meta = ["--metadata", str(self.repo / "release/products.toml")]
        run_git(self.repo, "tag", "harmonyos/v0.1.0-build.3")
        plan = json.loads(self.run_cli("plan", *target, "--channel", "alpha", "--local-only", *root, *meta))
        self.assertEqual(plan["branch"], "release/harmonyos-alpha-v0.1.0-build.4")
        self.assertEqual(plan["previous_tag"], "harmonyos/v0.1.0-build.3")
        identity = [*target, "--version", "0.1.0", "--build-number", "4"]
        self.run_cli("bump", *identity, *meta)
        self.run_cli("init-changelog", *identity, "--date", "2027-01-01", *root)
        args = ["parse-branch", "--validate-repo", *root, "--branch"]
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_cli(*args, plan["branch"])
        self.run_cli("write-changelog", *identity, "--date", "2027-01-01", *root,
                     "--previous-tag", plan["previous_tag"],
                     input_text=json.dumps(prepare_release.MAINTENANCE_CHANGELOG))
        parsed = json.loads(self.run_cli(*args, plan["branch"]))
        self.assertEqual(parsed["workflows"], "release-harmonyos.yml")
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_cli(*args, "release/harmonyos-alpha-v0.1.0-build.5")
        products = tomllib.loads(Path(meta[1]).read_text())["products"]
        for name in ("android", "ios"):
            self.assertEqual(products[name]["build_number"], 205)

    def test_mobile_changelog_and_dispatch_lifecycle(self):
        identity = [
            "--platform", "mobile", "--version", "3.0.0", "--build-number", "207",
        ]
        repo_root = ["--repo-root", str(self.repo)]
        for product in ("android", "ios", "harmonyos"):
            run_git(self.repo, "tag", f"{product}/v3.0.0-build.206")
        (self.repo / "app/desktop").mkdir(parents=True)
        (self.repo / "app/desktop/menu.go").write_text("package menu\n", encoding="utf-8")
        run_git(self.repo, "add", "app/desktop/menu.go")
        run_git(self.repo, "commit", "-m", "Improve Desktop menus")
        output = self.tmp / "github-output"
        self.run_cli(
            "render-prompt", "--platform", "ios", "--channel", "alpha",
            "--version", "3.0.0", "--build-number", "207",
            "--previous-tag", "ios/v3.0.0-build.206", "--previous-version", "3.0.0-build.206",
            "--range-expression", "ios/v3.0.0-build.206..HEAD",
            "--github-output", str(output), *repo_root,
        )
        output_line = output.read_text(encoding="utf-8").strip()
        key, value = output_line.split("=", 1)
        self.assertEqual(key, "maintenance")
        self.assertEqual(json.loads(value), prepare_release.MAINTENANCE_CHANGELOG)

        (self.repo / "app/mobile/locales/en").mkdir(parents=True)
        (self.repo / "app/mobile/locales/en/share.json").write_text('{"share": "Share UI"}', encoding="utf-8")
        (self.repo / "app/harmonyos").mkdir()
        (self.repo / "app/harmonyos/Share.ets").write_text("// share")
        run_git(self.repo, "add", "app/mobile/locales/en/share.json", "app/harmonyos/Share.ets")
        run_git(self.repo, "commit", "-m", "Improve mobile sharing (#2445)")
        source_commit = run_git(self.repo, "rev-parse", "HEAD")
        self.run_cli(
            "bump", *identity, "--channel", "alpha",
            "--metadata", str(self.repo / "release/products.toml"),
        )
        self.run_cli("init-changelog", *identity, "--date", "2026-11-28", *repo_root)
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_cli("validate-changelog", *identity, *repo_root)

        items = {
            "harmonyos": ("Share text on HarmonyOS.", "支持在鸿蒙上分享文本。"),
            "android": ("Share text from Android.", "支持从 Android 分享文本。"),
            "ios": ("Import photos with the iOS Share Extension.", "支持通过 iOS 分享扩展导入照片。"),
        }
        files = []
        for product, notes in items.items():
            output.unlink(missing_ok=True)
            prompt = self.run_cli(
                "render-prompt", "--template", str(PROMPT_TEMPLATE), "--platform", product,
                "--channel", "alpha", "--version", "3.0.0", "--build-number", "207",
                "--previous-tag", f"{product}/v3.0.0-build.206",
                "--previous-version", "3.0.0-build.206",
                "--range-expression", f"{product}/v3.0.0-build.206..HEAD",
                "--date", "2026-11-28", "--output", str(self.tmp / "prompt.md"),
                "--github-output", str(output), *repo_root,
            )
            self.assertEqual(prompt, "")
            self.assertTrue(output.read_text(encoding="utf-8").startswith("prompt<<"))
            prompt = (self.tmp / "prompt.md").read_text(encoding="utf-8")
            self.assertNotIn("{{", prompt)
            self.assertIn(f"{product}/v3.0.0-build.206..HEAD", prompt)
            self.assertIn(f"{source_commit} Improve mobile sharing (#2445)", prompt)
            if product == "harmonyos":
                self.assertIn("app/harmonyos/Share.ets", prompt)
            else:
                self.assertIn("app/mobile/locales/en/share.json", prompt)
            self.assertNotIn("initial", prompt)
            self.assertNotIn("android-notes.json", prompt)
            bodies = {
                "en-US": f"### Features\n\n- {notes[0]}",
                "zh-Hans": f"### 新功能\n\n- {notes[1]}",
            }
            inputs = {
                locale: f"{body} (#3114) (commit {source_commit})"
                for locale, body in bodies.items()
            }
            command = (
                "write-changelog", "--platform", product, *identity[2:],
                "--date", "2026-11-28", "--previous-tag", f"{product}/v3.0.0-build.206", *repo_root,
            )
            paths = [
                self.repo / f"release/changelogs/{product}/v3.0.0-build.207{suffix}.md"
                for suffix in ("", ".zh")
            ]
            before = [path.read_bytes() for path in paths]
            too_long = "中" * (1400 if product == "ios" else 4001)
            for invalid in (
                {"en-US": inputs["en-US"]},
                {**inputs, "zh-Hans": too_long},
                {**inputs, "zh-Hans": "<!-- placeholder -->"},
                {**inputs, "zh-Hans": "未经证实的 PR #9999"},
            ):
                with self.assertRaises(subprocess.CalledProcessError):
                    self.run_cli(*command, input_text=json.dumps(invalid))
                self.assertEqual(before, [path.read_bytes() for path in paths])
            response = json.dumps(inputs)
            if product == "ios":
                response = f"```json\n{response}\n```"
            for suffix in ("", "</result>"):
                self.run_cli(*command, input_text=response + suffix)
            for path, body in zip(paths, bodies.values(), strict=True):
                heading = f"## v3.0.0-build.207 ({product}) - 2026-11-28"
                self.assertEqual(path.read_text(encoding="utf-8"), f"{heading}\n\n{body} (#2445)\n")
                files.append(path)

        self.run_cli("validate-changelog", *identity, *repo_root)
        parse_args = (
            "parse-branch", "--branch", "release/mobile-alpha-v3.0.0-build.207",
            "--validate-repo", *repo_root,
        )
        self.assertEqual(
            json.loads(self.run_cli(*parse_args))["workflows"],
            "release-android.yml,release-ios.yml,release-harmonyos.yml",
        )
        files[-1].unlink()
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_cli(*parse_args)
        self.assertFalse((self.repo / "release/changelogs/mobile").exists())
        self.assertFalse((self.repo / "release/android-notes.json").exists())

    def test_bump_preserves_lf_comments_and_unrelated_sections(self):
        meta_path = self.repo / "release/products.toml"
        shutil.copy2(ROOT / "release/products.toml", meta_path)
        before = tomllib.loads(meta_path.read_text(encoding="utf-8"))
        next_mobile_build = (
            max(
                before["products"]["android"]["build_number"],
                before["products"]["ios"]["build_number"],
            )
            + 1
        )
        self.run_cli(
            "bump",
            "--platform",
            "mobile",
            "--channel",
            "alpha",
            "--version",
            "2.6.0",
            "--build-number",
            str(next_mobile_build),
            "--metadata",
            str(meta_path),
        )
        raw = meta_path.read_bytes()
        self.assertNotIn(b"\r\n", raw)
        self.assertIn(b"# Configure the durable raw Ed25519 public key", raw)
        parsed = tomllib.loads(raw.decode("utf-8"))
        self.assertEqual(parsed["products"]["android"]["version"], "2.6.0")
        self.assertEqual(parsed["products"]["android"]["build_number"], next_mobile_build)
        self.assertEqual(parsed["products"]["ios"]["version"], "2.6.0")
        self.assertEqual(parsed["products"]["ios"]["build_number"], next_mobile_build)
        # Unrelated sections untouched.
        self.assertEqual(parsed["products"]["desktop"], before["products"]["desktop"])
        self.assertEqual(parsed["products"]["cli"], before["products"]["cli"])

    def test_finalize_changelog_attributes_both_languages_to_source_commits(self):
        run_git(self.repo, "commit", "--allow-empty", "-m", "Old feature (#3000)")
        baseline = run_git(self.repo, "rev-parse", "HEAD")
        run_git(self.repo, "switch", "-c", "history")
        run_git(self.repo, "commit", "--allow-empty", "-m", "Reveal History files (#3001)")
        history = run_git(self.repo, "rev-parse", "HEAD")
        run_git(self.repo, "switch", "main")
        run_git(self.repo, "commit", "--allow-empty", "-m", "Refresh AUR lock (#3114)")
        run_git(self.repo, "merge", "--no-ff", "-m", "Merge pull request #3115 from test/history", "history")
        run_git(self.repo, "commit", "--allow-empty", "-m", "Retain the position menu (#3154)")
        position = run_git(self.repo, "rev-parse", "HEAD")
        run_git(self.repo, "commit", "--allow-empty", "-m", "Keep delivery details open")
        delivery = run_git(self.repo, "rev-parse", "HEAD")

        paths = prepare_release.changelog_paths("desktop", "2.5.0", 9)
        for relative, labels in zip(paths, (
            ("Reveal History files", "Retain the menu", "Keep details open", "Old feature", "Unknown source"),
            ("显示历史文件", "保持菜单打开", "保持详情展开", "旧功能", "来源不明"),
        ), strict=True):
            path = self.repo / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(
                "## v2.5.0-build.9 (desktop) - 2026-12-13\n\n### Features\n\n"
                f"- {labels[0]} (#3114) (commit {history})\n"
                f"- {labels[1]} (commit {position})\n"
                f"- {labels[2]} (commit {delivery})\n"
                f"- {labels[3]} (commit {baseline})\n"
                f"- {labels[4]} (#3114)\n",
                encoding="utf-8",
            )

        self.run_cli(
            "finalize-changelog", "--repo-root", str(self.repo),
            "--platform", "desktop", "--version", "2.5.0", "--build-number", "9",
            "--previous-tag", baseline,
        )

        for relative, bullets in zip(paths, (
            ["- Reveal History files (#3115)", "- Retain the menu (#3154)",
             "- Keep details open", "- Old feature", "- Unknown source"],
            ["- 显示历史文件 (#3115)", "- 保持菜单打开 (#3154)",
             "- 保持详情展开", "- 旧功能", "- 来源不明"],
        ), strict=True):
            self.assertEqual((self.repo / relative).read_text(encoding="utf-8").splitlines()[4:], bullets)

    def test_finalize_changelog_handles_fullwidth_chinese_commit_citations_and_rejects_leaks(self):
        baseline = run_git(self.repo, "rev-parse", "HEAD")
        run_git(self.repo, "commit", "--allow-empty", "-m", "Unify iOS floating header (#3442)")
        pr_commit = run_git(self.repo, "rev-parse", "HEAD")
        run_git(self.repo, "commit", "--allow-empty", "-m", "Preserve palette edits in PNG copies")
        direct_commit = run_git(self.repo, "rev-parse", "HEAD")

        en_rel, zh_rel = prepare_release.changelog_paths("ios", "3.8.0", 260)
        en_path = self.repo / en_rel
        zh_path = self.repo / zh_rel
        en_path.parent.mkdir(parents=True, exist_ok=True)
        en_path.write_text(
            "## v3.8.0-build.260 (ios) - 2026-12-23\n\n### Features\n\n"
            f"- Unified the floating header. (commit {pr_commit})\n\n"
            "### Fixes\n\n"
            f"- Preserved palette edits in PNG copies. (commit {direct_commit})\n",
            encoding="utf-8",
        )
        zh_path.write_text(
            "## v3.8.0-build.260 (ios) - 2026-12-23\n\n### 新功能\n\n"
            f"- 统一悬浮式顶部栏。（#9999）（commit {pr_commit}）\n\n"
            "### 修复\n\n"
            f"- 修复复制 PNG 时调色板编辑丢失的问题。（commit {direct_commit}）\n",
            encoding="utf-8",
        )

        self.run_cli(
            "finalize-changelog", "--repo-root", str(self.repo),
            "--platform", "ios", "--version", "3.8.0", "--build-number", "260",
            "--previous-tag", baseline,
        )
        self.assertEqual(
            en_path.read_text(encoding="utf-8"),
            "## v3.8.0-build.260 (ios) - 2026-12-23\n\n### Features\n\n"
            "- Unified the floating header. (#3442)\n\n"
            "### Fixes\n\n"
            "- Preserved palette edits in PNG copies.\n",
        )
        self.assertEqual(
            zh_path.read_text(encoding="utf-8"),
            "## v3.8.0-build.260 (ios) - 2026-12-23\n\n### 新功能\n\n"
            "- 统一悬浮式顶部栏。 (#3442)\n\n"
            "### 修复\n\n"
            "- 修复复制 PNG 时调色板编辑丢失的问题。\n",
        )

        zh_path.write_text(
            "## v3.8.0-build.260 (ios) - 2026-12-23\n\n### 修复\n\n"
            f"- 中间残留（commit {direct_commit}）的说明。\n",
            encoding="utf-8",
        )
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_cli(
                "finalize-changelog", "--repo-root", str(self.repo),
                "--platform", "ios", "--version", "3.8.0", "--build-number", "260",
                "--previous-tag", baseline,
            )

    def test_render_prompt_filters_noise_and_labels_shared_engine_for_mobile(self):
        run_git(self.repo, "tag", "ios/v3.8.0-build.258")
        run_git(self.repo, "tag", "android/v3.8.0-build.258")

        def commit_files(files, message):
            for rel, content in files.items():
                target = self.repo / rel
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text(content, encoding="utf-8")
                run_git(self.repo, "add", rel)
            run_git(self.repo, "commit", "-m", message)
            return run_git(self.repo, "rev-parse", "HEAD")

        desktop_sha = commit_files(
            {
                "app/desktop/internal/desktopui/panel.go": "package desktopui\n",
                "internal/desktopkeys/keys.go": "package desktopkeys\n",
                "internal/winjob/job.go": "package winjob\n",
            },
            "feat(desktop): add Windows Quick Panel shortcut",
        )
        docs_sha = commit_files(
            {
                "docs/architecture/pipeline.md": "# Pipeline\n",
                "engine/clipboard_echo_e2e_test.go": "package engine\n",
            },
            "docs(shared): explain clipboard echo checks",
        )
        shared_sha = commit_files(
            {
                "internal/tcnet/tcnet.go": "package tcnet\n",
                "engine/internal/clipboard/image.go": "package clipboard\n",
                "app/desktop/internal/desktopui/live.go": "package desktopui\n",
            },
            "fix(shared): retry Tailcat transport startup on pairing\n\n"
            "Retry built-in transport startup during pairing when an earlier attempt failed.\n\n"
            "Docs-Verified: docs/architecture/pipeline.md\n"
            "Review-Source: verifier\n",
        )
        ios_sha = commit_files(
            {
                "app/ios/Unic/History.swift": "struct History {}\n",
            },
            "feat(ios): unify floating root header",
        )
        both_mobile_sha = commit_files(
            {
                "app/mobile/locales/en/sync.json": "{}\n",
                "engine/api/devices.go": "package api\n",
            },
            "feat(shared): unify device pairing across paths",
        )

        ios_prompt = self.run_cli(
            "render-prompt", "--template", str(PROMPT_TEMPLATE), "--platform", "ios",
            "--channel", "alpha", "--version", "3.8.0", "--build-number", "260",
            "--previous-tag", "ios/v3.8.0-build.258", "--previous-version", "3.8.0-build.258",
            "--range-expression", "ios/v3.8.0-build.258..HEAD", "--date", "2026-12-23",
            "--repo-root", str(self.repo),
        )
        self.assertNotIn(desktop_sha, ios_prompt)
        self.assertNotIn(docs_sha, ios_prompt)
        self.assertIn(f"{shared_sha} fix(shared): retry Tailcat transport startup on pairing", ios_prompt)
        self.assertIn("Scope: shared-engine (compiled into ios via bindings/mobile)", ios_prompt)
        self.assertIn("Summary: Retry built-in transport startup during pairing when an earlier attempt failed.", ios_prompt)
        self.assertNotIn("Docs-Verified:", ios_prompt)
        self.assertNotIn("Review-Source:", ios_prompt)
        self.assertIn("Shared engine paths: engine/internal/clipboard/image.go, internal/tcnet/tcnet.go", ios_prompt)
        self.assertIn("Other platform paths: app/desktop/internal/desktopui/live.go", ios_prompt)
        self.assertIn(f"{ios_sha} feat(ios): unify floating root header", ios_prompt)
        self.assertIn(f"{both_mobile_sha} feat(shared): unify device pairing across paths", ios_prompt)
        self.assertIn("Scope: direct, shared-engine (compiled into ios via bindings/mobile)", ios_prompt)

        android_prompt = self.run_cli(
            "render-prompt", "--template", str(PROMPT_TEMPLATE), "--platform", "android",
            "--channel", "alpha", "--version", "3.8.0", "--build-number", "260",
            "--previous-tag", "android/v3.8.0-build.258", "--previous-version", "3.8.0-build.258",
            "--range-expression", "android/v3.8.0-build.258..HEAD", "--date", "2026-12-23",
            "--repo-root", str(self.repo),
        )
        self.assertNotIn(desktop_sha, android_prompt)
        self.assertNotIn(docs_sha, android_prompt)
        self.assertNotIn(ios_sha, android_prompt)
        self.assertIn(f"{shared_sha} fix(shared): retry Tailcat transport startup on pairing", android_prompt)
        self.assertIn("Scope: shared-engine (compiled into android via bindings/mobile)", android_prompt)
        self.assertIn(f"{both_mobile_sha} feat(shared): unify device pairing across paths", android_prompt)

    def test_changelog_init_render_validate_and_parse_branch(self):
        run_git(self.repo, "tag", "desktop/v2.0.0-build.11")
        self.run_cli(
            "bump",
            "--platform",
            "desktop",
            "--channel",
            "alpha",
            "--version",
            "2.0.0",
            "--build-number",
            "13",
            "--metadata",
            str(self.repo / "release/products.toml"),
        )
        self.run_cli(
            "init-changelog",
            "--platform",
            "desktop",
            "--version",
            "2.0.0",
            "--build-number",
            "13",
            "--date",
            "2026-11-26",
            "--repo-root",
            str(self.repo),
        )
        # Skeleton must fail validation until placeholders are replaced.
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_cli(
                "validate-changelog",
                "--platform",
                "desktop",
                "--version",
                "2.0.0",
                "--build-number",
                "13",
                "--repo-root",
                str(self.repo),
            )

        # Render prompt and verify all tokens were substituted.
        prompt_out = self.tmp / "prompt.md"
        self.run_cli(
            "render-prompt",
            "--template",
            str(PROMPT_TEMPLATE),
            "--platform",
            "desktop",
            "--channel",
            "alpha",
            "--version",
            "2.0.0",
            "--build-number",
            "13",
            "--previous-tag",
            "desktop/v2.0.0-build.11",
            "--previous-version",
            "2.0.0-build.11",
            "--range-expression",
            "desktop/v2.0.0-build.11..HEAD",
            "--repo-root",
            str(self.repo),
            "--date",
            "2026-11-26",
            "--output",
            str(prompt_out),
        )
        prompt_text = prompt_out.read_text(encoding="utf-8")
        self.assertNotIn("{{", prompt_text)
        self.assertNotIn("release/desktop-notes.json", prompt_text)
        self.assertIn("desktop/v2.0.0-build.11..HEAD", prompt_text)
        self.assertIn("(commit <full SHA>)", prompt_text)

        # Finalize changelog files.
        en_file = self.repo / "release/changelogs/desktop/v2.0.0-build.13.md"
        zh_file = self.repo / "release/changelogs/desktop/v2.0.0-build.13.zh.md"
        en_changelog = "## v2.0.0-build.13 (desktop) - 2026-11-26\n\n### Features\n\n- Show pairing QR codes (#2403)\n"
        en_file.write_text(en_changelog + "<!-- zh -->\n", encoding="utf-8")
        zh_file.write_text(
            "## v2.0.0-build.13 (desktop) - 2026-11-26\n\n### 新功能\n\n- 支持展示配对二维码 (#2403)\n",
            encoding="utf-8",
        )
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_cli(
                "validate-changelog",
                "--platform",
                "desktop",
                "--version",
                "2.0.0",
                "--build-number",
                "13",
                "--repo-root",
                str(self.repo),
            )

        en_file.write_text(en_changelog, encoding="utf-8")
        self.run_cli(
            "validate-changelog",
            "--platform",
            "desktop",
            "--version",
            "2.0.0",
            "--build-number",
            "13",
            "--repo-root",
            str(self.repo),
        )

        parsed = json.loads(
            self.run_cli(
                "parse-branch",
                "--branch",
                "release/desktop-alpha-v2.0.0-build.13",
                "--validate-repo",
                "--repo-root",
                str(self.repo),
            )
        )
        self.assertEqual(parsed["platform"], "desktop")
        self.assertEqual(parsed["channel"], "alpha")
        self.assertEqual(parsed["version"], "2.0.0")
        self.assertEqual(parsed["build_number"], 13)
        self.assertEqual(parsed["workflows"], "publish-desktop.yml")


class WorkflowExecutionTests(unittest.TestCase):
    def setUp(self):
        self.prepare_wf = load_yaml(PREPARE_WORKFLOW)
        self.merge_wf = load_yaml(MERGE_WORKFLOW)
        self.tmp = Path(tempfile.mkdtemp(prefix="unic-wf-test-"))

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def test_android_signing_reuses_published_lineage(self):
        workflow = load_yaml(ROOT / ".github/workflows/release-android.yml")
        step = workflow_step(workflow, "build", "Sign and verify candidate")
        signing = step["run"]
        proof = "release/android-signing-lineage.b64"
        expected = "4d5dba89742db676aa86877db90043dcd97d0b98e71d351398db281371751879"
        self.assertEqual(hashlib.sha256(base64.b64decode((ROOT / proof).read_bytes())).hexdigest(), expected)
        self.assertIn(expected, signing)
        self.assertNotIn("ANDROID_LEGACY_KEYSTORE", step["env"])
        self.assertNotIn("app/expo", signing)
        self.assertNotIn("--next-signer", signing)
        self.assertIn('--lineage "$lineage"', signing)
        self.assertIn("--rotation-min-sdk-version 28", signing)
        self.assertIn('--ks "$keystore"', signing)
        self.assertIn('"$actual_lineage" != "$expected_lineage"', signing)
        self.assertIn('--require-v3-rotation-from "$legacy_expected_sha256"', signing)

        # A corrupt proof must fail before even invoking the build tools.
        dest = self.tmp / proof
        dest.parent.mkdir()
        dest.write_bytes(base64.b64encode(b"invalid proof"))
        with self.assertRaises(subprocess.CalledProcessError) as failed:
            run_bash(self.tmp, signing, {key: "test" for key in step["env"]})
        self.assertIn("FAILED", failed.exception.stdout)

    def test_android_publication_requires_in_place_upgrade(self):
        jobs = load_yaml(ROOT / ".github/workflows/release-android.yml")["jobs"]
        upload = next(step for step in jobs["build"]["steps"]
                      if step.get("with", {}).get("name") == "mobile-android-candidate")
        self.assertIn("!dist/mobile-android/*.idsig", upload["with"]["path"].splitlines())
        self.assertEqual(jobs["deliver"]["needs"], ["build", "upgrade"])
        check = jobs["upgrade"]
        self.assertEqual(check["needs"], "build")
        self.assertEqual(check["if"], "${{ !cancelled() && needs.build.result == 'success' }}")
        self.assertNotIn("environment", check)
        self.assertNotIn("continue-on-error", check)
        cases = check["strategy"]["matrix"]["include"]
        self.assertEqual({(c["previous"], c["pages"]) for c in cases},
                         {("3.9.0-272", 4096), ("3.10.0-273", 4096), ("3.10.0-273", 16384)})
        for case in cases:
            self.assertRegex(case["digest"], r"^[0-9a-f]{64}$")
        commands = "\n".join(step.get("run", "") for step in check["steps"])
        self.assertIn("sha256sum -c SHA256SUMS", commands)
        self.assertIn('echo "$DIGEST  previous.apk" | sha256sum -c -', commands)
        self.assertIn("e2e/mobile/android_upgrade.py", commands)

    def test_android_upgrade_waits_for_stable_boot(self):
        workflow = load_yaml(ROOT / ".github/workflows/release-android.yml")
        step = workflow_step(workflow, "upgrade", "Check signed APK upgrade and retained data")
        script = step["run"]
        wait = script[script.index("boot_ready()"):script.index("adb -s emulator-5554 shell input keyevent")]
        # Simulate an ADB disconnect after two successful probes, then a new boot.
        probes = """
pid=$$
tick=0
sleep() { tick=$((tick + 1)); }
timeout() {
  if [[ "$*" == *user_setup_complete* ]]; then (( tick >= 6 )); return; fi
  if (( tick == 2 )); then return 255; fi
  if (( tick == 3 )); then echo 0; else echo 1; fi
}
"""
        for pages, tick in [(4096, 8), (16384, 10)]:
            subprocess.run(["bash", "-ec", probes + f"PAGES={pages}\n" + wait + f'test "$tick" = {tick}'],
                           check=True, timeout=10)
        failed = subprocess.run(["bash", "-ec", probes + "sleep() { SECONDS=999; }\n" + wait],
                                capture_output=True, text=True, timeout=10)
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn("did not become ready", failed.stderr)

    def test_android_play_testing_tracks(self):
        workflow = load_yaml(ROOT / ".github/workflows/release-android.yml")
        inputs = workflow_on(workflow)["workflow_dispatch"]["inputs"]
        self.assertNotIn("play_track", inputs)
        for flag in ("publish", "publish_play", "build_aab"):
            self.assertIs(inputs[flag]["default"], False)
        jobs = workflow["jobs"]
        self.assertEqual(jobs["build"]["env"]["BUILD_AAB"],
                         "${{ inputs.publish || inputs.publish_play || inputs.build_aab }}")
        self.assertEqual(jobs["play"]["if"], "inputs.publish || inputs.publish_play")
        self.assertEqual(jobs["play"]["needs"], ["build", "upgrade"])
        self.assertEqual(jobs["deliver"]["if"], "inputs.publish")

        candidate = self.tmp / "dist/mobile-android"
        candidate.mkdir(parents=True)
        bundle = candidate / "unic-android-3.9.0-265.aab"
        bundle.write_bytes(b"fixture")
        (candidate / "aab-candidate.json").write_text(json.dumps({
            "application_id": "app.uniclipboard.android", "build_number": 265, "version": "3.9.0",
            "artifact": {"name": bundle.name},
        }))
        bin_dir = self.tmp / "bin"
        bin_dir.mkdir()
        for name, command in (("gem", "exit 0"), ("fastlane", 'echo "$@"')):
            tool = bin_dir / name
            tool.write_text("#!/bin/bash\n" + command + "\n")
            tool.chmod(0o755)
        upload = workflow_step(workflow, "play", "Upload AAB to Google Play internal testing")
        output = self.tmp / "outputs"
        result = run_bash(self.tmp, upload["run"], {
            "GITHUB_OUTPUT": str(output),
            "PATH": f"{bin_dir}{os.pathsep}{os.environ['PATH']}",
            "PLAY_SERVICE_ACCOUNT_JSON": "{}", "TMPDIR": str(self.tmp),
        })
        args = result.stdout.split()
        self.assertEqual(args[args.index("--track") + 1], "internal")
        self.assertEqual(args[args.index("--aab") + 1], bundle.relative_to(self.tmp).as_posix())
        self.assertEqual(args[args.index("--release_status") + 1], "completed")
        self.assertNotIn("--track_promote_to", args)
        self.assertFalse(Path(args[args.index("--json_key") + 1]).exists())

        closed = jobs["play-closed"]
        self.assertEqual(closed["needs"], "play")
        self.assertEqual(closed["if"], "inputs.publish")
        promote = workflow_step(workflow, "play-closed", "Promote the internal version to closed Alpha")
        values = dict(line.split("=", 1) for line in output.read_text().splitlines())
        self.assertEqual(jobs["play"]["outputs"]["source_sha"], "${{ needs.build.outputs.source_sha }}")
        self.assertEqual(closed["steps"][0]["with"]["ref"], "${{ needs.play.outputs.source_sha }}")
        notes = workflow_step(workflow, "play-closed", "Prepare closed Alpha release notes")
        self.assertEqual(values["version"], "3.9.0")
        self.assertEqual(notes["env"]["VERSION"], "${{ needs.play.outputs.version }}")
        self.assertEqual(notes["env"]["VERSION_CODE"], "${{ needs.play.outputs.version_code }}")
        source = self.tmp / "release/changelogs/android"
        source.mkdir(parents=True)
        (self.tmp / "tools").symlink_to(ROOT / "tools")
        note_env = {"VERSION": values["version"], "VERSION_CODE": values["version_code"]}
        for suffix, text in (("", "Native Android"), (".zh", "原生重构")):
            if suffix:
                with self.assertRaises(subprocess.CalledProcessError):
                    run_bash(self.tmp, notes["run"], note_env)
            (source / f"v3.9.0-build.265{suffix}.md").write_text(
                f"## v3.9.0-build.265 (android) - 2027-01-01\n\n### Changes\n- {text}\n"
            )
        run_bash(self.tmp, notes["run"], note_env)
        env = {"PATH": f"{bin_dir}{os.pathsep}{os.environ['PATH']}", "SUPPLY_JSON_KEY_DATA": "{}"}
        for key, field in (("APP", "app"), ("VERSION_CODE", "version_code")):
            self.assertEqual(jobs["play"]["outputs"][field], "${{ steps.upload.outputs." + field + " }}")
            self.assertEqual(promote["env"][key], "${{ needs.play.outputs." + field + " }}")
            env[key] = values[field]
        args = run_bash(self.tmp, promote["run"], env).stdout.split()
        self.assertEqual(args[args.index("--package_name") + 1], "app.uniclipboard.android")
        self.assertEqual(args[args.index("--track") + 1], "internal")
        self.assertEqual(args[args.index("--track_promote_to") + 1], "alpha")
        self.assertEqual(args[args.index("--version_code") + 1], "265")
        self.assertEqual(args[args.index("--skip_upload_changelogs") + 1], "false")
        metadata = self.tmp / args[args.index("--metadata_path") + 1]
        for language, text in (("en-US", "Native Android"), ("zh-CN", "原生重构")):
            self.assertEqual((metadata / language / "changelogs/265.txt").read_text(), f"- {text}\n")
        self.assertNotIn("--aab", args)
        self.assertNotIn("production", args)
        with self.assertRaises(subprocess.CalledProcessError):
            run_bash(self.tmp, promote["run"], {**env, "VERSION_CODE": ""})

    def test_native_play_and_direct_builds_are_isolated(self):
        workflow = load_yaml(ROOT / ".github/workflows/release-android.yml")
        step = workflow_step(workflow, "build", "Build Android release APKs (and optional AAB)")
        self.assertEqual(step["working-directory"], "app/android")
        project = self.tmp / "android"
        output = project / "build/outputs/apk/release"
        output.mkdir(parents=True)
        (output / "unic-android-release-unsigned.apk").write_bytes(b"direct")
        (project / "gradlew").write_text('echo "$@"\n')
        for bundle in ("false", "true"):
            result = run_bash(project, step["run"], {
                "RUNNER_TEMP": str(self.tmp), "APK_ABIS": "arm64-v8a x86_64", "BUILD_AAB": bundle,
            })
            calls = result.stdout.splitlines()
            self.assertEqual(len(calls), 3 if bundle == "true" else 2)
            for command, abi in zip(calls[:2], ("arm64-v8a", "x86_64")):
                self.assertIn(f"assembleRelease -PunicChannel=direct -PunicAbiFilters={abi}", command)
                self.assertEqual((self.tmp / f"unsigned-{abi}.apk").read_bytes(), b"direct")
            if bundle == "true":
                self.assertIn("bundleRelease -PunicChannel=play -PunicAbiFilters=arm64-v8a,x86_64", calls[2])

    def test_android_apks_follow_release_source_with_or_without_play_bundle(self):
        workflow = load_yaml(ROOT / ".github/workflows/release-android.yml")
        script = workflow_step(workflow, "build", "Select APK architectures for the release source")["run"]
        metadata = self.tmp / "release/products.toml"
        metadata.parent.mkdir()
        current = (ROOT / "release/products.toml").read_text(encoding="utf-8")
        legacy = FIXTURE_PRODUCTS_TOML
        dual_arm = legacy.replace('"android-aab"', '"android-apk-armv7", "android-aab"')
        dual_64 = legacy.replace('"android-aab"', '"android-apk-x86_64", "android-aab"')
        for source, abis, targets in (
            (legacy, "arm64-v8a", "android/arm64"),
            (dual_arm, "arm64-v8a armeabi-v7a", "android/arm64,android/arm"),
            (dual_64, "arm64-v8a x86_64", "android/arm64,android/amd64"),
            (current, "arm64-v8a armeabi-v7a x86_64", "android/arm64,android/arm,android/amd64"),
        ):
            metadata.write_text(source, encoding="utf-8")
            for bundle in ("false", "true"):
                with self.subTest(abis=abis, build_aab=bundle):
                    output = self.tmp / "output"
                    output.write_text("", encoding="utf-8")
                    run_bash(ROOT, script, {
                        "UNIC_RELEASE_SOURCE_ROOT": str(self.tmp),
                        "GITHUB_ENV": str(output), "GITHUB_OUTPUT": str(output), "BUILD_AAB": bundle,
                    })
                    values = dict(line.split("=", 1) for line in output.read_text().splitlines())
                    expected = targets + (",android/amd64" if bundle == "true" and "x86_64" not in abis else "")
                    self.assertEqual(values["APK_ABIS"], abis)
                    self.assertEqual(values["UNIC_ANDROID_ABI_TARGETS"], expected)
                    self.assertEqual(values["build_armv7"], "true" if "armeabi-v7a" in abis else "false")
                    self.assertEqual(values["build_x86_64"], "true" if "x86_64" in abis else "false")

    def make_sandbox(self, branch):
        origin = self.tmp / "origin.git"
        repo = self.tmp / "work"
        run_git(self.tmp, "init", "--bare", str(origin))
        run_git(self.tmp, "clone", str(origin), str(repo))
        run_git(repo, "config", "user.name", "Release Test")
        run_git(repo, "config", "user.email", "release@example.test")
        (repo / "release").mkdir(parents=True)
        shutil.copy2(ROOT / "release/products.toml", repo / "release/products.toml")
        run_git(repo, "add", ".")
        run_git(repo, "commit", "-m", "initial")
        base_sha = run_git(repo, "rev-parse", "HEAD")
        run_git(repo, "push", "origin", "HEAD:main")
        run_git(repo, "checkout", "-b", branch)
        (repo / "release/changelogs/desktop").mkdir(parents=True)
        (repo / "release/changelogs/desktop/v2.0.0-build.13.md").write_text(
            "## v2.0.0-build.13 (desktop) - 2026-11-26\n\n### Features\n\n- Add feature (#1)\n",
            encoding="utf-8",
        )
        (repo / "release/changelogs/desktop/v2.0.0-build.13.zh.md").write_text(
            "## v2.0.0-build.13 (desktop) - 2026-11-26\n\n### Features\n\n- 新增功能 (#1)\n",
            encoding="utf-8",
        )
        run_git(repo, "add", ".")
        run_git(repo, "commit", "-m", "prepare release")
        return origin, repo, base_sha

    def test_codex_scheduler_permission_is_scoped_to_daily_alpha(self):
        codex = workflow_step(self.prepare_wf, "changelog", "Codex generate changelog")["with"]
        self.assertEqual(
            codex["allow-users"],
            "${{ inputs.daily_alpha && github.event_name == 'schedule' "
            "&& github.workflow_ref == 'UniClipboard/UniClipboard/.github/workflows/daily-alpha.yml@refs/heads/main' "
            "&& github.actor_id == '251440992' && github.actor || '' }}",
        )
        self.assertNotIn("allow-bots", codex)
        ios_codex = workflow_step(
            self.prepare_wf, "ios_changelog", "Codex generate changelog"
        )["with"]
        self.assertEqual(ios_codex["allow-users"], codex["allow-users"])

    def test_daily_alpha_checks_the_restored_merge_command_before_push(self):
        steps = self.prepare_wf["jobs"]["publish"]["steps"]
        names = [step.get("name") for step in steps]
        check = workflow_step(self.prepare_wf, "publish", "Check daily Alpha merge command")
        self.assertEqual(check["if"], "inputs.daily_alpha")
        self.assertLess(names.index("Restore release branch"), steps.index(check))
        self.assertLess(steps.index(check), names.index("Push release branch"))
        run_bash(ROOT, check["run"], {"BASE_BRANCH": "main"})
        with self.assertRaises(subprocess.CalledProcessError):
            run_bash(ROOT, check["run"], {"BASE_BRANCH": "other"})

        # A rolled-back checkpoint can plan a release but lack the merge command.
        tool = self.tmp / "tools/release/prepare_release.py"
        tool.parent.mkdir(parents=True)
        tool.write_text(
            "import argparse\np = argparse.ArgumentParser()\n"
            "p.add_subparsers().add_parser('plan')\np.parse_args()\n",
            encoding="utf-8",
        )
        with self.assertRaises(subprocess.CalledProcessError) as error:
            run_bash(self.tmp, check["run"], {"BASE_BRANCH": "main"})
        self.assertIn("merge-daily-alpha", error.exception.stderr)

    def test_workflows_declare_expected_triggers_and_codex_reuse(self):
        # PyYAML parses bare `on` as boolean True; Ruby Psych + JSON stringifies it as "true".
        on_cfg = workflow_on(self.prepare_wf)
        inputs = on_cfg["workflow_dispatch"]["inputs"]
        self.assertEqual(set(inputs.keys()), {"platform", "channel", "version", "base_branch", "release_source"})
        self.assertEqual(inputs["platform"]["options"], ["desktop", "cli", "mobile", "android", "ios", "harmonyos"])
        self.assertEqual(inputs["channel"]["options"], ["alpha", "stable"])

        codex_step = workflow_step(self.prepare_wf, "changelog", "Codex generate changelog")
        self.assertEqual(codex_step["uses"], "openai/codex-action@v1")
        self.assertIn("CODEX_API_ENDPOINT", codex_step["with"]["responses-api-endpoint"])
        self.assertIn("CODEX_API_KEY", codex_step["with"]["openai-api-key"])

        # codex-action drop-sudo can only run once per job, so a joint mobile
        # release finalizes the iOS changelog in its own job.
        ios_codex_step = workflow_step(
            self.prepare_wf,
            "ios_changelog",
            "Codex generate changelog",
        )
        self.assertEqual(ios_codex_step["uses"], "openai/codex-action@v1")
        self.assertEqual(
            self.prepare_wf["env"]["RELEASE_CHANGELOG_MODEL"],
            "${{ vars.CODEX_MODEL || 'gpt-6-luna' }}",
        )
        self.assertEqual(
            self.prepare_wf["env"]["RELEASE_CHANGELOG_EFFORT"],
            "${{ vars.CODEX_REASONING_EFFORT || '' }}",
        )
        for step in (codex_step, ios_codex_step):
            self.assertEqual(step["with"]["model"], "${{ env.RELEASE_CHANGELOG_MODEL }}")
            self.assertEqual(step["with"]["effort"], "${{ env.RELEASE_CHANGELOG_EFFORT }}")
            self.assertEqual(step["with"]["sandbox"], "read-only")
            self.assertEqual(step["with"]["output-schema"], "${{ env.RELEASE_CHANGELOG_SCHEMA }}")
        codex_jobs = sorted(
            job_name
            for job_name, job in self.prepare_wf["jobs"].items()
            if any(
                step.get("uses") == "openai/codex-action@v1" for step in job.get("steps", [])
            )
        )
        self.assertEqual(codex_jobs, ["changelog", "harmonyos_changelog", "ios_changelog"])
        for job, step_name, previous_tag in (
            ("changelog", "Validate changelog output", "previous_tag"),
            ("ios_changelog", "Validate changelog output", "ios_previous_tag"),
            ("harmonyos_changelog", "Validate changelog output", "harmonyos_previous_tag"),
        ):
            validate_step = workflow_step(self.prepare_wf, job, step_name)
            self.assertEqual(self.prepare_wf["jobs"][job]["env"]["PREVIOUS_TAG"], "${{ needs.prepare.outputs." + previous_tag + " }}")
            self.assertIn('write-changelog \\', validate_step["run"])
            self.assertIn('--previous-tag "$PREVIOUS_TAG"', validate_step["run"])
        self.assertIn("ios_changelog", self.prepare_wf["jobs"]["publish"]["needs"])
        self.assertIn("harmonyos_changelog", self.prepare_wf["jobs"]["publish"]["needs"])
        self.assertIn("needs.harmonyos_changelog.result == 'success'", self.prepare_wf["jobs"]["publish"]["if"])
        self.assertIn("ios_changelog", self.prepare_wf["jobs"]["harmonyos_changelog"]["needs"])

        merge_on = workflow_on(self.merge_wf)
        self.assertEqual(merge_on["pull_request"]["types"], ["closed"])
        self.assertEqual(merge_on["pull_request"]["branches"], ["main"])

    def test_release_uses_checked_commit_when_main_moves(self):
        branch = "release/desktop-alpha-v2.0.0-build.13"
        _, repo, accepted = self.make_sandbox(branch)
        candidate = run_git(repo, "rev-parse", "HEAD")
        run_git(repo, "checkout", "-b", "moving-main", accepted)
        (repo / "later.go").write_text("package later\n")
        run_git(repo, "add", "later.go")
        run_git(repo, "commit", "-m", "unrelated product work")
        moved = run_git(repo, "rev-parse", "HEAD")
        step = workflow_step(self.prepare_wf, "prepare", "Pin release base")
        output = self.tmp / "selected-base"
        env = {
            "GITHUB_SHA": moved, "BASE_BRANCH": "main", "GITHUB_OUTPUT": str(output),
            "RELEASE_SOURCE": accepted,
        }
        run_git(repo, "tag", "-a", "tag-object", "-m", "not a commit", accepted)
        for bad in ("main", accepted[:10], candidate, run_git(repo, "rev-parse", "tag-object")):
            with self.assertRaises(subprocess.CalledProcessError):
                run_bash(repo, step["run"], {**env, "RELEASE_SOURCE": bad})
        run_bash(repo, step["run"], env)
        self.assertIn("sha=" + accepted, output.read_text().splitlines())
        self.assertEqual(run_git(repo, "rev-parse", "HEAD"), accepted)

        # A dispatch without an explicit earlier approval still belongs to
        # the triggering SHA, even if the runner observes a later main.
        run_git(repo, "checkout", "moving-main")
        output.unlink()
        run_bash(repo, step["run"], {**env, "GITHUB_SHA": accepted, "RELEASE_SOURCE": ""})
        self.assertEqual(run_git(repo, "rev-parse", "HEAD"), accepted)
        self.assertFalse((repo / "later.go").exists())
        run_git(repo, "checkout", "moving-main")
        run_git(repo, "merge", "--no-ff", "-m", "merge release", candidate)
        merged = run_git(repo, "rev-parse", "HEAD")
        self.assertNotEqual(merged, candidate)
        self.assertTrue((repo / "later.go").exists())
        jobs = self.merge_wf["jobs"]
        self.assertEqual(jobs["release_gate"]["with"]["source_sha"], "${{ github.event.pull_request.head.sha }}")
        locked = "${{ needs.release_gate.outputs.source_sha }}"
        checkout = workflow_step(self.merge_wf, "dispatch", "Checkout verified release source")
        self.assertEqual(checkout["with"]["ref"], locked)
        dispatch = workflow_step(self.merge_wf, "dispatch", "Dispatch build and release workflow")
        self.assertEqual(dispatch["env"]["SOURCE_SHA"], locked)
        run_git(repo, "checkout", "--detach", candidate)
        self.assertFalse((repo / "later.go").exists())
        self.assertTrue((repo / "release/changelogs/desktop/v2.0.0-build.13.md").is_file())

    def test_checkpoint_bundle_push_idempotency_and_pr_creation(self):
        branch = "release/desktop-alpha-v2.0.0-build.13"
        origin, repo, base_sha = self.make_sandbox(branch)
        runner_temp = self.tmp / "runner-temp"
        runner_temp.mkdir()

        # Save checkpoint in prepare, restore in changelog.
        run_bash(
            repo,
            workflow_step(self.prepare_wf, "prepare", "Save release checkpoint")["run"],
            {"BASE_SHA": base_sha, "RUNNER_TEMP": str(runner_temp)},
        )
        ckpt_dir = runner_temp / "release-checkpoint"
        ckpt_dir.mkdir()
        shutil.copy2(runner_temp / "release.bundle", ckpt_dir / "release.bundle")

        next_repo = self.tmp / "changelog-work"
        run_git(self.tmp, "clone", str(origin), str(next_repo))
        run_git(next_repo, "checkout", base_sha)
        restore_env = {"BRANCH": branch, "RUNNER_TEMP": str(runner_temp), "BASE_SHA": base_sha}
        for job in ("changelog", "ios_changelog", "harmonyos_changelog", "publish"):
            self.assertEqual(self.prepare_wf["jobs"][job]["env"]["BASE_SHA"],
                             "${{ needs.release_gate.outputs.source_sha }}")
            with self.assertRaises(subprocess.CalledProcessError):
                run_bash(next_repo, workflow_step(self.prepare_wf, job, "Restore release branch")["run"],
                         {**restore_env, "BASE_SHA": "0" * 40})
        run_bash(
            next_repo,
            workflow_step(self.prepare_wf, "changelog", "Restore release branch")["run"],
            restore_env,
        )
        self.assertEqual(run_git(next_repo, "rev-parse", "HEAD"), run_git(repo, "rev-parse", "HEAD"))
        self.assertEqual(run_git(next_repo, "branch", "--show-current"), branch)

        # Idempotent push succeeds twice, rejects diverged remote.
        push_script = workflow_step(self.prepare_wf, "publish", "Push release branch")["run"]
        run_bash(next_repo, push_script, {"BRANCH": branch})
        run_bash(next_repo, push_script, {"BRANCH": branch})

        (next_repo / "manual.txt").write_text("manual edit\n", encoding="utf-8")
        run_git(next_repo, "add", "manual.txt")
        run_git(next_repo, "commit", "-m", "manual")
        run_git(next_repo, "push", "origin", branch)
        run_git(next_repo, "reset", "--hard", "HEAD~1")
        with self.assertRaises(subprocess.CalledProcessError) as ctx:
            run_bash(next_repo, push_script, {"BRANCH": branch})
        self.assertIn("refusing to overwrite", ctx.exception.stderr)

        # Idempotent PR creation with fake gh.
        fake_bin = self.tmp / "bin"
        fake_bin.mkdir()
        gh_path = fake_bin / "gh"
        gh_path.write_text(
            """#!/usr/bin/env bash
set -euo pipefail
case "$1 $2" in
  'pr list')
    if [ -f "$RUNNER_TEMP/pr-created" ]; then cat "$RUNNER_TEMP/pr-created"; fi
    ;;
  'pr create')
    test ! -f "$RUNNER_TEMP/pr-created"
    grep -q 'Release desktop v2.0.0-build.13 (alpha)' "$RUNNER_TEMP/release-pr-body.md"
    grep -q 'Add feature (#1)' "$RUNNER_TEMP/release-pr-body.md"
    echo 'https://github.com/UniClipboard/UniClipboard/pull/9999' | tee "$RUNNER_TEMP/pr-created"
    ;;
  *) exit 1 ;;
esac
""",
            encoding="utf-8",
        )
        gh_path.chmod(0o755)
        gh_env_file = self.tmp / "github-env"
        gh_out_file = self.tmp / "github-out"
        pr_script = workflow_step(self.prepare_wf, "publish", "Create pull request")["run"]
        pr_env = {
            "BASE_BRANCH": "main",
            "BASE_SHA": base_sha,
            "PLATFORM": "desktop",
            "CHANNEL": "alpha",
            "VERSION": "2.0.0",
            "BUILD_NUMBER": "13",
            "IDENTITY": "v2.0.0-build.13",
            "BRANCH": branch,
            "CHANGELOG_FILES": (
                "release/changelogs/desktop/v2.0.0-build.13.md\n"
                "release/changelogs/desktop/v2.0.0-build.13.zh.md"
            ),
            "PREVIOUS_TAG": "desktop/v2.0.0-build.11",
            "NEEDS_ACCEPTANCE": "false",
            "RUNNER_TEMP": str(runner_temp),
            "GITHUB_ENV": str(gh_env_file),
            "GITHUB_OUTPUT": str(gh_out_file),
            "PATH": f"{fake_bin}{os.pathsep}{os.environ['PATH']}",
        }
        run_bash(next_repo, pr_script, pr_env)
        run_bash(next_repo, pr_script, pr_env)
        self.assertEqual(
            gh_env_file.read_text(encoding="utf-8").strip().splitlines(),
            [
                "PR_URL=https://github.com/UniClipboard/UniClipboard/pull/9999",
                "PR_URL=https://github.com/UniClipboard/UniClipboard/pull/9999",
            ],
        )

    def test_desktop_stable_prepares_pr_when_alpha_files_are_already_committed(self):
        identity = "v2.0.0-build.13"
        branch = f"release/desktop-stable-{identity}"
        _, repo, _ = self.make_sandbox(branch)
        shutil.copytree(ROOT / "tools/release", repo / "tools/release")
        (repo / "release/products.toml").write_text(
            prepare_release.update_toml_section(FIXTURE_PRODUCTS_TOML, "desktop", "2.0.0", 13),
            encoding="utf-8", newline="\n",
        )
        run_git(repo, "add", "release/products.toml", "tools")
        run_git(repo, "commit", "-m", "record Alpha metadata")
        base_sha = run_git(repo, "rev-parse", "HEAD")
        output = self.tmp / "github-output"
        env = {
            "PLATFORM": "desktop",
            "CHANNEL": "stable",
            "IDENTITY": identity,
            "VERSION": "2.0.0",
            "BUILD_NUMBER": "13",
            "RELEASE_DATE": "2026-12-13",
            "BASE_SHA": base_sha,
            "RUNNER_TEMP": str(self.tmp),
            "GITHUB_OUTPUT": str(output),
        }
        for step in ("Update product metadata", "Generate changelog skeleton"):
            run_bash(repo, workflow_step(self.prepare_wf, "prepare", step)["run"], env)
        self.assertEqual(run_git(repo, "status", "--porcelain"), "")

        for step in ("Commit release metadata", "Save release checkpoint"):
            run_bash(repo, workflow_step(self.prepare_wf, "prepare", step)["run"], env)
        self.assertEqual(run_git(repo, "log", "-1", "--format=%(trailers:key=Release-Base,valueonly)"), base_sha)
        request = f"release/promotions/desktop/{identity}.md"
        self.assertEqual(run_git(repo, "diff", "--name-only", base_sha, "HEAD"), request)
        self.assertIn(f"promotion_request={request}\n", output.read_text(encoding="utf-8"))
        shutil.copytree(ROOT / "tools/release", self.tmp / "workflow-source/tools/release")
        env.update(PROMOTION_REQUEST=request, CODEX_API_KEY="")
        validate = workflow_step(self.prepare_wf, "changelog", "Validate existing promotion changelogs")
        writer = workflow_step(self.prepare_wf, "changelog", "Validate changelog output")
        self.assertEqual(validate["if"], "env.PROMOTION_REQUEST != ''")
        self.assertEqual(writer["if"], "env.PROMOTION_REQUEST == ''")
        run_bash(repo, validate["run"], env)
        self.assertEqual(run_git(repo, "status", "--porcelain"), "")
        run_bash(repo, workflow_step(self.prepare_wf, "changelog", "Save release checkpoint")["run"], env)

        head = run_git(repo, "rev-parse", "HEAD")
        self.assertEqual(
            run_git(repo, "bundle", "list-heads", str(self.tmp / "release.bundle")),
            f"{head} HEAD",
        )
        run_bash(
            repo,
            f'python3 tools/release/prepare_release.py parse-branch --branch "{branch}" --validate-repo --repo-root .',
            env,
        )

    def test_release_on_merge_dispatch_routing_all_platforms(self):
        fake_bin = self.tmp / "dispatch-bin"
        fake_bin.mkdir()
        log_file = self.tmp / "gh-calls.log"
        gh_path = fake_bin / "gh"
        gh_path.write_text(
            f"""#!/usr/bin/env bash
set -euo pipefail
case "$1 $2" in
  "release view")
    [[ -n "${{EXISTING_SOURCE:-}}" ]] || exit 1
    echo '{{"isDraft":false,"isPrerelease":true}}'
    exit 0 ;;
  "api "*/git/matching-refs/*)
    [[ -z "${{QUERY_FAILURE:-}}" ]] || exit 1
    if [[ -n "${{EXISTING_SOURCE:-}}${{TAG_SOURCE:-}}" ]]; then echo true; else echo false; fi
    exit 0 ;;
  "api "*/git/refs)
    [[ "$*" == *"ref=refs/tags/harmonyos/v2.5.0-build.207"* && "$*" == *"sha=$SOURCE_SHA"* ]] || exit 1
    (set -C; echo "$SOURCE_SHA" > "$RUNNER_TEMP/tag")
    exit 0 ;;
  "api "*/commits/refs/tags/*)
    if [[ -n "${{TAG_SOURCE:-${{EXISTING_SOURCE:-}}}}" ]]; then
      echo "${{TAG_SOURCE:-$EXISTING_SOURCE}}"
    else
      cat "$RUNNER_TEMP/tag"
    fi
    exit 0 ;;
  "release create") test -s "$RUNNER_TEMP/tag" ;;
  "api "*) exit 1 ;;
esac
printf '%s\\n' "$*" >> {json.dumps(str(log_file))}
""",
            encoding="utf-8",
        )
        gh_path.chmod(0o755)
        dispatch_script = workflow_step(
            self.merge_wf, "dispatch", "Dispatch build and release workflow"
        )["run"]
        job = self.merge_wf["jobs"]["harmonyos"]
        self.assertEqual(job["needs"], ["release_gate", "dispatch"])
        self.assertEqual(job["if"], "needs.dispatch.outputs.platform == 'mobile' || needs.dispatch.outputs.platform == 'harmonyos'")
        publish = workflow_step(self.merge_wf, "harmonyos", "Publish and dispatch HarmonyOS")["run"]
        repo = self.tmp / "dispatch-source"
        notes = repo / "release/changelogs/harmonyos"
        notes.mkdir(parents=True)
        run_git(repo, "init", "-b", "main")
        for suffix in (".md", ".zh.md"):
            (notes / ("v2.5.0-build.207" + suffix)).write_text("Notes " + suffix + "\n")
        run_git(repo, "add", ".")
        run_git(repo, "-c", "user.name=Tester", "-c", "user.email=test@example.org", "commit", "-m", "release")
        source = run_git(repo, "rev-parse", "HEAD")
        env = {
            "BUILD_NUMBER": "207", "RUNNER_TEMP": str(self.tmp),
            "GITHUB_REPOSITORY": "example/repo",
            "BASE_REF": "main",
            "PATH": f"{fake_bin}{os.pathsep}{os.environ['PATH']}",
        }
        for wrong in ("", source[:10], "0" * 40):
            with self.assertRaises(subprocess.CalledProcessError):
                run_bash(repo, dispatch_script, {**env, "PLATFORM": "mobile", "CHANNEL": "alpha", "SOURCE_SHA": wrong})
            self.assertFalse(log_file.exists())

        harmony = [
            f"release create harmonyos/v2.5.0-build.207 --repo example/repo --verify-tag --prerelease --latest=false --title Unic HarmonyOS 2.5.0 (build 207) --notes-file {self.tmp}/harmonyos.md",
            f"workflow run release-harmonyos.yml --repo example/repo --ref main -f tag=harmonyos/v2.5.0-build.207 -f expected_source={source}",
        ]
        cases = [
            ({"PLATFORM": "harmonyos", "CHANNEL": "alpha", "VERSION": "2.5.0"}, harmony),
            (
                {"PLATFORM": "desktop", "CHANNEL": "alpha", "VERSION": "2.0.0"},
                [
                    f"workflow run publish-desktop.yml --repo example/repo --ref main -f channel=alpha -f version=2.0.0 -f expected_source={source}"
                ],
            ),
            (
                {"PLATFORM": "desktop", "CHANNEL": "stable", "VERSION": "2.0.0", "BUILD_NUMBER": "13"},
                [
                    f"workflow run publish-desktop.yml --repo example/repo --ref main -f channel=stable -f version=2.0.0 -f expected_source={source} -f accepted_build=13"
                ],
            ),
            (
                {"PLATFORM": "cli", "CHANNEL": "alpha", "VERSION": "2.0.0"},
                [
                    f"workflow run release-cli.yml --repo example/repo --ref main -f channel=alpha -f expected_source={source}"
                ],
            ),
            (
                {"PLATFORM": "mobile", "CHANNEL": "alpha", "VERSION": "2.5.0"},
                [
                    f"workflow run release-android.yml --repo example/repo --ref main -f channel=alpha -f publish=true -f expected_source={source}",
                    f"workflow run release-ios.yml --repo example/repo --ref main -f channel=alpha -f expected_source={source} -f publish=true",
                ] + harmony,
            ),
            (
                {"PLATFORM": "mobile", "CHANNEL": "stable", "VERSION": "2.5.0"},
                [
                    f"workflow run release-android.yml --repo example/repo --ref main -f channel=stable -f publish=true -f expected_source={source}",
                    f"workflow run release-ios.yml --repo example/repo --ref main -f channel=stable -f expected_source={source} -f publish=true",
                ] + harmony,
            ),
            (
                {"PLATFORM": "android", "CHANNEL": "alpha", "VERSION": "2.5.0"},
                [
                    f"workflow run release-android.yml --repo example/repo --ref main -f channel=alpha -f publish=true -f expected_source={source}"
                ],
            ),
            (
                {"PLATFORM": "android", "CHANNEL": "stable", "VERSION": "2.5.0"},
                [
                    f"workflow run release-android.yml --repo example/repo --ref main -f channel=stable -f publish=true -f expected_source={source}"
                ],
            ),
            (
                {"PLATFORM": "ios", "CHANNEL": "stable", "VERSION": "2.5.0"},
                [
                    f"workflow run release-ios.yml --repo example/repo --ref main -f channel=stable -f expected_source={source} -f publish=true"
                ],
            ),
        ]

        for extra_env, expected_calls in cases:
            if log_file.exists():
                log_file.unlink()
            (self.tmp / "tag").unlink(missing_ok=True)
            run_bash(repo, dispatch_script, {**env, "SOURCE_SHA": source, **extra_env})
            if extra_env["PLATFORM"] in ("mobile", "harmonyos"):
                run_bash(repo, publish, {**env, "SOURCE_SHA": source, **extra_env})
            actual = log_file.read_text(encoding="utf-8").strip().splitlines()
            self.assertEqual(actual, expected_calls)
            if extra_env["PLATFORM"] in ("harmonyos", "mobile"):
                self.assertEqual((self.tmp / "tag").read_text().strip(), source)
                content = (self.tmp / "harmonyos.md").read_text()
                self.assertIn("Notes .md", content)
                self.assertIn("Notes .zh.md", content)

        retry = {**env, "GITHUB_RUN_ATTEMPT": "2", "SOURCE_SHA": source, "VERSION": "2.5.0"}
        log_file.unlink()
        for bad in (
            {"EXISTING_SOURCE": "0" * 40},
            {"EXISTING_SOURCE": source, "GITHUB_RUN_ATTEMPT": "1"},
            {"TAG_SOURCE": "0" * 40},
            {"QUERY_FAILURE": "1"},
        ):
            with self.assertRaises(subprocess.CalledProcessError):
                run_bash(repo, publish, {**retry, **bad})
            self.assertFalse(log_file.exists())
        run_bash(repo, publish, {**retry, "EXISTING_SOURCE": source})
        self.assertEqual(log_file.read_text().splitlines(), harmony[1:])


class ReleaseSourceResolutionTests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="unic-release-source-test-"))
        self.release_cli_wf = load_yaml(RELEASE_CLI_WORKFLOW)
        self.release_desktop_wf = load_yaml(RELEASE_DESKTOP_WORKFLOW)
        self.legacy_alpha_wf = load_yaml(LEGACY_ALPHA_WORKFLOW)
        self.resolve_script = workflow_step(
            self.release_cli_wf, "plan", "Resolve and verify release source"
        )["run"]

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def make_fake_gh(self, body_json, exit_code=0):
        fake_bin = self.tmp / f"gh-bin-{abs(hash((body_json, exit_code)))}"
        fake_bin.mkdir(exist_ok=True)
        log_file = fake_bin / "gh.log"
        gh_path = fake_bin / "gh"
        gh_path.write_text(
            f"""#!/usr/bin/env bash
set -euo pipefail
printf '%s\\n' "$*" >> {json.dumps(str(log_file))}
if [ {exit_code} -ne 0 ]; then
  printf '%s\\n' {json.dumps(body_json)} >&2
  exit {exit_code}
fi
printf '%s\\n' {json.dumps(body_json)}
""",
            encoding="utf-8",
        )
        gh_path.chmod(0o755)
        return fake_bin, log_file

    def run_resolve(self, head_sha, expected_source, fake_bin):
        out_file = self.tmp / "github-output"
        if out_file.exists():
            out_file.unlink()
        full_env = {
            **os.environ,
            "GITHUB_REPOSITORY": "UniClipboard/UniClipboard",
            "GITHUB_SHA": head_sha,
            "EXPECTED_SOURCE": expected_source,
            "GITHUB_OUTPUT": str(out_file),
            "PATH": f"{fake_bin}{os.pathsep}{os.environ['PATH']}",
        }
        full_env.pop("BASH_ENV", None)
        full_env.pop("ENV", None)
        proc = subprocess.run(
            ["bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", self.resolve_script],
            cwd=ROOT,
            env=full_env,
            text=True,
            capture_output=True,
        )
        outputs = {}
        if out_file.exists():
            for line in out_file.read_text(encoding="utf-8").splitlines():
                if "=" in line:
                    k, v = line.split("=", 1)
                    outputs[k] = v
        return proc, outputs

    def test_empty_and_identical_expected_source_skip_compare_api(self):
        head = "0eac2a06e234f8f54b89055dacd26f9787adb0b4"
        fake_bin, log_file = self.make_fake_gh('{"status":"diverged","behind_by":1}')
        for expected in ("", head):
            proc, outputs = self.run_resolve(head, expected, fake_bin)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(outputs["source_sha"], head)
            self.assertFalse(log_file.exists())

    def test_ancestor_expected_source_succeeds_after_concurrent_merge(self):
        merge_sha = "2012ae20bbf2c75eb9ef177f7634e4aeead5992a"
        head_sha = "0eac2a06e234f8f54b89055dacd26f9787adb0b4"
        fake_bin, log_file = self.make_fake_gh(
            json.dumps({"status": "ahead", "ahead_by": 1, "behind_by": 0})
        )
        proc, outputs = self.run_resolve(head_sha, merge_sha, fake_bin)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(outputs["source_sha"], merge_sha)
        self.assertEqual(
            log_file.read_text(encoding="utf-8").strip(),
            f"api repos/UniClipboard/UniClipboard/compare/{merge_sha}...{head_sha}",
        )

    def test_non_ancestor_and_malformed_expected_source_rejected(self):
        merge_sha = "2012ae20bbf2c75eb9ef177f7634e4aeead5992a"
        head_sha = "0eac2a06e234f8f54b89055dacd26f9787adb0b4"

        for bad_sha in ("not-a-sha", "2012ae20b", "../main", "2012AE20BBF2C75EB9EF177F7634E4AEEAD5992A"):
            fake_bin, log_file = self.make_fake_gh("{}")
            proc, _ = self.run_resolve(head_sha, bad_sha, fake_bin)
            self.assertNotEqual(proc.returncode, 0)
            self.assertIn("40-character lowercase hex SHA", proc.stderr)
            self.assertFalse(log_file.exists())

        for payload in (
            {"status": "diverged", "ahead_by": 1, "behind_by": 1},
            {"status": "behind", "ahead_by": 0, "behind_by": 2},
        ):
            fake_bin, _ = self.make_fake_gh(json.dumps(payload))
            proc, _ = self.run_resolve(head_sha, merge_sha, fake_bin)
            self.assertNotEqual(proc.returncode, 0)
            self.assertIn("not an ancestor", proc.stderr)

    def test_release_workflows_propagate_resolved_source_sha(self):
        jobs = self.release_cli_wf["jobs"]
        for product in ("android", "ios"):
            workflow = load_yaml(ROOT / f".github/workflows/release-{product}.yml")
            resolver = workflow_step(workflow, "resolve-source", "Resolve release source")
            self.assertEqual(resolver["run"], self.resolve_script)
            self.assertEqual(resolver["env"]["EXPECTED_SOURCE"], "${{ inputs.expected_source }}")
            for job in ("release-gate", "build"):
                self.assertIn("needs.resolve-source.outputs.source_sha", json.dumps(workflow["jobs"][job]))
        self.assertEqual(
            jobs["plan"]["outputs"]["source_sha"], "${{ steps.source.outputs.source_sha }}"
        )
        self.assertNotIn("desktop_build", jobs)
        self.assertEqual(jobs["build"]["with"]["source_sha"], "${{ needs.plan.outputs.source_sha }}")
        jobs = load_yaml(ROOT / ".github/workflows/publish-desktop.yml")["jobs"]
        self.assertNotIn("publish", jobs)
        self.assertTrue(jobs["bundle"]["with"]["bundled"])
        for job_name in ("bundle", "desktop_build", "desktop_publish", "legacy_alpha", "desktop_promote"):
            self.assertEqual(
                jobs[job_name]["with"]["source_sha"], "${{ needs.plan.outputs.source_sha }}"
            )
            self.assertIn("plan", jobs[job_name]["needs"])
        desktop_on = workflow_on(self.release_desktop_wf)
        legacy_on = workflow_on(self.legacy_alpha_wf)
        self.assertIn("source_sha", desktop_on["workflow_call"]["inputs"])
        self.assertIn("source_sha", legacy_on["workflow_call"]["inputs"])

    def test_desktop_release_acquire_accepts_ancestor_and_rejects_diverged(self):
        import hashlib
        import desktop_release  # noqa: E402

        merge_sha = "2012ae20bbf2c75eb9ef177f7634e4aeead5992a"
        head_sha = "0eac2a06e234f8f54b89055dacd26f9787adb0b4"

        def make_artifacts_tree(root_dir, recorded_sha):
            for target in desktop_release.TARGETS:
                os_name = target.split("-")[0]
                tdir = root_dir / f"desktop-{target}"
                tdir.mkdir(parents=True, exist_ok=True)
                items = []
                for fmt in desktop_release.FORMATS[os_name]:
                    fname = f"pkg-{target}.{fmt}"
                    data = f"{target}:{fmt}".encode()
                    (tdir / fname).write_bytes(data)
                    items.append(
                        {
                            "format": fmt,
                            "file": fname,
                            "sha256": hashlib.sha256(data).hexdigest(),
                        }
                    )
                (tdir / "artifacts.json").write_text(
                    json.dumps(
                        {
                            "schema": 1,
                            "product": "desktop",
                            "target": target,
                            "source_sha": recorded_sha,
                            "source_clean": True,
                            "development": False,
                            "artifacts": items,
                        }
                    ),
                    encoding="utf-8",
                )

        def make_acquire_gh(compare_payload):
            fake_bin = self.tmp / f"acq-gh-{abs(hash(json.dumps(compare_payload, sort_keys=True)))}"
            fake_bin.mkdir(exist_ok=True)
            gh_path = fake_bin / "gh"
            gh_path.write_text(
                f"""#!/usr/bin/env python3
import json, sys
args = sys.argv[1:]
endpoint = args[1]
if endpoint.endswith('/actions/runs/45829686375'):
    print(json.dumps({{"id": 45829686375, "workflow_id": 77, "head_sha": {head_sha!r}, "created_at": "2026-11-26T13:29:49Z", "repository": {{"full_name": "UniClipboard/UniClipboard"}}}}))
elif endpoint.endswith('/actions/workflows/publish-desktop.yml'):
    print(json.dumps({{"id": 77}}))
elif endpoint.endswith('/actions/workflows/build-desktop.yml'):
    print(json.dumps({{"id": 88}}))
elif '/compare/' in endpoint:
    print(json.dumps({compare_payload!r}))
else:
    sys.exit(f"unexpected gh call: {{args}}")
""",
                encoding="utf-8",
            )
            gh_path.chmod(0o755)
            return fake_bin

        # Ancestor source SHA succeeds and records merge_sha in acquisition.json.
        in_dir = self.tmp / "in-ok"
        out_dir = self.tmp / "out-ok"
        make_artifacts_tree(in_dir, merge_sha)
        fake_bin = make_acquire_gh({"status": "ahead", "ahead_by": 1, "behind_by": 0})
        env = {
            **os.environ,
            "GITHUB_RUN_ID": "45829686375",
            "GITHUB_SHA": head_sha,
            "PATH": f"{fake_bin}{os.pathsep}{os.environ['PATH']}",
        }
        proc = subprocess.run(
            [
                sys.executable,
                str(ROOT / "tools/release/desktop_release.py"),
                "acquire",
                "--run-id",
                "45829686375",
                "--current-artifacts",
                str(in_dir),
                "--source-sha",
                merge_sha,
                "--output",
                str(out_dir),
            ],
            cwd=ROOT,
            env=env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        acq = json.loads((out_dir / "acquisition.json").read_text(encoding="utf-8"))
        self.assertEqual(acq["source_sha"], merge_sha)

        # Diverged source SHA is rejected.
        in_bad = self.tmp / "in-diverged"
        out_bad = self.tmp / "out-diverged"
        make_artifacts_tree(in_bad, merge_sha)
        fake_bad = make_acquire_gh({"status": "diverged", "ahead_by": 1, "behind_by": 1})
        env_bad = {**env, "PATH": f"{fake_bad}{os.pathsep}{os.environ['PATH']}"}
        proc = subprocess.run(
            [
                sys.executable,
                str(ROOT / "tools/release/desktop_release.py"),
                "acquire",
                "--run-id",
                "45829686375",
                "--current-artifacts",
                str(in_bad),
                "--source-sha",
                merge_sha,
                "--output",
                str(out_bad),
            ],
            cwd=ROOT,
            env=env_bad,
            text=True,
            capture_output=True,
        )
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("not an ancestor", proc.stderr)

        # Artifact recorded with wrong source SHA (e.g. head_sha instead of merge_sha) is rejected.
        in_mismatch = self.tmp / "in-mismatch"
        out_mismatch = self.tmp / "out-mismatch"
        make_artifacts_tree(in_mismatch, head_sha)
        proc = subprocess.run(
            [
                sys.executable,
                str(ROOT / "tools/release/desktop_release.py"),
                "acquire",
                "--run-id",
                "45829686375",
                "--current-artifacts",
                str(in_mismatch),
                "--source-sha",
                merge_sha,
                "--output",
                str(out_mismatch),
            ],
            cwd=ROOT,
            env=env,
            text=True,
            capture_output=True,
        )
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("candidate source disagrees", proc.stderr)

        # --source-sha without --current-artifacts is rejected.
        proc = subprocess.run(
            [
                sys.executable,
                str(ROOT / "tools/release/desktop_release.py"),
                "acquire",
                "--run-id",
                "45829686375",
                "--source-sha",
                merge_sha,
                "--output",
                str(self.tmp / "out-no-current"),
            ],
            cwd=ROOT,
            env=env,
            text=True,
            capture_output=True,
        )
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("--source-sha is supported only with --current-artifacts", proc.stderr)


if __name__ == "__main__":
    unittest.main()
