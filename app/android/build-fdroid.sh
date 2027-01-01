#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"
export UNIC_FDROID=1 PYTHONDONTWRITEBYTECODE=1
export UNIC_MOBILE_VARIANT=production UNIC_MOBILE_RELEASE_PLATFORM=android
GOTOOLCHAIN="go$(awk '/^go / { print $2; exit }' ../../bindings/go.mod)"
export GOTOOLCHAIN
export ANDROID_NDK_HOME="${ANDROID_HOME:?Set ANDROID_HOME to your Android SDK}/ndk/27.1.12297006"
UNIC_ANDROID_ABI_TARGETS=android/arm64 bash ../../bindings/scripts/build-mobile.sh

# F-Droid removes the binary wrapper when preparing the source tree.
gradle_cmd=(gradle)
if [[ -f gradle/wrapper/gradle-wrapper.jar ]]; then gradle_cmd=(sh gradlew); fi
"${gradle_cmd[@]}" assembleRelease -PunicChannel=fdroid -PunicAbiFilters=arm64-v8a
