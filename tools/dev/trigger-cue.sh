#!/usr/bin/env bash
# Trigger a real Cue on the running `make run-desktop` session for fast UI/UX debugging.
# Usage:
#   make trigger-cue                  # 1-button webpage Cue (https://uniclipboard.app)
#   make trigger-cue CUE=app          # 1-button app deep link Cue (vscode://...)
#   make trigger-cue CUE=multi        # 3-button multi-action Cue (primary + divider + 2 ghost buttons)
#   make trigger-cue CUE=https://...  # custom URL or text
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)"
home="$repo/.cache/desktop-dev"
key="$(printf '%s' "$home" | cksum | awk '{print $1}')"
socket_parent="${TMPDIR:-/tmp}"
socket_parent="${socket_parent%/}/unic-dev-$(id -u)"
socket="$socket_parent/$key/unic.sock"

if [ ! -S "$socket" ]; then
	echo "error: dev unicd socket not found at $socket" >&2
	echo "start the dev desktop first with: make run-desktop" >&2
	exit 1
fi

mode="${1:-url}"
case "$mode" in
	url|"")
		payload='{"text":"https://uniclipboard.app"}'
		;;
	app)
		payload='{"text":"vscode://file/tmp/demo.go"}'
		;;
	multi)
		payload='{"text":"https://uniclipboard.app","actions":[{"key":"host.open/url","kind":"host_open","title":"打开网页","icon":"globe"},{"key":"host.open/reveal","kind":"host_open","title":"在文件夹中显示","icon":"folder"},{"key":"host.open/file","kind":"host_open","title":"打开文件","icon":"file"}]}'
		;;
	*)
		payload="$(python3 -c 'import json,sys; print(json.dumps({"text": sys.argv[1]}))' "$mode")"
		;;
esac

curl -fsS --unix-socket "$socket" -X POST \
	-H "Content-Type: application/json" \
	-d "$payload" \
	http://localhost/v1/dev/cue
echo
