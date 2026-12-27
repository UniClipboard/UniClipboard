"""Discover tests from the selected Go build and the native Desktop catalogue."""

from dataclasses import replace
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from tempfile import TemporaryDirectory

from pr_changes import ROOT, git, plan_checks, revision
from pr_impact import Graph, PRODUCTION, TEST, effective, proposal, validation, verified_event
from pr_owners import bind

UI = "/app/desktop/internal/desktopui"
RECORDER = "/tools/uipreview/cmd/recorder"


def packages(root=ROOT):
    fields = "ImportPath,Name,Dir,Incomplete,Imports,TestImports,XTestImports,TestGoFiles,XTestGoFiles"
    fields += "," + ",".join(PRODUCTION + TEST[2:])
    raw = subprocess.check_output(["go", "list", "-race", "-mod=readonly", "-json=" + fields, "./..."],
                                  cwd=root, text=True, timeout=180)
    decoder = json.JSONDecoder()
    index = 0
    inventory = {}
    while index < len(raw):
        entry, index = decoder.raw_decode(raw, index)
        while index < len(raw) and raw[index].isspace():
            index += 1
        name = entry["ImportPath"]
        if entry.get("Incomplete") or name in inventory:
            raise ValueError(f"incomplete or duplicate package {name}")
        entry["dir"] = Path(entry.pop("Dir")).relative_to(root).as_posix()
        inventory[name] = entry
    if not inventory:
        raise ValueError("empty Go inventory")
    return inventory


def discover(entries):
    files = {p: [(Path(entry["dir"]) / f).as_posix() for key in ("TestGoFiles", "XTestGoFiles")
                 for f in entry.get(key, [])] for p, entry in entries.items()}
    host = {k: v for k, v in os.environ.items() if k not in {"GOOS", "GOARCH", "CGO_ENABLED"}}
    data = json.loads(subprocess.check_output(["go", "run", "./tools/ci/testinventory"],
                                              env=host, input=json.dumps(files), text=True))
    names = data["names"]
    if set(names) != set(entries) or any(len(v) != len(set(v)) for v in names.values()):
        raise ValueError("invalid Go test inventory")
    return names, data["inputs"] or []


def old_scope(entries, ui, scope):
    root = sorted(set(entries) - {ui})
    if scope == "off":
        return []
    if scope == "root":
        return root
    prefix = ui.removesuffix(UI) + "/app/desktop"
    desktop = {p for p in entries if p == prefix or p.startswith(prefix + "/")}
    recorder = ui.removesuffix(UI) + RECORDER
    if recorder not in entries or len(desktop) < 2 or scope != "desktop":
        raise ValueError("incomplete Desktop selection")
    if any(dep in desktop for p in entries.keys() - desktop
           for key in ("Imports", "TestImports", "XTestImports") for dep in entries[p].get(key, [])):
        return root
    return sorted((desktop - {ui}) | {recorder})


def target():
    return json.loads(subprocess.check_output(["go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED",
                                               "GOVERSION", "GOFLAGS"], text=True))


def comparison(plan, entries, core, ui, inputs):
    # A selector edit itself requires broad execution. Replay representative changes
    # against the exact same checkout to exercise a strict subset as well.
    paths = ["app/desktop/internal/i18n/locales.json", "app/desktop/internal/desktopui/view.go",
             "app/mac/Sources/SettingsSchema/Resources/validation-cases.json",
             "plugins/examples/linkpreview/main.go", "tools/uipreview/cmd/recorder/contract_test.go"]
    sample = dict(plan, event="pull_request", paths=paths, unmatched=None, structural=[], fallback="")
    proposed = proposal(sample, entries, core, ui, inputs)
    selected = proposed["selected"]
    consumers = {entries[p]["dir"] for p in selected}
    required = {"tools/uipreview/cmd/recorder", "plugin/settings", "engine", "app/desktop/build"}
    if (proposed["level"] != "L0" or not required <= consumers or not set(selected) < set(core)
            or "desktop-e2e" not in proposed["suites"] or ui not in proposed["affected"]):
        raise ValueError("comparison does not exercise the expected runtime and build consumers")
    plan["comparison"] = dict(proposed, paths=paths)
    return selected


def desktop_move(plan, diff, entries, ui, token):
    """Keep the whole Desktop suite only for a proven in-boundary source rename."""
    if (not verified_event(plan) or not diff.structural or diff.base != diff.merge_base
            or plan["proposal"]["separate"]):
        return False
    try:
        if revision(diff.head + "^{tree}") != diff.tree:
            return False
        # Only a regular Go rename and in-place edits. Reject constraints, type
        # changes and unmatched additions or deletions, even inside Desktop.
        fields = iter(git("diff", "--raw", "-z", "--find-renames", "--no-ext-diff", "--no-textconv",
                          diff.base, diff.candidate, "--").decode().split("\0")[:-1])
        before, after, moved = [], [], []
        for record in fields:
            old_mode, mode, _, _, code = record[1:].split()
            if old_mode != "100644" or mode != old_mode:
                return False
            old = next(fields)
            if code == "M" and not old.startswith("app/desktop/"):
                continue  # Already proven in-place architecture text.
            if code.startswith("R"):
                new = next(fields)
                moved.append(old)
            elif code == "M":
                new = old
            else:
                return False
            if (any(not p.startswith("app/desktop/") or not p.endswith(".go") for p in (old, new))
                    or old.endswith("_test.go") != new.endswith("_test.go")):
                return False
            before.append(old)
            after.append(new)
        if (sorted(moved) != list(diff.structural) or
                git("diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--name-only",
                    '-G^([[:space:]]*//[[:space:]]*(go:(build|embed)|[+]build)|import "C")',
                    diff.base, diff.candidate, "--", "*.go")):
            return False
        jobs = plan["jobs"]

        def confined(root, inventory, paths):
            graph = Graph(inventory)
            if not set(paths) <= graph.files.keys():
                return False
            bind(graph, inventory, jobs, root)
            scope = old_scope(inventory, ui, "desktop")
            if len(scope) == len(inventory) - 1:
                return False
            covered = set(scope) | {"job:" + k for k, j in jobs.items() if j["scope"] != "off"}
            if jobs["desktop_ui_race"]["scope"] != "off":
                covered.add(ui)
            return graph.affected(paths).keys() <= covered

        if not confined(ROOT, entries, after):
            return False
        with TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            subprocess.run(["git", "clone", "--quiet", "--local", "--shared", "--no-checkout", ROOT, root],
                           check=True, timeout=30)
            subprocess.run(["git", "checkout", "--quiet", "--detach", diff.base], cwd=root, check=True, timeout=60)
            if not confined(root, packages(root), before):
                return False
        return validation(token) == "verified"
    except (OSError, ValueError, TypeError, StopIteration, subprocess.SubprocessError):
        return False


def inventory(plan, args, diff, token):
    entries = packages()
    names, inputs = discover(entries)
    ui, = (p for p in entries if p.endswith(UI))
    jobs = plan["jobs"]
    core = old_scope(entries, ui, jobs["test_core"]["scope"])
    plan["proposal"] = proposal(plan, entries, core, ui, inputs)
    for path in plan["paths"]:
        if path.endswith(".go") and not path.endswith("_test.go") and (ROOT / path).is_file():
            for index, line in enumerate((ROOT / path).read_text(errors="replace").splitlines(), 1):
                if re.match(r"^func (Test|Fuzz)[A-Z_]\w*\s*\([^)]*\*testing\.[TF]\s*\)", line):
                    plan["ownership_errors"].append(f"{path}:{index} use a _test.go file for this test")
    candidate = plan["proposal"]
    if plan["ownership_errors"]:
        candidate.update(level="L3", reason="ownership validation failed")
    # A Desktop-only bench job does not run the service checks. Those
    # checks also run during preflight, before the integration suites.
    suites = set() if args.preflight else set(candidate["separate"])
    if "bench_memory" in candidate["suites"] and plan["outputs"]["unicd_memory"] != "true":
        suites.add("bench_memory")
    if candidate["level"] == "L3" and not plan["fallback"]:
        broad = plan_checks(args, replace(diff, fallback=candidate["reason"], desktop_only=False))
        if not plan["ownership_errors"] and plan["outputs"]["compare"] == "true":
            for name in ("compare", "audit", "controls"):
                broad["jobs"][name] = jobs[name]
                if name in plan["outputs"]:
                    broad["outputs"][name] = plan["outputs"][name]
        plan.update(jobs=broad["jobs"], outputs=broad["outputs"], fallback=candidate["reason"])
    elif suites:
        expanded = plan_checks(args, diff, suites)
        plan.update(jobs=expanded["jobs"], outputs=expanded["outputs"])
        candidate["separate"] = [s for s in candidate["separate"] if plan["jobs"][s]["scope"] == "off"]
    if jobs["test_core"]["scope"] != plan["jobs"]["test_core"]["scope"]:
        core = old_scope(entries, ui, plan["jobs"]["test_core"]["scope"])
    jobs = plan["jobs"]
    plan["target"] = target()
    if (candidate["level"] == "L2" and jobs["test_core"]["scope"] == "desktop"
            and desktop_move(plan, diff, entries, ui, token)):
        candidate.update(level="L1", reason="verified Desktop source move")
    if candidate["level"] == "L2" and jobs["test_core"]["scope"] == "desktop":
        jobs["test_core"].update(scope="root", reason=candidate["reason"])
        plan["outputs"]["desktop_race_only"] = "false"
        core = old_scope(entries, ui, "root")
    plan["baseline"] = core
    core = effective(plan, core, token)
    expected = {}
    if core:
        expected["core"] = {p: names[p] for p in core}
    if jobs["audit"]["scope"] == "run":
        expected["audit"] = {p: names[p] for p in entries if p != ui}
    if jobs["compare"]["scope"] == "run":
        selected = comparison(plan, entries, core, ui, inputs)
        expected["compare"] = {p: names[p] for p in selected}
    # Both window entries own scenes. Keep the nested package in ordinary
    # Go discovery and run its scenes in each dedicated design shard too.
    design = {p: [t for t in names[p] if t.startswith("TestDesignSpec")]
              for p in (ui, ui + "/panel")}
    if jobs["desktop_ui_race"]["scope"] == "run":
        ordinary = set(names[ui]) - set(design[ui])
        first = {t for t in ordinary if re.match(r"Test[A-H]", t)}
        expected["ui-A-H"] = {ui: sorted(first)}
        expected["ui-remaining"] = {ui: sorted(ordinary - first)}
    matrix = jobs["desktop_designspec"]["scope"]
    if matrix in ("full", "smoke"):
        law = "TestDesignSpecLaws"
        import pr_design
        separate = {"interactions": pr_design.TEST, "hover": "TestDesignSpecHoverSweep"}
        popup = "TestDesignSpecPopupStability"
        for package, tests in design.items():
            if not {law, *separate.values()} <= set(tests) or (package == ui and popup not in tests):
                raise ValueError(f"incomplete design inventory for {package}")
        if matrix == "full":
            plan["design_cases"] = pr_design.expected()
            for key in pr_design.CONTRAST:
                expected["design-" + key] = {p: [pr_design.TEST] for p in design}
            for theme in ("light", "dark"):
                expected[f"design-laws-{theme}"] = {p: [law] for p in design}
            for shard, test in separate.items():
                expected[f"design-{shard}"] = {p: [test] for p in design}
            expected["design-popup"] = {ui: [popup]}
            dedicated = {popup, law, *separate.values()}
            expected["design-other"] = {p: [t for t in tests if t not in dedicated] for p, tests in design.items()}
        else:
            expected["design-smoke"] = design

    sys.path.insert(0, str(ROOT))
    from app.desktop.e2e import run as desktop
    cases = desktop.cases()
    if jobs["desktop-e2e"]["scope"] == "run":
        extra = desktop.parse_case_list(plan["outputs"]["desktop_e2e_extra_cases"])
        selected = desktop.filter_eligible(cases, "smoke", extra)
        count = jobs["desktop-e2e"]["shards"]
        assigned = []
        for index in range(1, count + 1):
            cases_in_shard = desktop.select_shard(selected, index, count, suite="smoke")
            if not cases_in_shard:
                raise ValueError("empty smoke shard")
            expected[f"smoke-{index}"] = cases_in_shard
            assigned.extend(cases_in_shard)
        if sorted(assigned) != sorted(s["id"] for s in selected):
            raise ValueError("case missing from smoke shards")
    plan.update(expected=expected, inventory=names, desktop_cases=[s["id"] for s in cases])
    print(f"Discovered {len(entries)} packages, {sum(map(len, names.values()))} Go tests, "
          f"{len(cases)} Desktop cases for {len(expected)} selected shards")
