#!/usr/bin/env python3
"""End-to-end iOS Transfer UX & Send/Receive Feedback acceptance runner (TX-01..TX-10).

Pairs an isolated local desktop daemon (`unicd` + `unic`) with a booted iOS
Simulator running the isolated `app.uniclipboard.UniClipboard.dev` Release app and
`ClipboardFixture.app`, then drives mobile E2E flows for every scenario in the
redesigned iOS transfer UX specification.
"""

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack, contextmanager
from datetime import datetime
import hashlib
from importlib import import_module
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
from urllib.request import urlopen
from uuid import uuid4

sys.path.insert(0, str(Path(__file__).resolve().parents[4] / "e2e"))
from mobile import driver, lab
from mobile.lab import checked, start, until

ROOT = driver.REPO
MOBILE_E2E = Path(__file__).resolve().parents[1]

APP = driver.APP_IDS["ios"]
FIXTURE = "app.uniclipboard.e2e.clipboard"
DEVICE_NAME = "Unic Transfer UX Desktop"

ALL_CASES = (
    "TX-01",
    "TX-02",
    "TX-03",
    "TX-04",
    "TX-05",
    "TX-06",
    "TX-07",
    "TX-08",
    "TX-09",
    "TX-10",
)
ROUND_TRIPS = {"TX-07", "TX-08", "TX-10"}
FILE_CASES = {"TX-03", "TX-04", "TX-09"} | ROUND_TRIPS


def write_synthetic_file(directory: Path, name: str, size_mb: int) -> Path:
    """Create a synthetic payload so transfer progress is observable."""
    path = directory / name
    chunk = os.urandom(1024 * 1024)
    with path.open("wb") as fh:
        for _ in range(size_mb):
            fh.write(chunk)
    return path


class IOSSimulator:
    def __init__(self, options):
        self.options = options
        self.device = options.device
        self.output = options.output
        self.overrides = {}

    def simctl(self, command, *args, **kwargs):
        return checked("xcrun", "simctl", command, self.device, *args, **kwargs)

    def flow(self, name, step, timeout=180, **env):
        root = driver.CROSS_APP if name.startswith("m2d-") else MOBILE_E2E
        path = root / "flows" / f"{name}.mjs"
        driver.run_flow("ios", self.device, path, env, self.output / step, timeout=timeout)

    def install(self, derp):
        self.overrides = {
            "UNIC_TAILCAT_DERP_MAP_URL": derp["map_url"],
            "UNIC_UPDATE_BASE_URL": "http://127.0.0.1:1",
        }
        # Validate both bundles and the exact simulator before the first mutation.
        artifacts = ((self.options.app, APP), (self.options.fixture, FIXTURE))
        for artifact, expected_id in artifacts:
            driver.verify_artifact("ios", artifact, bundle_id=expected_id, executable=True)
        driver.verify_virtual_device("ios", self.device)
        if f'"{APP}"' in self.simctl("listapps"):
            self.simctl("uninstall", APP)
        for artifact, _ in artifacts:
            self.simctl("install", str(artifact))

    def launch(self):
        env = {**os.environ, **{f"SIMCTL_CHILD_{k}": v for k, v in self.overrides.items()}}
        self.simctl("launch", APP, env=env)

    def engine_release_after(self, started):
        events = self.simctl(
            "spawn", "log", "show", "--style", "ndjson", "--last", "1m", "--predicate",
            'subsystem == "app.uniclipboard" AND category == "EngineLifecycle" '
            'AND eventMessage BEGINSWITH "Foreground Engine released in "',
            timeout=5,
        )
        for line in events.splitlines():
            event = json.loads(line)
            if event.get("eventMessage") and event.get("timestamp"):
                released = datetime.fromisoformat(event["timestamp"]).timestamp()
                if released > started:
                    return released
        return None

    def seed_clipboard(self, text: str):
        self.simctl("pbcopy", input=text)

    def read_clipboard(self) -> str:
        return self.simctl("pbpaste")

    def assert_clipboard(self, expected: str, label: str):
        actual = self.read_clipboard()
        if actual != expected:
            raise RuntimeError(f"{label}: unexpected iOS clipboard content")


def write_receipt(options, receipt):
    (options.output / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")


def send_fixture(unic, env, peer_id, path, *, cancel=False):
    """Require the one paired target's terminal receipt, including expected cancellation."""
    result = subprocess.run(
        [unic, "send", "--to", peer_id, "--file", "--json", path],
        cwd=ROOT, env=env, capture_output=True, timeout=90,
    )
    try:
        report = json.loads(result.stdout)["send"]
        (target,) = report["operation"]["targets"]
    except (ValueError, KeyError, TypeError):
        raise RuntimeError("Missing single-target send report") from None
    expected = (4, "failed", "discarded", "remote_discarded") if cancel else (
        0, "success", "sent", "remote_received"
    )
    actual = (result.returncode, report.get("outcome"), target.get("state"), target.get("receipt_stage"))
    if actual != expected or target.get("peer_id") != peer_id or target.get("error"):
        raise RuntimeError(
            f"Expected {expected[-1]} from the paired mobile peer, got {actual}, "
            f"matching_peer={target.get('peer_id') == peer_id}, "
            f"error_code={(target.get('error') or {}).get('code')}"
        )
    return expected[-1]


def receive_progress(env, peer_id, size):
    raw = checked(
        "curl", "-q", "--noproxy", "*", "-fsS", "--unix-socket", env["UNIC_SOCK"],
        "http://unic/v1/operations?active=true", timeout=5,
    )
    for op in json.loads(raw):
        receive = op.get("receive") or {}
        progress = receive.get("progress") or {}
        if (receive.get("peer_id") == peer_id and receive.get("state") == "receiving"
                and receive.get("file_count") == 1 and progress.get("total_bytes") == size
                and 0 < progress.get("bytes_received", 0) < size):
            return progress["bytes_received"]
    return None


def file_receipt(cli, peer_id, path):
    for item in json.loads(cli("recv", "list", "--json")):
        parts = item["content"]["parts"]
        if (item.get("peer_id") == peer_id and len(parts) == 1
                and parts[0].get("name") == path.name and parts[0]["size"] == path.stat().st_size):
            return item["receipt_id"]
    return None


def record_video(cleanup, options, receipt):
    if not options.record_video:
        return
    video_path = options.output / "verification.mp4"
    log = cleanup.enter_context((options.output / "recordVideo.log").open("w"))
    process = subprocess.Popen(
        ["xcrun", "simctl", "io", options.device, "recordVideo", "--codec=h264", "--force", video_path],
        cwd=ROOT, stdout=log, stderr=log,
    )

    def stop_recording():
        if process.poll() is None:
            process.send_signal(signal.SIGINT)
            try:
                process.wait(timeout=15)
            except subprocess.TimeoutExpired:
                process.terminate()
                process.wait(timeout=5)
        if video_path.exists():
            receipt["video"] = str(video_path)

    cleanup.callback(stop_recording)


def background_relay(cleanup, ios, receipt, work, coordinated_flow):
    latency = import_module("ios-sync-latency.run")
    options = ios.options
    map_url = ios.overrides["UNIC_TAILCAT_DERP_MAP_URL"]
    row = receipt["cases"]["TX-10"]
    row.update(status="FAIL", route="relay", started_at=time.time())
    ready = work / "relay-ready.json"
    start(cleanup, options.output, options.relay_lab, ("relay", "--ready", ready, "--commit-delay", "10s"))
    origin = until("local Relay", lambda: latency.ready_file(ready), timeout=10)["url"]
    png = work / "fixture.png"
    latency.make_png(png)
    profiles = work / "profiles"
    row["fixture"] = json.loads(checked(
        options.relay_lab, "seed", "--root", profiles, "--derp-map", map_url,
        "--png", png, "--relay", origin, timeout=75,
    ))

    def metrics():
        with urlopen(origin + "/fixture/status", timeout=4) as response:
            return json.load(response)

    def last_commit():
        status = metrics()
        row["relay"] = status
        return next((event for event in status["events"] if event.get("delayed")), None)

    sender = profiles / "sender"
    ios.overrides.update(UNIC_MOBILE_DATA_DIR=str(sender), UNIC_MOBILE_CACHE_DIR=str(sender / "cache"))
    cleanup.callback(latency.terminate_shells, [ios.device])
    record_video(cleanup, options, receipt)
    with coordinated_flow("ios-transfer-tx10-background-send", "tx10", TX_ROUTE="relay") as (signals, wait_for):
        wait_for("sending")
        wait_for("last Relay chunk pending", lambda: metrics()["delay_count"] == 1, 15)
        (signals / "switch").touch(exist_ok=False)
        wait_for("background", timeout=15)
        row["background_at"] = time.time()
        commit = wait_for("background Relay commit", last_commit, 20)
        relay = row["relay"]
        if not (commit["started_ms"] < row["background_at"] * 1000 < commit["ended_ms"]
                and 200 <= commit["status"] < 300 and relay["creates"] == 1 and relay["acks"] == 0
                and relay["puts"] == relay["commits"] > 0):
            raise RuntimeError("Expected a single Relay transfer committed while iOS was in the background")
        row["engine_released_at"] = wait_for(
            "iOS Engine release", lambda: ios.engine_release_after(commit["ended_ms"] / 1000),
            timeout=max(1, row["background_at"] + 30 - time.time()),
        )
        (signals / "delivered").touch(exist_ok=False)
    row.update(status="PASS", finished_at=time.time())


def run(options, receipt):
    selected = options.case or list(ALL_CASES)
    round_trips = bool(ROUND_TRIPS.intersection(selected))
    paced_receive = bool(FILE_CASES.intersection(selected))
    with ExitStack() as cleanup:
        work = Path(cleanup.enter_context(tempfile.TemporaryDirectory(prefix="unic-txux-", dir="/private/tmp")))
        derp = lab.start_derp(cleanup, options, interval=0.6)
        ios = IOSSimulator(options)
        ios.install(derp)
        ios.flow(
            "ios-clipboard-fixture",
            "clear-clipboard",
            CLIPBOARD_FIXTURE_ACTION="clipboard-fixture-clear",
        )

        @contextmanager
        def coordinated_flow(name, step, *, clipboard=None, **env):
            signals = work / step
            signals.mkdir()
            # A previous CLI run may have terminated the Shell and its in-process engine.
            ios.launch()
            with ThreadPoolExecutor(max_workers=1) as pool:
                flow = pool.submit(
                    ios.flow, name, step, timeout=320, TX_SIGNALS=str(signals), **env,
                )

                def wait_for(stage, predicate=None, timeout=60):
                    def check():
                        if flow.done():
                            flow.result()
                            raise RuntimeError(f"{step} ended before {stage}")
                        return predicate() if predicate else (signals / stage).is_file()

                    return until(f"{step} {stage}", check, timeout=timeout, interval=0.05)

                try:
                    wait_for("ready", timeout=90)
                    if not options.relay_lab:
                        wait_for("paired peer online", peer_connected, 45)
                    if clipboard is not None:
                        ios.seed_clipboard(clipboard)
                    (signals / "start").touch(exist_ok=False)
                    yield signals, wait_for
                    flow.result()
                finally:
                    (signals / "stop").touch()

        if options.relay_lab:
            background_relay(cleanup, ios, receipt, work, coordinated_flow)
            return

        home = work / "desktop-home"
        inbox = work / "desktop-inbox"
        payloads = work / "payloads"
        home.mkdir(mode=0o700)
        inbox.mkdir(mode=0o700)
        payloads.mkdir(mode=0o700)
        denv = lab.desktop_env(home, derp) | {"UNIC_DEVICE_NAME": DEVICE_NAME, "UNIC_NO_TRAY": "1"}
        if round_trips:
            # The optional session overlay paces reads. Keep the iOS send active longer.
            denv["UNIC_IOS_LATENCY_BODY_KIB_S"] = str(options.file_mb * 1024 // 26)
            denv["UNIC_IOS_LATENCY_BODY_SAMPLES"] = str(work / "body.samples")
        unicd = options.bin_dir / "unicd"
        unic = options.bin_dir / "unic"

        def cli(*args, input=None, timeout=60):
            return checked(str(unic), *args, env=denv, input=input, timeout=timeout)

        def received_text(expected):
            expected_bytes = expected.encode("utf-8")
            entries = json.loads(cli(
                "history", "list", "--type", "text", "--origin", "remote_device", "--json",
            ))
            for entry in entries:
                if entry["origin"] != "remote_device" or entry.get("device_id") != peer_id:
                    continue
                for index, part in enumerate(entry["parts"]):
                    if part.get("mime") != "text/plain" or part["size"] != len(expected_bytes):
                        continue
                    if not part["available"]:
                        raise RuntimeError("Cannot verify an unavailable remote text part")
                    # Compare the raw part without stripping whitespace or logging the content.
                    body = subprocess.run(
                        [unic, "history", "show", entry["id"], "--part", str(index)],
                        cwd=ROOT, env=denv, capture_output=True, check=True, timeout=10,
                    ).stdout
                    if body == expected_bytes:
                        return True
            return False

        def receive_text(name, step, payload, *, sentinel=None):
            with coordinated_flow(
                name, step, clipboard=sentinel, RECEIVED_TEXT=payload, DEVICE_NAME=DEVICE_NAME,
            ) as (signals, wait_for):
                cli("send", "--to", peer_id, "--text", payload)
                if sentinel is not None:
                    wait_for("before-copy")
                    ios.assert_clipboard(sentinel, "TX-02 clipboard before manual copy")
                    (signals / "copy").touch(exist_ok=False)

        def verify_sent_text(signals, wait_for, local_text):
            wait_for("sent")
            wait_for("desktop text receipt", lambda: received_text(local_text), 30)
            (signals / "verified").touch(exist_ok=False)
            return True

        config = (
            f'device_name = "{DEVICE_NAME}"\n[telemetry]\nenabled = false\n'
            f'[storage]\ninbox = "{inbox}"\n'
        )
        if paced_receive:
            # Keep transfers on the session transport exercised by the body pacer.
            config += "[sync.lan_direct]\nenabled = false\n[sync.relay]\nenabled = false\n"
        (home / "config.toml").write_text(config)
        cli("init", "--fresh")

        desktop_proc = start(cleanup, options.output, unicd, env=denv)
        until("unicd socket", (home / "unic.sock").exists, timeout=20)
        ticket = until("desktop pairing ticket", lambda: driver.pairing_ticket(cli), timeout=45)

        if paced_receive:
            ios.overrides["UNIC_IOS_LATENCY_BODY_KIB_S"] = str(options.file_mb * 1024 // 16)
            ios.overrides["UNIC_IOS_LATENCY_BODY_SAMPLES"] = str(work / "ios-body.samples")
        ios.launch()

        ios.flow("ios-transfer-setup", "setup")
        ios.launch()

        def connected_to(expected_id):
            if desktop_proc.poll() is not None:
                raise RuntimeError("Private desktop daemon exited")
            if not (home / "unic.sock").is_socket():
                return False
            try:
                status = json.loads(cli("status", "--json", timeout=5))
            except subprocess.CalledProcessError:
                return False
            return status["daemon"].get("pid") == desktop_proc.pid and any(
                peer["id"] == expected_id and peer.get("connected") for peer in status.get("peers") or []
            )

        def pairing_requests():
            status = json.loads(cli("status", "--json", timeout=5))
            if status["daemon"].get("pid") != desktop_proc.pid:
                raise RuntimeError("Unexpected desktop daemon during pairing")
            return status.get("pending")

        def approve_and_wait(expected_id, fingerprint):
            cli("device", "approve", expected_id, fingerprint, timeout=15)
            until("paired mobile peer online", lambda: connected_to(expected_id), timeout=45)
            return expected_id

        peer_id = driver.pair_mobile(
            "ios", ios.device, ticket, options.output / "pair-join", pairing_requests, approve_and_wait,
        )

        def peer_connected():
            return connected_to(peer_id)

        def round_trip(step, name, token, row):
            nonlocal desktop_proc
            seed = write_synthetic_file(payloads, f"{step}-{token}.bin", options.file_mb)
            size = seed.stat().st_size
            incoming = None
            if step == "tx07":
                incoming = write_synthetic_file(payloads, f"cancel-{token}.bin", options.file_mb)

            with coordinated_flow(
                name, step, FILE_NAME=seed.name, FILE_STEM=seed.stem, TX_ROUTE="p2p",
            ) as (signals, wait_for):
                row["seed"] = send_fixture(unic, denv, peer_id, seed)
                wait_for("sending")

                def progress(after=0):
                    current = receive_progress(denv, peer_id, size)
                    return current if current and current > after else None

                row["in_flight_bytes"] = wait_for("partial desktop receive", progress, 10)
                if step == "tx10":
                    row["route"] = "p2p"
                    wait_for("one third received", lambda: progress(size // 3), 20)
                    (signals / "switch").touch(exist_ok=False)
                    wait_for("background", timeout=15)
                    row["background_at"] = time.time()
                    before = wait_for("partial background receive", progress, 5)
                    row["background_bytes"] = before
                    row["background_bytes_later"] = wait_for(
                        "more background bytes", lambda: progress(before + size // 8), 10,
                    )
                    wait_for("background delivery", lambda: file_receipt(cli, peer_id, seed), 25)
                    row["engine_released_at"] = wait_for(
                        "iOS Engine release", lambda: ios.engine_release_after(row["background_at"]),
                        timeout=max(1, row["background_at"] + 30 - time.time()),
                    )
                    row["desktop_connected_after_release"] = peer_connected()
                    (signals / "delivered").touch(exist_ok=False)
                elif incoming:
                    row["cancel"] = send_fixture(unic, denv, peer_id, incoming, cancel=True)
                else:
                    desktop_proc.terminate()
                    desktop_proc.wait(timeout=15)
                    wait_for("failed", timeout=90)
                    row["failure_observed"] = True
                    (home / "unic.sock").unlink(missing_ok=True)
                    desktop_proc = start(cleanup, options.output, unicd, env=denv)
                    wait_for("peer reconnection", peer_connected, 45)
                    # A restart drops transient receipts. The inbox keeps prefixed filenames.
                    if progress() or any(inbox.glob(f"*{seed.name}")) or file_receipt(cli, peer_id, seed):
                        raise RuntimeError("TX-08 transfer resumed before retry")
                    (signals / "connected").touch(exist_ok=False)
                    wait_for("retrying", timeout=30)
                    row["retry_in_flight_bytes"] = wait_for("partial retry receive", progress, 15)

            receipt_id = until(
                f"{step} file from paired mobile peer", lambda: file_receipt(cli, peer_id, seed),
                timeout=20,
            )
            received = subprocess.run(
                [unic, "recv", "show", receipt_id], cwd=ROOT, env=denv, capture_output=True,
                check=True, timeout=60,
            ).stdout
            digest = hashlib.sha256(received).hexdigest()
            if digest != hashlib.sha256(seed.read_bytes()).hexdigest():
                raise RuntimeError(f"{step} received file digest mismatch")
            row.update(received_bytes=len(received), verified_sha256=digest)

        # Clear any pairing ticket left on the iOS pasteboard by text input.
        ios.flow(
            "ios-clipboard-fixture",
            "clear-post-pair-clipboard",
            CLIPBOARD_FIXTURE_ACTION="clipboard-fixture-clear",
        )

        record_video(cleanup, options, receipt)

        for case in selected:
            row = receipt["cases"][case]
            row["status"] = "FAIL"
            row["started_at"] = time.time()
            token = uuid4().hex[:8]

            if case == "TX-01":
                text = f"TX01-AUTO-COPY-ON-{token}"
                receive_text("ios-transfer-tx01-auto-copy-on", "tx01", text)
                ios.assert_clipboard(text, "TX-01 system clipboard")

            elif case == "TX-02":
                sentinel = f"LOCAL-SENTINEL-{token}"
                text = f"TX02-AUTO-COPY-OFF-{token}"
                receive_text("ios-transfer-tx02-auto-copy-off", "tx02", text, sentinel=sentinel)
                ios.assert_clipboard(text, "TX-02 clipboard after manual copy")
                row["clipboard_before_and_after_verified"] = True

            elif case == "TX-03":
                fname = f"tx03-large-{token}.bin"
                fpath = write_synthetic_file(payloads, fname, size_mb=options.file_mb)
                with coordinated_flow(
                    "ios-transfer-tx03-placeholder-progress", "tx03",
                    FILE_STEM=fpath.stem, DEVICE_NAME=DEVICE_NAME, AUTO_COPY="true",
                ):
                    row["delivery"] = send_fixture(unic, denv, peer_id, fpath)

            elif case == "TX-04":
                fname = f"tx04-sheet-{token}.bin"
                fpath = write_synthetic_file(payloads, fname, size_mb=options.file_mb)
                fillers = [f"TX04-{token}-{index}" for index in range(16)]
                with coordinated_flow(
                    "ios-transfer-tx04-sheet-minimal", "tx04",
                    FILE_STEM=fpath.stem, LAST_FILLER=fillers[-1],
                ) as (_, wait_for):
                    for filler in fillers:
                        cli("send", "--to", peer_id, "--text", filler)
                    wait_for("grid-ready")
                    row["delivery"] = send_fixture(unic, denv, peer_id, fpath)

            elif case == "TX-05":
                local_text = f"TX05-AUTO-SEND-ON-{token}"
                with coordinated_flow(
                    "ios-transfer-tx05-auto-send-on", "tx05", clipboard=local_text, LOCAL_TEXT=local_text,
                ) as (signals, wait_for):
                    row["remote_text_verified"] = verify_sent_text(signals, wait_for, local_text)

            elif case == "TX-06":
                local_text = f"TX06-AUTO-SEND-OFF-{token}"
                with coordinated_flow(
                    "ios-transfer-tx06-auto-send-off", "tx06", clipboard=local_text, LOCAL_TEXT=local_text,
                ) as (signals, wait_for):
                    wait_for("before-send")
                    if received_text(local_text):
                        raise RuntimeError("TX-06 text arrived before opening Send To")
                    (signals / "open-send").touch(exist_ok=False)
                    wait_for("before-target")
                    # Keep the target untapped while a delayed automatic send could still arrive.
                    deadline = time.monotonic() + 2
                    while True:
                        if not peer_connected():
                            raise RuntimeError("TX-06 requires a connected peer before manual send")
                        if received_text(local_text):
                            raise RuntimeError("TX-06 text arrived before manual send")
                        if time.monotonic() >= deadline:
                            break
                        time.sleep(0.2)
                    row["absent_before_manual_send"] = True
                    (signals / "send").touch(exist_ok=False)
                    row["remote_text_verified"] = verify_sent_text(signals, wait_for, local_text)

            elif case == "TX-07":
                round_trip("tx07", "ios-transfer-tx07-concurrent-cancel", token, row)

            elif case == "TX-08":
                round_trip("tx08", "ios-transfer-tx08-failed-retry", token, row)

            elif case == "TX-09":
                fname = f"tx09-list-{token}.bin"
                fpath = write_synthetic_file(payloads, fname, size_mb=options.file_mb)
                with coordinated_flow("ios-transfer-tx09-list-layout", "tx09", FILE_STEM=fpath.stem):
                    row["delivery"] = send_fixture(unic, denv, peer_id, fpath)

            elif case == "TX-10":
                round_trip("tx10", "ios-transfer-tx10-background-send", token, row)

            row["status"] = "PASS"
            row["finished_at"] = time.time()
            write_receipt(options, receipt)


def main():
    if sys.argv[1:] == ["--list"]:
        print(json.dumps(ALL_CASES))
        return
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--device", required=True, help="Booted iOS Simulator UUID")
    parser.add_argument("--app", type=Path, required=True, help="Release Unic.app")
    parser.add_argument("--fixture", type=Path, required=True, help="ClipboardFixture.app")
    peer = parser.add_mutually_exclusive_group(required=True)
    peer.add_argument("--bin-dir", type=Path, help="Dir containing unic & unicd")
    peer.add_argument("--relay-lab", type=Path, help="Use the iOS latency lab for offline Relay TX-10")
    parser.add_argument("--derp-bin", type=Path, required=True, help="Isolated DERP binary")
    parser.add_argument("--output", type=Path, required=True, help="Output directory for receipts/logs")
    parser.add_argument("--file-mb", type=int, default=24, help="Synthetic large file size in MiB")
    parser.add_argument("--case", choices=ALL_CASES, action="append")
    parser.add_argument("--record-video", action="store_true", help="Record Simulator video to verification.mp4")
    options = parser.parse_args()
    if options.relay_lab:
        if options.case != ["TX-10"]:
            parser.error("--relay-lab requires --case TX-10 alone")
    if options.case and len(set(options.case)) != len(options.case):
        parser.error("each case must be requested once per output directory")
    if FILE_CASES.intersection(options.case or ALL_CASES) and not 1 <= options.file_mb <= 100:
        parser.error("File transfer cases require --file-mb between 1 and 100")

    for name in ("app", "fixture", "relay_lab" if options.relay_lab else "bin_dir", "derp_bin", "output"):
        setattr(options, name, getattr(options, name).resolve())
    options.output.mkdir(mode=0o700, parents=True, exist_ok=False)

    receipt = {
        "suite": "ios-transfer-ux",
        "platform": "ios",
        "device": options.device,
        **lab.source_identity(),
        "cases": {case: {"status": "NOT_RUN"} for case in ALL_CASES},
    }
    try:
        receipt["e2e"] = driver.mobile_version()
        artifacts = [options.app, options.fixture, options.derp_bin]
        artifacts.extend([options.relay_lab] if options.relay_lab else [options.bin_dir / "unic", options.bin_dir / "unicd"])
        receipt["artifacts"] = {str(artifact): driver.sha256_tree(artifact) for artifact in artifacts}
        run(options, receipt)
    except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as error:
        receipt["failure"] = f"{Path(error.cmd[0]).name} failed ({type(error).__name__})"
        raise SystemExit(receipt["failure"]) from None
    except Exception as error:
        receipt["failure"] = str(error)
        raise
    finally:
        write_receipt(options, receipt)


if __name__ == "__main__":
    main()
