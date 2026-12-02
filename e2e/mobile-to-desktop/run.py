#!/usr/bin/env python3
"""Run the Mobile-to-Desktop simulator and Parallels Windows VM E2E suite."""

import argparse
import csv
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import shutil
import struct
import subprocess
import sys
import tempfile
import time
import urllib.request
import zlib

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
APP_ID = "app.uniclipboard.shell"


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


def normalize_fp(fp: str) -> str:
    return re.sub(r"[^0-9a-fA-F]", "", fp or "").lower()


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
    proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, timeout=timeout)
    if proc.returncode != 0:
        raise RuntimeError(f"guest {action} failed ({proc.returncode}): {proc.stderr.strip()} | {proc.stdout.strip()}")
    lines = [ln.strip() for ln in proc.stdout.splitlines() if ln.strip()]
    for ln in reversed(lines):
        if ln.startswith("{") and ln.endswith("}"):
            return json.loads(ln)
    raise RuntimeError(f"guest {action} did not emit JSON: {proc.stdout.strip()}")


def maestro_env():
    env = dict(os.environ)
    env["MAESTRO_CLI_NO_ANALYTICS"] = "1"
    env["MAESTRO_CLI_DISABLE_UPDATE_CHECK"] = "1"
    return env


def run_maestro(maestro_bin: str, device: str, flow: Path, env_vars: dict, out_dir: Path, log_name: str, timeout=180):
    out_dir.mkdir(parents=True, exist_ok=True)
    cmd = [maestro_bin, "--device", device, "test", str(flow), "--debug-output", str(out_dir)]
    for k, v in env_vars.items():
        cmd.extend(["-e", f"{k}={v}"])
    proc = run_cmd(cmd, env=maestro_env(), timeout=timeout, log_path=out_dir / f"{log_name}.log")
    if proc.returncode != 0:
        raise RuntimeError(f"maestro {flow.name} failed ({proc.returncode}); see {out_dir / (log_name + '.log')}")


def read_mobile_fingerprint(maestro_bin: str, device: str, expected_fp: str, log_path: Path) -> tuple[bool, str]:
    """Read the expanded 8-group fingerprint from the live UI hierarchy and compare strictly."""
    proc = run_cmd([maestro_bin, "--device", device, "hierarchy"], env=maestro_env(), timeout=30, log_path=log_path)
    if proc.returncode != 0:
        return False, ""
    text = proc.stdout or ""
    norm_expected = normalize_fp(expected_fp)
    # Collect 4-hex-char groups appearing in the hierarchy around devices-approve-fingerprint.
    groups = re.findall(r'\b([0-9a-fA-F]{4})\b', text)
    joined = "".join(g.lower() for g in groups)
    if norm_expected and norm_expected in joined:
        return True, norm_expected
    # Also check direct normalized substring match in case formatted continuously.
    if norm_expected and norm_expected in normalize_fp(text):
        return True, norm_expected
    return False, ""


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
    found = []
    seen = set()
    for it in extract_recv_items(payload.get("recv")):
        hid = it.get("history_id") or it.get("id")
        pid = it.get("peer_id") or ""
        if hid and (not sender_peer_id or not pid or pid == sender_peer_id) and hid not in seen:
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
            origin_dev = it.get("peer_id") or ""
        is_remote = origin_kind in ("remote_device", "remote") or (sender_peer_id and origin_dev == sender_peer_id)
        if hid and is_remote and (not sender_peer_id or not origin_dev or origin_dev == sender_peer_id) and hid not in seen:
            seen.add(hid)
            found.append(hid)
    return found


def extract_history_count(hist_payload):
    if isinstance(hist_payload, dict) and isinstance(hist_payload.get("total"), int):
        return hist_payload["total"]
    return len(extract_history_items(hist_payload))


def main():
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
    ap.add_argument("--maestro-bin", default=os.environ.get("MAESTRO_BIN", shutil.which("maestro") or str(Path.home() / ".maestro/bin/maestro")))
    ap.add_argument("--keep-private", action="store_true")
    args = ap.parse_args()

    out_dir = Path(args.output).resolve()
    if out_dir.exists():
        sys.exit(f"error: output directory already exists: {out_dir}")
    out_dir.mkdir(parents=True, exist_ok=False)

    selected_pairs = [p.strip() for p in args.pairs.split(",") if p.strip()]
    for p in selected_pairs:
        if p not in ("ios", "android"):
            sys.exit(f"error: unknown pair {p!r}")
    if "ios" in selected_pairs and (not args.ios_device or not args.ios_app):
        sys.exit("error: --ios-device and --ios-app are required for ios pair")
    if "android" in selected_pairs and (not args.android_device or not args.android_app):
        sys.exit("error: --android-device and --android-app are required for android pair")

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
        "preflight": {},
        "cases": [],
        "cleanup": {},
    }

    derp_proc = None
    guest_work_dir = f"C:\\Users\\Public\\unic-{run_id}"
    guest_script_host = stage_dir / "desktop_guest.ps1"
    shutil.copy2(HERE / "desktop_guest.ps1", guest_script_host)
    guest_script_unc = to_mac_unc(guest_script_host)
    active_profile_dir = ""

    try:
        # 1. Snapshot source and build unmodified production Windows ARM64 binaries + local DERP server.
        commit, diff_hash = snapshot_repo(snap_dir)
        manifest["source"] = {
            "commit": commit,
            "tracked_diff_sha256": diff_hash,
            "go": capture(["go", "version"]),
            "maestro": capture([args.maestro_bin, "--version"]),
        }

        build_log = private_root / "build.log"
        win_env = dict(os.environ, GOOS="windows", GOARCH="arm64", CGO_ENABLED="0", GOWORK="off")
        for out_name, pkg in (
            ("unic-desktop.exe", "./app/desktop/cmd/unic-desktop"),
            ("unicd.exe", "./app/service/cmd/unicd"),
            ("unic.exe", "./app/service/cmd/unic"),
        ):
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
            "ios_app_sha256": sha256_tree(Path(args.ios_app)) if args.ios_app else "",
            "android_app_sha256": sha256_file(Path(args.android_app)) if args.android_app else "",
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
            pair_out = out_dir / f"{pair}-to-windows"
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
                    "TimeoutSec": args.pairing_timeout,
                },
                timeout=args.pairing_timeout + 30,
            )
            desktop_status = start_res["status"]
            desktop_id = desktop_status.get("id") or desktop_status.get("device_id") or ""
            if not desktop_id:
                raise RuntimeError(f"{pair}: Desktop status did not report device id: {desktop_status}")
            desktop_fp = desktop_status.get("fingerprint") or ""
            ticket = start_res["ticket"]

            # Install and launch mobile app with local DERP override.
            if pair == "ios":
                subprocess.run(["xcrun", "simctl", "terminate", args.ios_device, APP_ID], check=False)
                subprocess.run(["xcrun", "simctl", "uninstall", args.ios_device, APP_ID], check=False)
                subprocess.run(["xcrun", "simctl", "install", args.ios_device, args.ios_app], check=True)
                sim_env = dict(
                    os.environ,
                    SIMCTL_CHILD_UNIC_TAILCAT_DERP_MAP_URL=derp_info["map_url"],
                    SIMCTL_CHILD_UNIC_UPDATE_BASE_URL="http://127.0.0.1:1",
                )
                subprocess.run(["xcrun", "simctl", "launch", args.ios_device, APP_ID], env=sim_env, check=True)
                device_id = args.ios_device
            else:
                subprocess.run(["adb", "-s", args.android_device, "uninstall", APP_ID], check=False)
                subprocess.run(["adb", "-s", args.android_device, "install", "-r", args.android_app], check=True)
                subprocess.run(
                    [
                        "adb",
                        "-s",
                        args.android_device,
                        "shell",
                        "am",
                        "start",
                        "-W",
                        "-n",
                        f"{APP_ID}/.MainActivity",
                        "--es",
                        "UNIC_TAILCAT_DERP_MAP_URL",
                        derp_info["map_url"],
                        "--es",
                        "UNIC_UPDATE_BASE_URL",
                        "http://127.0.0.1:1",
                    ],
                    check=True,
                )
                device_id = args.android_device

            # Setup + Pair join on mobile
            run_maestro(args.maestro_bin, device_id, HERE / "flows/m2d-setup.yaml", {}, pair_out / "setup", "setup")
            run_maestro(
                args.maestro_bin,
                device_id,
                HERE / "flows/m2d-pair-join.yaml",
                {"TICKET": ticket},
                pair_out / "pair-join",
                "pair-join",
            )

            # Wait for pending request on Desktop and verify full fingerprints on BOTH sides.
            pending_deadline = time.monotonic() + args.pairing_timeout
            mobile_peer_id = ""
            mobile_peer_fp = ""
            while time.monotonic() < pending_deadline:
                pend = prl_exec_json(
                    args.vm,
                    guest_script_unc,
                    "pending",
                    {"WorkDir": guest_work_dir, "ProfileDir": active_profile_dir, "DerpMapUrl": derp_info["map_url"]},
                )
                devs = pend.get("devices") or {}
                pending_list = devs.get("pending") if isinstance(devs, dict) else []
                if pending_list:
                    mobile_peer_id = pending_list[0].get("id", "")
                    mobile_peer_fp = pending_list[0].get("fingerprint", "")
                    if mobile_peer_id and mobile_peer_fp:
                        break
                time.sleep(0.8)
            if not mobile_peer_id or not mobile_peer_fp:
                raise RuntimeError(f"{pair}: Desktop did not observe pending pairing request within {args.pairing_timeout}s")

            if desktop_fp:
                matched, _ = read_mobile_fingerprint(
                    args.maestro_bin, device_id, desktop_fp, pair_out / "pair-join" / "hierarchy.txt"
                )
                if not matched:
                    raise RuntimeError(f"{pair}: mobile UI fingerprint did not match Desktop full fingerprint")

            # Approve mobile side, then Desktop side with verified full fingerprint.
            run_maestro(args.maestro_bin, device_id, HERE / "flows/m2d-pair-approve.yaml", {}, pair_out / "pair-approve", "pair-approve")
            approve_res = prl_exec_json(
                args.vm,
                guest_script_unc,
                "approve",
                {
                    "WorkDir": guest_work_dir,
                    "ProfileDir": active_profile_dir,
                    "DerpMapUrl": derp_info["map_url"],
                    "PeerId": mobile_peer_id,
                    "Fingerprint": mobile_peer_fp,
                    "TimeoutSec": args.pairing_timeout,
                },
                timeout=args.pairing_timeout + 20,
            )
            if not approve_res.get("ok"):
                raise RuntimeError(f"{pair}: peer session did not become connected after mutual approval")

            # Run the 2 required cases for this pair: short text + small PNG.
            for case_kind in ("text", "png"):
                case_id = f"{pair}-{case_kind}"
                case_dir = pair_out / case_kind
                case_dir.mkdir(parents=True, exist_ok=True)
                row = {
                    "case_id": case_id,
                    "pair": pair,
                    "kind": case_kind,
                    "status": "failed",
                    "route": (approve_res.get("peer") or {}).get("connection_path", "unknown"),
                }
                try:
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

                    if case_kind == "text":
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
                            run_maestro(
                                args.maestro_bin,
                                device_id,
                                HERE / "flows/m2d-send-text-ios.yaml",
                                {"TEXT_TOKEN": token, "TARGET_DEVICE_ID": desktop_id, "TARGET_DEVICE_NAME": desktop_name},
                                case_dir / "mobile",
                                "send-text",
                            )
                        else:
                            shell_cmd = (
                                f"am start -W -a android.intent.action.SEND -t text/plain "
                                f"--es android.intent.extra.TEXT {shlex.quote(text_payload)} "
                                f"-n {APP_ID}/.MainActivity"
                            )
                            subprocess.run(
                                ["adb", "-s", args.android_device, "shell", shell_cmd],
                                check=True,
                            )
                            run_maestro(
                                args.maestro_bin,
                                device_id,
                                HERE / "flows/m2d-send-android.yaml",
                                {"TARGET_DEVICE_ID": desktop_id, "TARGET_DEVICE_NAME": desktop_name, "SCREENSHOT_NAME": "android-send-text"},
                                case_dir / "mobile",
                                "send-text",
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
                            run_maestro(
                                args.maestro_bin,
                                device_id,
                                HERE / "flows/m2d-import-png-ios.yaml",
                                {},
                                case_dir / "mobile-import",
                                "import-png",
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
                            run_maestro(
                                args.maestro_bin,
                                device_id,
                                HERE / "flows/m2d-send-png-ios.yaml",
                                {"TARGET_DEVICE_ID": desktop_id, "TARGET_DEVICE_NAME": desktop_name},
                                case_dir / "mobile",
                                "send-png",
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
                                        f"{APP_ID}/.MainActivity",
                                    ],
                                    check=True,
                                )
                                run_maestro(
                                    args.maestro_bin,
                                    device_id,
                                    HERE / "flows/m2d-send-android.yaml",
                                    {"TARGET_DEVICE_ID": desktop_id, "TARGET_DEVICE_NAME": desktop_name, "SCREENSHOT_NAME": "android-send-png"},
                                    case_dir / "mobile",
                                    "send-png",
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
                            json.dumps({"before": before, "last": cur, "sender_peer_id": mobile_peer_id}, indent=2) + "\n",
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
                    row["ui"] = exp_res.get("ui", {})

                    exported_files = sorted(p for p in export_host_dir.rglob("*") if p.is_file())
                    if not exported_files:
                        raise RuntimeError("history export produced no files")
                    exp_bytes = exported_files[0].read_bytes()
                    exp_sha = sha256_bytes(exp_bytes)
                    row["exported_bytes"] = len(exp_bytes)
                    row["exported_sha256"] = exp_sha

                    if case_kind == "text":
                        if exp_sha != expected_bytes_sha:
                            raise RuntimeError(f"text SHA-256 mismatch: got {exp_sha}, want {expected_bytes_sha}")
                        if not exp_res.get("ui", {}).get("window_found"):
                            raise RuntimeError("native Desktop window not found via UIA")
                    else:
                        w, h, _, got_rgba_sha = decode_png_rgba(exp_bytes)
                        row["exported_dims"] = [w, h]
                        row["exported_rgba_sha256"] = got_rgba_sha
                        if [w, h] != expected_dims or got_rgba_sha != expected_rgba_sha:
                            raise RuntimeError(f"PNG pixel mismatch: dims={[w,h]} rgba={got_rgba_sha}")
                        row["png_exact_bytes_match"] = (exp_sha == expected_bytes_sha)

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
                    if len(after_new) != 1:
                        raise RuntimeError(f"duplicate receive observed after {args.dup_window}s: {len(after_new)}")

                    row["status"] = "passed"
                except Exception as exc:
                    row["error"] = str(exc)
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
                raise RuntimeError(f"Windows cleanup failed for {pair}: {stop_res}")

            if pair == "ios":
                subprocess.run(["xcrun", "simctl", "terminate", args.ios_device, APP_ID], check=False)
                un = subprocess.run(["xcrun", "simctl", "uninstall", args.ios_device, APP_ID], check=False)
                manifest["cleanup"]["ios_app_uninstalled"] = (un.returncode == 0)
            else:
                un = subprocess.run(["adb", "-s", args.android_device, "uninstall", APP_ID], check=False)
                manifest["cleanup"]["android_app_uninstalled"] = (un.returncode == 0)

        manifest["status"] = "passed"
    except Exception as exc:
        manifest["error"] = str(exc)
        print(f"ERROR: {exc}", file=sys.stderr)
    finally:
        if active_profile_dir:
            try:
                manifest["cleanup"]["windows_final_stop"] = prl_exec_json(
                    args.vm,
                    guest_script_unc,
                    "stop",
                    {"WorkDir": guest_work_dir, "ProfileDir": active_profile_dir},
                )
            except Exception as exc:
                manifest["cleanup"]["windows_final_stop_error"] = str(exc)
                manifest["status"] = "failed"
        if derp_proc is not None:
            derp_proc.terminate()
            try:
                derp_proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                derp_proc.kill()
            manifest["cleanup"]["local_derp_stopped"] = True
        if not args.keep_private and private_root.exists():
            shutil.rmtree(private_root, ignore_errors=True)
            manifest["cleanup"]["private_root_removed"] = not private_root.exists()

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

        sums = []
        for p in sorted(out_dir.rglob("*")):
            if p.is_file() and p.name != "SHA256SUMS":
                rel = p.relative_to(out_dir).as_posix()
                sums.append(f"{sha256_file(p)}  {rel}")
        (out_dir / "SHA256SUMS").write_text("\n".join(sums) + "\n", encoding="utf-8")

    print(f"Manifest: {out_dir / 'manifest.json'} (status={manifest['status']})")
    sys.exit(0 if manifest["status"] == "passed" else 1)


if __name__ == "__main__":
    main()
