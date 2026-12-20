"""Calculate package impact for the active build. Keep test edges terminal."""

from collections import defaultdict, deque
import os
from pathlib import Path, PurePosixPath
import subprocess
import sys

from pr_changes import DESKTOP_CATALOG, GLOBAL_ALL_FILES, SELECTOR_PREFIXES, desktop_components_only
from pr_owners import audit, bind

PRODUCTION = ("GoFiles", "CgoFiles", "CFiles", "CXXFiles", "MFiles", "HFiles", "FFiles",
              "SFiles", "SwigFiles", "SwigCXXFiles", "SysoFiles", "EmbedFiles")
TEST = ("TestGoFiles", "XTestGoFiles", "TestEmbedFiles", "XTestEmbedFiles")


class Graph:
    def __init__(self, entries):
        self.files = defaultdict(lambda: (set(), set()))
        self.users = defaultdict(set)
        self.tests = defaultdict(set)
        for name, pkg in entries.items():
            for role, fields in enumerate((PRODUCTION, TEST)):
                for key in fields:
                    for file in pkg.get(key, []):
                        path = str(PurePosixPath(pkg["dir"], file))
                        self.files[path][role].add(name)
            for key in ("Imports", "TestImports", "XTestImports"):
                reverse = self.users if key == "Imports" else self.tests
                for dep in pkg.get(key, []):
                    if dep in entries:
                        reverse[dep].add(name)

    def affected(self, paths):
        pending = deque()
        seen = {}
        for path in paths:
            if path not in self.files:
                continue
            owners, tests = self.files[path]
            for owner in sorted(owners):
                pending.append((owner, path))
            for test in tests:
                seen[test] = path
        expanded = set()
        while pending:
            name, reason = pending.popleft()
            if name in expanded:
                continue
            expanded.add(name)
            seen.setdefault(name, reason)
            for dependent in sorted(self.users[name]):
                pending.append((dependent, name))
            for test in self.tests[name]:
                seen.setdefault(test, name)
        return seen


def companion_text(plan, path):
    # The catalogue has its own check. Require an actual isolated case in smoke.
    if path == DESKTOP_CATALOG and (plan["jobs"]["desktop-e2e"]["scope"] != "run"
                                    or not plan["outputs"]["desktop_e2e_extra_cases"]):
        return False
    return all(plan["diff"].get(side, {}).get(path, {}).get("text_edit")
               for side in ("original", "preview"))


def proposal(plan, entries, core, ui, inputs, *, trial=False):
    """Calculate the candidate scope before applying the execution gates."""
    graph = Graph(entries)
    try:
        edges = bind(graph, entries, plan["jobs"])
        opaque, errors = audit(inputs, edges, entries)
    except (OSError, TypeError, ValueError) as exc:
        opaque, errors = {}, [str(exc)]
    plan["ownership_errors"] = errors
    plan["opaque"] = opaque
    paths = plan["paths"]
    reasons = graph.affected(paths)
    unknown = [p for p in paths if p not in graph.files and not (
        (p.startswith("docs/architecture/") and p.endswith(".md") and plan["outputs"]["desktop_race_only"] == "true")
        or (trial and companion_text(plan, p))
    )]
    affected_core = (reasons.keys() & entries.keys()) - {ui}
    for owner in sorted(opaque.keys() & set(core)):
        reasons.setdefault(owner, "unresolved read or process")
    selected = sorted((reasons.keys() & entries.keys()) - {ui})
    suites = sorted(k[4:] for k in reasons if k.startswith("job:"))
    scope = plan["jobs"]["test_core"]["scope"]
    outside = [s for s in suites if plan["jobs"][s]["scope"] == "off"]
    if trial and scope == "desktop" and desktop_components_only(paths):
        outside = [s for s in outside if s != "desktop-e2e"]
    if ui in reasons and plan["jobs"]["desktop_ui_race"]["scope"] == "off":
        outside.append("desktop_ui_race")
    level, reason = "L0", "Go inputs and their consumers"
    if errors:
        level, reason = "L3", "ownership validation failed"
    elif plan["fallback"] or plan["unmatched"]:
        level, reason = "L3", plan["fallback"] or "unclassified input"
    elif set(paths) & GLOBAL_ALL_FILES or any(
            p.startswith(SELECTOR_PREFIXES) or p.endswith(("/go.mod", "/go.sum")) for p in paths):
        level, reason = "L3", "selector, workflow or module changed"
    elif plan["event"] != "pull_request" or plan["outputs"]["preflight"] == "true":
        level, reason = "L2", "existing non-direct event policy"
    elif plan["structural"]:
        level, reason = "L2", "deletion, move, type or build constraint changed"
    elif affected_core - set(core):
        level, reason = "L3", "consumer outside the original race list"
    elif outside or unknown or not affected_core:
        level = "L1" if scope == "desktop" else "L2"
        reason = "separate suite policy" if outside else "unresolved input or no affected core package"
    if level != "L0":
        selected = list(core)
    return dict(level=level, reason=reason, selected=selected, affected=reasons, unresolved=unknown,
                suites=suites, separate=outside, excluded=sorted(set(core) - set(selected)))


def validation(token):
    if not token:
        return "no independent validation"
    try:
        script = Path(__file__).with_name("pr_validation.py")
        return subprocess.check_output([sys.executable, "-B", script], env=dict(os.environ, GH_TOKEN=token),
                                       text=True, timeout=100).strip()
    except (OSError, ValueError, subprocess.SubprocessError):
        return "audit history unavailable"


def verified_event(plan):
    target = plan["target"]
    return (plan["event"] == "pull_request" and plan["outputs"]["integration"] == "true"
            and plan["base"] and plan["head"] and plan["candidate"] and plan["tree"]
            and plan["files"] and str(plan["files"]) == plan["reported"]
            and plan["original_paths"] == plan["preview_paths"] == len(plan["paths"])
            and not plan["fallback"] and not plan["ownership_errors"]
            and target["GOOS"] == "linux" and target["GOARCH"] == "amd64"
            and target["CGO_ENABLED"] == "1" and not target["GOFLAGS"])


def effective(plan, core, token):
    candidate = plan["proposal"]
    if candidate["level"] == "L0" and not (
            verified_event(plan) and not plan["structural"]):
        candidate.update(level="L1" if plan["jobs"]["test_core"]["scope"] == "desktop" else "L2",
                         reason="unverified event or build target")
    selected = candidate["selected"]
    if candidate["level"] == "L0" and selected and set(selected) < set(core):
        health = validation(token)
        if health != "verified":
            candidate.update(level="L1" if plan["jobs"]["test_core"]["scope"] == "desktop" else "L2",
                             reason=health or "no independent validation")
    if candidate["level"] != "L0" or not selected or not set(selected) < set(core):
        candidate.update(selected=core, excluded=[])
        return core
    plan["jobs"]["test_core"].update(scope="affected", reason=candidate["reason"])
    return selected
