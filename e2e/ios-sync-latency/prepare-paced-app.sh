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

# Instrument only the simulator library.
python3 - "$repo_dir" "$lab_build_dir" <<'PY'
import json
from pathlib import Path
import sys

repo, build_dir = map(Path, sys.argv[1:])
stream = repo / "internal/clipstream"
replace = {
    str(stream / "fixture_body_pacing.go"): str(repo / "e2e/ios-sync-latency/lab/body_pacing.go.txt"),
}


def patch(original, before, after):
    source = Path(replace.get(str(original), original)).read_text()
    if source.count(before) != 1:
        raise SystemExit(f"The body reader in {original.name} changed. Update the simulator fixture seam.")
    patched = build_dir / f"{original.parent.name}_{original.name}"
    patched.write_text(source.replace(before, after))
    replace[str(original)] = str(patched)


# Pace both ordinary parts (framed or raw) and encrypted hybrid chunks
# before their progress observers see bytes.
observe = "\tif p.observation != nil {\n"
patch(stream / "receive.go", observe,
      "\treader = FixturePaceBody(reader, meta.BodySize())\n" + observe)
patch(repo / "internal/session/engine.go", "\tbody := s.w.Body(msg.Size)\n",
      "\tbody := clipstream.FixturePaceBody(s.w.Body(msg.Size), msg.Size)\n")
# The long UI case paces the sender instead. Receiver-only pacing can
# exhaust the real ACK budget after the socket accepts the final bytes.
write = "\twriteDone := make(chan struct{})\n"
patch(repo / "internal/session/engine.go", write,
      "\tfor i := range out {\n"
      "\t\tout[i].R = clipstream.FixturePaceBody(out[i].R, out[i].Size)\n"
      "\t}\n" + write)
# The latency measurement needs the authenticated receipt and its attempt
# start time. Mobile leaves the local audit recorder off by default.
options = "\topts := engine.Options{\n"
patch(repo / "bindings/mobile/engine.go", options,
      options + "\t\tAudit: &engineapi.AuditOptions{Enabled: true},\n")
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
