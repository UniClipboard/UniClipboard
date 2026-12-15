#!/usr/bin/env python3
"""Shared DevLoop helpers and local change classification gates."""

from __future__ import annotations

import argparse
import datetime as dt
import json
import os
import re
import subprocess
import sys
from typing import Any, Iterable

MARKER_RE = re.compile(r"<!--\s*unic-bus:\s*(\{.*?\})\s*-->", re.DOTALL)
PR_ISSUE_REF_RE = re.compile(
    r"(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?|ref(?:s)?|issue)\s+#(\d+)",
    re.IGNORECASE,
)

DEFAULT_LEASE_MINUTES = 30
DEFAULT_GRACE_MINUTES = 15
LEVELS = ("L0", "L1", "L2", "L3")
MAX_LOCAL_FILES = 4
MULTI_FILE_THRESHOLD = 8
MAJOR_CHANGE_THRESHOLD = 25
PROTECTED_PREFIXES = (
    "docs/contracts/", "docs/decisions/", "docs/architecture/",
    ".github/workflows/", ".github/actions/", "tools/issuebus/",
    ".agents/skills/dev-loop/", "release/", "tools/release/", "tools/package/",
    "nix/", "tools/enginecheck/", ".archify/",
)
PROTECTED_NAMES = {
    "AGENTS.md", "go.mod", "go.sum", "go.work", "go.work.sum", "package.json",
    "package-lock.json", "bun.lock", "bun.lockb", "yarn.lock", "pnpm-lock.yaml",
    "Package.swift", "Package.resolved", "Gemfile", "Gemfile.lock", "libs.versions.toml",
    "Cargo.toml", "Cargo.lock", "requirements.txt", "pyproject.toml", "uv.lock",
    "flake.nix", "flake.lock", "skills-lock.json", "Podfile", "Podfile.lock",
}
SENSITIVE_PATH = re.compile(
    r"(?:^|/)(?:architecture|auth|billing|cloudauth|crypto|e2ee|identity|metrics|"
    r"observability|otlp|pairing|posthog|relay|relayclient|relaycrypto|relayserver|"
    r"release|releaseinfo|secret|security|tailcat|telemetry|trust)(?:/|_|-|\.|$)",
    re.IGNORECASE,
)
UI_PATH = re.compile(
    r"(?:^|/)(?:ui|desktopui|boardui|views|screens|components)/|\.(?:tsx|jsx|css|vue|svelte)\Z"
)
DOCS_AND_TRANSLATIONS = {
    "LESSONS.md", "README.md", "README_zh.md", "CONTRIBUTING.md",
    "app/desktop/internal/i18n/locales.json",
}

# DevLoop rejects legacy claims without updating them.
STATUS_LABELS = (
    "status:triage",
    "status:in-progress",
    "status:needs-decision",
    "status:ready-for-test",
    "status:verified",
)


def utc_now() -> dt.datetime:
    return dt.datetime.now(dt.timezone.utc).replace(microsecond=0)


def format_rfc3339(ts: dt.datetime) -> str:
    return ts.astimezone(dt.timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def parse_rfc3339(raw: str | None) -> dt.datetime | None:
    if not raw or not isinstance(raw, str):
        return None
    text = raw.strip()
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    try:
        parsed = dt.datetime.fromisoformat(text)
    except ValueError:
        return None
    if parsed.tzinfo is None:
        return parsed.replace(tzinfo=dt.timezone.utc)
    return parsed.astimezone(dt.timezone.utc)


def extract_markers(body: str) -> list[dict[str, Any]]:
    markers: list[dict[str, Any]] = []
    if not body:
        return markers
    for match in MARKER_RE.finditer(body):
        try:
            payload = json.loads(match.group(1))
        except json.JSONDecodeError:
            continue
        if isinstance(payload, dict) and payload.get("state"):
            markers.append(payload)
    return markers


def linked_prs_for_issue(
    issue_number: int, open_prs: list[dict[str, Any]], repo: str | None = None
) -> list[dict[str, Any]]:
    ref_re = PR_ISSUE_REF_RE
    if repo:
        slug = re.escape(repo)
        ref_re = re.compile(
            rf"(?<![\w./-])(?:#|{slug}#|https?://github\.com/{slug}/issues/)(\d+)\b",
            re.IGNORECASE,
        )
    matched: list[dict[str, Any]] = []
    issue_str = str(issue_number)
    for pr in open_prs:
        text = f"{pr.get('title', '')}\n{pr.get('body', '')}"
        refs = ref_re.findall(text)
        branch = str(pr.get("headRefName", ""))
        if issue_str in refs or re.search(rf"(?:^|[-_/])(?:issue-)?{issue_number}(?:$|[-_/])", branch):
            matched.append(pr)
    return matched


def has_recent_pr_activity(prs: list[dict[str, Any]], since: dt.datetime | None) -> bool:
    if not prs:
        return False
    if since is None:
        return True
    for pr in prs:
        updated = parse_rfc3339(pr.get("updatedAt"))
        if updated is not None and updated >= since:
            return True
    return False


def _is_documentation_or_translation(path: str) -> bool:
    return (
        path in DOCS_AND_TRANSLATIONS
        or (path.startswith(("docs/guidelines/", "docs-site/content/docs/"))
            and path.endswith((".md", ".mdx")))
        or (path.startswith("docs-site/public/images/docs/") and path.endswith(".png"))
        or (path.startswith("app/expo/src/i18n/locales/") and path.endswith(".json"))
    )


def merge_level(paths: Iterable[str], declared: str = "L0") -> str:
    """Classify distinct Git paths. A declaration can only raise the level."""
    if declared not in LEVELS:
        raise ValueError(f"invalid merge level: {declared!r}")
    files = paths if isinstance(paths, set) else set(paths)
    if len(files) >= MAJOR_CHANGE_THRESHOLD:
        return "L3"

    local_dirs = set()
    level = declared
    for path in files:
        directory, _, name = path.rpartition("/")
        if (
            path == "devloop" or path.startswith(PROTECTED_PREFIXES)
            or name.endswith((".gradle", ".gradle.kts", ".podspec", ".podspec.json"))
            or name in PROTECTED_NAMES or SENSITIVE_PATH.search(path)
            or (path.startswith("engine/") and not path.startswith("engine/internal/"))
        ):
            return "L3"
        if _is_documentation_or_translation(path):
            continue
        local_dirs.add(directory)
        if path.startswith(("app/", "engine/internal/")) or UI_PATH.search(path):
            level = max(level, "L2")

    if files and not local_dirs and len(files) < MULTI_FILE_THRESHOLD:
        return level
    if len(local_dirs) > 1 or len(files) > MAX_LOCAL_FILES:
        return max(level, "L2")
    return max(level, "L1")


def evaluate_escalation(changed_files: list[str], declared: str = "L0") -> dict[str, Any]:
    files = set(changed_files)
    level = merge_level(files, declared)
    escalate = level in ("L2", "L3")
    reasons = [f"merge_level:{level}"] if escalate else []
    if ("go.mod" in files or "go.sum" in files) and not (
        "nix/package.nix" in files and "nix/unic.nix" in files
    ):
        reasons.append("missing_nix_vendor_hash_update:nix/package.nix,nix/unic.nix")
    return {
        "escalate": escalate,
        "level": level,
        "tier": level,
        "file_count": len(files),
        "reasons": reasons,
        "files": sorted(files),
    }


def _git_paths(*args: str) -> list[str]:
    # Text mode would translate CR and CRLF embedded in file names.
    data = subprocess.check_output(["git", *args])
    return [os.fsdecode(path) for path in data.split(b"\0") if path]


def cmd_check_escalation(args: argparse.Namespace) -> int:
    changed = args.files
    if changed is None:
        # Include the old path when a rename leaves a protected directory.
        changed = _git_paths("diff", "--name-only", "--no-renames", "-z", args.base, "--")
        changed.extend(_git_paths("ls-files", "--others", "--exclude-standard", "-z"))
    result = evaluate_escalation(changed, args.level)
    print(json.dumps(result, indent=2))
    return 3 if result["escalate"] else 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Local change classification")
    sub = parser.add_subparsers(dest="command", required=True)
    check = sub.add_parser("check-escalation", help="Report the merge level and exit 3 for L2 or L3")
    check.add_argument("--base", default="HEAD", help="Git diff base ref (default: HEAD)")
    check.add_argument("--level", choices=LEVELS, default="L0", help="Minimum merge level")
    check.add_argument("--files", nargs="*", help="Explicit file list instead of git diff")
    check.set_defaults(func=cmd_check_escalation)
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    return int(args.func(args))


if __name__ == "__main__":
    sys.exit(main())
