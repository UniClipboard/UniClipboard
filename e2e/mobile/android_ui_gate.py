"""Reject incomplete Android UI instrumentation even when adb exits successfully."""
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2] / "app/android/src"
SAMPLES = ROOT / "androidTest/assets/designspec/counterexamples.tsv"


def expected_routes():
    source = (ROOT / "main/java/SectionState.kt").read_text(encoding="utf8")
    routes = {"DeviceDetail"}
    for enum, prefix in (("AppTab", ""), ("SettingPage", "Settings-")):
        body = source.split("enum class " + enum + "(", 1)[1].split("{", 1)[1].split("}", 1)[0]
        names = re.findall(r"\b(\w+)\s*\(\s*R\.string\.", body)
        if not names:
            raise ValueError(f"Cannot enumerate {enum}")
        routes.update(prefix + name for name in names)
    return {f"{route}/{dark}" for route in routes for dark in ("true", "false")}


def verify(log):
    required = {"everyCounterexampleMustFailItsOwnLaw", "everyRouteInLight", "everyRouteInDark"}
    samples = {}
    for line in SAMPLES.read_text(encoding="utf8").splitlines():
        if line.startswith("#"):
            continue
        key, law, fault, method, description = line.split("\t")
        if key in samples or not all((key, law, fault, method, description)):
            raise ValueError(f"Invalid counterexample {key}")
        samples[key] = method
        required.add(method)

    passed, routes = set(), []
    fields = {}
    completed = set()
    active = None
    for line in log.splitlines():
        if line.startswith("INSTRUMENTATION_STATUS: "):
            key, _, value = line.removeprefix("INSTRUMENTATION_STATUS: ").partition("=")
            fields[key] = value
        if line.startswith("INSTRUMENTATION_STATUS_CODE: "):
            code = int(line.split()[-1])
            if code == 1:
                active = fields.get("test")
            elif code == 0:
                active = None
                identity = (fields["class"], fields["test"])
                if identity in completed:
                    raise ValueError(f"Duplicate test {identity}")
                completed.add(identity)
                passed.add(fields["test"])
            elif code == 2 and "gate_route" in fields:
                routes.append(fields["gate_route"])
            elif code == 2 and active == "scrollTextGrid" and set(fields) == {"grid_scroll"}:
                pass
            else:
                raise ValueError(f"Failed or skipped {fields.get('test')} ({code})")
            fields.clear()
    if required - passed:
        raise ValueError(f"Missing UI tests {sorted(required - passed)}")
    if sorted(routes) != sorted(expected_routes()):
        raise ValueError(f"Incomplete or duplicate route checks {routes}")
    if f"OK ({len(completed)} tests)" not in log.splitlines() or not log.rstrip().endswith("INSTRUMENTATION_CODE: -1"):
        raise ValueError("Incomplete instrumentation")
    print(f"Android UI gate passed for {len(routes)} route/theme pairs and {len(samples)} counterexamples")


if __name__ == "__main__":
    verify(Path(sys.argv[1]).read_text(encoding="utf-8-sig"))
