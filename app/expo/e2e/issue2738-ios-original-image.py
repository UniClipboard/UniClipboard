#!/usr/bin/env python3
"""Run synthetic original-image clipboard intake on an isolated iOS Simulator."""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import time


ROOT = Path(__file__).resolve().parents[3]
APP = "app.uniclipboard.UniClipboard.dev"
FIXTURE = "app.uniclipboard.e2e.clipboard"
FLOW_RUNNER = ROOT / "e2e/mobile/run-flow.mjs"
FLOW = ROOT / "app/expo/e2e/flows/issue2738-ios-image.mjs"


def run(*args, check=True, env=None):
    try:
        return subprocess.run(args, cwd=ROOT, env=env, capture_output=True, text=True, check=check, timeout=180)
    except subprocess.CalledProcessError as error:
        # The clipboard fixture takes image bytes in its launch arguments.
        raise RuntimeError(f"{args[0]} exited {error.returncode}") from None
    except subprocess.TimeoutExpired:
        raise RuntimeError(f"{args[0]} timed out") from None


def digest(data):
    return hashlib.sha256(data).hexdigest()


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
    parser = argparse.ArgumentParser()
    parser.add_argument("--device", required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--skip", default="", help="comma-separated completed MIME suffixes")
    args = parser.parse_args()
    args.output = args.output.resolve()
    args.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    source = ROOT / "engine/testdata/original-image-v2"
    jpeg = args.output / "source.jpg"
    tiff = args.output / "source.tiff"
    run("sips", "-s", "format", "jpeg", str(source / "source.png"), "--out", str(jpeg))
    run("sips", "-s", "format", "tiff", str(source / "source.png"), "--out", str(tiff))
    inputs = [
        ("png", source / "source.png"),
        ("jpeg", jpeg),
        ("tiff", tiff),
        ("webp", source / "animation.webp"),
        ("gif", source / "animation.gif"),
        ("heic", source / "still.heic"),
        ("heif", source / "still.heif"),
    ]
    receipt = {
        "source_commit": run("git", "rev-parse", "HEAD").stdout.strip(),
        "device": args.device,
        "e2e": run("node", str(FLOW_RUNNER), "--version").stdout.strip(),
        "flow_sha256": digest(FLOW.read_bytes()),
        "cases": [],
    }
    out = args.output / "receipt.json"
    skipped = set(args.skip.split(","))
    for suffix, path in inputs:
        if suffix in skipped:
            continue
        case = {"mime": f"image/{suffix}", "source_sha256": digest(path.read_bytes())}
        receipt["cases"].append(case)
        out.write_text(json.dumps(receipt, indent=2) + "\n")
        try:
            before = latest(database(args.device))
            before_seq = before[0] if before else 0
            run("xcrun", "simctl", "terminate", args.device, FIXTURE, check=False)
            run(
                "xcrun", "simctl", "launch", args.device, FIXTURE,
                "-clipboardImageBase64", base64.b64encode(path.read_bytes()).decode(),
                "-clipboardImageType", case["mime"],
            )
            fixture_file = fixture_receipt(args.device)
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
            run(
                "node", str(FLOW_RUNNER), "--platform", "ios", "--device", args.device,
                "--flow", str(FLOW), "--output", str(args.output / suffix),
                env=dict(os.environ, APP_ID=APP),
            )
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
                "stored_sha256": digest(body),
            })
            if (item_kind, part_kind, mime, size, digest(body)) != (
                "image", "rep", case["mime"], len(path.read_bytes()), case["source_sha256"]
            ):
                raise RuntimeError("Engine image kind, MIME, size, or bytes differ")
            case["status"] = "PASS"
        except Exception as error:
            case["status"] = "FAIL"
            case["first_error"] = str(error)
            run("xcrun", "simctl", "io", args.device, "screenshot", str(args.output / f"{suffix}-first-failure.png"), check=False)
            out.write_text(json.dumps(receipt, indent=2) + "\n")
            raise
        out.write_text(json.dumps(receipt, indent=2) + "\n")
    print(out)


if __name__ == "__main__":
    main()
