#!/usr/bin/env python3
"""End-to-end iOS Transfer UX & Send/Receive Feedback acceptance runner (TX-01..TX-09).

Pairs an isolated local desktop daemon (`unicd` + `unic`) with a booted iOS
Simulator running the isolated `app.uniclipboard.shell` Release app and
`ClipboardFixture.app`, then drives Maestro flows for every scenario in the
redesigned iOS transfer UX specification.
"""

import argparse
from contextlib import ExitStack
import importlib.util
import json
import os
from pathlib import Path
import plistlib
import signal
import socket
import subprocess
import tempfile
import threading
import time
from uuid import uuid4


HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
EXPO_E2E = HERE.parent
BASELINE = ROOT / "e2e/mobile-to-desktop"
APP = "app.uniclipboard.shell"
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
)

spec = importlib.util.spec_from_file_location("mobile_desktop", BASELINE / "run.py")
baseline = importlib.util.module_from_spec(spec)
spec.loader.exec_module(baseline)


def checked(*args, env=None, input=None, timeout=60):
    return subprocess.run(
        args,
        cwd=ROOT,
        env=env,
        input=input,
        capture_output=True,
        text=True,
        timeout=timeout,
        check=True,
    ).stdout.strip()


def until(description, predicate, timeout=90, interval=0.6):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if value := predicate():
            return value
        time.sleep(interval)
    raise RuntimeError(f"Timed out waiting for {description}")


def start(cleanup, output, program, args=(), env=None):
    stream = cleanup.enter_context((output / (program.name + ".log")).open("a"))
    process = subprocess.Popen(
        [program, *args], cwd=ROOT, env=env, stdout=stream, stderr=stream
    )

    def stop():
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=8)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)

    cleanup.callback(stop)
    return process


def write_synthetic_file(directory: Path, name: str, size_mb: int) -> Path:
    """Create a deterministic incompressible payload so transfer progress is observable."""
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

    def flow(self, name, step, **env):
        path = EXPO_E2E / "flows" / f"{name}.yaml"
        if name.startswith("m2d-"):
            path = BASELINE / "flows" / f"{name}.yaml"
        baseline.run_maestro(
            self.options.maestro, self.device, path, env, self.output / step, step
        )

    def install(self, derp):
        self.overrides = {
            "UNIC_TAILCAT_DERP_MAP_URL": derp["map_url"],
            "UNIC_UPDATE_BASE_URL": "http://127.0.0.1:1",
        }
        subprocess.run(
            ["xcrun", "simctl", "uninstall", self.device, APP],
            cwd=ROOT,
            capture_output=True,
        )
        for artifact, expected_id in (
            (self.options.app, APP),
            (self.options.fixture, FIXTURE),
        ):
            actual = plistlib.loads((artifact / "Info.plist").read_bytes())[
                "CFBundleIdentifier"
            ]
            if actual != expected_id:
                raise RuntimeError(
                    f"Expected {expected_id} in {artifact}, got {actual}"
                )
            self.simctl("install", str(artifact))

    def launch(self):
        env = {**os.environ, **{f"SIMCTL_CHILD_{k}": v for k, v in self.overrides.items()}}
        self.simctl("launch", APP, env=env)

    def seed_clipboard(self, text: str):
        self.simctl("pbcopy", input=text)

    def read_clipboard(self) -> str:
        return self.simctl("pbpaste")

    def assert_clipboard(self, expected: str, label: str):
        actual = self.read_clipboard()
        if actual != expected:
            raise RuntimeError(
                f"{label}: expected iOS clipboard {expected!r}, got {actual!r}"
            )

    def set_prefs(self, auto_copy: bool, auto_send: bool, step: str):
        self.flow(
            "ios-transfer-set-prefs",
            step,
            AUTO_COPY="true" if auto_copy else "false",
            AUTO_SEND="true" if auto_send else "false",
        )


def pairing_ticket(cli):
    try:
        return next(
            (
                line.strip()
                for line in cli("device", "addr").splitlines()
                if line.startswith("unic-pair:")
            ),
            None,
        )
    except subprocess.CalledProcessError:
        return None


def one_pending(status):
    pending = status.get("pending") or []
    return pending[0] if len(pending) == 1 else None


def write_receipt(options, receipt):
    (options.output / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")


def run(options, receipt):
    with ExitStack() as cleanup:
        work = Path(cleanup.enter_context(tempfile.TemporaryDirectory(prefix="unic-txux-", dir="/private/tmp")))
        home = work / "desktop-home"
        inbox = work / "desktop-inbox"
        payloads = work / "payloads"
        home.mkdir(mode=0o700)
        inbox.mkdir(mode=0o700)
        payloads.mkdir(mode=0o700)

        derp_ready = options.output / "derp-ready.json"
        start(cleanup, options.output, options.derp_bin, ("--ready", str(derp_ready)))
        until("local DERP", derp_ready.exists, timeout=10)
        derp = json.loads(derp_ready.read_text())
        denv = {
            **os.environ,
            "UNIC_HOME": str(home),
            "UNIC_SOCK": str(home / "unic.sock"),
            "UNIC_DEVICE_NAME": DEVICE_NAME,
            "UNIC_TAILCAT_DERP_MAP_URL": derp["map_url"],
            "UNIC_NO_TRAY": "1",
            "TMPDIR": "/private/tmp",
        }
        denv.pop("UNIC_PROFILE", None)
        unicd = options.bin_dir / "unicd"
        unic = options.bin_dir / "unic"

        def cli(*args, input=None, timeout=60):
            return checked(str(unic), *args, env=denv, input=input, timeout=timeout)

        def history_texts():
            data = json.loads(cli("history", "list", "--json"))
            items = data if isinstance(data, list) else (data.get("items") or [])
            return [entry.get("preview") or entry.get("text") or "" for entry in items]

        def wait_for_maestro_step(step: str, extra_delay: float = 8.0):
            marker = options.output / step / ".maestro"
            deadline = time.monotonic() + 60
            while time.monotonic() < deadline and not marker.exists():
                time.sleep(0.3)
            time.sleep(extra_delay)

        def send_text_async(text: str, step: str | None = None):
            def _worker():
                if step:
                    wait_for_maestro_step(step)
                cli("send", "--to", "all", "--text", text)

            t = threading.Thread(target=_worker, daemon=True)
            t.start()
            return t

        def send_file_async(path: Path, step: str | None = None):
            def _worker():
                if step:
                    wait_for_maestro_step(step)
                cli("send", "--to", "all", "--file", str(path), timeout=120)

            t = threading.Thread(target=_worker, daemon=True)
            t.start()
            return t

        if options.record_video:
            video_path = options.output / "verification.mp4"
            rec_log = cleanup.enter_context((options.output / "recordVideo.log").open("w"))
            rec_proc = subprocess.Popen(
                [
                    "xcrun",
                    "simctl",
                    "io",
                    options.device,
                    "recordVideo",
                    "--codec=h264",
                    "--force",
                    str(video_path),
                ],
                cwd=ROOT,
                stdout=rec_log,
                stderr=rec_log,
            )

            def stop_recording():
                if rec_proc.poll() is None:
                    rec_proc.send_signal(signal.SIGINT)
                    try:
                        rec_proc.wait(timeout=15)
                    except subprocess.TimeoutExpired:
                        rec_proc.terminate()
                        rec_proc.wait(timeout=5)
                if video_path.exists():
                    receipt["video"] = str(video_path)

            cleanup.callback(stop_recording)

        (home / "config.toml").write_text(
            f'device_name = "{DEVICE_NAME}"\n[telemetry]\nenabled = false\n'
        )
        cli("init", "--fresh")

        desktop_proc = start(cleanup, options.output, unicd, env=denv)
        until("unicd socket", (home / "unic.sock").exists, timeout=20)
        ticket = until("desktop pairing ticket", lambda: pairing_ticket(cli), timeout=45)

        ios = IOSSimulator(options)
        ios.install(derp)
        ios.flow(
            "ios-clipboard-fixture",
            "clear-clipboard",
            CLIPBOARD_FIXTURE_ACTION="clipboard-fixture-clear",
        )
        ios.launch()

        # Fresh setup & pairing in one Maestro invocation while desktop auto-approves
        approve_error = []

        def approve_worker():
            try:
                pending = until(
                    "pending pairing approval on desktop",
                    lambda: one_pending(json.loads(cli("status", "--json"))),
                    timeout=180,
                )
                cli("device", "approve", pending["id"], pending["fingerprint"])
            except Exception as err:
                approve_error.append(err)

        approver = threading.Thread(target=approve_worker, daemon=True)
        approver.start()
        ios.flow("ios-transfer-setup-and-pair", "setup-and-pair", TICKET=ticket)
        approver.join(timeout=30)
        if approve_error:
            raise approve_error[0]
        until(
            "paired mobile peer online",
            lambda: any(
                peer.get("connected")
                for peer in json.loads(cli("status", "--json")).get("peers") or []
            ),
            timeout=45,
        )
        # Clear the pairing ticket left in iOS pasteboard by Maestro inputText (dtpasteboardd)
        ios.flow(
            "ios-clipboard-fixture",
            "clear-post-pair-clipboard",
            CLIPBOARD_FIXTURE_ACTION="clipboard-fixture-clear",
        )
        ios.launch()

        selected = options.case or list(ALL_CASES)
        for case in selected:
            row = receipt["cases"][case]
            row["started_at"] = time.time()
            token = uuid4().hex[:8]

            if case == "TX-01":
                ios.set_prefs(auto_copy=True, auto_send=True, step="tx01-prefs")
                text = f"TX01-AUTO-COPY-ON-{token}"
                worker = send_text_async(text, step="tx01")
                ios.flow(
                    "ios-transfer-tx01-auto-copy-on",
                    "tx01",
                    RECEIVED_TEXT=text,
                    DEVICE_NAME=DEVICE_NAME,
                )
                worker.join(timeout=15)
                ios.assert_clipboard(text, "TX-01 system clipboard")

            elif case == "TX-02":
                ios.set_prefs(auto_copy=False, auto_send=True, step="tx02-prefs")
                sentinel = f"LOCAL-SENTINEL-{token}"
                ios.seed_clipboard(sentinel)
                text = f"TX02-AUTO-COPY-OFF-{token}"
                worker = send_text_async(text, step="tx02")
                ios.flow(
                    "ios-transfer-tx02-auto-copy-off",
                    "tx02",
                    RECEIVED_TEXT=text,
                    DEVICE_NAME=DEVICE_NAME,
                )
                worker.join(timeout=15)
                ios.assert_clipboard(text, "TX-02 clipboard after manual copy")

            elif case == "TX-03":
                ios.set_prefs(auto_copy=True, auto_send=True, step="tx03-prefs")
                fname = f"tx03-large-{token}.bin"
                fpath = write_synthetic_file(payloads, fname, size_mb=options.file_mb)
                worker = send_file_async(fpath, step="tx03")
                ios.flow(
                    "ios-transfer-tx03-placeholder-progress",
                    "tx03",
                    FILE_NAME=fname,
                    DEVICE_NAME=DEVICE_NAME,
                    AUTO_COPY="true",
                )
                worker.join(timeout=30)

            elif case == "TX-04":
                ios.set_prefs(auto_copy=True, auto_send=True, step="tx04-prefs")
                fname = f"tx04-sheet-{token}.bin"
                fpath = write_synthetic_file(payloads, fname, size_mb=options.file_mb)
                worker = send_file_async(fpath, step="tx04")
                ios.flow("ios-transfer-tx04-sheet-minimal", "tx04", FILE_NAME=fname)
                worker.join(timeout=30)

            elif case == "TX-05":
                ios.set_prefs(auto_copy=True, auto_send=True, step="tx05-prefs")
                local_text = f"TX05-AUTO-SEND-ON-{token}"
                ios.seed_clipboard(local_text)
                ios.flow(
                    "ios-transfer-tx05-auto-send-on",
                    "tx05",
                    LOCAL_TEXT=local_text,
                    DEVICE_NAME=DEVICE_NAME,
                )
                until(
                    "desktop receives auto-sent text",
                    lambda: local_text in history_texts(),
                    timeout=30,
                )

            elif case == "TX-06":
                ios.set_prefs(auto_copy=True, auto_send=False, step="tx06-prefs")
                local_text = f"TX06-AUTO-SEND-OFF-{token}"
                ios.seed_clipboard(local_text)
                ios.flow(
                    "ios-transfer-tx06-auto-send-off",
                    "tx06",
                    LOCAL_TEXT=local_text,
                )
                until(
                    "desktop receives quick-sent text",
                    lambda: local_text in history_texts(),
                    timeout=30,
                )

            elif case == "TX-07":
                ios.set_prefs(auto_copy=True, auto_send=True, step="tx07-prefs")
                fname = f"tx07-concurrent-{token}.bin"
                fpath = write_synthetic_file(payloads, fname, size_mb=options.file_mb)
                worker = send_file_async(fpath)
                ios.flow("ios-transfer-tx07-concurrent-cancel", "tx07")
                worker.join(timeout=30)

            elif case == "TX-08":
                ios.set_prefs(auto_copy=True, auto_send=True, step="tx08-prefs")
                fname = f"tx08-retry-{token}.bin"
                fpath = write_synthetic_file(payloads, fname, size_mb=options.file_mb)
                send_file_async(fpath)
                # Interrupt desktop daemon briefly to trigger failed transfer state
                time.sleep(1.0)
                desktop_proc.terminate()
                desktop_proc.wait(timeout=8)
                desktop_proc = start(
                    cleanup, options.output, unicd, env=denv
                )
                until("unicd socket", (home / "unic.sock").exists, timeout=20)
                ios.flow("ios-transfer-tx08-failed-retry", "tx08", FILE_NAME=fname)

            elif case == "TX-09":
                ios.set_prefs(auto_copy=False, auto_send=True, step="tx09-prefs")
                fname = f"tx09-list-{token}.bin"
                fpath = write_synthetic_file(payloads, fname, size_mb=options.file_mb)
                worker = send_file_async(fpath)
                ios.flow("ios-transfer-tx09-list-layout", "tx09", FILE_NAME=fname)
                worker.join(timeout=30)

            row["status"] = "PASS"
            row["finished_at"] = time.time()
            write_receipt(options, receipt)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--device", required=True, help="Booted iOS Simulator UUID")
    parser.add_argument("--app", type=Path, required=True, help="Release UniClipboardUIShell.app")
    parser.add_argument("--fixture", type=Path, required=True, help="ClipboardFixture.app")
    parser.add_argument("--bin-dir", type=Path, required=True, help="Dir containing unic & unicd")
    parser.add_argument("--derp-bin", type=Path, required=True, help="Isolated DERP binary")
    parser.add_argument("--output", type=Path, required=True, help="Output directory for receipts/logs")
    parser.add_argument("--file-mb", type=int, default=24, help="Synthetic large file size in MiB")
    parser.add_argument("--case", choices=ALL_CASES, action="append")
    parser.add_argument("--record-video", action="store_true", help="Record Simulator video to verification.mp4")
    parser.add_argument("--maestro", default="maestro")
    options = parser.parse_args()

    for name in ("app", "fixture", "bin_dir", "derp_bin", "output"):
        setattr(options, name, getattr(options, name).resolve())
    options.output.mkdir(mode=0o700, parents=True, exist_ok=False)

    receipt = {
        "suite": "ios-transfer-ux",
        "platform": "ios",
        "device": options.device,
        "commit": checked("git", "rev-parse", "HEAD"),
        "cases": {case: {"status": "NOT_RUN"} for case in ALL_CASES},
    }
    try:
        run(options, receipt)
    except Exception as error:
        receipt["failure"] = str(error)
        raise
    finally:
        write_receipt(options, receipt)


if __name__ == "__main__":
    main()
