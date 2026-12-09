#!/usr/bin/env python3
"""Tests for PR check path triggers, job gating, and release metadata validation."""

from __future__ import annotations

import json
from pathlib import Path
import re
import subprocess
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
WORKFLOWS_DIR = ROOT / ".github/workflows"
sys.path.insert(0, str(ROOT / "tools/ci"))

import pr_changes  # noqa: E402
import validate_release  # noqa: E402


def load_yaml(path: Path) -> dict:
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


def glob_to_regex(pattern: str) -> re.Pattern[str]:
    """Translate a GitHub Actions path filter glob to a regex."""
    i = 0
    n = len(pattern)
    out = ["^"]
    while i < n:
        ch = pattern[i]
        if ch == "*":
            if i + 1 < n and pattern[i + 1] == "*":
                if i + 2 < n and pattern[i + 2] == "/":
                    out.append("(?:.*/)?")
                    i += 3
                    continue
                out.append(".*")
                i += 2
                continue
            out.append("[^/]*")
            i += 1
        elif ch == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(ch))
            i += 1
    out.append("$")
    return re.compile("".join(out))


def matches_github_paths(patterns: list[str] | None, files: list[str]) -> bool:
    """Evaluate GitHub Actions `paths:` matching semantics across changed files."""
    if not patterns:
        return True
    for file_path in files:
        matched = False
        for raw in patterns:
            neg = raw.startswith("!")
            pat = raw[1:] if neg else raw
            if glob_to_regex(pat).match(file_path):
                matched = not neg
        if matched:
            return True
    return False


def workflow_on(data: dict) -> dict | None:
    for key in ("on", True, "true"):
        if key in data:
            return data[key]
    return None


def pr_trigger_workflows(files: list[str]) -> set[str]:
    """Return workflow filenames that would trigger on an opened/synchronize PR."""
    triggered = set()
    for wf_path in sorted(WORKFLOWS_DIR.glob("*.yml")):
        data = load_yaml(wf_path)
        on_block = workflow_on(data)
        if not isinstance(on_block, dict) or "pull_request" not in on_block:
            continue
        pr_cfg = on_block["pull_request"] or {}
        types = pr_cfg.get("types")
        if types and "synchronize" not in types and "opened" not in types:
            continue
        ignored = pr_cfg.get("paths-ignore")
        if ignored and all(matches_github_paths(ignored, [path]) for path in files):
            continue
        if not matches_github_paths(pr_cfg.get("paths"), files):
            continue
        triggered.add(wf_path.name)
    return triggered


class PrChangesClassifierTests(unittest.TestCase):
    def test_pure_docs_and_release_notes_trigger_no_go_jobs(self):
        self.assertEqual(
            pr_changes.classify_paths(
                [
                    "README.md",
                    "AGENTS.md",
                    "app/desktop/README.md",
                    "docs/architecture/releases.md",
                    "release/changelogs/desktop/v2.0.0-build.13.md",
                    "release/products.toml",
                ]
            ),
            {"lint": False, "test": False, "headless": False, "desktop_e2e": False},
        )

    def test_pure_desktop_ui_skips_headless(self):
        self.assertEqual(
            pr_changes.classify_paths(
                [
                    "app/desktop/internal/desktopui/live.go",
                    "app/desktop/internal/i18n/locales.json",
                ]
            ),
            {"lint": True, "test": True, "headless": False, "desktop_e2e": True},
        )

    def test_desktop_e2e_harness_only_runs_desktop_e2e(self):
        self.assertEqual(
            pr_changes.classify_paths(
                [
                    "app/desktop/e2e/cases/quick-panel.txtar",
                    "app/desktop/e2e/CASES.md",
                    "app/desktop/e2e/run.py",
                ]
            ),
            {"lint": False, "test": False, "headless": False, "desktop_e2e": True},
        )

    def test_headless_e2e_only_skips_desktop_e2e(self):
        self.assertEqual(
            pr_changes.classify_paths(["e2e/headless/migration_tags_test.go"]),
            {"lint": True, "test": True, "headless": True, "desktop_e2e": False},
        )

    def test_cli_e2e_only_runs_lint_and_test(self):
        self.assertEqual(
            pr_changes.classify_paths(
                ["e2e/cli/testdata/history-auto-cleanup.txtar", "e2e/cli/CASES.md"]
            ),
            {"lint": True, "test": True, "headless": False, "desktop_e2e": False},
        )

    def test_lint_config_only_runs_lint(self):
        self.assertEqual(
            pr_changes.classify_paths([".golangci.yml"]),
            {"lint": True, "test": False, "headless": False, "desktop_e2e": False},
        )
        self.assertEqual(
            pr_changes.classify_paths(["./.golangci-lint-version"]),
            {"lint": True, "test": False, "headless": False, "desktop_e2e": False},
        )

    def test_workflow_file_runs_all_jobs(self):
        self.assertEqual(
            pr_changes.classify_paths([".github/workflows/pr-checks.yml"]),
            {"lint": True, "test": True, "headless": True, "desktop_e2e": True},
        )

    def test_service_and_core_changes_run_all_jobs(self):
        self.assertEqual(
            pr_changes.classify_paths(["app/service/cmd/unic/cli.go"]),
            {"lint": True, "test": True, "headless": True, "desktop_e2e": True},
        )
        self.assertEqual(
            pr_changes.classify_paths(["engine/options.go"]),
            {"lint": True, "test": True, "headless": True, "desktop_e2e": True},
        )

    def test_mobilemigration_internal_skips_headless_and_desktop_e2e(self):
        self.assertEqual(
            pr_changes.classify_paths(["internal/mobilemigration/migrate.go"]),
            {"lint": True, "test": True, "headless": False, "desktop_e2e": False},
        )

    def test_transport_and_relay_internal_skip_desktop_e2e_smoke(self):
        for path in (
            "internal/relayserver/server.go",
            "internal/relayclient/client.go",
            "internal/relaycrypto/crypto.go",
            "internal/rendezvous/client.go",
            "internal/tcnet/net.go",
            "internal/webtransfer/transfer.go",
            "internal/wire/wire.go",
        ):
            with self.subTest(path=path):
                self.assertEqual(
                    pr_changes.classify_paths([path]),
                    {"lint": True, "test": True, "headless": True, "desktop_e2e": False},
                )

    def test_desktop_nightly_workflow_runs_only_desktop_e2e_smoke(self):
        self.assertEqual(
            pr_changes.classify_paths([".github/workflows/desktop-e2e-nightly.yml"]),
            {"lint": False, "test": False, "headless": False, "desktop_e2e": True},
        )

    def test_extra_desktop_e2e_cases_includes_only_existing_isolated_cases(self):
        self.assertEqual(
            pr_changes.extra_desktop_e2e_cases(
                [
                    "app/desktop/e2e/cases/sheet-motion.txtar",
                    "app/desktop/e2e/cases/system-clipboard.txtar",
                    "app/desktop/e2e/cases/window-chrome-native-input.txtar",
                    "app/desktop/e2e/cases/nonexistent-deleted.txtar",
                    "app/desktop/internal/desktopui/live.go",
                ]
            ),
            ["sheet-motion"],
        )

    def test_extra_desktop_e2e_cases_parses_environment_whitespace(self):
        import tempfile

        with tempfile.TemporaryDirectory(prefix="unic-pr-changes-") as tmp:
            root = Path(tmp)
            cases_dir = root / "app/desktop/e2e/cases"
            cases_dir.mkdir(parents=True)
            (cases_dir / "guest-spaces.txtar").write_text(
                "# Case: Guest\n# Mode: native\n# Environment:  disposable-guest \n\nstart\n",
                encoding="utf-8",
            )
            (cases_dir / "guest-multiline.txtar").write_text(
                "# Case: Guest\n# Mode: native\n# Environment:\n#   owned-window-guest\n\nstart\n",
                encoding="utf-8",
            )
            (cases_dir / "isolated-case.txtar").write_text(
                "# Case: Isolated\n# Mode: view\n# Environment:  isolated \n\nacceptance desktopui isolated-case\n",
                encoding="utf-8",
            )
            self.assertEqual(
                pr_changes.extra_desktop_e2e_cases(
                    [
                        "app/desktop/e2e/cases/guest-spaces.txtar",
                        "app/desktop/e2e/cases/guest-multiline.txtar",
                        "app/desktop/e2e/cases/isolated-case.txtar",
                    ],
                    repo_root=root,
                ),
                ["isolated-case"],
            )

    def test_desktop_e2e_smoke_suite_selection_and_sharding(self):
        e2e_dir = str(ROOT / "app/desktop/e2e")
        if e2e_dir not in sys.path:
            sys.path.insert(0, e2e_dir)
        import run as desktop_e2e_run  # noqa: E402

        specs = desktop_e2e_run.cases()
        smoke = desktop_e2e_run.filter_eligible(specs, suite="smoke")
        self.assertEqual({s["id"] for s in smoke}, set(desktop_e2e_run.SMOKE_CASES))
        s1 = desktop_e2e_run.select_shard(smoke, 1, 2)
        s2 = desktop_e2e_run.select_shard(smoke, 2, 2)
        self.assertFalse(set(s1) & set(s2))
        self.assertEqual(set(s1) | set(s2), set(desktop_e2e_run.SMOKE_CASES))

        with_extra = desktop_e2e_run.filter_eligible(
            specs, suite="smoke", include_cases=("sheet-motion",)
        )
        self.assertIn("sheet-motion", {s["id"] for s in with_extra})

        with self.assertRaises(ValueError):
            desktop_e2e_run.filter_eligible(specs, suite="all", include_cases=("sheet-motion",))
        with self.assertRaises(ValueError):
            desktop_e2e_run.filter_eligible(specs, suite="smoke", include_guests=True)
        with self.assertRaises(ValueError):
            desktop_e2e_run.filter_eligible(
                specs, suite="smoke", include_cases=("system-clipboard",)
            )

    def test_go_mod_runs_all_jobs(self):
        self.assertEqual(
            pr_changes.classify_paths(["go.mod"]),
            {"lint": True, "test": True, "headless": True, "desktop_e2e": True},
        )


class WorkflowTriggerMatrixTests(unittest.TestCase):
    def test_all_workflows_are_valid_yaml_and_pr_path_filters_match_policy(self):
        for wf_path in sorted(WORKFLOWS_DIR.glob("*.yml")):
            data = load_yaml(wf_path)
            self.assertIsInstance(data, dict, wf_path.name)
            on_block = workflow_on(data)
            if isinstance(on_block, dict) and "pull_request" in on_block:
                pr_cfg = on_block["pull_request"] or {}
                types = pr_cfg.get("types")
                if types == ["closed"]:
                    continue
                if wf_path.name == "repo-docs-check.yml":
                    self.assertNotIn("paths", pr_cfg)
                    self.assertNotIn("paths-ignore", pr_cfg)
                    self.assertIn("edited", types or [])
                    continue
                if wf_path.name == "pr-automerge.yml":
                    self.assertNotIn("paths", pr_cfg)
                    self.assertNotIn("paths-ignore", pr_cfg)
                    self.assertIn("synchronize", types or [])
                    continue
                self.assertNotEqual(
                    bool(pr_cfg.get("paths")),
                    bool(pr_cfg.get("paths-ignore")),
                    f"{wf_path.name} must declare exactly one PR path filter",
                )

    def test_pr_2419_desktop_release_prep_and_mixed_changes(self):
        files = [
            "release/changelogs/desktop/v2.0.0-build.13.md",
            "release/changelogs/desktop/v2.0.0-build.13.zh.md",
            "release/products.toml",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"pr-automerge.yml", "release-checks.yml", "repo-docs-check.yml"},
        )
        self.assertEqual(
            pr_trigger_workflows([*files, "docs/architecture/releases.md"]),
            {"codeql.yml", "pr-automerge.yml", "release-checks.yml", "repo-docs-check.yml"},
        )

    def test_pr_2418_prepare_release_and_docs(self):
        files = [
            ".github/workflows/prepare-release.yml",
            "docs/architecture/releases.md",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"codeql.yml", "pr-automerge.yml", "release-checks.yml", "repo-docs-check.yml"},
        )

    def test_pr_2417_release_ios_workflow(self):
        self.assertEqual(
            pr_trigger_workflows([".github/workflows/release-ios.yml"]),
            {"codeql.yml", "pr-automerge.yml", "release-checks.yml", "repo-docs-check.yml"},
        )

    def test_pr_2420_expo_config_and_release_ios(self):
        files = [".github/workflows/release-ios.yml", "app/expo/app.config.js"]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"codeql.yml", "check-expo.yml", "pr-automerge.yml", "release-checks.yml", "repo-docs-check.yml"},
        )

    def test_pr_2416_mobile_release_tooling(self):
        files = [
            ".github/release-notes/android.md.tmpl",
            ".github/workflows/release-android.yml",
            ".github/workflows/release-ios.yml",
            "app/expo/plugins/withUnsignedAndroidRelease.js",
            "bindings/scripts/build-mobile.sh",
            "docs/architecture/releases.md",
            "e2e/release/mobile_delivery_test.py",
            "release/android-notes.json",
            "release/products.toml",
            "tools/release/android_release.py",
            "tools/release/ios_profiles.py",
            "tools/release/mobile.py",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"codeql.yml", "check-expo.yml", "pr-automerge.yml", "release-checks.yml", "repo-docs-check.yml"},
        )

    def test_pr_2414_prepare_release_workflow(self):
        files = [
            ".github/prompts/prepare-release-changelog.codex.md",
            ".github/workflows/prepare-release.yml",
            ".github/workflows/release-on-merge.yml",
            "docs/architecture/releases.md",
            "e2e/release/prepare_release_test.py",
            "tools/release/prepare_release.py",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"codeql.yml", "pr-automerge.yml", "release-checks.yml", "repo-docs-check.yml"},
        )

    def test_pr_2415_v1_migration_core(self):
        files = [
            "docs/architecture/pipeline.md",
            "e2e/cli/testdata/history-auto-cleanup.txtar",
            "e2e/headless/migration_tags_test.go",
            "engine/options.go",
            "internal/localconfig/config.go",
            "internal/v1migration/migrate.go",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"codeql.yml", "pr-automerge.yml", "pr-checks.yml", "build-cli.yml", "check-expo.yml", "check-nix-vendor.yml", "repo-docs-check.yml"},
        )

    def test_pr_2413_desktop_quickpanel_and_localconfig(self):
        files = [
            "app/desktop/internal/desktopui/live_settings.go",
            "app/desktop/internal/quickpanel/placement.go",
            "docs/contracts/desktop-quick-panel-contract.md",
            "internal/localconfig/config.go",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"codeql.yml", "pr-automerge.yml", "pr-checks.yml", "build-cli.yml", "check-expo.yml", "check-nix-vendor.yml", "repo-docs-check.yml", "ui-preview.yml"},
        )

    def test_pure_desktop_ui_runs_pr_checks_and_codeql(self):
        files = [
            "app/desktop/internal/desktopui/live.go",
            "app/desktop/boardui/button.go",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"codeql.yml", "pr-automerge.yml", "pr-checks.yml", "check-nix-vendor.yml", "repo-docs-check.yml", "ui-preview.yml"},
        )

    def test_pure_repo_docs_runs_repo_docs_check_and_codeql(self):
        self.assertEqual(
            pr_trigger_workflows(["README.md", "docs/architecture/overview.md"]),
            {"codeql.yml", "pr-automerge.yml", "repo-docs-check.yml"},
        )

    def test_pure_docs_site_runs_docs_check_and_codeql(self):
        self.assertEqual(
            pr_trigger_workflows(["docs-site/content/docs/index.mdx"]),
            {"codeql.yml", "docs-check.yml", "pr-automerge.yml", "repo-docs-check.yml"},
        )

    def test_pure_packaging_change_runs_package_acceptance_and_codeql(self):
        self.assertEqual(
            pr_trigger_workflows(["packaging/windows/installer.nsi"]),
            {"codeql.yml", "package-acceptance.yml", "pr-automerge.yml", "repo-docs-check.yml"},
        )

    def test_pure_nix_change_runs_check_nix_and_codeql(self):
        self.assertEqual(
            pr_trigger_workflows(["nix/package.nix"]),
            {"codeql.yml", "check-nix.yml", "check-nix-vendor.yml", "pr-automerge.yml", "repo-docs-check.yml"},
        )

    def test_gitcode_mirror_change_runs_release_checks_and_codeql(self):
        files = [
            ".github/workflows/mirror-gitcode.yml",
            "tools/release/gitcode_mirror.py",
            "e2e/release/gitcode_mirror_test.py",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"codeql.yml", "pr-automerge.yml", "release-checks.yml", "repo-docs-check.yml"},
        )

    def test_desktop_only_internal_does_not_trigger_mobile(self):
        self.assertEqual(
            pr_trigger_workflows(["internal/localapi/api.go"]),
            {"codeql.yml", "pr-automerge.yml", "pr-checks.yml", "build-cli.yml", "check-nix-vendor.yml", "repo-docs-check.yml"},
        )
        self.assertEqual(
            pr_trigger_workflows(["internal/desktopupdate/updater.go"]),
            {
                "codeql.yml",
                "pr-automerge.yml",
                "pr-checks.yml",
                "build-cli.yml",
                "check-nix-vendor.yml",
                "package-acceptance.yml",
                "repo-docs-check.yml",
            },
        )


class ReleaseMetadataValidationTests(unittest.TestCase):
    def test_current_repo_release_metadata_is_valid(self):
        validate_release.validate_repo(ROOT)

    def test_release_branch_validation_invokes_repo_root(self):
        import shutil
        import tempfile

        with tempfile.TemporaryDirectory(prefix="unic-validate-release-") as tmp:
            repo = Path(tmp)
            (repo / "release/changelogs/desktop").mkdir(parents=True)
            shutil.copy2(ROOT / "release/products.toml", repo / "release/products.toml")
            import tomllib

            meta = tomllib.loads((repo / "release/products.toml").read_text(encoding="utf-8"))
            ver = meta["products"]["desktop"]["version"]
            build = meta["products"]["desktop"]["build_number"]
            (repo / f"release/changelogs/desktop/v{ver}-build.{build}.md").write_text(
                f"## v{ver}-build.{build} (desktop) - 2026-11-26\n\n### Features\n\n- Test change (#1)\n",
                encoding="utf-8",
            )
            (repo / f"release/changelogs/desktop/v{ver}-build.{build}.zh.md").write_text(
                f"## v{ver}-build.{build} (desktop) - 2026-11-26\n\n### Features\n\n- 测试变更 (#1)\n",
                encoding="utf-8",
            )
            validate_release.validate_repo(
                repo, head_ref=f"release/desktop-alpha-v{ver}-build.{build}"
            )

    def test_rejects_boolean_cli_build_number(self):
        import tempfile

        with tempfile.TemporaryDirectory(prefix="unic-validate-bool-") as tmp:
            meta = Path(tmp) / "products.toml"
            text = (ROOT / "release/products.toml").read_text(encoding="utf-8")
            meta.write_text(
                re.sub(r"cli_build_number\s*=\s*\d+", "cli_build_number = true", text),
                encoding="utf-8",
            )
            with self.assertRaises(ValueError):
                validate_release.validate_products_toml(meta)


if __name__ == "__main__":
    unittest.main()
