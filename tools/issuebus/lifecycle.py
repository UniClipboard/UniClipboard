"""Replay confirmed GitHub issue requests. Callers own authentication and evidence."""

import re
from datetime import timedelta
from shared import (
    LEVELS,
    DEFAULT_LEASE_MINUTES,
    DEFAULT_GRACE_MINUTES,
    parse_rfc3339,
    format_rfc3339,
)

EDGES = {
    "plan": ({"triage", "verifying", "in-progress", "in-review"}, "planning"),
    "ready": ({"triage", "planning"}, "ready"),
    "claim": ({"ready"}, "in-progress"),
    "handoff": ({"in-progress"}, "ready"),
    "resume": ({"ready"}, "in-progress"),
    "check": ({"in-progress"}, "verifying"),
    "verify": ({"verifying"}, "in-review"),
    "repair": ({"verifying", "in-review", "verified"}, "in-progress"),
    "approve": ({"in-review"}, "verified"),
    "requeue": ({"verifying", "verified", "in-review"}, "ready"),
    "merge": ({"verified"}, "merged"),
    "release": ({"merged"}, "released"),
}
TOOLS = ("gh", "git", "go", "bun")
PLATFORMS = {"darwin", "linux", "win32"}
ACQUIRE = {"claim", "resume", "takeover"}
BLOCKERS = {"decision", "dependency", "environment", "device", "external", "visual"}


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def string(value):
    return isinstance(value, str) and bool(value.strip())


def sha(value):
    require(
        isinstance(value, str) and re.fullmatch("[0-9a-f]{40}", value), "invalid commit"
    )
    return value


def lease(state, request):
    action = request["action"]
    now = parse_rfc3339(request["at"])
    require(now is not None, "invalid time")
    if action not in ("claim", "resume"):
        require(
            state.get("owner") and request["data"]["generation"] == state["generation"],
            "stale generation",
        )
        require(now >= parse_rfc3339(state["activity"]), "clock regression")
        if action == "warn":
            require(
                not state.get("takeover_at") and now >= parse_rfc3339(state["until"]),
                "lease active",
            )
            state.update(
                takeover_at=format_rfc3339(
                    now + timedelta(minutes=DEFAULT_GRACE_MINUTES)
                ),
                activity=request["at"],
            )
            return
        if action == "takeover":
            require(
                state.get("takeover_at") and now >= parse_rfc3339(state["takeover_at"]),
                "grace active",
            )
        else:
            require(state["owner"] == request["actor"], "wrong owner")
    if action in ACQUIRE:
        offered = request["data"].get("capabilities", [])
        require(
            isinstance(offered, list) and set(state["capabilities"]).issubset(offered),
            "required capability unavailable",
        )
        state["generation"] = state.get("generation", 0) + 1
    state.update(
        owner=request["actor"],
        until=format_rfc3339(now + timedelta(minutes=DEFAULT_LEASE_MINUTES)),
        activity=request["at"],
        takeover_at=None,
    )


GATES = {"ready": 1, "check": 2, "verify": 3, "approve": 4}
RESULTS = {"pending", "running", "passed", "failed", "blocked", "skipped", "stale"}


def skip_policies(data):
    skips = data.get("skips", {})
    require(
        isinstance(skips, dict)
        and all(
            string(name)
            and isinstance(v, dict)
            and string(v.get("policy"))
            and string(v.get("reason"))
            for name, v in skips.items()
        ),
        "skip policy missing",
    )
    return skips


def record(state, request, gate):
    data = request["data"]
    observation = data.get("evidence", {})
    require(type(gate) is int and gate in GATES.values(), "invalid gate")
    require(observation.get("result") in RESULTS, "missing result")
    require(
        all(
            string(observation.get(k))
            for k in ("environment", "execution", "harness", "time")
        )
        and parse_rfc3339(observation["time"]),
        "missing execution details",
    )
    sha(observation["blob"])
    sha(observation["head"])
    if gate == 2:
        sha(observation["base"])
    require(re.fullmatch("[0-9a-f]{64}", observation["sha256"]), "invalid checksum")
    if observation["result"] == "skipped":
        require(
            string(observation.get("policy")) and string(observation.get("reason")),
            "unexplained skip",
        )
    if request["action"] != "evidence":
        require(observation["result"] == "passed", "gate unresolved")
        if gate > 1:
            expected = data["head"] if gate == 2 else state["candidate"]["head"]
            require(observation["head"] == expected, "stale evidence")
        if gate == 2:
            require(observation.get("base") == data["base"], "stale base")
        for previous in range(2, gate):
            require(
                state["observations"][str(previous)]["result"] == "passed",
                "earlier gate unresolved",
            )
        if gate == 3 and state["independent"]:
            require(
                request["actor"] != state["candidate"]["author"],
                "independent verifier required",
            )
    key = str(gate)
    state["observations"][key] = dict(observation, actor=request["actor"])
    if observation["result"] == "failed":
        state["first_failure"].setdefault(key, state["observations"][key])


def apply(state, request):
    require(
        request["v"] == 1 and request["revision"] == state["revision"],
        "stale revision or version",
    )
    require(
        string(request["id"]) and string(request["actor"]), "missing request identity"
    )
    phase = state["phase"]
    action, data = request["action"], request["data"]
    require(
        isinstance(data, dict) and not state["closed"],
        "invalid payload or closed issue",
    )
    if phase is None:
        require(action == "create", "missing creation")
        deps = data.get("dependencies", [])
        require(
            isinstance(deps, list)
            and all(type(n) is int and n > 0 for n in deps)
            and len(set(deps)) == len(deps),
            "invalid dependencies",
        )
        state["dependencies"] = deps
        capabilities = data.get("capabilities", [])
        require(
            isinstance(capabilities, list)
            and set(capabilities) <= PLATFORMS.union(TOOLS)
            and len(PLATFORMS.intersection(capabilities)) <= 1,
            "invalid capabilities",
        )
        state["capabilities"] = sorted(set(capabilities))
        required = data["required"]
        require(
            isinstance(required, list)
            and required
            and all(map(string, required))
            and len(set(required)) == len(required),
            "invalid outcomes",
        )
        require(data.get("level", "L0") in LEVELS, "invalid merge level")
        channels = data["channels"]
        require(
            isinstance(channels, list)
            and all(map(string, channels))
            and len(set(channels)) == len(channels),
            "invalid channels",
        )
        state.update(
            phase="triage",
            level=data.get("level", "L0"),
            channels=channels,
            required=data["required"],
            published={},
            blockers=[],
            prs={},
            repairs={},
            observations={},
            first_failure={},
            independent=data.get("independent", False),
        )
    elif action == "evidence":
        require(
            phase in {"in-progress", "verifying", "in-review"}, "unexpected observation"
        )
        require(data["generation"] == state["generation"], "stale generation")
        require(
            data["gate"] == {"in-progress": 2, "verifying": 3, "in-review": 4}[phase],
            "wrong observation phase",
        )
        require(data["evidence"]["result"] != "passed", "pass through gate action")
        record(state, request, data["gate"])
    elif action in ("renew", "warn", "takeover"):
        require(action == "renew" or not state["blockers"], "blocked")
        lease(state, request)
    elif action in ("block", "unblock"):
        reason = data["reason"]
        require(reason in BLOCKERS, "unknown blocker")
        blockers = set(state["blockers"])
        require((reason in blockers) == (action == "unblock"), "blocker conflict")
        state["blockers"] = sorted(blockers ^ {reason})
    elif action == "cancel":
        state.update(phase="cancelled", closed=True, owner=None, blockers=[])
    else:
        require(not state["blockers"], "blocked")
        if action == "publish":
            require(
                phase == "merged"
                and data["channel"] in state["channels"]
                and string(data["version"]),
                "invalid publication",
            )
            require(
                data["provider"] in ("github", "attested")
                and string(data["product"])
                and string(data["platform"]),
                "invalid release identity",
            )
            require(
                data["evidence"]["result"] == "passed"
                and data["evidence"]["head"] == sha(data["source"]),
                "publication not verified",
            )
            state["published"][data["channel"]] = data
        else:
            require(
                action in EDGES and phase in EDGES[action][0],
                f"illegal {phase} -> {action}",
            )
            if action in ("verify", "approve", "repair", "requeue", "merge"):
                require(
                    data.get("generation") == state["generation"], "stale generation"
                )
            if action in GATES and (action != "ready" or phase == "planning"):
                record(state, request, GATES[action])
            if action == "ready" and phase == "planning":
                require(string(data.get("plan")), "missing accepted plan")
                state["plan"] = data["plan"]
            if action in ("claim", "resume"):
                require(
                    ("checkpoint" in state) == (action == "resume"),
                    "checkpoint required for resume",
                )
                lease(state, request)
                if action == "resume":
                    require(
                        data["head"] == state["checkpoint"]["head"], "wrong checkpoint"
                    )
                    state["resumed"] = state.pop("checkpoint")
            elif action == "handoff":
                lease(state, request)
                state["checkpoint"] = dict(
                    head=sha(data["head"]), blob=sha(data["blob"])
                )
                state["owner"] = None
            elif action == "check":
                lease(state, request)
                pr = data["pr"]
                require(type(pr) is int and pr > 0, "invalid PR")
                outcome = data["outcome"]
                require(
                    outcome in state["required"] and outcome not in state["prs"],
                    "unexpected outcome",
                )
                state["candidate"] = dict(
                    outcome=outcome,
                    author=request["actor"],
                    pr=pr,
                    base=sha(data["base"]),
                    head=sha(data["head"]),
                )
            elif action == "repair":
                problem = data["problem"]
                require(string(problem), "missing problem")
                count = state["repairs"].get(problem, 0) + 1
                state["repairs"][problem] = count
                if count > 2 or data.get("architecture"):
                    action = "plan"
            elif action == "approve":
                state["candidate"]["skips"] = skip_policies(data)
            elif action == "requeue":
                state.update(owner=None)
                state.pop("candidate")
            elif action == "merge":
                candidate = state["candidate"]
                state["prs"][candidate["outcome"]] = {
                    **candidate,
                    "commit": sha(data["commit"]),
                }
                state.update(owner=None)
                if set(state["required"]) != set(state["prs"]):
                    state["phase"] = "ready"
                else:
                    state.update(phase="merged", closed=not state["channels"])
            elif action == "release":
                require(
                    set(state["channels"]) == set(state["published"]), "missing channel"
                )
                require(
                    data["versions"]
                    == {k: v["version"] for k, v in state["published"].items()}
                    and data["evidence"]["result"] == "passed",
                    "post-release verification missing",
                )
                state["closed"] = True
            if action in {"repair", "plan", "merge", "requeue"}:
                for key, value in state["observations"].items():
                    if key != "1" or action == "plan":
                        state["observations"][key] = dict(value, result="stale")
            if action == "plan":
                state.update(owner=None, repairs={})
            if action != "merge":
                state["phase"] = EDGES[action][1]
    state["labels"] = ["status:" + state["phase"]] + [
        "blocked:" + b for b in state["blockers"]
    ]
    state["revision"] += 1


def replay(events):
    state = dict(phase=None, revision=0, closed=False)
    seen = set()
    for event in events:
        require(event["id"] not in seen, "ambiguous history")
        apply(state, event)
        seen.add(event["id"])
    return state


def transition(events, request):
    state = replay(events)
    for event in events:
        if event["id"] == request["id"]:
            require(event == request, "conflicting request ID")
            return replay(events[: event["revision"] + 1])
    apply(state, request)
    return state
