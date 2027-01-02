"""Replay the native iPhone floating bar gate from mobile flow evidence."""

import hashlib
import itertools
import json
import sys
from pathlib import Path

from PIL import Image

from ios_gate import scenarios
from ios_gate.laws import Law, Violation, require, unchanged


def controls(boxes, viewport, scale):
    rects = []
    width, height = viewport
    require(len(boxes) == 3, Law.GEOMETRY, "missing tab")
    for box in boxes:
        require(box is not None, Law.GEOMETRY, "missing bounds")
        x, y, w, h = (box[key] for key in ("x", "y", "width", "height"))
        require(w >= 44 and h >= 44 and 0 <= x <= width - w and height - 120 <= y <= height - h,
                Law.GEOMETRY, "unreachable tab")
        rect = tuple(round(value * scale) for value in (x, y, x + w, y + h))
        if rects:
            previous = rects[-1]
            require(rect[1::2] == previous[1::2] and abs(rect[0] - previous[2]) <= 1,
                    Law.GEOMETRY, "tab alignment")
        rects.append(rect)
    return rects


def selection(image, rects, target, scale, theme):
    # The selected glyph uses the native blue tint. Unselected glyphs use neutral ink.
    ink = []
    for left, top, right, bottom in rects:
        x, y = (left + right) // 2, (top + bottom) // 2
        radius = 14 * scale
        glyph = image.crop((x - radius, y - radius, x + radius, y + radius))
        pixels = list(glyph.get_flattened_data())
        ink.append(sum(b - r > 80 and b > g > r for r, g, b in pixels))
        low, high = glyph.convert("L").getextrema()
        require(high - low > 60, Law.CONTINUITY, "missing glyph")
        light = glyph.convert("L").histogram()
        require((sum(light[128:]) > len(pixels) // 2) == (theme == "light"),
                "IOS-THEME", "incorrect bar appearance")
    require([i for i, count in enumerate(ink) if count >= 12 * scale**2] == [target],
            Law.AUTHENTICITY, f"target={target} bluePixels={ink}")
    return ink


def switch_locality(folder, before, box, scale, glass):
    # SwiftUI exposes the entire label row. Only the trailing switch may change.
    right = round((box["x"] + box["width"]) * scale)
    center = round((box["y"] + box["height"] / 2) * scale)
    region = (right - 68 * scale, center - 22 * scale, right + 6 * scale, center + 22 * scale)
    changed = Image.open(folder / "changed.png").convert("RGB")
    restored = Image.open(folder / "restored.png").convert("RGB")
    for image in (changed, restored):
        image.paste(0, (0, 0, image.width, 64 * scale))
    unchanged(before, changed, Law.LOCALITY, folder / "diff-changed.png", glass, region)
    unchanged(before, restored, Law.LOCALITY, folder / "diff-restored.png", glass)
    # Clean setup starts with automatic application off.
    green = [sum(g - max(r, b) > 50 for r, g, b in image.crop(region).get_flattened_data())
             for image in (before, changed)]
    require(green[0] == 0 and green[1] >= 100 * scale**2, Law.AUTHENTICITY, str(green))
    return dict(region=region, greenPixels=green,
                sha256={name: digest(folder / f"{name}.png") for name in ("changed", "restored")})


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def replay(root, theme):
    interaction = root / f"ios-detail-return-{theme}" / "receipt.json"
    require(json.loads(interaction.read_text())["status"] == "PASS", "IOS-COVERAGE", "detail return taps")
    folder = root / f"ios-pixels-{theme}"
    data = json.loads((folder / "bounds.json").read_text())
    viewport = tuple(data["viewport"][key] for key in ("width", "height"))
    width, height = viewport
    frames = data["frames"]
    edges = list(itertools.pairwise(frame["target"] for frame in frames))
    require(sorted(edges) == list(itertools.product(range(3), repeat=2)), "IOS-COVERAGE", str(edges))
    references = {}
    evidence = []
    for index, frame in enumerate(frames):
        path = folder / f"root-{index}.png"
        image = Image.open(path).convert("RGB")
        scale = image.width // width
        require(scale in (2, 3) and image.size == (width * scale, height * scale),
                "IOS-SCALE", str(image.size))
        target = frame["target"]
        rects = controls(frame["boxes"], viewport, scale)
        if index == 0:
            initial = rects
            # The two 62 pt high controls extend 4 pt beyond the tab hit boxes.
            left, top, _, bottom = rects[0]
            inset = 4 * scale
            glass = [
                (left - inset, top - inset, rects[-1][2] + inset, bottom + inset),
                (image.width - 83 * scale, top - inset, image.width - 21 * scale, bottom + inset),
            ] if theme == "dark" else []
        require(rects == initial, Law.GEOMETRY, f"frame={index} bounds={rects}")
        ink = selection(image, rects, target, scale, theme)
        # Exclude the system clock and radio indicators.
        image.paste(0, (0, 0, image.width, 64 * scale))
        if target in references:
            unchanged(references[target], image, Law.IDEMPOTENCY, folder / f"diff-{index}.png", glass)
        else:
            references[target] = image
        evidence.append(dict(target=target, bluePixels=ink, sha256=digest(path)))
    toggle = switch_locality(folder, references[2], data["toggleBox"], scale, glass)
    native = scenarios.verify(root / f"scenes-{theme}", theme, references[2], toggle["region"], glass, scale, initial,
                              lambda image, target: selection(image, initial, target, scale, theme))
    return dict(detailReturn=digest(interaction), bounds=initial, frames=evidence, scale=scale, toggle=toggle, native=native)


if __name__ == "__main__":
    root = Path(sys.argv[1])
    output = root / "pixels.json"
    try:
        seed = json.loads((root / "scenes-seed" / "observations.json").read_text())
        require(seed == {"seeded": True}, "IOS-COVERAGE", "missing image fixture")
        report = {theme: replay(root, theme) for theme in ("light", "dark")}
        inventory = root / "interactions.json"
        require(inventory.is_file() and json.loads(inventory.read_text()).get("actions"),
                "IOS-COVERAGE", "missing source inventory")
        report["interactionInventorySha256"] = digest(inventory)
        require(report["light"]["bounds"] == report["dark"]["bounds"], Law.GEOMETRY, "theme drift")
    except Violation as error:
        if not output.exists():
            output.write_text(json.dumps({"failure": str(error)}))
        raise
    serialized = json.dumps(report, indent=2) + "\n"
    if output.exists():
        require(output.read_text() == serialized, "IOS-EVIDENCE", "measurements or frames changed")
    else:
        output.write_text(serialized)
    print("Verified eight laws in both themes,", len(report["light"]["native"]["routes"]), "routes per theme")
