package api

import (
	"time"

	"github.com/uniclipboard/unic/plugin"
)

// PluginInstance is one plugin in the processing order of engine.Options.Plugins.
// Set either Plugin (runs inside the host process, e.g. built-ins) or Process
// (a Go plugin run as a child process over the plugin RPC protocol).
type PluginInstance struct {
	// ID is the local runtime instance. Empty uses the implementation ID.
	// Distinct IDs are supported for external Go sync backends only.
	ID      PluginID
	Plugin  plugin.Plugin
	Process *PluginProcess
	Config  plugin.Config
	// Disabled keeps the plugin in the list, with its description checked and
	// its ID reserved, but does not start it or let it see anything.
	Disabled bool
	// ImageFilesAsImages opts an external process into PNG projection of one image file.
	ImageFilesAsImages bool
	// Events the plugin subscribes to. Processors take clipboard.captured and
	// clipboard.received (default: both); observers take clipboard.committed,
	// updated, deleted and expired (default: all four). When the list is not
	// empty, every capability the plugin has needs at least one of its events.
	Events []string
	// Builtin marks a plugin the host assembled itself (builtin.tailcat). Only
	// a Builtin instance may carry the reserved built-in ID.
	Builtin bool
	// OnError is what a failed processor means for syncing: "continue"
	// (default) or "block_sync".
	OnError string
}

// PluginProcess describes a plugin executable. The engine verifies the
// digest, starts it with a minimal environment, and requires its handshake
// to present exactly Spec.
type PluginProcess struct {
	Path   string // absolute path
	SHA256 string // hex digest the executable must match
	Args   []string
	Env    []string // extra KEY=VALUE; nothing else is inherited
	Dir    string   // private data directory and working directory
	Spec   plugin.Spec
	// Timeouts override the defaults when non-zero; mainly for tests.
	Options PluginProcessOptions
}

// PluginProcessOptions configures callbacks, timeouts and restart limits.
// Zero values use the process defaults.
type PluginProcessOptions struct {
	// Notify receives host.notify messages (already bounded and rate limited).
	Notify         func(message string)
	ProcessTimeout time.Duration // 200ms
	SendTimeout    time.Duration // 10m, one backend.send
	ActionTimeout  time.Duration // 10s
	StopTimeout    time.Duration // 5s
	CancelGrace    time.Duration // 1s
	StartTimeout   time.Duration // 5s handshake
	Backoff        []time.Duration
	MaxRestarts    int           // 3
	RestartWindow  time.Duration // 60s
	// MaxActionBytes caps an action result (default rpc.MaxActionLen).
	MaxActionBytes int
}
