"""Android background clipboard recovery with a disposable Tart guest."""
import argparse
from contextlib import ExitStack
import json
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time
import traceback

from lan_paste import FIXTURE, Lab, ROOT, Failure, command, require, sha, verify_snapshot, wait_for

sys.path.insert(0, str(ROOT / "e2e"))
from mobile.driver import verify_virtual_device
from mobile.lab import source_identity

PACKAGE = "app.uniclipboard.android.dev"


class ResumeLab(Lab):
    def guest(self, *args, data=None):
        return command("tart", "exec", "-i", self.args.vm, *args, data=data or b"")

    def board(self, action, kind="text", data=None):
        if action == "copy":
            count, duration = self.guest("/tmp/bin3764/MacPaste", "publish", kind, data=data).split()
            print(json.dumps({"publish_ns": int(duration)}), file=self.report, flush=True)
            return int(count)
        return int(self.guest("/tmp/bin3764/MacPaste", action, kind, data=data))

    def api(self, path, body=None):
        args = ["curl", "-fsS", "--max-time", "15", "--unix-socket", str(self.home / "unic.sock")]
        if body is not None:
            args.extend(["-H", "Content-Type: application/json", "--data-binary", "@-"])
        result = self.guest(*args, "http://localhost/v1/" + path, data=json.dumps(body).encode())
        return json.loads(result) if result else None

    def peer_call(self, action="state", **params):
        require(self.instrument.poll() is None, "instrumentation stopped")
        prefix = ["adb", "-s", self.args.device, "shell", "-T", "run-as", self.app, "sh", "-c"]
        command(*prefix, "'cd cache/wifi-peer && cat > input && mv input request'",
                data=json.dumps(dict(action=action, **params)).encode())
        if action == "stop":
            return
        def read():
            require(self.instrument.poll() is None, "instrumentation failed")
            return command(*prefix, "'cd cache/wifi-peer && if test -f result; then cat result; rm result; fi'")
        return json.loads(wait_for(read, "Android " + action, 120 if action == "init" else 40))

    def connected(self):
        peers = self.api("status")["peers"] or []
        return len(peers) == 1 and peers[0]["id"] == self.peer and peers[0]["connected"]

    def pair(self):
        android = self.peer_call()
        desktop = self.api("status")
        require(not android["devices"] and not desktop["peers"], "dirty profiles")
        self.peer = android["id"]
        ticket = self.api("pairing-ticket", {})["ticket"]
        self.peer_call("join", body=dict(ticket=ticket, request_id="resume"))
        remote, = wait_for(lambda: self.api("pending"), "desktop pending")
        local, = wait_for(lambda: self.peer_call()["devices"], "Android pending")
        require(local["id"] == desktop["id"] and remote["id"] == self.peer and
                local["fingerprint"] and local["fingerprint"] == remote["fingerprint"], "pair mismatch")
        path, = remote["paths"]
        binding, = local["bindings"]
        require(path["state"] == binding["state"] == "pending", "unexpected trust")
        self.api("pending/" + self.peer + "/approve", dict(
            fingerprint=remote["fingerprint"], revision=remote["revision"],
            bindings=[dict(id=path["id"], revision=path["revision"])]))
        self.peer_call("approve", body=dict(
            id=local["id"], expected_revision=local["revision"], expected_fingerprint=local["fingerprint"],
            bindings=[dict(id=binding["id"], expected_revision=binding["revision"])]))
        wait_for(self.connected, "approved connection")

    def wifi(self, enabled):
        self.shell("svc", "wifi", "enable" if enabled else "disable")
        runtime = "active" if enabled else "suspended"
        wait_for(lambda: self.peer_call()["runtime"] == runtime, "runtime " + runtime)
        if enabled:
            wait_for(self.connected, "reconnection")
            self.monitor()

    def monitor(self):
        def ready():
            auth = self.peer_call()["auth"]
            require(auth["status"] == "ready", "Shizuku " + auth["status"])
            return auth["monitoring_status"] == "ready"
        wait_for(ready, "Shizuku monitoring")

    def restart_shizuku(self):
        server = self.shell("pidof", "shizuku_server")
        require(server.isdecimal(), "single Shizuku server required")
        self.shell("kill", server)
        try:
            wait_for(lambda: self.peer_call()["auth"]["status"] == "unavailable", "binder death")
        finally:
            self.shell("$(dirname $(pm path moe.shizuku.privileged.api | cut -d: -f2))/lib/arm64/libshizuku.so")
        wait_for(lambda: self.peer_call()["auth"]["status"] == "ready", "binder recovery")
        self.monitor()

    def lifecycle(self):
        self.peer_call("handoff")
        self.activate()
        self.shell("input", "keyevent", "HOME")
        wait_for(lambda: not self.foreground(), "background")
        self.shell("input", "keyevent", "SLEEP")
        try:
            wait_for(lambda: "mWakefulness=Asleep" in self.shell("dumpsys", "power"), "screen off")
            wait_for(lambda: "mIsShowing=true" in self.shell("dumpsys", "window", "policy"), "lock")
        finally:
            self.shell("input", "keyevent", "WAKEUP")
            self.shell("wm", "dismiss-keyguard")
        wait_for(lambda: "mIsShowing=false" in self.shell("dumpsys", "window", "policy"), "unlock")

    def signal_daemon(self, signal):
        self.guest("sh", "-c", f"kill -{signal} $(cat {self.home}/pid)")

    def start(self, cleanup, report):
        self.report = report
        verify_virtual_device("android", self.args.device)
        require("windowtype=headless" in command("adb", "-s", self.args.device, "emu", "avd", "windowtype"),
                "headless emulator required")
        require(self.args.avd == command("adb", "-s", self.args.device, "emu", "avd", "name").splitlines()[0],
                "wrong emulator")
        if "lifecycle" in self.args.cases:
            require(self.shell("locksettings", "get-disabled") == "false", "enable swipe lock on test AVD")
        require("connected to" in self.shell("cmd", "wifi", "status"), "Wi-Fi required")
        require(any(line.endswith("run --no-graphics --no-clipboard " + self.args.vm)
                    for line in command("ps", "-axo", "command=").splitlines()), "isolated Tart clone required")
        builds = {}
        for package in (self.app, self.app + ".test", FIXTURE, "moe.shizuku.privileged.api"):
            apk, = self.shell("pm", "path", package).splitlines()
            builds[package] = self.shell("sha256sum", apk.removeprefix("package:")).split()[0]
        for binary in ("unicd", "MacPaste"):
            builds[binary] = self.guest("shasum", "-a", "256", "/tmp/bin3764/" + binary).split()[0]
        builds["derp"] = sha(Path(self.args.derp).read_bytes())
        print(json.dumps(dict(builds=builds, macOS=self.guest("sw_vers", "-productVersion"),
                              android=self.shell("getprop", "ro.build.version.release"))), file=report, flush=True)
        temp = Path(cleanup.enter_context(tempfile.TemporaryDirectory()))
        ready = temp / "ready"
        address, = [line.split()[1] for line in command("ifconfig", "bridge100").splitlines()
                    if line.strip().startswith("inet ")]
        relay = subprocess.Popen([self.args.derp, "--host-ip", address,
                                  "--ready", ready], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        cleanup.callback(relay.wait, 10)
        cleanup.callback(relay.terminate)
        wait_for(ready.exists, "DERP")
        url = json.loads(ready.read_text())["map_url"]
        self.guest("mkdir", "-m", "700", str(self.home))
        self.guest("sh", "-c", f"cat > {self.home}/config.toml",
                   data=f'[sync]\nderp_map_url="{url}"\n[telemetry]\nenabled=false\n'.encode())
        daemon = subprocess.Popen(["tart", "exec", self.args.vm, "sh", "-c",
                                   f"cd {self.home} && echo $$ > pid && export UNIC_HOME=$PWD UNIC_SOCK=$PWD/unic.sock && exec /tmp/bin3764/unicd"],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        cleanup.callback(daemon.wait, 15)
        cleanup.callback(self.signal_daemon, "TERM")
        wait_for(lambda: self.guest("sh", "-c", f"test -S {self.home}/unic.sock && echo ok || true"), "daemon")
        self.api("desktop/clipboard/enable?auto_lan_review_v1=1", {})
        self.shell("am", "force-stop", self.app)
        self.shell("run-as", self.app, "mkdir", "-p", "cache/wifi-peer")
        self.shell("run-as", self.app, "rm", "-f", "cache/wifi-peer/request", "cache/wifi-peer/result")
        self.instrument = subprocess.Popen([
            "adb", "-s", self.args.device, "shell", "am", "instrument", "-w", "-e", "disposablePeer", "true",
            "-e", "class", "app.uniclipboard.engine.ClipboardPeerTest",
            self.app + ".test/androidx.test.runner.AndroidJUnitRunner"], stdout=subprocess.PIPE)
        cleanup.callback(self.shell, "am", "force-stop", self.app)
        cleanup.callback(self.shell, "svc", "wifi", "enable")
        self.peer_call("init", map=url)
        self.monitor()
        self.pair()


def transfer(lab, to_android, *, handed_off=False):
    data = secrets.token_hex(16).encode()
    before = lab.snapshot()
    count = None if handed_off else lab.peer_call()["history"]
    generation = lab.board("generation")
    if to_android:
        lab.board("copy", data=data)
        wait_for(lambda: len(lab.snapshot()[1]) == len(before[1]) + 1, "Mac capture")
    else:
        lab.copy_android("text", data)
    op, item = wait_for(lambda: lab.completed(before), "delivery")
    if to_android:
        target, = op["targets"]
        require(item["origin"] == "local_system" and target["state"] == "sent" and
                target["receipt_stage"] == "remote_received", "missing receipt")
        lab.paste_android("text", sha(data))
    else:
        require(item["origin"] == "remote_device" and op["receive"]["peer_id"] == lab.peer, "wrong source")
        wait_for(lambda: lab.board("generation") != generation, "missing Mac write")
        lab.board("paste", data=data)
    after = lab.snapshot()
    time.sleep(5)
    verify_snapshot(after, lab.snapshot())
    require(lab.completed(before) == (op, item) and (handed_off or lab.peer_call()["history"] == count + 1)
            and lab.board("generation") == generation + 1, "duplicate or missing change")


def cycles(lab, record):
    for cycle in range(lab.args.cycles):
        before = lab.snapshot()
        count = lab.peer_call()["history"]
        generation = lab.board("generation")
        lab.wifi(False)
        lab.copy_android("text", secrets.token_hex(16).encode())
        if cycle % 2 == 0:
            lab.copy_android("png", b"")
        lab.wifi(True)
        time.sleep(5)
        verify_snapshot(before, lab.snapshot())
        require(lab.peer_call()["history"] == count and lab.board("generation") == generation,
                "offline replay")
        record("offline", cycle)
        for to_android in (cycle % 2 == 1, cycle % 2 == 0):
            transfer(lab, to_android)
            record("to_android" if to_android else "to_mac", cycle)


def catchup(lab):
    lab.wifi(False)
    wait_for(lambda: not lab.api("devices/refresh", {"device_id": lab.peer})["peers"][0]["connected"],
             "desktop disconnected", 45)
    count = lab.peer_call()["history"]
    before = lab.snapshot()
    older = secrets.token_hex(16).encode()
    lab.board("copy", data=older)
    wait_for(lambda: len(lab.snapshot()[1]) == len(before[1]) + 1, "offline desktop copy")
    newer = secrets.token_hex(16).encode()
    lab.copy_android("text", newer)
    lab.wifi(True)
    wait_for(lambda: lab.peer_call()["history"] == count + 1, "catch-up receive")
    lab.peer_call("verifyRemote", sender=lab.api("status")["id"], digest=sha(older))
    time.sleep(5)
    lab.paste_android("text", sha(newer))
    require(len(lab.snapshot()[1]) == len(before[1]) + 1, "paused Android copy leaked")


def drain(lab):
    lab.signal_daemon("STOP")
    try:
        lab.copy_android("text", secrets.token_hex(16).encode())
        wait_for(lambda: lab.peer_call()["sending"], "in-flight send")
        lab.shell("svc", "wifi", "disable")
        wait_for(lambda: "Wifi is disabled" in lab.shell("cmd", "wifi", "status"), "Wi-Fi down")
        time.sleep(1)
        state = lab.peer_call()
        require(state["sending"] and state["runtime"] == "active", "drain window not observed")
    finally:
        lab.signal_daemon("CONT")
    wait_for(lambda: lab.peer_call()["runtime"] == "suspended", "drain suspension", 40)
    lab.wifi(True)
    time.sleep(5)
    transfer(lab, False)


def scenario(lab, record):
    pid = lab.shell("pidof", lab.app + ":sync")
    require(pid.isdecimal(), "sync process")
    for case in lab.args.cases:
        record("start-" + case)
        if case == "cycles":
            cycles(lab, record)
        elif case == "catchup":
            catchup(lab)
        elif case == "drain":
            drain(lab)
        else:
            before = lab.snapshot()
            if case == "shizuku":
                lab.restart_shizuku()
            else:
                lab.lifecycle()
            time.sleep(5)
            verify_snapshot(before, lab.snapshot())
            transfer(lab, False, handed_off=case == "lifecycle")
        require(pid == lab.shell("pidof", lab.app + ":sync"), "sync process restarted")
        record("passed-" + case)


def main():
    parser = argparse.ArgumentParser()
    for name in ("vm", "device", "avd", "derp", "output"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--cycles", type=int, choices=range(1, 11), default=2)
    cases = ["cycles", "catchup", "drain", "shizuku", "lifecycle"]
    parser.add_argument("--cases", nargs="+", choices=cases, default=cases)
    parser.add_argument("--approve-disposable-pair", action="store_true", required=True)
    args = parser.parse_args()
    require("lifecycle" not in args.cases[:-1], "lifecycle hands control to the app and must run last")
    args.home = Path("/tmp/resume-" + secrets.token_hex(5))
    args.package = PACKAGE
    lab = ResumeLab(args)
    with open(args.output, "x") as report:
        def record(stage, cycle=None):
            print(json.dumps(dict(stage=stage, cycle=cycle, timestamp=time.time())), file=report, flush=True)

        def record_failure(error):
            record("FAIL")
            record(str(error) if isinstance(error, Failure) else type(error).__name__)
            for frame in traceback.extract_tb(error.__traceback__):
                record(f"{frame.name}:{frame.lineno}")

        first_error = None
        try:
            print(json.dumps(source_identity() | {"runner": sha(Path(__file__).read_bytes()),
                                                  "cases": args.cases, "cycles": args.cycles}), file=report, flush=True)
            with ExitStack() as cleanup:
                try:
                    lab.start(cleanup, report)
                    record("paired")
                    scenario(lab, record)
                    lab.peer_call("stop")
                    require(b"OK (1 test)" in lab.instrument.communicate(timeout=15)[0], "instrumentation verdict")
                except Exception as error:
                    first_error = error
                    record_failure(error)
                    raise
            record("PASS")
        except Exception as error:
            if error is not first_error:
                if first_error is not None:
                    record("cleanup-error")
                record_failure(error)
            if hasattr(lab, "instrument"):
                for line in lab.instrument.communicate(timeout=10)[0].decode().splitlines():
                    if line.startswith(("at app.uniclipboard.", "at org.json.")):
                        record(line)
            raise SystemExit("FAIL: see private stage report") from None


if __name__ == "__main__":
    main()
