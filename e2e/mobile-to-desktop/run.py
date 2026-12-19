#!/usr/bin/env python3
"""Run the Mobile-to-Desktop simulator and Parallels Windows VM E2E suite."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
import csv
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Thread
import json
import os
from pathlib import Path
import plistlib
import re
import secrets
import shlex
import shutil
import socket
import sqlite3
import struct
import subprocess
import sys
import tempfile
import time
import urllib.request
import zlib

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
FLOW_RUNNER = REPO / "e2e/mobile/run-flow.mjs"
APP_IDS = {"ios": "app.uniclipboard.UniClipboard.dev", "android": "app.uniclipboard.shell"}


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


def verify_artifact(platform: str, artifact: Path):
    if platform == "ios":
        if artifact.suffix != ".app" or not artifact.is_dir():
            raise ValueError("Expected a Simulator .app")
        with (artifact / "Info.plist").open("rb") as info:
            plist = plistlib.load(info)
        if not isinstance(plist, dict) or plist.get("CFBundleIdentifier") != APP_IDS[platform]:
            raise ValueError("Expected the isolated Simulator UI shell")
        if "DTPlatformName" in plist and plist["DTPlatformName"] != "iphonesimulator":
            raise ValueError("Expected an iOS Simulator build")
    else:
        if artifact.suffix != ".apk" or not artifact.is_file():
            raise ValueError("Expected an Android .apk")
        package = capture([
            os.environ.get("APKANALYZER_BIN", "apkanalyzer"), "manifest", "application-id", str(artifact)
        ])
        if package != APP_IDS[platform]:
            raise ValueError("Expected the isolated Android UI shell")


def verify_virtual_device(platform: str, device: str):
    # Use the runner's simulator-only policy before any app mutation, including cleanup.
    try:
        subprocess.run(
            [
                "node", "--input-type=module", "--eval",
                'import { checkDevice } from "./e2e/mobile/device.mjs"; checkDevice(process.argv[1], process.argv[2]);',
                "--", platform, device,
            ],
            cwd=REPO, check=True, timeout=50, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
    except (OSError, subprocess.SubprocessError):
        raise RuntimeError(f"{platform}: expected an explicitly selected, booted simulator or emulator") from None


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


def run_cmd(cmd, cwd=None, env=None, timeout=300, log_path=None):
    proc = subprocess.run(
        cmd,
        cwd=cwd,
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        timeout=timeout,
    )
    if log_path is not None:
        log_path.parent.mkdir(parents=True, exist_ok=True)
        log_path.write_text(proc.stdout or "", encoding="utf-8")
    return proc


def make_deterministic_png(width: int, height: int, seed_byte: int):
    """Generate a deterministic lossless RGBA PNG and return (png_bytes, rgba_bytes, rgba_sha256)."""
    rgba = bytearray()
    raw_rows = bytearray()
    for y in range(height):
        raw_rows.append(0)  # filter type 0 (None)
        for x in range(width):
            r = (x * 7 + seed_byte * 19) & 0xFF
            g = (y * 11 + seed_byte * 31) & 0xFF
            b = ((x ^ y) * 5 + seed_byte * 43) & 0xFF
            a = 255
            rgba.extend((r, g, b, a))
            raw_rows.extend((r, g, b, a))

    def chunk(tag: bytes, data: bytes) -> bytes:
        crc = zlib.crc32(tag + data) & 0xFFFFFFFF
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", crc)

    ihdr = struct.pack(">IIBBBBB", width, height, 8, 6, 0, 0, 0)  # 8-bit RGBA
    idat = zlib.compress(bytes(raw_rows), level=6)
    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", idat) + chunk(b"IEND", b"")
    return png, bytes(rgba), sha256_bytes(bytes(rgba))


def decode_png_rgba(png_bytes: bytes):
    """Minimal stdlib PNG decoder for 8-bit RGB/RGBA non-interlaced PNGs."""
    if not png_bytes.startswith(b"\x89PNG\r\n\x1a\n"):
        raise ValueError("not a PNG signature")
    pos = 8
    width = height = bit_depth = color_type = 0
    idat = bytearray()
    while pos + 8 <= len(png_bytes):
        length, tag = struct.unpack(">I4s", png_bytes[pos : pos + 8])
        pos += 8
        data = png_bytes[pos : pos + length]
        pos += length + 4
        if tag == b"IHDR":
            width, height, bit_depth, color_type, comp, filt, interlace = struct.unpack(">IIBBBBB", data)
            if bit_depth != 8 or comp != 0 or filt != 0 or interlace != 0:
                raise ValueError(f"unsupported PNG IHDR: {bit_depth}/{color_type}/{interlace}")
        elif tag == b"IDAT":
            idat.extend(data)
        elif tag == b"IEND":
            break
    if color_type == 6:
        bpp = 4
    elif color_type == 2:
        bpp = 3
    else:
        raise ValueError(f"unsupported PNG color_type={color_type}")

    raw = zlib.decompress(bytes(idat))
    stride = width * bpp
    recon = bytearray()
    prev = bytes(stride)
    idx = 0
    for _ in range(height):
        ftype = raw[idx]
        idx += 1
        row = bytearray(raw[idx : idx + stride])
        idx += stride
        if ftype == 1:  # Sub
            for i in range(bpp, stride):
                row[i] = (row[i] + row[i - bpp]) & 0xFF
        elif ftype == 2:  # Up
            for i in range(stride):
                row[i] = (row[i] + prev[i]) & 0xFF
        elif ftype == 3:  # Average
            for i in range(stride):
                left = row[i - bpp] if i >= bpp else 0
                row[i] = (row[i] + ((left + prev[i]) >> 1)) & 0xFF
        elif ftype == 4:  # Paeth
            for i in range(stride):
                a = row[i - bpp] if i >= bpp else 0
                b = prev[i]
                c = prev[i - bpp] if i >= bpp else 0
                p = a + b - c
                pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
                pr = a if (pa <= pb and pa <= pc) else (b if pb <= pc else c)
                row[i] = (row[i] + pr) & 0xFF
        elif ftype != 0:
            raise ValueError(f"unsupported PNG filter {ftype}")
        prev = bytes(row)
        if bpp == 4:
            recon.extend(row)
        else:
            for i in range(0, stride, 3):
                recon.extend((row[i], row[i + 1], row[i + 2], 255))
    return width, height, bytes(recon), sha256_bytes(bytes(recon))


def to_mac_unc(host_path: Path) -> str:
    home = Path.home().resolve()
    resolved = host_path.resolve()
    rel = resolved.relative_to(home)
    return r"\\Mac\Home\\" + str(rel).replace("/", "\\")


def snapshot_repo(dest: Path):
    commit = capture(["git", "rev-parse", "--verify", "HEAD^{commit}"], cwd=REPO)
    dest.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryFile() as archive:
        subprocess.run(["git", "archive", commit], cwd=REPO, stdout=archive, check=True)
        archive.seek(0)
        subprocess.run(["tar", "-xf", "-"], stdin=archive, cwd=dest, check=True)
    patch = subprocess.check_output(["git", "diff", "--binary", "--no-ext-diff", commit], cwd=REPO)
    diff_hash = ""
    if patch:
        subprocess.run(["git", "apply", "-"], cwd=dest, input=patch, check=True)
        diff_hash = sha256_bytes(patch)
    # Copy untracked e2e/mobile-to-desktop files if not yet committed.
    src_m2d = REPO / "e2e" / "mobile-to-desktop"
    dst_m2d = dest / "e2e" / "mobile-to-desktop"
    if src_m2d.exists():
        shutil.copytree(src_m2d, dst_m2d, dirs_exist_ok=True)
    return commit, diff_hash


def prl_exec_json(vm: str, guest_script_unc: str, action: str, params: dict, timeout=120):
    cmd = [
        "prlctl",
        "exec",
        vm,
        "--current-user",
        "powershell",
        "-NoProfile",
        "-ExecutionPolicy",
        "Bypass",
        "-File",
        guest_script_unc,
        "-Action",
        action,
    ]
    for k, v in params.items():
        if v is not None and v != "":
            cmd.extend([f"-{k}", str(v)])
    try:
        proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        raise RuntimeError(f"guest {action} timed out after {timeout}s") from None
    if proc.returncode != 0:
        raise RuntimeError(f"guest {action} failed ({proc.returncode})")
    lines = [ln.strip() for ln in proc.stdout.splitlines() if ln.strip()]
    for ln in reversed(lines):
        if ln.startswith("{") and ln.endswith("}"):
            return json.loads(ln)
    raise RuntimeError(f"guest {action} did not emit JSON")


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
            run_flow, platform, device, HERE / "flows/m2d-pair-join.mjs",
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


def extract_recv_items(recv_payload):
    if isinstance(recv_payload, list):
        return recv_payload
    if isinstance(recv_payload, dict):
        for key in ("value", "items", "entries", "records", "received"):
            if isinstance(recv_payload.get(key), list):
                return recv_payload[key]
        if any(k in recv_payload for k in ("history_id", "receipt_id", "id")):
            return [recv_payload]
    return []


def extract_history_items(hist_payload):
    if isinstance(hist_payload, list):
        return hist_payload
    if isinstance(hist_payload, dict):
        for key in ("value", "items", "entries", "records"):
            if isinstance(hist_payload.get(key), list):
                return hist_payload[key]
        if any(k in hist_payload for k in ("history_id", "id")):
            return [hist_payload]
    return []


def collect_remote_ids(payload, sender_peer_id: str):
    """Collect history IDs from recv list and remote history entries from sender_peer_id."""
    if not sender_peer_id:
        raise RuntimeError("Missing paired sender ID")
    found = []
    seen = set()
    for it in extract_recv_items(payload.get("recv")):
        # A transient receipt ID cannot be used with 'history export'.
        hid = it.get("history_id")
        if hid and it.get("peer_id") == sender_peer_id and hid not in seen:
            seen.add(hid)
            found.append(hid)
    for it in extract_history_items(payload.get("history")):
        hid = it.get("id") or it.get("history_id")
        origin = it.get("origin")
        if isinstance(origin, dict):
            origin_kind = (origin.get("kind") or "").lower()
            origin_dev = origin.get("device_id") or ""
        else:
            origin_kind = str(origin or "").lower()
            origin_dev = it.get("device_id") or it.get("peer_id")
        if hid and origin_kind in ("remote_device", "remote") and origin_dev == sender_peer_id and hid not in seen:
            seen.add(hid)
            found.append(hid)
    return found


def extract_history_count(hist_payload):
    if isinstance(hist_payload, dict) and isinstance(hist_payload.get("total"), int):
        return hist_payload["total"]
    return len(extract_history_items(hist_payload))


CLIPBOARD_APP = "app.uniclipboard.e2e.clipboard"


def verify_clipboard_isolation(vm):
    try:
        machines = json.loads(capture(["prlctl", "list", "-i", "-j", vm]))
        sync = capture(["defaults", "read", "com.apple.iphonesimulator", "PasteboardAutomaticSync"])
    except (ValueError, subprocess.SubprocessError):
        raise RuntimeError("cannot verify host clipboard isolation") from None
    if len(machines) != 1 or machines[0]["Miscellaneous Sharing"].get("Shared clipboard mode") != "off":
        raise RuntimeError("disable Parallels clipboard sharing before testing")
    if sync != "0":
        raise RuntimeError("disable Simulator automatic pasteboard sync before testing")


# Pinned first-frame RGBA8 digests for the repository's opaque 64x64 fixtures.
# Do not derive expected pixels from the received or pasted image.
ORIGINALS = REPO / "engine/testdata/original-image-v2"
HEVC_PIXELS = "91890868f5e1eecfa72229ecdc64ed3f3ccf7425173bbee749962aad6f6d67d0"
PAINT_SAMPLES = {
    "jpeg": (REPO / "app/expo/e2e/fixtures/android-clipboard/images/source.jpg",
             "e972a1a0ce49fbb01ef10210f182499eb3eb132e4ca724e85b45f432fd3d26d4"),
    "gif": (ORIGINALS / "animation.gif", "0bcc07de1631aa0395013f35790f719bd754f61e4bb2847a86fdc2365d3d8d63"),
    "webp": (ORIGINALS / "animation.webp", "ec2f568506199cfde2c2c9088c25ee899e5dd56f941d94aa8b4b0900eedb80e9"),
    "heic": (ORIGINALS / "still.heic", HEVC_PIXELS),
    "heif": (ORIGINALS / "still.heif", HEVC_PIXELS),
}


def prepare_paint_image(case_dir: Path, kind: str):
    source = case_dir / f"source.{kind}"
    if kind in PAINT_SAMPLES:
        original, pixels = PAINT_SAMPLES[kind]
        shutil.copyfile(original, source)
        return source, [64, 64], pixels

    # Randomize the pixels, not just metadata. A stale paste must never match.
    width, height = 96 + secrets.randbelow(64), 160 + secrets.randbelow(64)
    png, _, rgba_sha = make_deterministic_png(width, height, secrets.randbelow(256))
    if kind == "png":
        source.write_bytes(png)
        return source, [width, height], rgba_sha
    reference = case_dir / "reference.png"
    reference.write_bytes(png)
    capture(["sips", "-s", "format", "tiff", str(reference), "--out", str(source)])
    return source, [width, height], rgba_sha


def publish_paint_image(device, source, case_dir):
    kind = source.suffix[1:]
    uti = {"gif": "com.compuserve.gif", "webp": "org.webmproject.webp"}.get(kind, f"public.{kind}")
    # Use the existing Swift fixture and its read-back receipt. Keep image
    # bytes out of argv and use a fresh file in its own simulator sandbox.
    container = capture(["xcrun", "simctl", "get_app_container", device, CLIPBOARD_APP, "data"])
    docs = Path(container) / "Documents"
    receipt = docs / "clipboard-image-receipt.json"
    receipt.unlink(missing_ok=True)
    target = docs / source.name
    shutil.copyfile(source, target)
    capture(["xcrun", "simctl", "launch", "--terminate-running-process", device,
             CLIPBOARD_APP, "-clipboardImageFile", str(target), "-clipboardImageType", uti])
    deadline = time.monotonic() + 20
    while not receipt.exists():
        if time.monotonic() >= deadline:
            raise RuntimeError("iOS clipboard fixture did not confirm the write")
        time.sleep(0.2)
    fields = json.loads(receipt.read_text())
    result = {k: fields.get(k) for k in ("requested_type", "source_sha256", "readback_sha256", "change_count")}
    (case_dir / "ios-clipboard.json").write_text(json.dumps(result, indent=2) + "\n")
    if result["requested_type"] != uti or not (
        result["source_sha256"] == result["readback_sha256"] == sha256_file(source)
    ):
        raise RuntimeError("iOS clipboard did not preserve original image bytes")


def paste_in_safari(device, case_dir):
    # Only the browser can supply this result. Never serve a source image.
    route = "/" + secrets.token_hex(16)
    page = (HERE / "paste.html").read_bytes()
    result = case_dir / "safari-pasted.png"

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_GET(self):
            if self.path != route:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/html")
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(page)

        def do_POST(self):
            size = int(self.headers.get("Content-Length", "0"))
            if (self.path != route or self.headers.get("Content-Type") != "image/png"
                    or not 0 < size <= 1 << 20 or result.exists()):
                self.send_error(400)
                return
            data = self.rfile.read(size)
            if len(data) != size:
                self.send_error(400)
                return
            result.write_bytes(data)
            self.send_response(204)
            self.end_headers()

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        url = f"http://127.0.0.1:{server.server_port}{route}"
        thread = Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            run_flow("ios", device, HERE / "flows/windows-to-safari.mjs", {"PASTE_URL": url}, case_dir / "mobile")
        finally:
            server.shutdown()
            thread.join()
    if not result.is_file():
        raise RuntimeError("Safari did not paste an image")
    return decode_png_rgba(result.read_bytes())


def windows_to_safari(args, guest, work_dir, stage, case_dir, row):
    device = args.ios_device
    row["stage"] = "preflight"
    containers = Path.home() / "Library/Developer/CoreSimulator/Devices" / device / "data/Containers"
    databases = list(containers.rglob("unic.db"))
    if len(databases) != 1:
        raise RuntimeError("expected one disposable iOS Engine database")
    database = databases[0]
    source, dims, pixels = prepare_paint_image(case_dir, row["kind"])
    row.update(fixture_bytes=source.stat().st_size, fixture_sha256=sha256_file(source),
               fixture_dims=dims, fixture_rgba_sha256=pixels)
    with closing(sqlite3.connect(database.as_uri() + "?mode=ro", uri=True)) as db:
        baseline = db.execute("SELECT coalesce(max(seq),0) FROM clip_items").fetchone()[0]
        row["stage"] = "windows-copy"
        started = time.monotonic()
        proof = prl_exec_json(args.vm, guest, "copy-image", {
            "WorkDir": work_dir, "StageShare": to_mac_unc(stage), "ImageSource": to_mac_unc(source),
        })
        if (not proof.get("ok") or proof.get("source_sha256") != row["fixture_sha256"]
                or proof.get("binary_sha256") != sha256_file(stage / "windowsimage.exe")):
            raise RuntimeError("Windows clipboard or producer mismatch")
        row["windows"] = proof
        row["stage"] = "ios-history"
        deadline = time.monotonic() + args.delivery_timeout
        while time.monotonic() < deadline:
            rows = db.execute(
                "SELECT i.kind,p.kind,p.mime,p.size,p.inline,p.blob FROM clip_items i "
                "JOIN clip_item_parts p ON p.item_seq=i.seq WHERE i.seq>?", (baseline,)
            ).fetchall()
            if rows:
                break
            time.sleep(0.3)
        if len(rows) != 1:
            raise RuntimeError(f"expected one new iOS history part, found {len(rows)}")
        kind, part, mime, size, inline, blob = rows[0]
        if (kind, part, mime, size) != ("image", "rep", "image/" + row["kind"], row["fixture_bytes"]):
            raise RuntimeError("iOS did not retain the original image representation")
        digest = sha256_bytes(inline) if inline is not None else sha256_file(database.parent / "history" / blob / "data")
        if digest != row["fixture_sha256"]:
            raise RuntimeError("iOS history changed the original bytes")
        row.update(received_mime=mime, exported_sha256=digest, exported_bytes=size)
        row["stage"] = "safari-paste"
        w, h, _, actual = paste_in_safari(device, case_dir)
        if [w, h] != dims or actual != pixels:
            raise RuntimeError("Safari pasted different dimensions or pixels")
        count = db.execute("SELECT count(*) FROM clip_items WHERE seq>?", (baseline,)).fetchone()[0]
        if count != 1:
            raise RuntimeError("pasting changed the mobile history count")
        row.update(safari_rgba_sha256=actual, safari_dims=[w, h], history_delta=count,
                   observed_e2e_ms=int((time.monotonic() - started) * 1000), stage="complete", status="passed")


def write_checksums(out_dir):
    sums = []
    for p in sorted(out_dir.rglob("*")):
        if p.is_file() and p.name != "SHA256SUMS":
            rel = p.relative_to(out_dir).as_posix()
            sums.append(f"{sha256_file(p)}  {rel}")
    (out_dir / "SHA256SUMS").write_text("\n".join(sums) + "\n", encoding="utf-8")

def main():
    if sys.argv[1:2] == ["lan-paste"]:
        import lan_paste
        sys.exit(lan_paste.run(sys.argv[2:], make_deterministic_png, write_checksums))

    ap = argparse.ArgumentParser(description="Mobile-to-Desktop simulator and Parallels Windows VM E2E")
    ap.add_argument("--vm", required=True, help="Parallels Windows 11 ARM64 VM UUID or name")
    ap.add_argument("--host-ip", required=True, help="macOS host bridge IPv4 reachable by VM and simulators")
    ap.add_argument("--guest-ip", required=True, help="Windows VM IPv4 on the same bridge")
    ap.add_argument("--ios-device", default="", help="Booted disposable iOS Simulator UUID")
    ap.add_argument("--android-device", default="", help="Running disposable Android Emulator serial (e.g. emulator-5554)")
    ap.add_argument("--ios-app", default="", help="Path to Release iOS Simulator .app bundle")
    ap.add_argument("--android-app", default="", help="Path to Release Android .apk")
    ap.add_argument("--pairs", default="ios,android", help="Comma-separated pairs to run: ios,android")
    ap.add_argument("--output", required=True, help="New output directory for receipts and screenshots")
    ap.add_argument("--pairing-timeout", type=int, default=60)
    ap.add_argument("--delivery-timeout", type=int, default=45)
    ap.add_argument("--dup-window", type=int, default=5)
    ap.add_argument("--paint-ios-fixture", type=Path, metavar="ClipboardFixture.app",
                    help="Validate native iOS image delivery by pasting in Windows Paint")
    ap.add_argument("--safari-formats", nargs="+", choices=["tiff", "png", *PAINT_SAMPLES],
                    help="Copy registered images on Windows and paste into Safari on a disposable Simulator")
    ap.add_argument("--paint-formats", nargs="+", choices=["tiff", "png", *PAINT_SAMPLES],
                    help="Ordered Paint cases in a single pairing session (default: tiff)")
    ap.add_argument("--keep-private", action="store_true")
    args = ap.parse_args()

    selected_pairs = [p.strip() for p in args.pairs.split(",")]
    fixture = args.paint_ios_fixture
    if args.paint_formats and not fixture:
        ap.error("--paint-formats requires --paint-ios-fixture")
    if args.safari_formats and (selected_pairs != ["ios"] or fixture):
        ap.error("--safari-formats requires only --pairs ios and no Paint fixture")
    formats = args.safari_formats or args.paint_formats or ["tiff"]
    if len(formats) != len(set(formats)):
        ap.error("duplicate image format")
    if fixture:
        if selected_pairs != ["ios"]:
            ap.error("--paint-ios-fixture requires --pairs ios")
        if not (fixture / "Info.plist").is_file() or not (fixture / "ClipboardFixture").is_file():
            ap.error("missing iOS clipboard fixture bundle")
        if plistlib.loads((fixture / "Info.plist").read_bytes()).get("CFBundleIdentifier") != CLIPBOARD_APP:
            ap.error("unexpected iOS clipboard fixture bundle ID")
    if any(p not in ("ios", "android") for p in selected_pairs):
        ap.error("--pairs requires a nonempty list of ios or android without empty entries")
    if len(set(selected_pairs)) != len(selected_pairs):
        ap.error("each pair must be requested once per output directory")
    if min(args.pairing_timeout, args.delivery_timeout, args.dup_window) <= 0:
        ap.error("pairing, delivery and duplicate observation intervals must be positive")
    devices = {"ios": args.ios_device, "android": args.android_device}
    if "ios" in selected_pairs and not re.fullmatch(r"[a-fA-F0-9]{8}(?:-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}", args.ios_device):
        ap.error("--ios-device requires an explicit iOS Simulator UUID")
    if "android" in selected_pairs and not re.fullmatch(r"emulator-[0-9]+", args.android_device):
        ap.error("--android-device requires an explicit emulator serial")

    out_dir = Path(args.output).resolve()
    if out_dir.exists():
        sys.exit(f"error: output directory already exists: {out_dir}")
    artifacts = {}
    artifact_hashes = {}
    for pair in selected_pairs:
        path = args.ios_app if pair == "ios" else args.android_app
        if not path:
            ap.error(f"--{pair}-app is required for the {pair} pair")
        try:
            artifacts[pair] = Path(path).resolve(strict=True)
            verify_artifact(pair, artifacts[pair])
            artifact_hashes[pair] = sha256_tree(artifacts[pair])
        except (OSError, ValueError, plistlib.InvalidFileException, subprocess.SubprocessError):
            ap.error(f"--{pair}-app must be a readable {APP_IDS[pair]} build with a verified application ID")
    for pair in selected_pairs:
        try:
            verify_virtual_device(pair, devices[pair])
        except RuntimeError as exc:
            ap.error(str(exc))
    out_dir.mkdir(parents=True, exist_ok=False)

    run_id = f"m2d-{time.strftime('%Y%m%d-%H%M%S')}-{secrets.token_hex(4)}"
    # Place private staging under $HOME/.cache/unic-m2d/<run_id> so \\Mac\Home reaches it.
    private_root = Path.home() / ".cache" / "unic-m2d" / run_id
    private_root.mkdir(parents=True, exist_ok=False)
    stage_dir = private_root / "stage"
    stage_dir.mkdir(parents=True, exist_ok=True)
    snap_dir = private_root / "snapshot"

    manifest = {
        "kind": "mobile-to-desktop-simulator-vm-e2e",
        "label": "native simulator and VM acceptance",
        "run_id": run_id,
        "build_mode": "production",
        "deadlines": {
            "pairing_seconds": args.pairing_timeout,
            "delivery_seconds": args.delivery_timeout,
            "duplicate_window_seconds": args.dup_window,
        },
        "pairs": selected_pairs,
        "status": "failed",
        "preflight": {
            pair: {"app_id": APP_IDS[pair], "device_sha256": sha256_bytes(devices[pair].encode())}
            for pair in selected_pairs
        },
        "cases": [],
        "cleanup": {},
    }

    fixture_installed = False
    installed_shell = ""
    derp_proc = None
    guest_work_dir = f"C:\\Users\\Public\\unic-{run_id}"
    guest_script_host = stage_dir / "desktop_guest.ps1"
    shutil.copy2(HERE / "desktop_guest.ps1", guest_script_host)
    guest_script_unc = to_mac_unc(guest_script_host)
    active_profile_dir = ""

    try:
        if fixture or args.safari_formats:
            verify_clipboard_isolation(args.vm)
            manifest["preflight"]["clipboard_sharing_disabled"] = True
        if fixture:
            baseline = prl_exec_json(args.vm, guest_script_unc, "paint-baseline", {})
            if not baseline.get("ok"):
                raise RuntimeError("Paint requires an idle interactive Windows 11 desktop")
        # 1. Snapshot source and build unmodified production Windows ARM64 binaries + local DERP server.
        commit, diff_hash = snapshot_repo(snap_dir)
        manifest["source"] = {
            "commit": commit,
            "tracked_diff_sha256": diff_hash,
            "go": capture(["go", "version"]),
            "e2e": mobile_version(),
        }

        build_log = private_root / "build.log"
        win_env = dict(os.environ, GOOS="windows", GOARCH="arm64", CGO_ENABLED="0", GOWORK="off")
        binaries = [
            ("unic-desktop.exe", "./app/desktop/cmd/unic-desktop"),
            ("unicd.exe", "./app/service/cmd/unicd"),
            ("unic.exe", "./app/service/cmd/unic"),
        ]
        if args.safari_formats:
            binaries.append(("windowsimage.exe", "./e2e/windowsimage"))
        for out_name, pkg in binaries:
            proc = run_cmd(
                ["go", "build", "-trimpath", "-buildvcs=false", "-o", str(stage_dir / out_name), pkg],
                cwd=snap_dir,
                env=win_env,
                timeout=300,
                log_path=build_log,
            )
            if proc.returncode != 0:
                raise RuntimeError(f"build {out_name} failed; see {build_log}")

        derp_bin = private_root / "local-derp"
        proc = run_cmd(
            ["go", "build", "-trimpath", "-buildvcs=false", "-o", str(derp_bin), "./e2e/mobile-to-desktop/derp"],
            cwd=snap_dir,
            env=dict(os.environ, GOWORK="off"),
            timeout=180,
            log_path=private_root / "derp-build.log",
        )
        if proc.returncode != 0:
            raise RuntimeError("build local-derp failed")

        manifest["artifacts"] = {
            "unic_desktop_exe_sha256": sha256_file(stage_dir / "unic-desktop.exe"),
            "unicd_exe_sha256": sha256_file(stage_dir / "unicd.exe"),
            "unic_exe_sha256": sha256_file(stage_dir / "unic.exe"),
            "ios_app_sha256": artifact_hashes.get("ios", ""),
            "android_app_sha256": artifact_hashes.get("android", ""),
        }

        # 2. Start controller-owned local DERP server on host bridge IP.
        derp_ready_path = private_root / "derp-ready.json"
        derp_log = (private_root / "local-derp.log").open("w", encoding="utf-8")
        derp_proc = subprocess.Popen(
            [str(derp_bin), "--host-ip", args.host_ip, "--ready", str(derp_ready_path)],
            stdout=derp_log,
            stderr=subprocess.STDOUT,
        )
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline and not derp_ready_path.exists():
            time.sleep(0.2)
        if not derp_ready_path.exists():
            raise RuntimeError("local DERP server did not become ready")
        derp_info = json.loads(derp_ready_path.read_text(encoding="utf-8"))
        with urllib.request.urlopen(derp_info["health_url"], timeout=5) as resp:
            if resp.status != 200:
                raise RuntimeError(f"local DERP health check returned {resp.status}")
        manifest["preflight"]["local_derp"] = {
            "derp_port": derp_info["derp_port"],
            "map_port": derp_info["map_port"],
            "healthy": True,
        }

        # 3. Stage production Windows binaries into VM private directory and run VM preflight.
        stage_res = prl_exec_json(
            args.vm,
            guest_script_unc,
            "stage",
            {"WorkDir": guest_work_dir, "StageShare": to_mac_unc(stage_dir)},
        )
        pre_res = prl_exec_json(
            args.vm,
            guest_script_unc,
            "preflight",
            {"WorkDir": guest_work_dir, "DerpMapUrl": derp_info["map_url"]},
        )
        if not pre_res.get("ok"):
            raise RuntimeError(f"Windows VM preflight failed: {pre_res}")
        for bin_name, key in (
            ("unic-desktop.exe", "unic_desktop_exe_sha256"),
            ("unicd.exe", "unicd_exe_sha256"),
            ("unic.exe", "unic_exe_sha256"),
        ):
            if stage_res["hashes"].get(bin_name) != manifest["artifacts"][key]:
                raise RuntimeError(f"deployed binary hash mismatch for {bin_name}")
        manifest["preflight"]["windows_vm"] = {
            "arch": pre_res["arch"],
            "os_version": pre_res["os_version"],
            "session_id": pre_res["session_id"],
            "derp_reachable": pre_res["derp_reachable"],
            "binary_hashes_verified": True,
        }

        # 4. Run each selected pair sequentially with a fresh Desktop profile.
        for pair in selected_pairs:
            pair_out = out_dir / ("windows-to-ios" if args.safari_formats else f"{pair}-to-windows")
            pair_out.mkdir(parents=True, exist_ok=True)
            active_profile_dir = f"{guest_work_dir}\\profile-{pair}"
            desktop_name = f"Win11-{pair.upper()}-{run_id[-6:]}"

            start_res = prl_exec_json(
                args.vm,
                guest_script_unc,
                "start",
                {
                    "WorkDir": guest_work_dir,
                    "ProfileDir": active_profile_dir,
                    "DerpMapUrl": derp_info["map_url"],
                    "DeviceName": desktop_name,
                    "AutoSend": "true" if args.safari_formats else "false",
                    "TimeoutSec": args.pairing_timeout,
                },
                timeout=args.pairing_timeout + 30,
            )
            desktop_status = start_res["status"]
            desktop_id = desktop_status.get("id") or desktop_status.get("device_id") or ""
            if not isinstance(desktop_id, str) or not desktop_id.strip():
                raise RuntimeError(f"{pair}: Desktop status did not report device id")
            ticket = start_res["ticket"]

            # Install and launch mobile app with local DERP override.
            device_id = devices[pair]
            artifact = artifacts[pair]
            verify_artifact(pair, artifact)
            if sha256_tree(artifact) != manifest["artifacts"][f"{pair}_app_sha256"]:
                raise RuntimeError(f"{pair}: mobile build changed after preflight")
            uninstall_shell(pair, device_id)
            if pair == "ios":
                subprocess.run(["xcrun", "simctl", "install", device_id, str(artifact)], check=True)
                installed_shell = pair
                sim_env = dict(
                    os.environ,
                    SIMCTL_CHILD_UNIC_TAILCAT_DERP_MAP_URL=derp_info["map_url"],
                    SIMCTL_CHILD_UNIC_UPDATE_BASE_URL="http://127.0.0.1:1",
                )
                launch = ["xcrun", "simctl", "launch", device_id, APP_IDS[pair]]
            else:
                subprocess.run(["adb", "-s", device_id, "install", str(artifact)], check=True)
                installed_shell = pair
                sim_env = None
                launch = [
                    "adb", "-s", device_id, "shell", "am", "start", "-W", "-n", f"{APP_IDS[pair]}/.MainActivity",
                    "--es", "UNIC_TAILCAT_DERP_MAP_URL", derp_info["map_url"],
                    "--es", "UNIC_UPDATE_BASE_URL", "http://127.0.0.1:1",
                ]

            def launch_shell():
                if subprocess.run(launch, env=sim_env, capture_output=True).returncode:
                    raise RuntimeError(f"{pair}: failed to launch the isolated shell")

            if fixture:
                capture(["xcrun", "simctl", "install", device_id, str(fixture.resolve())])
                fixture_installed = True
                manifest["artifacts"]["ios_fixture_sha256"] = sha256_tree(fixture)
                # pbpaste also returns empty for a PNG. Observe a text-to-empty
                # transition before launching the shell or iOS may prompt during setup.
                capture([
                    "node", "--input-type=module", "--eval",
                    'import { seedIOSClipboard } from "./app/expo/e2e/flows/ios-clipboard-fixture.mjs";'
                    'await seedIOSClipboard(process.argv[1], "clipboard-fixture-permission");'
                    'await seedIOSClipboard(process.argv[1], "clipboard-fixture-clear");',
                    "--", device_id,
                ], cwd=REPO)
                manifest["preflight"]["ios_clipboard_cleared"] = True
            launch_shell()
            run_flow(pair, device_id, HERE / "flows/m2d-setup.mjs", {}, pair_out / "setup")
            if fixture:
                run_flow(pair, device_id, REPO / "app/expo/e2e/flows/live-paste-access.mjs",
                         {}, pair_out / "paste-access")
            # The setup CLI closes its app session. Restore the launch overrides for pairing.
            launch_shell()
            guest_params = {
                "WorkDir": guest_work_dir, "ProfileDir": active_profile_dir, "DerpMapUrl": derp_info["map_url"],
            }

            def read_pending():
                response = prl_exec_json(args.vm, guest_script_unc, "pending", guest_params, timeout=15)
                return response["devices"].get("pending")

            def approve_and_wait(peer_id, fingerprint):
                result = prl_exec_json(
                    args.vm, guest_script_unc, "approve",
                    {**guest_params, "PeerId": peer_id, "Fingerprint": fingerprint, "TimeoutSec": args.pairing_timeout},
                    timeout=args.pairing_timeout + 20,
                )
                if not result.get("ok") or (result.get("peer") or {}).get("id") != peer_id:
                    raise RuntimeError(f"{pair}: peer session did not connect after mutual approval")
                return result["peer"]

            approved_peer = pair_mobile(
                pair, device_id, ticket, pair_out / "pair-join", read_pending, approve_and_wait, args.pairing_timeout,
            )
            mobile_peer_id = approved_peer["id"]
            launch_shell()

            for case_kind in (formats if fixture or args.safari_formats else ("text", "png")):
                case_id = f"{pair}-{case_kind}"
                case_dir = pair_out / case_kind
                case_dir.mkdir(parents=True, exist_ok=True)
                row = {
                    "case_id": case_id,
                    "pair": pair,
                    "kind": case_kind,
                    "status": "failed",
                    "route": approved_peer.get("connection_path", "unknown"),
                }
                try:
                    if args.safari_formats:
                        row.update(case_id=f"windows-ios-{case_kind}", pair="windows-to-ios")
                        # Safari took the foreground in the preceding case.
                        # iOS can suspend the receiver while the browser is active.
                        launch_shell()
                        windows_to_safari(args, guest_script_unc, guest_work_dir, stage_dir, case_dir, row)
                        manifest["cases"].append(row)
                        continue
                    before = prl_exec_json(
                        args.vm,
                        guest_script_unc,
                        "recv-list",
                        {"WorkDir": guest_work_dir, "ProfileDir": active_profile_dir, "DerpMapUrl": derp_info["map_url"]},
                    )
                    before_ids = set(collect_remote_ids(before, mobile_peer_id))
                    before_hist_count = extract_history_count(before.get("history"))

                    expected_text = ""
                    expected_bytes_sha = ""
                    expected_rgba_sha = ""
                    expected_dims = None

                    if fixture:
                        row["stage"] = "ios-clipboard"
                        source, expected_dims, expected_rgba_sha = prepare_paint_image(case_dir, case_kind)
                        expected_bytes_sha = sha256_file(source)
                        row.update(fixture_bytes=source.stat().st_size, fixture_sha256=expected_bytes_sha,
                                   fixture_dims=expected_dims, fixture_rgba_sha256=expected_rgba_sha)
                        verify_clipboard_isolation(args.vm)
                        publish_paint_image(device_id, source, case_dir)
                        launch_shell()
                        row["stage"] = "windows-baseline"
                        baseline = prl_exec_json(args.vm, guest_script_unc, "paint-baseline", {})
                        if not baseline.get("ok"):
                            raise RuntimeError("Paint requires an idle interactive Windows 11 desktop")
                        row["sequence_before"] = baseline["sequence"]
                        row["stage"] = "ios-send"
                        t0 = time.monotonic()
                        run_flow(pair, device_id, HERE / "flows/m2d-send-image-ios.mjs",
                                 {"TARGET_DEVICE_ID": desktop_id}, case_dir / "mobile")
                        row["stage"] = "delivery"
                    elif case_kind == "text":
                        token = f"UNIC-M2D-{pair.upper()}-{secrets.token_hex(6)}"
                        text_payload = f"Hello from {pair} {token} 中文校验"
                        raw_bytes = text_payload.encode("utf-8")
                        expected_text = token
                        expected_bytes_sha = sha256_bytes(raw_bytes)
                        row["fixture_bytes"] = len(raw_bytes)
                        row["fixture_sha256"] = expected_bytes_sha
                        t0 = time.monotonic()
                        if pair == "ios":
                            subprocess.run(
                                ["xcrun", "simctl", "pbcopy", args.ios_device],
                                input=raw_bytes,
                                check=True,
                            )
                            run_flow(
                                pair,
                                device_id,
                                HERE / "flows/m2d-send-text-ios.mjs",
                                {"TEXT_TOKEN": token, "TARGET_DEVICE_ID": desktop_id},
                                case_dir / "mobile",
                            )
                        else:
                            shell_cmd = (
                                f"am start -W -a android.intent.action.SEND -t text/plain "
                                f"--es android.intent.extra.TEXT {shlex.quote(text_payload)} "
                                f"-n {APP_IDS[pair]}/.MainActivity"
                            )
                            share = subprocess.run(
                                ["adb", "-s", args.android_device, "shell", shell_cmd],
                                capture_output=True,
                            )
                            if share.returncode:
                                raise RuntimeError(f"Android text share exited {share.returncode}")
                            run_flow(
                                pair,
                                device_id,
                                HERE / "flows/m2d-send-android.mjs",
                                {"TARGET_DEVICE_ID": desktop_id, "SCREENSHOT_NAME": "android-send-text"},
                                case_dir / "mobile",
                            )
                    else:
                        seed = 17 if pair == "ios" else 53
                        png_bytes, _, rgba_sha = make_deterministic_png(64, 64, seed)
                        expected_bytes_sha = sha256_bytes(png_bytes)
                        expected_rgba_sha = rgba_sha
                        expected_dims = [64, 64]
                        fixture_png = private_root / f"{case_id}.png"
                        fixture_png.write_bytes(png_bytes)
                        row["fixture_bytes"] = len(png_bytes)
                        row["fixture_sha256"] = expected_bytes_sha
                        row["fixture_rgba_sha256"] = expected_rgba_sha
                        row["fixture_dims"] = expected_dims
                        t0 = time.monotonic()
                        if pair == "ios":
                            subprocess.run(["xcrun", "simctl", "addmedia", args.ios_device, str(fixture_png)], check=True)
                            run_flow(
                                pair,
                                device_id,
                                HERE / "flows/m2d-import-png-ios.mjs",
                                {},
                                case_dir / "mobile-import",
                            )
                            time.sleep(2.5)
                            before = prl_exec_json(
                                args.vm,
                                guest_script_unc,
                                "recv-list",
                                {"WorkDir": guest_work_dir, "ProfileDir": active_profile_dir, "DerpMapUrl": derp_info["map_url"]},
                            )
                            before_ids = set(collect_remote_ids(before, mobile_peer_id))
                            before_hist_count = extract_history_count(before.get("history"))
                            t0 = time.monotonic()
                            run_flow(
                                pair,
                                device_id,
                                HERE / "flows/m2d-send-png-ios.mjs",
                                {"TARGET_DEVICE_ID": desktop_id},
                                case_dir / "mobile",
                            )
                        else:
                            file_name = f"unic-{run_id}-{case_id}.png"
                            remote_png = f"/sdcard/Download/{file_name}"
                            media_uri = "content://media/external/images/media"
                            subprocess.run(["adb", "-s", args.android_device, "push", str(fixture_png), remote_png], check=True)
                            try:
                                subprocess.run(
                                    [
                                        "adb",
                                        "-s",
                                        args.android_device,
                                        "shell",
                                        "am",
                                        "broadcast",
                                        "-a",
                                        "android.intent.action.MEDIA_SCANNER_SCAN_FILE",
                                        "-d",
                                        f"file://{remote_png}",
                                    ],
                                    check=True,
                                )
                                image_id = ""
                                for _ in range(10):
                                    rows = capture(
                                        [
                                            "adb",
                                            "-s",
                                            args.android_device,
                                            "shell",
                                            "content",
                                            "query",
                                            "--uri",
                                            media_uri,
                                            "--projection",
                                            "_id:_display_name",
                                        ]
                                    )
                                    for ln in rows.splitlines():
                                        if ln.strip().endswith(f"_display_name={file_name}"):
                                            m = re.search(r"_id=(\d+),", ln)
                                            if m:
                                                image_id = m.group(1)
                                                break
                                    if image_id:
                                        break
                                    time.sleep(0.5)
                                if not image_id:
                                    raise RuntimeError("Android Emulator could not index PNG fixture in MediaStore")
                                content_uri = f"{media_uri}/{image_id}"
                                t0 = time.monotonic()
                                subprocess.run(
                                    [
                                        "adb",
                                        "-s",
                                        args.android_device,
                                        "shell",
                                        "am",
                                        "start",
                                        "-W",
                                        "-a",
                                        "android.intent.action.SEND",
                                        "-t",
                                        "image/png",
                                        "--grant-read-uri-permission",
                                        "-d",
                                        content_uri,
                                        "--eu",
                                        "android.intent.extra.STREAM",
                                        content_uri,
                                        "-n",
                                        f"{APP_IDS[pair]}/.MainActivity",
                                    ],
                                    check=True,
                                )
                                run_flow(
                                    pair,
                                    device_id,
                                    HERE / "flows/m2d-send-android.mjs",
                                    {"TARGET_DEVICE_ID": desktop_id, "SCREENSHOT_NAME": "android-send-png"},
                                    case_dir / "mobile",
                                )
                            finally:
                                subprocess.run(["adb", "-s", args.android_device, "shell", "rm", "-f", remote_png], check=False)

                    # Poll Windows receiver for exactly one new remote entry from the paired sender.
                    recv_deadline = time.monotonic() + args.delivery_timeout
                    new_ids = []
                    while time.monotonic() < recv_deadline:
                        cur = prl_exec_json(
                            args.vm,
                            guest_script_unc,
                            "recv-list",
                            {"WorkDir": guest_work_dir, "ProfileDir": active_profile_dir, "DerpMapUrl": derp_info["map_url"]},
                        )
                        cur_ids = collect_remote_ids(cur, mobile_peer_id)
                        new_ids = [hid for hid in cur_ids if hid not in before_ids]
                        if new_ids:
                            break
                        time.sleep(0.5)
                    if len(new_ids) != 1:
                        (case_dir / "recv-debug.json").write_text(
                            json.dumps({"before_count": len(before_ids), "new_count": len(new_ids)}) + "\n",
                            encoding="utf-8",
                        )
                        raise RuntimeError(f"expected 1 new received entry, observed {len(new_ids)}")

                    hist_id = new_ids[0]
                    export_host_dir = private_root / "exports" / case_id
                    export_host_dir.mkdir(parents=True, exist_ok=True)
                    desktop_png_host = case_dir / "desktop-window.png"
                    exp_res = prl_exec_json(
                        args.vm,
                        guest_script_unc,
                        "export-and-ui",
                        {
                            "WorkDir": guest_work_dir,
                            "ProfileDir": active_profile_dir,
                            "DerpMapUrl": derp_info["map_url"],
                            "HistoryId": hist_id,
                            "ExpectedText": expected_text,
                            "ExportOutDir": to_mac_unc(export_host_dir),
                            "ScreenshotOut": to_mac_unc(desktop_png_host),
                        },
                    )
                    elapsed_ms = int((time.monotonic() - t0) * 1000)
                    row["observed_e2e_ms"] = elapsed_ms
                    row["history_id"] = hist_id
                    row["ui"] = {
                        key: value for key, value in exp_res.get("ui", {}).items()
                        if key in ("window_found", "uia_text_count", "uia_matched_expected", "screenshot_saved")
                    }

                    exported_files = sorted(p for p in export_host_dir.rglob("*") if p.is_file())
                    if not exp_res.get("ok") or len(exported_files) != 1:
                        raise RuntimeError("expected exactly one exported fixture")
                    exp_bytes = exported_files[0].read_bytes()
                    exp_sha = sha256_bytes(exp_bytes)
                    row["exported_bytes"] = len(exp_bytes)
                    row["exported_sha256"] = exp_sha

                    if case_kind == "text":
                        if exp_sha != expected_bytes_sha:
                            raise RuntimeError(f"text SHA-256 mismatch: got {exp_sha}, want {expected_bytes_sha}")
                    elif fixture:
                        row["stage"] = "original"
                        if exp_sha != expected_bytes_sha:
                            raise RuntimeError("Windows history did not preserve original image bytes")
                        row["stage"] = "paint"
                        painted = case_dir / "paint-saved.png"
                        paint = prl_exec_json(args.vm, guest_script_unc, "paint-paste", {
                            "WorkDir": guest_work_dir, "BeforeSequence": row["sequence_before"],
                            "CanvasWidth": expected_dims[0], "CanvasHeight": expected_dims[1],
                            "PaintOut": to_mac_unc(painted), "TimeoutSec": args.delivery_timeout,
                        }, timeout=args.delivery_timeout + 60)
                        row["paint"] = paint
                        if not paint.get("ok"):
                            raise RuntimeError("Paint failed at " + paint.get("stage", "unknown"))
                        row["stage"] = "paint-pixels"
                        saved = painted.read_bytes()
                        if sha256_bytes(saved) != paint["saved_sha256"]:
                            raise RuntimeError("Paint file changed after save")
                        w, h, _, pixels = decode_png_rgba(saved)
                        row.update(paint_dims=[w, h], paint_rgba_sha256=pixels)
                        if [w, h] != expected_dims or pixels != expected_rgba_sha:
                            raise RuntimeError("Paint saved different dimensions or pixels")
                        row["observed_e2e_ms"] = int((time.monotonic() - t0) * 1000)
                        row["stage"] = "history"
                    else:
                        w, h, _, got_rgba_sha = decode_png_rgba(exp_bytes)
                        row["exported_dims"] = [w, h]
                        row["exported_rgba_sha256"] = got_rgba_sha
                        if [w, h] != expected_dims or got_rgba_sha != expected_rgba_sha:
                            raise RuntimeError(f"PNG pixel mismatch: dims={[w,h]} rgba={got_rgba_sha}")
                        row["png_exact_bytes_match"] = (exp_sha == expected_bytes_sha)
                    if not row["ui"].get("window_found"):
                        raise RuntimeError("native Desktop window not found via UIA")

                    # Duplicate observation window.
                    time.sleep(args.dup_window)
                    after = prl_exec_json(
                        args.vm,
                        guest_script_unc,
                        "recv-list",
                        {"WorkDir": guest_work_dir, "ProfileDir": active_profile_dir, "DerpMapUrl": derp_info["map_url"]},
                    )
                    after_new = [hid for hid in collect_remote_ids(after, mobile_peer_id) if hid not in before_ids]
                    after_hist_count = extract_history_count(after.get("history"))
                    row["recv_delta"] = len(after_new)
                    row["history_delta"] = after_hist_count - before_hist_count
                    if after_new != [hist_id]:
                        raise RuntimeError("expected the same single received entry throughout the duplicate window")
                    # A transient receive alone cannot prove that Desktop persisted this item.
                    history = extract_history_items(after.get("history"))
                    stored = [item for item in history if item.get("id") == hist_id]
                    if (row["history_delta"] != 1 or len(stored) != 1
                            or collect_remote_ids({"history": stored}, mobile_peer_id) != [hist_id]):
                        raise RuntimeError("expected exactly one new Desktop history item from the paired sender")
                    expected_mime = "text/plain" if case_kind == "text" else f"image/{case_kind}"
                    if not any(
                        part.get("mime", "").partition(";")[0].strip().lower() == expected_mime
                        for part in stored[0].get("parts", [])
                    ):
                        raise RuntimeError(f"received history item is missing {expected_mime}")
                    row["received_mime"] = expected_mime

                    if fixture:
                        row["stage"] = "complete"
                    row["status"] = "passed"
                except Exception as exc:
                    row["error"] = "external command failed" if isinstance(exc, subprocess.SubprocessError) else str(exc)
                    manifest["cases"].append(row)
                    raise
                manifest["cases"].append(row)

            # Stop Desktop profile cleanly after pair finishes.
            stop_res = prl_exec_json(
                args.vm,
                guest_script_unc,
                "stop",
                {"WorkDir": guest_work_dir, "ProfileDir": active_profile_dir, "DerpMapUrl": derp_info["map_url"]},
            )
            active_profile_dir = ""
            manifest["cleanup"][f"windows_{pair}"] = stop_res
            if not stop_res.get("ok"):
                raise RuntimeError(f"Windows cleanup failed for {pair}")

            uninstall_shell(pair, device_id, manifest["cleanup"])
            installed_shell = ""

        manifest["status"] = "passed"
    except Exception as exc:
        manifest["error"] = "external command failed" if isinstance(exc, subprocess.SubprocessError) else str(exc)
        print("ERROR:", manifest["error"], file=sys.stderr)
    finally:
        if installed_shell and f"{installed_shell}_app_uninstalled" not in manifest["cleanup"]:
            try:
                uninstall_shell(installed_shell, devices[installed_shell], manifest["cleanup"])
            except (OSError, RuntimeError, subprocess.SubprocessError):
                manifest["status"] = "failed"
        if fixture_installed:
            try:
                capture(["xcrun", "simctl", "uninstall", args.ios_device, CLIPBOARD_APP])
                manifest["cleanup"]["ios_fixture_uninstalled"] = True
            except (OSError, subprocess.SubprocessError):
                manifest["cleanup"]["ios_fixture_uninstalled"] = False
                manifest["status"] = "failed"
        if active_profile_dir:
            try:
                manifest["cleanup"]["windows_final_stop"] = prl_exec_json(
                    args.vm,
                    guest_script_unc,
                    "stop",
                    {"WorkDir": guest_work_dir, "ProfileDir": active_profile_dir},
                )
                if not manifest["cleanup"]["windows_final_stop"].get("ok"):
                    manifest["status"] = "failed"
            except Exception:
                manifest["cleanup"]["windows_final_stop_error"] = "Windows stop failed"
                manifest["status"] = "failed"
        if derp_proc is not None:
            try:
                derp_proc.terminate()
                try:
                    derp_proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    manifest["status"] = "failed"
                    manifest["cleanup"]["local_derp_stop_timeout"] = True
                    derp_proc.kill()
                    derp_proc.wait(timeout=5)
            except (OSError, subprocess.TimeoutExpired):
                manifest["status"] = "failed"
            manifest["cleanup"]["local_derp_stopped"] = derp_proc.returncode is not None
        if not args.keep_private:
            try:
                if private_root.exists():
                    shutil.rmtree(private_root)
                manifest["cleanup"]["private_root_removed"] = not private_root.exists()
            except OSError:
                manifest["cleanup"]["private_root_removed"] = False
            if not manifest["cleanup"]["private_root_removed"]:
                manifest["status"] = "failed"

        (out_dir / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
        with (out_dir / "cases.csv").open("w", newline="", encoding="utf-8") as cf:
            writer = csv.DictWriter(
                cf,
                fieldnames=[
                    "case_id",
                    "pair",
                    "kind",
                    "status",
                    "route",
                    "observed_e2e_ms",
                    "fixture_bytes",
                    "exported_bytes",
                    "fixture_sha256",
                    "exported_sha256",
                    "recv_delta",
                    "history_delta",
                    "error",
                ],
                extrasaction="ignore",
            )
            writer.writeheader()
            for r in manifest["cases"]:
                writer.writerow(r)

        write_checksums(out_dir)

    print(f"Manifest: {out_dir / 'manifest.json'} (status={manifest['status']})")
    sys.exit(0 if manifest["status"] == "passed" else 1)


if __name__ == "__main__":
    main()
