#!/usr/bin/env python3
"""Run mobile clipboard conflict regressions against an isolated desktop and Relay."""

import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack, contextmanager
from functools import partial
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from urllib.request import urlopen
from uuid import uuid4
from zipfile import ZipFile


HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
EXPO_E2E = HERE.parent
sys.path.insert(0, str(ROOT / "e2e"))
from mobile import driver, lab
from mobile.lab import start

ALL_CASES = ("E2E-01", "E2E-02", "E2E-03")
FIXTURE = "app.uniclipboard.e2e.clipboard"
DEVICE_NAME = "Unic 0046 Desktop"

checked = partial(lab.checked, timeout=40)
until = partial(lab.until, interval=0.65)


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def listening(port):
    with socket.socket() as sock:
        sock.settimeout(0.5)
        return sock.connect_ex(("127.0.0.1", port)) == 0


class Mobile:
    def __init__(self, options):
        self.options = options
        self.app_id = driver.APP_IDS[options.platform]
        self.ios = options.platform == "ios"
        self.device = options.device
        self.output = options.output
        self.overrides = {}

    def adb(self, *args, **kwargs):
        return checked("adb", "-s", self.device, *args, **kwargs)

    def simctl(self, command, *args, **kwargs):
        return checked("xcrun", "simctl", command, self.device, *args, **kwargs)

    def flow(self, name, step, **env):
        driver.run_flow(
            self.options.platform, self.device, EXPO_E2E / "flows" / f"{name}.mjs", env, self.output / step,
        )

    def install(self, cleanup, derp, relay_port):
        self.overrides = {
            "UNIC_TAILCAT_DERP_MAP_URL": derp["map_url"],
            "UNIC_UPDATE_BASE_URL": "http://127.0.0.1:1",
        }
        sdk = Path(os.environ.get("ANDROID_HOME", Path.home() / "Library/Android/sdk"))
        for artifact, expected_id in ((self.options.app, self.app_id), (self.options.fixture, FIXTURE)):
            driver.verify_artifact(self.options.platform, artifact, bundle_id=expected_id,
                                   analyzer=sdk / "cmdline-tools/latest/bin/apkanalyzer")
        driver.verify_virtual_device(self.options.platform, self.device)
        if self.ios:
            if f'"{self.app_id}"' in self.simctl("listapps"):
                raise RuntimeError("Select an iOS Simulator without an existing shell installation")
            self.simctl("install", self.options.app, timeout=120)
            self.simctl("install", self.options.fixture, timeout=120)
            # The extension starts in a separate process without SIMCTL_CHILD_*.
            self.simctl("spawn", "launchctl", "setenv", "UNIC_TAILCAT_DERP_MAP_URL", derp["map_url"])
            cleanup.callback(self.simctl, "spawn", "launchctl", "unsetenv", "UNIC_TAILCAT_DERP_MAP_URL")
        else:
            if self.adb("shell", "pm", "list", "packages", self.app_id):
                raise RuntimeError("Select an Android emulator without an existing shell installation")
            for port in (relay_port, derp["map_port"], derp["derp_port"]):
                mapping = f"tcp:{port}"
                self.adb("reverse", "--no-rebind", mapping, mapping)
                cleanup.callback(self.adb, "reverse", "--remove", mapping)
            self.adb("install", "-r", self.options.app, timeout=120)
            self.adb("install", "-r", self.options.fixture, timeout=120)
            if self.options.grant_overlay:
                self.adb("shell", "appops", "set", self.app_id, "SYSTEM_ALERT_WINDOW", "allow")

    def open(self, *, share=None, files=False):
        if self.ios:
            if share is not None:
                subprocess.run(["xcrun", "simctl", "terminate", self.device, FIXTURE], capture_output=True)
                self.simctl("launch", FIXTURE, "-shareText", share, "-shareFiles", "YES" if files else "NO")
                return
            env = {f"SIMCTL_CHILD_{key}": value for key, value in self.overrides.items()}
            self.simctl("launch", self.app_id, env=os.environ | env)
            return
        args = ["am", "start", "-W", "-n", f"{self.app_id}/.MainActivity"]
        for key, value in self.overrides.items():
            args += ["--es", key, value]
        if share is not None:
            args += ["-a", "android.intent.action.SEND", "-t", "text/plain", "--es", "android.intent.extra.TEXT", share]
        self.adb("shell", shlex.join(args))

    def stop(self):
        if self.ios:
            self.simctl("terminate", self.app_id)
        else:
            self.adb("shell", "am", "force-stop", self.app_id)

    def running(self, bundle):
        # UIKitApplication:<bundle-id>[...] is a running app, not its .Share service.
        processes = self.simctl("spawn", "launchctl", "list")
        return bool(re.search(r"(?m)^\d+\s+[-\d]+\s+UIKitApplication:" + re.escape(bundle) + r"\[", processes))

    def assert_no_shell(self, row, stage):
        if self.running(self.app_id) or not self.running(FIXTURE):
            raise RuntimeError(f"{stage}: expected fixture running without the containing app")
        stages = row.setdefault("source_without_shell", [])
        if stage not in stages:
            stages.append(stage)

    def seed(self, case, text):
        if self.ios:
            subprocess.run(["xcrun", "simctl", "terminate", self.device, FIXTURE], capture_output=True)
            self.simctl("launch", FIXTURE, "-clipboardText", text)
            until("fixture clipboard write", lambda: self.simctl("pbpaste") == text, timeout=15)
        else:
            self.adb("shell", "am", "start", "-W", "-S", "-n", f"{FIXTURE}/.ClipboardFixture", "--es", "clipboardText", text)
            self.flow("conflict-android-clipboard", case + "-seed", CLIPBOARD_TEXT=text)

    def assert_clipboard(self, text, check):
        if self.ios:
            observed = self.simctl("pbpaste")
            if observed != text:
                raise RuntimeError(f"{check}: unexpected clipboard content")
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


def run_case(mobile, signals, case, row, acknowledgements, check_delivery, *,
             reconnect=None, on_receipt=None, **inputs):
    """Keep one CLI alive from the native launch through the last UI assertion."""
    mixed = inputs.get("SHARE_FILES") == "1"
    step = case + ("-mixed" if mixed else "-retry" if reconnect else "")
    if reconnect:
        inputs["SHARE_RETRY"] = "1"
    signals.mkdir(mode=0o700)
    sharing = case in ("E2E-01", "E2E-02")
    name = "conflict-sheet" if sharing else "conflict-history"
    extension = mobile.ios and sharing
    if extension:
        inputs["SHARE_FIXTURE"] = "1"
        # A cold launch of the default clipboard fixture clears its board.
        # Start the actual sharing mode before the UI runner attaches.
        mobile.assert_clipboard(inputs["LOCAL_TEXT"], step + "-before-source")
        mobile.open(share=inputs["SHARED_TEXT"], files=mixed)
    with ThreadPoolExecutor(max_workers=1) as pool:
        flow = pool.submit(
            mobile.flow, name, step, CONFLICT_SIGNALS=str(signals), CONFLICT_CASE=case, **inputs,
        )

        def require_session(stage):
            if flow.done():
                flow.result()
                raise RuntimeError(f"{case} ended before {stage}")

        @contextmanager
        def checkpoint(stage):
            def ready():
                require_session(stage)
                if stage in ("partial", "received"):
                    mobile.assert_no_shell(row, "awaiting_result")
                    row["process_checks_during_send"] = row.get("process_checks_during_send", 0) + 1
                return (signals / stage).is_file()

            until(f"{case} {stage}", ready, timeout=150)
            print(case, stage, flush=True)
            yield
            require_session(stage)
            (signals / (stage + "-done")).touch(exist_ok=False)

        def new_acknowledgements():
            require_session("Relay acknowledgement")
            count = acknowledgements() - before_ack
            return count if count > 0 else None

        try:
            with checkpoint("launch"):
                before_ack = acknowledgements() if case != "E2E-02" else None
                if not extension:
                    mobile.open(share=inputs["SHARED_TEXT"] if sharing else None)
                source_opened = time.monotonic()
                if extension:
                    mobile.assert_clipboard(inputs["LOCAL_TEXT"], step + "-at-source")
                    mobile.assert_no_shell(row, "source")
            if sharing:
                with checkpoint("sheet"):
                    if extension:
                        row["source_to_sheet_checkpoint_ms"] = round(1000 * (time.monotonic() - source_opened))
                    mobile.screenshot(step + "-system-surface")
                    if extension:
                        mobile.assert_no_shell(row, "presented")
                        check_delivery(0)
                if extension and case == "E2E-02":
                    with checkpoint("selected"):
                        mobile.assert_no_shell(row, "selected")
                        check_delivery(0)
                        mobile.screenshot(step + "-selected")
                        row["before_send"] = "PASS"
                        start_send = time.monotonic()
                    if reconnect:
                        with checkpoint("partial"):
                            mobile.assert_no_shell(row, "partial")
                            mobile.screenshot(step + "-partial")
                            reconnect()
                            row["partial_receipt"] = "PASS"
                            start_send = time.monotonic()
                    with checkpoint("received"):
                        row["send_to_receipt_checkpoint_ms"] = round(1000 * (time.monotonic() - start_send))
                        mobile.assert_no_shell(row, "received")
                        check_delivery(1)
                        mobile.screenshot(step + "-receipt")
                        row["remote_received"] = "PASS"
                        if on_receipt:
                            on_receipt()
            if case in ("E2E-01", "E2E-03"):
                with checkpoint("relay"):
                    row["relay_acknowledgements"] = until("mobile Relay acknowledgement", new_acknowledgements)
            if case == "E2E-01":
                with checkpoint("after-relay"):
                    mobile.screenshot(case + "-after-relay-ack-system-surface")
            if extension:
                with checkpoint("returned"):
                    mobile.assert_no_shell(row, "returned")
                    mobile.screenshot(step + "-returned")
                    check_delivery(1 if case == "E2E-02" else 0)
            flow.result()
        except Exception:
            if extension and "source" in row.get("source_without_shell", []):
                mobile.screenshot(step + "-source-failure")
            raise
        finally:
            (signals / "stop").touch()


def mixed_share(mobile, signals, row, cli, control_cli, inputs):
    """Drive a real multi-provider activity and compare the receiver's raw parts."""
    samples = Path(mobile.simctl("get_app_container", FIXTURE, "data")) / "Documents" / "ShareSamples"
    samples.mkdir()
    fixtures = EXPO_E2E / "fixtures"
    originals = ROOT / "engine/testdata/original-image-v2"
    sources = {
        "preview.png": ("image/png", fixtures / "history-delete.png"),
        "sample.jpg": ("image/jpeg", fixtures / "android-clipboard/images/source.jpg"),
        "sample.tiff": ("image/tiff", fixtures / "android-clipboard/images/source.tiff"),
        "sample.webp": ("image/webp", originals / "animation.webp"),
        "sample.gif": ("image/gif", originals / "animation.gif"),
        "sample.heic": ("image/heic", originals / "still.heic"),
        "sample.heif": ("image/heif", originals / "still.heif"),
    }
    for name, (_, source) in sources.items():
        shutil.copyfile(source, samples / name)
    (samples / "snippet.html").write_text("<strong>Unic</strong>", encoding="utf-8")
    with ZipFile(samples / "report.zip", "w") as archive:
        archive.writestr("note.txt", inputs["SHARED_TEXT"])
    if shutil.which("ffmpeg"):
        subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=blue:s=64x64:d=0.4",
                        "-c:v", "mpeg4", str(samples / "sample.mp4")], timeout=15, check=True)
    files = list(samples.iterdir())
    link = "https://example.invalid/" + inputs["SHARED_TEXT"]
    expected = [hashlib.sha256(file.read_bytes()).hexdigest() for file in files]
    representations = {name: mime for name, (mime, _) in sources.items()} | {"snippet.html": "text/html"}
    typed = {digest: representations[file.name] for file, digest in zip(files, expected) if file.name in representations}
    named = {file.name: digest for file, digest in zip(files, expected) if file.name not in representations}
    expected.append(hashlib.sha256(link.encode()).hexdigest())
    typed[expected[-1]] = "text/plain"

    def entries(command):
        return json.loads(command("history", "list", "--origin", "remote_device", "--json"))

    before = {entry["id"] for entry in entries(cli)}
    control_before = {entry["id"] for entry in entries(control_cli)}

    def verify(sent):
        if {entry["id"] for entry in entries(control_cli)} != control_before:
            raise RuntimeError("The unselected control received a new item")
        added = [entry for entry in entries(cli) if entry["id"] not in before]
        if len(added) != len(expected) * sent:
            raise RuntimeError("Wrong number of received items in a mixed share")
        if not sent:
            return
        digests = []
        exported = {}
        for entry in added:
            parts = entry["parts"]
            if len(parts) != 1 or not parts[0]["available"]:
                raise RuntimeError("Missing original content in a mixed share")
            # Clipboard application dismisses the transient received entry.
            # Export this exact history record to check its name and bytes together.
            with tempfile.TemporaryDirectory(dir=signals) as folder:
                cli("history", "export", entry["id"], "--output", folder)
                output = list(Path(folder).iterdir())
                if len(output) != 1 or not output[0].is_file():
                    raise RuntimeError("Expected a single exported part")
                digest = hashlib.sha256(output[0].read_bytes()).hexdigest()
                digests.append(digest)
                if digest in typed:
                    if parts[0]["kind"] != "representation" or parts[0]["mime"] != typed[digest]:
                        raise RuntimeError(f"Lost the original {typed[digest]} representation")
                elif parts[0]["kind"] == "file":
                    if parts[0]["mime"] != "application/octet-stream":
                        raise RuntimeError("File URL inherited a parallel representation's MIME type")
                    exported[output[0].name] = digest
        missing = Counter(expected) - Counter(digests)
        if missing:
            formats = sorted(typed.get(digest, "file") for digest in missing)
            raise RuntimeError(f"Missing original bytes in mixed share for {', '.join(formats)}")
        if any(exported.get(name) != digest for name, digest in named.items()):
            raise RuntimeError("A file name did not match its original bytes")

    def send_reply():
        # The only peer paired with this desktop is the isolated mobile device.
        (peer,) = json.loads(cli("status", "--json"))["peers"]
        reply = signals.parent / "reply.zip"
        with ZipFile(reply, "w") as archive:
            archive.writestr("reply.txt", "reply-" + inputs["SHARED_TEXT"])
        row["inbound_file"] = "FAIL"
        report = json.loads(cli("send", "--to", peer["id"], "--file", "--json", reply))["send"]
        (target,) = report["operation"]["targets"]
        if (report["outcome"] != "success" or target["peer_id"] != peer["id"]
                or target["state"] != "sent" or target.get("receipt_stage") != "remote_received"):
            raise RuntimeError("The visible extension did not acknowledge the file")
        mobile.assert_no_shell(row, "inbound_file")
        row["inbound_file"] = target["receipt_stage"]

    row["movie"] = "NOT_RUN"
    if mobile.running(mobile.app_id):
        mobile.stop()
    run_case(mobile, signals, "E2E-02", row, None, verify, on_receipt=send_reply,
             **(inputs | {"SHARE_FILES": "1", "SHARED_TEXT": link, "ITEM_COUNT": str(len(expected))}))
    row.update(verified_sha256=expected, verified_formats=sorted(typed.values()), control_deliveries=0, file_names="PASS")
    if (samples / "sample.mp4").exists():
        row["movie"] = "PASS"


def received_text(command):
    # The text category also contains HTML-only entries. history show
    # without a part index requires a plain-text representation.
    entries = json.loads(command("history", "list", "--type", "text", "--origin", "remote_device", "--json"))
    for entry in entries:
        if any(part["mime"] == "text/plain" for part in entry["parts"]):
            yield entry["id"], command("history", "show", entry["id"])


def retry_share(mobile, signals, row, cli, control_cli, restart, inputs):
    """Keep the first receipt, reconnect the second recipient and require an explicit retry."""
    first = []

    def matches(command):
        return [item_id for item_id, text in received_text(command) if text == inputs["SHARED_TEXT"]]

    def reconnect():
        first.extend(matches(cli))
        if len(first) != 1:
            raise RuntimeError("Expected one delivery before retry")
        restart()
        if matches(control_cli):
            raise RuntimeError("Reconnection must not send the item")

    def verify_retry(sent):
        if matches(cli) != first or (sent and len(matches(control_cli)) != 1):
            raise RuntimeError("Unexpected history change during targeted retry")

    run_case(mobile, signals, "E2E-02", row, None, verify_retry, reconnect=reconnect, **inputs)
    mobile.assert_clipboard(inputs["LOCAL_TEXT"], "E2E-02-retry-clipboard")
    row["first_history_unchanged"] = "PASS"


def run(options, receipt):
    with ExitStack() as cleanup:
        private = Path(cleanup.enter_context(tempfile.TemporaryDirectory(prefix="uc46-", dir="/private/tmp")))
        derp = lab.start_derp(cleanup, options, interval=0.65)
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

        # Direct-send-only runs must also prove that the extension can work
        # with no Relay profile. The complete suite keeps its hosted Relay.
        cases = options.case or ALL_CASES
        direct_only = options.platform == "ios" and list(cases) == ["E2E-02"]
        env = lab.desktop_env(private, derp)
        if not direct_only:
            env.update(UNIC_RELAY_URL=relay_url, UNIC_RELAY_ACCESS_KEY="")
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
            return [text for _, text in received_text(cli)]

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

        relay_config = 'enabled = false\n' if direct_only else f'enabled = true\nurl = "{relay_url}"\n'
        (private / "config.toml").write_text(
            f'device_name = "{DEVICE_NAME}"\n[telemetry]\nenabled = false\n[sync.relay]\n{relay_config}'
        )
        cli("init", "--fresh")
        start_unicd()
        control_id = ""
        with_control = options.platform == "ios" and "E2E-02" in cases
        if with_control:
            control = private / "control"
            control.mkdir()
            (control / "config.toml").write_text(
                'device_name = "Second desktop"\n[telemetry]\nenabled = false\n[sync.relay]\nenabled = false\n'
            )
            control_env = lab.desktop_env(control, derp)

            def control_cli(*args):
                return checked(options.bin_dir / "unic", *args, env=control_env)

            def control_status():
                return json.loads(control_cli("status", "--json"))

            def approve_control(peer_id, fingerprint):
                control_cli("device", "approve", peer_id, fingerprint)
                until("unselected control connected", lambda: any(
                    p.get("id") == peer_id and p.get("connected") for p in control_status().get("peers") or []
                ))

            control_cli("init", "--fresh")
            logs = options.output / "control"
            logs.mkdir()
            control_session = cleanup.enter_context(ExitStack())

            def start_control():
                start(control_session, logs, options.bin_dir / "unicd", env=control_env)
                until("second desktop socket", (control / "unic.sock").exists, timeout=20)

            def restart_control():
                start_control()
                until("second desktop reconnect", lambda: any(
                    peer.get("connected") for peer in control_status().get("peers") or []
                ), timeout=55)
                if control_status()["id"] != control_id:
                    raise RuntimeError("The second desktop changed identity")

            start_control()

        mobile = Mobile(options)
        mobile.install(cleanup, derp, relay_port)
        if with_control:
            print("Checking the extension before first launch", flush=True)
            sample = "Unic share preview"
            mobile.open(share=sample)
            mobile.flow("conflict-sheet", "uninitialized", SHARE_FIXTURE="1",
                        CONFLICT_CASE="uninitialized", SHARED_TEXT=sample)
        if mobile.ios:
            # A preceding run can leave its synthetic marker in the simulator.
            # Keep paste prompts out of onboarding, as in the iOS live suite.
            mobile.seed("setup", "")
        mobile.open()
        mobile.flow("conflict-setup", "setup", RELAY_URL=relay_url, DIRECT_ONLY="1" if direct_only else "0")

        print("Verifying receiver pairing", flush=True)
        ticket = until("pairing ticket", lambda: driver.pairing_ticket(cli))
        mobile.open()

        def approve_and_wait(peer_id, fingerprint):
            cli("device", "approve", peer_id, fingerprint, timeout=15)

            def paired_route():
                return any(
                    peer.get("id") == peer_id and peer.get("connected")
                    and (direct_only or any(binding.get("relay_route_ready") for binding in peer.get("bindings") or []))
                    for peer in status().get("peers") or []
                )

            until("paired mobile peer and required routes", paired_route)

        driver.pair_mobile(
            options.platform, options.device, ticket, options.output / "pair-join",
            lambda: status().get("pending"), approve_and_wait,
        )
        if with_control:
            print("Verifying control pairing", flush=True)
            control_ticket = until("unselected ticket", lambda: driver.pairing_ticket(control_cli))
            mobile.open()
            try:
                driver.pair_mobile(
                    options.platform, options.device, control_ticket, options.output / "pair-control",
                    lambda: control_status().get("pending"), approve_control,
                )
            except RuntimeError:
                print("Control pending approvals", len(control_status().get("pending") or []), flush=True)
                raise
            control_id = control_status()["id"]
            if not control_id or control_id == status()["id"]:
                raise RuntimeError("Control must have a distinct identity")

        # The pairing CLI closes the shell. Restore the overrides before the first case.
        mobile.open()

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
                raise RuntimeError("Expected one Relay mailbox commit")
            return {key: targets[0][key] for key in ("state", "receipt_stage", "transport_route") if key in targets[0]}

        desktop = status()
        if not desktop.get("id") or desktop.get("name") != DEVICE_NAME:
            raise RuntimeError("Unexpected isolated desktop identity")
        prefix = f"UC0046{options.platform.upper()}{int(time.time())}"
        for case in cases:
            receipt["cases"][case] = {"status": "FAIL", "started_at": time.time()}
            row = receipt["cases"][case]
            local, remote_label, shared = (prefix + case[-1] + label for label in "ABC")
            remote = remote_label.ljust(64, "B") if case == "E2E-03" else remote_label
            if case in ("E2E-01", "E2E-03"):
                row["send"] = store_offline(remote)
            if case == "E2E-02" and mobile.ios:
                mobile.stop()
            mobile.seed(case, local)

            def check_delivery(expected, sample=shared):
                if history().count(sample) != expected:
                    raise RuntimeError("Unexpected selected receiver delivery count")
                if control_id and any(text == sample for _, text in received_text(control_cli)):
                    raise RuntimeError("Share leaked to the unselected device")

            inputs = dict(
                LOCAL_TEXT=local, REMOTE_LABEL=remote_label, REMOTE_TEXT=remote, SHARED_TEXT=shared,
                DEVICE_NAME=DEVICE_NAME, TARGET_DEVICE_ID=desktop["id"], CONTROL_DEVICE_ID=control_id,
            )
            run_case(mobile, private / case, case, row, acknowledgements, check_delivery, **inputs)

            if case == "E2E-01" and mobile.ios:
                # Bind a new session to Unic only after the source flow has returned.
                mobile.open()
                mobile.flow("conflict-sheet", case + "-host", CONFLICT_CASE="review-cancel", **inputs)
                check_delivery(0)
                row["cancelled_draft"] = "PASS"

            if case == "E2E-02":
                until("the explicit share in desktop history", lambda: shared in history())
                mobile.assert_clipboard(local, case + "-clipboard")
                mobile.open()
                if board_name:
                    until("desktop clipboard to contain the explicit share", lambda: checked(
                        options.desktop_clipboard, "read", board_name,
                    ) == shared, timeout=15)
                deadline = time.monotonic() + 12
                while time.monotonic() < deadline:
                    entries = history()
                    if local in entries or entries[:1] != [shared]:
                        raise RuntimeError("The old mobile copy replaced the explicit share in desktop history")
                    if board_name and checked(options.desktop_clipboard, "read", board_name) != shared:
                        raise RuntimeError("The isolated desktop pasteboard changed after the explicit share")
                    time.sleep(1)
                if mobile.ios:
                    mobile.flow("conflict-sheet", case + "-host", CONFLICT_CASE="review-sent", **inputs)
                    check_delivery(1)
                    row["selected_deliveries"] = 1
                    row["control_deliveries"] = 0
                    if mobile.running(mobile.app_id):
                        mobile.stop()
                    handoff = prefix + "H"
                    mobile.open(share=handoff)
                    mobile.assert_no_shell(row, "handoff_source")
                    print(case, "manual handoff", flush=True)
                    mobile.flow("conflict-sheet", case + "-handoff", CONFLICT_CASE="handoff",
                                SHARED_TEXT=handoff, SHARE_FIXTURE="1")
                    if mobile.running(mobile.app_id):
                        raise RuntimeError("Saving a draft launched the containing app")
                    row["handoff_without_shell"] = "PASS"
                    mobile.open()
                    mobile.flow("conflict-sheet", case + "-import", CONFLICT_CASE="review-handoff",
                                SHARED_TEXT=handoff)
                    if mobile.running(mobile.app_id):
                        mobile.stop()
                    mobile.open()
                    mobile.flow("conflict-sheet", case + "-reopen", CONFLICT_CASE="review-reopened",
                                SHARED_TEXT=handoff)
                    check_delivery(0, handoff)
                    check_delivery(1)
                    mobile.assert_clipboard(local, case + "-handoff-clipboard")
                    row["manual_handoff"] = "PASS"
                    row["mixed"] = {}
                    mixed_share(mobile, private / "mixed", row["mixed"], cli, control_cli, inputs)
                    mobile.assert_clipboard(local, case + "-mixed-clipboard")
                    if direct_only:
                        # For a fresh item the control becomes an explicitly
                        # selected second recipient, initially without a route.
                        control_session.close()
                        row["retry"] = {}
                        retry_share(mobile, private / "retry", row["retry"], cli, control_cli, restart_control,
                                    inputs | {"SHARED_TEXT": prefix + "R"})
                    if case != cases[-1]:
                        mobile.open()
                if board_name:
                    row["desktop_clipboard"] = "PASS: isolated AppKit pasteboard"
                row["desktop_system_clipboard"] = "NOT_RUN"
            else:
                row["remote_history_detail"] = "PASS"
                if case == "E2E-03":
                    row["history_order"] = "PASS"
                mobile.assert_clipboard(local, case + "-clipboard")
                if case != cases[-1]:
                    # A later offline case must be able to terminate the running shell.
                    mobile.open()
            row["status"] = "PARTIAL" if case == "E2E-02" else "PASS"
            row["finished_at"] = time.time()
            write_receipt(options, receipt)


def write_receipt(options, receipt):
    (options.output / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")


def main():
    if sys.argv[1:] == ["--list"]:
        print(json.dumps(ALL_CASES))
        return
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--platform", choices=("ios", "android"), required=True)
    parser.add_argument("--device", required=True)
    parser.add_argument("--app", type=Path, required=True)
    parser.add_argument("--fixture", type=Path, required=True)
    parser.add_argument("--bin-dir", type=Path, required=True)
    parser.add_argument("--derp-bin", type=Path, required=True)
    parser.add_argument("--desktop-clipboard", type=Path, help="Native named-pasteboard probe for the desktop host")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--case", choices=ALL_CASES, action="append")
    parser.add_argument("--grant-overlay", action="store_true", help="Grant SYSTEM_ALERT_WINDOW on Android before running")
    options = parser.parse_args()
    if options.case and len(set(options.case)) != len(options.case):
        parser.error("each case must be requested once per output directory")
    for name in ("app", "fixture", "bin_dir", "derp_bin", "output"):
        setattr(options, name, getattr(options, name).resolve())
    if options.desktop_clipboard:
        options.desktop_clipboard = options.desktop_clipboard.resolve()
    options.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    receipt = {
        "platform": options.platform,
        "device": options.device,
        **lab.source_identity(),
        "artifacts": {},
        "cases": {case: {"status": "NOT_RUN"} for case in (*ALL_CASES, "E2E-04")},
    }
    try:
        receipt["e2e"] = driver.mobile_version()
        for artifact in (options.app, options.fixture, options.derp_bin, *(options.bin_dir / name for name in ("unic", "unicd", "unic-relay", "relayprobe"))):
            receipt["artifacts"][str(artifact)] = driver.sha256_tree(artifact)
        if options.desktop_clipboard:
            receipt["artifacts"][str(options.desktop_clipboard)] = driver.sha256_tree(options.desktop_clipboard)
        run(options, receipt)
    except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as error:
        # Command arguments and child diagnostics can contain sensitive data.
        receipt["failure"] = f"{Path(error.cmd[0]).name} failed ({type(error).__name__})"
        raise SystemExit(receipt["failure"]) from None
    except Exception as error:
        receipt["failure"] = str(error)
        raise
    finally:
        write_receipt(options, receipt)


if __name__ == "__main__":
    main()
