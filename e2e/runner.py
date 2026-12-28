"""Run one selection and retain its native artifacts and private verdict."""
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]


class Blocked(Exception):
    pass


class RunFailure(Exception):
    pass


def require(condition, message):
    if not condition:
        raise RunFailure(message)


def read(path):
    return json.loads(path.read_bytes())


def invoke(*argv, failure_dir=None, **env):
    # Child output can contain private lab values. Publish only selected observations.
    result = subprocess.run(argv, capture_output=True, env={**os.environ, **env})
    if result.returncode:
        if failure_dir is not None:
            # Keep the first raw failure in the private run directory only.
            logs = Path(tempfile.mkdtemp(prefix="go-failure-", dir=failure_dir))
            (logs / "stdout.jsonl").write_bytes(result.stdout)
            (logs / "stderr.log").write_bytes(result.stderr)
        sites = re.findall(rb"[a-zA-Z0-9_]+(?:_test)?\.(?:go|py|mjs):[0-9]+", result.stdout + result.stderr)
        detail = ", ".join(dict.fromkeys(site.decode() for site in sites[:10]))
        raise RunFailure(f"{Path(argv[0]).name} exited {result.returncode} ({detail})")
    return result.stdout.decode(errors="replace")


def go_case(package, case, *others, artifact_dir=None, **env):
    cases = (case, *others)
    parent, *child = case.split("/")
    require(len(cases) == len(set(cases)) and all(c and c.split("/")[0] == parent for c in cases),
            "invalid Go selection")
    if others:
        require(all(c.count("/") == 1 for c in cases), "batch requires direct children")
        selector = f"^{re.escape(parent)}$/^(" + "|".join(re.escape(c.split("/")[1]) for c in cases) + ")$"
    else:
        selector = "/".join(f"^{re.escape(part)}$" for part in (parent, *child))
    flags = ["-artifacts", "-outputdir", str(artifact_dir)] if artifact_dir else []
    events = invoke("go", "test", "-race", "-count=1", "-json", *flags, "-run", selector, package, failure_dir=artifact_dir, **env)
    verdicts = {}
    for line in events.splitlines():
        event = json.loads(line)
        if event["Action"] in ("pass", "skip", "fail"):
            key = event.get("Test", "")
            require(key not in verdicts, "duplicate terminal Go result")
            verdicts[key] = event["Action"]
    require("fail" not in verdicts.values(), "failed Go case")
    if "skip" in verdicts.values():
        raise Blocked("required Go case skipped")
    require(all(verdicts.get(name) == "pass" for name in ("", parent, *cases)),
            "missing package, parent or selected case")
    if child:
        selected = {name.split("/")[1] for name in verdicts if name.startswith(parent + "/")}
        require(selected == {name.split("/")[1] for name in cases}, "unexpected selection")
    return {"passed": sorted(name for name in verdicts if name)}


def cli_cases(out, cases):
    require(bool(cases), "empty CLI selection")
    result = go_case("./e2e/cli", *("TestCLI/" + case for case in cases),
                     UNIC_E2E="1", UNIC_E2E_BIN="", UNIC_E2E_ARTIFACTS=str(out / "cli"))
    revision = invoke("git", "rev-parse", "HEAD").strip()
    for case in cases:
        report = read(out / "cli" / ("script-" + case) / "manifest.json")
        require(report["passed"] and report["source_sha"] == revision and report["binaries_sha256"]
                and "fixture_sha256" in report and report["source_files_sha256"],
                "missing or stale CLI evidence")
    return result


def desktop_cases(out, cases, *options):
    require(bool(cases), "empty Desktop selection")
    selectors = [arg for case in cases for arg in ("--case", case)]
    invoke(sys.executable, "-B", "app/desktop/e2e/run.py", *selectors, *options, "--out", out / "desktop")
    report = read(out / "desktop/manifest.json")
    executed = {name for name, row in report["cases"].items() if row["status"] != "NOT_RUN"}
    require(report["status"] == report["private_cleanup"] == "PASS" and report["snapshot_unchanged"]
            and report["source_head"] == invoke("git", "rev-parse", "HEAD").strip()
            and executed == set(cases) and all(report["cases"][name]["status"] == "PASS" for name in cases), "missing or stale Desktop evidence")
    return {"passed": list(cases)}


def output_root():
    return Path(os.getenv("UNIC_E2E_OUT", ROOT / ".cache/e2e-samples")).resolve()


def missing_inputs(keys, tools):
    missing = [key for key in keys if not os.environ.get(key) or
               (key in {"UNIC_LAN_E2E", "UNIC_E2E_GUI"} and os.environ[key] != "1")]
    missing.extend(tool for tool in tools if not shutil.which(tool))
    if "WINDOWS_VM" in keys and not output_root().is_relative_to(Path.home().resolve()):
        missing.append("output under macOS home")
    return missing


def execute(suite, selected, run, *, target=None, requires_lab=False, lab_ready=False, keys=(), tools=()):
    require(bool(selected) and len(set(selected)) == len(selected), "empty or repeated selection")
    os.chdir(ROOT)
    os.umask(0o077)
    base = output_root()
    base.mkdir(parents=True, exist_ok=True)
    out = Path(tempfile.mkdtemp(prefix=suite + "-", dir=base))
    start = time.monotonic()
    result = {"suite": suite, "selected": list(selected), "status": "FAIL", "platform": platform.system(),
              "target_platform": target, "started": time.time(),
              "runner_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest()}
    tmp = None
    try:
        revision = invoke("git", "rev-parse", "HEAD").strip()
        result.update(revision=revision, dirty=bool(invoke("git", "status", "--porcelain")),
                      entry_sha256=hashlib.sha256((ROOT / "e2e/run.py").read_bytes()).hexdigest(),
                      scenarios_sha256=hashlib.sha256((ROOT / "e2e/scenarios.py").read_bytes()).hexdigest())
        missing = missing_inputs(keys, tools)
        if missing or (requires_lab and not lab_ready):
            result.update(status="NOT_RUN", missing=missing, lab_ready=lab_ready)
            return 2
        with tempfile.TemporaryDirectory(dir="/private/tmp" if sys.platform == "darwin" else None) as tmp:
            os.environ["TMPDIR"] = tmp
            result["observations"] = run(out)
        require(not Path(tmp).exists() and invoke("git", "rev-parse", "HEAD").strip() == revision,
                "scratch retained or revision changed")
        result["status"] = "PASS"
        return 0
    except Blocked as error:
        result.update(status="NOT_RUN", reason=str(error))
        return 2
    except Exception as error:
        result["failure"] = str(error) if isinstance(error, RunFailure) else type(error).__name__
        return 1
    finally:
        if tmp:
            result["scratch_removed"] = not Path(tmp).exists()
        result["duration_seconds"] = round(time.monotonic() - start, 3)
        (out / "result.json").write_text(json.dumps(result, indent=2) + "\n")
        print(result["status"], out / "result.json")
