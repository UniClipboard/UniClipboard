#!/usr/bin/env python3
"""Run background Shizuku image capture against an isolated Android emulator.

Install the release app and clipboard fixture, start Shizuku, and select the
Shizuku background reading mode before running this harness. Root is used only
to inspect the disposable app's Engine history and temporary staging directory.
"""

import argparse
import hashlib
import sys
import json
import pathlib
import subprocess
import time


ROOT = pathlib.Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "e2e"))
from mobile.driver import sha256_file as digest, verify_virtual_device
from android_image import CASES, HISTORY, adb, newest

MODES = ("full", "minimal", "oversize")
STAGING = "/data/user/0/app.uniclipboard.shell/cache/unic-shizuku-clip"
SOURCE_FILES = [
    "app/expo/modules/unic-engine/android/build.gradle",
    "app/expo/modules/unic-engine/android/shizuku-provider-rules.pro",
    "app/expo/modules/unic-engine/android/src/main/aidl/app/uniclipboard/engine/IClipboardUserService.aidl",
    "app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/ClipboardUserService.kt",
    "app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/ShizukuClipboardController.kt",
    "app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/ShizukuUriReader.kt",
    "app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/OverlayClipboardController.kt",
    "app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/UnicEngineHost.kt",
    "app/expo/e2e/fixtures/android-clipboard/ClipboardFixture.java",
    "app/expo/e2e/fixtures/android-clipboard/ImageProvider.java",
    "app/expo/e2e/fixtures/android-clipboard/AndroidManifest.xml",
    "app/expo/e2e/fixtures/android-clipboard/build.sh",
    "app/expo/e2e/fixtures/android-clipboard/images/still-alt6.heif",
    "app/expo/e2e/android_image.py",
    "e2e/mobile/driver.py",
    "app/expo/e2e/android-shizuku-original-image.py",
]


def shell(device, *args):
    return adb(device, "shell", *args).decode().strip()


def installed_digest(device, path, api):
    if int(api) >= 26:
        return shell(device, "su", "0", "sha256sum", path).split()[0]
    return hashlib.sha256(adb(device, "exec-out", "su", "0", "cat", path)).hexdigest()


def stage_count(device):
    result = shell(device, "su", "0", "find", STAGING, "-type", "f")
    return len([line for line in result.splitlines() if line])


def put(device, name, mimes, *, multiple=False):
    command = ["am", "start", "-n", "app.uniclipboard.e2e.clipboard/.ClipboardFixture",
               "--es", "clipboardImage", name, "--es", "clipboardMimes", ",".join(mimes)]
    if multiple:
        command += ["--ez", "multipleItems", "true"]
    shell(device, *command)


def wait_for_new(device, before, seconds=25):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        row = newest(device)
        if row and row["seq"] > before:
            return row
        time.sleep(0.5)
    return newest(device)


def positive(device, key, mimes):
    name, expected_mime, source = CASES[key]
    before = newest(device)
    before_seq = before["seq"] if before else 0
    put(device, name, mimes)
    row = wait_for_new(device, before_seq)
    result = {"case": key, "advertised_mimes": mimes, "before_seq": before_seq,
              "after_seq": row["seq"] if row else 0, "source_size": source.stat().st_size,
              "source_sha256": digest(source)}
    if not row or row["seq"] <= before_seq:
        result["status"] = "FAIL"
        result["failure"] = "no_history_commit"
        return result
    result.update(kind=row["kind"], part_kind=row["part_kind"], mime=row["mime"],
                  stored_size=row["size"])
    data = (adb(device, "exec-out", "su", "0", "cat",
                       f"{HISTORY}/{row['blob']}/data") if row["blob"]
            else bytes.fromhex(row["inline_hex"]))
    result["stored_sha256"] = hashlib.sha256(data).hexdigest()
    result["status"] = "PASS" if (
        row["kind"] == "image" and row["part_kind"] == "rep"
        and row["mime"] == expected_mime and row["size"] == len(data)
        and result["source_sha256"] == result["stored_sha256"]
    ) else "FAIL"
    return result


def failure_codes(log):
    codes = []
    for line in log.splitlines():
        for marker in ("Image capture failed: ", "Background image capture failed: "):
            if marker in line:
                codes.append(line.split(marker, 1)[1].strip())
    return codes


def adb_failure(error):
    command = error.cmd if isinstance(error.cmd, (list, tuple)) else []
    subcommand = command[3] if len(command) > 3 else "unknown"
    shell_command = command[4] if subcommand == "shell" and len(command) > 4 else None
    if subcommand not in ("shell", "logcat", "exec-out"):
        subcommand = "other"
    if shell_command not in ("am", "su", "pm", "find"):
        shell_command = "other" if shell_command else None
    stderr = error.stderr or b""
    return {"adb_subcommand": subcommand, "shell_subcommand": shell_command,
            "adb_exit_code": error.returncode, "stderr_bytes": len(stderr),
            "stderr_sha256": hashlib.sha256(stderr).hexdigest()}


def multi_item_uri(device):
    before = newest(device)
    before_seq = before["seq"] if before else 0
    put(device, "still-alt5.heif", ["text/uri-list"], multiple=True)
    time.sleep(8)
    after = newest(device)
    after_seq = after["seq"] if after else 0
    result = {"case": "multi_item_uri_only_mime", "advertised_mimes": ["text/uri-list"],
              "clip_item_count": 2, "before_seq": before_seq, "after_seq": after_seq,
              "staged_file_count": stage_count(device)}
    result["status"] = "PASS" if after_seq == before_seq and result["staged_file_count"] == 0 else "FAIL"
    return result


def negative(device, name, mimes, *, expected_failure, timeout=30):
    before = newest(device)
    before_seq = before["seq"] if before else 0
    adb(device, "logcat", "-c")
    started = time.monotonic()
    put(device, name, mimes)
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        observed = adb(device, "logcat", "-d", "-s",
                              "UnicShizukuClip:*", "UnicEngineHost:*").decode()
        if failure_codes(observed):
            time.sleep(5)
            break
        time.sleep(0.5)
    after = newest(device)
    safe_log = adb(device, "logcat", "-d", "-s",
                          "UnicShizukuClip:*", "UnicEngineHost:*").decode()
    failures = failure_codes(safe_log)
    case = {"denied.heif": "denied_provider", "oversize.heif": "oversize_stream"}
    result = {"case": case.get(name, "wrong_container"),
              "advertised_mimes": mimes, "before_seq": before_seq,
              "after_seq": after["seq"] if after else 0,
              "staged_file_count": stage_count(device), "failure_codes": failures,
              "elapsed_seconds": round(time.monotonic() - started, 2)}
    if name == "oversize.heif":
        result["offered_stream_bytes"] = (128 << 20) + 1
    ok = result["after_seq"] == before_seq and result["staged_file_count"] == 0
    ok = ok and failures == [expected_failure]
    result["status"] = "PASS" if ok else "FAIL"
    return result, safe_log


def main():
    if sys.argv[1:] == ["--list"]:
        print(json.dumps(MODES))
        return
    parser = argparse.ArgumentParser()
    parser.add_argument("--device", required=True)
    parser.add_argument("--out", required=True, type=pathlib.Path)
    parser.add_argument("--app-apk", required=True, type=pathlib.Path)
    parser.add_argument("--fixture-apk", required=True, type=pathlib.Path)
    parser.add_argument("--only-oversize", action="store_true")
    parser.add_argument("--minimal", action="store_true")
    args = parser.parse_args()
    if args.only_oversize and args.minimal:
        parser.error("choose one case mode")
    args.out.mkdir(parents=True, exist_ok=True)
    if (args.out / "receipt.json").exists():
        parser.error("select a fresh output directory")
    verify_virtual_device("android", args.device)
    avd = adb(args.device, "emu", "avd", "name").decode().splitlines()[0]
    if not avd.startswith("Unic2738_Image_API"):
        parser.error("device is not an isolated Unic2738 image AVD")
    api = shell(args.device, "getprop", "ro.build.version.sdk")
    processes = shell(args.device, "ps", "-A") if int(api) >= 26 else shell(args.device, "ps")
    if "shizuku_server" not in processes or "app.uniclipboard.shell:clipboard" not in processes:
        parser.error("Shizuku server or clipboard UserService is not running")
    service_row = next(line for line in processes.splitlines()
                       if line.rstrip().endswith("app.uniclipboard.shell:clipboard"))
    service_uid, service_pid = service_row.split()[:2]
    service_records = adb(args.device, "logcat", "-d", "-s", "UserServiceManager:*").decode()
    service_versions = [line.split("version=", 1)[1].split(",", 1)[0]
                        for line in service_records.splitlines()
                        if "New service record app.uniclipboard.shell:" in line and "version=" in line]
    if not service_versions:
        parser.error("UserService version evidence is unavailable")
    prefs = shell(args.device, "su", "0", "cat",
                  "/data/data/app.uniclipboard.shell/shared_prefs/unic.background-sync.xml")
    if 'name="clipboard_access_method">shizuku<' not in prefs:
        parser.error("Shizuku background reading mode is not active")
    installed_app = shell(args.device, "pm", "path", "app.uniclipboard.shell").splitlines()[0]
    installed_app = installed_app.removeprefix("package:")
    installed_app_sha = installed_digest(args.device, installed_app, api)
    if installed_app_sha != digest(args.app_apk):
        parser.error("installed app APK does not match the supplied release APK")
    installed_fixture = shell(args.device, "pm", "path", "app.uniclipboard.e2e.clipboard").splitlines()[0]
    installed_fixture = installed_fixture.removeprefix("package:")
    installed_fixture_sha = installed_digest(args.device, installed_fixture, api)
    if installed_fixture_sha != digest(args.fixture_apk):
        parser.error("installed fixture APK does not match the supplied fixture APK")
    receipt = {
        "source_commit": subprocess.check_output(["git", "rev-parse", "HEAD"],
                                                  cwd=ROOT, text=True).strip(),
        "source_sha256": {name: digest(ROOT / name) for name in SOURCE_FILES},
        "device_sha256": hashlib.sha256(args.device.encode()).hexdigest(),
        "mode": "oversize" if args.only_oversize else "minimal" if args.minimal else "full",
        "api": api,
        "app_apk_sha256": digest(args.app_apk),
        "installed_app_apk_sha256": installed_app_sha,
        "fixture_apk_sha256": digest(args.fixture_apk),
        "installed_fixture_apk_sha256": installed_fixture_sha,
        "user_service_uid": service_uid,
        "user_service_pid": int(service_pid),
        "user_service_version": service_versions[-1],
        "cases": [],
    }
    case_stage = "preflight"
    try:
        if not args.only_oversize:
            case_stage = "heif_alt6"
            receipt["cases"].append(positive(args.device, "heif_alt6", ["image/heif"]))
            if not args.minimal and receipt["cases"][-1]["status"] == "PASS":
                case_stage = "heif_alt5"
                receipt["cases"].append(positive(args.device, "heif_alt5", ["text/uri-list"]))
            if not args.minimal and receipt["cases"][-1]["status"] == "PASS":
                case_stage = "multi_item_uri_only_mime"
                receipt["cases"].append(multi_item_uri(args.device))
            if not args.minimal and receipt["cases"][-1]["status"] == "PASS":
                case_stage = "wrong_container"
                result, _ = negative(args.device, "source.png", ["image/heic", "image/png"],
                                     expected_failure="invalid_argument")
                receipt["cases"].append(result)
            if receipt["cases"][-1]["status"] == "PASS":
                case_stage = "denied_provider"
                result, safe_log = negative(args.device, "denied.heif", ["image/heif"],
                                            expected_failure="permission_denied")
                receipt["cases"].append(result)
                (args.out / "safe-log.txt").write_text(safe_log)
        if not args.minimal and (args.only_oversize or receipt["cases"][-1]["status"] == "PASS"):
            case_stage = "oversize_stream"
            result, safe_log = negative(args.device, "oversize.heif", ["image/heif"],
                                        expected_failure="limit_exceeded", timeout=60)
            receipt["cases"].append(result)
            (args.out / "oversize-safe-log.txt").write_text(safe_log)
    except subprocess.CalledProcessError as error:
        receipt["first_error_type"] = "CalledProcessError"
        receipt["failure_stage"] = case_stage
        receipt["adb_failure"] = adb_failure(error)
    except Exception as error:
        receipt["first_error_type"] = type(error).__name__
        receipt["failure_stage"] = case_stage
    expected_count = 1 if args.only_oversize else 2 if args.minimal else 6
    receipt["status"] = "PASS" if len(receipt["cases"]) == expected_count and all(
        item["status"] == "PASS" for item in receipt["cases"]
    ) and "first_error_type" not in receipt else "FAIL"
    (args.out / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    screenshot = args.out / "final.png"
    screenshot.write_bytes(adb(args.device, "exec-out", "screencap", "-p"))
    receipt["screenshot_sha256"] = digest(screenshot)
    (args.out / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    print(args.out / "receipt.json")
    raise SystemExit(0 if receipt["status"] == "PASS" else 1)


if __name__ == "__main__":
    main()
