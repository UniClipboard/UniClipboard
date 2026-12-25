#!/usr/bin/env bash
set -euo pipefail

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "error: make run-ios requires macOS with Xcode and iOS Simulator." >&2
  exit 1
fi

for cmd in xcrun xcodebuild node npm python3; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "error: required command not found: $cmd" >&2
    exit 1
  fi
done

ROOT_DIR="$(cd "$(dirname "$0")/../.." && pwd)"
EXPO_DIR="$ROOT_DIR/app/expo"
IOS_DIR="$EXPO_DIR/ios"
DERIVED_DATA="${IOS_DERIVED_DATA:-$ROOT_DIR/.cache/ios-sim/DerivedData}"
CONFIGURATION="${IOS_CONFIGURATION:-Release}"
SKIP_GO_BUILD="${IOS_SKIP_GO_BUILD:-0}"
FORCE_PREBUILD="${IOS_PREBUILD:-0}"
OPEN_SIMULATOR="${IOS_OPEN_SIMULATOR:-1}"
SCHEME="UniClipboardUIShell"
BUNDLE_ID="app.uniclipboard.UniClipboard.dev"
XCFRAMEWORK="$EXPO_DIR/modules/unic-engine/ios/Frameworks/UnicCore.xcframework"

# 1. Pick or reuse an available iOS Simulator.
pick_simulator() {
  xcrun simctl list devices available -j | python3 -c '
import json, re, sys

want_udid = sys.argv[1].strip()
want_name = sys.argv[2].strip()
data = json.load(sys.stdin).get("devices", {})

def runtime_key(rt):
    nums = [int(x) for x in re.findall(r"\d+", rt)]
    return tuple(nums) if nums else (0,)

candidates = []
for rt, devs in data.items():
    if "SimRuntime.iOS" not in rt:
        continue
    for d in devs:
        if not d.get("isAvailable", True):
            continue
        name = d.get("name", "")
        udid = d.get("udid", "")
        state = d.get("state", "")
        if want_udid and udid == want_udid:
            print(f"{udid}\t{name}\t{state}")
            sys.exit(0)
        if want_name and name == want_name:
            candidates.append((1 if state == "Booted" else 0, runtime_key(rt), udid, name, state))
        elif not want_udid and not want_name and "iPhone" in name:
            is_pro = 1 if "Pro" in name else 0
            candidates.append((1 if state == "Booted" else 0, runtime_key(rt), is_pro, udid, name, state))

if not candidates:
    sys.exit(1)

candidates.sort(reverse=True)
best = candidates[0]
if want_name:
    _, _, udid, name, state = best
else:
    _, _, _, udid, name, state = best
print(f"{udid}\t{name}\t{state}")
' "${IOS_SIM_UDID:-}" "${IOS_SIM_DEVICE:-}"
}

SIM_INFO="$(pick_simulator || true)"
if [[ -z "$SIM_INFO" ]]; then
  echo "error: no matching available iOS Simulator found (IOS_SIM_UDID=${IOS_SIM_UDID:-}, IOS_SIM_DEVICE=${IOS_SIM_DEVICE:-})." >&2
  echo "Run 'xcrun simctl list devices available' to inspect installed simulators." >&2
  exit 1
fi

IFS=$'\t' read -r SIM_UDID SIM_NAME SIM_STATE <<< "$SIM_INFO"
echo "==> Target iOS Simulator: $SIM_NAME ($SIM_UDID) [$SIM_STATE]"

if [[ "$SIM_STATE" != "Booted" ]]; then
  echo "==> Booting simulator $SIM_NAME ($SIM_UDID)..."
  xcrun simctl boot "$SIM_UDID" || true
fi
xcrun simctl bootstatus "$SIM_UDID" -b

if [[ "$OPEN_SIMULATOR" != "0" ]]; then
  open -a Simulator --args -CurrentDeviceUDID "$SIM_UDID" >/dev/null 2>&1 || true
fi

# 2. Ensure Expo JS dependencies exist.
if [[ ! -d "$EXPO_DIR/node_modules" ]]; then
  echo "==> Installing Expo dependencies (npm ci)..."
  (cd "$EXPO_DIR" && npm ci)
fi

# 3. Build current Go UnicCore.xcframework for iOS.
if [[ "$SKIP_GO_BUILD" == "1" && -d "$XCFRAMEWORK" ]]; then
  echo "==> Skipping Go XCFramework build (IOS_SKIP_GO_BUILD=1)"
else
  echo "==> Building Go UnicCore.xcframework from current workspace..."
  UNIC_MOBILE_RELEASE_PLATFORM=ios bash "$ROOT_DIR/bindings/scripts/build-mobile.sh"
fi

# 4. Ensure iOS Xcode workspace & Pods are generated and up to date.
if ! grep -Fq "PRODUCT_BUNDLE_IDENTIFIER = $BUNDLE_ID;" "$IOS_DIR/$SCHEME.xcodeproj/project.pbxproj" 2>/dev/null; then
  FORCE_PREBUILD=1
fi
if [[ "$FORCE_PREBUILD" == "1" ]]; then
  echo "==> Running expo prebuild for iOS..."
  (cd "$EXPO_DIR" && npx expo prebuild --platform ios --no-install)
fi

if [[ "$FORCE_PREBUILD" == "1" || ! -d "$IOS_DIR/$SCHEME.xcworkspace" || ! -f "$IOS_DIR/Podfile.lock" ]]; then
  if ! command -v pod >/dev/null 2>&1; then
    echo "error: CocoaPods ('pod') is required to generate $SCHEME.xcworkspace." >&2
    exit 1
  fi
  echo "==> Running pod install in $IOS_DIR..."
  (cd "$IOS_DIR" && pod install)
fi

# 5. Build the current app bundle for the target simulator.
mkdir -p "$DERIVED_DATA"
echo "==> Building $SCHEME ($CONFIGURATION) for iOS Simulator..."
(
  cd "$IOS_DIR"
  xcodebuild \
    -workspace "$SCHEME.xcworkspace" \
    -scheme "$SCHEME" \
    -configuration "$CONFIGURATION" \
    -sdk iphonesimulator \
    -destination "id=$SIM_UDID" \
    -derivedDataPath "$DERIVED_DATA" \
    -xcconfig "$EXPO_DIR/ios-cache.xcconfig" \
    CODE_SIGNING_ALLOWED=NO \
    build
)

APP_PATH="$DERIVED_DATA/Build/Products/${CONFIGURATION}-iphonesimulator/${SCHEME}.app"
if [[ ! -d "$APP_PATH" ]]; then
  echo "error: built app bundle not found at $APP_PATH" >&2
  exit 1
fi

if [[ "$(plutil -extract CFBundleIdentifier raw "$APP_PATH/Info.plist")" != "$BUNDLE_ID" ]]; then
  echo "error: expected the iOS development bundle $BUNDLE_ID" >&2
  exit 1
fi

# 6. Install and launch the freshly built app on the simulator.
echo "==> Installing $APP_PATH onto $SIM_NAME ($SIM_UDID)..."
xcrun simctl terminate "$SIM_UDID" "$BUNDLE_ID" >/dev/null 2>&1 || true
xcrun simctl install "$SIM_UDID" "$APP_PATH"

echo "==> Launching $BUNDLE_ID on $SIM_NAME..."
xcrun simctl launch "$SIM_UDID" "$BUNDLE_ID"

echo ""
echo "Ready: $BUNDLE_ID ($CONFIGURATION) installed and launched on $SIM_NAME ($SIM_UDID)."
echo "Tips:"
echo "  - Skip Go rebuild on JS/Swift-only edits: make run-ios IOS_SKIP_GO_BUILD=1"
echo "  - Pick a specific simulator:              make run-ios IOS_SIM_DEVICE=\"iPhone 17 Pro\""
echo "  - Force prebuild + pod install:           make run-ios IOS_PREBUILD=1"
