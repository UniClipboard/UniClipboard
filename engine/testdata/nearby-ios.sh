#!/bin/bash
# From the repository root on an authorized Apple Silicon Mac:
# Set UNIC_NEARBY_FILES=1 for the file and directory exchange.
# UC_MDNS_SIMULATOR_ID=<shutdown-UDID> bash engine/testdata/nearby-ios.sh
set -euo pipefail
umask 077
id=${UC_MDNS_SIMULATOR_ID:?Select a shutdown simulator by UDID}
export PATH=/opt/homebrew/bin:$PATH GOMAXPROCS=4
[[ $id =~ ^[[:xdigit:]]{8}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{12}$ ]]
xcrun simctl list devices available | grep -F "($id) (Shutdown)" >/dev/null
out=${DEVLOOP_RESOURCE_OUT:-$(mktemp -d /private/tmp/nearby-evidence.XXXXXXXX)}
mkdir -p "$out"
echo "Evidence directory: $out"
work=$(mktemp -d /private/tmp/nearby.XXXXXXXX)
host=''
started=0
case_out=$out
cleanup() {
  if [[ -n $host ]]; then
    kill "$host" 2>/dev/null || true
    wait "$host" 2>/dev/null || true
  fi
  if [[ $started == 1 ]]; then xcrun simctl shutdown "$id" || echo 'Simulator shutdown failed' >&2; fi
  capture
  rm -rf "$work"
}
capture() {
  for side in mac ios; do
    if [[ -f "$work/$side.log" ]]; then
      grep -E '^ *(fixture_|nearby_(files_)?e2e_test.go:|--- (PASS|FAIL)|PASS$|FAIL$)' "$work/$side.log" | tee "$case_out/$side.log" || true
    fi
  done
}
trap cleanup EXIT
mkdir "$work"/{mac,ios,mac-tmp,ios-tmp}
SIMSDK=$(xcrun --sdk iphonesimulator --show-sdk-path)
export SIMSDK
cat >"$work/ccsim" <<'CC'
#!/bin/sh
exec xcrun --sdk iphonesimulator clang -target arm64-apple-ios16.0-simulator -isysroot "$SIMSDK" "$@"
CC
chmod +x "$work/ccsim"
files=(./engine/nearby_e2e_test.go)
test_name=TestNearbyEndToEnd
build=(-p 3 -c)
cases=(ordinary)
if [[ ${UNIC_NEARBY_FILES:-0} == 1 ]]; then
  [[ ${UNIC_NEARBY_MATRIX:-0} == 0 ]]
  files+=(./engine/nearby_files_e2e_test.go)
  test_name=TestNearbyFilesEndToEnd
  cases=(files)
elif [[ ${UNIC_NEARBY_MATRIX:-0} == 1 ]]; then
  python3 engine/testdata/nearby-overlay.py "$work"
  build+=("-overlay=$work/overlay.json")
  cases=(restart oneway lost concurrent image midbody unconfirmed)
  shasum -a 256 engine/testdata/nearby-overlay.py engine/nearby_fault_test.go >"$out/fixture.sha256"
fi
GOOS=ios GOARCH=arm64 CGO_ENABLED=1 CC="$work/ccsim" go test "${build[@]}" -o "$work/ios.test" "${files[@]}"
go test "${build[@]}" -o "$work/mac.test" "${files[@]}"
(cd "$work" && shasum -a 256 ios.test mac.test) >"$out/build.sha256"
shasum -a 256 "${files[@]}" "$0" >>"$out/build.sha256"
xcrun vtool -show-build "$work/ios.test" | grep IOSSIMULATOR
xcrun simctl boot "$id"
started=1
xcrun simctl bootstatus "$id" >"$work/boot"
args=(-test.v -test.timeout=5m -test.run "^${test_name}$")
for mode in "${cases[@]}"; do
  fixture="$work/$mode"
  mkdir -p "$fixture"/{mac,ios}
  if [[ $mode != ordinary && $mode != files ]]; then
    case_out="$out/$mode"
    mkdir -p "$case_out"
    export UNIC_NEARBY_RESTART=0 UNIC_NEARBY_CONCURRENT=0 UNIC_NEARBY_FAULT="$mode"
    if [[ $mode == restart ]]; then export UNIC_NEARBY_RESTART=1; fi
    if [[ $mode == concurrent ]]; then export UNIC_NEARBY_CONCURRENT=1; fi
  fi
  echo "scenario=$mode"
  TMPDIR="$work/mac-tmp" UNIC_NEARBY_GATE="$work/mac-tmp" UNIC_LAN_E2E=1 UNIC_NEARBY_ROLE=mac UNIC_NEARBY_FIXTURE="$fixture" \
    "$work/mac.test" "${args[@]}" >"$work/mac.log" 2>&1 &
  host=$!
  SIMCTL_CHILD_UNIC_NEARBY_GATE="$work/ios-tmp" SIMCTL_CHILD_TMPDIR="$work/ios-tmp" SIMCTL_CHILD_UNIC_LAN_E2E=1 \
    SIMCTL_CHILD_UNIC_NEARBY_RESTART="${UNIC_NEARBY_RESTART:-0}" SIMCTL_CHILD_UNIC_NEARBY_ROLE=ios SIMCTL_CHILD_UNIC_NEARBY_FIXTURE="$fixture" \
    SIMCTL_CHILD_UNIC_NEARBY_FAULT="${UNIC_NEARBY_FAULT:-}" SIMCTL_CHILD_UNIC_NEARBY_CONCURRENT="${UNIC_NEARBY_CONCURRENT:-0}" \
    xcrun simctl spawn "$id" "$work/ios.test" "${args[@]}" >"$work/ios.log" 2>&1
  wait "$host"
  host=''
  for side in mac ios; do
    if [[ ${UNIC_NEARBY_RESTART:-0} == 1 ]]; then
      [[ $(grep -c 'cold_restart=true injected_addresses=0 reapproved=false' "$work/$side.log") == 2 ]]
    fi
    grep -q '^PASS$' "$work/$side.log"
    if [[ $mode == files ]]; then
      peer=mac
      [[ $side == mac ]] && peer=ios
      for kind in text png ordinary batch tree; do
        [[ $(grep -c "case=$side-$kind targets=1 route=lan_direct receipt=remote_received code= elapsed_ms=" "$work/$side.log") == 2 ]]
        [[ $(grep -c "case=$peer-$kind commits=1 elapsed_ms=" "$work/$side.log") == 2 ]]
      done
      [[ $(grep -c "files_role=$side initiator=" "$work/$side.log") == 2 ]]
      continue
    fi
    if [[ $mode == midbody ]]; then
      [[ $(grep -cx fixture_abort_body "$work/$side.log") == 1 ]]
      [[ $(grep -cx fixture_commit "$work/$side.log") == 1 ]]
      [[ $(grep -c 'interrupted_image=true text_received=true' "$work/$side.log") == 2 ]]
      continue
    fi
    if [[ $mode == concurrent || $mode == image ]]; then
      [[ $(grep -c 'text_first=true late_apply=blocked' "$work/$side.log") == 2 ]]
      continue
    fi
    if [[ $mode != ordinary ]]; then
      for event in fixture_grant fixture_commit; do
        [[ $(grep -cx "$event" "$work/$side.log") == 2 ]]
      done
    fi
    if [[ $mode == lost ]]; then
      [[ $(grep -cx fixture_drop_ack "$work/$side.log") == 2 ]]
      [[ $(grep -cx fixture_confirmed "$work/$side.log") == 2 ]]
    fi
    if [[ $mode == unconfirmed ]]; then
      [[ $(grep -cx fixture_drop_ack "$work/$side.log") == 2 ]]
      [[ $(grep -cx fixture_drop_response "$work/$side.log") == 2 ]]
      [[ $(grep -c 'receipt=unconfirmed' "$work/$side.log") == 4 ]]
      continue
    fi
    for initiator in mac ios; do
      for direction in 'from=mac to=ios' 'from=ios to=mac'; do
        grep -qF "role=$side initiator=$initiator $direction connected=true closed=true text=true history_receipt=true" "$work/$side.log"
      done
    done
  done
  capture
  if [[ $mode == files ]]; then
    echo 'rounds=2 approvals=4 ordinary=12 separate=8 receipts=20 commits=20' >"$case_out/result.log"
  elif [[ $mode == unconfirmed ]]; then
    echo 'rounds=2 unconfirmed=4' >"$case_out/result.log"
  elif [[ $mode == midbody ]]; then
    echo 'rounds=2 interrupted_images=2 text_deliveries=2' >"$case_out/result.log"
  elif [[ $mode == concurrent || $mode == image ]]; then
    echo 'rounds=2 late_applies_blocked=2' >"$case_out/result.log"
  else
    echo 'rounds=2 approvals=4 text_deliveries=4 history_receipts=4' | tee "$case_out/result.log"
  fi
  rm "$work/mac.log" "$work/ios.log"
done
