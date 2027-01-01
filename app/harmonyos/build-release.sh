#!/bin/bash
# Build only the native client. Keep the emulator project and its identity intact.
set -euo pipefail
cd "$(dirname "$0")"
version=${1:?Expected version name}
code=${2:?Expected version code}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && $code =~ ^[1-9][0-9]{0,9}$ && $code -le 2147483647 ]]
./build-engine.sh
mkdir -p build
work=$(mktemp -d "$PWD/build/release.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
cp -R AppScope hvigor hvigorfile.ts build-profile.json5 oh-package.json5 "$work/"
mkdir "$work/entry"
cp -R entry/{src,libs,build-profile.json5,hvigorfile.ts,oh-package.json5} "$work/entry/"
jq --arg version "$version" --argjson code "$code" '
  .app |= (.bundleName="app.uniclipboard.huawei" | .versionName=$version | .versionCode=$code)
' AppScope/app.json5 > "$work/AppScope/app.json5"
(
  cd "$work"
  ohpm install --all
  hvigorw --mode project -p product=default -p buildMode=release assembleApp --no-daemon
)
cp "$work"/build/outputs/default/*-unsigned.app "build/Unic-$version-$code-unsigned.app"
