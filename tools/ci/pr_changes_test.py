#!/usr/bin/env python3
"""Tests for PR check path triggers, job gating, and release metadata validation."""

from __future__ import annotations

from functools import cache
import json
from pathlib import Path
import re
import subprocess
import sys
import unittest
from tempfile import TemporaryDirectory

ROOT = Path(__file__).resolve().parents[2]
WORKFLOWS_DIR = ROOT / ".github/workflows"
sys.path.insert(0, str(ROOT / "tools/ci"))

import pr_changes  # noqa: E402
import pr_formal  # noqa: E402
import validate_release  # noqa: E402


# All trigger scenarios read the same checkout. Parse each workflow once.
read_workflow = cache(pr_changes.load_yaml)


def pr_trigger_workflows(files: list[str]) -> set[str]:
    """Return workflow filenames that would trigger on an opened/synchronize PR."""
    triggered = set()
    for wf_path in sorted(WORKFLOWS_DIR.glob("*.yml")):
        data = read_workflow(wf_path)
        on_block = pr_changes.workflow_on(data)
        if not isinstance(on_block, dict) or "pull_request" not in on_block:
            continue
        pr_cfg = on_block["pull_request"] or {}
        types = pr_cfg.get("types")
        if types and "synchronize" not in types and "opened" not in types:
            continue
        ignored = pr_cfg.get("paths-ignore")
        if ignored and all(pr_changes.matches_github_paths(ignored, [path]) for path in files):
            continue
        if not pr_changes.matches_github_paths(pr_cfg.get("paths"), files):
            continue
        triggered.add(wf_path.name)
    return triggered


class FormalGateTests(unittest.TestCase):
    def test_formal_timing_history(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            hint = root / "hint.json"
            self.assertEqual(pr_formal.history(hint), {})
            hint.write_text("[]")
            self.assertEqual(pr_formal.history(hint), {})
            hint.write_text('{"wrong": true, "slow": 999999, "bad": -2, "one/a/b": 4000}')
            before = pr_formal.history(hint)
            self.assertEqual(before, {"one/a/b": 4000})
            report = root / "tlc/report.json"
            replay = root / "replays/a/b/report.json"
            for path in (report, replay):
                path.parent.mkdir(parents=True)
            report.write_text(json.dumps({"domain": "one", "results": [
                {"id": "a/b", "seconds": 3, "status": "TRACE"},
                {"id": "a/c", "seconds": 1, "status": "PASS"}]}))
            replay.write_text('{"results":[{"seconds": 5}]}')
            before["other/x/y"] = 500
            self.assertEqual(pr_formal.update_times(before, [report]),
                             {"one/a/b": 6000, "one/a/c": 1000, "other/x/y": 500})

    def test_default_branch_warmup(self):
        workflow = read_workflow(WORKFLOWS_DIR / "formal-cache.yml")
        self.assertNotIn("pull_request", pr_changes.workflow_on(workflow))
        warm = workflow["jobs"]["warm"]
        self.assertIn("refs/heads/main", warm["if"])
        self.assertEqual(set(warm["strategy"]["matrix"]["workload"]), {"engines", "protocol", "matrix"})
        self.assertIn("go test -race -c", warm["steps"][-1]["run"])
        self.assertNotIn("UNIC_LAN_E2E", warm["steps"][-1]["run"])
        action = read_workflow(ROOT / ".github/actions/formal-go/action.yml")
        cache = action["runs"]["steps"][-1]["with"]
        self.assertIn("inputs.workload", cache["restore-keys"])
        self.assertIn("go.sum", cache["key"])

    def test_required_workflow(self):
        jobs = read_workflow(WORKFLOWS_DIR / "pr-checks.yml")["jobs"]
        steps = jobs["formal_plan"]["steps"]
        selector, = [step for step in steps if step.get("id") == "select"]
        runner, = [step for step in steps if step.get("id") == "runner"]
        self.assertEqual(runner["with"]["path"], "${{ runner.temp }}/formalcheck")
        for source in ("go.mod", "go.sum", "tools/formalcheck/**", ".github/workflows/pr-checks.yml"):
            self.assertIn(source, runner["with"]["key"])
        self.assertNotIn("if", selector)
        self.assertIn("affected --event", selector["run"])
        part = jobs["formal_part"]
        self.assertFalse(part["strategy"]["fail-fast"])
        verify, = [step for step in part["steps"] if "TLA2TOOLS_JAR" in step.get("env", {})]
        self.assertEqual(part["if"], "needs.formal_plan.outputs.selected == 'true'")
        self.assertIn("--part", verify["run"])
        self.assertEqual(jobs["formal"]["needs"], ["formal_plan", "formal_part"])
        self.assertTrue(any("--join" in s.get("run", "") for s in jobs["formal"]["steps"]))
        self.assertIn("verify --affected --event", verify["run"])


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

    def test_cli_and_core_run_desktop_smoke(self):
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
        import shutil
        import tempfile

        with tempfile.TemporaryDirectory(prefix="unic-pr-changes-") as tmp:
            root = Path(tmp)
            cases_dir = root / "app/desktop/e2e/cases"
            desktop = ROOT / "app/desktop"
            shutil.copytree(desktop / "e2e/cases", cases_dir)
            for path in ("e2e/acceptance_test.go", "internal", "cmd", "boardui"):
                (root / "app/desktop" / path).symlink_to(desktop / path)
            fields = "# Purpose: Fixture\n# Steps: Start\n# Expected: Pass\n# Forbidden: Exit\n"
            (cases_dir / "guest-spaces.txtar").write_text(
                fields + "# Case: Guest\n# Mode: native\n# Environment:  disposable-guest \n\nstart\n",
                encoding="utf-8",
            )
            (cases_dir / "guest-multiline.txtar").write_text(
                fields + "# Case: Guest\n# Mode: native\n# Environment:\n#   owned-window-guest\n\nstart\n",
                encoding="utf-8",
            )
            (cases_dir / "isolated-case.txtar").write_text(
                fields + "# Case: Isolated\n# Mode: native\n# Environment:  isolated \n\nstart\n",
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
    def test_desktopkit_pr_replay(self):
        """Replay the PR classifier through the output file consumed by Actions."""
        import tempfile

        kit = "app/desktop/internal/desktopkit/"
        files = [kit + name for name in ("actionbar.go", "actionbar_test.go", "motion.go")]
        case = "app/desktop/e2e/cases/data-binding.txtar"
        for args, skip_smoke in (
            (["--pull-request", *files], True),
            (files, False),
            (["--merge-group", *files], False),
            (["--all"], False),
            *[(["--pull-request", *files, other], False) for other in (
                "engine/options.go", "app/desktop/internal/desktopui/live.go",
                "app/desktop/boardui/theme.go", "app/desktop/e2e/run.py", case,
                kit + "acceptance_test.go", kit + "icons-source.json",
                kit + "nested/widget.go", "go.mod", "tools/ci/pr_changes.py",
                ".github/workflows/pr-checks.yml",
            )],
        ):
            with self.subTest(args=args), tempfile.TemporaryDirectory() as tmp:
                output = Path(tmp) / "github-output"
                subprocess.run(
                    [sys.executable, "-B", "tools/ci/pr_changes.py", "--github-output", str(output), *args],
                    cwd=ROOT, check=True, capture_output=True,
                )
                flags = dict(line.split("=", 1) for line in output.read_text().splitlines())
                desktop_only = args[0] == "--pull-request" and all(
                    path.startswith("app/desktop/") for path in args[1:]
                )
                self.assertEqual(flags["desktop_race_only"], str(desktop_only).lower())
                self.assertEqual(flags["desktop_e2e"], str(not skip_smoke).lower())
                for job in ("lint", "test", "desktop_ui", "full_designspec", "desktop_idle_memory"):
                    self.assertEqual(flags[job], "true", job)
                if case in args:
                    self.assertEqual(flags["desktop_e2e_extra_cases"], "data-binding")

    def test_devloop_pr_checks_replay(self):
        """Replay the classifier CLI and read the matrix consumed by PR checks."""
        import tempfile

        python = "e2e/release/daily_alpha.py"
        writer = ".github/workflows/devloop.yml"
        review = ".github/workflows/devloop-review.yml"
        full = ["csharp", "go", "java-kotlin", "javascript-typescript", "python"]
        for paths, languages, core in (
            ([python, "tools/release/prepare_release.py"], ["python"], False),
            ([python, writer, "docs/architecture/overview.md"], full, False),
            ([python, review, "AGENTS.md"], full, False),
            ([python, ".github/workflows/prepare-release.yml"], full, False),
            ([python, "engine/options.go"], ["go", "python"], True),
            ([python, "tools/ci/unknown.yml"], full, True),
            ([review, writer], full, False),
            ([python, ".github/workflows/docs-check.yml"], full, False),
            ([python, writer, "go.mod"], full, True),
            ([python, ".github/workflows/pr-checks.yml"], full, True),
            ([writer], full, False),
            (["docs/guidelines/devloop.md"], [], False),
            (["--all"], full, True),
        ):
            with self.subTest(paths=paths), tempfile.TemporaryDirectory() as tmp:
                output = Path(tmp) / "github-output"
                subprocess.run(
                    [sys.executable, "-B", "tools/ci/pr_changes.py", "--github-output", str(output), *paths],
                    cwd=ROOT, check=True, stdout=subprocess.PIPE,
                )
                flags = dict(line.split("=", 1) for line in output.read_text().splitlines())
                self.assertEqual(json.loads(flags["codeql_languages"]), languages)
                for job in ("lint", "test", "headless", "desktop_e2e", "desktop_ui",
                            "unicd_memory", "desktop_idle_memory"):
                    self.assertEqual(flags[job], str(core).lower(), job)

    def test_all_workflows_are_valid_yaml_and_pr_path_filters_match_policy(self):
        for wf_path in sorted(WORKFLOWS_DIR.glob("*.yml")):
            data = read_workflow(wf_path)
            self.assertIsInstance(data, dict, wf_path.name)
            on_block = pr_changes.workflow_on(data)
            if isinstance(on_block, dict) and "pull_request" in on_block:
                pr_cfg = on_block["pull_request"] or {}
                types = pr_cfg.get("types")
                if types == ["closed"]:
                    continue
                if wf_path.name == "pr-checks.yml":
                    self.assertNotIn("paths", pr_cfg)
                    self.assertNotIn("paths-ignore", pr_cfg)
                    self.assertIn("edited", types or [])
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
            {"release-checks.yml", "pr-checks.yml"},
        )
        self.assertEqual(
            pr_trigger_workflows([*files, "docs/architecture/releases.md"]),
            {"release-checks.yml", "pr-checks.yml"},
        )

    def test_pr_2418_prepare_release_and_docs(self):
        files = [
            ".github/workflows/prepare-release.yml",
            "docs/architecture/releases.md",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"release-checks.yml", "pr-checks.yml"},
        )

    def test_pr_2417_release_ios_workflow(self):
        self.assertEqual(
            pr_trigger_workflows([".github/workflows/release-ios.yml"]),
            {"release-checks.yml", "pr-checks.yml"},
        )

    def test_pr_2420_expo_config_and_release_ios(self):
        files = [".github/workflows/release-ios.yml", "app/expo/app.config.js"]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"release-checks.yml", "pr-checks.yml"},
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
            {"release-checks.yml", "pr-checks.yml"},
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
            {"release-checks.yml", "pr-checks.yml"},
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
            {"pr-checks.yml"},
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
            {"pr-checks.yml"},
        )

    def test_pure_desktop_ui_runs_pr_checks(self):
        files = [
            "app/desktop/internal/desktopui/live.go",
            "app/desktop/boardui/button.go",
        ]
        self.assertEqual(
            pr_trigger_workflows(files),
            {"pr-checks.yml"},
        )

    def test_pure_repo_docs_runs_repo_docs_check(self):
        self.assertEqual(
            pr_trigger_workflows(["README.md", "docs/architecture/overview.md"]),
            {"pr-checks.yml"},
        )

    def test_pure_docs_site_is_light(self):
        self.assertEqual(
            pr_trigger_workflows(["docs-site/content/docs/index.mdx"]),
            {"pr-checks.yml"},
        )

    def test_react_doctor_is_deferred_for_project_inputs_and_workflow_changes(self):
        for path in (
            "app/expo/package.json",
            "app/desktop/boardui/reference/fixture.tsx",
            "docs-site/src/components/mdx.tsx",
            "docs-site/bun.lock",
            ".github/workflows/react-doctor.yml",
        ):
            with self.subTest(path=path):
                self.assertEqual({"pr-checks.yml"}, pr_trigger_workflows([path]))

    def test_react_doctor_skips_project_documentation_and_site_assets(self):
        for path in (
            "app/expo/README.md",
            "app/desktop/boardui/reference/README.md",
            "docs-site/public/images/docs/overview/desktop-main-window.png",
        ):
            with self.subTest(path=path):
                self.assertNotIn("react-doctor.yml", pr_trigger_workflows([path]))

    def test_pure_packaging_change_is_light(self):
        self.assertEqual(
            pr_trigger_workflows(["packaging/windows/installer.nsi"]),
            {"pr-checks.yml"},
        )

    def test_pure_nix_change_is_light(self):
        self.assertEqual(
            pr_trigger_workflows(["nix/package.nix"]),
            {"pr-checks.yml"},
        )

    def test_desktop_only_internal_does_not_trigger_mobile(self):
        self.assertEqual(
            pr_trigger_workflows(["internal/localapi/api.go"]),
            {"pr-checks.yml"},
        )
        self.assertEqual(
            pr_trigger_workflows(["internal/desktopupdate/updater.go"]),
            {"pr-checks.yml"},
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
