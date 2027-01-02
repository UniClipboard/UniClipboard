"""Bind the SwiftUI and Engine observations to role-based checks."""

import hashlib
import json
import itertools

from PIL import Image, ImageChops

from . import counterexamples, transitions
from .coverage import PARENTS
from .laws import Law, authentic, local_action, motion, require, stable, unchanged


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


def button_pixels(folder, report, scale):
    states = report.get("buttonStates", {})
    require(set(states) == {"quota", "report"}, "IOS-COVERAGE", "missing pending button fixtures")
    for name, samples in states.items():
        require(len(samples) == 3, "IOS-COVERAGE", name)
        before, pending, restored = (Image.open(folder / f"{name}-{phase}.png").convert("RGB")
                                     for phase in ("before", "pending", "restored"))
        wait = Image.open(folder / f"{name}-wait.png").convert("RGB")
        center = (before.width // 4, before.height * 2 // 5, before.width * 3 // 4, before.height * 3 // 5)
        overlay = ImageChops.difference(wait.crop(center), pending.crop(center))
        require(max(high for _, high in overlay.getextrema()) > 60, Law.AUTHENTICITY, f"{name} missing wait alert")

        def region(sample, key):
            matches = [item for item in sample["regions"] if item["name"] == key]
            require(len(matches) == 1, "IOS-COVERAGE", key)
            return matches[0]

        items = [region(sample, name + "-action") for sample in samples]
        require([item["enabled"] for item in items] == [True, False, True], Law.AUTHENTICITY, name)
        boxes = [item["bounds"] for item in items]
        left, top, right, bottom = zip(*boxes)
        box = min(left), min(top), max(right), max(bottom)
        require(max(bottom) - min(top) <= 52 * scale and max(top) == min(top), Law.GEOMETRY, name)
        require(ImageChops.difference(before.crop(box), pending.crop(box)).getbbox(), Law.AUTHENTICITY, name)
        glass = []
        if name == "report":
            x, y, end, base = region(samples[1], "report-progress")["bounds"]
            require(0 <= x < end <= before.width and 0 <= y < base < min(top)
                    and max(end - x, base - y) <= 44 * scale, Law.GEOMETRY, "progress")
            # The 20 pt spinner sits in a native 44 pt toolbar button.
            # Include its glass border and downward shadow, never the whole bar.
            cx, cy = (x + end) // 2, (y + base) // 2
            progress = (cx - 24 * scale, cy - 24 * scale, cx + 24 * scale, cy + 31 * scale)
            require(progress[0] > before.width * 3 // 4 and progress[3] < min(top)
                    and cy < 160 * scale, Law.LOCALITY, "progress outside toolbar")
            pending.paste(before.crop(progress), progress)
            if report["theme"] == "dark":
                # Cancel shares the spinner's vertical center on the leading side.
                glass.append((16 * scale, cy - 22 * scale, 80 * scale, cy + 22 * scale))
        unchanged(before, pending, Law.LOCALITY, folder / f"diff-{name}-pending.png", glass, box)
        unchanged(before, restored, Law.LOCALITY, folder / f"diff-{name}-restored.png", glass)


def checked(image, bounds, scale):
    return sum(g - max(r, b) > 50 for r, g, b in image.crop(bounds).get_flattened_data()) >= 100 * scale**2


def paired_edits(folder, observed, scale, glass):
    controls = {item["action"]: item for item in observed}
    for route, keys in [("settings-externalAccess", ("read", "write")), ("settings-keyboard", ("sound", "haptic"))]:
        before, changed, restored = (Image.open(folder / f"{route}-pair-{phase}.png").convert("RGB")
                                     for phase in ("before", "changed", "restored"))
        for key in keys:
            control = controls[route + "-" + key]
            bounds = tuple(control["bounds"])
            require(checked(before, bounds, scale) == control["original"] != checked(changed, bounds, scale),
                    Law.AUTHENTICITY, route + "-" + key)
            # Each box has already passed the single-control geometry check.
            x, y, end, base = bounds
            box = (x - 4 * scale, y - 5 * scale, end + 4 * scale, base + 5 * scale)
            changed.paste(before.crop(box), box)
        unchanged(before, changed, Law.LOCALITY, folder / f"diff-{route}-pair-changed.png", glass)
        unchanged(before, restored, Law.LOCALITY, folder / f"diff-{route}-pair-restored.png", glass)


def interaction_pixels(folder, report, scale, glass):
    expected = {"settings-externalAccess-" + key for key in ("enabled", "read", "write")}
    expected.update("settings-keyboard-" + key for key in ("auto", "sound", "haptic"))
    expected.update("settings-sync-" + key for key in ("enabled", "on-restore", "files", "introductions"))
    expected.update("settings-history-" + key for key in ("cleanup", "starred", "pinned"))
    expected.update("settings-developer-" + key for key in ("p2p", "cloud", "lan"))
    observed = report.get("interactions", [])
    require(sorted(item["action"] for item in observed) == sorted(expected),
            "IOS-COVERAGE", "missing or duplicate control interaction")
    for item in observed:
        name = item["action"]
        bounds = tuple(item["bounds"])
        before = Image.open(folder / f"{name}-before.png").convert("RGB")
        require(checked(before, bounds, scale) == item["original"], Law.AUTHENTICITY, name)
        for phase in ("change-pending", "change", "restore-pending", "restore"):
            image = Image.open(folder / f"{name}-{phase}.png").convert("RGB")
            diff = folder / f"diff-{name}-{phase}.png"
            if phase == "restore":
                unchanged(before, image, Law.LOCALITY, diff, glass)
            else:
                dependent = item["status"] if name == "settings-externalAccess-enabled" and phase != "change-pending" else None
                local_action(before, image, bounds, scale, glass, diff, dependent)
            if phase in ("change", "restore"):
                require(checked(image, bounds, scale) == (item["original"] == (phase == "restore")), Law.AUTHENTICITY, name)
    paired_edits(folder, observed, scale, glass)
    original = Image.open(folder / "settings-externalAccess-pair-before.png").convert("RGB")
    restored = Image.open(folder / "port-restored.png").convert("RGB")
    unchanged(original, restored, Law.LOCALITY, folder / "diff-port-restored.png", glass)
    error = Image.open(folder / "permission-error.png").convert("RGB")
    recovered = Image.open(folder / "permission-restored.png").convert("RGB")
    center = (error.width // 4, error.height * 2 // 5, error.width * 3 // 4, error.height * 3 // 5)
    overlay = ImageChops.difference(error.crop(center), original.crop(center))
    require(max(high for _, high in overlay.getextrema()) > 60, Law.AUTHENTICITY, "permission error missing")
    unchanged(original, recovered, Law.LOCALITY, folder / "diff-permission-restored.png", glass)
    return sorted(expected)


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
    button_pixels(folder, report, scale)
    actions = interaction_pixels(folder, report, scale, glass)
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
    rejected = counterexamples.verify(report, folder, frame, allowed, controls, check_selection, scale)
    frames = {f.name: hashlib.sha256(f.read_bytes()).hexdigest()
              for f in sorted(folder.glob("*.png")) if not f.name.startswith("diff-")}
    return dict(interactions=actions, routes=coverage, transitions=counts, frames=frames, rejected=rejected, samples=[len(m["samples"]) for m in moves],
                observations=hashlib.sha256(path.read_bytes()).hexdigest())
