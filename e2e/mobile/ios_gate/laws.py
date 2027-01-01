"""Page-independent checks on ordered observations. Coordinates are physical pixels."""

from enum import StrEnum
from math import isfinite

from PIL import ImageChops


class Law(StrEnum):
    CONTINUITY = "VisualContinuity"
    AUTHENTICITY = "StateAuthenticity"
    REFRESH = "RefreshIsolation"
    LOCALITY = "UpdateLocality"
    IDEMPOTENCY = "InteractionIdempotency"
    MOTION = "MotionContinuity"
    GEOMETRY = "GeometryStability"
    IDENTITY = "VisualIdentityContinuity"


class Violation(Exception):
    def __init__(self, law, detail):
        self.law = law
        super().__init__(f"{law} {detail}")


def require(condition, law, detail):
    if not condition:
        raise Violation(law, detail)


def authentic(expected, shown):
    require(shown is expected, Law.AUTHENTICITY, "unconfirmed or incorrect value")


def stable(before, after, repeated=False):
    def regions(sample):
        result = {region["name"]: region for region in sample["regions"]}
        require(result and len(result) == len(sample["regions"]), Law.IDENTITY, "missing or duplicate key")
        return result

    old, new = regions(before), regions(after)
    require(old.keys() == new.keys(), Law.CONTINUITY, "content disappeared or changed")
    for key, region in old.items():
        current = new[key]
        require(region["role"] == current["role"] and region["token"] == current["token"],
                Law.IDENTITY, f"recreated {key}")
        require(region["enabled"] == current["enabled"],
                Law.IDEMPOTENCY if repeated else Law.REFRESH, f"availability changed for {key}")
        # A trailing time label can grow toward the leading edge.
        first = 1 if region["role"] == "clock" else 0
        require(region["bounds"][first:] == current["bounds"][first:], Law.GEOMETRY, f"moved {key}")
    require(before["subscriptions"] == after["subscriptions"], Law.IDENTITY, "subscription restarted")
    if repeated:
        require(before["reads"] == after["reads"], Law.IDEMPOTENCY, "reselection triggered a read")


def motion(move):
    samples = move["samples"]
    require(len(samples) >= 4, Law.MOTION, "missing samples")
    start = samples[0]
    width = start[2]
    distance = width * (move["to"] - move["from"])
    require(width > 0 and distance != 0, Law.MOTION, "invalid track")
    progress = [(s[1] - start[1]) / distance for s in samples]
    for (time, x, size, opacity), value in zip(samples, progress):
        require(all(map(isfinite, (time, x, size, opacity))) and size > 0 and opacity > 0,
                Law.MOTION, "invisible intermediate frame")
        require(-0.15 <= value <= 1.2, Law.MOTION, "left track")
    for i in range(1, len(samples)):
        require(samples[i][0] > samples[i-1][0] and abs(progress[i] - progress[i-1]) < 0.85,
                Law.MOTION, "jump or missing interval")
    turn = move["turn"]
    if turn == -1:
        require(any(0.05 < p < 0.95 for p in progress) and abs(progress[-1] - 1) < 0.02,
                Law.MOTION, "hard cut or wrong destination")
    else:
        require(0 < turn < len(progress)-2 and 0.49 <= progress[turn] < 0.95
                and any(0.02 < p < progress[turn] for p in progress[turn+1:-1])
                and abs(progress[-1]) < 0.02, Law.MOTION, "interrupted motion did not return")


def unchanged(before, after, law, path, glass, allowed=None):
    require(after.size == before.size, "IOS-SCALE", str(after.size))
    diff = ImageChops.difference(before, after)
    if allowed:
        x, y, right, bottom = allowed
        require(0 <= x < right <= before.width and 0 <= y < bottom <= before.height
                and 2 * (right - x) * (bottom - y) < before.width * before.height,
                Law.LOCALITY, "invalid repaint region")
        diff.paste(0, allowed)
    # iOS glass compositing varies by one 8-bit level even at rest.
    # There is no allowance for a count or percentage of changed pixels.
    mask = diff.point(lambda value: 255 if value > 1 else 0)
    if glass:
        # Dark glass quantization can move near-black samples by up to three
        # levels. Keep the normal bound on brighter pixels, including glyphs.
        for region in glass:
            peak = ImageChops.lighter(before.crop(region), after.crop(region))
            dark = peak.convert("HSV").getchannel("V").point(lambda v: 255 if v < 96 else 0)
            local = diff.crop(region).point(lambda v: 255 if v > 3 else 0)
            mask.paste(local, region, dark)
    if bounds := mask.getbbox():
        if path:
            mask.save(path)
        raise Violation(law, f"{path and path.name} diff={bounds}")
