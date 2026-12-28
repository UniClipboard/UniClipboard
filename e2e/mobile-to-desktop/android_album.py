"""Drive the API 34 system picker on a disposable Google APIs emulator."""
import re
import subprocess
import sys
import time
from xml.etree import ElementTree

from mobile.driver import APP_IDS, verify_virtual_device

PACKAGE = APP_IDS["android"]
MEDIA = "content://media/external/images/media"


def adb(device, *args):
    return subprocess.run(["adb", "-s", device, *args], timeout=20, check=True, capture_output=True).stdout


def element(device, identifier, *, text=None, timeout=25):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        data = adb(device, "exec-out", "uiautomator", "dump", "/dev/tty")
        if b"</hierarchy>" in data:
            tree = ElementTree.fromstring(data.split(b"</hierarchy>", 1)[0] + b"</hierarchy>")
            if text:
                nodes = [n for n in tree.iter("node") if n.get("package") == PACKAGE and n.get("text") in text]
            else:
                nodes = [n for n in tree.iter("node") if n.get("resource-id", "").split("/")[-1] == identifier]
            if len(nodes) > 1:
                raise RuntimeError("Expected one Android control or fixture")
            if nodes and nodes[0].get("enabled") == "true":
                return nodes[0]
        time.sleep(0.2)
    raise RuntimeError(f"Missing Android control {identifier}")


def tap(device, node):
    left, top, right, bottom = map(int, re.findall(r"\d+", node.get("bounds")))
    adb(device, "shell", "input", "tap", str((left + right) // 2), str((top + bottom) // 2))


def photo_thumbnail(device):
    node = element(device, "icon_thumbnail")
    if "providers.media" not in node.get("package", ""):
        raise RuntimeError("Expected the system photo picker")
    return node


def runtime(device):
    raw = adb(device, "shell", "dumpsys", "activity", "service", PACKAGE + "/app.uniclipboard.engine.EngineBridgeService")
    match = re.search(rb"(?m)^\s*unic.runtime=(active|suspended)\s*$", raw)
    if not match:
        raise RuntimeError("Android development runtime unavailable")
    return match[1].decode()


def choose(device, mode, directory, row):
    """Select once, without any manual Send to action. Require an empty test photo library at setup."""
    verify_virtual_device("android", device, require_ready=True)
    for ident in ("home-add-fab", "home-add-image"):
        node = element(device, ident)
        if node.get("package") != PACKAGE:
            raise RuntimeError("Wrong Android app")
        tap(device, node)
    thumbnail = photo_thumbnail(device)
    if mode == "resume":
        # A translucent picker can keep the main Activity started. Force a
        # real lifecycle stop before returning to that same picker task.
        adb(device, "shell", "input", "keyevent", "HOME")
        deadline = time.monotonic() + 10
        while runtime(device) != "suspended":
            if time.monotonic() >= deadline:
                raise RuntimeError("Expected suspension with background auto-sync off")
            time.sleep(0.2)
        adb(device, "shell", "input", "keyevent", "KEYCODE_APP_SWITCH")
        recent = element(device, "snapshot")
        if recent.get("package") not in ("com.google.android.apps.nexuslauncher", "com.android.launcher3"):
            raise RuntimeError("Unverified recent task")
        tap(device, recent)
        thumbnail = photo_thumbnail(device)
    row["runtime_at_pick"] = runtime(device)
    (directory / "photo-picker.png").write_bytes(adb(device, "exec-out", "screencap", "-p"))
    started = time.monotonic()
    tap(device, thumbnail)
    if mode == "offline":
        return started
    if element(device, "home-add-fab").get("package") != PACKAGE:
        raise RuntimeError("Android did not return to Home")
    return started


def media_empty(device):
    rows = adb(device, "shell", "content", "query", "--uri", MEDIA, "--projection", "_id")
    if b"No result found." not in rows:
        raise RuntimeError("Use an isolated emulator with an empty photo library")


def sender_rows(device):
    # The caller supplied a clean shell and one isolated receiver. Only
    # inspect metadata and never store UI trees, content or device IDs.
    query = ("SELECT i.kind,i.sync_state,p.size,t.receipt_stage FROM clip_items i "
             "JOIN clip_item_parts p ON i.seq=p.item_seq "
             "LEFT JOIN clip_item_sync_targets t ON t.item_seq=i.seq ORDER BY i.seq")
    uid = adb(device, "shell", "cmd", "package", "list", "packages", "-U", PACKAGE).decode().strip()
    match = re.fullmatch(r"package:" + re.escape(PACKAGE) + r" uid:(\d+)", uid)
    if not match or int(match[1]) < 10000:
        raise RuntimeError("Unverified Android shell UID")
    db = f"/data/user/0/{PACKAGE}/files/unic-v2/unic.db"
    result = adb(device, "shell", f"su {match[1]} sqlite3 -readonly {db} '{query}'")
    return result.decode().strip().splitlines()


def verify_sender(device, row, directory):
    if sender_rows(device) != [f"files|sent|{row['fixture_bytes']}|remote_received"]:
        raise RuntimeError("Expected one original file and one verified device receipt")
    row["sender_receipt"] = "remote_received"
    (directory / "android-after.png").write_bytes(adb(device, "exec-out", "screencap", "-p"))


def verify_saved_only(device, row, directory, before):
    action = element(device, "snackbar-action")
    (directory / "saved-only.png").write_bytes(adb(device, "exec-out", "screencap", "-p"))
    if action.get("package") != PACKAGE or action.get("content-desc") not in ("Send to", "发送到"):
        raise RuntimeError("Expected Send to for the saved photo")
    tap(device, action)
    close = element(device, "send-close")
    if close.get("package") != PACKAGE:
        raise RuntimeError("Missing Android send sheet")
    tap(device, close)
    element(device, "home-add-fab")
    if sender_rows(device) != before + [f"files|not_requested|{row['fixture_bytes']}|"]:
        raise RuntimeError("Opening Send to must preserve one unsent file and no new target")
    row["saved_only_send_sheet"] = True


def wait_for_offline(device):
    # A stopped receiver can still have a live route on the sender. Such a
    # send may legitimately queue and fail. Wait for the sender's observation.
    tap(device, element(device, "main-tab-Devices"))
    element(device, "offline device", text=("Offline", "离线"), timeout=65)
    tap(device, element(device, "main-tab-Clipboard"))
    element(device, "home-add-fab")


def deliver(device, mode, source, directory, row, check_receiver):
    """Keep the provider URI alive until the recipient and sender checks finish."""
    verify_virtual_device("android", device, require_ready=True)
    media_empty(device)
    if not re.fullmatch(r"[a-zA-Z0-9_-]+\.(png|jpeg|jpg)", source.name):
        raise RuntimeError("Expected a generated photo fixture name")
    remote = f"/sdcard/Pictures/unic-{source.name}"
    adb(device, "shell", "test", "!", "-e", remote)
    row["album"] = mode
    row["stage"] = "photo-picker"
    try:
        if mode == "offline":
            wait_for_offline(device)
            row["receiver_offline_on_sender"] = True
        adb(device, "push", str(source), remote)
        adb(device, "shell", "am", "broadcast", "-a", "android.intent.action.MEDIA_SCANNER_SCAN_FILE",
            "-d", "file://" + remote)
        deadline = time.monotonic() + 10
        while True:
            rows = adb(device, "shell", "content", "query", "--uri", MEDIA, "--projection", "_id:_display_name")
            if re.fullmatch(rb"Row: 0 _id=(\d+), _display_name=" + re.escape(("unic-" + source.name).encode()), rows.strip()):
                break
            if time.monotonic() >= deadline:
                raise RuntimeError("Expected only the injected Android photo")
            time.sleep(0.2)
        if mode == "offline":
            before = sender_rows(device)
            choose(device, mode, directory, row)
            verify_saved_only(device, row, directory, before)
            row["stage"] = "complete"
            return
        started = choose(device, mode, directory, row)
        row["stage"] = "delivery"
        check_receiver(started)
        row["stage"] = "receipt"
        verify_sender(device, row, directory)
        row["stage"] = "complete"
    finally:
        failed = sys.exc_info()[0] is not None
        try:
            adb(device, "shell", "rm", "-f", remote)
            adb(device, "shell", "am", "broadcast", "-a", "android.intent.action.MEDIA_SCANNER_SCAN_FILE",
                "-d", "file://" + remote)
            row["android_fixture_removed"] = True
        except (OSError, subprocess.SubprocessError):
            row["android_fixture_removed"] = False
            if not failed:
                raise RuntimeError("Android photo cleanup failed") from None
