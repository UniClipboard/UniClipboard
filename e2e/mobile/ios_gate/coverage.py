"""Join direct SwiftUI bindings to the ordered native replay and its return targets."""

import re
from collections import Counter
from pathlib import Path

SOURCE = Path(__file__).resolve().parents[3] / "app/ios/Unic"

# Each key identifies one SwiftUI declaration. Both history content kinds
# traverse the same navigation binding and exercise different descendants.
PRESENTATIONS = {
    "Cloud.sheet.confirmation": ("settings-account", "account-confirm"),
    "Preferences.sheet.guide": ("settings-clipboard", "paste-guide"),
    "NetworkPage.navigationDestination.cloud": ("settings-network", "network-cloud"),
    "NetworkPage.sheet.editing": ("settings-network", "network-edit"),
    "SettingsGuide.sheet.showing": ("settings-share", "share-guide"),
    "RootSettings.sheet.sharingReport": ("settings-diagnostics", "support"),
    "Devices.sheet.review": ("overview", "device-review"),
    "Devices.sheet.pairing": ("overview", "pairing"),
    "NearbyDevices.sheet.review": ("pairing", "nearby-review"),
    "Chrome.sheet.showingTransfers": ("history", "transfers"),
    "UnicApp.sheet.incoming": ("history", "incoming"),
    "History.sheet.sending": ("history", "history-send"),
    "History.sheet.editor": ("history", "history-tags"),
    "History.navigationDestination.picker": ("history", "history-words"),
    "HistoryPresentation.navigationDestination.presented": ("history", "phone-detail", "image-detail"),
    "Detail.sheet.sending": ("phone-detail", "detail-send"),
    "Detail.sheet.tagging": ("phone-detail", "detail-tags"),
    "Detail.navigationDestination.selectingText": ("phone-detail", "detail-words"),
    "Media.fullScreenCover.fullScreen": ("image-detail", "zoom"),
    "History.sheet.workspace": ("history", "tablet-detail"),
    "Welcome.sheet.showKeyboard": ("welcome", "welcome-keyboard"),
}
PARENTS = {route: parent for parent, *routes in PRESENTATIONS.values() for route in routes}


def presentations(file):
    source = file.read_text()
    for match in re.finditer(r"\.(sheet|popover|fullScreenCover|navigationDestination)\s*\(", source):
        args = source[match.end():].lstrip()
        if file.stem == "RootSettings" and args.startswith("for: Destination.self"):
            continue
        bound = re.match(r"(?:item|isPresented):\s*(?:Binding\(get:\s*\{\s*|\$(?:\w+\.)?)(\w+)", args)
        owner = file.stem
        if owner == "Devices" and "struct NearbyDevices:" in source[:match.start()]:
            owner = "NearbyDevices"
        yield ".".join((owner, match[1], bound[1] if bound else "unregistered"))


if __name__ == "__main__":
    expected = Counter(PRESENTATIONS.keys())
    found = Counter(key for file in SOURCE.rglob("*.swift") for key in presentations(file))
    if expected != found:
        raise SystemExit(f"Review iOS pixel scenes. New {found - expected}. Retired {expected - found}")
    driver = (SOURCE.parent / "Tests/PixelScenes.swift").read_text()
    for key, (_, *routes) in PRESENTATIONS.items():
        owner = key.split(".")[0]
        source = (SOURCE / (("Devices" if owner == "NearbyDevices" else owner) + ".swift")).read_text()
        for route in routes:
            if f'"{route}"' not in source or f'"{route}"' not in driver:
                raise SystemExit(f"Missing iOS destination or driver for {route}")
    print(f"iOS direct presentations requiring replay: {found.total()} across {len(PARENTS)} scenes")
