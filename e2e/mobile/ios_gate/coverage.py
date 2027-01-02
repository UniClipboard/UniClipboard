"""Join direct SwiftUI bindings to the ordered native replay and its return targets."""

import json
import re
import subprocess
import sys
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


# A transaction that closes a sheet or changes identity owns the entire form.
# A single setting, quota refresh or report operation does not.
REVIEWED_LOCKS = {
    "Extensions/share/ShareSheet.swift:HStack:opacity:disabled&&!model.locked?0.38:1": "single share target",
    "Unic/Chrome.swift:VStack:allowsHitTesting:!shell.expanded": "expanded overlay owns navigation",
    "Unic/DeviceReview.swift:content:!verified||peer.fingerprint.isEmpty": "approval requires fingerprint review",
    "Unic/HistoryItem.swift:Group:allowsHitTesting:false": "decorative preview",
    "Unic/HistoryPresentation.swift:ZStack:allowsHitTesting:presented": "presented overlay",
    "Unic/HistoryPresentation.swift:content:allowsHitTesting:!presented": "underlying content",
    "Unic/KeyboardSetup.swift:VStack:opacity:page==step?1:0": "only the current step",
    "Unic/RootSettings.swift:Button:exporting:x2": "report and system share require exclusive presentation",
    "Unic/SupportReportSheet.swift:content:operation==.check(index)": "query button only",
    "Unic/SupportReportSheet.swift:Button:operation==.delete(index):x2": "mutually exclusive delete and retry",
    "Unic/WordPicker.swift:HStack:opacity:preview.isEmpty?0.24:1": "selection requires preview",
    "Unic/ExternalAccess.swift:Group:opacity:config==nil?0:1": "no guessed permissions",
    "Unic/Cloud.swift:Form:request==.account": "identity transaction",
    "Unic/Detail.swift:Form:busy": "submit and close tag editor",
    "Unic/DeviceReview.swift:Form:busy": "submit and dismiss review",
    "Unic/PairMethods.swift:VStack:busy": "exclusive pairing flow",
    "Unic/History.swift:HStack:selection.isEmpty": "selection actions require a selection",
    "Unic/WordPicker.swift:HStack:preview.isEmpty": "selection actions require a preview",
    "Unic/ExtensionGuides.swift:Toggle:edits.contains{$0.key==key}": "only the submitted preference",
    "Unic/ExternalAccess.swift:Group:config==nil": "initial configuration has not arrived",
    "Unic/ExternalAccess.swift:Toggle:saving==key||queued.contains{$0.key==key}": "only the submitted preference",
    "Unic/NetworkPage.swift:Toggle:login.busy": "relay login",
    "Unic/Preferences.swift:Toggle:state.sync[key]==nil": "missing preference",
}


def audit_interactions(output):
    root = SOURCE.parent
    swift = Path(subprocess.check_output(["xcrun", "-f", "swift"], text=True).strip())
    lib = swift.parent.parent / "lib/swift/host"
    files = sorted(str(file.relative_to(root)) for folder in (SOURCE, root / "Extensions")
                   for file in folder.rglob("*.swift"))
    inventory = json.loads(subprocess.check_output([
        swift, "-I", lib, "-L", lib, "-Xlinker", "-rpath", "-Xlinker", lib,
        Path(__file__).resolve().with_name("interactions.swift"), *files
    ], cwd=root))
    output.write_text(json.dumps(inventory, indent=2) + "\n")
    found = Counter(inventory["locks"])
    reviewed = Counter(REVIEWED_LOCKS.keys())
    reviewed["Unic/ExternalAccess.swift:Group:config==nil"] = 2
    reviewed["Unic/ExternalAccess.swift:Group:opacity:config==nil?0:1"] = 2
    if not inventory["actions"] or found != reviewed:
        raise SystemExit(f"Review iOS interaction scope. New {found - reviewed}. Retired {reviewed - found}")


if __name__ == "__main__":
    if len(sys.argv) == 2:
        audit_interactions(Path(sys.argv[1]))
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
