#!/usr/bin/env python3
"""Run synthetic original-image clipboard intake on an isolated iOS Simulator."""

import argparse
import base64
import json
import sys
from pathlib import Path
import sqlite3
import subprocess
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "e2e"))
from mobile.driver import (
    APP_IDS, REPO as ROOT, mobile_version, run_flow, sha256_bytes, sha256_file, verify_virtual_device,
)

APP = APP_IDS["ios"]
FORMATS = ("png", "jpeg", "tiff", "webp", "gif", "heic", "heif")
FIXTURE = "app.uniclipboard.e2e.clipboard"
FLOW = ROOT / "app/mobile/e2e/flows/issue2738-ios-image.mjs"


def run(*args, check=True):
    try:
        return subprocess.run(args, cwd=ROOT, capture_output=True, text=True, check=check, timeout=180)
    except subprocess.CalledProcessError as error:
        # The clipboard fixture takes image bytes in its launch arguments.
        raise RuntimeError(f"{args[0]} exited {error.returncode}") from None
    except subprocess.TimeoutExpired:
        raise RuntimeError(f"{args[0]} timed out") from None


def database(device):
    base = Path.home() / "Library/Developer/CoreSimulator/Devices" / device / "data/Containers"
    paths = list(base.rglob("unic.db"))
    if len(paths) != 1:
        raise RuntimeError(f"expected one isolated Engine database, found {len(paths)}")
    return paths[0]


def latest(db):
    with sqlite3.connect(f"file:{db}?mode=ro", uri=True) as conn:
        row = conn.execute(
            "SELECT i.seq, i.kind, p.kind, p.mime, p.size, p.inline, p.blob "
            "FROM clip_items i JOIN clip_item_parts p ON p.item_seq=i.seq "
            "ORDER BY i.seq DESC, p.ord LIMIT 1"
        ).fetchone()
    return row


def fixture_receipt(device):
    container = run("xcrun", "simctl", "get_app_container", device, FIXTURE, "data").stdout.strip()
    return Path(container) / "Documents/clipboard-image-receipt.json"


def main():
    if sys.argv[1:] == ["--list"]:
        print(json.dumps(FORMATS))
        return
    parser = argparse.ArgumentParser()
    parser.add_argument("--device", required=True)
    parser.add_argument("--output", type=Path, required=True)
    selection = parser.add_mutually_exclusive_group()
    selection.add_argument("--skip", help="comma-separated completed MIME suffixes")
    selection.add_argument("--formats", help="comma-separated MIME suffixes in execution order")
    args = parser.parse_args()
    values = args.formats if args.formats is not None else args.skip
    selected = values.split(",") if values is not None else list(FORMATS)
    if len(set(selected)) != len(selected) or not set(selected) <= set(FORMATS):
        parser.error("select each known image format once")
    if args.skip is not None:
        selected = [kind for kind in FORMATS if kind not in selected]
    if not selected:
        parser.error("select at least one image format")
    verify_virtual_device("ios", args.device)
    args.output = args.output.resolve()
    args.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    source = ROOT / "engine/testdata/original-image-v2"
    inputs = {"png": source / "source.png", "jpeg": args.output / "source.jpg",
              "tiff": args.output / "source.tiff", "webp": source / "animation.webp",
              "gif": source / "animation.gif", "heic": source / "still.heic", "heif": source / "still.heif"}
    receipt = {
        "source_commit": run("git", "rev-parse", "HEAD").stdout.strip(),
        "device_sha256": sha256_bytes(args.device.encode()),
        "e2e": mobile_version(),
        "flow_sha256": sha256_file(FLOW),
        "status": "FAIL",
        "cases": [],
    }
    out = args.output / "receipt.json"
    for suffix in selected:
        path = inputs[suffix]
        case = {"mime": f"image/{suffix}"}
        receipt["cases"].append(case)
        out.write_text(json.dumps(receipt, indent=2) + "\n")
        try:
            if suffix in ("jpeg", "tiff"):
                run("sips", "-s", "format", suffix, str(inputs["png"]), "--out", str(path))
            case["source_sha256"] = sha256_file(path)
            before = latest(database(args.device))
            before_seq = before[0] if before else 0
            run("xcrun", "simctl", "terminate", args.device, FIXTURE, check=False)
            fixture_file = fixture_receipt(args.device)
            fixture_file.unlink(missing_ok=True)
            run(
                "xcrun", "simctl", "launch", args.device, FIXTURE,
                "-clipboardImageBase64", base64.b64encode(path.read_bytes()).decode(),
                "-clipboardImageType", case["mime"],
            )
            deadline = time.monotonic() + 20
            while time.monotonic() < deadline:
                if fixture_file.exists():
                    value = json.loads(fixture_file.read_text())
                    if value.get("source_sha256") == case["source_sha256"] and value.get("requested_type") == case["mime"]:
                        case["fixture"] = value
                        break
                time.sleep(0.25)
            else:
                raise RuntimeError("fixture did not confirm image bytes")
            if value["readback_sha256"] != case["source_sha256"]:
                raise RuntimeError("fixture pasteboard read-back differs from source")
            run("xcrun", "simctl", "launch", args.device, APP)
            run_flow("ios", args.device, FLOW, {}, args.output / suffix, timeout=180)
            deadline = time.monotonic() + 35
            while time.monotonic() < deadline:
                row = latest(database(args.device))
                if row and row[0] > before_seq:
                    break
                time.sleep(0.5)
            else:
                raise RuntimeError("Engine history did not gain a new image")
            seq, item_kind, part_kind, mime, size, inline, blob = row
            body = inline if inline is not None else (database(args.device).parent / "history" / blob / "data").read_bytes()
            case.update({
                "history_seq": seq, "history_kind": item_kind,
                "part_kind": part_kind, "part_mime": mime, "part_size": size,
                "stored_sha256": sha256_bytes(body),
            })
            if (item_kind, part_kind, mime, size, sha256_bytes(body)) != (
                "image", "rep", case["mime"], len(path.read_bytes()), case["source_sha256"]
            ):
                raise RuntimeError("Engine image kind, MIME, size, or bytes differ")
            case["status"] = "PASS"
        except Exception as error:
            case["status"] = "FAIL"
            case["first_error"] = str(error) if isinstance(error, RuntimeError) else type(error).__name__
            out.write_text(json.dumps(receipt, indent=2) + "\n")
            run("xcrun", "simctl", "io", args.device, "screenshot", str(args.output / f"{suffix}-first-failure.png"), check=False)
            raise
        out.write_text(json.dumps(receipt, indent=2) + "\n")
    receipt["status"] = "PASS"
    out.write_text(json.dumps(receipt, indent=2) + "\n")
    print(out)


if __name__ == "__main__":
    main()
