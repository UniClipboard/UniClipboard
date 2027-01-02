#!/bin/bash
set -euo pipefail
cd "$1"
out=$2
[[ "$out" = /* && ! -e "$out" && ! -e "$out.json" ]]
commit=$(git rev-parse HEAD)
[[ -z "$(git status --porcelain)" ]]
export UNIC_MOBILE_VARIANT=test UNIC_MOBILE_RELEASE_PLATFORM=android
export UNIC_ANDROID_ABI_TARGETS=android/arm64
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/27.1.12297006"
bash bindings/scripts/build-mobile.sh
sh app/android/gradlew -p app/android assembleRelease
[[ -z "$(git status --porcelain)" && "$commit" = "$(git rev-parse HEAD)" ]]
cp app/android/build/outputs/apk/release/unic-android-release.apk "$out"
printf '{"commit":"%s","configuration":"Release","worktreeSha256":null,"sha256":"%s"}\n' \
  "$commit" "$(shasum -a 256 "$out" | cut -d' ' -f1)" >"$out.json"
