"""Selectors delegate to the original suite and verify its native receipts."""
import json
import os
import subprocess
import sys
import time

import invitations
from runner import ROOT, Blocked, go_case, invoke, read, require


def engine(out):
    return go_case("./engine", "TestClipboardEchoE2E/verified-image-write")


def delivery_matrix(out):
    result = go_case("./engine", "TestDeliveryRouteMatrix", artifact_dir=out, GOFLAGS="-tags=unic_e2e -timeout=15m")
    # The native test owns content, route and receipt assertions. Require every
    # selected row to finish on all five paths, including the opt-in LAN cells.
    columns = {"lan", "direct", "derp-relay", "derp-only", "offline"}
    cells = {name for name in result["passed"] if name.count("/") == 2}
    rows = {name.rsplit("/", 1)[0] for name in cells}
    require(len(rows) >= 26 and cells == {f"{row}/{column}" for row in rows for column in columns},
            "incomplete delivery route matrix")
    return {"rows": len(rows), "cells": len(cells), **result}


LAN_TESTS = ("TestLANBilateralApprovalEndToEnd", "TestLANDirectExplicitFilesEndToEnd",
             "TestNearbyEndToEnd")


def dual_lan(out):
    if os.getenv("UNIC_LAN_E2E") != "1":
        raise Blocked("LAN interface permission required")
    # Keep the invitation runner's original receipt for offline matrix checks.
    cases = invitations.SUITES["invite-engines"]
    invoke(sys.executable, "-B", "e2e/run.py", "run", "invite-engines", *cases,
           "--lab-ready", UNIC_E2E_OUT=str(out))
    paths = list(out.glob("invite-engines-*/result.json"))
    require(len(paths) == 1, "missing or duplicate invitation receipt")
    receipt = read(paths[0])
    require(receipt["status"] == "PASS" and receipt["selected"] == list(cases)
            and receipt["scratch_removed"], "incomplete invitation run")
    invitations.check_receipt(paths[0])
    results = {"invite-engines": str(paths[0].relative_to(out))}
    for test in LAN_TESTS:
        results[test] = go_case("./engine", test, artifact_dir=out, CGO_ENABLED="1", GOFLAGS="-parallel=2",
                                UNIC_NEARBY_ROLE="", UNIC_E2E_ARTIFACTS=str(out))
    return results


def pasteboard(out):
    # Other platforms use the system clipboard and need separate authorization.
    if sys.platform != "darwin":
        raise Blocked("requires the isolated macOS named pasteboard")
    return go_case("./internal/nativeboard", "TestNativeImageEchoE2E")


def headless(out):
    result = go_case("./e2e/headless", "TestProductionMigrationTags",
                     UNIC_MIGRATION_TAGS_E2E="1", UNIC_MIGRATION_TAGS_ARTIFACTS=str(out))
    receipt = read(out / "receipt.json")
    require(receipt["status"] == "passed" and receipt["checks"] and
            receipt["temporary_profiles_removed"], "missing migration checks or cleanup")
    return result


def plugin(out):
    # The cancellation subtest consumes the admission marker from the earlier Action.
    result = go_case("./e2e/actioncontent", "TestContentProcessE2E", UNIC_ACTION_RECEIPTS=str(out))
    require("TestContentProcessE2E/early-close-and-cancel-preserve-process" in result["passed"]
            and read(out / "receipt.json")["action_audit"], "missing cancellation or audit")
    return result


def network(out, case):
    return go_case("./e2e/syncpath", case,
                   UNIC_SYNC_PATH_E2E="1", IN_TS_TEST="true", TS_DEBUG_NEVER_DIRECT_UDP="true")


def bindings(out):
    result = json.loads(invoke("go", "-C", "bindings", "run", "./e2e/local-commit"))
    require(result["reopened_history_items"] == 4 and result["send_operation"] is False and
            result["exported_file_and_png_bytes"] == "identical", "local save mismatch")
    return result


def trace(out):
    invoke("go", "run", "./e2e/tracecloud", "--local", "--artifact", out / "trace")
    require(read(out / "trace/cleanup.json")["passed"], "trace run incomplete")
    return {"passed": ["local TLS export"]}


def web(out):
    result = go_case("./e2e/webinterop", "TestBrowserInterop", UNIC_WEB_INTEROP="1",
                     UNIC_E2E_ARTIFACTS=str(out))
    receipt = read(out / "web-interop-receipt.json")
    require("page_to_unic_ms" in receipt and "unic_to_page_ms" in receipt, "missing direction")
    return result


def release(out):
    case = "PrepareReleaseScriptTests.test_changelog_init_render_validate_and_parse_branch"
    test = subprocess.run([sys.executable, "-B", "e2e/release/prepare_release_test.py", "-v", case],
                          capture_output=True)
    require(test.returncode == 0 and b"Ran 1 test " in test.stderr and
            test.stderr.rstrip().endswith(b"OK"), "release check missing, failed or skipped")
    return {"passed": [case]}


def packaging(out):
    report = ROOT / ".cache/product-dispatch-e2e/package-scope.json"
    start = time.time_ns()
    invoke(sys.executable, "-B", "e2e/packaging/package_scope.py")
    require(report.stat().st_mtime_ns >= start, "stale package report")
    result = read(report)
    require(result["3267"] == [] and len(result["mixed"]) == 4, "package scope mismatch")
    return result


def archive(out):
    report = json.loads(invoke(sys.executable, "-B", "e2e/packaging/test_package.py"))
    require(report["status"] == "passed" and report["checks"] and report["artifact"],
            "missing archive or integrity checks")
    return report


# Native cases that have no separate script or flow catalog.
CASES = {
    "engine": {"verified-image-write": engine, "dual-lan": dual_lan, "delivery-matrix": delivery_matrix},
    "pasteboard": {"image-echo": pasteboard},
    "headless": {"migration-tags": headless},
    "actioncontent": {"content-process": plugin},
    "bindings": {"local-commit": bindings},
    "tracecloud": {"local": trace},
    "webinterop": {"browser": web},
    "release": {"changelog": release},
    "packaging": {"scope": packaging, "archive": archive},
    "syncpath": {
        "reconnect": lambda out: network(out, "TestTailcatReconnectAfterListenerRestart"),
        "peer-isolation": lambda out: network(out, "TestTailcatSameRelayPeerIsolation"),
    },
}


def mobile(out, platform, selector, expected):
    suite, _, flow = selector.partition("/")
    args = ["--suite", suite]
    if flow:
        args.extend(["--flow", flow])
    invoke("node", "app/mobile/e2e/run.mjs", "--platform", platform,
           "--device", os.environ[platform.upper() + "_DEVICE"],
           "--app", os.environ[platform.upper() + "_APP"], "--output", out / "mobile", *args)
    report = read(out / "mobile/receipt.json")
    require(report["status"] == "passed" and report["suite"] == suite
            and report["platform"] == platform and report["scratchRemoved"]
            and report["selected"] == expected
            and report["completed"] == report["selected"]
            and report["testSource"]["commit"] == invoke("git", "rev-parse", "HEAD").strip(),
            "incomplete mobile selection")
    if flow:
        require(report["completed"] == [flow] and any(
            s["name"] == flow and s.get("exitCode") == 0 for s in report["stages"]),
            "missing selected Flow")
    return {"passed": report["completed"], "receipt": "mobile/receipt.json"}


def real(out, suite, cases):
    ios = suite == "ios-sync-latency"
    flags = ["--suite", "ios-sync-latency" if ios else "sync",
             "--lab", os.environ["IOS_LAB" if ios else "REAL_LAB"]]
    plan = json.loads(invoke("go", "run", "./e2e/real", "plan", *flags))
    if ios:
        require(plan["scenarios"] == cases, "iOS lab must match the selected cases in order")
    elif cases == ["pairwise"]:
        require(len(plan["nodes"]) == 2 and plan["scenarios"] == cases
                and plan["planned_measurements"] == 2, "select a single two-host pairwise run")
    invoke("go", "run", "./e2e/real", "run", *flags, "--out", out / "real")
    report = read(out / "real/public/manifest.json")
    require(report["mode"] == "run" and report["status"] == "passed" and not report.get("cleanup_errors")
            and report["controller_private_removed"] and report["snapshot_unchanged"]
            and report["source"]["head"] == invoke("git", "rev-parse", "HEAD").strip()
            and report["planned_measurements"] == plan["planned_measurements"], "incomplete Real run")
    if ios:
        data = report["ios_sync_latency"]
        require(data["installed_app_verified"] and [(r["case"], r["status"]) for r in data["cases"]]
                == [(name, "passed") for name in cases], "missing receiver receipt")
        return {"passed": cases}
    nodes = report["nodes"]
    require(not report["shared_host_control"] and report["distinct_machine_identities"] == len(nodes)
            and sorted(n["name"] for n in nodes) == sorted(plan["nodes"])
            and report["suite"]["scenarios"] == plan["scenarios"] and report["checks"],
            "unexpected Real workload or hosts")
    rows = report.get("samples") or []
    require(len(rows) == plan["planned_measurements"] and all(
        row["hash_verified"] and row["delivery_count"] == 1 and row["history_id"] and row["receipt_id"]
        for row in rows), "incomplete Real matrix")
    if cases == ["pairwise"]:
        require({(r["sender"], r["receiver"]) for r in rows} ==
                {(a, b) for a in plan["nodes"] for b in plan["nodes"] if a != b},
                "missing bidirectional evidence")
    return {"passed": plan["scenarios"], "observations": len(rows)}


def cross_app(out, suite, platform, cases):
    from mobile.delivery import BASELINE_KINDS, verify_paint

    lab = os.environ
    flags = []
    if suite == "paint":
        flags = ["--paint-ios-fixture", lab["IOS_FIXTURE"], "--paint-formats", *cases]
    elif suite == "safari":
        flags = ["--safari-formats", *cases]
    elif len(cases) == 1:
        flags = ["--delivery-kind", cases[0]]
    else:
        require(tuple(cases) == BASELINE_KINDS, "baseline order must be text then png")
    invoke(sys.executable, "-B", "e2e/mobile-to-desktop/run.py", "--pairs", platform,
           "--" + platform + "-device", lab[platform.upper() + "_DEVICE"],
           "--" + platform + "-app", lab[platform.upper() + "_APP"],
           "--vm", lab["WINDOWS_VM"], "--guest-ip", lab["GUEST_IP"], "--host-ip", lab["HOST_IP"],
           *flags, "--output", out / suite)
    report = read(out / suite / "manifest.json")
    prefix = "windows-ios" if suite == "safari" else platform
    expected = [prefix + "-" + kind for kind in cases]
    require(report["source"]["commit"] == invoke("git", "rev-parse", "HEAD").strip(),
            "stale cross-app evidence")
    require(report["status"] == "passed" and [row["case_id"] for row in report["cases"]] == expected
            and all(row["status"] == "passed" for row in report["cases"]), "incomplete cross-app selection")
    cleanup = report["cleanup"]
    keys = ["private_root_removed", platform + "_app_uninstalled", "local_derp_stopped"]
    if suite == "paint":
        keys.append("ios_fixture_uninstalled")
        for row, kind in zip(report["cases"], cases):
            verify_paint(row, kind)
    require(cleanup["windows_" + platform]["ok"] and all(cleanup[k] is True for k in keys),
            "incomplete cross-app cleanup")
    result = {"passed": expected}
    if suite == "paint" and len(cases) == 1:
        result["pixel_digest"] = report["cases"][0]["paint_rgba_sha256"]
    return result


def mobile_cases(out, suite, platform, cases):
    lab = os.environ
    args = ["--device", lab[platform.upper() + "_DEVICE"]]
    output = out / suite
    if suite in ("intake", "ios-intake", "shizuku"):
        if suite == "shizuku":
            args.extend(["--app-apk", lab["ANDROID_APP"], "--fixture-apk", lab["ANDROID_FIXTURE"]])
            args.extend({"minimal": ["--minimal"], "oversize": ["--only-oversize"], "full": []}[cases[0]])
        else:
            if cases[-1] == "wrong-mime":
                args.append("--negative")
            args.extend(["--formats", ",".join(name for name in cases if name != "wrong-mime")])
        invoke(sys.executable, "-B", "app/mobile/e2e/" + IMAGE_SCRIPTS[suite], *args,
               "--output" if platform == "ios" else "--out", output)
        receipt = read(output / "receipt.json")
        require(receipt["source_commit"] == invoke("git", "rev-parse", "HEAD").strip(), "stale image receipt")
        rows = receipt["cases"]
        require(receipt["status"] == "PASS" and rows and all(r["status"] == "PASS" for r in rows),
                "incomplete image capture")
        if suite == "shizuku":
            require(receipt["mode"] == cases[0], "unexpected Shizuku mode")
        elif platform == "ios":
            require([r["mime"] for r in rows] == ["image/" + name for name in cases], "wrong iOS selection")
        else:
            require(["wrong-mime" if "expected" in r else r["source"] for r in rows] == cases,
                    "wrong Android selection")
    else:
        if suite == "conflict":
            args.extend(["--platform", platform])
        for case in cases:
            args.extend(["--case", case])
        invoke(sys.executable, "-B", f"app/mobile/e2e/{suite}/run.py", *args,
               "--app", lab[platform.upper() + "_APP"], "--fixture", lab[platform.upper() + "_FIXTURE"],
               "--bin-dir", lab["UNIC_E2E_BIN"], "--derp-bin", lab["DERP_BIN"], "--output", output)
        receipt = read(output / "receipt.json")
        require(receipt["commit"] == invoke("git", "rev-parse", "HEAD").strip(), "stale mobile receipt")
        rows = receipt["cases"]
        require({name for name, row in rows.items() if row["status"] != "NOT_RUN"} == set(cases),
                "incomplete mobile selection")
        require(all(rows[name]["status"] in ("PASS", "PARTIAL") for name in cases), "mobile case failed")
        if any(rows[name]["status"] == "PARTIAL" for name in cases):
            raise Blocked("partial mobile coverage, inspect the original receipt")
    return {"passed": cases}


IMAGE_SCRIPTS = {"intake": "android-original-image.py", "ios-intake": "issue2738-ios-original-image.py",
                 "shizuku": "android-shizuku-original-image.py"}


def mobile_requirements(suite, platform, cases):
    prefix = platform.upper()
    keys = [prefix + "_DEVICE"]
    tools = ["xcrun" if platform == "ios" else "adb", "node"]
    if suite == "ios-intake" and set(cases) & {"jpeg", "tiff"}:
        tools.append("sips")
    if suite == "shizuku":
        keys.append("ANDROID_FIXTURE")
    if suite not in ("intake", "ios-intake"):
        keys.append(prefix + "_APP")
    if suite in ("conflict", "transfer-ux"):
        keys.extend([prefix + "_FIXTURE", "UNIC_E2E_BIN", "DERP_BIN"])
    if suite in ("delivery", "paint", "safari"):
        keys.extend(["WINDOWS_VM", "HOST_IP", "GUEST_IP"])
        tools.extend(["prlctl", "go"])
        if suite == "paint":
            keys.append("IOS_FIXTURE")
    return keys, tools
