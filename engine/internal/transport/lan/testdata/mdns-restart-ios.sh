#!/bin/bash
# Run from the repository root on a reserved Mac with a shutdown simulator.
set -eu
id=${UC_MDNS_SIMULATOR_ID:?Select a shutdown simulator}
export PATH=/opt/homebrew/bin:$PATH GOMAXPROCS=4
xcrun simctl list devices available | grep -F "$id" | grep -q Shutdown
work=$(mktemp -d "${TMPDIR:-/tmp}/mdns-restart.XXXXXXXX")
out=${DEVLOOP_RESOURCE_OUT:-$(mktemp -d)}
echo "Evidence directory: $out"
host=''
started=0
cleanup() {
  if [ -n "$host" ]; then kill "$host" 2>/dev/null || true; fi
  if [ "$started" = 1 ]; then xcrun simctl shutdown "$id" 2>/dev/null || true; fi
  for log in "$work"/*.log; do
    if [ -f "$log" ]; then
      grep -E 'first_ipv4=|role=|FAIL|PASS|panic:|^ +mdns_restart_e2e_test.go:' "$log" | cut -c1-170 | head -12
    fi
  done
  rm -rf "$work"
}
trap cleanup EXIT
export SIMSDK=$(xcrun --sdk iphonesimulator --show-sdk-path)
cat >"$work/ccsim" <<'CC'
#!/bin/sh
exec xcrun --sdk iphonesimulator clang -target arm64-apple-ios16.0-simulator -isysroot "$SIMSDK" "$@"
CC
chmod +x "$work/ccsim"
pkg=./engine/internal/transport/lan
GOOS=ios GOARCH=arm64 CGO_ENABLED=1 CC="$work/ccsim" go test -p 3 -c -o "$work/client.test" "$pkg"
go test -p 3 -c -o "$work/host.test" "$pkg"
(cd "$work" && shasum -a 256 client.test host.test) >"$out/build.sha256"
xcrun vtool -show-build "$work/client.test" | grep IOSSIMULATOR
result="$out/result.log"
: >"$result"
boot() {
  xcrun simctl boot "$id"
  started=1
  xcrun simctl bootstatus "$id" >"$work/boot"
  echo "boot=complete" | tee -a "$result"
}
testname='^TestLANMDNSRestartEndToEnd$'
client() {
  SIMCTL_CHILD_UNIC_MDNS_FIXTURE="$work" SIMCTL_CHILD_UNIC_MDNS_ROLE="$1" \
    xcrun simctl spawn "$id" "$work/client.test" -test.v -test.timeout=35s -test.run "$testname" >"$work/$1.log" 2>&1
  grep -q '^PASS' "$work/$1.log"
  grep -E 'first_ipv4=|role=' "$work/$1.log" >>"$result"
}
boot
UNIC_MDNS_FIXTURE="$work" UNIC_MDNS_ROLE=host "$work/host.test" -test.v -test.timeout=175s -test.run "$testname" >"$work/host.log" 2>&1 &
host=$!
sleep 1
kill -0 "$host"
client pair
for i in {1..50}; do
  if [ -f "$work/advertising" ]; then break; fi
  sleep 0.1
done
test -f "$work/advertising"
rm "$work/host.public" "$work/client.public"
xcrun simctl shutdown "$id"
started=0
xcrun simctl list devices available | grep -F "$id" | grep -q Shutdown
echo "shutdown=confirmed host_advertising=true" | tee -a "$result"
kill -0 "$host"
boot
kill -0 "$host"
client restart
wait "$host"
host=''
grep -q '^PASS' "$work/host.log"
grep -E 'first_ipv4=|role=' "$work/host.log" >>"$result"
grep -q 'role=client stage=restart mdns_only=true first_contact=false commits=1 receipts=1' "$result"
echo "host_survived=true" | tee -a "$result"
