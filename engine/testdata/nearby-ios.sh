#!/bin/bash
# From the repository root on an authorized Apple Silicon Mac:
# UC_MDNS_SIMULATOR_ID=<shutdown-UDID> bash engine/testdata/nearby-ios.sh
set -euo pipefail
umask 077
id=${UC_MDNS_SIMULATOR_ID:?Select a shutdown simulator by UDID}
export PATH=/opt/homebrew/bin:$PATH GOMAXPROCS=4
[[ $id =~ ^[[:xdigit:]]{8}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{12}$ ]]
xcrun simctl list devices available | grep -F "($id) (Shutdown)"
out=${DEVLOOP_RESOURCE_OUT:-$(mktemp -d /private/tmp/nearby-evidence.XXXXXXXX)}
mkdir -p "$out"
echo "Evidence directory: $out"
work=$(mktemp -d /private/tmp/nearby.XXXXXXXX)
host=''
started=0
cleanup() {
  if [[ -n $host ]]; then
    kill "$host" 2>/dev/null || true
    wait "$host" 2>/dev/null || true
  fi
  if [[ $started == 1 ]]; then xcrun simctl shutdown "$id" || echo 'Simulator shutdown failed' >&2; fi
  for side in mac ios; do
    if [[ -f "$work/$side.log" ]]; then
      grep -E '^ *(nearby_e2e_test.go:|--- (PASS|FAIL)|PASS$|FAIL$)' "$work/$side.log" | tee "$out/$side.log" || true
    fi
  done
  rm -rf "$work"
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
testfile=./engine/nearby_e2e_test.go
GOOS=ios GOARCH=arm64 CGO_ENABLED=1 CC="$work/ccsim" go test -p 3 -c -o "$work/ios.test" "$testfile"
go test -p 3 -c -o "$work/mac.test" "$testfile"
(cd "$work" && shasum -a 256 ios.test mac.test) >"$out/build.sha256"
shasum -a 256 "$testfile" "$0" >>"$out/build.sha256"
xcrun vtool -show-build "$work/ios.test" | grep IOSSIMULATOR
xcrun simctl boot "$id"
started=1
xcrun simctl bootstatus "$id" >"$work/boot"
args=(-test.v -test.timeout=5m -test.run '^TestNearbyEndToEnd$')
TMPDIR="$work/mac-tmp" UNIC_LAN_E2E=1 UNIC_NEARBY_ROLE=mac UNIC_NEARBY_FIXTURE="$work" \
  "$work/mac.test" "${args[@]}" >"$work/mac.log" 2>&1 &
host=$!
SIMCTL_CHILD_TMPDIR="$work/ios-tmp" SIMCTL_CHILD_UNIC_LAN_E2E=1 \
  SIMCTL_CHILD_UNIC_NEARBY_RESTART="${UNIC_NEARBY_RESTART:-0}" SIMCTL_CHILD_UNIC_NEARBY_ROLE=ios SIMCTL_CHILD_UNIC_NEARBY_FIXTURE="$work" \
  xcrun simctl spawn "$id" "$work/ios.test" "${args[@]}" >"$work/ios.log" 2>&1
wait "$host"
host=''
for side in mac ios; do
  if [[ ${UNIC_NEARBY_RESTART:-0} == 1 ]]; then
    [[ $(grep -c 'cold_restart=true injected_addresses=0 reapproved=false' "$work/$side.log") == 2 ]]
  fi
  grep -q '^PASS$' "$work/$side.log"
  for initiator in mac ios; do
    for direction in 'from=mac to=ios' 'from=ios to=mac'; do
      grep -qF "role=$side initiator=$initiator $direction connected=true closed=true text=true history_receipt=true" "$work/$side.log"
    done
  done
done
echo 'rounds=2 approvals=4 text_deliveries=4 history_receipts=4' | tee "$out/result.log"
