#!/usr/bin/env python3
"""Shared DevLoop helpers and local change classification gates."""

from __future__ import annotations

import argparse
import datetime as dt
import json
import re
import subprocess
import sys
from typing import Any

MARKER_RE = re.compile(r"<!--\s*unic-bus:\s*(\{.*?\})\s*-->", re.DOTALL)
PR_ISSUE_REF_RE = re.compile(
    r"(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?|ref(?:s)?|issue)\s+#(\d+)",
    re.IGNORECASE,
)

DEFAULT_LEASE_MINUTES = 30
DEFAULT_GRACE_MINUTES = 15
DEFAULT_MAX_L1_FILES = 8
TIER0_MAX_FILES = 15
TIER0_MAX_LINES = 400
TIER1_MAX_FILES = 4
TIER1_MAX_LINES = 300
ESCALATION_PREFIXES = ("docs/contracts/", "docs/decisions/")
AUTOMERGE_DENY_PREFIXES = (
    "docs/contracts/",
    "docs/decisions/",
    ".github/workflows/",
    ".github/actions/",
    "engine/",
    "app/desktop/boardui/",
    "app/desktop/internal/desktopui/",
)
AUTOMERGE_DENY_EXACT = {
    "go.mod",
    "go.sum",
    "package.json",
    "package-lock.json",
    "bun.lock",
}
AUTOMERGE_DENY_SEGMENT_RE = re.compile(
    r"(?:^|/)(?:auth|billing|crypto|e2ee|identity|metrics|observability|otlp|pairing|posthog|relay|secret|security|tailcat|telemetry|trust)(?:/|_|\.|$)",
    re.IGNORECASE,
)
TEST_FILE_RE = re.compile(
    r"(?:_test\.go|\.(?:test|spec)\.[cm]?[jt]sx?|^app/desktop/e2e/cases/.*\.txtar)$",
    re.IGNORECASE,
)
TIER0_EXACT = {
    "LESSONS.md",
    "README.md",
    "README_zh.md",
    "CONTRIBUTING.md",
    "app/desktop/internal/i18n/locales.json",
    "nix/package.nix",
    "nix/unic.nix",
}
TIER0_PREFIXES = (
    "docs/guidelines/",
    "docs/architecture/",
    "docs-site/content/docs/",
    "app/expo/src/i18n/locales/",
    ".github/ISSUE_TEMPLATE/",
)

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


def evaluate_escalation(changed_files: list[str], *, max_files: int = DEFAULT_MAX_L1_FILES) -> dict[str, Any]:
    """Deterministic L1 -> L3 escalation gate based on changed file paths."""
    normalized = sorted({path for path in changed_files if path})
    reasons: list[str] = []

    contract_hits = [
        path for path in normalized if any(path.startswith(prefix) for prefix in ESCALATION_PREFIXES)
    ]
    if contract_hits:
        reasons.append(f"touches_contract_or_decision:{contract_hits}")

    if len(normalized) > max_files:
        reasons.append(f"too_many_files:{len(normalized)}>{max_files}")

    if ("go.mod" in normalized or "go.sum" in normalized) and not (
        "nix/package.nix" in normalized and "nix/unic.nix" in normalized
    ):
        reasons.append("missing_nix_vendor_hash_update:nix/package.nix,nix/unic.nix")

    return {
        "escalate": bool(reasons),
        "tier": "L3" if reasons else "L1",
        "file_count": len(normalized),
        "reasons": reasons,
        "files": normalized,
    }


def _is_test_file(path: str) -> bool:
    return bool(TEST_FILE_RE.search(path))


def _is_tier0_file(path: str) -> bool:
    if path in TIER0_EXACT:
        return True
    if any(path.startswith(prefix) for prefix in TIER0_PREFIXES):
        return True
    if path.startswith("docs-site/public/images/docs/") and path.lower().endswith(".png"):
        return True
    return _is_test_file(path)


def _is_automerge_denied(path: str) -> bool:
    if path in AUTOMERGE_DENY_EXACT:
        return True
    if any(path.startswith(prefix) for prefix in AUTOMERGE_DENY_PREFIXES):
        return True
    if path.startswith("app/expo/src/") and not path.startswith("app/expo/src/i18n/locales/"):
        return True
    if AUTOMERGE_DENY_SEGMENT_RE.search(path) and not _is_test_file(path):
        return True
    return False


def evaluate_automerge(
    changed_files: list[str],
    *,
    changed_lines: int = 0,
    head_ref: str = "",
    same_repo: bool = True,
    is_draft: bool = False,
) -> dict[str, Any]:
    """Deterministic Tier 0 / Tier 1 auto-merge eligibility gate."""
    normalized = sorted({f.strip() for f in changed_files if f.strip()})
    reasons: list[str] = []

    if not normalized:
        return {
            "eligible": False,
            "tier": "manual",
            "file_count": 0,
            "changed_lines": changed_lines,
            "reasons": ["empty_diff"],
            "files": [],
        }

    if not same_repo:
        reasons.append("external_fork_pr")
    if is_draft:
        reasons.append("draft_pr")
    if head_ref.startswith("release/"):
        reasons.append("release_branch_forbidden")

    denied = [p for p in normalized if _is_automerge_denied(p)]
    if denied:
        reasons.append(f"denylisted_paths:{denied}")

    if reasons:
        return {
            "eligible": False,
            "tier": "manual",
            "file_count": len(normalized),
            "changed_lines": changed_lines,
            "reasons": reasons,
            "files": normalized,
        }

    if all(_is_tier0_file(p) for p in normalized):
        t0_reasons: list[str] = []
        if len(normalized) > TIER0_MAX_FILES:
            t0_reasons.append(f"tier0_too_many_files:{len(normalized)}>{TIER0_MAX_FILES}")
        if changed_lines > TIER0_MAX_LINES:
            t0_reasons.append(f"tier0_too_many_lines:{changed_lines}>{TIER0_MAX_LINES}")
        return {
            "eligible": not t0_reasons,
            "tier": "tier0" if not t0_reasons else "manual",
            "file_count": len(normalized),
            "changed_lines": changed_lines,
            "reasons": t0_reasons,
            "files": normalized,
        }

    t1_reasons: list[str] = []
    if len(normalized) > TIER1_MAX_FILES:
        t1_reasons.append(f"tier1_too_many_files:{len(normalized)}>{TIER1_MAX_FILES}")
    if changed_lines > TIER1_MAX_LINES:
        t1_reasons.append(f"tier1_too_many_lines:{changed_lines}>{TIER1_MAX_LINES}")
    if not any(_is_test_file(p) for p in normalized):
        t1_reasons.append("tier1_requires_regression_test")

    return {
        "eligible": not t1_reasons,
        "tier": "tier1" if not t1_reasons else "manual",
        "file_count": len(normalized),
        "changed_lines": changed_lines,
        "reasons": t1_reasons,
        "files": normalized,
    }


def run_cmd(args: list[str]) -> str:
    proc = subprocess.run(args, capture_output=True, text=True, check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"command failed ({proc.returncode}): {' '.join(args)}\n{proc.stderr.strip()}")
    return proc.stdout


def cmd_check_escalation(args: argparse.Namespace) -> int:
    if args.files:
        changed = [path.strip() for path in args.files]
    else:
        # Include the old path when a rename leaves a protected directory.
        tracked = run_cmd(["git", "diff", "--name-only", "--no-renames", "-z", args.base])
        untracked = run_cmd(["git", "ls-files", "--others", "--exclude-standard", "-z"])
        changed = (tracked + untracked).split("\0")
    result = evaluate_escalation(changed, max_files=args.max_files)
    print(json.dumps(result, indent=2, ensure_ascii=False))
    return 3 if result["escalate"] else 0


def _git_numstat_lines(base: str) -> int:
    total = 0
    for line in run_cmd(["git", "diff", "--numstat", base]).splitlines():
        parts = line.split("\t")
        if len(parts) < 2:
            continue
        for val in parts[:2]:
            if val.isdigit():
                total += int(val)
    return total


def cmd_check_automerge(args: argparse.Namespace) -> int:
    if args.files:
        changed = args.files
        changed_lines = args.changed_lines if args.changed_lines is not None else 0
    else:
        changed = run_cmd(["git", "diff", "--name-only", args.base]).splitlines()
        untracked = run_cmd(["git", "ls-files", "--others", "--exclude-standard"]).splitlines()
        changed.extend(untracked)
        changed_lines = args.changed_lines if args.changed_lines is not None else _git_numstat_lines(args.base)

    head_ref = args.head_ref
    if not head_ref:
        try:
            head_ref = run_cmd(["git", "rev-parse", "--abbrev-ref", "HEAD"]).strip()
        except RuntimeError:
            head_ref = ""

    result = evaluate_automerge(
        changed,
        changed_lines=changed_lines,
        head_ref=head_ref,
        same_repo=not args.external_fork,
        is_draft=args.draft,
    )
    print(json.dumps(result, indent=2, ensure_ascii=False))
    return 0 if result["eligible"] else 4


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Local change classification")
    sub = parser.add_subparsers(dest="command", required=True)

    p_esc = sub.add_parser("check-escalation", help="Deterministic L1 -> L3 escalation check on diff")
    p_esc.add_argument("--base", default="HEAD", help="Git diff base ref (default: HEAD)")
    p_esc.add_argument("--max-files", type=int, default=DEFAULT_MAX_L1_FILES)
    p_esc.add_argument("--files", nargs="*", help="Explicit file list instead of git diff")
    p_esc.set_defaults(func=cmd_check_escalation)

    p_am = sub.add_parser("check-automerge", help="Deterministic Tier 0 / Tier 1 auto-merge eligibility gate")
    p_am.add_argument("--base", default="origin/main", help="Git diff base ref (default: origin/main)")
    p_am.add_argument("--files", nargs="*", help="Explicit file list instead of git diff")
    p_am.add_argument("--changed-lines", type=int, help="Explicit total added+deleted lines")
    p_am.add_argument("--head-ref", default="", help="PR head branch name")
    p_am.add_argument("--external-fork", action="store_true", help="Mark PR as originating from an external fork")
    p_am.add_argument("--draft", action="store_true", help="Mark PR as draft")
    p_am.set_defaults(func=cmd_check_automerge)

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    return int(args.func(args))


if __name__ == "__main__":
    sys.exit(main())
