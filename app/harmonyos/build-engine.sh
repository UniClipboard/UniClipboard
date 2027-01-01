#!/bin/bash
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
"$here/scripts/prepare-ui.sh" "$here"
cd -P "$here/../../bindings"
: "${OHOS_GO:?Set OHOS_GO to the OpenHarmony Go executable}"
sdk=${OHOS_SDK:-"${DEVECO_SDK_HOME:-/Applications/DevEco-Studio.app/Contents/sdk}/default/openharmony"}
native="$sdk/native"
export GOOS=openharmony GOARCH=arm64 CGO_ENABLED=1 GOTOOLCHAIN=local
export CC="\"$native/llvm/bin/clang\" --target=aarch64-linux-ohos \"--sysroot=$native/sysroot\" -D__MUSL__"
out="$here/entry/libs/arm64-v8a"
include="$here/entry/src/main/cpp/generated"
mkdir -p "$out" "$include"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
"$OHOS_GO" build -mod=readonly -buildmode=c-shared -trimpath \
  -ldflags='-s -w -extldflags=-Wl,-soname,libunic_engine.so' -o "$tmp/libunic_engine.so" ./harmony
cp "$tmp/libunic_engine.so" "$out/"
cp "$tmp/libunic_engine.h" "$include/"
