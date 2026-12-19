#!/usr/bin/env python3
"""Exercise native Android clipboard URI capture on a disposable emulator.

Run live-setup.mjs first. This harness requires root access only to inspect the
test app's private Engine history bytes; it never changes that storage.
"""

import argparse
import hashlib
import json
import pathlib
import shlex
import subprocess
import sys
import time


ROOT = pathlib.Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "e2e"))
from mobile.driver import verify_virtual_device

DB = "/data/user/0/app.uniclipboard.shell/files/unic-v2/unic.db"
HISTORY = "/data/user/0/app.uniclipboard.shell/files/unic-v2/history"
BASE = ROOT / "engine/testdata/original-image-v2"
IMAGES = pathlib.Path(__file__).resolve().parent / "fixtures/android-clipboard/images"
CASES = {
    "png": ("source.png", "image/png", BASE / "source.png"),
    "jpeg": ("source.jpg", "image/jpeg", IMAGES / "source.jpg"),
    "tiff": ("source.tiff", "image/tiff", IMAGES / "source.tiff"),
    "webp": ("animation.webp", "image/webp", BASE / "animation.webp"),
    "gif": ("animation.gif", "image/gif", BASE / "animation.gif"),
    "heic": ("still.heic", "image/heic", BASE / "still.heic"),
    "heif": ("still.heif", "image/heif", BASE / "still.heif"),
    "heif_alt": ("still-alt.heif", "image/heif", IMAGES / "still-alt.heif"),
    "heif_alt2": ("still-alt2.heif", "image/heif", IMAGES / "still-alt2.heif"),
    "heif_alt3": ("still-alt3.heif", "image/heif", IMAGES / "still-alt3.heif"),
    "heif_alt4": ("still-alt4.heif", "image/heif", IMAGES / "still-alt4.heif"),
    "heif_alt5": ("still-alt5.heif", "image/heif", IMAGES / "still-alt5.heif"),
    "heif_alt6": ("still-alt6.heif", "image/heif", IMAGES / "still-alt6.heif"),
}


def adb(device, *args, timeout=30):
    result = subprocess.run(["adb", "-s", device, *args], capture_output=True,
                            timeout=timeout, check=True)
    return result.stdout


def sql(device, query):
    command = f"sqlite3 {shlex.quote(DB)} {shlex.quote(query)}"
    return adb(device, "shell", f"su 0 {command}").decode().strip()


def newest(device):
    row = sql(device, "SELECT i.seq,i.kind,p.kind,p.mime,p.size,hex(p.inline),p.blob FROM "
              "clip_items i JOIN clip_item_parts p ON p.item_seq=i.seq "
              "ORDER BY i.seq DESC,p.ord LIMIT 1;")
    if not row:
        return None
    seq, kind, part_kind, mime, size, inline_hex, blob = row.split("|", 6)
    return dict(seq=int(seq), kind=kind, part_kind=part_kind, mime=mime,
                size=int(size), inline_hex=inline_hex, blob=blob)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def put_image(device, filename, mimes):
    adb(device, "shell", "am", "start", "-n",
        "app.uniclipboard.e2e.clipboard/.ClipboardFixture",
        "--es", "clipboardImage", filename,
        "--es", "clipboardMimes", ",".join(mimes))
    time.sleep(0.5)
    adb(device, "shell", "am", "start", "-n", "app.uniclipboard.shell/.MainActivity")


def capture(device, name, *, mimes=None, expected_error=False):
    filename, mime, source = CASES[name]
    source_data = source.read_bytes()
    before = newest(device)
    before_seq = before["seq"] if before else 0
    put_image(device, filename, mimes or [mime])
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        current = newest(device)
        if current and current["seq"] > before_seq:
            break
        time.sleep(0.4)
    else:
        current = newest(device)
    result = dict(source=name, advertised_mimes=mimes or [mime],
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
    verify_virtual_device("android", args.device)
    receipt = {
        "source_commit": subprocess.check_output(["git", "rev-parse", "HEAD"],
                                                 cwd=ROOT, text=True).strip(),
        "device": args.device,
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
