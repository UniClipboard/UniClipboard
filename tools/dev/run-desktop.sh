#!/usr/bin/env bash
# Development desktop session. `make run-desktop` builds the binaries and runs
# this script.
#
# The production launcher starts the tray, GUI, Quick Panel and unicd as
# detached processes that log to files, so a bare `unic-desktop --mode normal`
# returns to the shell immediately. This wrapper makes one terminal usable for
# development instead:
#
#   * the profile stays in .cache/desktop-dev, but the control socket moves to
#     a short path. macOS rejects Unix socket paths over 103 bytes and this
#     checkout's own path is longer than that, so unicd could not bind
#     .cache/desktop-dev/unic.sock;
#   * the daemon, tray, GUI and Quick Panel logs and the structured event
#     segments are mirrored into the terminal;
#   * Ctrl-C (or SIGTERM) stops the session: GUI, Quick Panel, tray and the
#     unicd generation that the tray owns. An independently started unicd is
#     left running.
set -euo pipefail
# The session directory only holds a control socket.
umask 077

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)"
bin="$repo/dist"
profile="desktop-dev"
split=""
case "${1:-}" in
	--prepare-split-tray | --split-tray)
		bin="$bin/desktop-tray-slice"
		profile="desktop-dev-tray-slice"
		split=1
		;;
	"") ;;
	*)
		echo "usage: run-desktop.sh [--split-tray]" >&2
		exit 2
		;;
esac
if [ "${1:-}" = "--prepare-split-tray" ]; then
	python3 - "$bin" <<'PY'
import hashlib
import json
from pathlib import Path
import sys

directory = Path(sys.argv[1])
manifest = {"version": 1}
for role in ("desktop", "tray"):
    manifest[role + "_sha256"] = hashlib.sha256((directory / ("unic-" + role)).read_bytes()).hexdigest()
path = directory / "desktop-roles.json"
temporary = path.with_suffix(".tmp")
temporary.write_text(json.dumps(manifest) + "\n", encoding="utf-8")
temporary.replace(path)
PY
	exit 0
fi
desktop="$bin/unic-desktop"
tray="$bin/unic-helper"
unic="$bin/unic"
home="$repo/.cache/$profile"
runtime="$home/desktop-runtime"

# --- control socket -------------------------------------------------------

# sockaddr_un path limit as accepted by the kernel; 0 means "do not check".
socket_path_limit() {
	case "$(uname -s)" in
	Linux) echo 107 ;;
	Darwin | *BSD*) echo 103 ;;
	*) echo 0 ;;
	esac
}

# Hash the profile path so parallel checkouts get separate sockets while the
# name stays short.
key="$(printf '%s' "$home" | cksum | awk '{print $1}')"
socket_parent="${TMPDIR:-/tmp}"
socket_parent="${socket_parent%/}/unic-dev-$(id -u)"
socket_dir="$socket_parent/$key"
mkdir -p "$socket_parent" "$socket_dir"
socket="$socket_dir/unic.sock"
limit="$(socket_path_limit)"
if [ "$limit" -gt 0 ] && [ "${#socket}" -gt "$limit" ]; then
	echo "dev socket path is too long: ${#socket} bytes, this system accepts $limit" >&2
	echo "  $socket" >&2
	echo "set TMPDIR to a shorter directory and rerun" >&2
	exit 1
fi

export UNIC_HOME="$home"
export UNIC_SOCK="$socket"
export UNIC_DEV_CUE=1
mkdir -p "$home" "$runtime"

# Process matching keeps one session tied to this checkout; without it the
# wrapper cannot tell its own roles from stale ones.
if ! command -v pgrep >/dev/null 2>&1; then
	echo "this development wrapper needs pgrep (use macOS, Linux or WSL)" >&2
	exit 1
fi

# --- session helpers ------------------------------------------------------

# tray_pids finds running trays of this checkout. Only a running tray carries
# `--mode`, so this never matches the `--role tray --command ...` helpers that
# this script starts.
tray_pids() {
	if [ -n "$split" ]; then
		pgrep -f "$tray --mode" 2>/dev/null || true
	else
		pgrep -f "$desktop --role helper --mode" 2>/dev/null || true
	fi
}
tray_running() { [ -n "$(tray_pids)" ]; }

# session_pids adds the view roles. The end-of-line anchor keeps their
# `--role ... --command ...` helpers, which belong to this script, out.
session_pids() {
	tray_pids
	pgrep -f "$desktop --role gui\$" 2>/dev/null || true
	pgrep -f "$desktop --role quick-panel\$" 2>/dev/null || true
}
session_idle() { [ -z "$(session_pids)" ]; }

socket_absent() { [ ! -e "$socket" ]; }
socket_present() { [ -e "$socket" ]; }

# wait_until TICKS PREDICATE polls every 100ms, TICKS times.
wait_until() {
	local ticks=$1
	shift
	while ! "$@"; do
		if [ "$ticks" -le 0 ]; then
			return 1
		fi
		sleep 0.1
		ticks=$((ticks - 1))
	done
}

# stop_roles ends the desktop roles of one session. Every role handles SIGTERM
# the way it handles Ctrl-C: the tray closes GUI and Quick Panel and stops the
# unicd generation it owns, and unicd also exits when a killed tray's ownership
# pipe closes.
#
# The documented quit command cannot replace this: a role answers IPC only for
# the exact build that started it, and `go build` replaces that build in place,
# so a session left running across a rebuild refuses the new binary. SIGKILL is
# the bounded last resort for a role that ignores SIGTERM.
stop_roles() {
	local pids
	pids="$(session_pids)"
	[ -n "$pids" ] || return 0
	# shellcheck disable=SC2086 # one PID per line
	kill -TERM $pids 2>/dev/null || true
	if wait_until 150 session_idle; then
		return 0
	fi
	# shellcheck disable=SC2086
	kill -KILL $pids 2>/dev/null || true
	wait_until 50 session_idle
}

stopping=""
cleanup() {
	trap - EXIT INT TERM
	if [ -n "$stopping" ]; then
		return 0
	fi
	stopping=1
	for pid in "${pids[@]+"${pids[@]}"}"; do
		kill "$pid" 2>/dev/null || true
		# Reaping here keeps the shell from reporting the killed jobs.
		wait "$pid" 2>/dev/null || true
	done
	if ! session_idle; then
		echo
		echo "==> stopping the development session"
		if ! stop_roles; then
			echo "warning: desktop processes are still running; see $runtime" >&2
		fi
	fi
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

# --- previous session -----------------------------------------------------

if ! session_idle; then
	echo "==> stopping the desktop left by a previous run"
	if ! stop_roles; then
		echo "the previous desktop did not exit; see $runtime" >&2
		exit 1
	fi
	if ! wait_until 150 socket_absent; then
		echo "warning: $socket still exists after the desktop stopped" >&2
	fi
fi
if [ -e "$home/unic.sock" ]; then
	echo "warning: $home/unic.sock exists; a unicd started outside this command may own the profile" >&2
	echo "         stop it first: UNIC_HOME=$home $unic daemon stop" >&2
fi

# --- logs -----------------------------------------------------------------

# Event segments are created per daemon run, so remember the existing history
# and follow only the segments this session creates.
known_segments=" "
for segment in "$home"/logs/segment-*.jsonl; do
	if [ -f "$segment" ]; then
		known_segments="$known_segments$segment "
	fi
done

pids=()

follow_events() {
	local dir=$1 known=$2 current="" pid="" newest="" segment=""
	trap 'if [ -n "${pid}" ]; then kill "$pid" 2>/dev/null || true; fi' EXIT
	while :; do
		newest=""
		# Segment names are nanosecond timestamps, so the last match is newest.
		for segment in "$dir"/segment-*.jsonl; do
			if [ -f "$segment" ]; then
				newest="$segment"
			fi
		done
		if [ -n "$newest" ] && [ "$newest" != "$current" ]; then
			case "$known" in
			*" $newest "*) ;;
			*)
				current="$newest"
				# A new daemon generation starts a new segment; follow it from
				# its first record.
				if [ -n "$pid" ]; then
					kill "$pid" 2>/dev/null || true
				fi
				echo "[events] following $(basename "$newest")"
				tail -n +1 -F "$newest" 2>/dev/null &
				pid=$!
				;;
			esac
		fi
		sleep 0.5
	done
}

start_logs() {
	# Relative paths keep tail's file headers short; exec leaves tail as the
	# direct child, so cleanup kills it instead of a wrapper shell.
	(
		cd "$home" || exit 1
		exec tail -n 0 -F \
			desktop-daemon.log \
			desktop-runtime/helper.log \
			desktop-runtime/cue.log \
			desktop-runtime/gui.log \
			desktop-runtime/quick-panel.log
	) &
	pids+=("$!")
	follow_events "$home/logs" "$known_segments" &
	pids+=("$!")
}

# --- session --------------------------------------------------------------

echo "==> profile $home"
echo "==> socket  $socket"
echo "    use the CLI against this session with:"
echo "      export UNIC_HOME=$home"
echo "      export UNIC_SOCK=$socket"

# Only output written by this session is shown, so a failed start reports what
# this run wrote instead of the history of earlier runs.
daemon_offset=0
if [ -e "$home/desktop-daemon.log" ]; then
	daemon_offset="$(wc -c <"$home/desktop-daemon.log" | tr -d ' ')"
fi

# The launcher starts the tray and opens the GUI, then returns; the desktop
# keeps running in the background.
if ! "$desktop" --mode normal; then
	echo "the desktop did not start; unicd output from this run:" >&2
	tail -c "+$((daemon_offset + 1))" "$home/desktop-daemon.log" 2>/dev/null >&2 || true
	exit 1
fi

if ! wait_until 300 tray_running; then
	echo "the desktop tray did not start; last log lines:" >&2
	tail -n 20 "$runtime/tray.log" 2>/dev/null >&2 || true
	exit 1
fi

start_logs

if wait_until 50 socket_present; then
	echo "==> unicd is ready"
else
	echo "==> unicd is not running yet: finish the setup window to start it"
fi
echo "==> streaming logs; press Ctrl-C to stop the session"

# Stay attached until Ctrl-C, SIGTERM, or the tray exits on its own (the user
# quits from the tray menu, or another run replaced this session).
while tray_running; do
	sleep 1
done
echo "==> the desktop session ended"
