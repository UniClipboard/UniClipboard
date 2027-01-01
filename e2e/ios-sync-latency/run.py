#!/usr/bin/env python3
"""Compare image send routes with two isolated iOS Simulators."""

import argparse
from contextlib import ExitStack, closing, contextmanager, suppress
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
import sys
import time
from urllib.request import urlopen
import zlib


HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
FLOW_RUNNER = ROOT / "e2e/mobile/run-flow.mjs"
APP_ID = "app.uniclipboard.UniClipboard.dev"
SIMCTL = ["xcrun", "simctl"]
CASES = {
    "p2p_healthy": (False, 0, "0s"),
    "hybrid_healthy": (True, 0, "0s"),
    "p2p_paced": (False, 300, "0s"),
    "p2p_long": (False, 35, "0s"),
    "p2p_clipboard": (False, 140, "0s"),
    "hybrid_paced": (True, 300, "0s"),
    "hybrid_commit_tail": (True, 300, "20.5s"),
}


class CleanupError(RuntimeError):
    pass


def command(args, *, env=None, timeout=90):
    result = subprocess.run(args, cwd=ROOT, env=env, capture_output=True,
                            text=True, timeout=timeout)
    if result.returncode:
        summary = result.stderr.strip() or result.stdout.strip()
        raise RuntimeError(f"{Path(args[0]).name} exited with {result.returncode}. {summary[-1500:]}")
    return result.stdout


def mobile_command(*args, timeout=30, case=""):
    try:
        result = subprocess.run(
            ["node", str(FLOW_RUNNER), *args], cwd=ROOT, stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL, timeout=timeout,
            env=dict(os.environ, APP_ID=APP_ID, UNIC_IOS_LATENCY_CASE=case),
        )
    except subprocess.TimeoutExpired:
        raise RuntimeError(f"Mobile E2E runner timed out after {timeout}s") from None
    if result.returncode:
        raise RuntimeError(f"Mobile E2E runner exited {result.returncode}")
    return result.stdout.decode().strip()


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
    failed = False
    for device in devices:
        try:
            stopped = subprocess.run(SIMCTL + ["terminate", device, APP_ID],
                                     capture_output=True, text=True, timeout=12)
            failed |= stopped.returncode != 0 and "found nothing to terminate" not in stopped.stderr
        except (OSError, subprocess.TimeoutExpired):
            failed = True
    if failed:
        raise CleanupError("could not stop an owned simulator Shell")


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
        launched = []
        try:
            pace_sender = name == "p2p_long"
            row["paced_role"] = ("sender" if pace_sender else "receiver") if rate else None
            launched.append(args.receiver)
            sim_launch(args.receiver, receiver, map_url, rate=0 if pace_sender else rate, samples=samples_path)
            launched.append(args.sender)
            sim_launch(args.sender, sender, map_url, rate=rate if pace_sender else 0, samples=samples_path)
            wait_for(lambda: all(any(r["msg"] == "engine.started" for r in window_logs(p))
                                 for p in (sender, receiver)), "both simulator Engines", 45)
            screenshot(args.sender, out / "before.png")
            before_ms = time.time_ns() // 1_000_000
            mobile_command("--platform", "ios", "--device", args.sender,
                           "--flow", str(HERE / "send.mjs"), "--output", str(out / "mobile"),
                           timeout=175, case=name)

            receipt = wait_for(lambda: authenticated_receipt(sender, before_ms), "authenticated sender receipt", 10)
            row["receipt"] = receipt
            row["remote_receipt_ms"] = receipt["receipt_ms"] - receipt["started_ms"]
            if name == "p2p_long" and row["remote_receipt_ms"] <= 60_000:
                raise RuntimeError("the authenticated receipt did not cross the old UI timeout")
            # The mobile driver can stop the sender when it releases the session.
            captures = list((out / "mobile/results").rglob("*-sent.png"))
            if len(captures) != 1:
                raise RuntimeError("expected one in-session sender screenshot")
            shutil.copyfile(captures[0], out / "sender.png")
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
                terminate_shells(launched)
            except CleanupError:
                row["cleanup_failed"] = True
                raise
            finally:
                if "relay" not in row:
                    with suppress(OSError, ValueError):
                        row["relay"] = relay_metrics()
                with suppress(OSError):
                    row["sender_records"] = window_logs(sender)
                (out / "receipt.json").write_text(json.dumps(row, indent=2) + "\n")


def hashes(directory, files):
    return {str(p): hashlib.sha256((directory / p).read_bytes()).hexdigest() for p in files}


def inspect_lab(args):
    args.app = args.app.resolve(strict=True)
    with (args.app / "Info.plist").open("rb") as f:
        info = plistlib.load(f)
    if info.get("CFBundleIdentifier") != APP_ID or info.get("CFBundleSupportedPlatforms") != ["iPhoneSimulator"]:
        raise RuntimeError("use the Release iOS Simulator Shell artifact")
    known = json.loads(command(SIMCTL + ["list", "devices", "booted", "-j"]))
    booted = {
        d["udid"].upper(): {
            "name": d["name"], "uuid": d["udid"].upper(),
            "runtime": "iOS " + runtime.split(".iOS-", 1)[1].replace("-", "."),
        }
        for runtime, entries in known["devices"].items() if ".iOS-" in runtime
        for d in entries if d["state"] == "Booted" and d.get("isAvailable", True)
    }
    if args.sender not in booted or args.receiver not in booted:
        raise RuntimeError("use two booted disposable iOS Simulators")
    app_files = (info["CFBundleExecutable"], "Assets.car", "Frameworks/UnicCore.framework/UnicCore")
    return {
        "devices": {role: booted[getattr(args, role)] for role in ("sender", "receiver")},
        "xcode_version": command(["xcodebuild", "-version"]).strip(),
        "app_version": info["CFBundleShortVersionString"],
        "app": hashes(args.app, app_files),
    }


@contextmanager
def claim_simulators(devices):
    import fcntl

    locks = Path.home() / "Library" / "Caches" / "unic-ios-latency"
    locks.mkdir(mode=0o700, parents=True, exist_ok=True)
    with ExitStack() as stack:
        for device in sorted(devices):
            handle = stack.enter_context((locks / device).open("a"))
            try:
                fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError as error:
                raise RuntimeError("an iOS latency run already owns one of the selected simulators") from error
        yield


def run_matrix(args, manifest):
    out = args.output.resolve()
    out.mkdir(parents=True, exist_ok=False, mode=0o700)
    png = out / "fixture.png"
    manifest.update(fixture=make_png(png), cases={})
    manifest["source_head"] = args.source_head or command(["git", "rev-parse", "HEAD"]).strip()
    if not args.source_head:
        manifest["tracked_go_diff_sha256"] = hashlib.sha256(subprocess.check_output(
            ["git", "diff", "--binary", "--", "*.go"], cwd=ROOT)).hexdigest()
    manifest_path = out / "manifest.json"
    manifest_path.write_text(json.dumps(manifest, indent=2) + "\n")
    lab, derp_bin = out / "lab", out / "derp"
    for exe, package in ((lab, "./e2e/ios-sync-latency/lab"), (derp_bin, "./e2e/mobile-to-desktop/derp")):
        command(["go", "build", "-mod=readonly", "-buildvcs=false", "-o", exe, package],
                env=dict(os.environ, GOFLAGS="", CGO_ENABLED="0", GOWORK="off", TMPDIR="/private/tmp"),
                timeout=120)
    for device in (args.sender, args.receiver):
        command(SIMCTL + ["install", device, args.app], timeout=90)
        installed = Path(command(SIMCTL + ["get_app_container", device, APP_ID, "app"]).strip())
        if hashes(installed, manifest["app"]) != manifest["app"]:
            raise RuntimeError("installed Shell differs from the inspected artifact")
    manifest["installed_app_verified"] = True
    manifest_path.write_text(json.dumps(manifest, indent=2) + "\n")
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
                if isinstance(error, CleanupError):
                    manifest["cleanup_failed"] = True
                    raise
            finally:
                manifest_path.write_text(json.dumps(manifest, indent=2) + "\n")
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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--list-cases", action="store_true")
    mode.add_argument("--doctor", action="store_true")
    parser.add_argument("--app", type=Path)
    parser.add_argument("--sender")
    parser.add_argument("--receiver")
    parser.add_argument("--output", type=Path)
    parser.add_argument("--source-head", help="source revision supplied by the real E2E controller")
    parser.add_argument("--case", choices=CASES, action="append")
    args = parser.parse_args()
    if args.list_cases:
        print(json.dumps(list(CASES)))
        return
    if not (args.app and args.sender and args.receiver and (args.doctor or args.output)):
        parser.error("--app, --sender and --receiver are required, and runs require --output")
    args.sender, args.receiver = args.sender.upper(), args.receiver.upper()
    if args.sender == args.receiver:
        parser.error("sender and receiver must be different simulators")
    if args.case and len(args.case) != len(set(args.case)):
        parser.error("each case must be requested once per output directory")
    if sys.platform != "darwin" or sys.version_info < (3, 11):
        parser.error("the iOS simulator suite requires macOS and Python 3.11 or newer")
    try:
        manifest = inspect_lab(args)
        manifest["tools"] = {"e2e": mobile_command("--version")}
        if args.doctor:
            command(["codesign", "--verify", "--deep", "--strict", args.app])
            manifest["tools"].update({
                "python": sys.version.split()[0],
                "go": command(["go", "version"]).strip(),
            })
            print(json.dumps(manifest))
            return
        with claim_simulators((args.sender, args.receiver)):
            run_matrix(args, manifest)
    except (KeyError, OSError, RuntimeError, ValueError, subprocess.SubprocessError) as error:
        parser.exit(1, f"{error}\n")
    except KeyboardInterrupt:
        parser.exit(130, "iOS simulator run interrupted\n")


if __name__ == "__main__":
    main()
