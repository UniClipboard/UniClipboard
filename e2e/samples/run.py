"""Replay one architecture sample with its owning suite. See README.md."""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[2]


sys.path.insert(0, str(ROOT / "e2e"))
from runner import Blocked, cli_cases, desktop_cases, execute, go_case, invoke, read, require


def engine(out):
    return go_case("./engine", "TestClipboardEchoE2E/verified-image-write")


def pasteboard(out):
    # Other platforms use the system clipboard and need separate authorization.
    if sys.platform != "darwin":
        raise Blocked("requires the isolated macOS named pasteboard")
    return go_case("./internal/nativeboard", "TestNativeImageEchoE2E")


def cli(out):
    return cli_cases(out, ["content-formats"])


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


def desktop(out, case):
    return desktop_cases(out, [case])


LOCAL = {
    "engine": engine, "pasteboard": pasteboard, "cli": cli, "headless": headless, "plugin": plugin,
    "trace": trace, "bindings": bindings, "release": release, "packaging": packaging, "archive": archive,
    "network": lambda out: network(out, "TestTailcatReconnectAfterListenerRestart"),
    "relay": lambda out: network(out, "TestTailcatSameRelayPeerIsolation"),
    "desktop-view": lambda out: desktop(out, "sidebar-collapse"),
    "desktop-process": lambda out: desktop(out, "audit-management"),
}


def mobile(out):
    log = invoke("node", "app/expo/e2e/run.mjs", "--platform", "ios", "--device",
                 os.environ["IOS_DEVICE"], "--app", os.environ["IOS_APP"], "--flow", "search")
    path = Path(log.splitlines()[-1].removeprefix("passed: "))
    require(path.parent.parent == Path("e2e/results") and path.name == "receipt.json",
            "missing mobile receipt")
    source = ROOT / "app/expo" / path
    report = read(source)
    require(report["status"] == "passed" and any(
        s["name"] == "search" and s.get("exitCode") == 0 for s in report["stages"]),
        "search did not pass")
    shutil.copytree(source.parent, out / "mobile")
    return {"passed": ["search"], "receipt": "mobile/receipt.json"}


def real(out, ios=False):
    suite = "ios-sync-latency" if ios else "sync"
    lab = Path(os.environ["IOS_LAB" if ios else "REAL_LAB"])
    flags = ["--suite", suite, "--lab", lab]
    plan = json.loads(invoke("go", "run", "./e2e/real", "plan", *flags))
    if ios:
        require(plan["scenarios"] == ["hybrid_commit_tail"], "select hybrid_commit_tail only")
    else:
        require(len(plan["nodes"]) == 2 and plan["scenarios"] == ["pairwise"]
                and plan["planned_measurements"] == 2, "select a single two-host pairwise run")
    invoke("go", "run", "./e2e/real", "run", *flags, "--out", out / "real")
    report = read(out / "real/public/manifest.json")
    require(report["status"] == "passed" and not report.get("cleanup_errors"), "real run incomplete")
    if ios:
        data = report["ios_sync_latency"]
        require(data["installed_app_verified"] and [(r["case"], r["status"]) for r in data["cases"]]
                == [("hybrid_commit_tail", "passed")], "missing receiver receipt")
        return {"passed": ["hybrid_commit_tail"]}
    rows = report["samples"]
    require(report["distinct_machine_identities"] == 2 and len(rows) == 2 and
            {(r["sender"], r["receiver"]) for r in rows} ==
            {(a, b) for a in plan["nodes"] for b in plan["nodes"] if a != b} and
            all(r["hash_verified"] and r["delivery_count"] == 1 for r in rows),
            "missing bidirectional exactly-once evidence")
    return {"passed": ["pairwise"], "observations": len(rows)}


def paint(out):
    from mobile.delivery import verify_paint

    lab = os.environ
    invoke(sys.executable, "-B", "e2e/mobile-to-desktop/run.py", "--pairs", "ios",
           "--ios-device", lab["IOS_DEVICE"], "--ios-app", lab["IOS_APP"],
           "--vm", lab["WINDOWS_VM"], "--guest-ip", lab["GUEST_IP"], "--host-ip", lab["HOST_IP"],
           "--paint-ios-fixture", lab["IOS_FIXTURE"], "--paint-formats", "png", "--output", out / "paint")
    report = read(out / "paint/manifest.json")
    row, = report["cases"]
    cleanup = report["cleanup"]
    require(report["status"] == row["status"] == "passed", "Paint did not pass")
    verify_paint(row, "png")
    require(cleanup["windows_ios"]["ok"] and all(cleanup[k] is True for k in
            ("private_root_removed", "ios_app_uninstalled", "ios_fixture_uninstalled", "local_derp_stopped")),
            "incomplete cross-app cleanup")
    return {"passed": ["ios-png"], "pixel_digest": row["paint_rgba_sha256"]}


# No device discovery or default target. The caller owns reservations and permissions.
LABS = {
    "desktop-native": (lambda out: desktop(out, "desktop-native-processes"), ()),
    "web": (web, ("UC_WEBSITE",)),
    "mobile": (mobile, ("IOS_DEVICE", "IOS_APP")),
    "real": (real, ("REAL_LAB",)),
    "ios-pair": (lambda out: real(out, ios=True), ("IOS_LAB",)),
    "paint": (paint, ("IOS_DEVICE", "IOS_APP", "WINDOWS_VM", "HOST_IP", "GUEST_IP", "IOS_FIXTURE")),
}


def replay(sample, lab_ready):
    run, keys = LABS[sample] if sample in LABS else (LOCAL[sample], ())
    return execute("sample", [sample], run, requires_lab=sample in LABS, lab_ready=lab_ready, keys=keys)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("sample", choices=[*LOCAL, *LABS])
    parser.add_argument("--lab-ready", action="store_true", help="confirm authorized reserved disposable lab")
    args = parser.parse_args()
    return replay(args.sample, args.lab_ready)


if __name__ == "__main__":
    sys.exit(main())
