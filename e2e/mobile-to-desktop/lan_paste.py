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
APP = "app.uniclipboard.android.dev.MainActivity"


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

    def android_generation(self):
        self.launch(FIXTURE + "/.ClipboardFixture", "--ez", "readGeneration", "true")
        screen = self.screen()
        stamp = re.search(r'text="Generation ([1-9][0-9]+)"', screen)
        require('package="' + FIXTURE + '"' in screen and stamp, "unavailable Android generation")
        self.activate()
        require(wait_for(self.ready, "generation reconnect") == self.peer, "peer changed")
        return stamp[1]

    def android_processes(self):
        return {name: pid for pid, name in (line.split(maxsplit=1) for line in
                self.shell("ps", "-A", "-o", "PID,NAME").splitlines() if len(line.split()) == 2)
                if name in (self.app, self.app + ":sync")}

    def restart_android(self, recopy=None):
        before = self.android_processes()
        require(self.foreground() and len(before) == 2, "Android processes missing")
        self.shell("am", "force-stop", self.app)
        wait_for(lambda: not self.android_processes() and not self.ready(), "Android still running")
        if recopy is not None:
            self.copy_android("text", recopy)
        self.activate()
        after = wait_for(lambda: p if len(p := self.android_processes()) == 2 else None, "Android not running")
        require(all(after[name] != pid for name, pid in before.items()), "warm Android process")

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

    def connect_service(self, conn):
        conn.sock = socket.socket(socket.AF_UNIX)
        conn.sock.settimeout(5)
        conn.sock.connect(str(self.home / "unic.sock"))

    def api(self, path):
        conn = http.client.HTTPConnection("localhost")
        try:
            self.connect_service(conn)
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
        self.check_devices(report)
        self.peer = wait_for(self.ready, "LAN connection")

    def check_devices(self, report):
        require(sys.platform == "darwin" and self.args.authorized, "supervised clipboard permission required")
        require((self.home / "e2e-owner").read_text() == "desktop-e2e", "missing isolated home marker")
        owner = command("lsof", "-nP", "-t", str(self.home / "unic.sock"))
        require(owner.isdigit() and command("ps", "-p", owner, "-o", "comm=") ==
                str(self.args.bin.resolve() / "unicd"), "unexpected desktop service")
        self.check_android(report)
        report["driver"] = sha(self.args.driver.read_bytes())
        report["mac"] = {n: sha((self.args.bin / n).read_bytes()) for n in ("unicd", "unic-desktop", "unic-helper")}
        report["platform"] = ["macOS " + command("sw_vers", "-productVersion"),
                              "Android " + self.shell("getprop", "ro.build.version.release")]

    def check_android_target(self, report):
        command("node", "--input-type=module", "-e",
                'import {inspectDevice} from "./e2e/mobile/device.mjs";'
                'if (inspectDevice("android",process.argv[1],true).type!=="physical") process.exit(1)',
                self.args.device)
        require(command("adb", "-d", "get-serialno") == self.args.device, "USB device mismatch")

    def check_android(self, report):
        require(re.fullmatch(r"app\.uniclipboard\.android\.dev\.[a-z][a-z0-9_]*", self.app),
                "use a dedicated Android application ID")
        self.check_android_target(report)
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

    def write_counts(self):
        # Android can omit other package headings but keep their attribution rows
        # when --package is used. Select full headings on-device before summing.
        totals = self.shell("dumpsys appops --history | awk -v app=" + self.app +
                            " -v editor=" + FIXTURE + r""" '
            $1 == "History:" { history = 1 }
            $1 == "snapshot:" || $1 == "Uid" { owner = 0 }
            $1 == "Package" { owner = $2 == app ":" ? 1 : ($2 == editor ":" ? 2 : 0) }
            /:$/ { writing = $1 == "WRITE_CLIPBOARD:" }
            owner && writing && match($0, /access=[0-9]+/) {
                count[owner] += substr($0, RSTART+7, RLENGTH-7)
            }
            END { if (history) print count[1]+0, count[2]+0 }
        '""")
        require(re.fullmatch(r"[0-9]+ [0-9]+", totals), "missing AppOps history")
        return tuple(map(int, totals.split()))

    def count_writes(self, row=None):
        if not self.args.write_counts:
            return
        current = self.write_counts()
        if row is None:
            self.writes = current
            return
        app, editor = (value - last for value, last in zip(current, self.writes))
        self.writes = current
        row.update(android_app_writes=app, android_editor_writes=editor)
        received = row.get("to") == "android" and row.get("step") != "denied"
        copied = row.get("to") == "mac"
        require((app, editor) == (int(received), int(copied)), "unexpected clipboard write count")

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


def verify_snapshot(before, after):
    """Allow only normal eviction of completed operations in the default Mac lab."""
    ops, history = before
    current, rows = after
    require(history == rows, "history changed")
    require(all(key in ops and ops[key] == op for key, op in current.items()), "new or changed operation")
    missing = ops.keys() - current.keys()
    cutoff = time.time_ns() // 1_000_000 - 30 * 60 * 1000
    for key in missing:
        op = ops[key]
        require(op["phase"] == "completed" and 0 < op["updated_at_ms"] < cutoff,
                "operation disappeared before expiry")
    return len(missing)


def exercise(lab, row, data, expected, *, cold_copy=False, expected_route="lan_direct"):
    kind = row["kind"]
    forward = row["to"] == "android"
    require(lab.foreground() and wait_for(lab.ready, "reconnect") == lab.peer, "pair changed")
    cards = lab.cards()
    before = lab.snapshot()
    generation = lab.board("generation")
    require(generation == lab.expected_generation, "desktop clipboard changed between cases")
    row["input_sha256"] = sha(data)
    if forward:
        generation = lab.board("copy", kind, data)
        require(generation == lab.expected_generation + 1, "unexpected desktop copy count")
    elif cold_copy:
        lab.restart_android(recopy=data)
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
    require(row["route"] == expected_route, "unexpected delivery route")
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
    lab.expected_generation = generation
    lab.count_writes(row)


def cold_start(lab, report):
    data = secrets.token_hex(12).encode()
    previous = None
    for step in ("initial", "recopy", "received"):
        destination = "android" if step == "received" else "mac"
        if destination == "android":
            data = secrets.token_hex(12).encode()
        row = {"to": destination, "kind": "text", "step": step, "paste": False}
        report["cases"].append(row)
        exercise(lab, row, data, sha(data), cold_copy=step == "recopy")
        baseline = lab.snapshot()
        generation = lab.board("generation")
        stamp = lab.android_generation()
        require(stamp != previous, "missing new copy")
        previous = stamp
        cards = lab.cards()
        verify_snapshot(baseline, lab.snapshot())
        require(lab.board("generation") == generation, "warm replay")
        lab.restart_android()
        require(wait_for(lab.ready, "cold reconnect") == lab.peer, "changed peer")
        wait_for(lab.cards, "missing Android history")
        time.sleep(3)
        after = lab.snapshot()
        current = lab.cards()
        row.update(reconnected=True, new_cards_after_restart=len(current - cards),
                   operations_after_restart=len(after[0].keys() - baseline[0].keys()),
                   rows_after_restart=len(after[1].keys() - baseline[1].keys()),
                   writes_after_restart=lab.board("generation") - generation)
        row["unchanged_generation"] = lab.android_generation() == stamp
        require(row["unchanged_generation"], "Android clipboard changed during restart")
        if row["writes_after_restart"]:
            row["same_payload"] = lab.board("paste", "text", data) == generation + 1
        verify_snapshot(baseline, after)
        row["expired_operations"] = verify_snapshot(baseline, lab.snapshot())
        require(current == cards and lab.board("generation") == generation,
                "clipboard replay on Android restart")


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
    parser.add_argument("--write-counts", action="store_true",
                        help="Require calibrated Android AppOps write counts for the two packages")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--cold-start", action="store_true",
                      help="Restart the isolated Android sender and receiver without changing its clipboard")
    mode.add_argument("--write-control", action="store_true",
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
        lab.expected_generation = lab.board("generation")
        if args.cold_start:
            require(not report["android_foreground_service"], "disable the Android foreground service")
        if args.write_counts:
            lab.count_writes()
            report["write_source"] = "AppOps WRITE_CLIPBOARD access deltas"
        if args.write_control:
            lab.check_write_control()
        report["status"] = "FAIL"
        if args.write_control:
            write_control(lab, report)
        elif args.cold_start:
            cold_start(lab, report)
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
        require(generation == lab.expected_generation, "Mac clipboard changed before observation")
        start = time.monotonic()
        while True:
            require(lab.ready() == lab.peer, "disconnected during observation")
            require(lab.board("generation") == generation, "late change")
            report["expired_operations"] = verify_snapshot(baseline, lab.snapshot())
            report["quiet_seconds"] = int(time.monotonic() - start)
            if report["quiet_seconds"] >= 60:
                break
            time.sleep(1)
        require(lab.cards() == cards and cards, "late Android history change")
        if args.write_counts:
            report["late_writes"] = {}
            lab.count_writes(report["late_writes"])
        report["status"] = "PASS"
    except Exception as err:
        report["failure"] = str(err) if isinstance(err, Failure) else type(err).__name__
    finally:
        report["finished"] = int(time.time())
        (args.output / "manifest.json").write_text(json.dumps(report, indent=2) + "\n")
        checksums(args.output)
    print(report["status"], len(report["cases"]), report.get("failure", ""))
    return {"PASS": 0, "FAIL": 1, "NOT_RUN": 2}[report["status"]]
