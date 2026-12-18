"""Run paired macOS / arm64 Android Engine fixtures on one authorized adb device."""
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time

build = Path(sys.argv[1]).resolve()
mode = sys.argv[2]
if mode not in ("restart", "oneway", "lost", "concurrent", "image", "midbody", "unconfirmed"):
    raise ValueError("unknown fixture mode")
device = subprocess.check_output(["adb", "get-serialno"], text=True).strip()
adb = ["adb", "-s", device]
remote = "/data/local/tmp/lan3319-" + secrets.token_hex(10)
args = ["-test.v", "-test.timeout=5m", "-test.run=TestNearbyEndToEnd"]
# ios is the second fixture role. Only exchange identity checks and barriers.
markers = {"id", "label", "fingerprint", "connected", "closed", "offline",
           "reconnected", "ready-to-drop", "fresh", "text-applied", "complete",
           "verified-mac", "verified-ios", "failed"}
env = dict(UNIC_LAN_E2E="1", UNIC_NEARBY_FAULT=mode,
           UNIC_NEARBY_RESTART=str(int(mode == "restart")),
           UNIC_NEARBY_CONCURRENT=str(int(mode == "concurrent")))


def shell(*args):
    return subprocess.check_output([*adb, "shell", *args], timeout=10)


if shell("getprop", "ro.product.model").decode().strip() != os.environ["UC_ANDROID_MODEL"]:
    raise RuntimeError("unexpected device")


def exchange(root, sent):
    listing = shell("cd", remote, "&&", "ls mac/ios.* ios/ios.* 2>/dev/null || true")
    for case in ("mac", "ios"):
        for marker in markers:
            for side in ("mac", "ios"):
                name = f"{case}/{side}.{marker}"
                if name in sent:
                    continue
                path = root / name
                if side == "mac":
                    if not path.is_file():
                        continue
                    subprocess.run([*adb, "push", "-q", str(path), f"{remote}/{name}.tmp"],
                                   check=True, timeout=10)
                    shell("mv", f"{remote}/{name}.tmp", f"{remote}/{name}")
                else:
                    if name.encode() not in listing.splitlines():
                        continue
                    tmp = path.with_suffix(".tmp")
                    tmp.write_bytes(shell("cat", f"{remote}/{name}"))
                    tmp.replace(path)
                sent.add(name)


def run(root):
    for side in ("mac", "ios"):
        (root / side).mkdir()
        shell("mkdir", remote + "/" + side)
    subprocess.run([*adb, "push", "-q", str(build / "android.test"), remote + "/peer"],
                   check=True, timeout=30)
    shell("chmod", "700", remote + "/peer")
    child = dict(env, TMPDIR=remote, HOME=remote, UNIC_NEARBY_GATE=remote, UNIC_NEARBY_FIXTURE=remote, UNIC_NEARBY_ROLE="ios")
    commands = [
        ([*adb, "shell", "cd", remote, "&&", "env", *[f"{k}={v}" for k,v in child.items()],
          "./peer", *args], None),
        ([str(build / "mac.test"), *args], dict(os.environ, **env, UNIC_NEARBY_ROLE="mac",
                                               UNIC_NEARBY_GATE=str(root), UNIC_NEARBY_FIXTURE=str(root))),
    ]
    procs = []
    try:
        for (cmd, variables), side in zip(commands, ("android", "mac")):
            with (build / f"{mode}-{side}.log").open("xb") as log:
                procs.append(subprocess.Popen(cmd, env=variables, stdout=log, stderr=subprocess.STDOUT))
        sent = set()
        until = time.monotonic() + 310
        while any(p.poll() is None for p in procs):
            if time.monotonic() >= until:
                raise TimeoutError(mode)
            if any(p.poll() not in (0, None) for p in procs):
                break
            exchange(root, sent)
            time.sleep(0.15)
        for p in procs:
            if p.wait(timeout=4):
                raise RuntimeError(mode)
        for side in ("android", "mac"):
            lines = (build / f"{mode}-{side}.log").read_text().splitlines()
            counts = {"fixture_grant": 2, "fixture_commit": 2}
            if mode == "midbody":
                counts.update(fixture_commit=1, fixture_abort_body=1)
            if mode == "lost":
                counts.update(fixture_drop_ack=2, fixture_confirmed=2)
            if mode == "unconfirmed":
                counts.update(fixture_drop_ack=2, fixture_drop_response=2)
            if "PASS" not in lines or any(lines.count(k) != n for k, n in counts.items()):
                raise RuntimeError(f"{mode} {side} evidence incomplete")
    finally:
        for p in procs:
            if p.poll() is None:
                p.terminate()
            p.wait(timeout=10)


os.umask(0o077)
shell("mkdir", "-m", "700", remote)
try:
    with tempfile.TemporaryDirectory() as tmp:
        run(Path(tmp))
finally:
    shell("rm", "-rf", remote)
