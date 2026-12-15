"""Local elapsed time and observed token deltas for confirmed DevLoop events."""

import json
import os
from pathlib import Path
import re

from issuebus import parse_rfc3339, utc_now
from lifecycle import ACQUIRE, GATES

BOUNDARIES = (
    set(GATES)
    | ACQUIRE
    | {"create", "plan", "repair", "handoff", "requeue", "cancel", "merge", None}
)
LIMITS = {"calls": 30, "total_tokens": 1_000_000, "uncached_input_tokens": 50_000}


def current_files():
    thread = os.getenv("CODEX_THREAD_ID", "")
    if not re.fullmatch(r"[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}", thread, re.I):
        return []
    home = Path(os.getenv("CODEX_HOME") or Path.home() / ".codex")
    date = "[0-9]" * 4 + "/[01][0-9]/[0-3][0-9]"
    files = (home / "sessions").glob(f"{date}/rollout-*-{thread}.jsonl")
    return (path for path in files if not path.is_symlink())


def deltas(files):
    seen = set()
    for path in files:
        try:
            stat = path.stat()
            key = stat.st_dev, stat.st_ino
            if key in seen or not path.is_file():
                continue
            with path.open("rb") as lines:
                seen.add(key)
                previous = None
                observed = set()
                for line in lines:
                    if b"token_count" not in line:
                        continue
                    try:
                        item = json.loads(line)
                        payload = item["payload"]
                        if (
                            item["type"] != "event_msg"
                            or payload["type"] != "token_count"
                        ):
                            continue
                        usage = payload["info"]["total_token_usage"]
                        total = usage["total_tokens"]
                        at = parse_rfc3339(item["timestamp"])
                    except (ValueError, KeyError, TypeError):
                        continue
                    if at is None or type(total) is not int or total < 0:
                        continue
                    if (at, total) in observed:
                        continue
                    observed.add((at, total))
                    # The first counter may include work before this session window.
                    if previous is not None:
                        prior = previous["total_tokens"]
                        if total < prior:
                            yield at, total, None, usage
                        else:
                            yield at, total - prior, previous, usage
                        if total == prior:
                            continue
                    previous = usage
        except OSError:
            continue


def budget(start, usage_files=None, end=None):
    """Count distinct usage increases in (start, end], with no upper bound by default."""
    since = parse_rfc3339(start)
    if since is None:
        raise ValueError("invalid budget start")
    until = parse_rfc3339(end)
    if end is not None and (until is None or until < since):
        raise ValueError("invalid budget end")
    calls = total = 0
    counters = dict(input_tokens=0, cached_input_tokens=0, output_tokens=0)
    for at, amount, before, after in deltas(usage_files or current_files()):
        if at <= since or (until is not None and at > until) or not amount:
            continue
        calls += 1
        total += amount
        for key, accumulated in counters.items():
            old = 0 if before is None else before.get(key)
            new = after.get(key)
            if type(old) is not int or type(new) is not int or not 0 <= old <= new:
                counters[key] = None
            elif accumulated is not None:
                counters[key] += new - old
    inputs = counters["input_tokens"]
    cached = counters["cached_input_tokens"]
    uncached = None
    if calls and inputs is not None and cached is not None and inputs >= cached:
        uncached = inputs - cached
    result = dict(
        calls=calls or None,
        total_tokens=total or None,
        cached_input_tokens=cached if calls else None,
        uncached_input_tokens=uncached,
        output_tokens=counters["output_tokens"] if calls else None,
    )
    result["over"] = [
        key for key, limit in LIMITS.items() if (result[key] or 0) > limit
    ]
    return result


def report(history, usage_files=None):
    """Attribute samples to (start, end]. Explicit files replace thread discovery."""
    result = {"gates": [], "merge": []}
    if not history:
        return result
    samples = [
        (at, amount) for at, amount, _, _ in deltas(usage_files or current_files())
    ]
    gate = start = None
    repairs = {}
    for event in history + [None]:
        action = event["action"] if event else None
        # A failure ends an attempt without changing the lifecycle phase.
        # Only count a retry when another observation or pass confirms it.
        if action == "evidence":
            data = event["data"]
            gate = data["gate"]
            if data["evidence"]["result"] != "failed":
                continue
            action = "failed"
        elif action not in BOUNDARIES:
            continue
        elif gate is None and action in GATES:
            gate = GATES[action]
        at = parse_rfc3339(event["at"]) if event else utc_now()
        if gate and not (gate == 1 and action == "plan"):
            seconds = tokens = None
            if start and at and at >= start:
                seconds = int((at - start).total_seconds())
                values = [value for time, value in samples if start < time <= at]
                if values:
                    tokens = sum(values)
            row = dict(seconds=seconds, tokens=tokens, end=action)
            if gate == "merge":
                result["merge"].append(row)
            else:
                result["gates"].append(dict(gate=gate, **row))
        start = at
        if action in {"create", "plan"}:
            gate = 1
            repairs.clear()
        elif action == "repair":
            data = event["data"]
            problem = data.get("problem")
            repairs[problem] = repairs.get(problem, 0) + 1
            gate = 1 if data.get("architecture") or repairs[problem] > 2 else 2
            if gate == 1:
                repairs.clear()
        elif action == "takeover":
            continue
        elif action in ACQUIRE:
            gate = 2
        else:
            gate = {"check": 3, "verify": 4, "approve": "merge"}.get(action)
    return result
