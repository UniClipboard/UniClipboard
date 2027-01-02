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
probe=
if [[ "${3:-}" = d5 ]]; then
  host=app/android/host/src/main/java/app/uniclipboard/engine/UnicEngineHost.kt
  backup=$(mktemp)
  cp "$host" "$backup"
  trap 'cp "$backup" "$host"; rm -f "$backup"' EXIT
  python3 - "$host" <<'PY'
import pathlib, sys
path = pathlib.Path(sys.argv[1])
source = path.read_text()
anchor = '      .put("data_dir", dataDir)'
if source.count(anchor) != 1:
    raise SystemExit("unexpected Android engine configuration")
path.write_text(source.replace(anchor, anchor + '\n      .put("derp_map_url", File(dataDir, "d5-map").readText().trim())'))
PY
  probe=',"probe":"d5-local-derp-v1"'
fi
sh app/android/gradlew -p app/android assembleRelease
if [[ -n "$probe" ]]; then
  cp "$backup" "$host"
  rm -f "$backup"
  trap - EXIT
fi
[[ -z "$(git status --porcelain)" && "$commit" = "$(git rev-parse HEAD)" ]]
cp app/android/build/outputs/apk/release/unic-android-release.apk "$out"
printf '{"commit":"%s","configuration":"Release","worktreeSha256":null,"sha256":"%s"%s}\n' \
  "$commit" "$(shasum -a 256 "$out" | cut -d' ' -f1)" "$probe" >"$out.json"
