#!/usr/bin/env python3
"""Run mobile clipboard conflict regressions against an isolated desktop and Relay."""

import argparse
from contextlib import ExitStack
import importlib.util
import json
import os
from pathlib import Path
import plistlib
import re
import shlex
import socket
import subprocess
import tempfile
import time
from urllib.request import urlopen
from uuid import uuid4


HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
EXPO_E2E = HERE.parent
BASELINE = ROOT / "e2e/mobile-to-desktop"
APP = "app.uniclipboard.shell"
FIXTURE = "app.uniclipboard.e2e.clipboard"
DEVICE_NAME = "Unic 0046 Desktop"

spec = importlib.util.spec_from_file_location("mobile_desktop", BASELINE / "run.py")
baseline = importlib.util.module_from_spec(spec)
spec.loader.exec_module(baseline)


def checked(*args, env=None, input=None, timeout=40):
    return subprocess.run(
        args, cwd=ROOT, env=env, input=input, capture_output=True, text=True,
        timeout=timeout, check=True,
    ).stdout.strip()


def until(description, predicate, timeout=90):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if value := predicate():
            return value
        time.sleep(0.65)
    raise RuntimeError(f"Timed out waiting for {description}")


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def listening(port):
    with socket.socket() as sock:
        sock.settimeout(0.5)
        return sock.connect_ex(("127.0.0.1", port)) == 0


def verify_fingerprint(options, expected):
    path = options.output / "pair-join" / "hierarchy.txt"
    if options.platform == "ios":
        return baseline.read_mobile_fingerprint(options.maestro, options.device, expected, path)[0]
    result = baseline.run_cmd(
        [options.maestro, "--device", options.device, "hierarchy"],
        env=baseline.maestro_env(), timeout=30, log_path=path,
    )
    if result.returncode:
        return False
    # Android exposes each group in a label and its child text. Read each group once.
    groups = re.findall(r'"text"\s*:\s*"([0-9a-fA-F]{4})"', result.stdout)
    return len(groups) == 8 and "".join(groups).lower() == baseline.normalize_fp(expected)


def start(cleanup, output, program, args=(), env=None):
    stream = cleanup.enter_context((output / (program.name + ".log")).open("a"))
    process = subprocess.Popen([program, *args], cwd=ROOT, env=env, stdout=stream, stderr=stream)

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


class Mobile:
    def __init__(self, options):
        self.options = options
        self.ios = options.platform == "ios"
        self.device = options.device
        self.output = options.output
        self.overrides = {}

    def adb(self, *args, **kwargs):
        return checked("adb", "-s", self.device, *args, **kwargs)

    def simctl(self, command, *args, **kwargs):
        return checked("xcrun", "simctl", command, self.device, *args, **kwargs)

    def flow(self, name, step, **env):
        path = EXPO_E2E / "flows" / f"{name}.yaml"
        if name.startswith("m2d-"):
            path = BASELINE / "flows" / f"{name}.yaml"
        baseline.run_maestro(self.options.maestro, self.device, path, env, self.output / step, step)

    def install(self, cleanup, derp, relay_port):
        self.overrides = {
            "UNIC_TAILCAT_DERP_MAP_URL": derp["map_url"],
            "UNIC_UPDATE_BASE_URL": "http://127.0.0.1:1",
        }
        if self.ios:
            for artifact, expected_id in ((self.options.app, APP), (self.options.fixture, FIXTURE)):
                with (artifact / "Info.plist").open("rb") as stream:
                    if plistlib.load(stream)["CFBundleIdentifier"] != expected_id:
                        raise RuntimeError(f"Expected the isolated iOS artifact {expected_id}")
            devices = json.loads(checked("xcrun", "simctl", "list", "devices", "booted", "--json"))["devices"]
            if not any(device["udid"] == self.device for group in devices.values() for device in group):
                raise RuntimeError("Select a booted, disposable iOS Simulator")
            if f'"{APP}"' in self.simctl("listapps"):
                raise RuntimeError("Select an iOS Simulator without an existing shell installation")
            self.simctl("install", self.options.app, timeout=120)
            self.simctl("install", self.options.fixture, timeout=120)
        else:
            if not re.fullmatch(r"emulator-[0-9]+", self.device):
                raise RuntimeError("Select a disposable Android emulator")
            if self.adb("shell", "pm", "list", "packages", APP):
                raise RuntimeError("Select an Android emulator without an existing shell installation")
            sdk = Path(os.environ.get("ANDROID_HOME", Path.home() / "Library/Android/sdk"))
            analyzer = os.environ.get("APKANALYZER_BIN", sdk / "cmdline-tools/latest/bin/apkanalyzer")
            for artifact, expected_id in ((self.options.app, APP), (self.options.fixture, FIXTURE)):
                if checked(analyzer, "manifest", "application-id", artifact) != expected_id:
                    raise RuntimeError(f"Expected the isolated Android artifact {expected_id}")
            for port in (relay_port, derp["map_port"], derp["derp_port"]):
                mapping = f"tcp:{port}"
                self.adb("reverse", "--no-rebind", mapping, mapping)
                cleanup.callback(self.adb, "reverse", "--remove", mapping)
            self.adb("install", "-r", self.options.app, timeout=120)
            self.adb("install", "-r", self.options.fixture, timeout=120)
            if self.options.grant_overlay:
                self.adb("shell", "appops", "set", APP, "SYSTEM_ALERT_WINDOW", "allow")

    def open(self, share=None):
        if self.ios:
            if share is not None:
                subprocess.run(["xcrun", "simctl", "terminate", self.device, FIXTURE], capture_output=True)
                self.simctl("launch", FIXTURE, "-shareText", share)
                self.flow("conflict-ios-share", "ios-system-share-" + share)
                return
            env = {f"SIMCTL_CHILD_{key}": value for key, value in self.overrides.items()}
            self.simctl("launch", APP, env=os.environ | env)
            return
        args = ["am", "start", "-W", "-n", f"{APP}/.MainActivity"]
        for key, value in self.overrides.items():
            args += ["--es", key, value]
        if share is not None:
            args += ["-a", "android.intent.action.SEND", "-t", "text/plain", "--es", "android.intent.extra.TEXT", share]
        self.adb("shell", shlex.join(args))

    def stop(self):
        if self.ios:
            self.simctl("terminate", APP)
        else:
            self.adb("shell", "am", "force-stop", APP)

    def seed(self, text):
        if self.ios:
            subprocess.run(["xcrun", "simctl", "terminate", self.device, FIXTURE], capture_output=True)
            self.simctl("launch", FIXTURE, "-clipboardText", text)
            until("fixture clipboard write", lambda: self.simctl("pbpaste") == text, timeout=15)
        else:
            self.adb("shell", "am", "start", "-W", "-S", "-n", f"{FIXTURE}/.ClipboardFixture", "--es", "clipboardText", text)
            self.flow("conflict-android-clipboard", "seed-" + text, CLIPBOARD_TEXT=text)

    def assert_clipboard(self, text, check):
        if self.ios:
            observed = self.simctl("pbpaste")
            if observed != text:
                raise RuntimeError(f"{check}: expected clipboard token {text}, got {observed!r}")
        else:
            self.adb("shell", "am", "start", "-W", "-S", "-n", f"{FIXTURE}/.ClipboardFixture")
            self.flow("conflict-android-clipboard", check, CLIPBOARD_TEXT=text)

    def screenshot(self, name):
        path = self.output / f"{name}.png"
        if self.ios:
            self.simctl("io", "screenshot", path)
        else:
            data = subprocess.check_output(["adb", "-s", self.device, "exec-out", "screencap", "-p"], timeout=15)
            path.write_bytes(data)

    def assert_history_order(self, older, newer):
        path = self.output / "E2E-03-history-order.json"
        proc = baseline.run_cmd(
            [self.options.maestro, "--device", self.device, "hierarchy"],
            env=baseline.maestro_env(), timeout=40, log_path=path,
        )
        proc.check_returncode()
        tree = json.loads(proc.stdout)
        positions = {}

        def visit(node):
            attrs = node.get("attributes", {})
            bounds = re.fullmatch(r"\[(\d+),(\d+)\]\[\d+,\d+\]", attrs.get("bounds", ""))
            if bounds:
                for marker in (older, newer):
                    labels = (attrs.get("text"), attrs.get("accessibilityText"), attrs.get("title"))
                    if marker not in positions and any(marker in (label or "") for label in labels):
                        x, y = map(int, bounds.groups())
                        positions[marker] = (y, x)
            for child in node.get("children", ()):
                visit(child)

        visit(tree)
        if len(positions) != 2 or positions[newer] >= positions[older]:
            raise RuntimeError("The Relay item must appear above the earlier local copy in history")


def run(options, receipt):
    with ExitStack() as cleanup:
        private = Path(cleanup.enter_context(tempfile.TemporaryDirectory(prefix="uc46-", dir="/private/tmp")))
        derp_ready = options.output / "derp-ready.json"
        start(cleanup, options.output, options.derp_bin, ("--ready", str(derp_ready)))
        until("local DERP", derp_ready.exists, timeout=10)
        derp = json.loads(derp_ready.read_text())
        relay_port = free_port()
        upstream_port = free_port()
        while upstream_port == relay_port:
            upstream_port = free_port()
        relay_url = f"http://127.0.0.1:{relay_port}"
        start(cleanup, options.output, options.bin_dir / "unic-relay", env=os.environ | {
            "UNIC_RELAY_ADDR": f"127.0.0.1:{upstream_port}", "UNIC_RELAY_ORIGIN": relay_url,
            "UNIC_RELAY_ACCESS_KEY": "", "UNIC_RELAY_ALLOWED_PUBKEYS": "",
        })
        until("local Relay", lambda: listening(upstream_port), timeout=10)
        start(cleanup, options.output, options.bin_dir / "relayprobe", (
            "--listen", f"127.0.0.1:{relay_port}", "--upstream", f"http://127.0.0.1:{upstream_port}",
        ))
        until("Relay acknowledgment probe", lambda: listening(relay_port), timeout=10)

        def acknowledgements():
            with urlopen(relay_url + "/fixture/status", timeout=10) as response:
                return json.load(response)["acknowledgements"]

        env = os.environ | {
            "UNIC_HOME": str(private), "UNIC_SOCK": str(private / "unic.sock"),
            "UNIC_TAILCAT_DERP_MAP_URL": derp["map_url"], "UNIC_RELAY_URL": relay_url,
            "UNIC_RELAY_ACCESS_KEY": "", "TMPDIR": "/private/tmp",
        }
        env.pop("UNIC_PROFILE", None)
        env.pop("UNIC_MOCK_CLIPBOARD_DIR", None)
        env.pop("UNIC_E2E_NAMED_PASTEBOARD", None)
        board_name = None
        if options.desktop_clipboard:
            build_info = checked("go", "version", "-m", options.bin_dir / "unicd")
            if not re.search(r"^\s*build\s+-tags=.*\bunic_e2e\b", build_info, re.MULTILINE):
                raise RuntimeError("The isolated desktop clipboard requires unicd built with -tags unic_e2e")
            board_name = "org.uniclipboard.e2e." + uuid4().hex
            env["UNIC_E2E_NAMED_PASTEBOARD"] = board_name
            cleanup.callback(checked, options.desktop_clipboard, "release", board_name)

        def cli(*args, timeout=50):
            return checked(options.bin_dir / "unic", *args, env=env, timeout=timeout)

        def status():
            return json.loads(cli("status", "--json"))

        def history():
            entries = json.loads(cli("history", "list", "--type", "text", "--origin", "remote_device", "--json"))
            return [cli("history", "show", entry["id"]) for entry in entries]

        def connected():
            return any(peer.get("connected") for peer in status().get("peers") or [])

        def relay_ready():
            return any(binding.get("relay_route_ready") for peer in status().get("peers") or [] for binding in peer.get("bindings") or [])

        unicd_proc = None

        def start_unicd():
            nonlocal unicd_proc
            unicd_proc = start(cleanup, options.output, options.bin_dir / "unicd", env=env)
            until("unicd socket", (private / "unic.sock").exists, timeout=20)
            if board_name:
                checked("curl", "--silent", "--show-error", "--fail", "--max-time", "15",
                        "--unix-socket", private / "unic.sock", "-X", "POST",
                        "http://localhost/v1/desktop/clipboard/enable")

        def stop_unicd():
            nonlocal unicd_proc
            if unicd_proc is not None and unicd_proc.poll() is None:
                unicd_proc.terminate()
                try:
                    unicd_proc.wait(timeout=8)
                except subprocess.TimeoutExpired:
                    unicd_proc.kill()
                    unicd_proc.wait(timeout=5)
            unicd_proc = None
            sock = private / "unic.sock"
            if sock.exists():
                sock.unlink()

        (private / "config.toml").write_text(f'device_name = "{DEVICE_NAME}"\n[telemetry]\nenabled = false\n[sync.relay]\nenabled = true\nurl = "{relay_url}"\n')
        cli("init", "--fresh")
        start_unicd()
        mobile = Mobile(options)
        mobile.install(cleanup, derp, relay_port)
        mobile.open()
        mobile.flow("conflict-setup", "setup", RELAY_URL=relay_url)

        ticket = until("pairing ticket", lambda: pairing_ticket(cli))
        mobile.flow("m2d-pair-join", "pair-join", TICKET=ticket)
        pending = until("one pending pairing request", lambda: one_pending(status()))
        if not verify_fingerprint(options, pending["fingerprint"]):
            raise RuntimeError("Mobile displayed a different pairing fingerprint")
        mobile.flow("m2d-pair-approve", "pair-approve")
        cli("device", "approve", pending["id"], pending["fingerprint"])
        until("local peer connection and Relay route", lambda: connected() and relay_ready())

        def store_offline(marker):
            mobile.stop()
            try:
                until("mobile peer offline", lambda: not connected(), timeout=10)
            except RuntimeError:
                stop_unicd()
                start_unicd()
                until("mobile peer offline with Relay route", lambda: not connected() and relay_ready(), timeout=30)
            outcome = json.loads(cli("send", "--to", "all", "--json", marker))
            targets = outcome["send"]["operation"]["targets"]
            if len(targets) != 1 or targets[0].get("receipt_stage") != "relay_stored":
                raise RuntimeError(f"Expected one Relay mailbox commit for {marker}")
            return {key: targets[0][key] for key in ("state", "receipt_stage", "transport_route") if key in targets[0]}

        prefix = f"UC0046{options.platform.upper()}{int(time.time())}"
        for case in options.case or ("E2E-01", "E2E-02", "E2E-03"):
            receipt["cases"][case] = {"status": "FAIL", "started_at": time.time()}
            row = receipt["cases"][case]
            local, remote, shared = (prefix + case[-1] + label for label in "ABC")
            remote_label = remote
            if case == "E2E-03":
                remote = remote.ljust(64, "B")
            before_ack = acknowledgements()
            if case in ("E2E-01", "E2E-03"):
                row["send"] = store_offline(remote)
            mobile.seed(local)

            if case in ("E2E-01", "E2E-02"):
                mobile.open(share=shared)
                mobile.flow("conflict-sheet", case + "-sheet", SHARED_TEXT=shared)
                mobile.screenshot(case + "-system-surface")

            if case == "E2E-01":
                row["relay_acknowledgements"] = until("mobile Relay acknowledgement with share sheet open", lambda: acknowledgements() - before_ack)
                mobile.flow("conflict-sheet", case + "-after-relay-ack", SHARED_TEXT=shared)
                mobile.screenshot(case + "-after-relay-ack-system-surface")
                mobile.flow("conflict-close", case + "-dismiss")
                mobile.flow("conflict-history", case + "-remote-history", HISTORY_TEXT=remote)
                mobile.assert_clipboard(local, case + "-clipboard")
                mobile.open()
            elif case == "E2E-02":
                mobile.flow("conflict-send", case + "-send", DEVICE_NAME=DEVICE_NAME)
                until("the explicit share in desktop history", lambda: shared in history())
                mobile.assert_clipboard(local, case + "-clipboard")
                mobile.open()
                deadline = time.monotonic() + 12
                if board_name:
                    until("desktop clipboard to contain the explicit share", lambda: checked(
                        options.desktop_clipboard, "read", board_name,
                    ) == shared, timeout=15)
                while time.monotonic() < deadline:
                    entries = history()
                    if local in entries or entries[:1] != [shared]:
                        raise RuntimeError("The old mobile copy replaced the explicit share in desktop history")
                    if board_name and checked(options.desktop_clipboard, "read", board_name) != shared:
                        raise RuntimeError("The isolated desktop pasteboard changed after the explicit share")
                    time.sleep(1)
                if board_name:
                    row["desktop_clipboard"] = "PASS: isolated AppKit pasteboard"
                row["desktop_system_clipboard"] = "NOT_RUN"
            else:
                mobile.open()
                row["relay_acknowledgements"] = until("mobile Relay acknowledgement after ordinary launch", lambda: acknowledgements() - before_ack)
                mobile.flow("conflict-history", case + "-local-history", HISTORY_TEXT=local)
                mobile.flow("conflict-history", case + "-remote-history", HISTORY_TEXT=remote_label)
                mobile.assert_history_order(local, remote_label)
                mobile.flow("conflict-received", case + "-received", DEVICE_NAME=DEVICE_NAME,
                            RELAY_TEXT_SIZE=r"64\.0 B")
                mobile.assert_clipboard(local, case + "-clipboard")
            row["status"] = "PARTIAL" if case == "E2E-02" else "PASS"
            row["finished_at"] = time.time()
            write_receipt(options, receipt)


def one_pending(status):
    pending = status.get("pending") or []
    return pending[0] if len(pending) == 1 else None


def pairing_ticket(cli):
    try:
        return next((line.strip() for line in cli("device", "addr").splitlines() if line.startswith("unic-pair:")), None)
    except subprocess.CalledProcessError:
        return None


def write_receipt(options, receipt):
    (options.output / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--platform", choices=("ios", "android"), required=True)
    parser.add_argument("--device", required=True)
    parser.add_argument("--app", type=Path, required=True)
    parser.add_argument("--fixture", type=Path, required=True)
    parser.add_argument("--bin-dir", type=Path, required=True)
    parser.add_argument("--derp-bin", type=Path, required=True)
    parser.add_argument("--desktop-clipboard", type=Path, help="Native named-pasteboard probe for the desktop host")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--case", choices=("E2E-01", "E2E-02", "E2E-03"), action="append")
    parser.add_argument("--grant-overlay", action="store_true", help="Grant SYSTEM_ALERT_WINDOW on Android before running")
    parser.add_argument("--maestro", default="maestro")
    options = parser.parse_args()
    for name in ("app", "fixture", "bin_dir", "derp_bin", "output"):
        setattr(options, name, getattr(options, name).resolve())
    if options.desktop_clipboard:
        options.desktop_clipboard = options.desktop_clipboard.resolve()
    options.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    receipt = {
        "platform": options.platform,
        "device": options.device,
        "commit": checked("git", "rev-parse", "HEAD"),
        "tracked_diff_sha256_at_test": baseline.sha256_bytes(subprocess.check_output(["git", "diff", "--binary", "HEAD"], cwd=ROOT)),
        "artifacts": {},
        "cases": {f"E2E-0{i}": {"status": "NOT_RUN"} for i in range(1, 5)},
    }
    try:
        for artifact in (options.app, options.fixture, options.derp_bin, *(options.bin_dir / name for name in ("unic", "unicd", "unic-relay", "relayprobe"))):
            receipt["artifacts"][str(artifact)] = baseline.sha256_tree(artifact)
        if options.desktop_clipboard:
            receipt["artifacts"][str(options.desktop_clipboard)] = baseline.sha256_tree(options.desktop_clipboard)
        run(options, receipt)
    except subprocess.CalledProcessError as error:
        # A pairing ticket can appear in command arguments. Keep these out of the receipt.
        receipt["failure"] = f"{Path(error.cmd[0]).name} exited {error.returncode}: {error.stderr.strip()}"
        raise SystemExit(receipt["failure"]) from None
    except Exception as error:
        receipt["failure"] = str(error)
        raise
    finally:
        write_receipt(options, receipt)


if __name__ == "__main__":
    main()
