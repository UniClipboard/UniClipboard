package main

import (
	"fmt"
	"strings"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// usageErr marks CLI syntax or usage errors so main exits with code 2.
type usageErr struct{ msg string }

func (e *usageErr) Error() string { return e.msg }

func usageError(msg string) error { return &usageErr{msg: msg} }

// silentExitError returns a specific exit code without printing another error line.
type silentExitError struct{ code int }

func (e *silentExitError) Error() string { return "" }

// wantsHelp reports whether args contain -h or --help before "--".
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" {
			return true
		}
	}
	return false
}

// capabilitiesSummary is a human- and JSON-friendly summary of Engine capabilities.
type capabilitiesSummary struct {
	Observe string `json:"observe"`
	Apply   string `json:"apply"`
	Summary string `json:"summary"`
}

func capabilitiesView(c engineapi.Capabilities) capabilitiesSummary {
	obs := string(c.Effective.Observe)
	app := string(c.Effective.Apply)
	var summary string
	switch {
	case c.Effective.Observe == engineapi.AbilityAvailable && c.Effective.Apply == engineapi.AbilityAvailable:
		summary = "available (observe + apply)"
	case c.Effective.Observe == engineapi.AbilityAvailable:
		summary = "observe only (apply: " + app + ")"
	case c.Effective.Apply == engineapi.AbilityAvailable:
		summary = "apply only (observe: " + obs + ")"
	case obs == "unavailable" && app == "unavailable":
		summary = "unavailable (headless)"
	default:
		summary = fmt.Sprintf("observe=%s, apply=%s", obs, app)
	}
	return capabilitiesSummary{Observe: obs, Apply: app, Summary: summary}
}

const helpExitCodesText = `Exit codes:
  0   Done
  1   Operation failed
  2   Usage or argument error
  3   v1 migration partially completed
  4   Committed locally, but send/pairing/stream did not complete
  5   Command finished, but temporary unicd cleanup failed
  6   Profile not initialized (run ` + "`unic init`" + ` or ` + "`unic migrate`" + `)
`

const sendUsage = `Send text, files, directories, or a PNG image.

Usage:
  unic send [flags] [text|path...]
  unic s [flags] [text|path...]

Modes:
  No arguments (TTY)    Choose text, files or history, then select a destination
  With input, no --to   Create a temporary one-time transfer (6-digit code + link)
  With --to TARGET      Sync directly to paired devices (all, or repeatable device name/ID)
  With --resend REF     Re-send an existing history entry (ID or @N; defaults to --to all)

Input Detection:
  Automatic (default)   An existing file/directory path is sent as a file; other text is sent
                        as plaintext; piped input reads UTF-8 text from stdin
  -f, --file            Send file/directory paths from arguments, or one path per stdin line
  --text                Force positional input to be sent as literal text
  --png PATH            Send a PNG image file

Flags:
  -i, --interactive         Choose destinations with numbers or arrows, then Enter to send
  --to TARGET               Target paired device (all, name, or ID; repeatable / comma-separated)
  -f, --file                Send files or directories (directories require --to)
  --text                    Force positional input as literal text
  --png PATH                Send a PNG image file
  --resend REF              Re-send an existing history entry by ID or @N
  --connect-timeout DUR     Wait up to DURATION for target(s) before dispatch (e.g. 15s, 0 to skip)
  --request-id KEY          Idempotency key for scripted retries (with --to or --resend)
  --json                    Output result as JSON
  -h, --help                Show this help

Examples:
  unic send                                        Open the interactive menu
  unic send -i "hello"                             Choose where to send text
  unic send "hello"                                Share once with a 6-digit code
  unic send --to all ./report.pdf                  Auto-detect and send a file to all peers
  echo "hi" | unic send --to all                   Pipe stdin to all paired devices
  find . -name '*.pdf' | unic send --to laptop -f  Pipe file paths to a specific device
  unic send --to laptop --to phone "hello"         Send to multiple specific devices
  unic send --to laptop --connect-timeout 15s hi   Wait up to 15s for laptop before sending
  unic send --resend @1 --to laptop                Re-send the latest history entry
`

const recvUsage = `Receive from a transfer code/link, wait for incoming synced content, or list received items.

Usage:
  unic recv <code|link> [-o DIR|-] [-c|--copy] [--json]
  unic recv --wait [flags]
  unic recv [list] [--json]
  unic recv show <id> [part]
  unic recv dismiss <id>

Aliases:
  r

Wait Mode Flags (--wait / -w):
  -w, --wait           Wait for the next incoming synced item and exit after receiving it
  --type KIND          Only match incoming items of kind: text, image, or file
  --from DEVICE        Only match incoming items from a specific paired device (ID or name)
  -o, --out DIR|-      Save received files/images to DIR (default: cwd) or stream to stdout (-)
  -c, --copy           Copy the received text or exported file path to the terminal clipboard (OSC 52)
  --timeout DUR        Maximum time to wait (e.g. 30s, 2m)
  --json               Output structured JSON to stdout

Examples:
  unic recv 482913                                 Receive from a 6-digit transfer code
  unic recv 482913 -o ./downloads -c               Receive, export files, and copy path via OSC 52
  unic recv --wait --copy                          Wait for next synced clip and copy to terminal clipboard
  unic recv -w --type file -o ./inbox              Wait for a synced file and save it to ./inbox
  unic recv -w --from laptop --type text           Wait for text from laptop (pipe-safe stdout)
  unic recv list                                   List transient received items
`

const statusUsage = `Show active profile, daemon state, device identity, and paired peers.

Usage:
  unic status [--json]

Behavior:
  Probes the local socket without starting a temporary unicd.
  When the daemon is stopped, prints profile and daemon status immediately.

Flags:
  --json       Output status as JSON
  -h, --help   Show this help
`

const pairUsage = `Pair another device using Nearby, a 6-digit code, a QR code, a ticket, or a pending request.

Usage:
  unic pair [CODE|TICKET] [--backend ID] [--no-qr]

Behavior:
  Without arguments in a terminal:
    Guides you to review pending requests, show a 6-digit code + QR code,
    enter a code/ticket, or find nearby devices on the same LAN.
    Open Nearby on both devices. Either side can select the other.
  With a 6-digit code or unic-pair: ticket:
    Connects to the other device, displays the full fingerprint for review,
    and waits for both sides to approve and connect.

Flags:
  --backend ID   Select a specific sync backend instance
  --no-qr        Do not render a terminal QR code when showing a pairing code
  -h, --help     Show this help

Examples:
  unic pair                               Interactive pairing wizard
  unic pair 482913                        Join with a 6-digit code
  unic pair "unic-pair:..."               Join with a full pairing ticket
`

const deviceUsage = `Pair, approve, and manage trusted devices.

Usage:
  unic device <command> [flags]

Commands:
  add [CODE|TICKET] [--backend ID] [--no-qr] Show a pairing code (with QR), or join with a code/ticket
  list [--refresh] [--json]                  List paired and waiting devices
  addr [--backend ID]                        Print this device's pairing address (secret)
  approve [id] [fingerprint]                 Review and approve a pending request (interactive in TTY)
  reject <id>                                Reject a waiting device
  rename <id> [NAME] [--clear] [--json]      Set or clear a custom display name for a device
  remove <id>                                Forget a paired device
  path pause|resume|remove|policy ...        Manage one sync path binding
  backends [--json]                          List configured sync backends
  suggest [list|pair|ignore|restore]         Manage devices vouched for by paired devices

Examples:
  unic pair                             Interactive pairing wizard
  unic device add                       Show a 6-digit pairing code and approve inline
  unic device add 123456                Pair using a code from another device
  unic device approve                   Review pending requests interactively
  unic device approve lan:<request> lan|tailcat|both [fingerprint]
  unic device reject lan:<request>      Reject or cancel only this LAN request
  unic device list --refresh            Refresh peer connectivity and list devices
  unic device rename <id> "Work Mac"    Rename a paired device

Pairing:
  In a terminal, both the code issuer and the joining device (code or ticket)
  display the full 8-group fingerprint inline. Compare all 8 groups on both
  devices and press y to approve, r to reject, or n to decide later.
  For scripted approval, pass both arguments: unic device approve <id> '<fingerprint>'.
  To keep a service running in the background, run unic daemon start.
`

const channelUsage = `Pair and manage external clipboard channels.

Usage:
  unic channel <command> [flags]

Commands:
  pair <instance> [--resume] [--json]   Pair an external clipboard channel
  add <instance> <name> [--json]        Register a named local channel on an instance
  pause <id> <revision> [--json]        Pause syncing for a channel
  resume <id> <revision> [--json]       Resume syncing for a channel
  remove <id> <revision>                Remove an external channel

Examples:
  unic channel pair wechat.sync
  unic channel pair wechat.sync --resume
`

const configUsage = `View and update profile configuration (config.toml).

Usage:
  unic config [--json]                  Print effective configuration
  unic config path                      Print config.toml file path (local)
  unic config set <key> <TOML-value>    Update one setting (validated & saved)
  unic config apply <file>              Replace config.toml from a file

Examples:
  unic config path
  unic config set device_name '"MacBook Pro"'
  unic config set sync.directories.automatic true
`

const devUsage = `Development, inspection, and diagnostic commands.

Usage:
  unic dev <command> [flags]

Commands:
  watch                                 Stream live daemon events
  capabilities                          Print Engine clipboard capabilities (JSON)
  submission <request-id>               Inspect a recent explicit submission (JSON)
  cache [--json]                        Inspect managed file cache state
  logs level [LEVEL] [--target ...]     Inspect or temporarily override log level
  logs export [--output FILE]           Export local log archive offline
  diagnostics telemetry                 Inspect local telemetry status (JSON)
  copy [TEXT | -f FILE...]              Write to system clipboard via desktop adapter
  paste                                 Read system clipboard via desktop adapter
`

func helpForCommand(name string) (string, bool) {
	switch name {
	case "init":
		return initUsage, true
	case "daemon", "daemon help":
		return daemonUsage, true
	case "service", "service enable", "service status", "service disable", "service help":
		return autostartUsage, true
	case "profile", "profile help":
		return profileUsage, true
	case "cloud", "cloud help", "cloud login", "cloud status", "cloud logout":
		return cloudUsage, true
	case "doctor":
		return doctorUsage, true
	case "completion":
		return completionUsage, true
	case "send":
		return sendUsage, true
	case "recv":
		return recvUsage, true
	case "status":
		return statusUsage, true
	case "pair":
		return pairUsage, true
	case "device", "device help":
		return deviceUsage, true
	case "channel", "channel help":
		return channelUsage, true
	case "config":
		return configUsage, true
	case "api", "api token", "api token show", "api token rotate":
		return externalAPIUsage, true
	case "history", "history help":
		return historyUsage, true
	case "plugin":
		return pluginUsage, true
	case "migrate":
		return migrateUsage, true
	case "dev", "dev help":
		return devUsage, true
	case "dev logs", "dev logs help":
		return "Usage:\n  unic dev logs level [debug|info|warn|error|reset] [--target local|remote] [--for 15m]\n  " + strings.TrimPrefix(logExportUsage, "usage: ") + "\n", true
	}
	if strings.HasPrefix(name, "daemon ") {
		sub := strings.TrimPrefix(name, "daemon ")
		var b strings.Builder
		switch sub {
		case "start":
			b.WriteString(daemonStartHelp())
		case "stop":
			b.WriteString("Usage: unic daemon stop [--json]\n\nStop the running standalone unicd service for the active profile.\n")
		case "restart":
			b.WriteString("Usage: unic daemon " + daemonRestartSyntax() + "\n\nRestart the standalone unicd service.\n")
		case "status":
			b.WriteString("Usage: unic daemon status [--json]\n\nInspect daemon state without starting a temporary service.\n")
		case "logs":
			b.WriteString("Usage: unic daemon logs [-n LINES] [-f|--follow]\n\nPrint the tail of the daemon log file.\n")
		default:
			return daemonUsage, true
		}
		return b.String(), true
	}
	if strings.HasPrefix(name, "device ") {
		return deviceUsage, true
	}
	if strings.HasPrefix(name, "channel ") {
		return channelUsage, true
	}
	if strings.HasPrefix(name, "history ") {
		return historyUsage, true
	}
	if strings.HasPrefix(name, "plugin ") {
		return pluginUsage, true
	}
	if strings.HasPrefix(name, "profile ") {
		return profileUsage, true
	}
	if strings.HasPrefix(name, "dev ") {
		return devUsage, true
	}
	return "", false
}

func formatUsageLine(s string) string {
	return strings.TrimRight(s, "\n")
}
