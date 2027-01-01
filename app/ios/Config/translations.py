"""Compile the mobile JSON namespaces into iOS string tables."""
import json
import os
import plistlib
from pathlib import Path


def strings(values, prefix):
    for name, value in values.items():
        key = f"{prefix}.{name}"
        if isinstance(value, dict):
            yield from strings(value, key)
        elif isinstance(value, str):
            yield key, value


root = Path(os.environ["SRCROOT"]).parent / "mobile/locales"
output = Path(os.environ["TARGET_BUILD_DIR"]) / os.environ["UNLOCALIZED_RESOURCES_FOLDER_PATH"]
for locale in ("en", "de", "ru", "pt-BR", "zh-Hans"):
    folder = root / ("zh" if locale == "zh-Hans" else locale)
    table = {}
    for file in sorted(folder.glob("*.json")):
        table.update(strings(json.loads(file.read_text(encoding="utf-8")), file.stem))
    if "home.nav.clipboard" not in table:
        raise ValueError(f"Incomplete translation set for {locale}")
    # Transfer actions and states already translated in the shared namespaces.
    # Prefer a dedicated translation wherever one exists.
    for key, source in {
        "copyAction": "common.action.copy",
        "copiedAction": "home.card.copied",
        "retryAction": "common.action.retry",
        "fromDevice": "home.detail.fromDevice",
        "targetSent": "history.delivery.delivered",
        "targetRelayStored": "share.send.targetState.relay_stored",
        "targetQueued": "share.send.targetState.queued",
        "targetFailed": "history.transferQueue.status.failed",
    }.items():
        table.setdefault(f"history.transfer.{key}", table[source])
    dest = output / f"{locale}.lproj"
    dest.mkdir(parents=True, exist_ok=True)
    (dest / "Mobile.strings").write_bytes(plistlib.dumps(table, fmt=plistlib.FMT_BINARY))
