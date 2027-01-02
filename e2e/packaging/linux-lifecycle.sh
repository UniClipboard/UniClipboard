#!/bin/sh
# Run only inside a disposable Debian-family container, with fixture packages.
set -eu
package=$1
newer=$2
receipt=$3
command -v dpkg >/dev/null
package=$(realpath "$package")
newer=$(realpath "$newer")
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export HOME="$work/home" XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data"
unset UNIC_HOME UNIC_SOCK UNIC_PROFILE UC_PROFILE
profile="$XDG_CONFIG_HOME/unic-development"
mkdir -p "$HOME" "$profile"
printf 'fixture-user-data\n' > "$profile/preserve.txt"
dpkg --compare-versions 2.0.0-2 gt 2.0.0-1
dpkg --compare-versions 2.0.1-1 gt 2.0.0-999999999
apt-get update >/dev/null
apt-get install -y "$package" >/dev/null
/usr/lib/uniclipboard/unic-desktop --version --json > "$work/desktop.json"
/usr/lib/uniclipboard/unic --version --json > "$work/cli.json"
test "$(/usr/lib/uniclipboard/unic config path)" = "$profile/config.toml"
/usr/lib/uniclipboard/unic init --json > "$work/initialization.json"
/usr/lib/uniclipboard/unic device list --json > "$work/status.json"
# The CLI waits for listener retirement. Engine cleanup removes the socket later.
python3 - "$profile/unic.sock" <<'PYSTOP'
import sys, time
from pathlib import Path
socket = Path(sys.argv[1])
deadline = time.monotonic() + 15
while socket.exists() and time.monotonic() < deadline:
    time.sleep(0.05)
if socket.exists():
    raise SystemExit("temporary service did not remove its socket after retirement")
PYSTOP
test -L /usr/bin/uniclipboard
test ! -e /usr/bin/unic
dpkg-query -L uniclipboard > "$work/files.txt"
# A second install exercises same-build idempotency without a GUI.
apt-get install --reinstall -y "$package" >/dev/null
apt-get install -y "$newer" >/dev/null
dpkg-query -W -f='${Version}' uniclipboard | tee "$work/installed-version.txt"
test "$(cat "$work/installed-version.txt")" = 2.0.0-2
test -f "$profile/cli-migration.json"
test "$(/usr/lib/uniclipboard/unic config path)" = "$profile/config.toml"
test ! -e "$XDG_CONFIG_HOME/unic"
apt-get remove -y uniclipboard >/dev/null
test -f "$profile/preserve.txt"
test -f "$profile/cli-migration.json"
test ! -e /usr/lib/uniclipboard/unic-desktop
mkdir -p "$receipt"
cp "$work/desktop.json" "$work/cli.json" "$work/status.json" "$work/initialization.json" "$work/files.txt" "$work/installed-version.txt" "$receipt/"
python3 - "$package" "$newer" "$receipt/report.json" <<'PYREPORT'
import hashlib, json, platform, sys
from pathlib import Path
files=[Path(sys.argv[1]),Path(sys.argv[2])]
Path(sys.argv[3]).write_text(json.dumps({
    "status":"passed", "format":"deb", "scope":"DEB nonvisual lifecycle",
    "target":"linux-"+{"aarch64":"arm64","x86_64":"amd64"}[platform.machine()],
    "artifacts_sha256":[hashlib.sha256(p.read_bytes()).hexdigest() for p in files],
    "assertions":["installation","reinstallation","upgrade","removal","data_preservation","private_cli_ownership","temporary_service_shutdown","explicit_cli_initialization","initialization_preserved_after_upgrade_removal"],
    "gui":"not_run", "v1_replacement":"not_run"
},indent=2)+"\n")
PYREPORT
(cd "$receipt" && sha256sum -- *.json files.txt installed-version.txt > SHA256SUMS)
