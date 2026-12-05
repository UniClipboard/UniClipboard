#!/usr/bin/env python3
"""Compare image send routes with two isolated iOS Simulators."""

import argparse
from contextlib import closing, contextmanager, suppress
import csv
from datetime import datetime
import hashlib
import json
import os
from pathlib import Path
import plistlib
import random
import shutil
import sqlite3
import struct
import subprocess
import time
from urllib.request import urlopen
import zlib


HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
APP_ID = "app.uniclipboard.shell"
SIMCTL = ["xcrun", "simctl"]
CASES = {
    "p2p_healthy": (False, 0, "0s"),
    "hybrid_healthy": (True, 0, "0s"),
    "p2p_paced": (False, 300, "0s"),
    "hybrid_paced": (True, 300, "0s"),
    "hybrid_commit_tail": (True, 300, "20.5s"),
}


def command(args, *, env=None, timeout=90):
    result = subprocess.run(args, cwd=ROOT, env=env, capture_output=True,
                            text=True, timeout=timeout)
    if result.returncode:
        summary = result.stderr.strip() or result.stdout.strip()
        raise RuntimeError(f"{Path(args[0]).name} exited with {result.returncode}. {summary[-1500:]}")
    return result.stdout


def wait_for(check, label, timeout, interval=0.1):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = check()
        if value:
            return value
        time.sleep(interval)
    raise RuntimeError(f"timed out waiting for {label}")


def ready_file(path):
    try:
        return json.loads(path.read_text())
    except (FileNotFoundError, json.JSONDecodeError):
        return None


@contextmanager
def launch(args, log_path, env=None):
    with log_path.open("w") as log:
        proc = subprocess.Popen(args, cwd=ROOT, env=env, stdout=log, stderr=log)
        try:
            yield proc
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()


def read_ready(proc, path):
    def read():
        if proc.poll() is not None:
            raise RuntimeError(f"fixture exited before writing {path.name}")
        return ready_file(path)

    return wait_for(read, path.name, 10)


def make_png(path):
    width, height = 960, 832
    rng = random.Random(42)
    raw = b"".join(b"\0" + rng.randbytes(width * 3) for _ in range(height))

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0))
    png += chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b"")
    path.write_bytes(png)
    return {"bytes": len(png), "sha256": hashlib.sha256(png).hexdigest()}


def window_logs(root):
    records = []
    for path in (root / "logs").rglob("*.jsonl"):
        for line in path.read_bytes().splitlines():
            try:
                entry = json.loads(line)
            except json.JSONDecodeError:
                continue
            if entry.get("msg") in {"sync.peer_send", "sync.transfer", "sync.relay_send", "pipeline.failed", "pipeline.completed", "engine.started"}:
                records.append(entry)
    return sorted(records, key=lambda row: datetime.fromisoformat(row["time"]))


def authenticated_receipt(profile, since_ms):
    records = []
    for segment in (profile / "audit-segments").glob("*.sqlite"):
        with closing(sqlite3.connect(segment.as_uri() + "?mode=ro", uri=True, timeout=1)) as db:
            db.row_factory = sqlite3.Row
            records.extend(dict(row) for row in db.execute("""
                SELECT a.started_ms, t.updated_ms AS receipt_ms, t.receipt_stage,
                       t.p2p_outcome, t.relay_outcome
                FROM audit_attempts a JOIN audit_targets t ON a.attempt_id = t.attempt_id
                WHERE a.started_ms >= ? AND t.receipt_stage = 'remote_received'
                """, (since_ms,)))
    if len(records) > 1:
        raise RuntimeError("expected just one sender receipt")
    return next(iter(records), None)


def sim_launch(device, profile, map_url, *, rate=0, samples=""):
    env = dict(os.environ, SIMCTL_CHILD_UNIC_TAILCAT_DERP_MAP_URL=map_url,
               SIMCTL_CHILD_UNIC_UPDATE_BASE_URL="http://127.0.0.1:1",
               SIMCTL_CHILD_UNIC_MOBILE_DATA_DIR=str(profile),
               SIMCTL_CHILD_UNIC_MOBILE_CACHE_DIR=str(profile / "cache"),
               SIMCTL_CHILD_UNIC_IOS_LATENCY_BODY_KIB_S=str(rate),
               SIMCTL_CHILD_UNIC_IOS_LATENCY_BODY_SAMPLES=str(samples))
    command(SIMCTL + ["launch", "--terminate-running-process", device, APP_ID], env=env, timeout=30)


def screenshot(device, path):
    command(SIMCTL + ["io", device, "screenshot", str(path)], timeout=15)


def terminate_shells(devices):
    for device in devices:
        with suppress(OSError, subprocess.TimeoutExpired):
            subprocess.run(SIMCTL + ["terminate", device, APP_ID], capture_output=True, timeout=12)


def run_case(name, args, lab, map_url, png, out):
    hybrid, rate, delay = CASES[name]
    profiles = out / "profiles"
    sender = profiles / "sender"
    receiver = profiles / "receiver"
    ready_path = out / "relay-ready.json"
    samples_path = out / "p2p-body.tsv"
    row = {"case": name, "relay_enabled": hybrid, "p2p_body_kib_s": rate, "relay_commit_delay": delay}
    with launch([lab, "relay", "--ready", ready_path, "--commit-delay", delay], out / "relay.log") as srv:
        origin = read_ready(srv, ready_path)["url"]

        def relay_metrics():
            with urlopen(origin + "/fixture/status", timeout=4) as res:
                return json.load(res)

        seed = [lab, "seed", "--root", profiles, "--derp-map", map_url, "--png", png]
        if hybrid:
            seed.extend(["--relay", origin])
        expected = json.loads(command(seed, timeout=75))
        row["fixture"] = expected
        inspect = [lab, "inspect", "--root", receiver, "--sha256", expected["fixture_sha256"]]
        if json.loads(command(inspect, timeout=10))["matched"] != 0:
            raise RuntimeError("receiver history already contains the fixture")
        try:
            sim_launch(args.receiver, receiver, map_url, rate=rate, samples=samples_path)
            sim_launch(args.sender, sender, map_url)
            wait_for(lambda: all(any(r["msg"] == "engine.started" for r in window_logs(p))
                                 for p in (sender, receiver)), "both simulator Engines", 45)
            screenshot(args.sender, out / "before.png")
            before_ms = time.time_ns() // 1_000_000
            flow = HERE / "send.yaml"
            maestro = [args.maestro, "test", "--udid", args.sender, str(flow),
                       "--test-output-dir", str(out / "maestro")]
            maestro_env = dict(os.environ, MAESTRO_CLI_NO_ANALYTICS="1", MAESTRO_CLI_DISABLE_UPDATE_CHECK="1")
            with (out / "maestro.log").open("w") as log:
                subprocess.run(maestro, cwd=ROOT, env=maestro_env, stdout=log,
                               stderr=log, timeout=175, check=True)

            receipt = wait_for(lambda: authenticated_receipt(sender, before_ms), "authenticated sender receipt", 10)
            row["receipt"] = receipt
            row["remote_receipt_ms"] = receipt["receipt_ms"] - receipt["started_ms"]
            screenshot(args.sender, out / "sender.png")
            row["relay"] = relay_metrics()
            row["route"] = next((route for route in ("p2p", "relay")
                                 if receipt[f"{route}_outcome"] == "remote_received"), None)
            screenshot(args.receiver, out / "receiver.png")
            row["receiver"] = json.loads(command(inspect, timeout=10))
            if (row["receiver"]["matched"] != 1 or row["receiver"]["bytes"] != expected["fixture_bytes"]
                    or row["receiver"]["sha256"] != expected["fixture_sha256"]):
                raise RuntimeError("receiver history did not contain exactly one matching image")
            row["receiver_commit_ms"] = row["receiver"]["created_at_ms"] - receipt["started_ms"]
            if not 0 <= row["receiver_commit_ms"] <= row["remote_receipt_ms"]:
                raise RuntimeError("receiver commit did not precede the authenticated receipt")
            if rate and samples_path.exists():
                row["p2p_body_samples"] = [tuple(map(int, s.split())) for s in samples_path.read_text().splitlines()]
            if row["route"] != "p2p" or row["relay"]["events"]:
                raise RuntimeError("expected a P2P receipt without Relay transfer requests")
            if rate:
                samples = row.get("p2p_body_samples", [])
                completed = [total for _, total, received in samples if received == total]
                if sum(completed) < expected["fixture_bytes"] or not any(0 < received < total for _, total, received in samples):
                    raise RuntimeError("the paced reads do not cover the complete image")
                if row["remote_receipt_ms"] < 900 * expected["fixture_bytes"] / (rate << 10):
                    raise RuntimeError("paced P2P finished too soon for the configured bandwidth")
            return row
        except (OSError, RuntimeError, ValueError, sqlite3.Error, subprocess.SubprocessError) as error:
            row["failure"] = str(error)
            with suppress(OSError, RuntimeError, subprocess.SubprocessError):
                screenshot(args.sender, out / "failure.png")
            raise
        finally:
            try:
                if "relay" not in row:
                    with suppress(OSError, ValueError):
                        row["relay"] = relay_metrics()
                with suppress(OSError):
                    row["sender_records"] = window_logs(sender)
                (out / "receipt.json").write_text(json.dumps(row, indent=2) + "\n")
            finally:
                terminate_shells((args.sender, args.receiver))


def hashes(directory, files):
    return {str(p): hashlib.sha256((directory / p).read_bytes()).hexdigest() for p in files}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app", required=True, type=Path)
    parser.add_argument("--sender", required=True)
    parser.add_argument("--receiver", required=True)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--case", choices=CASES, action="append")
    parser.add_argument("--maestro", default=shutil.which("maestro") or "maestro")
    args = parser.parse_args()
    args.sender, args.receiver = args.sender.upper(), args.receiver.upper()
    if args.sender == args.receiver:
        parser.error("sender and receiver must be different simulators")
    if args.case and len(args.case) != len(set(args.case)):
        parser.error("each case must be requested once per output directory")
    args.app = args.app.resolve(strict=True)
    with (args.app / "Info.plist").open("rb") as f:
        info = plistlib.load(f)
    if info["CFBundleIdentifier"] != APP_ID or info["CFBundleSupportedPlatforms"] != ["iPhoneSimulator"]:
        parser.error("use the Release iOS Simulator Shell artifact")
    known = json.loads(command(SIMCTL + ["list", "devices", "booted", "-j"]))
    booted = {d["udid"].upper(): d["name"] for runtime, entries in known["devices"].items()
              if ".iOS-" in runtime for d in entries if d["state"] == "Booted"}
    devices = (args.sender.upper(), args.receiver.upper())
    if any(d not in booted for d in devices):
        parser.error("use two booted disposable iOS Simulators")
    out = args.output.resolve()
    out.mkdir(parents=True, exist_ok=False, mode=0o700)
    png = out / "fixture.png"
    source = command(["git", "rev-parse", "HEAD"]).strip()
    app_files = (info["CFBundleExecutable"], "main.jsbundle", "Frameworks/UnicCore.framework/UnicCore")
    manifest = {"source_head": source, "tracked_go_diff_sha256": hashlib.sha256(
                    subprocess.check_output(["git", "diff", "--binary", "--", "*.go"], cwd=ROOT)).hexdigest(),
                "devices": {role: {"name": booted[d], "uuid": d}
                            for role, d in zip(("sender", "receiver"), devices)},
                "xcode_version": command(["xcodebuild", "-version"]).strip(),
                "app_version": info["CFBundleShortVersionString"],
                "app": hashes(args.app, app_files),
                "fixture": make_png(png), "cases": {}}
    lab, derp_bin = out / "lab", out / "derp"
    for exe, package in ((lab, "./e2e/ios-sync-latency/lab"), (derp_bin, "./e2e/mobile-to-desktop/derp")):
        command(["go", "build", "-o", exe, package], env=dict(os.environ, GOWORK="off", TMPDIR="/private/tmp"), timeout=120)
    for device in devices:
        command(SIMCTL + ["install", device, args.app], timeout=90)
        installed = Path(command(SIMCTL + ["get_app_container", device, APP_ID, "app"]).strip())
        if hashes(installed, app_files) != manifest["app"]:
            raise RuntimeError(f"installed Shell differs on {booted[device]}")
    derp_ready = out / "derp-ready.json"
    with launch([derp_bin, "--ready", derp_ready], out / "derp.log") as proc:
        map_url = read_ready(proc, derp_ready)["map_url"]
        for name in args.case or CASES:
            case_out = out / name
            case_out.mkdir()
            print(f"Running {name}", flush=True)
            try:
                row = run_case(name, args, lab, map_url, png, case_out)
                manifest["cases"][name] = {"passed": True, "receipt": f"{name}/receipt.json",
                                           "remote_receipt_ms": row["remote_receipt_ms"],
                                           "receiver_commit_ms": row["receiver_commit_ms"], "route": row["route"]}
                print(f"{name}: {row['remote_receipt_ms']} ms {row['route']}", flush=True)
            except (OSError, ValueError, RuntimeError, sqlite3.Error, subprocess.SubprocessError) as error:
                manifest["cases"][name] = {"passed": False, "error": type(error).__name__, "detail": str(error)}
                print(f"{name}: {error}", flush=True)
            finally:
                (out / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    with (out / "cases.csv").open("w", newline="") as f:
        writer = csv.writer(f)
        writer.writerow(["case", "route", "receiver_commit_ms", "remote_receipt_ms"])
        for case, row in manifest["cases"].items():
            writer.writerow([case, row.get("route"), row.get("receiver_commit_ms"), row.get("remote_receipt_ms")])
    files = ["fixture.png", "manifest.json", "cases.csv"]
    for case in manifest["cases"]:
        files.extend(str(p.relative_to(out)) for p in sorted((out / case).glob("*.png")))
        files.extend(str(p.relative_to(out)) for p in (out / case).glob("receipt.json"))
        files.extend(str(p.relative_to(out)) for p in (out / case).glob("p2p-body.tsv"))
    (out / "SHA256SUMS").write_text("".join(f"{digest}  {name}\n" for name, digest in hashes(out, files).items()))
    if any(not row["passed"] for row in manifest["cases"].values()):
        raise SystemExit(1)


if __name__ == "__main__":
    main()
