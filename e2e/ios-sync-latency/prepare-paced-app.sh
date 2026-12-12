#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 2 || "$(uname -m)" != arm64 ]]; then
  echo "Usage on Apple silicon: bash prepare-paced-app.sh SIMULATOR_APP NEW_OUTPUT_DIR" >&2
  exit 2
fi

repo_dir="$(cd "$(dirname "$0")/../.." && pwd)"
base_app="$(cd "$1" && pwd)"
if [[ "$(plutil -extract CFBundleSupportedPlatforms.0 raw "$base_app/Info.plist")" != iPhoneSimulator ]]; then
  echo "The base app must be built for iOS Simulator." >&2
  exit 2
fi
mkdir "$2"
lab_build_dir="$(cd "$2" && pwd)"
bindings_dir="$repo_dir/bindings"
go_tools="$(cd "$bindings_dir" && go env GOROOT)/bin"
export PATH="$bindings_dir/.bin:$go_tools:$PATH"
export GOWORK=off GOTOOLCHAIN=local
export TMPDIR=/private/tmp

# Add the receiver body pacer only to this simulator library.
python3 - "$repo_dir" "$lab_build_dir" <<'PY'
import json
from pathlib import Path
import sys

repo, build_dir = map(Path, sys.argv[1:])
session = repo / "internal/session"
original = session / "engine.go"
patched = build_dir / original.name
before = "\tif p.observation != nil {\n"
after = "\treader = fixturePaceBody(reader, meta.BodySize())\n" + before
source = original.read_text()
# A hybrid send streams encrypted chunks over the peer connection. This
# reader is distinct from ordinary clipboard parts and still feeds progress.
chunk = "\tbody := s.w.Body(msg.Size)\n"
if source.count(before) != 1 or source.count(chunk) != 1:
    raise SystemExit("The session body reader changed. Update the simulator fixture seam.")
source = source.replace(chunk, "\tbody := fixturePaceBody(s.w.Body(msg.Size), msg.Size)\n")
patched.write_text(source.replace(before, after))
replace = {
    str(original): str(patched),
    str(session / "fixture_body_pacing.go"): str(repo / "e2e/ios-sync-latency/lab/body_pacing.go.txt"),
}
(build_dir / "overlay.json").write_text(json.dumps({"Replace": replace}) + "\n")
PY

(
  cd "$bindings_dir"
  gomobile bind -target=iossimulator/arm64 -iosversion=16.0 -trimpath -ldflags='-s -w' \
    -overlay="$lab_build_dir/overlay.json" -o "$lab_build_dir/UnicCore.xcframework" \
    github.com/uniclipboard/unic/bindings/mobile
)

archive="$lab_build_dir/UnicCore.xcframework/ios-arm64-simulator/UnicCore.framework/UnicCore"
test -f "$archive"
lab_app="$lab_build_dir/$(basename "$base_app")"
ditto "$base_app" "$lab_app"
framework="$lab_app/Frameworks/UnicCore.framework"
sim_sdk="$(xcrun --sdk iphonesimulator --show-sdk-path)"
xcrun --sdk iphonesimulator clang -target arm64-apple-ios16.0-simulator \
  -isysroot "$sim_sdk" -fapplication-extension -dynamiclib \
  -install_name '@rpath/UnicCore.framework/UnicCore' -Wl,-force_load,"$archive" \
  -framework Foundation -framework Security -framework Network -framework CoreFoundation -lresolv \
  -o "$framework/UnicCore"
codesign --force --sign - "$framework"
codesign --force --sign - --preserve-metadata=identifier,entitlements,flags "$lab_app"
codesign --verify --deep --strict "$lab_app"
printf '%s\n' "$lab_app"
