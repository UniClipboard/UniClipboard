#!/bin/bash
# Compile the same pixel renderer and device identity mapping as Expo.
set -euo pipefail
expo=$(cd "$(dirname "$0")/../../expo" && pwd)
main="$1/entry/src/main"
mkdir -p "$main/ets/shared"
cp "$expo"/src/screens/pairing/{fingerprintCat,catPixels}.ts "$main/ets/shared/"
cp "$expo/assets/icon.png" "$main/resources/base/media/unic_mark.png"
cp "$expo/src/utils/wordSelection.ts" "$expo/src/utils/pullToDismiss.ts" "$expo/src/utils/domainColor.ts" "$expo/src/navigation/floatingBarScroll.ts" "$main/ets/shared/"
