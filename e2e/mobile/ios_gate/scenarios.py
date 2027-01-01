"""Bind the SwiftUI and Engine observations to role-based checks."""

import hashlib
import json
import itertools

from PIL import Image, ImageChops

from . import counterexamples, transitions
from .coverage import PARENTS
from .laws import Law, authentic, motion, require, stable, unchanged


ROOTS = {
    "Clipboard": {"list", "card", "image"},
    "Devices": {"status"},
    "Preferences": {"toggle"},
}


def refresh_pixels(folder, route, samples, glass, scale):
    before = Image.open(folder / f"{route}-before.png").convert("RGB")
    low, high = before.convert("L").getextrema()
    require(high - low > 60, Law.CONTINUITY, f"{route} blank")
    protected = list(glass) if route in ROOTS else []
    if glass and route.startswith("settings-"):
        # The system back button occupies the leading 44 pt of the navigation bar.
        top = next(r["bounds"][1] for r in samples[0]["regions"] if r["name"] == "shell")
        protected.append((16 * scale, top, 60 * scale, top + 44 * scale))
    clocks = {}
    for sample in samples:
        for item in sample["regions"]:
            if item["role"] == "clock":
                clocks.setdefault(item["name"], []).append(item["bounds"])
            if glass and item["role"] == "action" and sample is samples[0]:
                protected.append(tuple(item["bounds"]))
    masks = []
    for bounds in clocks.values():
        x, y, right, bottom = zip(*bounds)
        allowed = min(x), min(y), max(right), max(bottom)
        require(allowed[2] - allowed[0] < before.width // 3 and allowed[3] - allowed[1] < before.height // 20,
                Law.LOCALITY, "oversized clock")
        # A wider workspace can place a complete card outside the phone window.
        left, top, right, bottom = allowed
        visible = max(0, left), max(0, top), min(before.width, right), min(before.height, bottom)
        if visible[0] < visible[2] and visible[1] < visible[3]:
            masks.append(visible)
    for phase in ("inflight", "pending", "after"):
        image = Image.open(folder / f"{route}-{phase}.png").convert("RGB")
        for box in masks:
            image.paste(before.crop(box), box)
        unchanged(before, image, Law.REFRESH, folder / f"diff-{route}-{phase}.png", protected)
    if route in PARENTS:
        target = next(r for r in samples[0]["regions"] if r["name"] == route)
        x, y, right, bottom = target["bounds"]
        box = max(x, 0), max(y, 0), min(right, before.width), min(bottom, before.height)
        require(box[2] > box[0] and box[3] > box[1], Law.GEOMETRY, f"{route} off screen")
        low, high = before.crop(box).convert("L").getextrema()
        require(high - low > 60, Law.CONTINUITY, f"{route} blank destination")
        for phase in ("entry", "exit"):
            parent = Image.open(folder / f"{route}-{phase}.png").convert("RGB")
            low, high = parent.convert("L").getextrema()
            require(parent.size == before.size and high - low > 60, Law.CONTINUITY, f"{route} blank {phase}")
            diff = ImageChops.difference(before.crop(box), parent.crop(box))
            require(max(c[1] for c in diff.getextrema()) > 60, Law.CONTINUITY, f"{route} unchanged {phase}")


def check_visit(record):
    route = record["route"]
    parent = PARENTS[route]
    for phase in ("entry", "exit"):
        names = [r["name"] for r in record[phase]["regions"]]
        require(names.count(parent) == 1 and route not in names, "IOS-COVERAGE", f"{route} {phase} {parent}")
    regions = {r["name"]: r for r in record["samples"][0]["regions"]}
    require(route in regions and regions[route]["role"] == "page", "IOS-COVERAGE", f"{route} destination")
    if route in ("device-review", "nearby-review"):
        require("approve" in regions, "IOS-COVERAGE", route)
        authentic(False, regions["approve"]["enabled"])
    if route in ("history-words", "detail-words"):
        require({"word-0", "word-1"} <= regions.keys(), "IOS-COVERAGE", f"{route} text missing")
    if route in ("history-send", "detail-send", "incoming"):
        require("send-refresh" in regions, "IOS-COVERAGE", f"{route} send control missing")
    if route == "image-detail":
        require("preview" in regions, "IOS-COVERAGE", "image not loaded")


def verify(folder, theme, frame, allowed, glass, scale, controls, check_selection):
    path = folder / "observations.json"
    report = json.loads(path.read_text())
    require(report.get("theme") == theme, "IOS-COVERAGE", f"{theme} scene runner incomplete")
    roots = report["roots"]
    require(roots == list(ROOTS) and report["routes"], "IOS-COVERAGE", "unregistered root or no settings")
    routes = roots + ["settings-" + route for route in report["routes"]]
    direct = [r["route"] for r in report["records"][len(routes):]]
    require(sorted(direct) == sorted(PARENTS), "IOS-COVERAGE", "incomplete direct presentations")
    routes.extend(direct)
    require(len(set(routes)) == len(routes) and routes == [r["route"] for r in report["records"]],
            "IOS-COVERAGE", "missing, duplicated or reordered scenes")
    counts = transitions.verify(folder, report, routes, roots)
    switches = report["switches"]
    require(set(switches) == set(report["expected"]) and switches, "IOS-COVERAGE", "unbound switch")
    for name, expected in report["expected"].items():
        require(switches[name], "IOS-COVERAGE", "no first appearance")
        for shown in switches[name]:
            authentic(expected, shown)

    coverage = {}
    navigation = None
    for record in report["records"]:
        route = record["route"]
        samples = record["samples"]
        root = route in roots
        require(len(samples) == 11 + root, "IOS-COVERAGE", f"{route} incomplete refresh sequence")
        baseline = samples[0]
        regions = baseline["regions"]
        roles = {item["role"] for item in regions}
        if root:
            require(ROOTS[route] | {"navigation", "action"} <= roles, "IOS-COVERAGE", route)
            token = next(item["token"] for item in regions if item["role"] == "navigation")
            if navigation is None:
                navigation = token
            require(navigation == token, Law.IDENTITY, "navigation replaced between pages")
        else:
            require(any(item["name"] == route for item in regions), "IOS-COVERAGE", route)
        inflight = record["inflight"]
        require(baseline["reads"] < inflight["reads"] <= samples[1]["reads"],
                "IOS-COVERAGE", f"{route} missing in-flight read")
        stable(baseline, inflight)
        for index, sample in enumerate(samples[1:11], 1):
            require(sample["reads"] >= baseline["reads"] + index, "IOS-COVERAGE", "missing engine read")
            stable(baseline, sample)
        if root:
            stable(samples[-2], samples[-1], repeated=True)
        if route in PARENTS:
            check_visit(record)
        refresh_pixels(folder, route, [baseline, inflight, *samples[1:]], glass, scale)
        coverage[route] = sorted(roles)

    moves = report["moves"]
    edges = [(m["from"], m["to"]) for m in moves if m["turn"] == -1]
    require(sorted(edges) == list(itertools.permutations(range(len(roots)), 2))
            and len(moves) == len(edges) + 1 and moves[-1]["turn"] >= 0,
            "IOS-COVERAGE", "missing full or interrupted navigation")
    for move in moves:
        motion(move)
    rejected = counterexamples.verify(report, folder, frame, allowed, controls, check_selection)
    frames = {f.name: hashlib.sha256(f.read_bytes()).hexdigest()
              for f in sorted(folder.glob("*.png")) if not f.name.startswith("diff-")}
    return dict(routes=coverage, transitions=counts, frames=frames, rejected=rejected, samples=[len(m["samples"]) for m in moves],
                observations=hashlib.sha256(path.read_bytes()).hexdigest())
