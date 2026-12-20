"""Discover tests from the selected Go build and the native Desktop catalogue."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

from pr_changes import ROOT, Diff, plan_checks
from pr_impact import PRODUCTION, TEST, effective, proposal

UI = "/app/desktop/internal/desktopui"
RECORDER = "/tools/uipreview/cmd/recorder"


def packages():
    fields = "ImportPath,Name,Dir,Incomplete,Imports,TestImports,XTestImports,TestGoFiles,XTestGoFiles"
    fields += "," + ",".join(PRODUCTION + TEST[2:])
    raw = subprocess.check_output(["go", "list", "-race", "-mod=readonly", "-json=" + fields, "./..."], text=True)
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
        entry["dir"] = Path(entry.pop("Dir")).relative_to(ROOT).as_posix()
        inventory[name] = entry
    if not inventory:
        raise ValueError("empty Go inventory")
    return inventory


def discover(entries):
    files = {p: [str(Path(entry["dir"]) / f) for key in ("TestGoFiles", "XTestGoFiles")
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


def broaden(plan, reason):
    """Preserve both original identities and all the existing event restrictions."""
    args = argparse.Namespace(pull_request=plan["event"] == "pull_request",
                              merge_group=plan["event"] == "merge_group",
                              preflight=plan["outputs"]["preflight"] == "true",
                              plan=None, all=True, changed_files=plan["reported"])
    diff = Diff(paths=plan["paths"], base=plan["base"], candidate=plan["candidate"], fallback=reason)
    broad = plan_checks(args, diff)
    broad["jobs"]["audit"] = plan["jobs"]["audit"]
    for key in ("jobs", "outputs", "fallback"):
        plan[key] = broad[key]


def target():
    return json.loads(subprocess.check_output(["go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED",
                                               "GOVERSION", "GOFLAGS"], text=True))


def comparison(plan, entries, core, ui, inputs):
    # A selector edit itself requires broad execution. Replay representative changes
    # against the exact same checkout to exercise a strict subset as well.
    paths = ["app/desktop/internal/i18n/locales.json", "app/desktop/internal/desktopui/view.go",
             "app/mac/Sources/SettingsSchema/Resources/validation-cases.json",
             "plugins/examples/linkpreview/main.go", "tools/uipreview/cmd/recorder/contract_test.go"]
    sample = dict(plan, paths=paths, unmatched=None, structural=[], fallback="")
    proposed = proposal(sample, entries, core, ui, inputs)
    selected = proposed["selected"]
    consumers = {entries[p]["dir"] for p in selected}
    required = {"tools/uipreview/cmd/recorder", "plugin/settings", "engine", "app/desktop/build"}
    if (proposed["level"] != "L0" or not required <= consumers or not set(selected) < set(core)
            or "desktop-e2e" not in proposed["suites"] or ui not in proposed["affected"]):
        raise ValueError("comparison does not exercise the expected runtime and build consumers")
    plan["comparison"] = dict(proposed, paths=paths)
    return selected


def inventory(plan):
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
    if candidate["level"] == "L3" and (plan["ownership_errors"] or
            (not plan["fallback"] and jobs["test_core"]["scope"] != "root")):
        broaden(plan, candidate["reason"])
        jobs = plan["jobs"]
        core = old_scope(entries, ui, jobs["test_core"]["scope"])
    if candidate["level"] == "L2" and jobs["test_core"]["scope"] == "desktop":
        jobs["test_core"].update(scope="root", reason=candidate["reason"])
        plan["outputs"]["desktop_race_only"] = "false"
        core = old_scope(entries, ui, "root")
    plan.update(baseline=core, target=target())
    core = effective(plan, core)
    expected = {}
    if core:
        expected["core"] = {p: names[p] for p in core}
    if jobs["audit"]["scope"] == "run":
        expected["audit"] = {p: names[p] for p in entries if p != ui}
    if jobs["compare"]["scope"] == "run":
        selected = comparison(plan, entries, core, ui, inputs)
        expected["compare"] = {p: names[p] for p in selected}
    design = [t for t in names[ui] if t.startswith("TestDesignSpec")]
    if jobs["desktop_ui_race"]["scope"] == "run":
        ordinary = set(names[ui]) - set(design)
        first = {t for t in ordinary if re.match(r"Test[A-H]", t)}
        expected["ui-A-H"] = {ui: sorted(first)}
        expected["ui-remaining"] = {ui: sorted(ordinary - first)}
    matrix = jobs["desktop_designspec"]["scope"]
    if matrix == "full":
        law = "TestDesignSpecLaws"
        if law not in design:
            raise ValueError("no design law test")
        for theme in ("light", "dark"):
            expected[f"design-laws-{theme}"] = {ui: [law]}
        expected["design-other"] = {ui: [t for t in design if t != law]}
    elif matrix == "smoke":
        expected["design-smoke"] = {ui: design}

    sys.path.insert(0, str(ROOT))
    from app.desktop.e2e import run as desktop
    cases = desktop.cases()
    if jobs["desktop-e2e"]["scope"] == "run":
        extra = desktop.parse_case_list(plan["outputs"]["desktop_e2e_extra_cases"])
        selected = desktop.filter_eligible(cases, "smoke", extra)
        for index in (1, 2):
            expected[f"smoke-{index}"] = desktop.select_shard(selected, index, 2)
        both = expected["smoke-1"] + expected["smoke-2"]
        if sorted(both) != sorted(s["id"] for s in selected):
            raise ValueError("case missing from smoke shards")
    plan.update(expected=expected, inventory=names, desktop_cases=[s["id"] for s in cases])
    print(f"Discovered {len(entries)} packages, {sum(map(len, names.values()))} Go tests, "
          f"{len(cases)} Desktop cases for {len(expected)} selected shards")
