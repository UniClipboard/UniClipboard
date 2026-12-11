#!/usr/bin/env python3
"""Classify changed files for PR checks job gating."""

from __future__ import annotations

import argparse
import json
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]

MERGE_WORKFLOWS = {
    "docs_site": "docs-check.yml",
    "mobile": "check-expo.yml",
    "nix": "check-nix.yml",
    "nix_vendor": "check-nix-vendor.yml",
    "linux_metadata": "check-linux-metadata.yml",
    "release": "release-checks.yml",
    "packaging": "package-acceptance.yml",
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
}

DESKTOP_E2E_WORKFLOW_FILES = {
    ".github/workflows/desktop-e2e-nightly.yml",
}

LINT_ONLY_FILES = {
    ".golangci.yml",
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

# Directories under e2e/ that contain only Python/PowerShell/packaging scripts
# and are not part of the root Go module test/lint set.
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

DESKTOP_E2E_EXCLUDED_PATHS = (
    "app/service/cmd/unic/",
    "internal/mobilemigration/",
    "internal/relayclient/",
    "internal/relaycrypto/",
    "internal/relayserver/",
    "internal/rendezvous/",
    "internal/tcnet/",
    "internal/testboard/",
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

CLI_PLATFORMS = ("darwin", "linux", "windows")
CLI_SOURCE_DIRS = (
    "app/service/",
    "engine/",
    "internal/",
    "plugin/",
    "plugins/",
    "sourceapp/",
)
CLI_CANDIDATE_FILES = {
    ".gitattributes",
    ".github/workflows/build-cli.yml",
    ".github/workflows/release-cli.yml",
    "Makefile",
    "go.mod",
    "go.sum",
    "e2e/release/github_fixture.py",
    "e2e/release/joint_acceptance.py",
    "e2e/release/migration_acceptance.py",
    "e2e/release/migration_resilience.py",
    "e2e/release/run.py",
    "tools/package/main.go",
    "tools/package/signing.py",
    "tools/release/cli_candidate.py",
    "tools/release/joint.py",
    "tools/release/joint_plan.py",
    "tools/release/release.py",
}


DESKTOP_E2E_HEADER_FIELDS = (
    "Case",
    "Mode",
    "Purpose",
    "Steps",
    "Expected",
    "Forbidden",
    "Environment",
)


def _desktop_e2e_case_environment(text: str) -> str:
    """Parse the leading # header of a Desktop E2E .txtar using run.py's rules."""
    env_parts: list[str] = []
    current: str | None = None
    for line in text.splitlines():
        if not line.startswith("#"):
            break
        content = line[1:].strip()
        name, sep, value = content.partition(":")
        if sep and name in DESKTOP_E2E_HEADER_FIELDS:
            current = name
            if name == "Environment" and value.strip():
                env_parts.append(value.strip())
        elif current == "Environment" and content:
            env_parts.append(content)
    return " ".join(env_parts) if env_parts else "isolated"


def extra_desktop_e2e_cases(paths: list[str], repo_root: Path = ROOT) -> list[str]:
    """Return sorted isolated Desktop E2E case IDs whose .txtar files changed."""
    prefix = "app/desktop/e2e/cases/"
    found: set[str] = set()
    for raw in paths:
        path = raw
        while path.startswith("./"):
            path = path[2:]
        if not path.startswith(prefix) or not path.endswith(".txtar"):
            continue
        case_file = repo_root / path
        if not case_file.is_file():
            continue
        if _desktop_e2e_case_environment(case_file.read_text(encoding="utf-8")) != "isolated":
            continue
        found.add(case_file.stem)
    return sorted(found)


def is_ignored_doc(path: str) -> bool:
    name = PurePosixPath(path).name
    if name == "AGENTS.md":
        return True
    if name.startswith("README") and name.endswith(".md"):
        return True
    return False


def is_root_go_module_file(path: str) -> bool:
    if path.startswith("tools/package/"):
        return path.endswith(".go")
    if any(path.startswith(d) for d in NON_GO_E2E_DIRS):
        return False
    if path in DESKTOP_E2E_NON_GO_FILES or path.startswith("app/desktop/e2e/cases/"):
        return False
    if path.startswith("app/desktop/e2e/") and path.endswith((".py", ".sh", ".ps1", ".json", ".txtar")):
        return False
    return any(path.startswith(d) for d in GO_ROOT_DIRS)


def classify_paths(paths: list[str]) -> dict[str, bool]:
    """Return which jobs in pr-checks.yml should run for the given changed paths."""
    result = {
        "lint": False,
        "test": False,
        "headless": False,
        "desktop_e2e": False,
    }
    for raw in paths:
        path = raw
        while path.startswith("./"):
            path = path[2:]
        if not path or is_ignored_doc(path):
            continue

        if path in GLOBAL_ALL_FILES:
            return dict(ALL_TRUE)

        if path in LINT_ONLY_FILES:
            result["lint"] = True
            continue

        if path in DESKTOP_E2E_WORKFLOW_FILES:
            result["desktop_e2e"] = True
            continue

        if path.startswith("tools/ci/"):
            # CI helper scripts are verified directly in the changes job; no Go/E2E build needed.
            continue

        if is_root_go_module_file(path):
            result["lint"] = True
            result["test"] = True

        if any(path.startswith(d) for d in HEADLESS_DIRS) and not any(
            path.startswith(ex) for ex in HEADLESS_EXCLUDED_INTERNAL
        ):
            result["headless"] = True

        if any(path.startswith(d) for d in DESKTOP_E2E_DIRS) and not any(
            path.startswith(ex) for ex in DESKTOP_E2E_EXCLUDED_PATHS
        ):
            result["desktop_e2e"] = True

    return result


def full_designspec(paths: list[str]) -> bool:
    return any(
        path in GLOBAL_ALL_FILES
        or path in {".github/workflows/desktop-designspec.yml", ".github/workflows/desktop-e2e-nightly.yml"}
        or path.startswith(DESIGNSPEC_PATHS)
        for path in paths
        if not is_ignored_doc(path)
    )


def codeql_languages(paths: list[str]) -> list[str]:
    selected = set()
    for path in paths:
        if is_ignored_doc(path) or path.startswith("release/"):
            continue
        suffix = PurePosixPath(path).suffix
        if suffix == ".md" or (suffix == ".mdx" and path.startswith("docs-site/content/docs/")):
            continue
        languages = [language for language, extensions in CODEQL_LANGUAGES.items() if suffix in extensions]
        if not languages:
            return list(CODEQL_LANGUAGES)
        selected.update(languages)
    return sorted(selected)


def cli_platforms(paths: list[str], base: str | None, head: str) -> list[str]:
    selected = set()
    portable_inventory_changed = False
    for path in paths:
        if path in CLI_CANDIDATE_FILES:
            return list(CLI_PLATFORMS)
        if is_ignored_doc(path) or not path.startswith(CLI_SOURCE_DIRS):
            continue
        if path.startswith(("internal/mobilemigration/", "internal/testboard/", "internal/waylandwire/")):
            continue
        if "/testdata/" in path:
            continue
        if not path.endswith(".go"):
            return list(CLI_PLATFORMS)

        name = PurePosixPath(path).stem.removesuffix("_test")
        parts = name.split("_")
        has_architecture_suffix = len(parts) > 1 and parts[-1] in {"amd64", "arm64"}
        if has_architecture_suffix:
            parts.pop()
        if len(parts) > 1 and parts[-1] in CLI_PLATFORMS:
            selected.add(parts[-1])
            continue
        if has_architecture_suffix:
            return list(CLI_PLATFORMS)

        # Inspect both versions so deleting or removing a platform tag still
        # validates the platform that previously used the file.
        versions = []
        for revision in (base, head):
            if revision is None:
                continue
            file = subprocess.run(
                ["git", "show", f"{revision}:{path}"], capture_output=True, text=True, errors="replace"
            )
            if file.returncode:
                continue
            platforms = set()
            header = re.split(r"(?m)^package[ \t]+", file.stdout, maxsplit=1)[0]
            for constraint in re.findall(r"(?m)^//(?:go:build| \+build)\s+(.+)$", header):
                terms = [term.strip() for term in constraint.split("||")]
                if not set(terms).issubset(CLI_PLATFORMS):
                    return list(CLI_PLATFORMS)
                platforms.update(terms)
            versions.append(platforms)
        if base and not versions:
            return list(CLI_PLATFORMS)
        if len(versions) == 2 and bool(versions[0]) != bool(versions[1]):
            return list(CLI_PLATFORMS)
        if base and len(versions) == 1 and not versions[0]:
            portable_inventory_changed = True
        selected.update(*versions)
    if selected and portable_inventory_changed:
        # A platform source may have moved to or from a portable filename.
        return list(CLI_PLATFORMS)
    return sorted(selected)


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


def merge_workflows(paths: list[str]) -> dict[str, bool]:
    result = {}
    for check, workflow in MERGE_WORKFLOWS.items():
        data = load_yaml(ROOT / ".github" / "workflows" / workflow)
        triggers = workflow_on(data)["pull_request"]
        result[check] = matches_github_paths(triggers["paths"], paths)
    return result


def git_changed_files(base: str, head: str) -> list[str]:
    out = subprocess.check_output(
        ["git", "diff", "--name-only", "--no-renames", "-z", base, head],
        text=True,
    )
    return [entry for entry in out.split("\0") if entry]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", help="Base git ref/SHA for git diff")
    parser.add_argument("--head", default="HEAD", help="Head git ref/SHA for git diff")
    parser.add_argument("--all", action="store_true", help="Force all checks enabled")
    parser.add_argument("--merge-group", action="store_true", help="Select reusable workflows for a queue candidate")
    parser.add_argument("--github-output", help="Path to $GITHUB_OUTPUT")
    parser.add_argument("paths", nargs="*", help="Explicit changed file paths")
    args = parser.parse_args()

    extra_cases: list[str] = []
    changed: list[str] = []
    all_checks = args.all
    if args.all:
        flags = dict(ALL_TRUE)
    elif args.paths:
        changed = args.paths
        flags = classify_paths(changed)
        extra_cases = extra_desktop_e2e_cases(changed)
    elif args.base:
        try:
            changed = git_changed_files(args.base, args.head)
        except subprocess.CalledProcessError as exc:
            print(
                f"warning: git diff {args.base}..{args.head} failed ({exc}); running all checks",
                file=sys.stderr,
            )
            flags = dict(ALL_TRUE)
            all_checks = True
        else:
            print(f"Classified {len(changed)} changed file(s):")
            for item in changed:
                print(f"  - {item}")
            flags = classify_paths(changed)
            extra_cases = extra_desktop_e2e_cases(changed)
    else:
        parser.error("provide --all, --base, or explicit paths")

    flags["unicd_memory"] = flags["headless"] or any(
        path.removeprefix("./").startswith("tools/bench/") and not is_ignored_doc(path)
        for path in changed
    )
    flags["desktop_idle_memory"] = flags["desktop_e2e"] or any(
        path.removeprefix("./").startswith("tools/bench/") and not is_ignored_doc(path)
        for path in changed
    )

    if args.merge_group:
        flags.update(dict.fromkeys(MERGE_WORKFLOWS, True) if all_checks else merge_workflows(changed))
    else:
        flags.update(dict.fromkeys(MERGE_WORKFLOWS, False))

    paths = [path.removeprefix("./") for path in changed]
    flags["desktop_ui"] = flags["test"] and flags["desktop_e2e"]
    flags["full_designspec"] = all_checks or full_designspec(paths)
    lines = [f"{key}={'true' if value else 'false'}" for key, value in flags.items()]
    languages = list(CODEQL_LANGUAGES) if all_checks else codeql_languages(paths)
    platforms = list(CLI_PLATFORMS) if all_checks else cli_platforms(paths, args.base, args.head)
    lines.append(f"codeql_languages={json.dumps(languages, separators=(',', ':'))}")
    lines.append(f"cli_platforms={json.dumps(platforms, separators=(',', ':'))}")
    lines.append(f"desktop_e2e_extra_cases={','.join(extra_cases)}")
    for line in lines:
        print(line)
    if args.github_output:
        with open(args.github_output, "a", encoding="utf-8") as fh:
            for line in lines:
                fh.write(line + "\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
