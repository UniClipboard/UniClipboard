#!/usr/bin/env bash
set -euo pipefail

EXPO_DIR="$(cd "$(dirname "$0")/.." && pwd)"
ROOT_DIR="$(cd "$EXPO_DIR/../.." && pwd)"
PHASE="${1:-all}"

case "$PHASE" in all|prepare|assemble) ;; *)
  echo 'usage: build-fdroid-android.sh [prepare|assemble]' >&2
  exit 2
esac
if [[ "$(node --version)" != "v$(<"$EXPO_DIR/.nvmrc")" ]]; then
  echo 'error: use the Node version in app/expo/.nvmrc' >&2
  exit 1
fi

export EXPO_NO_TELEMETRY=1 EXPO_PUBLIC_UNIC_FDROID=1 PYTHONDONTWRITEBYTECODE=1
export UNIC_MOBILE_VARIANT=production UNIC_MOBILE_RELEASE_PLATFORM=android

if [[ $PHASE != assemble ]]; then
  (
    cd "$EXPO_DIR"
    npm ci --no-audit --no-fund
    patch -F 0 -p1 -d node_modules/expo-application < patches/expo-application-57.0.3-fdroid.patch
    patch -F 0 -p1 -d node_modules < patches/fdroid-android-maven.patch
    node scripts/prepare-fdroid-expo.cjs
    CI=1 npx --no-install expo prebuild --platform android --no-install --clean
  )
fi

if [[ $PHASE != prepare ]]; then
  cd "$EXPO_DIR/android"
  if ! grep -Fq "expoAutolinking.exclude = ['expo-camera']" settings.gradle; then
    echo 'error: run the F-Droid prepare phase before assembling' >&2
    exit 1
  fi

  export GOTOOLCHAIN="go$(awk '/^go / { print $2; exit }' "$ROOT_DIR/bindings/go.mod")"
  export ANDROID_NDK_HOME="${ANDROID_HOME:?Set ANDROID_HOME to your Android SDK}/ndk/27.1.12297006"
  UNIC_ANDROID_ABI_TARGETS=android/arm64 "$ROOT_DIR/bindings/scripts/build-mobile.sh"
  if [[ -x ./gradlew && -f ./gradle/wrapper/gradle-wrapper.jar ]]; then
    gradle=./gradlew
  else
    gradle=gradle
  fi
  "$gradle" :app:assembleRelease \
    -PreactNativeArchitectures=arm64-v8a \
    -PunicAbiFilters=arm64-v8a \
    -Pexpo.useLegacyPackaging=true \
    -Pandroid.enableBundleCompression=true
  echo "$EXPO_DIR/android/app/build/outputs/apk/release/app-release-unsigned.apk"
fi
