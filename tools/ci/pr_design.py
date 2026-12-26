"""Partition the compiled DesignSpec registry without filtering any assertions."""

import json
from pathlib import Path
import re
import sys
import tomllib

ROOT = Path(__file__).resolve().parents[2]
SPEC = ROOT / "app/desktop/designspec"
TEST = "TestDesignSpecInteractions"
CONTRAST = ("contrast-1", "contrast-2", "contrast-3")


def registry(name):
    return tomllib.loads((SPEC / (name + ".toml")).read_text())


def scenes():
    rows = registry("scenes")["scenes"]
    history = Path(__file__).with_name("pr_design_timings.json")
    weights = json.loads(history.read_text())["seconds"] if history.exists() else {}
    if not weights:
        weights = {r["id"]: max(1, r.get("min_interactive_controls", 1)) for r in rows}
    ids = [row["id"] for row in rows]
    if len(ids) != len(set(ids)) or not all(re.fullmatch(r"[A-Za-z0-9:_-]+", i) for i in ids):
        raise ValueError("unsafe or duplicate DesignSpec scene ID")
    groups = {k: [] for k in CONTRAST}
    loads = dict.fromkeys(CONTRAST, 0)
    fallback = max(weights.values(), default=1)
    for name in sorted(ids, key=lambda k: (-weights.get(k, fallback), k)):
        key = min(loads, key=loads.get)
        groups[key].append(name)
        loads[key] += weights.get(name, fallback)
    if not all(groups.values()):
        raise ValueError("empty contrast shard")
    return groups


def expected():
    spec = registry("interactions")
    names = [TEST + "/" + r["id"] for key in ("interactions", "hover_interactions", "selection_media_interactions")
             for r in spec[key]]
    themes = registry("laws")["matrix"]["themes"]
    checks = {"design-interactions": sorted(names)}
    for key, ids in scenes().items():
        checks["design-" + key] = sorted(f"{TEST}/contrast/{scene}/{theme}" for scene in ids for theme in themes)
    return checks


if __name__ == "__main__":
    names = scenes()[sys.argv[1]]
    print(f"^{TEST}$/^contrast$/^(" + "|".join(re.escape(s) for s in names) + ")$")
