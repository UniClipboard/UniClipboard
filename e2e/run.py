#!/usr/bin/env python3
"""Discover and replay exact E2E selections. See e2e/README.md for lab inputs."""
import argparse
import json
import os
import shutil
import sys

import scenarios
from runner import ROOT, SampleFailure, cli_cases, desktop_cases, execute, invoke

SUITES = ("sample", "cli", "desktop", "mobile", "conflict", "transfer-ux", "intake",
          "delivery", "paint", "safari", "real")


def catalog(suite):
    if suite == "sample":
        return [*scenarios.LOCAL, *scenarios.LABS]
    if suite == "cli":
        return {p.stem: p for p in sorted((ROOT / "e2e/cli/testdata").glob("*.txtar"))}
    if suite == "desktop":
        sys.path.insert(0, str(ROOT))
        from app.desktop.e2e.run import cases
        return {case["id"]: case for case in cases()}
    if suite == "mobile":
        groups = json.loads(invoke("node", "app/expo/e2e/run.mjs", "--list"))
        return groups["suites"] + ["shell/" + name for name in groups["shellFlows"]]
    if suite in ("conflict", "transfer-ux", "intake"):
        script = "android-original-image.py" if suite == "intake" else f"{suite}/run.py"
        return json.loads(invoke(sys.executable, "-B", "app/expo/e2e/" + script, "--list"))
    if suite == "real":
        return ["sync"]
    from mobile.delivery import BASELINE_KINDS, IMAGE_FORMATS
    return BASELINE_KINDS if suite == "delivery" else IMAGE_FORMATS


def selection(args, available, parser):
    suite, cases = args.suite, args.cases
    if not cases or len(set(cases)) != len(cases) or not set(cases) <= set(available):
        parser.error("select one or more distinct IDs from the suite list")
    if suite in ("sample", "real", "mobile") and len(cases) != 1:
        parser.error("select one case or one native group")
    platform = args.platform
    if suite in ("mobile", "conflict", "delivery"):
        if not platform:
            parser.error("--platform is required")
    elif platform:
        parser.error("this suite has a fixed platform or uses its own lab")
    elif suite in ("paint", "safari", "transfer-ux"):
        platform = "ios"
    elif suite == "intake":
        platform = "android"
    keys = []
    lab = True
    tools = ["git"]
    if suite == "sample":
        name = cases[0]
        lab = name in scenarios.LABS
        run, keys = scenarios.LABS[name] if lab else (scenarios.LOCAL[name], ())
        if name == "web":
            tools.append("bun")
        if name in ("mobile", "paint"):
            tools.append("node")
        elif name not in ("release", "packaging", "archive"):
            tools.append("go")
    elif suite == "cli":
        tools.append("go")
        lab = any("[!lan] skip" in available[name].read_text() for name in cases)
        if lab:
            keys.append("UNIC_LAN_E2E")
        def run(out):
            return cli_cases(out, cases)
    elif suite == "desktop":
        tools.append("go")
        specs = [available[name] for name in cases]
        native = any(spec["mode"] == "native" for spec in specs)
        lab = native or any(spec["environment"] != "isolated" for spec in specs)
        if native:
            tools.extend(["ffmpeg", "ffprobe"])
        if any(spec["environment"].endswith("-guest") for spec in specs):
            keys.append("GUEST")
        if any(spec["environment"] == "disposable-guest" for spec in specs):
            keys.append("CONTROL_DIR")
        def run(out):
            options = []
            if "GUEST" in keys:
                options.extend(["--guest", os.environ["GUEST"]])
            if "CONTROL_DIR" in keys:
                options.extend(["--control-dir", os.environ["CONTROL_DIR"]])
            return desktop_cases(out, cases, *options)
    elif suite == "real":
        keys.append("REAL_LAB")
        tools.append("go")
        def run(out):
            return scenarios.real(out, sample=False)
    else:
        prefix = platform.upper()
        keys.append(prefix + "_DEVICE")
        tools.append("xcrun" if platform == "ios" else "adb")
        if suite != "intake":
            keys.append(prefix + "_APP")
            tools.append("node")
        if suite in ("conflict", "transfer-ux"):
            keys.extend([prefix + "_FIXTURE", "UNIC_E2E_BIN", "DERP_BIN"])
        if suite in ("delivery", "paint", "safari"):
            if suite == "delivery" and len(cases) > 1 and list(available) != cases:
                parser.error("baseline batch uses text then png")
            keys.extend(["WINDOWS_VM", "HOST_IP", "GUEST_IP"])
            tools.extend(["prlctl", "go"])
            if suite == "paint":
                keys.append("IOS_FIXTURE")
            def run(out):
                return scenarios.cross_app(out, suite, platform, cases)
        elif suite == "mobile":
            if cases == ["transfer-demo"] and platform != "ios":
                parser.error("transfer-demo requires iOS")
            def run(out):
                return scenarios.mobile(out, platform, cases[0])
        else:
            def run(out):
                return scenarios.mobile_cases(out, suite, platform, cases)
    return run, {"suite": suite, "selected": cases, "platform": platform, "requires_lab": lab,
                 "inputs": keys, "tools": tools}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("action", choices=("list", "plan", "doctor", "run"))
    parser.add_argument("suite", nargs="?", choices=SUITES)
    parser.add_argument("cases", nargs="*")
    parser.add_argument("--platform", choices=("ios", "android"))
    parser.add_argument("--lab-ready", action="store_true", help="confirm prior permission and isolation")
    args = parser.parse_args(argv)
    os.chdir(ROOT)
    if args.action == "list":
        if args.cases or args.platform or args.lab_ready:
            parser.error("list takes an optional suite name only")
        print(json.dumps(list(catalog(args.suite)) if args.suite else SUITES))
        return 0
    if not args.suite:
        parser.error("a suite is required")
    run, plan = selection(args, catalog(args.suite), parser)
    if args.action == "run":
        return execute(args.suite, args.cases, run, requires_lab=plan["requires_lab"],
                       lab_ready=args.lab_ready, keys=plan["inputs"])
    if args.action == "doctor":
        missing = [key for key in plan["inputs"] if not os.environ.get(key)]
        missing += [tool for tool in plan["tools"] if not shutil.which(tool)]
        if plan["requires_lab"] and not args.lab_ready:
            missing.append("--lab-ready")
        plan.update(missing=missing, status="NOT_RUN" if missing else "READY")
    print(json.dumps(plan, indent=2))
    return 2 if plan.get("missing") else 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (FileNotFoundError, SampleFailure) as error:
        sys.exit(f"Could not load the suite catalog ({type(error).__name__})")
