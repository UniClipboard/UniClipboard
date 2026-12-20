"""Discover tests from the selected Go build and the native Desktop catalogue."""

import json
from pathlib import Path
import re
import subprocess
import sys

from pr_changes import ROOT
from pr_impact import PRODUCTION, TEST, proposal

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
    names = json.loads(subprocess.check_output(["go", "run", "./tools/ci/testinventory"],
                                              input=json.dumps(files), text=True))
    if set(names) != set(entries) or any(len(v) != len(set(v)) for v in names.values()):
        raise ValueError("invalid Go test inventory")
    return names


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


def inventory(plan):
    entries = packages()
    names = discover(entries)
    ui, = (p for p in entries if p.endswith(UI))
    jobs = plan["jobs"]
    core = old_scope(entries, ui, jobs["test_core"]["scope"])
    plan["proposal"] = proposal(plan, entries, core, ui)
    expected = {}
    if core:
        expected["core"] = {p: names[p] for p in core}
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
    plan.update(expected=expected, inventory=names, desktop_cases=[s["id"] for s in cases],
                target=json.loads(subprocess.check_output(["go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED",
                                               "GOVERSION"], text=True)))
    print(f"Discovered {len(entries)} packages, {sum(map(len, names.values()))} Go tests, "
          f"{len(cases)} Desktop cases for {len(expected)} selected shards")
