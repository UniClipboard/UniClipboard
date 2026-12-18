"""Replay one architecture sample with its owning suite. See README.md."""
import argparse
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

ROOT = Path(__file__).resolve().parents[2]


class Blocked(Exception):
    pass


class SampleFailure(Exception):
    pass


def require(condition, message):
    if not condition:
        raise SampleFailure(message)


def read(path):
    return json.loads(path.read_bytes())


def invoke(*argv, **env):
    # Child output can contain private lab values. Publish only selected observations.
    result = subprocess.run(argv, capture_output=True, env={**os.environ, **env})
    if result.returncode:
        sites = re.findall(rb"[a-zA-Z0-9_]+(?:_test)?\.(?:go|py|mjs):[0-9]+", result.stdout + result.stderr)
        detail = ", ".join(dict.fromkeys(site.decode() for site in sites[:10]))
        raise SampleFailure(f"{Path(argv[0]).name} exited {result.returncode} ({detail})")
    return result.stdout.decode(errors="replace")


def go_case(package, case, **env):
    selector = "/".join(f"^{part}$" for part in case.split("/"))
    events = invoke("go", "test", "-race", "-count=1", "-json", "-run", selector, package, **env)
    verdicts = {}
    for line in events.splitlines():
        event = json.loads(line)
        if event.get("Test") and event["Action"] in ("pass", "skip", "fail"):
            verdicts[event["Test"]] = event["Action"]
    if "skip" in verdicts.values():
        raise Blocked("required Go case skipped")
    require(verdicts.get(case) == "pass" and set(verdicts.values()) == {"pass"},
            "missing, skipped or failed case")
    return {"passed": sorted(verdicts)}


def engine(out):
    return go_case("./engine", "TestClipboardEchoE2E/verified-image-write")


def pasteboard(out):
    # Other platforms use the system clipboard and need separate authorization.
    if sys.platform != "darwin":
        raise Blocked("requires the isolated macOS named pasteboard")
    return go_case("./internal/nativeboard", "TestNativeImageEchoE2E")


def cli(out):
    return go_case("./e2e/cli", "TestCLI/content-formats", UNIC_E2E="1",
                   UNIC_E2E_BIN="", UNIC_E2E_ARTIFACTS=str(out / "cli"))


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
    invoke(sys.executable, "-B", "app/desktop/e2e/run.py", "--case", case, "--out", out / "desktop")
    report = read(out / "desktop/manifest.json")
    require(report["status"] == report["cases"][case]["status"] == "PASS", "missing Desktop case")
    return {"passed": [case]}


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
    lab = os.environ
    invoke(sys.executable, "-B", "e2e/mobile-to-desktop/run.py", "--pairs", "ios",
           "--ios-device", lab["IOS_DEVICE"], "--ios-app", lab["IOS_APP"],
           "--vm", lab["WINDOWS_VM"], "--guest-ip", lab["GUEST_IP"], "--host-ip", lab["HOST_IP"],
           "--paint-ios-fixture", lab["IOS_FIXTURE"], "--paint-formats", "png", "--output", out / "paint")
    report = read(out / "paint/manifest.json")
    row, = report["cases"]
    cleanup = report["cleanup"]
    require(report["status"] == row["status"] == "passed" and row["case_id"] == "ios-png"
            and row["stage"] == "complete" and row["paint"]["ok"]
            and row["paint_rgba_sha256"] == row["fixture_rgba_sha256"], "missing Paint observation")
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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("sample", choices=[*LOCAL, *LABS])
    parser.add_argument("--lab-ready", action="store_true", help="confirm authorized reserved disposable lab")
    args = parser.parse_args()
    os.chdir(ROOT)
    os.umask(0o077)
    base = Path(os.getenv("DEVLOOP_RESOURCE_OUT", ROOT / ".cache/e2e-samples")).resolve()
    base.mkdir(parents=True, exist_ok=True)
    out = Path(tempfile.mkdtemp(prefix=args.sample + "-", dir=base))
    start = time.monotonic()
    result = {"sample": args.sample, "status": "FAIL", "platform": platform.system(),
              "started": time.time(),
              "runner_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest()}
    tmp = None
    try:
        revision = invoke("git", "rev-parse", "HEAD").strip()
        result.update(revision=revision, dirty=bool(invoke("git", "status", "--porcelain")))
        if args.sample in LABS:
            run, keys = LABS[args.sample]
            missing = [key for key in keys if not os.environ.get(key)]
            if missing or not args.lab_ready:
                result.update(status="NOT_RUN", missing=missing, lab_ready=args.lab_ready)
                return 2
        else:
            run = LOCAL[args.sample]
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
        result["failure"] = str(error) if isinstance(error, SampleFailure) else type(error).__name__
        return 1
    finally:
        if tmp:
            result["scratch_removed"] = not Path(tmp).exists()
        result["duration_seconds"] = round(time.monotonic() - start, 3)
        (out / "result.json").write_text(json.dumps(result, indent=2) + "\n")
        print(result["status"], out / "result.json")


if __name__ == "__main__":
    sys.exit(main())
