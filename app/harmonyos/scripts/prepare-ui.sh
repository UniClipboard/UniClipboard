#!/bin/bash
# Compile the HarmonyOS UI helpers and artwork.
set -euo pipefail
shared=$(cd "$(dirname "$0")/../shared" && pwd)
main="$1/entry/src/main"
mkdir -p "$main/ets/shared"
cp "$shared"/{fingerprintCat,catPixels}.ts "$main/ets/shared/"
cp "$shared/icon.png" "$main/resources/base/media/unic_mark.png"
cp "$shared"/{wordSelection,pullToDismiss,domainColor,floatingBarScroll}.ts "$main/ets/shared/"
