#!/usr/bin/env python3
"""Exercise native Android clipboard URI capture on a disposable emulator.

Run live-setup.mjs first. This harness requires root access to read the fixture's
write receipt and the app's Engine history bytes. It never edits that storage.
"""

import argparse
import json
import pathlib
import secrets
import subprocess
import sys
import time

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[3] / "e2e"))
from mobile.driver import REPO as ROOT, sha256_bytes as sha, verify_virtual_device
from android_image import APP_ID, CASES, HISTORY, adb, newest


def put_image(device, filename, mimes):
    token = secrets.token_hex(16)
    started = time.monotonic()
    adb(device, "shell", "am", "start", "-n",
        "app.uniclipboard.e2e.clipboard/.ClipboardFixture",
        "--es", "clipboardImage", filename,
        "--es", "clipboardMimes", ",".join(mimes), "--es", "writeReceipt", token)
    # A matching readback proves this request reached the focused fixture.
    # A stale receipt must also fail the negative MIME case.
    path = "/data/user/0/app.uniclipboard.e2e.clipboard/files/image-write"
    while time.monotonic() - started < 12:
        if adb(device, "shell", f"su 0 sh -c 'if [ -f {path} ]; then cat {path}; fi'", timeout=3) == token.encode():
            confirmed_ms = round((time.monotonic() - started) * 1000)
            adb(device, "shell", "am", "start", "-n", f"{APP_ID}/app.uniclipboard.engine.HomeActivity")
            return confirmed_ms
        time.sleep(0.1)
    return None


def capture(device, name, *, mimes=None, expected_error=False):
    filename, mime, source = CASES[name]
    source_data = source.read_bytes()
    before = newest(device)
    before_seq = before["seq"] if before else 0
    write_ms = put_image(device, filename, mimes or [mime])
    if write_ms is None:
        return dict(source=name, status="FAIL", before_seq=before_seq,
                    error="fixture clipboard readback not confirmed")
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        current = newest(device)
        if current and current["seq"] > before_seq:
            break
        time.sleep(0.4)
    else:
        current = newest(device)
    result = dict(source=name, write_confirmed_ms=write_ms, advertised_mimes=mimes or [mime],
                  source_size=len(source_data), source_sha256=sha(source_data),
                  before_seq=before_seq, after_seq=current["seq"] if current else 0)
    if expected_error:
        result["status"] = "PASS" if result["after_seq"] == before_seq else "FAIL"
        result["expected"] = "selected invalid container; no history commit"
        return result
    if not current or current["seq"] <= before_seq:
        result["status"] = "FAIL"
        result["error"] = "no new history item"
        return result
    result.update(kind=current["kind"], part_kind=current["part_kind"],
                  mime=current["mime"], stored_size=current["size"])
    if current["blob"]:
        stored = adb(device, "exec-out", "su", "0", "cat", f"{HISTORY}/{current['blob']}/data")
    else:
        stored = bytes.fromhex(current["inline_hex"])
    result["stored_sha256"] = sha(stored)
    result["status"] = "PASS" if (
        current["kind"] == "image" and current["part_kind"] == "rep"
        and current["mime"] == mime and current["size"] == len(source_data)
        and result["stored_sha256"] == result["source_sha256"]
    ) else "FAIL"
    return result


def main():
    if sys.argv[1:] == ["--list"]:
        print(json.dumps(list(CASES)))
        return
    parser = argparse.ArgumentParser()
    parser.add_argument("--device", required=True)
    parser.add_argument("--out", type=pathlib.Path, required=True)
    parser.add_argument("--formats", default="png,jpeg,tiff,webp,gif,heic,heif")
    parser.add_argument("--negative", action="store_true")
    args = parser.parse_args()
    formats = args.formats.split(",")
    if len(set(formats)) != len(formats) or any(item not in CASES for item in formats):
        parser.error("select each known image format once")
    args.out.mkdir(parents=True, exist_ok=True)
    if (args.out / "receipt.json").exists():
        parser.error("select a fresh output directory")
    health = verify_virtual_device("android", args.device, require_ready=True)
    receipt = {
        "emulator_health": health,
        "source_commit": subprocess.check_output(["git", "rev-parse", "HEAD"],
                                                 cwd=ROOT, text=True).strip(),
        "device_sha256": sha(args.device.encode()),
        "api": adb(args.device, "shell", "getprop", "ro.build.version.sdk").decode().strip(),
        "model": adb(args.device, "shell", "getprop", "ro.product.model").decode().strip(),
        "cases": [],
    }
    try:
        for name in formats:
            mimes = ["image/png", "image/gif"] if name == "gif" else None
            result = capture(args.device, name, mimes=mimes)
            receipt["cases"].append(result)
            print(name, result["status"], result.get("mime", ""), flush=True)
            if result["status"] != "PASS":
                break
        if args.negative and all(case["status"] == "PASS" for case in receipt["cases"]):
            result = capture(args.device, "png", mimes=["image/heic", "image/png"],
                             expected_error=True)
            receipt["cases"].append(result)
            print("wrong_mime", result["status"], flush=True)
    except Exception as error:
        # Subprocess arguments can include a serial and private paths.
        receipt["first_error"] = type(error).__name__
    receipt["status"] = "PASS" if len(receipt["cases"]) == len(formats) + int(args.negative) and all(
        case["status"] == "PASS" for case in receipt["cases"]
    ) and "first_error" not in receipt else "FAIL"
    (args.out / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    (args.out / "final.png").write_bytes(adb(args.device, "exec-out", "screencap", "-p"))
    print(args.out / "receipt.json")
    if receipt["status"] != "PASS":
        sys.exit(1)


if __name__ == "__main__":
    main()
