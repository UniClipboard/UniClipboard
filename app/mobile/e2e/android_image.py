"""Image fixtures and independent history reads for disposable Android emulators."""
import pathlib
import shlex
import subprocess

from mobile.driver import APP_IDS

APP_ID = APP_IDS["android"]
ROOT = pathlib.Path(__file__).resolve().parents[3]
DB = f"/data/user/0/{APP_ID}/files/unic-v2/unic.db"
HISTORY = f"/data/user/0/{APP_ID}/files/unic-v2/history"
BASE = ROOT / "engine/testdata/original-image-v2"
IMAGES = pathlib.Path(__file__).resolve().parent / "fixtures/android-clipboard/images"
CASES = {
    "png": ("source.png", "image/png", BASE / "source.png"),
    "jpeg": ("source.jpg", "image/jpeg", IMAGES / "source.jpg"),
    "tiff": ("source.tiff", "image/tiff", IMAGES / "source.tiff"),
    "webp": ("animation.webp", "image/webp", BASE / "animation.webp"),
    "gif": ("animation.gif", "image/gif", BASE / "animation.gif"),
    "heic": ("still.heic", "image/heic", BASE / "still.heic"),
    "heif": ("still.heif", "image/heif", BASE / "still.heif"),
    "heif_alt": ("still-alt.heif", "image/heif", IMAGES / "still-alt.heif"),
    "heif_alt2": ("still-alt2.heif", "image/heif", IMAGES / "still-alt2.heif"),
    "heif_alt3": ("still-alt3.heif", "image/heif", IMAGES / "still-alt3.heif"),
    "heif_alt4": ("still-alt4.heif", "image/heif", IMAGES / "still-alt4.heif"),
    "heif_alt5": ("still-alt5.heif", "image/heif", IMAGES / "still-alt5.heif"),
    "heif_alt6": ("still-alt6.heif", "image/heif", IMAGES / "still-alt6.heif"),
}


def adb(device, *args, timeout=30):
    result = subprocess.run(["adb", "-s", device, *args], capture_output=True,
                            timeout=timeout, check=True)
    return result.stdout


def sql(device, query):
    command = f"sqlite3 {shlex.quote(DB)} {shlex.quote(query)}"
    return adb(device, "shell", f"su 0 {command}").decode().strip()


def newest(device):
    row = sql(device, "SELECT i.seq,i.kind,p.kind,p.mime,p.size,hex(p.inline),p.blob FROM "
              "clip_items i JOIN clip_item_parts p ON p.item_seq=i.seq "
              "ORDER BY i.seq DESC,p.ord LIMIT 1;")
    if not row:
        return None
    seq, kind, part_kind, mime, size, inline_hex, blob = row.split("|", 6)
    return dict(seq=int(seq), kind=kind, part_kind=part_kind, mime=mime,
                size=int(size), inline_hex=inline_hex, blob=blob)
