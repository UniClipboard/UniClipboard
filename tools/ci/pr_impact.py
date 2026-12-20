"""Calculate package impact for the active build. Keep test edges terminal."""

from collections import defaultdict, deque
from pathlib import PurePosixPath

from pr_changes import GLOBAL_ALL_FILES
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


def proposal(plan, entries, core, ui, inputs):
    """Produce a shadow selection without dispatching it."""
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
        p.startswith("docs/architecture/") and p.endswith(".md") and plan["outputs"]["desktop_race_only"] == "true"
    )]
    for owner in sorted(opaque.keys() & set(core)):
        reasons.setdefault(owner, "unresolved read or process")
    selected = sorted((reasons.keys() & entries.keys()) - {ui})
    suites = sorted(k[4:] for k in reasons if k.startswith("job:"))
    scope = plan["jobs"]["test_core"]["scope"]
    level, reason = "L0", "Go inputs and their consumers"
    if errors:
        level, reason = "L3", "ownership validation failed"
    elif plan["fallback"] or plan["unmatched"] or plan["event"] != "pull_request":
        level, reason = "L3", plan["fallback"] or "unclassified input or non-PR event"
    elif set(paths) & GLOBAL_ALL_FILES or any(p.endswith(("/go.mod", "/go.sum")) for p in paths):
        level, reason = "L3", "selector, workflow or module changed"
    elif plan["structural"]:
        level, reason = "L2", "deletion, move, type or build constraint changed"
    elif unknown or not selected:
        level = "L1" if scope == "desktop" else "L2"
        reason = "unresolved input or empty core selection"
    if level != "L0":
        selected = list(core)
    return dict(level=level, reason=reason, selected=selected, affected=reasons, unresolved=unknown,
                suites=suites,
                added=sorted(set(selected) - set(core)), excluded=sorted(set(core) - set(selected)))
