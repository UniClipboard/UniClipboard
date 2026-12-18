"""Verify a desktop_e2e pair and unic_e2e service in a disposable profile.

Run role_pair.py BIN_DIR with DEVLOOP_RESOURCE_OUT set to a private results
directory. The only persistent output is smoke.json. This covers real role
and service processes with test event loops and directory clipboards.
"""

import os
import json
import subprocess
import time
import sys
import tempfile
import hashlib
import platform
import shutil
from pathlib import Path

src = Path(sys.argv[1]).resolve()
out = Path(os.environ["DEVLOOP_RESOURCE_OUT"])
suffix = ".exe" if os.name == "nt" else ""
report = {
    "target": platform.system(),
    "arch": platform.machine(),
    "checks": [],
    "images": {},
    "status": "FAIL",
}


def check(condition, name):
    if not condition:
        raise RuntimeError(name)
    report["checks"].append(name)


def run(root):
    home = root / "profile"
    user = root / "user"
    home.mkdir(mode=0o700)
    user.mkdir(mode=0o700)
    names = ["unic", "unicd", "unic-desktop", "unic-helper"]
    files = {n: src / (n + suffix) for n in names}
    files["receipt"] = src / "unic-desktop.roles"
    for name, path in files.items():
        report["images"][name] = hashlib.sha256(path.read_bytes()).hexdigest()
    check(
        b"desktop_e2e" in files["unic-helper"].read_bytes()
        and b"desktop_e2e" in files["unic-desktop"].read_bytes()
        and b"unic_e2e" in files["unicd"].read_bytes(),
        "fixture build tags",
    )
    env = {
        k: v
        for k, v in os.environ.items()
        if not k.startswith(("UNIC_", "MYGO_", "UC_"))
    }
    env.update(
        HOME=str(user),
        USERPROFILE=str(user),
        APPDATA=str(user / "roaming"),
        LOCALAPPDATA=str(user / "local"),
        XDG_CONFIG_HOME=str(user / "config"),
        XDG_DATA_HOME=str(user / "data"),
        UNIC_HOME=str(home),
        UNIC_SOCK=str(home / "unic.sock"),
        UNIC_DESKTOP_E2E_PROFILE=str(home),
        UNIC_DESKTOP_E2E_PROCESS_FIXTURE="1",
        MYGO_AUTOMATION="",
        UNIC_RENDEZVOUS_URL="http://127.0.0.1:1",
        UNIC_TELEMETRY_ENABLED="false",
        UNIC_DESKTOP_PROFILE_KIND="custom",
    )
    for name in ["roaming", "local", "config", "data"]:
        (user / name).mkdir()
    (home / "e2e-owner").write_bytes(b"desktop-e2e")
    (home / "config.toml").write_text(
        '[desktop]\nmode="normal"\nstart_in_background=true\nlaunch_at_login=false\nquick_panel_shortcut=""\n[telemetry]\nenabled=false\n[sync]\nenabled=false\nautomatic=false\n'
    )

    def command(program, *args, optional=False):
        result = subprocess.run(
            [files[program], *args], env=env, cwd=root, timeout=42, capture_output=True
        )
        if result.returncode and not optional:
            msg = result.stderr.decode(errors="replace").splitlines()
            # Only the isolated fixture's own failure category belongs in receipts.
            known = [
                "invalid desktop role installation",
                "permission denied",
                "desktop role unavailable",
                "profile",
                "socket",
                "desktop role exited",
                "invalid Helper",
                "access is denied",
                "address already in use",
                "GTK",
                "panic",
                "identity mismatch",
                "timeout",
                "cannot find",
                "deadline exceeded",
            ]
            reason = next(
                (q for q in known if q.lower() in " ".join(msg).lower()), "unclassified"
            )
            raise RuntimeError(f"{program} {args} exit {result.returncode} {reason}")
        return result

    def role(name, verb="probe", optional=False):
        got = command(
            "unic-desktop", "--role", name, "--command", verb, optional=optional
        )
        if got.returncode:
            return None
        return json.loads(got.stdout or b"null")

    def owner(name):
        row = role(name)
        image = "unic-helper" if name == "helper" else "unic-desktop"
        check(
            Path(row["binary_path"]) == files[image]
            and row["binary_sha256"] == report["images"][image]
            and row["role"] == name
            and Path(row["profile"]) == home,
            name + " image, hash and profile",
        )
        return row["pid"]

    command("unic", "migrate", "--initialize-empty", "--json")
    (home / "desktop-setup.json").write_bytes(b'{"complete":true}')
    try:
        command("unic-desktop", "--background")
        h = owner("helper")
        state = role("helper", "status")
        check(
            state["ready"] and state["service_pid"] > 0 and state["service_pid"] != h,
            "owned service",
        )
        check(role("gui", optional=True) is None, "no startup GUI")
        command("unic-desktop", "--background")
        check(
            owner("helper") == h
            and role("helper", "status")["service_pid"] == state["service_pid"],
            "single Helper and daemon",
        )
        role("helper", "open-gui")
        check(owner("gui") != h, "separate GUI")
        role("gui", "quit")
        check(owner("helper") == h, "Helper survived view exit")
        command("unic-desktop", "--quick-panel")
        check(owner("quick-panel") != h, "separate panel")
        role("quick-panel", "quit")
        role("helper", "quit")
        end = time.monotonic() + 8
        while time.monotonic() < end and (home / "unic.sock").exists():
            time.sleep(0.1)
        check(
            role("helper", optional=True) is None and not (home / "unic.sock").exists(),
            "shutdown",
        )
    finally:
        for k in ("quick-panel", "gui", "helper"):
            role(k, "quit", True)
    wrong = root / "wrong"
    wrong.mkdir()
    launcher = wrong / files["unic-desktop"].name
    for n in ["unic-desktop", "unic-helper"]:
        shutil.copy2(files[n], wrong)
    (wrong / "unic-desktop.roles").write_bytes(bytes(64))
    got = subprocess.run(
        [launcher, "--role", "helper", "--command", "probe"],
        env=env,
        cwd=root,
        timeout=12,
        capture_output=True,
    )
    check(
        got.returncode != 0 and b"invalid desktop role installation" in got.stderr,
        "reject wrong receipt",
    )


start = time.monotonic()
try:
    with tempfile.TemporaryDirectory(prefix="hs-") as d:
        run(Path(d).resolve())
    report["status"] = "PASS"
except Exception as e:
    report["failure"] = str(e) if isinstance(e, RuntimeError) else type(e).__name__
    raise
finally:
    report["elapsed_s"] = round(time.monotonic() - start, 2)
    (out / "smoke.json").write_text(json.dumps(report, indent=2))
    print(report["status"], report["checks"], report.get("failure"), flush=True)
