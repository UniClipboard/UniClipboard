#!/usr/bin/env bash
# Only use a dedicated, disposable Android emulator with clipboard sharing disabled.
set -euo pipefail
serial=${1:?emulator serial}
packages=${2:?directory with CI APKs and source receipt}
out=${3:?new result directory}
device() { adb -s "$serial" "$@"; }
[[ "$serial" =~ ^emulator-[0-9]+$ && $(device shell getprop ro.kernel.qemu | tr -d '\r') == 1 ]]
[[ ! -e "$out" ]]
mkdir -p "$out"
pkg=app.uniclipboard.android.dev
pages=$(device shell getconf PAGE_SIZE | tr -d '\r')
[[ $pages == 4096 || $pages == 16384 ]]
(cd "$packages" && sha256sum unic-{debug,tests,native}.apk) > "$out/apks.sha256"
receipt() {
  "${PYTHON:-python3}" - "$packages/android-native-source.json" "$1" "$pages" > "$out/receipt.json" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    print(json.dumps(dict(json.load(f), status=sys.argv[2], pageSize=int(sys.argv[3]))))
PY
}
receipt failed
device install -r "$packages/unic-debug.apk"
device install -r "$packages/unic-tests.apk"
# Preserve the first failure before installing the minified APK.
device shell am instrument -w -r "$pkg.test/androidx.test.runner.AndroidJUnitRunner" | tee "$out/instrumentation.txt"
if ! "${PYTHON:-python3}" "$(dirname "$0")/android_ui_gate.py" "$out/instrumentation.txt"; then
  if device shell run-as "$pkg" test -d files/ui-gate; then
    device exec-out run-as "$pkg" tar -C files -cf - ui-gate > "$out/ui-gate.tar"
  fi
  exit 1
fi

# Exercise the minified app through the public intent and observe the Engine result in Compose.
device shell am force-stop "$pkg"
device install -r "$packages/unic-native.apk"
fixture="native-share-$(date +%s)"
device shell am start -W -a android.intent.action.SEND -t text/plain \
  --es android.intent.extra.TEXT "$fixture" -n "$pkg/app.uniclipboard.engine.HomeActivity"
for attempt in {1..12}; do
  if device exec-out uiautomator dump /dev/tty | grep -F "$fixture" >/dev/null; then
    device exec-out screencap -p > "$out/share.png"
    receipt passed
    exit 0
  fi
  sleep 1
done
echo 'The shared text did not appear in the native app' >&2
exit 1
