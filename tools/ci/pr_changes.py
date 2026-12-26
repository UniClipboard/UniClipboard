#!/usr/bin/env python3
"""Classify changed files for PR checks job gating."""

from __future__ import annotations

import argparse
from dataclasses import dataclass, field
import html
import json
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]

MERGE_WORKFLOWS = {
    "docs_site": "docs-check.yml",
    "linux_metadata": "check-linux-metadata.yml",
    "release": "release-checks.yml",
}

ALL_TRUE = {
    "lint": True,
    "test": True,
    "headless": True,
    "desktop_e2e": True,
}

# Files that require all PR check jobs when changed.
GLOBAL_ALL_FILES = {
    "go.mod",
    "go.sum",
    "Makefile",
    ".github/workflows/pr-checks.yml",
    ".github/workflows/full-checks.yml",
    ".github/workflows/batch-checks.yml",
    ".github/workflows/go-race-audit.yml",
}

# Every source of the inventory tool and the PR planner can change selection.
SELECTOR_PREFIXES = ("tools/ci/pr_", "tools/ci/testinventory/")


DESKTOP_E2E_WORKFLOW_FILES = {
    ".github/workflows/desktop-e2e-nightly.yml",
}

LINT_ONLY_FILES = {
    ".golangci.yml",
    ".golangci-strict.yml",
    ".golangci-lint-version",
}

GO_ROOT_DIRS = (
    "engine/",
    "internal/",
    "plugin/",
    "plugins/",
    "sourceapp/",
    "app/service/",
    "app/desktop/",
    "e2e/",
    "tools/docscheck/",
    "tools/release/update-sign/",
)

# These suites own their scripts. Check Go sources separately in the Git trees.
NON_GO_E2E_DIRS = (
    "e2e/packaging/",
    "e2e/release/",
)

# Directories under app/desktop/e2e/ or files that are Desktop E2E harness/cases
# rather than Go source code (no Go lint/test needed if only these change).
DESKTOP_E2E_NON_GO_FILES = {
    "app/desktop/e2e/run.py",
    "app/desktop/e2e/timing.py",
    "app/desktop/e2e/timings.json",
    "app/desktop/e2e/CASES.md",
}

HEADLESS_DIRS = (
    "engine/",
    "internal/",
    "plugin/",
    "sourceapp/",
    "app/service/",
    "e2e/headless/",
    "e2e/testderp/",
)

HEADLESS_EXCLUDED_INTERNAL = (
    "internal/mobilemigration/",
    "internal/waylandwire/",
)

DESKTOP_E2E_DIRS = (
    "engine/",
    "internal/",
    "plugin/",
    "sourceapp/",
    "app/desktop/",
    "app/service/",
)

# Smoke builds these tools without their Go tests. Neither tool runs in
# the idle process or the UI race binary.
DESKTOP_SMOKE_TOOLS = (
    "app/service/cmd/unic/",
    "tools/i18ncheck/",
)

# Relay settings and the pairing QR tests import these packages directly.
DESKTOP_UI_TRANSPORT = (
    "internal/relayclient/",
    "internal/relaycrypto/",
    "internal/rendezvous/",
)

DESKTOP_RUNTIME_EXCLUDED_PATHS = (
    *DESKTOP_SMOKE_TOOLS,
    *DESKTOP_UI_TRANSPORT,
    "internal/mobilemigration/",
    "internal/relayserver/",
    "internal/tcnet/",
    "internal/webtransfer/",
    "internal/wire/",
)

DESIGNSPEC_PATHS = (
    "app/desktop/boardui/",
    "app/desktop/designspec/",
    "app/desktop/internal/appicons/",
    "app/desktop/internal/board/",
    "app/desktop/internal/cue/",
    "app/desktop/internal/cuehelper/",
    "app/desktop/internal/desktopdemo/",
    "app/desktop/internal/desktopkit/",
    "app/desktop/internal/desktopui/",
    "app/desktop/internal/i18n/",
    "app/desktop/internal/quickpanel/",
    "app/desktop/internal/setupui/",
    "app/desktop/internal/stackui/",
    "app/desktop/internal/trayicon/",
    "app/desktop/internal/windowchrome/",
    "internal/desktopkeys/",
    "internal/testboard/",
)

CODEQL_LANGUAGES = {
    "csharp": {".cs"},
    "go": {".go"},
    "java-kotlin": {".java", ".kt"},
    "javascript-typescript": {".cjs", ".cts", ".js", ".jsx", ".mjs", ".mts", ".ts", ".tsx"},
    "python": {".py", ".pyi", ".pyw"},
}

# These paths have separate owners. An unfamiliar script or data file elsewhere
# cannot opt out of the core checks by extension alone.
EXTERNAL_DIRS = (
    ".agents/", ".archify/", ".claude/", ".codex/", ".github/", "app/android/",
    "app/expo/", "app/ios/", "app/mac/", "bindings/", "docs-site/", "docs/assets/",
    "fastlane/", "nix/", "packaging/", "prototype/", "release/", "tools/dev/",
    "tools/directorye2e/", "tools/enginecheck/", "tools/hooks/", "tools/monitoring/",
    "tools/package/", "tools/release/", "tools/research/", "tools/uipreview/",
    *NON_GO_E2E_DIRS,
)
EXTERNAL_FILES = {
    ".coderabbit.yaml", ".gitignore", "CLAUDE.md", "CONTRIBUTING.md", "LESSONS.md",
    "LICENSE", "SECURITY.md", "flake.nix", "lefthook.yml", "skills-lock.json",
    "tools/ci/merge_group_docs.sh", "tools/ci/unicd_memory_report.py", "tools/ci/validate_release.py",
}
UBUNTU_INSTALLER = "app/desktop/e2e/install-ubuntu-deps.sh"
HEADLESS_CLI_FIXTURES = {
    "e2e/cli/e2e_test.go",
    "e2e/cli/fixture_initialization_test.go",
    "e2e/cli/plugin_install_e2e_test.go",
}


def extra_desktop_e2e_cases(paths: list[str], repo_root: Path = ROOT, *, all_isolated=False) -> list[str]:
    prefix = "app/desktop/e2e/cases/"
    changed = {p.removeprefix("./") for p in paths if p.endswith(".txtar")}
    if not all_isolated and not any(p.startswith(prefix) for p in changed):
        return []
    # Use the same catalogue and registry checks as the smoke runner, even on deletion.
    sys.path.insert(0, str(ROOT))
    try:
        from app.desktop.e2e.run import cases
    finally:
        sys.path.pop(0)
    specs = cases(repo_root / "app/desktop/e2e")
    return sorted(s["id"] for s in specs if s["environment"] == "isolated"
                  and (all_isolated or f'{prefix}{s["id"]}.txtar' in changed))


def is_ignored_doc(path: str) -> bool:
    name = PurePosixPath(path).name
    return name == "AGENTS.md" or (name.startswith("README") and name.endswith(".md"))


def is_root_go_module_file(path: str) -> bool:
    if path.startswith(NON_GO_E2E_DIRS):
        return False
    if path in DESKTOP_E2E_NON_GO_FILES or path.startswith("app/desktop/e2e/cases/"):
        return False
    if path.startswith("app/desktop/e2e/") and path.endswith((".py", ".sh", ".ps1", ".json", ".txtar")):
        return False
    return path.startswith(GO_ROOT_DIRS)


def consumers(paths: list[str], root_go: set[str]) -> dict[str, str]:
    """Keep the first matching input for each consumer. Never discard the other paths."""
    hits = {}
    ui_input = ""
    for path in paths:
        if not path or is_ignored_doc(path):
            continue
        jobs = set()
        if path in GLOBAL_ALL_FILES or path.startswith(SELECTOR_PREFIXES):
            jobs.update(ALL_TRUE)
            jobs.add("full_designspec")
        elif path in LINT_ONLY_FILES:
            jobs.add("lint")
        elif path == UBUNTU_INSTALLER:
            jobs.update(("test", "desktop_ui", "full_designspec", "desktop_e2e"))
        elif path in DESKTOP_E2E_WORKFLOW_FILES:
            jobs.update(("desktop_e2e", "full_designspec"))
        elif path == ".github/workflows/desktop-designspec.yml":
            jobs.add("full_designspec")
        else:
            # The recorder reads plan.mjs at test time. The report embeds its dashboard.
            if (is_root_go_module_file(path) or path in root_go or path == "tools/uipreview/plan.mjs"
                    or path.startswith("tools/bench/internal/report/assets/")):
                jobs.update(("test", "lint"))
            # plugin/settings reads the Swift schema and validation vectors directly.
            if path.startswith("app/mac/Sources/SettingsSchema/Resources/"):
                jobs.add("test")
            if path.startswith(HEADLESS_DIRS) and not path.startswith(HEADLESS_EXCLUDED_INTERNAL):
                jobs.add("headless")
            if path.startswith(DESKTOP_E2E_DIRS) and not path.startswith(DESKTOP_RUNTIME_EXCLUDED_PATHS):
                jobs.add("desktop_e2e")
            if path.startswith(DESKTOP_UI_TRANSPORT):
                ui_input = ui_input or path
            if path.startswith(DESIGNSPEC_PATHS):
                jobs.add("full_designspec")
            if path == "bench" or path.startswith(("tools/bench/", "e2e/sourcecapture/")):
                jobs.update(("unicd_memory", "desktop_idle_memory"))
            if path.startswith("plugins/examples/lua/"):
                jobs.add("unicd_memory")
            if not jobs and not (
                path in EXTERNAL_FILES or path.startswith(EXTERNAL_DIRS)
                or (path.startswith("docs/") and path.endswith(".md"))
                or path.endswith(".go")  # The Git trees assigned it to a nested module.
            ):
                jobs.update(ALL_TRUE)
                jobs.update(("unmatched", "full_designspec"))
        if "headless" in jobs:
            jobs.add("unicd_memory")
        if "desktop_e2e" in jobs:
            jobs.add("desktop_idle_memory")
            ui_input = ui_input or path
        # These fixtures affect their process tests without changing UI or memory workloads.
        if path in HEADLESS_CLI_FIXTURES or path.startswith("plugins/examples/texttools/"):
            jobs.add("headless")
        if path.startswith("plugins/examples/loopback/") or (
            path.startswith(DESKTOP_SMOKE_TOOLS) and not path.endswith("_test.go")
        ):
            jobs.add("desktop_e2e")
        for name in jobs:
            hits.setdefault(name, path)
    if "test" in hits and ui_input:
        hits.setdefault("desktop_ui", ui_input)
    return hits


def classify_paths(paths: list[str]) -> dict[str, bool]:
    """Path-only preview for callers without revisions."""
    paths = [p.removeprefix("./") for p in paths]
    hits = consumers(paths, {p for p in paths if p.endswith(".go")})
    return {name: name in hits for name in ALL_TRUE}


def codeql_inputs(paths: list[str]) -> dict[str, str]:
    """Keep the input that selects each language, including the all-language fallback."""
    selected = {}
    for path in paths:
        if is_ignored_doc(path) or path.startswith("release/"):
            continue
        suffix = PurePosixPath(path).suffix
        if suffix == ".md" or (suffix == ".mdx" and path.startswith("docs-site/content/docs/")):
            continue
        languages = [language for language, extensions in CODEQL_LANGUAGES.items() if suffix in extensions]
        if not languages:
            return dict.fromkeys(CODEQL_LANGUAGES, path)
        for language in languages:
            selected.setdefault(language, path)
    return selected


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
    out.append(r"\Z")
    return re.compile("".join(out), re.DOTALL)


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


def merge_workflows(paths: list[str]) -> dict[str, str]:
    result = {}
    for check, workflow in MERGE_WORKFLOWS.items():
        data = load_yaml(ROOT / ".github" / "workflows" / workflow)
        # Retain historical merge-group classification after removal of PR triggers.
        triggers = workflow_on(data)
        patterns = (triggers.get("pull_request") or triggers.get("push") or {}).get("paths")
        if not patterns and check == "docs_site":
            patterns = ["docs-site/**", ".github/workflows/docs-check.yml"]
        if not patterns and check == "linux_metadata":
            patterns = ["packaging/linux/**", "tools/package/desktop.py", "tools/package/channels.py",
                        "e2e/packaging/channels.py", ".github/workflows/release-flatpak.yml",
                        ".github/workflows/check-linux-metadata.yml"]
        result[check] = next((p for p in paths if matches_github_paths(patterns, [p])), "")
    return result


def package_platforms(paths: list[str]) -> set[str]:
    all_platforms = {"darwin", "windows", "linux"}
    if not paths:
        return all_platforms
    selected = set()
    for path in paths:
        if path in {".github/workflows/dispatch-package-releases.yml", "docs/architecture/releases.md"}:
            continue
        if path.startswith("packaging/windows/"):
            selected.add("windows")
        elif path.startswith("packaging/macos/") or path in {
            "tools/package/macos_dmg.py", "tools/package/macos-dmg-assets.py",
        }:
            selected.add("darwin")
        elif path in {
            "packaging/linux/AppRun", "packaging/linux/uniclipboard.desktop",
            "e2e/packaging/linux-lifecycle.sh", "tools/package/install-tools.py",
        }:
            selected.add("linux")
        else:
            # Channel renderers also read Linux metadata on macOS and Windows.
            return all_platforms
    return selected


def git(*args: str) -> bytes:
    return subprocess.check_output(["git", *args], stderr=subprocess.PIPE)


def revision(ref: str) -> str:
    return git("rev-parse", "--verify", "--end-of-options", ref).decode("ascii").strip()


COMPANION = re.compile(
    r"docs/(?:architecture|contracts)/[^/]+[.]md|docs-site/content/docs/(?:en|zh)/[^/]+/[^/]+[.]mdx"
)
DESKTOP_CATALOG = "app/desktop/e2e/CASES.md"


def read_diff(base: str, head: str, structural=None, stats=None) -> dict[str, bool]:
    """A true value proves an in-place architecture text edit in this comparison."""
    raw = git("diff", "--raw", "--numstat", "-z", "--no-abbrev", "--no-renames",
              "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", base, head, "--")
    if raw and not raw.endswith(b"\0"):
        raise ValueError("truncated Git diff")
    fields = raw.split(b"\0")
    changes = {}
    i = 0
    while fields[i].startswith(b":"):
        old_mode, mode, old_id, new_id, status = fields[i][1:].split()
        if status not in (b"M", b"A", b"D", b"T") or not fields[i + 1]:
            raise ValueError("unexpected raw Git entry")
        path = os.fsdecode(fields[i + 1])
        if stats is not None:
            stats[path] = {"status": status.decode("ascii")}
            if (status == b"M" and old_mode == mode == b"100644" and old_id != new_id
                    and (COMPANION.fullmatch(path) or path == DESKTOP_CATALOG)):
                stats[path]["text_edit"] = True
        if structural is not None and (status in (b"D", b"T") or mode not in (b"100644", b"100755")):
            structural.add(path)
        changes[path] = (
            status == b"M" and old_mode == mode and mode in (b"100644", b"100755")
            and old_id != new_id and re.fullmatch(r"docs/architecture/[^/]+\.md", path) is not None
        )
        i += 2
    if len(fields) - i - 1 != len(changes) or i != 2 * len(changes):
        raise ValueError("incomplete Git statistics")
    for path, stat in zip(changes, fields[i:-1], strict=True):
        added, removed, name = stat.split(b"\t", 2)
        if os.fsdecode(name) != path:
            raise ValueError("inconsistent Git statistics")
        if stats is not None:
            stats[path].update(added=int(added) if added.isdigit() else None,
                               removed=int(removed) if removed.isdigit() else None)
            if not (added.isdigit() and removed.isdigit()):
                stats[path].pop("text_edit", None)
        changes[path] &= added.isdigit() and removed.isdigit()
    if structural is not None and any(p.endswith(".go") for p in changes):
        tags = git("diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z",
                   "-G^//[[:space:]]*(go:build|[+]build)", base, head, "--", "*.go")
        structural.update(os.fsdecode(p) for p in tags.split(b"\0") if p)
    return changes


@dataclass
class Diff:
    paths: list[str]
    base: str = ""
    head: str = ""
    candidate: str = ""
    tree: str = ""
    merge_base: str = ""
    original: int | None = None
    preview: int | None = None
    files: int | None = None
    fallback: str = ""
    desktop_only: bool = False
    structural: tuple[str, ...] = ()
    stats: dict = field(default_factory=dict)


def read_event(args: argparse.Namespace) -> Diff:
    if args.paths:
        paths = [p.removeprefix("./") for p in args.paths]
        return Diff(paths, desktop_only=all(p.startswith("app/desktop/") for p in paths))
    candidate = revision(args.head + "^{commit}")
    if candidate != revision("HEAD"):
        raise ValueError("checkout does not match the event")
    diff = Diff([], candidate=candidate, tree=revision(candidate + "^{tree}"))
    if args.all:
        diff.fallback = "all checks requested or no base"
        return diff
    if args.batch:
        try:
            if not re.fullmatch("[0-9a-f]{40}", args.base):
                raise ValueError("invalid batch boundary")
            git("merge-base", "--is-ancestor", args.base, candidate)
            # Include intermediate edits even when a later merge restores a file.
            raw = git("log", "--format=", "--name-only", "-z", "--no-renames",
                      "--diff-merges=separate", "--full-history", f"{args.base}..{candidate}", "--")
            diff.paths = sorted({os.fsdecode(p) for p in raw.split(b"\0") if p})
            diff.preview = len(diff.paths)
            diff.base = args.base
        except (subprocess.CalledProcessError, ValueError):
            diff.fallback = "unverified batch boundary or paths"
        return diff
    if args.pull_request or args.package_count is not None:
        parents = git("show", "-s", "--format=%P", candidate).decode("ascii").split()
        diff.base = revision(args.base + "^{commit}")
        if parents != [diff.base, args.pr_head]:
            raise ValueError("merge preview parents do not match the event")
        diff.head = args.pr_head
        bases = git("merge-base", "--all", diff.base, diff.head).decode("ascii").split()
        if len(bases) != 1:
            raise ValueError("cannot identify a unique PR merge base")
        diff.merge_base = bases[0]
        # Both path sets are mandatory. An unreadable set could hide an isolated scenario.
        structural = set()
        diff.stats = {"original": {}, "preview": {}}
        original = read_diff(diff.merge_base, diff.head, structural, diff.stats["original"])
        preview = read_diff(diff.base, candidate, structural, diff.stats["preview"])
        diff.structural = tuple(sorted(structural))
        diff.paths = sorted(original.keys() | preview.keys())
        diff.original, diff.preview = len(original), len(preview)
        try:
            diff.files = git("diff", "--find-renames", "--name-only", "-z", "--no-ext-diff",
                             "--ignore-submodules=none", diff.merge_base, diff.head, "--").count(b"\0")
        except subprocess.CalledProcessError:
            diff.fallback = "unreadable rename count"
        reported = args.package_count if args.package_count is not None else args.changed_files
        if original.keys() != preview.keys():
            diff.fallback = "original and preview paths differ"
        elif diff.files is not None and str(diff.files) != reported:
            diff.fallback = "missing or inconsistent event file count"
        diff.desktop_only = not diff.fallback and all(
            p.startswith("app/desktop/") or (original[p] and preview[p]) for p in diff.paths
        )
    else:
        try:
            diff.base = revision(args.base + "^{commit}")
            if args.merge_group:
                git("merge-base", "--is-ancestor", diff.base, candidate)
            diff.paths = sorted(read_diff(diff.base, candidate, stats=diff.stats.setdefault("preview", {})))
            diff.preview = len(diff.paths)
        except (subprocess.CalledProcessError, ValueError):
            if args.merge_group:
                raise
            diff.fallback = "unreadable push diff"
    return diff


def root_go_files(diff: Diff) -> set[str]:
    files = {p for p in diff.paths if p.endswith(".go")}
    if not files or not diff.candidate:
        return files
    # A deletion or a move can cross a module boundary. Use every old and new
    # tree in which the file existed, including the PR's fork point.
    result = set()
    for rev in {diff.base, diff.merge_base, diff.head, diff.candidate} - {""}:
        tree = set(os.fsdecode(git("ls-tree", "-rz", "--name-only", rev)).split("\0"))
        modules = tuple(p.removesuffix("go.mod") for p in tree if p.endswith("/go.mod"))
        result.update(p for p in files & tree if not p.startswith(modules))
    return result


def package_outputs(diff: Diff) -> dict[str, str]:
    platforms = package_platforms([] if diff.fallback else diff.paths)
    native = [
        {"runner": runner, "target": target}
        for runner, target in (
            ("macos-15", "darwin-arm64"),
            ("macos-15-intel", "darwin-amd64"),
            ("windows-2025", "windows-amd64"),
            ("windows-11-arm", "windows-arm64"),
        )
        if target.split("-")[0] in platforms
    ]
    return {"native_matrix": compact(native), "run_linux": boolean("linux" in platforms)}


def compact(value) -> str:
    return json.dumps(value, separators=(",", ":"))


def boolean(value: bool) -> str:
    return "true" if value else "false"


def desktop_components_only(paths: list[str]) -> bool:
    return all(
        re.fullmatch(r"app/desktop/internal/desktopkit/[\w-]+\.go", p)
        and not p.endswith("/acceptance_test.go") for p in paths
    )


def formal_reason(paths, fallback=""):
    if fallback:
        return fallback
    for path in paths:
        if (path in GLOBAL_ALL_FILES or path in {
            ".github/devloop.yml", "docs/exec/0078-lan-invite-review.md",
            "docs/guidelines/formal-verification.md",
        } or path.startswith((
            "formal/", "tools/formalcheck/", "tools/ci/pr_", "docs/contracts/",
            "engine/", "internal/session/", "internal/store/", "internal/wire/",
            "internal/plugins/", "internal/identity/", "internal/lan/", "e2e/mobile-to-desktop/",
        )) or (path.startswith("e2e/") and path.endswith(".py") and path.count("/") == 1)):
            return path
    return ""


def formal_groups(paths, fallback):
    """Explain direct hits. Still run all groups for cross-model evidence."""
    root = ROOT / "formal/lan-invite"
    if fallback or not (root / "matrix.yaml").is_file() or not (root / "suite.yaml").is_file():
        return "*"
    groups = load_yaml(root / "suite.yaml")["groups"]
    matrix = load_yaml(root / "matrix.yaml")
    selected = set()
    for path in paths:
        if not formal_reason([path]):
            continue
        hits = {name for name, group in groups.items()
                if any(path == f"formal/lan-invite/{mod}.tla" for mod in group["modules"])}
        for row in matrix["rows"]:
            if (row["contract"].split("#")[0] == path or
                    any(ref.split("#")[0] == path for ref in row["implementation"])):
                hits.update(key.split("/")[0] for key in row["checks"])
        if not hits:
            return "*"
        selected.update(hits)
    return ",".join(sorted(selected)) if selected else "*"


def plan_checks(args: argparse.Namespace, diff: Diff, runtime=()) -> dict:
    paths = diff.paths
    broad = args.batch or bool(diff.fallback)
    reason = diff.fallback or "full batch"
    hits = consumers(paths, root_go_files(diff)) if not broad else {}
    if broad:
        hits = dict.fromkeys((*ALL_TRUE, "desktop_ui", "full_designspec", "unicd_memory",
                              "desktop_idle_memory"), reason)
    # Add runtime consumers before deriving the workflow outputs and matrices.
    # Pure transport changes keep the explicit Desktop smoke exemption.
    if "desktop-e2e" in runtime and not all(p.startswith(DESKTOP_RUNTIME_EXCLUDED_PATHS) for p in paths):
        hits.setdefault("desktop_e2e", "runtime dependency")
    if "headless" in runtime:
        hits.setdefault("headless", "runtime dependency")
    if "bench_memory" in runtime:
        hits.setdefault("unicd_memory", "service benchmark dependency")
    if "desktop_ui_race" in runtime:
        hits.setdefault("test", "Desktop UI dependency")
        hits.setdefault("desktop_ui", "Desktop UI dependency")

    direct = args.pull_request and not args.preflight
    race = "off"
    if "test" in hits:
        # The shared Ubuntu installer also prepares root race packages.
        desktop = (direct and diff.desktop_only and UBUNTU_INSTALLER not in paths
                   and any(p.startswith("app/desktop/") for p in paths))
        race = "desktop" if desktop else "root"
    compare = args.batch or direct and not diff.fallback and race == "root" and any(
        p.startswith(SELECTOR_PREFIXES) for p in paths
    )
    event = "pull_request" if args.pull_request else "merge_group" if args.merge_group else (
        os.getenv("EVENT_NAME", "workflow_dispatch" if args.all else "push")
    )
    pr_race = direct and race != "off"
    sample = diff.head.endswith("0") or os.getenv("GITHUB_HEAD_REF", "").lower().startswith("release/")
    audit = event == "workflow_dispatch" or compare or (pr_race and sample)
    component = race == "desktop" and desktop_components_only(paths)
    smoke = "desktop_e2e" in hits and not component
    design = "full" if "full_designspec" in hits else "smoke" if "desktop_ui" in hits else "off"
    extra = extra_desktop_e2e_cases(paths, all_isolated=args.batch and not diff.base)
    sources = dict.fromkeys(CODEQL_LANGUAGES, reason) if broad else codeql_inputs(paths)
    languages = sorted(sources)
    group = merge_workflows(paths) if args.merge_group and not broad else dict.fromkeys(
        MERGE_WORKFLOWS, reason if args.batch or args.merge_group else ""
    )

    flags = {key: key in hits for key in ("lint", "headless", "desktop_ui", "unicd_memory", "desktop_idle_memory")}
    flags.update(audit=audit, compare=compare, test=race != "off", desktop_race_only=race == "desktop", desktop_e2e=smoke,
                 full_designspec=design == "full", preflight=args.preflight, integration=not args.preflight)
    flags.update({name: bool(reason) for name, reason in group.items()})
    outputs = {key: boolean(value) for key, value in flags.items()}
    outputs.update(base_sha=diff.base, desktop_e2e_extra_cases=",".join(extra), codeql_languages=compact(languages))

    jobs = {}

    def job(name, scope, reason="", *, integration=False):
        if integration and args.preflight:
            scope, reason = "off", "deferred to merge group"
        if isinstance(scope, bool):
            scope = "run" if scope else "off"
        jobs[name] = {"scope": scope, "reason": reason or "no matching input"}

    run_codeql = args.batch or args.pull_request and os.getenv("PR_BASE_REF", "main") == "main"
    job("changes", True, event)
    job("rules", True, "workflow triggers and Desktop catalogue")
    job("controls", compare, "selector and evidence verification")
    job("report", True, "compare execution with inventory")
    job("repository_docs", args.batch or args.pull_request or args.merge_group, event)
    job("schema_check", args.batch or args.preflight and flags["test"], hits.get("test") if args.batch or args.preflight else "no preflight")
    job("lint_runner", flags["lint"] and event == "push", "protected main push only")
    job("lint", flags["lint"], hits.get("lint"))
    skip_reason = "outside sample" if pr_race else "no PR race to audit"
    job("audit", audit, "independent full race" if audit else skip_reason)
    job("compare", compare, "paired selector validation" if compare else "no selector comparison")
    job("test_core", race, hits.get("test"), integration=True)
    job("build_ui", flags["desktop_ui"] or design != "off", "shared UI race binary", integration=True)
    job("desktop_ui_race", flags["desktop_ui"], hits.get("desktop_ui"), integration=True)
    job("desktop_designspec", design, hits.get("full_designspec") or hits.get("desktop_ui"), integration=True)
    job("test", flags["test"] or design != "off", hits.get("test") or hits.get("full_designspec"), integration=True)
    job("headless", flags["headless"], hits.get("headless"), integration=True)
    job("build_smoke", smoke, "shared smoke binaries", integration=True)
    job("desktop-e2e", smoke, "desktopkit components only" if component else hits.get("desktop_e2e"), integration=True)
    memory = [name for name in ("unicd_memory", "desktop_idle_memory") if flags[name]]
    job("bench_memory", ", ".join(memory + ["helper"]) if memory else "off",
        ", ".join(dict.fromkeys(hits[name] for name in memory)))
    job("codeql", ", ".join(languages) if run_codeql and languages else "off",
        ", ".join(dict.fromkeys(sources.values())) if run_codeql else "outside main PR")
    for name, reason in group.items():
        job(name, bool(reason), reason if args.batch or args.merge_group else "outside merge group")

    if (extra and not smoke) or (flags["desktop_ui"] and not flags["test"]):
        raise ValueError("inconsistent Desktop selection")
    if args.plan or args.discover:
        workflow = load_yaml(ROOT / ".github/workflows/full-checks.yml")
        configured = workflow["jobs"]
        bindings = {key: "${{ steps.classify.outputs." + key + " }}" for key in outputs}
        if set(jobs) != set(configured) or configured["changes"]["outputs"] != bindings:
            raise ValueError("job or output binding does not match the PR workflow")
        count = workflow["env"]["DESKTOP_E2E_SMOKE_SHARDS"]
        shards = configured["desktop-e2e"]["strategy"]["matrix"]["shard"]
        ui = configured["desktop_ui_race"]["strategy"]["matrix"]["include"]
        if (not shards or sorted(shards) != list(range(1, count + 1))
                or sorted(row["shard"] for row in ui) != ["A-H", "remaining"]):
            raise ValueError("incomplete Desktop matrix")
        jobs["desktop-e2e"]["shards"] = count
    return {
        "event": event, "base": diff.base, "head": diff.head, "candidate": diff.candidate, "tree": diff.tree,
        "run": os.getenv("GITHUB_RUN_ID", ""), "attempt": os.getenv("GITHUB_RUN_ATTEMPT", ""),
        "original_paths": diff.original, "preview_paths": diff.preview, "files": diff.files,
        "reported": args.changed_files, "fallback": diff.fallback, "unmatched": hits.get("unmatched"),
        "jobs": jobs, "outputs": outputs, "paths": paths, "structural": diff.structural, "diff": diff.stats,
    }


def write_plan(plan: dict, destination: Path) -> None:
    destination.write_text(json.dumps(plan, indent=2) + "\n", encoding="utf-8")
    summary = os.getenv("GITHUB_STEP_SUMMARY")
    if not summary:
        return
    rows = [f"{key} = {value}" for key, value in plan.items() if key in {"event", "base", "head", "candidate", "tree", "files", "fallback", "unmatched"} and value is not None]
    rows += plan.get("ownership_errors", [])
    rows += [f"{key} = {spec['scope']} ({spec['reason']})" for key, spec in plan["jobs"].items()]
    rows.append("extra cases = " + plan["outputs"]["desktop_e2e_extra_cases"])
    with open(summary, "a", encoding="utf-8") as fh:
        fh.write("## PR check plan\n\n<pre>")
        for row in rows:
            fh.write(html.escape(json.dumps(row, ensure_ascii=True)[1:-1][:512]) + "\n")
        fh.write("</pre>\n")


def main() -> int:
    # Only the history reader needs this credential. Never pass it to Go,
    # catalogue discovery or other child processes.
    token = os.environ.pop("GH_TOKEN", "")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base")
    parser.add_argument("--head", default="HEAD")
    parser.add_argument("--all", action="store_true")
    event = parser.add_mutually_exclusive_group()
    event.add_argument("--batch", action="store_true", help="Run the complete matrix over a batch")
    event.add_argument("--pull-request", action="store_true")
    event.add_argument("--merge-group", action="store_true")
    event.add_argument("--package-count", help="Package workflow PR file count")
    parser.add_argument("--pr-head", help="Expected second parent of the PR merge preview")
    parser.add_argument("--changed-files", help="PR file count from the event")
    parser.add_argument("--preflight", action="store_true")
    parser.add_argument("--discover", action="store_true")
    parser.add_argument("--github-output", type=Path)
    parser.add_argument("--plan", type=Path)
    parser.add_argument("paths", nargs="*")
    args = parser.parse_args()
    if sum(map(bool, (args.all, args.paths, args.base))) != 1 or (args.preflight and not args.pull_request):
        parser.error("provide exactly one of --all, --base or explicit paths and a valid event")
    if (args.paths and (args.plan or args.package_count is not None)) or (args.all and (args.pull_request or args.merge_group)):
        parser.error("use verified revisions for an event plan")
    try:
        diff = read_event(args)
    except (subprocess.CalledProcessError, ValueError) as exc:
        if args.package_count is None:
            parser.error(f"cannot verify candidate diff ({exc})")
        diff = Diff([], fallback="unverified package preview")
    if args.pull_request and os.getenv("PR_CHECKS_FULL", "").lower() == "true":
        diff.fallback = diff.fallback or "full PR checks requested"
    if diff.fallback:
        print(f"Full coverage: {diff.fallback}", file=sys.stderr)
    if args.package_count is not None:
        outputs = package_outputs(diff)
    else:
        plan = plan_checks(args, diff)
        if args.discover:
            from pr_inventory import inventory
            inventory(plan, args, diff, token)
        outputs = plan["outputs"]
        if args.plan:
            write_plan(plan, args.plan)
    lines = "".join(f"{key}={value}\n" for key, value in outputs.items())
    print(lines, end="")
    if args.github_output:
        with args.github_output.open("a", encoding="utf-8") as fh:
            fh.write(lines)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
