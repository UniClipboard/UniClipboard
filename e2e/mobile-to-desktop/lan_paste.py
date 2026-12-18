"""Supervised system paste on an already paired, isolated Mac and Android lab."""
import argparse
import hashlib
import http.client
import json
from pathlib import Path
import re
import secrets
import socket
import subprocess
import sys
import time
import xml.etree.ElementTree as ET

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
FIXTURE = "app.uniclipboard.e2e.clipboard"
APP = "app.uniclipboard.shell.MainActivity"


class Failure(Exception):
    pass


def require(ok, reason):
    if not ok:
        raise Failure(reason)


def wait_for(probe, reason, seconds=30):
    end = time.monotonic() + seconds
    while True:
        value = probe()
        if value:
            return value
        require(time.monotonic() < end, reason)
        time.sleep(0.35)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def command(*args, data=None):
    proc = subprocess.run(args, input=data, capture_output=True, timeout=30, cwd=ROOT)
    require(proc.returncode == 0, "driver exited " + str(proc.returncode))
    return proc.stdout.decode().strip()


class Lab:
    def __init__(self, args):
        self.args = args
        self.home = args.home.resolve()
        self.app = args.package

    def shell(self, *args):
        return command("adb", "-s", self.args.device, "shell", *args)

    def screen(self):
        return command("adb", "-s", self.args.device, "exec-out", "uiautomator", "dump", "/dev/tty")

    def cards(self):
        screen = self.screen()
        require("<hierarchy" in screen and "</hierarchy>" in screen, "Android UI unavailable")
        tree = ET.fromstring(screen[screen.index("<hierarchy"):screen.index("</hierarchy>") + 12])
        return {n.get("resource-id") for n in tree.iter("node")
                if n.get("package") == self.app and "history-card-" in n.get("resource-id", "")}

    def launch(self, component, *extras):
        result = self.shell("am", "start", "-W", "--activity-clear-top", "-n", component, *extras)
        require("Status: ok" in result, "activity unavailable")

    def foreground(self):
        return self.app + "/" in next((line for line in
            self.shell("dumpsys", "activity", "activities").splitlines() if "mCurrentFocus=" in line), "")

    def activate(self):
        self.launch(self.app + "/" + APP)
        wait_for(self.foreground, "Android foreground")

    def paste_android(self, kind, expected):
        self.launch(FIXTURE + "/.PasteFixture", "--es", "kind", kind, "--es", "digest", expected)
        # Keep the UI hierarchy in memory. Never emit its contents.
        screen = self.screen()
        require('package="' + FIXTURE + '"' in screen and 'text="Paste matched"' in screen,
                "Android paste mismatch")

    def copy_android(self, kind, data):
        extras = ("clipboardText", data.decode()) if kind == "text" else ("clipboardImage", "source.png")
        self.launch(FIXTURE + "/.ClipboardFixture", "--es", *extras)
        marker = "Clipboard: " + extras[1] if kind == "text" else "Clipboard image: source.png"
        wait_for(lambda: marker in self.screen(), "Android copy did not complete", 12)

    def board(self, action, kind="text", data=None):
        return int(command(self.args.driver, action, kind, data=data))

    def api(self, path):
        conn = http.client.HTTPConnection("localhost")
        conn.sock = socket.socket(socket.AF_UNIX)
        conn.sock.settimeout(5)
        try:
            conn.sock.connect(str(self.home / "unic.sock"))
            conn.request("GET", "/v1/" + path)
            response = conn.getresponse()
            require(response.status == 200, "private service response")
            return json.load(response)
        finally:
            conn.close()

    def ready(self):
        peers = self.api("status")["peers"] or []
        require(len(peers) == 1 and len(peers[0]["bindings"]) == 1, "single peer required")
        binding = peers[0]["bindings"][0]
        require(binding["instance_id"] == "engine:lan" and binding["state"] == "authorized"
                and binding["sync_enabled"], "LAN approval required")
        return peers[0]["id"] if binding["connection"] == "connected" else None

    def preflight(self, report):
        require(sys.platform == "darwin" and self.args.authorized, "supervised clipboard permission required")
        require((self.home / "e2e-owner").read_text() == "desktop-e2e", "missing isolated home marker")
        owner = command("lsof", "-nP", "-t", str(self.home / "unic.sock"))
        require(owner.isdigit() and command("ps", "-p", owner, "-o", "comm=") ==
                str(self.args.bin.resolve() / "unicd"), "unexpected desktop service")
        require(re.fullmatch(r"app\.uniclipboard\.shell\.[a-z][a-z0-9_]*", self.app),
                "use a dedicated Android application ID")
        command("node", "--input-type=module", "-e",
                'import {inspectDevice} from "./e2e/mobile/device.mjs";'
                'if (inspectDevice("android",process.argv[1],true).type!=="physical") process.exit(1)',
                self.args.device)
        require(command("adb", "-d", "get-serialno") == self.args.device, "USB device mismatch")
        for package in [self.app, FIXTURE]:
            apk = self.shell("pm", "path", package).removeprefix("package:")
            require(re.fullmatch(r"/data/app/[\w=+./~-]+/base.apk", apk), "unexpected package path")
            digest = self.shell("sha256sum", apk).split()[0]
            require(re.fullmatch("[a-f0-9]{64}", digest), "missing APK digest")
            report[package] = digest
        require(int(self.shell("getprop", "ro.build.version.sdk")) >= 31, "Android 12 required")
        require(self.foreground(), "open the test app on Android")
        report["android_foreground_service"] = "isForeground=true" in self.shell(
            "dumpsys", "activity", "services", self.app)
        self.peer = wait_for(self.ready, "LAN connection")
        report["driver"] = sha(self.args.driver.read_bytes())
        report["mac"] = {n: sha((self.args.bin / n).read_bytes()) for n in ("unicd", "unic-desktop", "unic-helper")}
        report["platform"] = ["macOS " + command("sw_vers", "-productVersion"),
                              "Android " + self.shell("getprop", "ro.build.version.release")]

    def write_state(self):
        return self.shell("cmd", "appops", "get", "--uid", self.app, "WRITE_CLIPBOARD")

    def set_write(self, mode):
        self.shell("cmd", "appops", "set", "--uid", self.app, "WRITE_CLIPBOARD", mode)
        require("Uid mode: WRITE_CLIPBOARD: " + mode in self.write_state(), "UID mode mismatch")

    def check_write_control(self):
        # A foreground UID rule can override a package-level ignore rule.
        apps = self.shell("pm", "list", "packages", "-U").splitlines()
        uid = next(line.split("uid:")[1] for line in apps if line.startswith("package:" + self.app + " uid:"))
        require(uid.isdecimal() and sum(line.endswith("uid:" + uid) for line in apps) == 1,
                "shared Android UID")
        require("Uid mode: WRITE_CLIPBOARD: foreground" in self.write_state(),
                "expected Android foreground-only UID mode")

    def snapshot(self):
        return ({o["id"]: o for o in self.api("operations") or []},
                {h["id"]: h for h in self.api("history")["items"] or []})

    def completed(self, before):
        ops, history = self.snapshot()
        new_ops, new_rows = ops.keys() - before[0].keys(), history.keys() - before[1].keys()
        require(len(new_ops) <= 1 and len(new_rows) <= 1, "duplicate operation or history")
        if not new_ops or not new_rows:
            return None
        op = ops[new_ops.pop()]
        if op["phase"] != "completed":
            return None
        return op, history[new_rows.pop()]


def exercise(lab, row, data, expected):
    kind = row["kind"]
    forward = row["to"] == "android"
    require(lab.foreground() and wait_for(lab.ready, "reconnect") == lab.peer, "pair changed")
    cards = lab.cards()
    before = lab.snapshot()
    generation = lab.board("generation")
    row["input_sha256"] = sha(data)
    if forward:
        generation = lab.board("copy", kind, data)
    else:
        lab.copy_android(kind, data)
        row["link_during_copy"] = lab.ready() == lab.peer
        lab.activate()
    op, item = wait_for(lambda: lab.completed(before), "missing delivery")
    row.update(history_delta=1, operation_delta=1)
    require(item["kind"] == ("text" if kind == "text" else "image"), "wrong content type")
    if forward:
        require(item["origin"] == "local_system" and len(op["targets"]) == 1, "unexpected source")
        target = op["targets"][0]
        require(target["state"] == "sent" and target["receipt_stage"] == "remote_received",
                "missing remote receipt")
        row["receipt"] = target["receipt_stage"]
    else:
        target = op["receive"]
        require(target["peer_id"] == lab.peer and item["origin"] == "remote_device", "unexpected peer")
    row["route"] = target["transport_route"]
    require(row["route"] == "lan_direct", "unexpected delivery route")
    new_cards = wait_for(lambda: lab.cards() - cards, "Android history unchanged", 15)
    row["new_visible_cards"] = len(new_cards)
    require(len(new_cards) == 1, "unexpected Android history change")
    if forward:
        lab.paste_android(kind, expected)
        lab.activate()
    else:
        wait_for(lambda: lab.board("generation") != generation, "missing Mac write")
        actual = lab.board("paste", kind, data)
        row["generation_delta"] = actual - generation
        require(actual == generation + 1, "unexpected Mac clipboard generation")
        generation = actual
        trace = next(t for t in lab.api("audit/traces")["traces"] if t.get("history_id") == item["id"]
                     and t["origin"] == "remote")
        steps = lab.api("audit/traces/" + trace["trace_id"])["steps"]
        for event in ["commit.stored", "use.applied"]:
            row[event] = sum(s["type"] == event and s["status"] == "ok" for s in steps)
            require(row[event] == 1, "invalid audit count")
    require(wait_for(lab.ready, "post-paste reconnect") == lab.peer, "peer changed")
    require(lab.board("generation") == generation and lab.completed(before), "echo after paste")
    row["paste"] = True


def write_control(lab, report):
    def send(stage, data, expected):
        row = {"to": "android", "kind": "text", "paste": False, "step": stage}
        report["cases"].append(row)
        exercise(lab, row, data, sha(expected))

    original = secrets.token_hex(12).encode()
    send("before", original, original)
    started = time.monotonic()
    try:
        lab.set_write("ignore")
        send("denied", secrets.token_hex(12).encode(), original)
        state = lab.write_state()
        # AppOps retains older rejections. Only a new one inside this interval counts.
        rejected = re.search(r"rejectTime=\+(?:(\d+)s)?(\d+)ms\b", state)
        require(rejected is not None, "missing recent OS rejection")
        age_ms = int(rejected[1] or 0) * 1000 + int(rejected[2])
        require(age_ms <= (time.monotonic() - started) * 1000, "stale OS rejection")
        report["rejection_observed"] = True
    finally:
        lab.set_write("foreground")
        report["uid_restored"] = True
    new = secrets.token_hex(12).encode()
    send("restored", new, new)


def run(argv, png, checksums):
    parser = argparse.ArgumentParser(description=__doc__)
    for key in ("home", "bin", "driver", "output"):
        parser.add_argument("--" + key, type=Path, required=True)
    parser.add_argument("--device", required=True)
    parser.add_argument("--package", required=True)
    parser.add_argument("--authorized", action="store_true")
    parser.add_argument("--write-control", action="store_true",
                        help="Temporarily deny writes for the dedicated test UID and verify recovery")
    args = parser.parse_args(argv)
    args.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    report = {"started": int(time.time()), "status": "NOT_RUN", "cases": [], "physical_wan": "NOT_RUN"}
    lab = Lab(args)
    try:
        report["revision"] = command("git", "rev-parse", "HEAD")
        report["scenario"] = sha(Path(__file__).read_bytes())
        report["runner"] = sha((HERE / "run.py").read_bytes())
        report["native_source"] = sha((HERE / "MacPaste.swift").read_bytes())
        lab.preflight(report)
        if args.write_control:
            lab.check_write_control()
        report["status"] = "FAIL"
        if args.write_control:
            write_control(lab, report)
        else:
            image, _, pixels = png(48, 32, secrets.randbelow(256))
            source = (ROOT / "engine/testdata/original-image-v2/source.png").read_bytes()
            for to, kind, data in [("android", "text", secrets.token_hex(12).encode()),
                                   ("mac", "text", secrets.token_hex(12).encode()),
                                   ("android", "png", image), ("mac", "png", source)]:
                row = {"to": to, "kind": kind, "paste": False}
                report["cases"].append(row)
                exercise(lab, row, data, pixels if kind == "png" else sha(data))
        baseline = lab.snapshot()
        cards = lab.cards()
        generation = lab.board("generation")
        start = time.monotonic()
        while True:
            require(lab.ready() == lab.peer, "disconnected during observation")
            require(lab.board("generation") == generation and lab.snapshot() == baseline, "late change")
            report["quiet_seconds"] = int(time.monotonic() - start)
            if report["quiet_seconds"] >= 60:
                break
            time.sleep(1)
        require(lab.cards() == cards and cards, "late Android history change")
        report["status"] = "PASS"
    except Exception as err:
        report["failure"] = str(err) if isinstance(err, Failure) else type(err).__name__
    finally:
        report["finished"] = int(time.time())
        (args.output / "manifest.json").write_text(json.dumps(report, indent=2) + "\n")
        checksums(args.output)
    print(report["status"], len(report["cases"]), report.get("failure", ""))
    return {"PASS": 0, "FAIL": 1, "NOT_RUN": 2}[report["status"]]
