"""Display refresh samples, first appearance and delayed Engine responses."""

from itertools import pairwise

from PIL import Image, ImageChops, ImageStat

from .laws import Law, require, unchanged


def loading(folder, report):
    delayed = report["delayed"]
    require(len(delayed) == 3 and isinstance(report["activeCapture"], bool),
            "IOS-COVERAGE", "missing delayed read")
    action = "capture-stop" if report["activeCapture"] else "capture-start"
    for index, sample in enumerate(delayed):
        regions = {r["name"]: r for r in sample["regions"]}
        expected = {action, "capture-ready"} if index == 2 else {"capture-loading"}
        require({key for key in regions if key.startswith("capture-")} == expected,
                Law.AUTHENTICITY, f"diagnostics phase {index} unconfirmed action")
    require(regions[action]["enabled"], Law.AUTHENTICITY, "confirmed action unavailable")
    for sample in delayed[:2]:
        pending = next(r for r in sample["regions"] if r["name"] == "capture-loading")
        require(pending["bounds"] == regions[action]["bounds"], Law.GEOMETRY, "diagnostics row resized")
    images = [Image.open(folder / f"load-{n}.png").convert("RGB") for n in range(3)]
    for image in images[:2]:
        unchanged(images[-1], image, Law.LOCALITY, folder / "diff-loading.png", [], pending["bounds"])
    require(ImageChops.difference(images[0], images[2]).getbbox(), Law.AUTHENTICITY, "loading never resolved")


def travel(name, frames, tiles, root):
    opening = name.endswith("-open")
    seen = ["rect" in frame for frame in frames]
    require(seen == sorted(seen, reverse=not opening), Law.CONTINUITY, f"{name} disappeared and reappeared")
    if root:
        # Tab selection has its own persistent capsule motion oracle.
        return
    require(seen[0] != seen[-1], Law.MOTION, f"{name} did not change presentation")
    if name.rsplit("-", 1)[0] in ("phone-detail", "image-detail"):
        # UIKit animates a snapshot for matched zoom. Its underlying view stays fixed.
        def distance(a, b):
            return ImageStat.Stat(ImageChops.difference(a, b).convert("L")).mean[0]

        total = distance(tiles[0], tiles[-1])
        require(total > 1 and sum(min(distance(tile, tiles[0]), distance(tile, tiles[-1])) > total * 0.1
                                  for tile in tiles[1:-1]) >= 2, Law.MOTION, f"{name} missing zoom")
        return
    rects = [frame["rect"] for frame in frames if "rect" in frame]
    axis = max(zip(*rects), key=lambda values: max(values) - min(values))
    distance = axis[0] - axis[-1] if opening else axis[-1] - axis[0]
    require(distance > 0.3 * rects[0][2], Law.MOTION, f"{name} missing travel")
    progress = [(point - axis[0]) / (axis[-1] - axis[0]) for point in axis]
    require(any(0.05 < p < 0.95 for p in progress)
            and all(-0.1 < b - a < 0.85 for a, b in pairwise(progress)),
            Law.MOTION, f"{name} jump or reversal")


def verify(folder, report, routes, roots):
    loading(folder, report)
    traces = report["traces"]
    keys = {route + "-open" for route in routes} | {route + "-close" for route in routes if route not in roots}
    require(set(traces) == keys, "IOS-COVERAGE", "missing transition")
    counts = {}
    for name, frames in traces.items():
        strip = Image.open(folder / f"{name}.png").convert("RGB")
        check_strip(name, frames, strip, name.rsplit("-", 1)[0] in roots)
        counts[name] = len(frames)
    return counts


def check_strip(name, frames, strip, root=False):
    opening = name.endswith("-open")
    require(len(frames) >= 4 and all(a["ms"] < b["ms"] for a, b in pairwise(frames)),
            Law.MOTION, f"{name} insufficient samples")
    require(("rect" in frames[-1]) == opening, Law.CONTINUITY, f"{name} wrong final page")
    require(strip.size == (768, 208 * ((len(frames) + 7) // 8)), "IOS-COVERAGE", name)
    tiles = []
    for i, frame in enumerate(frames):
        x, y = i % 8 * 96, i // 8 * 208
        tile = strip.crop((x, y, x + 96, y + 208))
        tiles.append(tile)
        low, high = tile.convert("L").getextrema()
        require(frame["complete"] and high - low > 20, Law.CONTINUITY, f"{name} blank frame {i}")
        if "capture" in frame and "capture-ready" not in frame["capture"]:
            require(not {"capture-start", "capture-stop"}.intersection(frame["capture"]),
                    Law.AUTHENTICITY, f"{name} premature capture action {i}")
    travel(name, frames, tiles, root)
