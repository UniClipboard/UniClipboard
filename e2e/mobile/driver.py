"""Mobile Flow execution, simulator validation and explicit pairing for the Python suites."""

from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import plistlib
import re
import secrets
import socket
import subprocess
import tempfile
import time

REPO = Path(__file__).resolve().parents[2]
CROSS_APP = REPO / "e2e/mobile-to-desktop"
FLOW_RUNNER = REPO / "e2e/mobile/run-flow.mjs"
APP_IDS = {"ios": "app.uniclipboard.UniClipboard.dev", "android": "app.uniclipboard.android.dev"}


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def sha256_tree(path: Path) -> str:
    if path.is_file():
        return sha256_file(path)
    if not path.is_dir():
        raise ValueError("Missing build input")
    h = hashlib.sha256()
    for p in sorted(path.rglob("*")):
        if p.is_file() and not p.is_symlink():
            rel = p.relative_to(path).as_posix().encode("utf-8")
            h.update(rel + b"\0" + sha256_file(p).encode("ascii") + b"\n")
    return h.hexdigest()


def capture(cmd, cwd=None, env=None, timeout=120):
    return subprocess.check_output(
        cmd, cwd=cwd, env=env, text=True, stderr=subprocess.STDOUT, timeout=timeout
    ).strip()


def verify_artifact(platform: str, artifact: Path, *, bundle_id=None, analyzer="apkanalyzer", executable=False):
    expected_id = bundle_id or APP_IDS[platform]
    if platform == "ios":
        if artifact.suffix != ".app" or not artifact.is_dir():
            raise ValueError("Expected a Simulator .app")
        with (artifact / "Info.plist").open("rb") as info:
            plist = plistlib.load(info)
        if not isinstance(plist, dict) or plist.get("CFBundleIdentifier") != expected_id:
            raise ValueError(f"Expected the isolated simulator bundle {expected_id}")
        if executable:
            name = plist.get("CFBundleExecutable")
            if not name or Path(name).name != name or not (artifact / name).is_file():
                raise ValueError("Missing simulator executable")
        if "DTPlatformName" in plist and plist["DTPlatformName"] != "iphonesimulator":
            raise ValueError("Expected an iOS Simulator build")
    else:
        if artifact.suffix != ".apk" or not artifact.is_file():
            raise ValueError("Expected an Android .apk")
        package = capture([
            os.environ.get("APKANALYZER_BIN", analyzer), "manifest", "application-id", str(artifact)
        ])
        if package != expected_id:
            raise ValueError(f"Expected the isolated Android artifact {expected_id}")


def verify_virtual_device(platform: str, device: str, *, require_ready=False):
    # Use the runner's simulator-only policy before any app mutation, including cleanup.
    try:
        result = subprocess.run(
            [
                "node", "--input-type=module", "--eval",
                'import { checkDevice, waitForEmulator } from "./e2e/mobile/device.mjs";'
                'const [, platform, device, mode] = process.argv; checkDevice(platform, device);'
                'if (platform === "android" && mode === "ready") console.log(JSON.stringify(await waitForEmulator(device)));',
                "--", platform, device, "ready" if require_ready else "identity",
            ],
            cwd=REPO, check=True, timeout=70 if require_ready else 50, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        )
    except (OSError, subprocess.SubprocessError):
        raise RuntimeError(f"{platform}: expected an explicitly selected, booted simulator or emulator") from None
    if require_ready and platform == "android":
        health = json.loads(result.stdout)
        if health["state"] != "ready":
            raise RuntimeError(f"Android emulator health check failed ({health['state']})")
        return health


def uninstall_shell(platform: str, device: str, cleanup=None):
    # Before installation the shell may be absent. During teardown we own it.
    key = f"{platform}_app_uninstalled"
    if cleanup is not None:
        cleanup[key] = False
    verify_virtual_device(platform, device)
    terminate_failed = False
    if platform == "ios":
        try:
            # An already stopped shell can return nonzero.
            subprocess.run(["xcrun", "simctl", "terminate", device, APP_IDS[platform]], capture_output=True, timeout=30)
        except (OSError, subprocess.TimeoutExpired):
            terminate_failed = True
            if cleanup is not None:
                cleanup["ios_terminate_failed"] = True
        cmd = ["xcrun", "simctl", "uninstall", device, APP_IDS[platform]]
    else:
        cmd = ["adb", "-s", device, "uninstall", APP_IDS[platform]]
    removed = subprocess.run(cmd, capture_output=True, timeout=60).returncode == 0
    if cleanup is not None:
        cleanup[key] = removed
    if terminate_failed:
        raise RuntimeError("ios: shell termination failed")
    if cleanup is not None and not removed:
        raise RuntimeError(f"{platform}: shell uninstall failed")


def mobile_command(*args, env=None, timeout=30):
    # Never relay child diagnostics or include argv in exceptions and receipts.
    try:
        result = subprocess.run(
            ["node", str(FLOW_RUNNER), *args], cwd=REPO,
            env={**os.environ, **(env or {})},
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=timeout,
        )
    except subprocess.TimeoutExpired:
        raise RuntimeError(f"Mobile E2E runner timed out after {timeout}s") from None
    if result.returncode:
        raise RuntimeError(f"Mobile E2E runner exited {result.returncode}")
    return result.stdout


def mobile_version():
    return mobile_command("--version").decode().strip()


def run_flow(platform: str, device: str, flow: Path, env_vars: dict, out_dir: Path, timeout=450):
    try:
        mobile_command(
            "--platform", platform, "--device", device, "--flow", str(flow.resolve()),
            "--output", str(out_dir.resolve()), env={**env_vars, "APP_ID": APP_IDS[platform]}, timeout=timeout,
        )
    except RuntimeError as error:
        raise RuntimeError(f"{flow.name}: {error}") from None
    receipt = json.loads((out_dir / "receipt.json").read_text(encoding="utf-8"))
    if (
        receipt.get("status") != "PASS"
        or receipt.get("flow") != flow.relative_to(REPO).as_posix()
        or receipt.get("source") != capture(["git", "rev-parse", "HEAD"], cwd=REPO)
        or receipt.get("sha256") != sha256_file(flow)
        or receipt.get("lockSha256") != sha256_file(FLOW_RUNNER.with_name("bun.lock"))
        or receipt.get("platform") != platform
        or receipt.get("deviceSha256") != sha256_bytes(device.encode())
    ):
        raise RuntimeError(f"{flow.name}: missing passing receipt for the requested target")


def pairing_request(read_pending, timeout):
    deadline = time.monotonic() + timeout
    while True:
        requests = read_pending() or []
        if requests:
            if not isinstance(requests, list) or len(requests) != 1 or not isinstance(requests[0], dict):
                raise RuntimeError("Expected one pending pairing request")
            request = requests[0]
            peer = request.get("id")
            fingerprint = request.get("fingerprint")
            if not isinstance(peer, str) or not peer.strip() or not isinstance(fingerprint, str):
                raise RuntimeError("Incomplete desktop pairing request")
            if not request.get("revision") or not request.get("bindings"):
                raise RuntimeError("Missing desktop approval revisions")
            if not re.fullmatch(r"[0-9a-fA-F]{4}(?:\s+[0-9a-fA-F]{4}){7}", fingerprint):
                raise RuntimeError("Invalid desktop pairing fingerprint")
            compact = "".join(fingerprint.split()).upper()
            return request, sha256_bytes(compact.encode("ascii")).encode("ascii")
        if time.monotonic() >= deadline:
            raise RuntimeError("No pending desktop pairing request")
        time.sleep(0.5)


def pair_mobile(platform, device, ticket, out_dir, read_pending, approve_and_wait, timeout=90):
    """Keep the same mobile test alive through verification and authenticated connection."""
    if not isinstance(ticket, str) or not ticket.startswith("unic-pair:"):
        raise RuntimeError("Missing desktop pairing ticket")
    # A private Unix socket carries only digests and control messages. No payload files.
    with ThreadPoolExecutor(max_workers=1) as pool, tempfile.TemporaryDirectory(
        prefix="uc-pair-", dir="/tmp"
    ) as private, socket.socket(socket.AF_UNIX) as listener:
        path = str(Path(private) / "pair.sock")
        listener.bind(path)
        listener.listen(1)
        listener.settimeout(0.25)
        flow = pool.submit(
            run_flow, platform, device, CROSS_APP / "flows/m2d-pair-join.mjs",
            {"TICKET": ticket, "PAIR_SOCKET": path}, out_dir,
        )
        while True:
            if flow.done():
                flow.result()
                raise RuntimeError("Mobile test ended before pairing verification")
            try:
                connection, _ = listener.accept()
                break
            except socket.timeout:
                continue

        with connection, connection.makefile("rb") as messages:
            connection.settimeout(75)
            observed = messages.readline(66)
            if not re.fullmatch(rb"[0-9a-f]{64}\n", observed):
                raise RuntimeError("Missing mobile fingerprint digest")
            try:
                request, digest = pairing_request(read_pending, timeout)
                if not secrets.compare_digest(observed[:-1], digest):
                    raise RuntimeError("Full pairing fingerprints do not match")
                connection.sendall(digest + b"\n")
                if messages.readline(32) != b"confirmed\n":
                    raise RuntimeError("Mobile approval was not confirmed")
                # Do not authorize a replacement request, even for the same peer.
                current, _ = pairing_request(read_pending, 0)
                if any(current[key] != request[key] for key in ("id", "fingerprint", "revision", "bindings")):
                    raise RuntimeError("Desktop pairing request changed before approval")
                result = approve_and_wait(request["id"], request["fingerprint"])
                connection.sendall(b"connected\n")
            except subprocess.SubprocessError:
                # The desktop CLI's argv can include a peer ID and fingerprint.
                raise RuntimeError("Desktop pairing command failed") from None
        flow.result()
        return result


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
