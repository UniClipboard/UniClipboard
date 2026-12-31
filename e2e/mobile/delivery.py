"""Cross-app delivery selectors and evidence shared by the runner and replay."""

from .driver import REPO

# Pinned first-frame RGBA8 digests for the repository's opaque 64x64 fixtures.
# Do not derive expected pixels from the received or pasted image.
ORIGINALS = REPO / "engine/testdata/original-image-v2"
HEVC_PIXELS = "91890868f5e1eecfa72229ecdc64ed3f3ccf7425173bbee749962aad6f6d67d0"
PAINT_SAMPLES = {
    "jpeg": (REPO / "app/mobile/e2e/fixtures/android-clipboard/images/source.jpg",
             "e972a1a0ce49fbb01ef10210f182499eb3eb132e4ca724e85b45f432fd3d26d4"),
    "gif": (ORIGINALS / "animation.gif", "0bcc07de1631aa0395013f35790f719bd754f61e4bb2847a86fdc2365d3d8d63"),
    "webp": (ORIGINALS / "animation.webp", "ec2f568506199cfde2c2c9088c25ee899e5dd56f941d94aa8b4b0900eedb80e9"),
    "heic": (ORIGINALS / "still.heic", HEVC_PIXELS),
    "heif": (ORIGINALS / "still.heif", HEVC_PIXELS),
}


BASELINE_KINDS = ("text", "png")
IMAGE_FORMATS = ("tiff", "png", *PAINT_SAMPLES)


def verify_paint(row, kind):
    if (row["case_id"] != f"ios-{kind}" or row["stage"] != "complete"
            or not row["paint"]["ok"] or row["received_mime"] != f"image/{kind}"
            or row["recv_delta"] != 1 or row["history_delta"] != 1
            or row["exported_sha256"] != row["fixture_sha256"]
            or row["paint_dims"] != row["fixture_dims"]
            or row["paint_rgba_sha256"] != row["fixture_rgba_sha256"]):
        raise RuntimeError("Missing or inconsistent Paint observation")
