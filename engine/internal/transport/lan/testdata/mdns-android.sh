#!/bin/bash
# Use a reserved Mac with one authorized Android arm64 device on the same Wi-Fi.
# Use standalone test executables. This does not validate app permission or NSD.
set -eu
: "${UC_ANDROID_MODEL:?Set the authorized device model}"
test "$(adb shell getprop ro.product.model | tr -d '\r')" = "$UC_ANDROID_MODEL"
dir=$(mktemp -d)
remote=$(adb shell mktemp -d /data/local/tmp/unic3318.XXXXXXXX | tr -d '\r')
[[ "$remote" =~ ^/data/local/tmp/unic3318\.[a-zA-Z0-9]+$ ]]
cleanup(){
  adb shell rm -rf "$remote"
  rm -rf "$dir"
}
trap cleanup EXIT
out=${DEVLOOP_RESOURCE_OUT:-$(mktemp -d)}
bin=${UC_TEST_BIN:-$dir}
if [ "$bin" = "$dir" ];then
  pkg=./engine/internal/transport/lan
  GOOS=android GOARCH=arm64 CGO_ENABLED=1 CC="${ANDROID_NDK_HOME:?}/toolchains/llvm/prebuilt/darwin-x86_64/bin/aarch64-linux-android28-clang" go test -tags sqlite_fts5 -c -o "$dir/mobile.test" "$pkg"
  go test -tags sqlite_fts5 -c -o "$dir/mac.test" "$pkg"
fi
(cd "$bin" && shasum -a 256 mobile.test mac.test) >"$out/build.sha256"
adb push "$bin/mobile.test" "$remote/lan.test" >/dev/null
adb shell chmod 700 "$remote/lan.test"
wlan=$(adb shell ip -4 -o address show wlan0 | awk '{print $4}' | tr -d '\r')
index=$(adb shell ip -4 -o address show wlan0 | cut -d: -f1 | tr -d '\r')
[[ $index =~ ^[1-9][0-9]*$ && $wlan =~ ^[0-9.]+/[0-9]+$ ]]
nic=$(route -n get "${wlan%/*}" | awk '/interface:/{print $2}')
[[ $nic == en* ]]
ip=$(ipconfig getifaddr "$nic")
mask=$(ipconfig getoption "$nic" subnet_mask)
prefix=$(python3 -c 'import ipaddress as a,sys;p=a.ip_interface(sys.argv[1]+"/"+sys.argv[2]);q=a.ip_interface(sys.argv[3]);assert p.ip in q.network and q.ip in p.network;print(p)' "$ip" "$mask" "$wlan")
testname=TestLANMDNSRestartEndToEnd
mobile(){
  adb shell "cd $remote/$run && TMPDIR=$remote UNIC_MDNS_LOCAL_INTERFACE=wlan0 UNIC_MDNS_LOCAL_PREFIX=$wlan UNIC_MDNS_LOCAL_INDEX=$index UNIC_MDNS_PREPARE=$2 UNIC_MDNS_FIXTURE=$remote/$run UNIC_MDNS_ROLE=$1 ../lan.test -test.run $testname -test.v -test.timeout 45s"
}
mac(){
  UNIC_MDNS_LOCAL_INTERFACE=$nic UNIC_MDNS_LOCAL_PREFIX=$prefix UNIC_MDNS_PREPARE=$2 UNIC_MDNS_FIXTURE="$dir/$run" UNIC_MDNS_ROLE=$1 "$bin/mac.test" -test.run "$testname" -test.v -test.timeout 45s
}
pair(){
  local run=$1 client=$2
  mkdir "$dir/$run"
  adb shell mkdir "$remote/$run"
  "$run" host 1 || return 1
  "$client" pair 1 || return 1
  local localID=host other=client
  if [ "$run" = mobile ]; then localID=client;other=host;fi
  adb push "$dir/$run/$localID.public" "$remote/$run/" >/dev/null || return 1
  adb pull "$remote/$run/$other.public" "$dir/$run/" >/dev/null || return 1
  "$run" host 0 &
  local job=$!
  sleep 1
  "$client" pair 0 && "$client" restart 0 && wait "$job" && return 0
  wait "$job" || true
  return 1
}
status=0
for host in mac mobile;do
  peer=mac
  if [ "$host" = mac ];then peer=mobile;fi
  pair "$host" "$peer" >"$dir/$host.log" 2>&1 || status=1
  grep -E 'approval_e2e_test.go:[0-9]+: no such module: fts5|role=|^--- (PASS|FAIL)|mdns_restart_e2e_test.go:[0-9]+: [a-zA-Z ]+$|^panic: test timed out' "$dir/$host.log" | sed -E 's|/[^ ]+|<path>|g; s|[0-9a-fA-F:.]{8,}|<redacted>|g' | cut -c1-170 | tee "$out/$host.log"
done
exit "$status"
