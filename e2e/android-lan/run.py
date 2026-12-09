#!/usr/bin/env python3
"""Interactive Android-to-Mac LAN transfer acceptance."""

from __future__ import annotations

import argparse
import datetime as dt
import getpass
import hashlib
import json
import os
from pathlib import Path
import plistlib
import re
import secrets
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
import zipfile


BYTES = 500 * 1024 * 1024
CHUNK = 1024 * 1024
TEST_PACKAGE = "app.uniclipboard.shell"
INSTALLED_BIN_DIR = Path("/Applications/UniClipboard.app/Contents/MacOS")
PRODUCTION_BUNDLE_ID = "app.uniclipboard.desktop"
ISOLATED_DESKTOP_NAME = "LAN Verification Mac"
TAILCAT_FORK_REVISION = "976b30935f50"
SCENARIOS = (
    ("baseline", "Send the file from Android to the paired test Mac."),
    ("share_return", "Open Android Sharesheet, return to the app, then send the file."),
    ("ap_roam", "While the share UI is open, move Android to the other AP on the same LAN; then send."),
)
PATHS = {"direct", "derp", "peer_relay", "unknown"}
SAMPLES = ("direct_samples", "derp_samples", "peer_relay_samples", "unknown_samples")


class HarnessError(Exception):
    def __init__(self, code: str, message: str):
        super().__init__(message)
        self.code = code


def now() -> dt.datetime:
    return dt.datetime.now(dt.timezone.utc)


def stamp(value: dt.datetime) -> str:
    return value.isoformat(timespec="seconds").replace("+00:00", "Z")


def digest_file(path: Path) -> tuple[str, int]:
    digest = hashlib.sha256()
    size = 0
    with path.open("rb") as handle:
        while block := handle.read(4 * CHUNK):
            digest.update(block)
            size += len(block)
    return digest.hexdigest(), size


def checked(argv: list[str], *, env: dict[str, str] | None = None, timeout: int = 120) -> str:
    try:
        result = subprocess.run(argv, env=env, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, text=True, timeout=timeout, check=False)
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise HarnessError("command_unavailable", "A required command did not complete.") from exc
    if result.returncode:
        raise HarnessError("command_failed", "A required command failed. Check its tool and device state.")
    return result.stdout


def sdk_tool(name: str, explicit: str | None) -> str:
    if explicit:
        path = Path(explicit).expanduser().resolve()
        if not path.is_file() or not os.access(path, os.X_OK):
            raise HarnessError("tool_missing", f"{name} is not executable.")
        return str(path)
    found = shutil.which(name)
    if found:
        return found
    for root in (os.environ.get("ANDROID_HOME"), os.environ.get("ANDROID_SDK_ROOT"),
                 str(Path.home() / "Library/Android/sdk")):
        if root:
            candidates = sorted((Path(root) / "build-tools").glob(f"*/{name}"), reverse=True)
            if candidates:
                return str(candidates[0])
    raise HarnessError("tool_missing", f"{name} is required.")


def adb(serial: str, *args: str, timeout: int = 120) -> str:
    return checked(["adb", "-s", serial, *args], timeout=timeout)


def verify_device(serial: str, expected_model: str) -> dict[str, object]:
    lines = checked(["adb", "devices", "-l"]).splitlines()[1:]
    matches = [line.split() for line in lines if line.split() and line.split()[0] == serial]
    if len(matches) != 1 or len(matches[0]) < 2 or matches[0][1] != "device":
        raise HarnessError("device_unavailable", "The selected Android serial is not online and authorized.")
    model = adb(serial, "shell", "getprop", "ro.product.model").strip()
    if model != expected_model:
        raise HarnessError("device_identity_mismatch", "The selected Android model differs from --expected-model.")
    api_raw = adb(serial, "shell", "getprop", "ro.build.version.sdk").strip()
    abi = adb(serial, "shell", "getprop", "ro.product.cpu.abi").strip()
    device_time = adb(serial, "shell", "date", "+%s").strip()
    if not api_raw.isdecimal() or not device_time.isdecimal() or not abi:
        raise HarnessError("device_identity_incomplete", "Android identity or clock could not be checked.")
    if abs(int(device_time) - time.time()) > 30:
        raise HarnessError("device_clock_skew", "Android and Mac clocks differ by more than 30 seconds.")
    return {"model": model, "api": int(api_raw), "abi": abi}


def verify_apk(apk: Path, aapt: str, apksigner: str) -> dict[str, str]:
    if not apk.is_file():
        raise HarnessError("apk_missing", "The test APK does not exist.")
    badging = checked([aapt, "dump", "badging", str(apk)])
    match = re.search(r"^package: name='([^']+)'", badging, re.MULTILINE)
    if not match or match.group(1) != TEST_PACKAGE:
        raise HarnessError("apk_package_mismatch", "The APK is not the isolated test package.")
    certs = checked([apksigner, "verify", "--print-certs", str(apk)])
    signers = set(re.findall(
        r"^(?:Signer #\d+|V[1-4] Signer):? certificate SHA-256 digest: ([0-9a-fA-F]{64})$",
        certs, re.MULTILINE))
    if len(signers) != 1:
        raise HarnessError("apk_signature_unverified", "The test APK signature could not be verified.")
    return {"package": TEST_PACKAGE, "sha256": digest_file(apk)[0],
            "signer_sha256": next(iter(signers)).lower()}


def make_fixture(path: Path, round_number: int) -> str:
    digest = hashlib.sha256()
    with path.open("xb") as handle:
        for chunk_number in range(BYTES // CHUNK):
            key = f"unic-android-lan-v1:{round_number}:{chunk_number}".encode("ascii")
            block = hashlib.shake_256(key).digest(CHUNK)
            handle.write(block)
            digest.update(block)
    if path.stat().st_size != BYTES:
        raise HarnessError("fixture_size_mismatch", "The generated source file has the wrong size.")
    return digest.hexdigest()


def mac_command(unic: Path, env: dict[str, str], *args: str, timeout: int = 120) -> str:
    return checked([str(unic), *args], env=env, timeout=timeout)


def mac_json(unic: Path, env: dict[str, str], *args: str, timeout: int = 120) -> dict[str, object]:
    try:
        value = json.loads(mac_command(unic, env, *args, timeout=timeout))
    except json.JSONDecodeError as exc:
        raise HarnessError("mac_response_invalid", "The Mac command returned invalid JSON.") from exc
    if not isinstance(value, dict):
        raise HarnessError("mac_response_invalid", "The Mac command returned an invalid object.")
    return value


def installed_desktop_status(unic: Path, unicd: Path, env: dict[str, str]) -> dict[str, object]:
    status = mac_json(unic, env, "daemon", "status", "--json")
    instance = status.get("instance")
    expected = (Path.home() / "Library/Application Support/unic").resolve()
    directory = status.get("directory")
    instance_directory = instance.get("directory") if isinstance(instance, dict) else None
    if (not status.get("running") or not isinstance(instance, dict)
            or instance.get("mode") != "desktop"
            or not isinstance(directory, str) or not isinstance(instance_directory, str)
            or Path(directory).resolve() != expected
            or Path(instance_directory).resolve() != expected):
        raise HarnessError("installed_desktop_mismatch", "The running Desktop does not own the default Mac profile.")
    pid = instance.get("pid")
    if type(pid) is not int or pid <= 0:
        raise HarnessError("installed_desktop_mismatch", "The Desktop daemon PID is invalid.")
    command = checked(["/bin/ps", "-p", str(pid), "-o", "command="]).strip().split()
    if (not command or Path(command[0]).resolve() != unicd.resolve()
            or "--desktop-owned" not in command[1:]):
        raise HarnessError("installed_desktop_mismatch", "The default profile is not served by the installed Desktop daemon.")
    return instance


def installed_desktop_build(unic: Path, unicd: Path, env: dict[str, str]) -> dict[str, str]:
    cli = mac_json(unic, env, "--version", "--json")
    daemon = mac_json(unicd, env, "--version", "--json")
    source = cli.get("source_sha")
    if (cli.get("program") != "unic" or daemon.get("program") != "unicd"
            or not isinstance(source, str) or not re.fullmatch(r"[0-9a-f]{40}", source)
            or not isinstance(cli.get("version"), str) or not cli["version"]
            or daemon.get("source_sha") != source or daemon.get("version") != cli.get("version")):
        raise HarnessError("installed_build_mismatch", "Installed Desktop binaries do not have one source version.")
    return {"mode": "installed_desktop", "version": str(cli["version"]), "source_sha": source}


def isolated_desktop_bundle(raw: str) -> tuple[Path, str, Path, Path, Path]:
    bundle = Path(raw).expanduser().resolve()
    production = INSTALLED_BIN_DIR.parent.parent.resolve()
    if bundle == production or production in bundle.parents:
        raise HarnessError("mac_binary_is_production", "The isolated Desktop bundle is the production app.")
    if bundle.suffix != ".app" or not bundle.is_dir():
        raise HarnessError("desktop_bundle_invalid", "--isolated-desktop-bundle must be a macOS .app directory.")
    try:
        with (bundle / "Contents/Info.plist").open("rb") as handle:
            info = plistlib.load(handle)
    except (OSError, ValueError, TypeError) as exc:
        raise HarnessError("desktop_bundle_invalid", "The isolated Desktop Info.plist is invalid.") from exc
    if not isinstance(info, dict):
        raise HarnessError("desktop_bundle_invalid", "The isolated Desktop Info.plist has no dictionary root.")
    bundle_id = info.get("CFBundleIdentifier")
    services = info.get("NSBonjourServices")
    if (not isinstance(bundle_id, str) or not bundle_id
            or bundle_id == PRODUCTION_BUNDLE_ID
            or info.get("CFBundleExecutable") != "unic-desktop"
            or info.get("CFBundlePackageType") != "APPL"
            or not isinstance(services, list) or "_unic._udp" not in services
            or not isinstance(info.get("NSLocalNetworkUsageDescription"), str)
            or not info["NSLocalNetworkUsageDescription"].strip()):
        raise HarnessError("desktop_bundle_invalid", "The isolated Desktop bundle lacks a separate identity or LAN permissions.")
    bin_dir = bundle / "Contents/MacOS"
    unic, unicd, desktop = (bin_dir / name for name in ("unic", "unicd", "unic-desktop"))
    if (bin_dir.resolve() != bin_dir
            or not all(path.is_file() and not path.is_symlink() and os.access(path, os.X_OK)
                       and path.resolve().parent == bin_dir for path in (unic, unicd, desktop))):
        raise HarnessError("mac_binary_missing", "The isolated Desktop bundle needs executable unic, unicd, and unic-desktop.")
    try:
        checked(["/usr/bin/codesign", "--verify", "--deep", "--strict", str(bundle)], timeout=30)
    except HarnessError as exc:
        raise HarnessError("desktop_bundle_signature_invalid", "The isolated Desktop bundle signature did not verify.") from exc
    return bundle, bundle_id, unic, unicd, desktop


def isolated_desktop_build(unic: Path, unicd: Path, desktop: Path,
                           env: dict[str, str], bundle_id: str) -> dict[str, str]:
    versions = [mac_json(path, env, "--version", "--json") for path in (unic, unicd, desktop)]
    source = versions[0].get("source_sha")
    version = versions[0].get("version")
    if (not isinstance(source, str) or not re.fullmatch(r"[0-9a-f]{40}", source)
            or not isinstance(version, str) or not version
            or any(item.get("program") != program or item.get("source_sha") != source
                   or item.get("version") != version
                   for item, program in zip(versions, ("unic", "unicd", "unic-desktop")))):
        raise HarnessError("isolated_build_mismatch", "The isolated Desktop programs do not have one source version.")
    for binary in (unic, unicd, desktop):
        metadata = checked(["go", "version", "-m", str(binary)], timeout=15)
        if (f"vcs.revision={source}" not in metadata
                or not re.search(r"(?m)^\s*=>\s+github\.com/UniClipboard/tailcat\s+\S*-"
                                 + TAILCAT_FORK_REVISION + r"\s", metadata)):
            raise HarnessError("isolated_build_mismatch", "The isolated Desktop program lacks the selected Tailcat fork or source revision.")
    return {"mode": "isolated_desktop_bundle", "bundle_id": bundle_id,
            "version": version, "source_sha": source, "tailcat_fork_revision": TAILCAT_FORK_REVISION,
            "desktop_name": ISOLATED_DESKTOP_NAME}


def desktop_role_identity(desktop: Path, env: dict[str, str], profile: Path,
                          role: str) -> dict[str, object]:
    identity = mac_json(desktop, env, "--role", role, "--command", "probe", timeout=5)
    pid = identity.get("pid")
    binary_path = identity.get("binary_path")
    if (identity.get("role") != role or type(pid) is not int or pid <= 0
            or not isinstance(binary_path, str) or Path(binary_path).resolve() != desktop.resolve()
            or identity.get("profile") != str(profile.resolve())):
        raise HarnessError("desktop_role_mismatch", "The isolated Desktop role has an unexpected profile or executable.")
    command = checked(["/bin/ps", "-ww", "-p", str(pid), "-o", "command="], timeout=5).strip()
    prefix = f"{desktop} --role {role}"
    if command != prefix and not command.startswith(prefix + " "):
        raise HarnessError("desktop_role_mismatch", "The isolated Desktop role PID has an unexpected command.")
    return identity


def isolated_desktop_status(unic: Path, unicd: Path, desktop: Path,
                            env: dict[str, str], profile: Path) -> tuple[dict[str, object], dict[str, object], dict[str, object]]:
    # Check GUI first: a healthy daemon alone does not establish a Desktop receiver.
    gui = desktop_role_identity(desktop, env, profile, "gui")
    helper = desktop_role_identity(desktop, env, profile, "helper")
    status = mac_json(unic, env, "daemon", "status", "--json", timeout=5)
    instance = status.get("instance")
    directory = status.get("directory")
    if (not status.get("running") or not isinstance(instance, dict)
            or instance.get("mode") != "desktop"
            or not isinstance(directory, str) or Path(directory).resolve() != profile.resolve()
            or not isinstance(instance.get("directory"), str)
            or Path(instance["directory"]).resolve() != profile.resolve()):
        raise HarnessError("isolated_desktop_mismatch", "The isolated Desktop does not own its test profile.")
    pid = instance.get("pid")
    if type(pid) is not int or pid <= 0:
        raise HarnessError("isolated_desktop_mismatch", "The isolated Desktop daemon PID is invalid.")
    command = checked(["/bin/ps", "-ww", "-p", str(pid), "-o", "command="], timeout=5).strip()
    prefix = f"{unicd} --desktop-owned"
    if command != prefix and not command.startswith(prefix + " "):
        raise HarnessError("isolated_desktop_mismatch", "The isolated Desktop daemon PID is not the bundle's unicd.")
    return instance, gui, helper


def wait_isolated_desktop(unic: Path, unicd: Path, desktop: Path,
                          env: dict[str, str], profile: Path) -> tuple[dict[str, object], dict[str, object], dict[str, object]]:
    deadline = time.monotonic() + 45
    last: HarnessError | None = None
    while time.monotonic() < deadline:
        try:
            instance, gui, helper = isolated_desktop_status(unic, unicd, desktop, env, profile)
            gui_status = mac_json(desktop, env, "--role", "gui", "--command", "status", timeout=5)
            if gui_status.get("ready") is True and gui_status.get("visible") is True:
                return instance, gui, helper
            last = HarnessError("desktop_gui_not_ready", "The isolated Desktop GUI is not ready.")
        except HarnessError as exc:
            last = exc
        time.sleep(0.2)
    detail = f" Last check: {last.code}." if last is not None else ""
    raise HarnessError("isolated_desktop_not_ready", "The isolated Desktop GUI and owned daemon did not become ready." + detail)


def stop_isolated_desktop(unic: Path, desktop: Path, env: dict[str, str], profile: Path,
                          expected_instance_id: str | None, expected_helper_pid: int | None,
                          expected_gui_pid: int | None) -> dict[str, object]:
    role_to_quit = None
    observed_roles: dict[str, int] = {}
    for role, expected_pid in (("helper", expected_helper_pid), ("gui", expected_gui_pid)):
        try:
            identity = desktop_role_identity(desktop, env, profile, role)
        except HarnessError as exc:
            if exc.code != "command_failed":
                raise
            continue
        if expected_pid is not None and identity["pid"] != expected_pid:
            raise HarnessError("test_desktop_changed", "The isolated Desktop role changed before cleanup.")
        observed_roles[role] = identity["pid"]
        role_to_quit = role
        break
    status = mac_json(unic, env, "daemon", "status", "--json", timeout=5)
    instance = status.get("instance")
    if status.get("running"):
        if (not isinstance(instance, dict) or not isinstance(instance.get("directory"), str)
                or Path(instance["directory"]).resolve() != profile.resolve()
                or expected_instance_id is not None and instance.get("id") != expected_instance_id):
            raise HarnessError("test_desktop_changed", "The isolated Desktop service changed before cleanup.")
    service_pid = instance.get("pid") if isinstance(instance, dict) else None
    if role_to_quit is None and expected_helper_pid is None and expected_gui_pid is None:
        raise HarnessError("test_desktop_cleanup_unconfirmed", "No private Desktop role was verified for cleanup.")
    if role_to_quit is not None:
        # The role IPC returns JSON null for a successful quit.
        mac_command(desktop, env, "--role", role_to_quit, "--command", "quit", timeout=20)
    deadline = time.monotonic() + 40
    while time.monotonic() < deadline:
        status = mac_json(unic, env, "daemon", "status", "--json", timeout=5)
        live_roles = any(pid_uses_binary(pid, desktop) for pid in
                         {value for value in (expected_helper_pid, expected_gui_pid,
                                              *observed_roles.values()) if value is not None})
        live_service = type(service_pid) is int and pid_uses_binary(service_pid, desktop.parent / "unicd")
        if not status.get("running") and not live_roles and not live_service:
            return {"quit_role": role_to_quit, "service_stopped": True}
        time.sleep(0.2)
    raise HarnessError("test_desktop_stop_failed", "The isolated Desktop service did not stop after quit.")


def pid_uses_binary(pid: int, binary: Path) -> bool:
    try:
        result = subprocess.run(["/bin/ps", "-ww", "-p", str(pid), "-o", "command="],
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                text=True, timeout=5, check=False)
    except (OSError, subprocess.TimeoutExpired):
        return True  # An uncertain process result cannot establish cleanup.
    command = result.stdout.strip()
    return result.returncode == 0 and (command == str(binary) or command.startswith(str(binary) + " "))


def history(unic: Path, env: dict[str, str]) -> list[dict[str, object]]:
    raw = mac_command(unic, env, "history", "list", "--origin", "remote_device",
                      "--type", "files", "--limit", "200", "--json")
    try:
        items = json.loads(raw)
    except json.JSONDecodeError as exc:
        raise HarnessError("history_invalid", "Mac history returned invalid JSON.") from exc
    if not isinstance(items, list):
        raise HarnessError("history_invalid", "Mac history returned an invalid list.")
    return items


def new_received_item(unic: Path, env: dict[str, str], before: set[str],
                      peer_id: str, timeout: int) -> tuple[str, int]:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        candidates: list[tuple[str, int]] = []
        for item in history(unic, env):
            if not isinstance(item, dict) or item.get("origin") != "remote_device" or item.get("device_id") != peer_id:
                continue
            item_id = item.get("id")
            if not isinstance(item_id, str) or item_id in before:
                continue
            parts = item.get("parts")
            if not isinstance(parts, list):
                continue
            file_parts = [index for index, part in enumerate(parts)
                          if isinstance(part, dict) and part.get("kind") == "file"
                          and part.get("size") == BYTES and part.get("available") is True]
            if len(file_parts) == 1:
                candidates.append((item_id, file_parts[0]))
        if len(candidates) > 1:
            raise HarnessError("receiver_ambiguous", "More than one new 500 MiB Mac file was received.")
        if len(candidates) == 1:
            return candidates[0]
        time.sleep(2)
    raise HarnessError("receiver_timeout", "No new 500 MiB Mac history file appeared before the deadline.")


def hash_history_part(unic: Path, env: dict[str, str], item_id: str, part: int) -> tuple[str, int]:
    try:
        process = subprocess.Popen([str(unic), "history", "show", item_id, "--part", str(part)],
                                   env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    except OSError as exc:
        raise HarnessError("receiver_read_failed", "Mac history content could not be opened.") from exc
    digest = hashlib.sha256()
    size = 0
    assert process.stdout is not None
    try:
        while block := process.stdout.read(4 * CHUNK):
            digest.update(block)
            size += len(block)
            if size > BYTES:
                process.kill()
                raise HarnessError("receiver_size_mismatch", "Mac history content exceeds 500 MiB.")
        process.stdout.close()
        process.wait(timeout=120)
    except subprocess.TimeoutExpired as exc:
        process.kill()
        process.wait()
        raise HarnessError("receiver_read_timeout", "Mac history content did not finish.") from exc
    finally:
        if process.stderr is not None:
            process.stderr.close()
    if process.returncode != 0 or size != BYTES:
        raise HarnessError("receiver_size_mismatch", "Mac history content is incomplete or unavailable.")
    return digest.hexdigest(), size


def parse_time(value: object) -> dt.datetime | None:
    if not isinstance(value, str):
        return None
    try:
        parsed = dt.datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        return None
    return parsed.astimezone(dt.timezone.utc) if parsed.tzinfo else None


def sender_record(archive: Path, started: dt.datetime) -> tuple[dict[str, object], str]:
    if not archive.is_file():
        raise HarnessError("diagnostics_missing", "The exported Android diagnostics ZIP does not exist.")
    archive_sha = digest_file(archive)[0]
    records: dict[str, dict[str, object]] = {}
    try:
        with zipfile.ZipFile(archive) as bundle:
            manifest_entry = bundle.getinfo("manifest.json")
            if manifest_entry.file_size > CHUNK:
                raise HarnessError("diagnostics_invalid", "Diagnostics manifest is too large.")
            manifest = json.loads(bundle.read(manifest_entry))
            if manifest.get("app", {}).get("bundle_id") != TEST_PACKAGE:
                raise HarnessError("diagnostics_package_mismatch", "Diagnostics came from a different app.")
            if manifest.get("engine_logs", {}).get("flush_status") != "completed":
                raise HarnessError("diagnostics_incomplete", "Android diagnostic logs did not flush.")
            exported = parse_time(manifest.get("created_at"))
            if exported is None or exported < started - dt.timedelta(seconds=30):
                raise HarnessError("diagnostics_stale", "Diagnostics were exported before this round.")
            if len(bundle.infolist()) > 80:
                raise HarnessError("diagnostics_invalid", "Diagnostics contain too many entries.")
            for entry in bundle.infolist():
                if not (entry.filename.startswith("logs/engine/") and entry.filename.endswith(".jsonl")):
                    continue
                if entry.file_size > 4 * CHUNK:
                    raise HarnessError("diagnostics_invalid", "A diagnostic log exceeds the size limit.")
                with bundle.open(entry) as stream:
                    for line in stream:
                        if len(line) > 8192:
                            continue
                        try:
                            record = json.loads(line)
                        except json.JSONDecodeError:
                            continue
                        if not isinstance(record, dict) or record.get("msg") != "sync.transfer":
                            continue
                        if record.get("direction") != "outgoing" or record.get("declared_bytes") != BYTES:
                            continue
                        event_time = parse_time(record.get("time"))
                        if event_time is None or event_time < started - dt.timedelta(seconds=30):
                            continue
                        if event_time > exported + dt.timedelta(seconds=30):
                            continue
                        key = hashlib.sha256(json.dumps(record, sort_keys=True).encode()).hexdigest()
                        records[key] = record
    except (OSError, zipfile.BadZipFile, KeyError, ValueError, TypeError) as exc:
        raise HarnessError("diagnostics_invalid", "The Android diagnostics ZIP is invalid.") from exc
    if len(records) != 1:
        code = "diagnostics_event_missing" if not records else "diagnostics_event_ambiguous"
        raise HarnessError(code, "Expected exactly one 500 MiB outgoing transfer record for this round.")
    record = next(iter(records.values()))
    start_path, end_path = record.get("path"), record.get("path_end")
    if start_path not in PATHS or end_path not in PATHS:
        raise HarnessError("path_samples_missing", "The transfer has no complete path samples.")
    counts = {name.removesuffix("_samples"): record.get(name) for name in SAMPLES}
    if any(type(value) is not int or value < 0 for value in counts.values()) or sum(counts.values()) == 0:
        raise HarnessError("path_samples_missing", "The transfer has no valid path sample counts.")
    summary = {
        "result": record.get("result") if record.get("result") in {"succeeded", "failed", "cancelled"} else "unknown",
        "receipt_stage": record.get("receipt_stage") if record.get("receipt_stage") in {"remote_received", "remote_discarded", "local_written"} else "unknown",
        "declared_bytes": BYTES,
        "transferred_bytes": record.get("transferred_bytes") if type(record.get("transferred_bytes")) is int else None,
        "path": {"start": start_path, "end": end_path, "samples": counts},
    }
    return summary, archive_sha


def write_receipt(output: Path, receipt: dict[str, object]) -> None:
    receipt_path = output / "receipt.json"
    temp_path = output / ".receipt.tmp"
    temp_path.write_text(json.dumps(receipt, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    os.replace(temp_path, receipt_path)
    files = [receipt_path, *sorted((output / "fixtures").glob("*.bin"))]
    sums = []
    for path in files:
        checksum, _ = digest_file(path)
        sums.append(f"{checksum}  {path.relative_to(output).as_posix()}\n")
    (output / "SHA256SUMS").write_text("".join(sums), encoding="ascii")


def run(args: argparse.Namespace) -> int:
    output = Path(args.output).expanduser().resolve()
    if output.exists():
        raise HarnessError("output_exists", "Use a new output directory for each run.")
    output.mkdir(parents=True, mode=0o700)
    (output / "fixtures").mkdir(mode=0o700)
    receipt: dict[str, object] = {"schema": 1, "status": "failed", "started_utc": stamp(now()),
                                  "fixture": {"generator": "shake256-chunks-v1", "bytes": BYTES}, "rounds": []}
    profile: Path | None = None
    apk_staging: Path | None = None
    daemon_started = False
    bundle_launch_requested = False
    env: dict[str, str] | None = None
    unic: Path | None = None
    desktop: Path | None = None
    bundle: Path | None = None
    bundle_instance_id: str | None = None
    bundle_helper_pid: int | None = None
    bundle_gui_pid: int | None = None
    installed_instance_id: str | None = None
    error: HarnessError | None = None
    current_round: dict[str, object] | None = None
    try:
        if shutil.which("adb") is None:
            raise HarnessError("tool_missing", "adb is required.")
        aapt = sdk_tool("aapt", args.aapt)
        apksigner = sdk_tool("apksigner", args.apksigner)
        apk = Path(args.apk).expanduser().resolve()
        if not apk.is_file():
            raise HarnessError("apk_missing", "The test APK does not exist.")
        apk_staging = Path(tempfile.mkdtemp(prefix="unic-android-lan-apk-", dir="/private/tmp"))
        apk_snapshot = apk_staging / "test.apk"
        try:
            shutil.copyfile(apk, apk_snapshot)
        except OSError as exc:
            raise HarnessError("apk_snapshot_failed", "The test APK could not be copied for verification.") from exc
        bundle_id = None
        if args.isolated_desktop_bundle:
            bundle, bundle_id, unic, unicd, desktop = isolated_desktop_bundle(args.isolated_desktop_bundle)
        else:
            bin_dir = INSTALLED_BIN_DIR if args.installed_desktop else Path(args.bin_dir).expanduser().resolve()
            unic, unicd = bin_dir / "unic", bin_dir / "unicd"
            if not all(path.is_file() and os.access(path, os.X_OK) for path in (unic, unicd)):
                raise HarnessError("mac_binary_missing", "--bin-dir must contain executable unic and unicd.")
            if not args.installed_desktop and "/Applications/UniClipboard.app/" in str(bin_dir):
                raise HarnessError("mac_binary_is_production", "Build test Mac binaries outside the production app bundle.")
        env = os.environ.copy()
        for name in ("UNIC_HOME", "UNIC_SOCK", "UNIC_PROFILE", "UC_PROFILE",
                     "UNIC_DESKTOP_PROFILE_KIND", "UNIC_DESKTOP_E2E_PROFILE",
                     "UNIC_DESKTOP_E2E_PROCESS_FIXTURE", "UNIC_DESKTOP_E2E_GUEST",
                     "MYGO_AUTOMATION"):
            env.pop(name, None)
        receipt["build"] = {"harness_sha256": digest_file(Path(__file__).resolve())[0],
                            "mac_unic_sha256": digest_file(unic)[0],
                            "mac_unicd_sha256": digest_file(unicd)[0],
                            "apk": verify_apk(apk_snapshot, aapt, apksigner)}
        if args.installed_desktop:
            receipt["build"]["mac_receiver"] = installed_desktop_build(unic, unicd, env)
            instance = installed_desktop_status(unic, unicd, env)
            installed_instance_id = instance.get("id")
            if not isinstance(installed_instance_id, str) or not installed_instance_id:
                raise HarnessError("installed_desktop_mismatch", "The installed Desktop instance ID is missing.")
        elif bundle is not None and desktop is not None and bundle_id is not None:
            receipt["build"]["mac_unic_desktop_sha256"] = digest_file(desktop)[0]
            receipt["build"]["mac_receiver"] = isolated_desktop_build(unic, unicd, desktop, env, bundle_id)
            receipt["mac_receiver_launch_method"] = (
                "cli" if args.isolated_desktop_cli_launch else "launch_services")
        else:
            receipt["build"]["mac_receiver"] = {"mode": "isolated_same_source"}
        receipt["device"] = verify_device(args.serial, args.expected_model)
        # Every ADB command below selects the checked serial. Install -r preserves test app data.
        try:
            adb(args.serial, "install", "-r", "--no-incremental", str(apk_snapshot), timeout=600)
        except HarnessError as exc:
            raise HarnessError("test_apk_install_failed", "The test APK could not be installed without clearing data.") from exc
        verify_device(args.serial, args.expected_model)
        if f"package:{TEST_PACKAGE}" not in adb(args.serial, "shell", "pm", "list", "packages", TEST_PACKAGE).splitlines():
            raise HarnessError("test_apk_not_installed", "The test package is not installed.")
        if args.installed_desktop:
            print("Installed Desktop receiver: its normal history may retain up to three synthetic 500 MiB files.")
            print("Pair the test app with the installed Desktop. Verify fingerprints and approve on both devices.")
            print("In the Desktop UI, add a device; or run in another terminal:")
            print(shlex.quote(str(unic)) + " device add")
        else:
            profile = Path(tempfile.mkdtemp(prefix="unic-android-lan-", dir="/private/tmp"))
            env["UNIC_HOME"] = str(profile / "data")
            env["UNIC_SOCK"] = str(profile / "unic.sock")
            if len(os.fsencode(env["UNIC_SOCK"])) > 103:
                raise HarnessError("socket_path_too_long", "The isolated Mac socket path exceeds the macOS limit.")
            init_args = ("init", "--fresh", "--json")
            if bundle is not None:
                init_args += ("--name", ISOLATED_DESKTOP_NAME)
            initialized = mac_json(unic, env, *init_args)
            if Path(initialized.get("directory", "")).resolve() != (profile / "data").resolve():
                raise HarnessError("profile_mismatch", "Mac init selected a different profile.")
            # Keep room for all three retained 500 MiB receiver files in this private profile.
            mac_command(unic, env, "config", "set", "file_cache.max_bytes", '"2GiB"')
            private_config = mac_json(unic, env, "config", "--json").get("config")
            cache = private_config.get("file_cache") if isinstance(private_config, dict) else None
            if not isinstance(cache, dict) or cache.get("max_bytes") != 2 * 1024 * 1024 * 1024:
                raise HarnessError("file_cache_limit_mismatch", "The isolated Mac file cache limit did not apply.")
            receipt["mac_receiver_file_cache_bytes"] = cache["max_bytes"]
            if bundle is not None and desktop is not None:
                env["UNIC_DESKTOP_PROFILE_KIND"] = "custom"
                bundle_launch_requested = True
                if args.isolated_desktop_cli_launch:
                    checked([str(desktop), "--mode", "normal"], env=env, timeout=20)
                else:
                    checked(["/usr/bin/open", "-n", "--env", f"UNIC_HOME={env['UNIC_HOME']}",
                             "--env", f"UNIC_SOCK={env['UNIC_SOCK']}",
                             "--env", "UNIC_DESKTOP_PROFILE_KIND=custom", str(bundle),
                             "--args", "--mode", "normal"], env=env, timeout=20)
                instance, gui, helper = wait_isolated_desktop(unic, unicd, desktop, env, profile / "data")
                bundle_instance_id = instance.get("id")
                if not isinstance(bundle_instance_id, str) or not bundle_instance_id:
                    raise HarnessError("isolated_desktop_mismatch", "The isolated Desktop instance ID is missing.")
                bundle_gui_pid, bundle_helper_pid = gui["pid"], helper["pid"]
                receipt["mac_receiver_runtime"] = {"service_mode": "desktop",
                                                   "service_pid": instance["pid"],
                                                   "gui_pid": bundle_gui_pid,
                                                   "helper_pid": bundle_helper_pid,
                                                   "bundle_process_paths_verified": True}
            else:
                started = mac_json(unic, env, "daemon", "start", "--json")
                instance = started.get("instance", {})
                if not started.get("started") or Path(instance.get("directory", "")).resolve() != (profile / "data").resolve():
                    raise HarnessError("profile_mismatch", "Mac daemon did not start in the isolated profile.")
                daemon_started = True
            print(f"Isolated Mac profile: {profile}")
            if bundle is not None:
                print(f"Independent Desktop receiver: {ISOLATED_DESKTOP_NAME}")
            print("Pair the test app with this Mac profile. Verify fingerprints and approve on both devices.")
            print("In another terminal, use:")
            print(" ".join(f"{name}={shlex.quote(env[name])}" for name in ("UNIC_HOME", "UNIC_SOCK"))
                  + " " + shlex.quote(str(unic)) + " device add")
        prior_status = mac_json(unic, env, "device", "list", "--json")
        prior_peers = prior_status.get("peers", [])
        if not isinstance(prior_peers, list):
            raise HarnessError("mac_response_invalid", "Mac device list is invalid.")
        prior_ids = {peer.get("id") for peer in prior_peers if isinstance(peer, dict)}
        input("Press Enter after pairing is complete: ")
        status = mac_json(unic, env, "device", "list", "--refresh", "--json")
        peers = status.get("peers", [])
        if not isinstance(peers, list):
            raise HarnessError("mac_response_invalid", "Mac device list is invalid.")
        connected = [peer for peer in peers if isinstance(peer, dict)
                     and peer.get("connected") is True and peer.get("kind", "device") == "device"]
        if args.installed_desktop:
            fresh = [peer for peer in connected if peer.get("id") not in prior_ids]
            if len(fresh) > 1:
                raise HarnessError("pairing_ambiguous", "More than one new Mac device connected during pairing.")
            if not fresh:
                peer_id = getpass.getpass("Already paired? Enter the connected test app's device ID from Desktop: ").strip()
                fresh = [peer for peer in connected if peer.get("id") == peer_id]
            if len(fresh) != 1:
                raise HarnessError("pairing_incomplete", "The installed Desktop has no uniquely selected test device.")
            test_peer_id = fresh[0]["id"]
        else:
            if len(connected) != 1:
                raise HarnessError("pairing_incomplete", "The isolated Mac profile must have exactly one connected device.")
            test_peer_id = connected[0]["id"]
        if not isinstance(test_peer_id, str) or not test_peer_id:
            raise HarnessError("pairing_incomplete", "The selected test device has no valid ID.")
        for number, (scenario, instruction) in enumerate(SCENARIOS, start=1):
            if installed_instance_id is not None:
                current = installed_desktop_status(unic, unicd, env)
                if current.get("id") != installed_instance_id:
                    raise HarnessError("installed_desktop_changed", "Installed Desktop restarted during this run.")
            if bundle_instance_id is not None and desktop is not None and profile is not None:
                current, gui, helper = isolated_desktop_status(unic, unicd, desktop, env, profile / "data")
                if (current.get("id") != bundle_instance_id or gui.get("pid") != bundle_gui_pid
                        or helper.get("pid") != bundle_helper_pid):
                    raise HarnessError("isolated_desktop_changed", "The isolated Desktop restarted during this run.")
            round_result: dict[str, object] = {"scenario": scenario, "status": "failed"}
            receipt["rounds"].append(round_result)
            current_round = round_result
            fixture = output / "fixtures" / f"round-{number:02d}.bin"
            source_sha = make_fixture(fixture, number)
            phone_path = f"/sdcard/Download/unic-lan-{secrets.token_hex(4)}-r{number:02d}.bin"
            try:
                adb(args.serial, "push", str(fixture), phone_path, timeout=600)
            except HarnessError as exc:
                raise HarnessError("fixture_push_failed", "The 500 MiB fixture could not be copied to Android.") from exc
            try:
                phone_output = adb(args.serial, "shell", "sha256sum", phone_path, timeout=600)
            except HarnessError as exc:
                raise HarnessError("phone_source_unavailable", "Android could not hash the source file.") from exc
            phone_match = re.match(r"^([0-9a-fA-F]{64})\s", phone_output)
            phone_sha = phone_match.group(1).lower() if phone_match else ""
            round_result["source"] = {"bytes": BYTES, "sha256": source_sha, "phone_sha256": phone_sha}
            if phone_sha != source_sha:
                raise HarnessError("phone_source_mismatch", "Android source file hash differs from the fixture.")
            before = {item.get("id") for item in history(unic, env) if isinstance(item, dict)}
            print("Start or restart detailed diagnostic capture in the test app now.")
            input("Press Enter when capture is active: ")
            start = now()
            print(f"Round {number}/{len(SCENARIOS)} ({scenario}): {instruction}")
            print(f"Select this Android Download file: {phone_path}")
            print("Select only the paired test Mac as recipient.")
            input("Press Enter after Android reports the transfer finished: ")
            round_result["manual_action_confirmed"] = True
            item_id, part = new_received_item(unic, env, before, test_peer_id, args.timeout)
            receiver_sha, receiver_bytes = hash_history_part(unic, env, item_id, part)
            if installed_instance_id is not None:
                current = installed_desktop_status(unic, unicd, env)
                if current.get("id") != installed_instance_id:
                    raise HarnessError("installed_desktop_changed", "Installed Desktop restarted during this round.")
            if bundle_instance_id is not None and desktop is not None and profile is not None:
                current, gui, helper = isolated_desktop_status(unic, unicd, desktop, env, profile / "data")
                if (current.get("id") != bundle_instance_id or gui.get("pid") != bundle_gui_pid
                        or helper.get("pid") != bundle_helper_pid):
                    raise HarnessError("isolated_desktop_changed", "The isolated Desktop restarted during this round.")
            round_result["receiver"] = {"bytes": receiver_bytes, "sha256": receiver_sha}
            archive = Path(input("Export Android diagnostics now; enter the ZIP path: ").strip().strip("'\"")).expanduser()
            sender, archive_sha = sender_record(archive, start)
            round_result["sender"] = {key: sender[key] for key in ("result", "receipt_stage", "declared_bytes", "transferred_bytes")}
            round_result["path"] = sender["path"]
            round_result["diagnostics_sha256"] = archive_sha
            path = sender["path"]
            samples = path["samples"]
            direct_only = (path["start"] == "direct" and path["end"] == "direct"
                           and samples["direct"] > 0 and samples["derp"] == 0
                           and samples["peer_relay"] == 0 and samples["unknown"] == 0)
            round_result["path_verdict"] = "direct_only" if direct_only else "fallback_or_unknown"
            if receiver_sha != source_sha:
                round_result["failure_code"] = "receiver_hash_mismatch"
            elif sender["result"] != "succeeded" or sender["receipt_stage"] != "remote_received":
                round_result["failure_code"] = "remote_receipt_missing"
            elif sender["transferred_bytes"] != BYTES:
                round_result["failure_code"] = "transfer_size_mismatch"
            elif not direct_only:
                round_result["failure_code"] = "lan_fallback_observed"
            else:
                round_result["status"] = "passed"
            current_round = None
        if all(item["status"] == "passed" for item in receipt["rounds"]):
            receipt["status"] = "passed"
        else:
            error = HarnessError("rounds_failed", "One or more rounds failed the direct transfer criteria.")
    except HarnessError as exc:
        error = exc
    except (KeyboardInterrupt, EOFError):
        error = HarnessError("interrupted", "The run was interrupted.")
    except Exception:
        error = HarnessError("internal_error", "The harness stopped on an unexpected error.")
    finally:
        if apk_staging is not None:
            shutil.rmtree(apk_staging, ignore_errors=True)
        if error and current_round is not None:
            current_round["failure_code"] = error.code
        if daemon_started and unic is not None and env is not None:
            try:
                mac_command(unic, env, "daemon", "stop", "--json", timeout=30)
            except HarnessError:
                error = error or HarnessError("test_daemon_stop_failed", "The isolated Mac daemon did not stop.")
        if bundle_launch_requested and unic is not None and desktop is not None and env is not None and profile is not None:
            try:
                receipt["desktop_cleanup"] = stop_isolated_desktop(
                    unic, desktop, env, profile / "data", bundle_instance_id,
                    bundle_helper_pid, bundle_gui_pid)
            except HarnessError as exc:
                receipt["desktop_cleanup"] = {"service_stopped": False, "failure_code": exc.code}
                error = error or exc
        receipt["finished_utc"] = stamp(now())
        if error:
            receipt["status"] = "failed"
            receipt["failure_code"] = error.code
            print(f"FAIL: {error}", file=sys.stderr)
        else:
            launch = receipt.get("mac_receiver_launch_method", "standalone_or_installed")
            print(f"PASS: all three 500 MiB rounds were directly connected and byte-identical (launch={launch}).")
        if profile is not None:
            print(f"Isolated Mac profile retained for review: {profile}")
        write_receipt(output, receipt)
        print(f"Receipt: {output / 'receipt.json'}")
    return 1 if error else 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--serial", default="7bac761b", help="ADB serial; checked at runtime")
    parser.add_argument("--expected-model", default="23127PN0CC", help="expected Android model")
    parser.add_argument("--apk", required=True, help="signed app.uniclipboard.shell APK")
    receiver = parser.add_mutually_exclusive_group(required=True)
    receiver.add_argument("--bin-dir", help="directory containing same-source unic and unicd")
    receiver.add_argument("--installed-desktop", action="store_true",
                          help="use the running Desktop in /Applications/UniClipboard.app")
    receiver.add_argument("--isolated-desktop-bundle",
                          help="private signed .app containing same-source unic, unicd, and unic-desktop")
    parser.add_argument("--isolated-desktop-cli-launch", action="store_true",
                        help="launch the isolated Desktop main binary directly from this shell")
    parser.add_argument("--output", required=True, help="new receipt directory")
    parser.add_argument("--timeout", type=int, default=600, help="seconds to wait for each Mac history item")
    parser.add_argument("--aapt", help="Android SDK aapt executable")
    parser.add_argument("--apksigner", help="Android SDK apksigner executable")
    args = parser.parse_args()
    if args.timeout < 1 or not args.serial or not args.expected_model:
        parser.error("--timeout, --serial, and --expected-model must be valid")
    if args.isolated_desktop_cli_launch and not args.isolated_desktop_bundle:
        parser.error("--isolated-desktop-cli-launch requires --isolated-desktop-bundle")
    try:
        return run(args)
    except HarnessError as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
