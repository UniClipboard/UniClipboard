#!/usr/bin/env bash
set -euo pipefail

source_dir=$(cd "$(dirname "$0")" && pwd)
output_dir=$1
sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Library/Android/sdk}}
build_tools=${ANDROID_BUILD_TOOLS:-$sdk/build-tools/36.0.0}
platform=${ANDROID_PLATFORM_JAR:-$sdk/platforms/android-36/android.jar}

mkdir -p "$output_dir/classes" "$output_dir/dex"
javac --release 8 -classpath "$platform" -d "$output_dir/classes" \
  "$source_dir/ClipboardFixture.java" "$source_dir/ImageProvider.java"
"$build_tools/d8" --min-api 24 --output "$output_dir/dex" \
  "$output_dir/classes/app/uniclipboard/e2e/clipboard/ClipboardFixture.class" \
  "$output_dir/classes/app/uniclipboard/e2e/clipboard/ImageProvider.class"
assets_dir="$output_dir/assets"
mkdir -p "$assets_dir"
cp "$source_dir/../../../../../engine/testdata/original-image-v2/source.png" "$assets_dir/"
cp "$source_dir/../../../../../engine/testdata/original-image-v2/animation.webp" "$assets_dir/"
cp "$source_dir/../../../../../engine/testdata/original-image-v2/animation.gif" "$assets_dir/"
cp "$source_dir/../../../../../engine/testdata/original-image-v2/still.heic" "$assets_dir/"
cp "$source_dir/../../../../../engine/testdata/original-image-v2/still.heif" "$assets_dir/"
cp "$source_dir/images/source.jpg" "$source_dir/images/source.tiff" "$assets_dir/"
cp "$source_dir/images/still-alt.heif" "$assets_dir/"
cp "$source_dir/images/still-alt2.heif" "$assets_dir/"
cp "$source_dir/images/still-alt3.heif" "$assets_dir/"
cp "$source_dir/images/still-alt4.heif" "$assets_dir/"
cp "$source_dir/images/still-alt5.heif" "$assets_dir/"
cp "$source_dir/images/still-alt6.heif" "$assets_dir/"
"$build_tools/aapt2" link -o "$output_dir/fixture-unsigned.apk" \
  --manifest "$source_dir/AndroidManifest.xml" -I "$platform" -A "$assets_dir"
zip -jq "$output_dir/fixture-unsigned.apk" "$output_dir/dex/classes.dex"
"$build_tools/zipalign" -f 4 "$output_dir/fixture-unsigned.apk" "$output_dir/fixture-aligned.apk"
if [[ ! -f "$output_dir/fixture.keystore" ]]; then
  keytool -genkeypair -keystore "$output_dir/fixture.keystore" \
    -storepass fixture-test -keypass fixture-test -alias fixture \
    -keyalg RSA -validity 2 -dname 'CN=Disposable Unic E2E Fixture'
fi
"$build_tools/apksigner" sign --ks "$output_dir/fixture.keystore" \
  --ks-pass pass:fixture-test --out "$output_dir/ClipboardFixture.apk" \
  "$output_dir/fixture-aligned.apk"
