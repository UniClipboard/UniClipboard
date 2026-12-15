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
                        total = payload["info"]["total_token_usage"]["total_tokens"]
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
                        yield at, total - previous if total >= previous else total
                    previous = total
        except OSError:
            continue


def report(history, usage_files=None):
    """Attribute samples to (start, end]. Explicit files replace thread discovery."""
    result = {"gates": [], "merge": []}
    if not history:
        return result
    samples = list(deltas(usage_files or current_files()))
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
