#!/usr/bin/env python3
"""Opt-in macOS agent acceptance. Requires permission to register a temporary app."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import plistlib
import re
import shutil
import subprocess as sp
import sys
import tempfile
import time
import uuid


def command(*args, **kwargs):
    return sp.run(args, check=True, text=True, capture_output=True, timeout=50, **kwargs).stdout


def wait_for(check):
    deadline = time.monotonic() + 35
    while time.monotonic() < deadline:
        if check():
            return
        time.sleep(.1)
    raise RuntimeError("condition timed out")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--bin", type=Path, required=True)
    parser.add_argument("--receipt", type=Path, required=True)
    parser.add_argument("--register-disposable-agent", action="store_true", required=True)
    args = parser.parse_args()
    assert sys.platform == "darwin" and os.geteuid() != 0
    root = Path(__file__).resolve().parents[5]
    spec = importlib.util.spec_from_file_location("desktop", root / "tools/package/desktop.py")
    package = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(package)
    identity = os.environ["UNIC_MACOS_SIGNING_IDENTITY"]
    assert re.fullmatch("[a-fA-F0-9]{40}", identity)
    tag = uuid.uuid4().hex[:12]
    app_id = "app.uniclipboard.desktop.lab." + tag
    label = app_id + ".unicd"
    job = f"gui/{os.getuid()}/{label}"
    app = Path.home() / "Applications" / f"UniClipboard Agent Lab {tag}.app"
    contents = app / "Contents"
    bin_dir = contents / "MacOS"
    report = {"status": "failed", "checks": [], "unregistered": False, "lan": "NOT_RUN"}
    args.receipt.parent.mkdir(parents=True, exist_ok=True)
    assert not app.exists() and not args.receipt.exists()
    with tempfile.TemporaryDirectory(prefix="ucl-", dir="/private/tmp") as tmp:
        home = Path(tmp)
        profile = home / "Library/Application Support/unic-development"
        profile.mkdir(mode=0o700, parents=True)
        (profile / "config.toml").write_text("[telemetry]\nenabled=false\n")
        env = dict(os.environ, HOME=tmp, UNIC_RENDEZVOUS_URL="http://127.0.0.1:1")
        for key in ["UNIC_HOME", "UNIC_PROFILE", "UNIC_SOCK", "UNIC_MACOS_SIGNING_IDENTITY"]:
            env.pop(key, None)

        def job_state():
            return sp.run(["launchctl", "print", job], capture_output=True, text=True, timeout=5)

        def service():
            return json.loads(command("curl", "-q", "--silent", "--fail", "--max-time", "3",
                                      "--unix-socket", profile / "unic.sock", "--noproxy", "*",
                                      "http://localhost/v1/service"))

        def stop(instance):
            assert instance["directory"] == str(profile)
            command("curl", "-q", "--silent", "--fail", "--max-time", "5",
                    "--unix-socket", profile / "unic.sock", "--noproxy", "*",
                    "-H", "Content-Type: application/json", "-d", json.dumps({"id": instance["id"]}),
                    "http://localhost/v1/service/stop")
            wait_for(lambda: not (profile / "unic.sock").exists())

        assert job_state().returncode != 0
        owner = bin_dir / "unic-desktop"
        registered = False
        try:
            bin_dir.mkdir(parents=True)
            (contents / "Info.plist").write_bytes(plistlib.dumps({
                "CFBundleIdentifier": app_id, "CFBundleName": "UniClipboard Agent Lab",
                "CFBundleExecutable": "unic-desktop", "CFBundlePackageType": "APPL",
                "LSUIElement": True, "CFBundleVersion": "1", "CFBundleShortVersionString": "1.0",
                "NSLocalNetworkUsageDescription": "Verify the isolated test service.",
            }))
            package.write_macos_agent(contents, app_id)
            path = contents / "Library/LaunchAgents" / (label + ".plist")
            definition = plistlib.loads(path.read_bytes())
            assert definition["MachServices"] == {label: True}
            assert not definition.get("KeepAlive") and not definition.get("RunAtLoad")
            definition["EnvironmentVariables"] = {k: env[k] for k in ("HOME", "UNIC_RENDEZVOUS_URL")}
            definition["StandardErrorPath"] = str(home / "stderr")
            path.write_bytes(plistlib.dumps(definition))
            for source, name in [("unicd", "unicd"), ("owner", "unic-helper"), ("lab", "unic-desktop")]:
                shutil.copy2(args.bin / source, bin_dir / name)
            for image in [bin_dir / "unicd", bin_dir / "unic-helper", app]:
                command("codesign", "--force", "--timestamp=none", "--sign", identity, image)
            command("codesign", "--verify", "--strict", "--deep", app)
            report["binary_sha256"] = {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in bin_dir.iterdir()}
            registered = True
            # Normal startup reaches acquisition first through the helper.
            for image in [bin_dir / "unic-helper", owner]:
                result = sp.run([image, "--acquire", "--detach"], env=env, capture_output=True,
                                text=True, timeout=45)
                if result.returncode:
                    # Raw diagnostics stay in the private local lab.
                    args.receipt.with_suffix(".stderr").write_text(
                        result.stderr + ((home / "stderr").read_text() if (home / "stderr").exists() else ""))
                    raise RuntimeError("activation failed")
                result = json.loads(result.stdout)
                before, after = result["before"], result["after"]
                assert before["mode"] == "desktop" and after["mode"] == "standalone"
                assert all(before[k] == after[k] for k in ("id", "pid", "directory"))
                assert after["directory"] == str(profile) and service()["id"] == after["id"]
                assert command("ps", "-p", str(after["pid"]), "-o", "ppid=").strip() == "1"
                state = job_state()
                assert state.returncode == 0 and f'pid = {after["pid"]}' in state.stdout
                report["checks"].append(image.name + ": launchd PID, same generation after detach")
                stop(after)
                time.sleep(1)
                assert not (profile / "unic.sock").exists()
                assert not re.search(r"(?m)^\s*pid = \d+", job_state().stdout)
                report["checks"].append("no respawn after explicit stop")
            report["status"] = "passed"
        finally:
            try:
                if registered:
                    command(owner, "--unregister-lab", env=env)
                    wait_for(lambda: job_state().returncode != 0)
                report["unregistered"] = True
                if app.exists():
                    shutil.rmtree(app)
            finally:
                args.receipt.write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    main()
