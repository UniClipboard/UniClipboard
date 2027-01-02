"""Replay a direct APK upgrade on a fresh, clipboard-isolated Android 15 emulator."""
import argparse
import hashlib
import json
import re
import secrets
import subprocess
import time
import xml.etree.ElementTree as ET
from pathlib import Path

PACKAGE = "app.uniclipboard.android"
OLD = f"{PACKAGE}/.MainActivity"
NEW = f"{PACKAGE}/app.uniclipboard.engine.HomeActivity"


def require(value, message):
    if not value:
        raise RuntimeError(message)
    return value


def native_crashes(log):
    # DEBUG lines from concurrent tombstones can interleave. Match the reporter
    # PID, then retain only the crashing process identity and symbolication data.
    reports = []
    writers = {}
    for line in log.splitlines():
        row = re.match(r"\s*(\d+\.\d+)\s+(\d+)\s+\d+\s+F\s+DEBUG\s*:\s*(.*)", line)
        if not row:
            continue
        timestamp, writer, message = row.groups()
        if message.startswith(("*** ***", "pid:")):
            writers.pop(writer, None)
        header = re.fullmatch(r"pid: (\d+), tid: (\d+), .*?>>> (\S+) <<<", message.strip())
        if header and header[3] in (PACKAGE, PACKAGE + ":sync", "system_server"):
            crash = {"epoch": timestamp, "process": header[3], "pid": int(header[1]),
                     "tid": int(header[2]), "frames": []}
            writers[writer] = crash
            reports.append(crash)
        crash = writers.get(writer)
        if crash is None:
            continue
        signal = re.match(r"signal (\d+) \(SIG[A-Z0-9]+\), code (-?\d+)", message)
        if signal:
            crash.update(signal=int(signal[1]), code=int(signal[2]))
        frame = re.match(r"#\d+ pc ([0-9a-f]+)\s+(\S+)", message)
        if frame and len(crash["frames"]) < 32:
            module = frame[2].split("/")[-1]
            if not re.fullmatch(r"lib[\w.-]+\.so|base.apk|boot.oat|linker64|services.jar", module):
                module = "other"
            build = re.search(r"BuildId: ([0-9a-fA-F]+)", message)
            crash["frames"].append({"pc": frame[1], "module": module, "buildId": build[1] if build else None})
    return reports


class Emulator:
    def __init__(self, serial):
        require(re.fullmatch(r"emulator-\d+", serial), "Emulator required")
        self.serial = serial

    def adb(self, *args, timeout=30):
        # Never echo activity extras, UI dumps or device identifiers in CI logs.
        result = subprocess.run(["adb", "-s", self.serial, *args], capture_output=True, timeout=timeout, check=False)
        require(result.returncode == 0, f"adb {args[0]} failed")
        return result.stdout.decode("utf-8", "replace").strip()

    def shell(self, *args):
        return self.adb("shell", *args)

    def prepare(self, pages):
        require(self.shell("getprop", "ro.kernel.qemu") == "1", "Emulator required")
        avd = self.adb("emu", "avd", "name").splitlines()[0]
        require(avd in ("unic-upgrade", f"NativeMigration{pages // 1024}"), "Unexpected AVD")
        require(self.shell("getconf", "PAGE_SIZE") == str(pages), "Wrong page size")
        require("package:" + PACKAGE not in self.shell("pm", "list", "packages", PACKAGE).splitlines(),
                "Requires a fresh emulator without a production installation")
        self.shell("wm", "dismiss-keyguard")
        self.shell("wm", "size", "1080x2340")
        self.shell("wm", "density", "440")

    def failure_evidence(self, report):
        # Never persist raw logcat, exit descriptions, paths or UI content.
        try:
            exits = self.adb("shell", "dumpsys", "activity", "exit-info", PACKAGE, timeout=10)
            report["exits"] = []
            for entry in exits.split("ApplicationExitInfo #")[1:]:
                process = re.search(r"\bprocess=(\S+)", entry)
                if process and process[1] in (PACKAGE, PACKAGE + ":sync"):
                    fields = re.findall(r"\b(pid|reason|subreason|status)=(-?\d+)", entry)
                    report["exits"].append({"process": process[1], **{k: int(v) for k, v in fields}})
        except (RuntimeError, OSError, subprocess.TimeoutExpired):
            report["exits"] = None
        try:
            log = self.adb("logcat", "-b", "crash", "-d", "-v", "epoch", "DEBUG:F", "*:S", timeout=10)
            report["nativeCrashes"] = native_crashes(log)
        except (RuntimeError, OSError, subprocess.TimeoutExpired):
            report["nativeCrashes"] = None

    def install(self, apk, replace=False):
        # Reproduce a direct APK download even when apksigner left a v4
        # sidecar nearby. Incremental delivery can SIGBUS in the 16 KiB linker.
        result = self.adb("install", "--no-incremental", *(["-r"] if replace else []), str(apk), timeout=120)
        require("Success" in result, "Package installation failed")
        path = self.shell("pm", "path", PACKAGE).removeprefix("package:")
        require(path.endswith("/base.apk"), "Missing direct installation")
        incremental = "incremental install" in result.lower() or path.startswith("/data/incremental/")
        require(not incremental, "Expected a full APK installation")
        digest = hashlib.sha256(apk.read_bytes()).hexdigest()
        require(self.shell("sha256sum", path).split()[0] == digest, "Installed APK mismatch")
        info = self.shell("dumpsys", "package", PACKAGE)
        uid = self.shell("pm", "list", "packages", "-U", PACKAGE)
        return {
            "sha256": digest,
            "incremental": incremental,
            "versionCode": int(re.search(r"versionCode=(\d+)", info)[1]),
            "firstInstallTime": re.search(r"firstInstallTime=([^\r\n]+)", info)[1],
            "uid": int(re.search(re.escape("package:" + PACKAGE) + r"\s+uid:(\d+)", uid)[1]),
        }

    def start(self, component, *args):
        self.shell("am", "force-stop", PACKAGE)
        require("Status: ok" in self.shell("am", "start", "-W", "-n", component, *args),
                "Cold start failed")

    def wait(self, *labels):
        deadline = time.monotonic() + 40
        surface = "no hierarchy"
        while time.monotonic() < deadline:
            raw = self.adb("exec-out", "uiautomator", "dump", "/dev/tty")
            if "</hierarchy>" in raw:
                root = ET.fromstring(raw[:raw.index("</hierarchy>") + len("</hierarchy>")])
                surface = "other window"
                for node in root.iter("node"):
                    if node.get("package") != PACKAGE:
                        continue
                    surface = "app"
                    if any(node.get(k) in labels for k in ("text", "resource-id", "content-desc")):
                        return node
            time.sleep(0.6)
        raise RuntimeError(f"Expected app UI did not appear (surface={surface})")

    def tap(self, *labels):
        node = self.wait(*labels)
        x, y, right, bottom = map(int, re.findall(r"\d+", node.get("bounds")))
        self.shell("input", "tap", str((x + right) // 2), str((y + bottom) // 2))


def share_marker(device, component, marker):
    device.start(component, "-a", "android.intent.action.SEND", "-t", "text/plain",
                 "--es", "android.intent.extra.TEXT", marker)
    device.wait(marker)


def seed_previous_release(device, report, marker, name):
    report["step"] = "onboarding"
    device.start(OLD)
    # The animated welcome page never idles for UIAutomator. Its Skip button
    # is at the upper right on the fixed English API 35 profile above.
    time.sleep(6)
    device.shell("input", "tap", "975", "205")
    device.tap("Not Now")
    device.wait("history-search-open")
    report["step"] = "write synthetic history"
    share_marker(device, OLD, marker)
    device.start(OLD)
    device.wait(marker)
    report["step"] = "save device name"
    device.tap("main-tab-Preferences")
    device.tap("Sync")
    device.tap("Device name")
    device.tap("device-name-input")
    device.shell("input", "keycombination", "113", "29")
    device.shell("input", "text", name)
    device.wait(name)
    device.tap("setting-save")
    device.wait("settings-back")
    device.wait(name)


def complete_setup(device):
    device.start(NEW)
    device.tap("Skip")
    device.tap("Not now")
    device.tap("Pair later")
    device.tap("Done")
    device.tap("Start using Unic")


def check_upgrade(device, args, report):
    report["step"] = "fresh emulator"
    device.prepare(args.pages)
    report["step"] = "install previous release"
    before = report["before"] = device.install(args.previous)
    require(before["versionCode"] in (272, 273), "Unexpected starting version")
    token = secrets.token_hex(4)
    marker = "upgrade-" + token
    name = "Lab" + token
    # Both old versions get full retention checks on 4 KiB. The old
    # x86_64 Go library cannot start on the 16 KiB Android 15 image.
    report["previousData"] = args.pages == 4096
    if report["previousData"]:
        seed_previous_release(device, report, marker, name)
    report["step"] = "replace without uninstall or data reset"
    after = report["after"] = device.install(args.candidate, replace=True)
    require(after["versionCode"] > before["versionCode"], "Build number must increase")
    for field in ("firstInstallTime", "uid"):
        require(after[field] == before[field], f"Changed {field}")
    if not report["previousData"]:
        report["step"] = "write history by external share before setup"
        share_marker(device, NEW, marker)
    # External sharing must not suppress setup on the first normal launch.
    report["step"] = "complete setup on first normal launch"
    complete_setup(device)
    report["step"] = "read history after setup"
    device.wait(marker)
    if report["previousData"]:
        report["step"] = "read device name"
        device.tap("Settings")
        device.wait(name)
    report["step"] = "check history after restart"
    device.start(NEW)
    device.wait(marker)
    report.update(step="complete", status="passed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("serial")
    parser.add_argument("previous", type=Path)
    parser.add_argument("candidate", type=Path)
    parser.add_argument("receipt", type=Path)
    parser.add_argument("--pages", type=int, choices=(4096, 16384), required=True)
    args = parser.parse_args()
    report = {"status": "failed", "pageSize": args.pages}
    device = Emulator(args.serial)
    with args.receipt.open("x", encoding="utf-8") as out:
        try:
            check_upgrade(device, args, report)
        except Exception:
            if "before" in report:
                device.failure_evidence(report)
                print("Exit reasons:", [entry.get("reason") for entry in (report["exits"] or [])[:6]])
            raise
        finally:
            json.dump(report, out, indent=2)
            print(report["step"], report["status"], flush=True)


if __name__ == "__main__":
    main()
