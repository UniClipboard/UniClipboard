#!/usr/bin/env python3
"""Discover and replay exact E2E selections. See e2e/README.md for lab inputs."""
import argparse
import json
import os
import sys

import scenarios
import invitations
from runner import ROOT, RunFailure, cli_cases, desktop_cases, execute, invoke, missing_inputs

SUITES = (*scenarios.CASES, *invitations.SUITES, "cli", "desktop", "mobile", "conflict", "transfer-ux", *scenarios.IMAGE_SCRIPTS,
          "delivery", "paint", "safari", "real", "ios-sync-latency")


def catalog(suite):
    if suite in invitations.SUITES:
        return invitations.SUITES[suite]
    if suite in scenarios.CASES:
        return scenarios.CASES[suite]
    if suite == "cli":
        return {p.stem: p for p in sorted((ROOT / "e2e/cli/testdata").glob("*.txtar"))}
    if suite == "desktop":
        sys.path.insert(0, str(ROOT))
        from app.desktop.e2e.run import cases
        return {case["id"]: case for case in cases()}
    if suite == "mobile":
        groups = json.loads(invoke("node", "app/mobile/e2e/run.mjs", "--list"))
        names = {name: groups["nativeSuites"] if name == "native" else [name] for name in groups["suites"]}
        names.update({"shell/" + flow: [flow] for flow in groups["shellFlows"]})
        return names
    if suite in ("conflict", "transfer-ux", *scenarios.IMAGE_SCRIPTS):
        script = scenarios.IMAGE_SCRIPTS.get(suite, f"{suite}/run.py")
        cases = json.loads(invoke(sys.executable, "-B", "app/mobile/e2e/" + script, "--list"))
        return cases + ["wrong-mime"] if suite == "intake" else cases
    if suite == "real":
        return ["sync", "pairwise"]
    if suite == "ios-sync-latency":
        return json.loads(invoke(sys.executable, "-B", "e2e/ios-sync-latency/run.py", "--list-cases"))
    from mobile.delivery import BASELINE_KINDS, IMAGE_FORMATS
    return BASELINE_KINDS if suite == "delivery" else IMAGE_FORMATS


def selection(args, available, parser):
    suite, cases = args.suite, args.cases
    if not cases or len(set(cases)) != len(cases) or not set(cases) <= set(available):
        parser.error("select one or more distinct IDs from the suite list")
    if suite in (*scenarios.CASES, "lan-invite", "real", "mobile", "shizuku") and len(cases) != 1:
        parser.error("select one case or one native group")
    platform = args.platform
    if suite in ("mobile", "conflict", "delivery"):
        if not platform:
            parser.error("--platform is required")
    elif platform:
        parser.error("this suite has a fixed platform or uses its own lab")
    elif suite in ("paint", "safari", "transfer-ux", "ios-intake", "ios-sync-latency"):
        platform = "ios"
    elif suite in ("intake", "shizuku"):
        platform = "android"
    keys = []
    lab = True
    tools = ["git"]
    if suite in scenarios.CASES:
        run = available[cases[0]]
        lab = suite == "webinterop"
        if lab:
            keys.append("UC_WEBSITE")
            tools.append("bun")
        if run in (scenarios.dual_lan, scenarios.delivery_matrix):
            lab = True
            keys.append("UNIC_LAN_E2E")
        if suite != "release" and (suite != "packaging" or cases == ["archive"]):
            tools.append("go")
    elif suite == "invite-protocol":
        lab = False
        tools.append("go")
        def run(out):
            return invitations.protocol(cases)
    elif suite == "invite-engines":
        keys.append("UNIC_LAN_E2E")
        tools.append("go")
        def run(out):
            return invitations.engines(out, cases)
    elif suite == "lan-invite":
        windows = sys.platform == "win32"
        platform = "windows-android" if windows else "macos-android"
        if windows and os.getenv("INVITE_AVD"):
            platform = "windows-android-emulator"
        keys.extend(["UNIC_HOME", "INVITE_BIN", "ANDROID_DEVICE", "ANDROID_PACKAGE",
                     "UNIC_E2E_GUI" if windows else "INVITE_BOARD"])
        tools.extend(["adb", "node"])
        tools.append("powershell.exe" if windows else "lsof")
        def run(out):
            return invitations.supervised(out, cases[0])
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
    elif suite in ("real", "ios-sync-latency"):
        tools.append("go")
        if suite == "ios-sync-latency":
            keys.append("IOS_LAB")
            tools.extend(["node", "xcrun"])
        else:
            keys.append("REAL_LAB")
        def run(out):
            return scenarios.real(out, suite, cases)
    else:
        if suite == "intake" and "wrong-mime" in cases and (len(cases) < 2 or cases[-1] != "wrong-mime"):
            parser.error("select a positive format before the final wrong-mime check")
        keys, extra = scenarios.mobile_requirements(suite, platform, cases)
        tools.extend(extra)
        if suite in ("delivery", "paint", "safari"):
            if suite == "delivery" and len(cases) > 1 and list(available) != cases:
                parser.error("baseline batch uses text then png")
            def run(out):
                return scenarios.cross_app(out, suite, platform, cases)
        elif suite == "mobile":
            if cases == ["transfer-demo"] and platform != "ios":
                parser.error("transfer-demo requires iOS")
            def run(out):
                return scenarios.mobile(out, platform, cases[0], available[cases[0]])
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
    if run is scenarios.dual_lan:
        plan["tests"] = [*scenarios.LAN_TESTS, *map(invitations.engine_selector, invitations.SUITES["invite-engines"])]
    if args.action == "run":
        return execute(args.suite, args.cases, run, target=plan["platform"], requires_lab=plan["requires_lab"],
                       lab_ready=args.lab_ready, keys=plan["inputs"], tools=plan["tools"])
    if args.action == "doctor":
        missing = missing_inputs(plan["inputs"], plan["tools"])
        if plan["requires_lab"] and not args.lab_ready:
            missing.append("--lab-ready")
        plan.update(missing=missing, status="NOT_RUN" if missing else "READY")
    print(json.dumps(plan, indent=2))
    return 2 if plan.get("missing") else 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (FileNotFoundError, RunFailure) as error:
        sys.exit(f"Could not load the suite catalog ({type(error).__name__})")
