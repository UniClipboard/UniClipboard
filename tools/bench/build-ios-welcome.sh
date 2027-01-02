#!/bin/bash
set -euo pipefail
src=$(cd "$1" && pwd -P)
derived=$2
[[ "$derived" = /* && "$(git -C "$src" rev-parse --show-toplevel)" = "$src" ]]
cd "$src"
commit=$(git rev-parse HEAD)
[[ -z "$(git status --porcelain)" ]]
export UNIC_MOBILE_RELEASE_PLATFORM=ios UNIC_MOBILE_VARIANT=test
./bindings/scripts/build-mobile.sh
if [[ -d app/ios/Unic.xcodeproj ]]; then
    scheme=Unic
    project=(-project app/ios/Unic.xcodeproj)
else
    scheme=UniClipboardUIShell
    project=(-workspace app/expo/ios/UniClipboardUIShell.xcworkspace)
    (cd app/expo && npm ci && node_modules/.bin/expo prebuild --platform ios --no-install && cd ios && pod install)
fi
xcodebuild "${project[@]}" -scheme "$scheme" -configuration Release \
    -destination 'generic/platform=iOS Simulator' -derivedDataPath "$derived" \
    ARCHS=arm64 ONLY_ACTIVE_ARCH=YES CODE_SIGN_IDENTITY=- build
[[ "$commit" = "$(git rev-parse HEAD)" && -z "$(git status --porcelain)" ]]
app="$derived/Build/Products/Release-iphonesimulator/$scheme.app"
codesign --verify "$app"
digest=$(shasum -a 256 "$app/$scheme" | cut -d' ' -f1)
printf '{"commit":"%s","worktreeSha256":null,"configuration":"Release","sha256":"%s"}\n' \
    "$commit" "$digest" > "$app.json"
echo "$app"
