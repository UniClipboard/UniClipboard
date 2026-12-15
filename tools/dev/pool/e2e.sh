#!/bin/sh
# Exercise the public CLI from two linked worktrees without touching a real lab.
# Expand task variables on the selected worker only.
# shellcheck disable=SC2016
set -eu
root=$(cd "$(dirname "$0")/../../.." && pwd)
work=$(mktemp -d)
echo "Evidence: $work"
exec 3>&1
exec >"$work/log" 2>&1
export HOME="$work/home"
mkdir -p "$HOME" "$work/a/tools/dev" "$work/bin" "$work/remote"
cp "$root/pool" "$work/a/"
cp -R "$root/tools/dev/pool" "$work/a/tools/dev/"
cd "$work/a"
git init -q
echo initial > input
echo ignored > .gitignore
git add .
git -c user.name=fixture -c user.email=fixture@example.org commit -qm initial
git worktree add -q --detach ../b
config=$(./pool init)
test "$(../b/pool init)" = "$config"
cat > "$config" <<'TOML'
[nodes.local]
transport = "local"
max_load = 9999
[nodes.full]
transport = "local"
max_load = 0.000001
[nodes.offline]
transport = "ssh"
host = "down"
[nodes.lab]
transport = "ssh"
host = "fixture"
max_load = 9999
TOML
cat > ../bin/ssh <<'SH'
#!/bin/sh
set -eu
test "$1" = -T && test "$2" = -oBatchMode=yes && test "$3" = -oStrictHostKeyChecking=yes || exit 1
while [ "${1#-}" != "$1" ]; do shift; done
test "$1" = fixture || exit 255
export HOME="$HOME/../remote"
exec sh -c "$2"
SH
cat > ../bin/native <<'SH'
#!/bin/sh
set -eu
case "${0##*/}" in
pgrep) exit 0 ;;
utmctl) printf 'UUID Status Name\nprivate-u started Linux ARM\nprivate-z stopped Linux x86\n' ;;
prlctl) printf 'UUID STATUS NAME\nprivate-p running Windows 11\nprivate-h suspended Windows\n' ;;
VBoxManage)
    if test "$1" = list; then
        printf '"VM" {private-v}\n"VM2" {private-w}\n'
    elif test "$2" = private-v; then echo 'VMState="running"'
    else echo 'VMState="paused"'; fi ;;
xcrun)
    if test "$1" = xcdevice; then
        echo '[{"identifier":"private-i","platform":"com.apple.platform.iphoneos","available":true,"simulator":false},{"identifier":"private-j","platform":"com.apple.platform.iphoneos","available":false,"simulator":false}]'
    else
        echo '{"devices":{"runtime.iOS-18":[{"udid":"private-s","name":"Phone","state":"Booted","isAvailable":true},{"udid":"private-t","name":"Pad","state":"Shutdown","isAvailable":true}]}}'
    fi ;;
emulator) printf 'Pixel_1\nPixel_2\n' ;;
adb)
    case "$*" in
        devices*)
            echo "List of devices attached"
            if test -f "$HOME/disconnect"; then
                rm "$HOME/disconnect"
                touch "$HOME/gone"
            elif test -f "$HOME/gone"; then exit 0; fi
            printf 'private-off offline\nprivate-denied unauthorized\nprivate-fixture-id device model:Pixel\nemulator-5554 device\n' ;;
        *ro.kernel.qemu) echo 0 ;;
        *sys.boot_completed) echo 1 ;;
        *"avd name") echo Pixel_1 ;;
        *) exit 1 ;;
    esac ;;
esac
SH
chmod +x ../bin/native
for tool in adb emulator pgrep utmctl prlctl VBoxManage xcrun; do
    ln -s native "../bin/$tool"
done
chmod +x ../bin/ssh
export PATH="$work/bin:$PATH"
time ./pool list --json > ../inventory.json
python3 - <<'PY'
import json
s = json.load(open("../inventory.json"))
assert "private-" not in str(s)
assert s["offline"]["state"] == "unavailable"
assert s["local"]["state"] == s["lab"]["state"] == "ready"
assert s["full"]["state"] == "loaded"
assert not any(r["ready"] for r in s["full"]["resources"].values())
targets = s["lab"]["resources"]
ready = [r["kind"] for r in targets.values() if r["ready"]]
assert sorted(ready)==sorted(["utm","virtualbox","parallels","android-device","android-emulator","ios-simulator","ios-device"])
assert len(targets) == 15, len(targets)
assert {"paused","stopped","suspended","offline","unauthorized","shutdown","unavailable"} <= {r["state"] for r in targets.values()}
open("../alias","w").write(next(k for k,r in targets.items() if r["kind"]=="ios-simulator" and r["ready"]))
PY
echo modified > input
echo extra > untracked
echo private > ignored
./pool run --node lab --resource "$(cat ../alias)" -- sh -ec 'test "$UNIC_POOL_ID" = private-s'
touch ../remote/disconnect
status=0
./pool run --node lab --kind android-device -- touch "$work/unexpected" || status=$?
test "$status" = 75
test ! -e ../unexpected
test -f ../remote/gone
rm ../remote/gone
./pool run --node lab --tag adb --kind android-device --include untracked --out ../result -- sh -ec '
    test "$ANDROID_SERIAL" = private-fixture-id
    test "$UNIC_POOL_KIND" = android-device
    test "$1" = "two words"
    test ! -e ignored && test ! -e .git
    cat input untracked > "$UNIC_POOL_OUT/result"
' sh "two words"
cat input untracked | cmp - ../result/result
./pool run --node local -- sh -ec '
    test ! -e untracked
    touch "$HOME/started"
    for i in $(seq 1 150); do
        test ! -f "$HOME/finish" || exit 0
        sleep 0.1
    done
    exit 1' &
owner=$!
for _ in $(seq 1 100); do
    test ! -f "$HOME/started" || break
    sleep 0.1
done
test -f "$HOME/started"
status=0
../b/pool run --node local -- true || status=$?
test "$status" = 75
../b/pool run -- sh -ec 'test "$UNIC_POOL_NODE" = lab && test "$(cat input)" = initial'
touch "$HOME/finish"
wait "$owner"
status=0
../b/pool run --node local -- sh -c 'exit 42' || status=$?
test "$status" = 42
../b/pool run --node local -- true
cd "$work"
shasum -a 256 a/pool a/tools/dev/pool/worker.py inventory.json result/result > SHA256SUMS
shasum -a 256 -c SHA256SUMS >&3
