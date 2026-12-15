#!/usr/bin/env python3
"""L0 deterministic scanner and protocol helper for unic's GitHub Issue Task Bus.

Implements:
- Structured `<!-- unic-bus: {...} -->` lease/takeover marker parsing & formatting
- Soft-lease expiry & two-phase timeout takeover detection (warn -> takeover)
- Objective progress detection via linked open PRs (prevents stealing active work)
- Optimistic-lock fencing check (15s read-back after claim)
- Deterministic L1 -> L3 escalation gate (`check-escalation`)

Uses Python 3 stdlib + `gh` CLI only (zero external dependencies, zero LLM tokens).
"""

from __future__ import annotations

import argparse
import datetime as dt
import json
import re
import socket
import subprocess
import sys
from collections.abc import Callable
from typing import Any

MARKER_RE = re.compile(r"<!--\s*unic-bus:\s*(\{.*?\})\s*-->", re.DOTALL)
PR_ISSUE_REF_RE = re.compile(
    r"(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?|ref(?:s)?|issue)\s+#(\d+)",
    re.IGNORECASE,
)

DEFAULT_LEASE_MINUTES = 30
DEFAULT_GRACE_MINUTES = 15
DEFAULT_MAX_IN_FLIGHT = 3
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
HARD_BLOCKED_LABELS = {"status:blocked", "wontfix", "duplicate"}
BLOCKED_LABELS = HARD_BLOCKED_LABELS | {"status:needs-decision"}
MAINTAINER_ASSOCIATIONS = {"OWNER", "MEMBER", "COLLABORATOR"}
RESUME_CMD_RE = re.compile(r"(?m)^\s*/(?:resume|requeue)\b", re.IGNORECASE)
CJK_RE = re.compile(r"[\u4e00-\u9fff]")
AI_NOTICE_HEADER_RE = re.compile(r"^\s*>\s*.*(?:AI|Agent|代理回复|assistant)", re.IGNORECASE)
AI_NOTICE_ZH = "> 🤖 本消息由 AI 助手代理回复，如有偏差请随时指正。"
AI_NOTICE_EN = "> 🤖 This reply was posted by an AI assistant on behalf of the maintainer."
STATUS_LABELS = (
    "status:triage",
    "status:in-progress",
    "status:needs-decision",
    "status:ready-for-test",
    "status:verified",
)
STATE_TARGET_LABEL: dict[str, str | None] = {
    "claimed": "status:in-progress",
    "warned": None,
    "released": "status:triage",
    "needs_decision": "status:needs-decision",
    "pr_opened": "status:ready-for-test",
}


def compute_label_diff(state: str, current_labels: set[str] | None = None) -> tuple[list[str], list[str]]:
    """Compute mutually exclusive `status:*` labels to add and remove for a state transition."""
    target = STATE_TARGET_LABEL.get(state)
    if target is None:
        return [], []
    add = [target] if (current_labels is None or target not in current_labels) else []
    remove = [
        lbl
        for lbl in STATUS_LABELS
        if lbl != target and (current_labels is None or lbl in current_labels)
    ]
    return add, remove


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


def format_marker(
    *,
    state: str,
    owner: str,
    host: str,
    model: str = "gpt-6.2-sol:high",
    lease_until: str | None = None,
    takeover_at: str | None = None,
    takeover_from: str | None = None,
    pr: int | None = None,
) -> str:
    payload: dict[str, Any] = {
        "v": 1,
        "state": state,
        "owner": owner,
        "host": host,
        "model": model,
    }
    if lease_until:
        payload["lease_until"] = lease_until
    if takeover_at:
        payload["takeover_at"] = takeover_at
    if takeover_from:
        payload["takeover_from"] = takeover_from
    if pr is not None:
        payload["pr"] = pr
    compact = json.dumps(payload, separators=(",", ":"), ensure_ascii=False)
    return f"<!-- unic-bus: {compact} -->"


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


def find_maintainer_resume_after(
    comments: list[dict[str, Any]],
    since: dt.datetime,
) -> str | None:
    """Return maintainer login if an authorized /resume or /requeue comment was posted after `since`."""
    for comment in comments:
        created = parse_rfc3339(comment.get("createdAt"))
        if created is None or created <= since:
            continue
        assoc = str(comment.get("authorAssociation", "")).upper()
        if assoc not in MAINTAINER_ASSOCIATIONS:
            continue
        body = str(comment.get("body") or "")
        if RESUME_CMD_RE.search(body):
            author = comment.get("author")
            if isinstance(author, dict):
                return str(author.get("login") or assoc.lower())
            return str(author or assoc.lower())
    return None


def evaluate_issue(
    issue: dict[str, Any],
    open_prs: list[dict[str, Any]],
    *,
    now: dt.datetime,
    lease_minutes: int = DEFAULT_LEASE_MINUTES,
    grace_minutes: int = DEFAULT_GRACE_MINUTES,
    get_pr_state: Callable[[int], str | None] | None = None,
) -> dict[str, Any]:
    """Evaluate a single issue's bus state and return its recommended action."""
    number = int(issue["number"])
    title = str(issue.get("title", ""))
    labels = {
        lbl["name"] if isinstance(lbl, dict) else str(lbl)
        for lbl in (issue.get("labels") or [])
    }

    if "devloop" in labels:
        return {"number": number, "title": title, "action": "skip", "reason": "managed_issue"}

    if "status:verified" in labels:
        return {
            "number": number,
            "title": title,
            "action": "skip",
            "reason": "already_verified",
        }

    if labels & HARD_BLOCKED_LABELS:
        return {
            "number": number,
            "title": title,
            "action": "skip",
            "reason": f"blocked_label:{sorted(labels & HARD_BLOCKED_LABELS)}",
        }

    prs = linked_prs_for_issue(number, open_prs)
    comments = issue.get("comments") or []

    events: list[tuple[dt.datetime, dict[str, Any]]] = []
    for comment in comments:
        created = parse_rfc3339(comment.get("createdAt")) or now
        for marker in extract_markers(str(comment.get("body") or "")):
            events.append((created, marker))
    events.sort(key=lambda item: item[0])

    if not events:
        if "status:needs-decision" in labels:
            return {
                "number": number,
                "title": title,
                "action": "skip",
                "reason": "blocked_label:['status:needs-decision']",
            }
        if prs:
            return {
                "number": number,
                "title": title,
                "action": "skip",
                "reason": "linked_open_pr_exists",
                "prs": [p["number"] for p in prs],
            }
        if "status:triage" in labels or "status:in-progress" not in labels:
            return {
                "number": number,
                "title": title,
                "action": "claim_ready",
                "reason": "unclaimed_issue",
                "labels": sorted(labels),
            }
        return {
            "number": number,
            "title": title,
            "action": "skip",
            "reason": "in_progress_without_bus_marker",
        }

    last_ts, last_marker = events[-1]
    state = str(last_marker.get("state", ""))
    owner = str(last_marker.get("owner", ""))

    if state == "needs_decision":
        resumed_by = find_maintainer_resume_after(comments, last_ts)
        if resumed_by:
            return {
                "number": number,
                "title": title,
                "action": "claim_ready",
                "reason": "decision_resolved_by_command",
                "resumed_by": resumed_by,
                "previous_owner": owner,
            }
        if "status:needs-decision" not in labels and "status:triage" in labels:
            return {
                "number": number,
                "title": title,
                "action": "claim_ready",
                "reason": "decision_resolved_by_label",
                "previous_owner": owner,
            }
        return {
            "number": number,
            "title": title,
            "action": "skip",
            "reason": "terminal_or_handoff:needs_decision",
            "owner": owner,
        }

    if "status:needs-decision" in labels:
        return {
            "number": number,
            "title": title,
            "action": "skip",
            "reason": "blocked_label:['status:needs-decision']",
        }

    if state == "pr_opened":
        resumed_by = find_maintainer_resume_after(comments, last_ts)
        if resumed_by:
            return {
                "number": number,
                "title": title,
                "action": "claim_ready",
                "reason": "requeued_by_command",
                "resumed_by": resumed_by,
                "previous_owner": owner,
                "pr": last_marker.get("pr"),
            }
        if "status:ready-for-test" not in labels and "status:triage" in labels:
            return {
                "number": number,
                "title": title,
                "action": "claim_ready",
                "reason": "requeued_by_label",
                "previous_owner": owner,
                "pr": last_marker.get("pr"),
            }
        pr_num = last_marker.get("pr")
        open_pr_numbers = {int(p["number"]) for p in open_prs if p.get("number") is not None}
        if (
            isinstance(pr_num, int)
            and pr_num not in open_pr_numbers
            and not prs
            and get_pr_state is not None
            and get_pr_state(pr_num) == "CLOSED"
        ):
            return {
                "number": number,
                "title": title,
                "action": "claim_ready",
                "reason": "linked_pr_closed_unmerged",
                "previous_owner": owner,
                "closed_pr": pr_num,
            }
        return {
            "number": number,
            "title": title,
            "action": "skip",
            "reason": "terminal_or_handoff:pr_opened",
            "owner": owner,
            "pr": pr_num,
        }

    if state == "released":
        return {
            "number": number,
            "title": title,
            "action": "claim_ready",
            "reason": "previously_released",
            "previous_owner": owner,
        }

    if state == "claimed":
        lease_until = parse_rfc3339(last_marker.get("lease_until"))
        if lease_until is None:
            lease_until = last_ts + dt.timedelta(minutes=lease_minutes)
        if now < lease_until:
            return {
                "number": number,
                "title": title,
                "action": "skip",
                "reason": "lease_active",
                "owner": owner,
                "lease_until": format_rfc3339(lease_until),
            }
        if has_recent_pr_activity(prs, last_ts):
            return {
                "number": number,
                "title": title,
                "action": "skip",
                "reason": "active_pr_progress",
                "owner": owner,
                "prs": [p["number"] for p in prs],
            }
        return {
            "number": number,
            "title": title,
            "action": "warn_ready",
            "reason": "lease_expired_no_progress",
            "owner": owner,
            "claimed_at": format_rfc3339(last_ts),
            "lease_until": format_rfc3339(lease_until),
            "recommended_takeover_at": format_rfc3339(now + dt.timedelta(minutes=grace_minutes)),
        }

    if state == "warned":
        takeover_at = parse_rfc3339(last_marker.get("takeover_at"))
        if takeover_at is None:
            takeover_at = last_ts + dt.timedelta(minutes=grace_minutes)
        if has_recent_pr_activity(prs, last_ts):
            return {
                "number": number,
                "title": title,
                "action": "skip",
                "reason": "pr_activity_during_grace",
                "owner": owner,
                "prs": [p["number"] for p in prs],
            }
        if now < takeover_at:
            return {
                "number": number,
                "title": title,
                "action": "skip",
                "reason": "grace_period_active",
                "owner": owner,
                "takeover_at": format_rfc3339(takeover_at),
            }
        return {
            "number": number,
            "title": title,
            "action": "takeover_ready",
            "reason": "grace_period_expired",
            "previous_owner": last_marker.get("takeover_from") or owner,
            "warned_at": format_rfc3339(last_ts),
            "takeover_at": format_rfc3339(takeover_at),
        }

    return {
        "number": number,
        "title": title,
        "action": "skip",
        "reason": f"unknown_state:{state}",
    }


def evaluate_fencing(comments: list[dict[str, Any]], expected_owner: str) -> dict[str, Any]:
    """Check whether `expected_owner` holds the winning claim in the latest claim epoch.

    Epoch boundaries reset when a `released` or `warned` marker appears, so a post-grace
    takeover starts a fresh epoch and the first `claimed` marker in that epoch wins.
    """
    epoch_claims: list[dict[str, Any]] = []
    for idx, comment in enumerate(comments):
        for marker in extract_markers(str(comment.get("body") or "")):
            state = marker.get("state")
            if state in ("released", "warned", "needs_decision", "pr_opened"):
                epoch_claims = []
            elif state == "claimed":
                epoch_claims.append(
                    {
                        "index": idx,
                        "owner": str(marker.get("owner", "")),
                        "createdAt": comment.get("createdAt"),
                    }
                )

    if not epoch_claims:
        return {"won": False, "reason": "no_claim_found", "winner": None, "claims": []}

    winner = epoch_claims[0]["owner"]
    return {
        "won": winner == expected_owner,
        "reason": "winner" if winner == expected_owner else "lost_race",
        "winner": winner,
        "expected_owner": expected_owner,
        "claims": epoch_claims,
    }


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


def _percentile(values: list[float], pct: float) -> float | None:
    if not values:
        return None
    ordered = sorted(values)
    idx = int(round((pct / 100.0) * (len(ordered) - 1)))
    return round(ordered[max(0, min(idx, len(ordered) - 1))], 1)


def evaluate_metrics(
    issues: list[dict[str, Any]],
    prs: list[dict[str, Any]],
    *,
    now: dt.datetime,
    days: int = 14,
) -> dict[str, Any]:
    """Compute effectiveness metrics for the Issue Bus and Tier 0/1 Auto-Merge over a rolling window."""
    cutoff = now - dt.timedelta(days=days)

    bus_issue_numbers: set[int] = set()
    claims = 0
    warnings = 0
    takeovers = 0
    needs_decision = 0
    requeues = 0
    pr_opened = 0
    claim_to_pr_mins: list[float] = []
    claim_to_close_mins: list[float] = []

    for issue in issues:
        number = int(issue["number"])
        events: list[tuple[dt.datetime, dict[str, Any]]] = []
        for comment in issue.get("comments") or []:
            ts = parse_rfc3339(comment.get("createdAt"))
            if ts is None:
                continue
            for marker in extract_markers(str(comment.get("body") or "")):
                events.append((ts, marker))
        if not events:
            continue

        events.sort(key=lambda item: item[0])
        recent_events = [(ts, m) for ts, m in events if ts >= cutoff]
        closed_at = parse_rfc3339(issue.get("closedAt"))
        if not recent_events and (closed_at is None or closed_at < cutoff):
            continue

        bus_issue_numbers.add(number)
        first_claim_ts: dt.datetime | None = None
        first_pr_ts: dt.datetime | None = None

        for ts, marker in events:
            state = str(marker.get("state", ""))
            if state == "claimed" and first_claim_ts is None:
                first_claim_ts = ts
            if state == "pr_opened" and first_pr_ts is None:
                first_pr_ts = ts

        for ts, marker in recent_events:
            state = str(marker.get("state", ""))
            if state == "claimed":
                claims += 1
                if marker.get("takeover_from"):
                    takeovers += 1
            elif state == "warned":
                warnings += 1
            elif state == "needs_decision":
                needs_decision += 1
            elif state == "released":
                requeues += 1
            elif state == "pr_opened":
                pr_opened += 1

        if first_claim_ts is not None and first_pr_ts is not None and first_pr_ts >= first_claim_ts:
            claim_to_pr_mins.append((first_pr_ts - first_claim_ts).total_seconds() / 60.0)
        if first_claim_ts is not None and closed_at is not None and closed_at >= first_claim_ts:
            claim_to_close_mins.append((closed_at - first_claim_ts).total_seconds() / 60.0)

    pr_counts_by_issue: dict[int, set[int]] = {}
    bus_prs = {"merged": 0, "closed_unmerged": 0, "open": 0}
    automerge_prs = {"merged": 0, "closed_unmerged": 0, "open": 0}
    revert_prs = 0

    for pr in prs:
        created = parse_rfc3339(pr.get("createdAt"))
        updated = parse_rfc3339(pr.get("updatedAt"))
        merged_at = parse_rfc3339(pr.get("mergedAt"))
        latest_ts = max((t for t in (created, updated, merged_at) if t is not None), default=None)
        if latest_ts is None or latest_ts < cutoff:
            continue

        title = str(pr.get("title", ""))
        body = str(pr.get("body", ""))
        state = str(pr.get("state", "")).upper()
        is_merged = state == "MERGED" or merged_at is not None
        bucket = "merged" if is_merged else ("open" if state == "OPEN" else "closed_unmerged")

        if is_merged and title.lower().startswith("revert"):
            revert_prs += 1

        labels = {
            lbl["name"] if isinstance(lbl, dict) else str(lbl)
            for lbl in (pr.get("labels") or [])
        }
        is_automerge = "automerge:eligible" in labels

        refs = {int(n) for n in PR_ISSUE_REF_RE.findall(f"{title}\n{body}")}
        linked_bus_issues = refs & bus_issue_numbers
        for issue_num in linked_bus_issues:
            pr_counts_by_issue.setdefault(issue_num, set()).add(int(pr["number"]))

        if linked_bus_issues or is_automerge:
            bus_prs[bucket] += 1
        if is_automerge:
            automerge_prs[bucket] += 1

    resolved_bus_prs = bus_prs["merged"] + bus_prs["closed_unmerged"]
    merge_rate_pct = (
        round((bus_prs["merged"] / resolved_bus_prs) * 100.0, 1) if resolved_bus_prs > 0 else None
    )
    double_pr_issues = sum(1 for pr_set in pr_counts_by_issue.values() if len(pr_set) >= 2)

    return {
        "window_days": days,
        "since": format_rfc3339(cutoff),
        "generated_at": format_rfc3339(now),
        "issues": {
            "bus_active": len(bus_issue_numbers),
            "claims": claims,
            "warnings": warnings,
            "takeovers": takeovers,
            "needs_decision": needs_decision,
            "requeues": requeues,
            "pr_opened": pr_opened,
            "double_pr_issues": double_pr_issues,
        },
        "latency_minutes": {
            "claim_to_pr_p50": _percentile(claim_to_pr_mins, 50),
            "claim_to_pr_p90": _percentile(claim_to_pr_mins, 90),
            "claim_to_close_p50": _percentile(claim_to_close_mins, 50),
        },
        "prs": {
            "bus_total": sum(bus_prs.values()),
            **bus_prs,
            "merge_rate_pct": merge_rate_pct,
            "automerge_eligible": automerge_prs,
            "merged_reverts_in_window": revert_prs,
        },
    }


def format_metrics_markdown(data: dict[str, Any]) -> str:
    iss = data["issues"]
    lat = data["latency_minutes"]
    prs = data["prs"]
    am = prs["automerge_eligible"]
    rate = f"{prs['merge_rate_pct']}%" if prs["merge_rate_pct"] is not None else "N/A"
    p50_pr = f"{lat['claim_to_pr_p50']}m" if lat["claim_to_pr_p50"] is not None else "N/A"
    p90_pr = f"{lat['claim_to_pr_p90']}m" if lat["claim_to_pr_p90"] is not None else "N/A"
    p50_close = f"{lat['claim_to_close_p50']}m" if lat["claim_to_close_p50"] is not None else "N/A"
    return "\n".join(
        [
            f"### Issue Bus Metrics (last {data['window_days']} days, since {data['since']})",
            "",
            "| Metric | Value |",
            "|---|---|",
            f"| Bus-managed issues active | {iss['bus_active']} |",
            f"| Claims / Warnings / Takeovers | {iss['claims']} / {iss['warnings']} / {iss['takeovers']} |",
            f"| Needs-decision / Requeues / PR opened | {iss['needs_decision']} / {iss['requeues']} / {iss['pr_opened']} |",
            f"| Double-PR collisions (split-brain) | {iss['double_pr_issues']} |",
            f"| Claim -> PR latency (P50 / P90) | {p50_pr} / {p90_pr} |",
            f"| Claim -> Close latency (P50) | {p50_close} |",
            f"| Bus PRs (merged / closed-unmerged / open) | {prs['merged']} / {prs['closed_unmerged']} / {prs['open']} (merge rate: {rate}) |",
            f"| Auto-merge eligible PRs (merged / closed / open) | {am['merged']} / {am['closed_unmerged']} / {am['open']} |",
            f"| Merged revert PRs in window | {prs['merged_reverts_in_window']} |",
        ]
    )


def run_cmd(args: list[str]) -> str:
    proc = subprocess.run(args, capture_output=True, text=True, check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"command failed ({proc.returncode}): {' '.join(args)}\n{proc.stderr.strip()}")
    return proc.stdout


def gh_json(args: list[str], repo: str | None = None) -> Any:
    cmd = ["gh", *args]
    if repo:
        cmd.extend(["--repo", repo])
    out = run_cmd(cmd)
    return json.loads(out) if out.strip() else []


def fetch_failed_main_runs(repo: str | None, branch: str = "main", limit: int = 10) -> list[dict[str, Any]]:
    runs = gh_json(
        [
            "run",
            "list",
            "--branch",
            branch,
            "--limit",
            str(limit),
            "--json",
            "databaseId,workflowName,conclusion,status,headSha,createdAt,url",
        ],
        repo=repo,
    )
    return [
        r
        for r in runs
        if r.get("status") == "completed" and r.get("conclusion") == "failure"
    ]


def cmd_scan(args: argparse.Namespace) -> int:
    now = utc_now()
    issue_args = [
        "issue",
        "list",
        "--state",
        "open",
        "--limit",
        str(args.limit),
        "--json",
        "number,title,labels,createdAt,updatedAt,comments",
    ]
    if args.label:
        issue_args.extend(["--label", args.label])
    issues = gh_json(issue_args, repo=args.repo)
    open_prs = gh_json(
        [
            "pr",
            "list",
            "--state",
            "open",
            "--limit",
            "100",
            "--json",
            "number,title,body,headRefName,updatedAt,isDraft,url",
        ],
        repo=args.repo,
    )

    def get_pr_state(pr_number: int) -> str | None:
        try:
            pr = gh_json(["pr", "view", str(pr_number), "--json", "state"], repo=args.repo)
        except RuntimeError:
            print(f"Could not confirm the state of PR #{pr_number}", file=sys.stderr)
            return None
        return pr.get("state") if isinstance(pr, dict) else None

    buckets: dict[str, list[dict[str, Any]]] = {
        "takeover_ready": [],
        "warn_ready": [],
        "claim_ready": [],
        "skipped": [],
    }
    for issue in issues:
        result = evaluate_issue(
            issue,
            open_prs,
            now=now,
            lease_minutes=args.lease_minutes,
            grace_minutes=args.grace_minutes,
            get_pr_state=get_pr_state,
        )
        action = result["action"]
        if action in buckets:
            buckets[action].append(result)
        else:
            buckets["skipped"].append(result)

    in_flight_reasons = {"lease_active", "active_pr_progress", "grace_period_active"}
    in_flight_count = sum(
        1 for item in buckets["skipped"] if item.get("reason") in in_flight_reasons
    )
    available_slots = max(0, args.max_in_flight - in_flight_count)
    dispatch_candidates = buckets["takeover_ready"] + buckets["claim_ready"]
    dispatch_batch = dispatch_candidates[:available_slots]

    ci_red: list[dict[str, Any]] = []
    if args.check_ci:
        ci_red = fetch_failed_main_runs(args.repo, branch=args.branch)

    actionable = bool(
        buckets["warn_ready"]
        or dispatch_batch
        or ci_red
    )
    summary = {
        "scanned_at": format_rfc3339(now),
        "action": "work_available" if actionable else "noop",
        "concurrency": {
            "max_in_flight": args.max_in_flight,
            "in_flight": in_flight_count,
            "available_slots": available_slots,
        },
        "counts": {
            "takeover_ready": len(buckets["takeover_ready"]),
            "warn_ready": len(buckets["warn_ready"]),
            "claim_ready": len(buckets["claim_ready"]),
            "dispatch_batch": len(dispatch_batch),
            "ci_red": len(ci_red),
            "skipped": len(buckets["skipped"]),
        },
        "dispatch_batch": dispatch_batch,
        "takeover_ready": buckets["takeover_ready"],
        "warn_ready": buckets["warn_ready"],
        "claim_ready": buckets["claim_ready"],
        "ci_red": ci_red,
    }
    if args.include_skipped:
        summary["skipped"] = buckets["skipped"]

    print(json.dumps(summary, indent=2, ensure_ascii=False))
    if args.exit_code and actionable:
        return 10
    return 0


def cmd_format_marker(args: argparse.Namespace) -> int:
    now = utc_now()
    lease_until = None
    takeover_at = None
    if args.state == "claimed":
        lease_until = format_rfc3339(now + dt.timedelta(minutes=args.lease_minutes))
    elif args.state == "warned":
        takeover_at = format_rfc3339(now + dt.timedelta(minutes=args.grace_minutes))
    print(
        format_marker(
            state=args.state,
            owner=args.owner,
            host=args.host,
            model=args.model,
            lease_until=lease_until,
            takeover_at=takeover_at,
            takeover_from=args.takeover_from,
            pr=args.pr,
        )
    )
    return 0


def cmd_fencing_check(args: argparse.Namespace) -> int:
    data = gh_json(["issue", "view", str(args.issue), "--json", "comments"], repo=args.repo)
    result = evaluate_fencing(data.get("comments") or [], args.owner)
    print(json.dumps(result, indent=2, ensure_ascii=False))
    return 0 if result["won"] else 2


def ensure_ai_notice(body: str, *, lang: str = "auto") -> str:
    """Prepend a top-of-comment AI assistant disclosure unless already present."""
    stripped = body.strip()
    first_line = stripped.splitlines()[0] if stripped else ""
    if first_line and AI_NOTICE_HEADER_RE.match(first_line):
        return stripped
    use_zh = lang == "zh" or (lang == "auto" and bool(CJK_RE.search(stripped)))
    notice = AI_NOTICE_ZH if use_zh else AI_NOTICE_EN
    return f"{notice}\n\n{stripped}" if stripped else notice


def cmd_transition(args: argparse.Namespace) -> int:
    """Atomically post a bus comment with structured marker and sync mutually exclusive status:* labels."""
    now = utc_now()
    lease_until = None
    takeover_at = None
    if args.state == "claimed":
        lease_until = format_rfc3339(now + dt.timedelta(minutes=args.lease_minutes))
    elif args.state == "warned":
        takeover_at = format_rfc3339(now + dt.timedelta(minutes=args.grace_minutes))

    marker = format_marker(
        state=args.state,
        owner=args.owner,
        host=args.host,
        model=args.model,
        lease_until=lease_until,
        takeover_at=takeover_at,
        takeover_from=args.takeover_from,
        pr=args.pr,
    )
    body_text = args.body.rstrip()
    if not args.no_ai_notice:
        body_text = ensure_ai_notice(body_text, lang=args.lang)
    comment_body = f"{body_text}\n\n{marker}"

    current_labels: set[str] | None = None
    if not args.dry_run:
        info = gh_json(["issue", "view", str(args.issue), "--json", "labels"], repo=args.repo)
        current_labels = {
            lbl["name"] if isinstance(lbl, dict) else str(lbl)
            for lbl in (info.get("labels") or [])
        }
        if "devloop" in current_labels:
            sys.exit("Use devloop for managed issues")
    add_labels, remove_labels = compute_label_diff(args.state, current_labels)

    result = {
        "issue": args.issue,
        "state": args.state,
        "marker": marker,
        "add_labels": add_labels,
        "remove_labels": remove_labels,
        "dry_run": args.dry_run,
    }
    if args.dry_run:
        result["comment_body"] = comment_body
        print(json.dumps(result, indent=2, ensure_ascii=False))
        return 0

    comment_cmd = ["gh", "issue", "comment", str(args.issue), "--body", comment_body]
    if args.repo:
        comment_cmd.extend(["--repo", args.repo])
    run_cmd(comment_cmd)

    if add_labels or remove_labels:
        edit_cmd = ["gh", "issue", "edit", str(args.issue)]
        if args.repo:
            edit_cmd.extend(["--repo", args.repo])
        for lbl in add_labels:
            edit_cmd.extend(["--add-label", lbl])
        for lbl in remove_labels:
            edit_cmd.extend(["--remove-label", lbl])
        run_cmd(edit_cmd)

    print(json.dumps(result, indent=2, ensure_ascii=False))
    return 0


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


def cmd_metrics(args: argparse.Namespace) -> int:
    now = utc_now()
    issues = gh_json(
        [
            "issue",
            "list",
            "--state",
            "all",
            "--limit",
            str(args.limit),
            "--json",
            "number,title,state,labels,createdAt,updatedAt,closedAt,comments",
        ],
        repo=args.repo,
    )
    prs = gh_json(
        [
            "pr",
            "list",
            "--state",
            "all",
            "--limit",
            str(args.limit),
            "--json",
            "number,title,body,state,labels,createdAt,updatedAt,mergedAt",
        ],
        repo=args.repo,
    )
    summary = evaluate_metrics(issues, prs, now=now, days=args.days)
    if args.json:
        print(json.dumps(summary, indent=2, ensure_ascii=False))
    else:
        print(format_metrics_markdown(summary))
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="unic L0 Issue Bus & Timeout Takeover CLI")
    sub = parser.add_subparsers(dest="command", required=True)

    p_scan = sub.add_parser("scan", help="Scan open issues and optional main CI status")
    p_scan.add_argument("--repo", help="GitHub repo (owner/name); defaults to current repo")
    p_scan.add_argument("--label", default="bug", help="Issue label filter (default: bug; '' for all)")
    p_scan.add_argument("--limit", type=int, default=30, help="Max open issues to inspect")
    p_scan.add_argument("--lease-minutes", type=int, default=DEFAULT_LEASE_MINUTES)
    p_scan.add_argument("--grace-minutes", type=int, default=DEFAULT_GRACE_MINUTES)
    p_scan.add_argument(
        "--max-in-flight",
        type=int,
        default=DEFAULT_MAX_IN_FLIGHT,
        help=f"Max concurrent claimed issues allowed (default: {DEFAULT_MAX_IN_FLIGHT})",
    )
    p_scan.add_argument("--check-ci", action="store_true", help="Also scan recent failed runs on main")
    p_scan.add_argument("--branch", default="main", help="Branch for --check-ci (default: main)")
    p_scan.add_argument("--include-skipped", action="store_true", help="Include skipped issues in JSON")
    p_scan.add_argument(
        "--exit-code",
        action="store_true",
        help="Exit 10 when actionable work exists, 0 on noop (for 0-token cron gating)",
    )
    p_scan.set_defaults(func=cmd_scan)

    p_fmt = sub.add_parser("format-marker", help="Generate a structured <!-- unic-bus: ... --> marker")
    p_fmt.add_argument(
        "--state",
        required=True,
        choices=["claimed", "warned", "pr_opened", "needs_decision", "released"],
    )
    p_fmt.add_argument("--owner", required=True, help="Unique session/agent owner identifier")
    p_fmt.add_argument("--host", default=socket.gethostname(), help="Machine hostname")
    p_fmt.add_argument("--model", default="gpt-6.2-sol:high", help="Model tag")
    p_fmt.add_argument("--lease-minutes", type=int, default=DEFAULT_LEASE_MINUTES)
    p_fmt.add_argument("--grace-minutes", type=int, default=DEFAULT_GRACE_MINUTES)
    p_fmt.add_argument("--takeover-from", help="Previous owner when warning or taking over")
    p_fmt.add_argument("--pr", type=int, help="Linked Draft PR number")
    p_fmt.set_defaults(func=cmd_format_marker)

    p_fence = sub.add_parser("fencing-check", help="Verify optimistic-lock claim ownership on an issue")
    p_fence.add_argument("--repo", help="GitHub repo (owner/name)")
    p_fence.add_argument("--issue", type=int, required=True, help="Issue number")
    p_fence.add_argument("--owner", required=True, help="Expected owner identifier")
    p_fence.set_defaults(func=cmd_fencing_check)

    p_tr = sub.add_parser(
        "transition",
        help="Post a bus comment with marker and sync mutually exclusive status:* labels",
    )
    p_tr.add_argument("--repo", help="GitHub repo (owner/name)")
    p_tr.add_argument("--issue", type=int, required=True, help="Issue number")
    p_tr.add_argument(
        "--state",
        required=True,
        choices=["claimed", "warned", "pr_opened", "needs_decision", "released"],
    )
    p_tr.add_argument("--owner", required=True, help="Unique session/agent owner identifier")
    p_tr.add_argument("--body", required=True, help="Human-readable comment body")
    p_tr.add_argument("--host", default=socket.gethostname(), help="Machine hostname")
    p_tr.add_argument("--model", default="gpt-6.2-sol:high", help="Model tag")
    p_tr.add_argument("--lease-minutes", type=int, default=DEFAULT_LEASE_MINUTES)
    p_tr.add_argument("--grace-minutes", type=int, default=DEFAULT_GRACE_MINUTES)
    p_tr.add_argument("--takeover-from", help="Previous owner when warning or taking over")
    p_tr.add_argument("--pr", type=int, help="Linked Draft PR number")
    p_tr.add_argument(
        "--lang",
        default="auto",
        choices=["auto", "zh", "en"],
        help="Language for top AI assistant disclosure (default: auto)",
    )
    p_tr.add_argument(
        "--no-ai-notice",
        action="store_true",
        help="Skip prepending the top AI assistant disclosure",
    )
    p_tr.add_argument("--dry-run", action="store_true", help="Preview comment and label diff without writing")
    p_tr.set_defaults(func=cmd_transition)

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

    p_met = sub.add_parser("metrics", help="Compute Issue Bus and Auto-Merge effectiveness metrics")
    p_met.add_argument("--repo", help="GitHub repo (owner/name)")
    p_met.add_argument("--days", type=int, default=14, help="Rolling window in days (default: 14)")
    p_met.add_argument("--limit", type=int, default=100, help="Max issues/PRs to fetch (default: 100)")
    p_met.add_argument("--json", action="store_true", help="Output machine-readable JSON instead of Markdown")
    p_met.set_defaults(func=cmd_metrics)

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    return int(args.func(args))


if __name__ == "__main__":
    sys.exit(main())
