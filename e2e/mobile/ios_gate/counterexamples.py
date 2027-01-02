"""Paired controls and single-fault mutations of rendered scenario evidence."""

import copy
from pathlib import Path

from PIL import Image

from . import transitions
from .laws import Law, Violation, authentic, local_action, require, motion, stable, unchanged


def verify(report, folder, frame, allowed, controls, check_selection, scale):
    sample = report["records"][0]["samples"][0]
    move = report["moves"][0]

    # Never count a different failure as proof of sensitivity.
    def inject(fault):
        if fault == "form-disabled":
            actions = {item["action"]: item for item in report["interactions"]}
            name = "settings-externalAccess-enabled"
            original = Image.open(folder / f"{name}-before.png").convert("RGB")
            damaged = Image.open(folder / f"{name}-change-pending.png").convert("RGB")
            other = tuple(actions["settings-externalAccess-read"]["bounds"])
            damaged.paste(damaged.crop(other).point(lambda value: (value + 255) // 2), other)
            return local_action(original, damaged, actions[name]["bounds"], scale, [], None)
        if fault in ("guessed-action", "black-frame", "stuck", "cut"):
            key = {"stuck": "phone-detail-close", "cut": "detail-words-open"}.get(fault, "settings-diagnostics-open")
            points = copy.deepcopy(report["traces"][key])
            strip = Image.open(folder / f"{key}.png").convert("RGB")
            if fault == "guessed-action":
                pending = next(p for p in points if "capture-loading" in p["capture"])
                pending["capture"] = ["capture-start"]
            elif fault == "stuck":
                points[-1]["rect"] = points[0]["rect"]
            elif fault == "cut":
                for point in points:
                    if "rect" in point:
                        point["rect"] = points[-1]["rect"]
            else:
                i = len(points) // 2
                x, y = i % 8 * 96, i // 8 * 208
                strip.paste(0, (x, y, x + 96, y + 208))
            return transitions.check_strip(key, points, strip)
        if fault == "glyph":
            damaged = frame.copy()
            damaged.paste(0, controls[0])
            return check_selection(damaged, 2)
        if fault == "wrong-tab":
            return check_selection(frame, 1)
        if fault in ("wrong", "unknown"):
            return authentic(None if fault == "unknown" else True, False)
        if fault in ("gap", "jump"):
            damaged = copy.deepcopy(move)
            points = damaged["samples"]
            if fault == "gap":
                points[1:-1] = []
            else:
                for point in points[1:]:
                    point[1] = points[-1][1]
            return motion(damaged)
        if fault in ("black", "leak", "dim", "repaint"):
            damaged = frame.copy()
            if fault == "black":
                damaged.paste(0, (0, 0, frame.width, frame.height))
            elif fault == "dim":
                damaged = frame.point(lambda v: v // 2)
            else:
                point = (frame.width // 2, frame.height // 2)
                r, g, b = frame.getpixel(point)
                damaged.putpixel(point, (r ^ 2, g, b))
            if fault == "dim":
                return unchanged(frame, damaged, Law.REFRESH, None, [])
            if fault == "repaint":
                return unchanged(frame, damaged, Law.IDEMPOTENCY, None, [])
            return unchanged(frame, damaged, Law.LOCALITY, None, [], allowed)

        damaged = copy.deepcopy(sample)
        regions = damaged["regions"]
        if fault in ("drop", "placeholder"):
            role = "image" if fault == "placeholder" else "card"
            regions.remove(next(region for region in regions if region["role"] == role))
        elif fault == "disable":
            regions[0]["enabled"] = not regions[0]["enabled"]
        elif fault == "move":
            next(r for r in regions if r["role"] == "action")["bounds"][0] += 1
        elif fault == "recreate":
            next(r for r in regions if r["role"] == "navigation")["token"] = -1
        elif fault == "detach":
            damaged["subscriptions"] += 1
        elif fault == "read":
            damaged["reads"] += 1
        else:
            raise ValueError("Unknown mutation")
        stable(sample, damaged, repeated=fault == "read")

    check_selection(frame, 2)
    stable(sample, sample, repeated=True)
    motion(move)
    authentic(None, None)
    authentic(True, True)
    unchanged(frame, frame, Law.LOCALITY, None, [], allowed)
    results = {}
    for line in Path(__file__).with_suffix(".tsv").read_text().splitlines():
        if line.startswith("#"):
            continue
        key, name, fault, symptom = line.split("\t")
        require(key not in results and symptom, "IOS-COVERAGE", key)
        try:
            inject(fault)
        except Violation as error:
            require(error.law == Law(name), "IOS-SENSITIVITY", f"{key} caught by {error.law}")
            results[key] = name
        else:
            raise Violation("IOS-SENSITIVITY", f"accepted {key}")
    require(set(results.values()) == set(Law), "IOS-COVERAGE", "missing law")
    return results
