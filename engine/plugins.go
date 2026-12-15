package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/plugin"
)

// ActionResult is the commit of the new item (for commit_text) or the validated
// host intent (for open_url, where HistoryID is empty).
type ActionResult struct {
	SubmissionResult
	Effect *api.ActionEffect `json:"effect,omitempty"`
}

// PluginInstance is one plugin in the processing order of Options.Plugins.
// Set either Plugin (runs inside the host process, e.g. built-ins) or Process
// (a Go plugin run as a child process over the plugin RPC protocol).
type PluginInstance struct {
	// ID is the local runtime instance. Empty uses the implementation ID.
	// Distinct IDs are supported for external Go sync backends only.
	ID      api.PluginID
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
	Options pluginproc.Options
}

// MatchCueActions evaluates enabled Cue actions purely in memory against a
// persisted item without waking any plugin. Results are sorted by Priority
// desc, plugin order asc, Key asc.
func (e *Engine) MatchCueActions(in api.CueMatchInput) []api.CueAction {
	return e.sub.MatchCueActions(in)
}

// ListActions returns the actions that are available, sorted by key.
func (e *Engine) ListActions(ctx context.Context) ([]api.ActionInfo, error) {
	result, err := e.sub.ListActions(ctx)
	return result, publicError(err)
}

// RunAction runs one action on a stored content item and commits the result as a
// new item (origin "action"). Nothing is written to the system clipboard, the
// source is unchanged and a failed run leaves nothing behind. The captured
// processors still annotate the new item.
func (e *Engine) RunAction(ctx context.Context, req api.RunActionRequest) (ActionResult, error) {
	result, err := e.sub.RunAction(ctx, req)
	return outActionResult(result), publicError(err)
}

// PreparePlainTextHistory commits a plain-text result for the host's plain paste
// command. The host checks for a stored text/plain representation before calling.
func (e *Engine) PreparePlainTextHistory(ctx context.Context, request api.RequestID, source api.HistoryID) (api.HistoryID, error) {
	result, err := e.sub.PreparePlainTextHistory(ctx, request, source)
	return result, publicError(err)
}

// ResolveHistoryOpenPath returns the existing absolute local file or directory
// path backing a stored history item for host-owned Quick Open.
func (e *Engine) ResolveHistoryOpenPath(ctx context.Context, id api.HistoryID) (string, error) {
	result, err := e.sub.ResolveHistoryOpenPath(ctx, id)
	return result, publicError(err)
}

// ReloadLuaPlugin rebuilds a Lua plugin from source (empty: its original
// source) and swaps it in at a callback boundary. If the new script fails to
// load, init or start, the old one keeps running. A plugin that failed a
// callback is unavailable until this succeeds.
func (e *Engine) ReloadLuaPlugin(ctx context.Context, id api.PluginID, source string) error {
	return publicError(e.plugs.ReloadLuaPlugin(ctx, id, source))
}

// ConfigureLuaPlugin starts a replacement with cfg before committing the host
// settings. A failed commit discards the replacement.
func (e *Engine) ConfigureLuaPlugin(ctx context.Context, id api.PluginID, cfg plugin.Config, commit func() error) error {
	return publicError(e.plugs.ConfigureLuaPlugin(ctx, id, cfg, commit))
}

// ReplaceExternalPlugins updates active instances of one implementation as a
// group. Both versions must support live start and have the same capability
// class. The previous executables are restarted if preparation or commit fails.
// The caller's installation transaction owns rollback of its persisted pin.
func (e *Engine) ReplaceExternalPlugins(ctx context.Context, instances []PluginInstance, commit func() error) (failure error) {
	return publicError(e.plugs.ReplaceExternalPlugins(ctx, convertList(instances, inPluginInstance), commit))
}

// SupportsLivePluginStart reports whether an external process can be added
// without rebuilding the Engine's processing chain or peer session registry.
func SupportsLivePluginStart(spec plugin.Spec) bool {
	return plugins.SupportsLiveStart(spec)
}

// StartExternalPlugin adds an inactive external Go Action or external-channel
// backend. The host persists enablement through commit before publication.
func (e *Engine) StartExternalPlugin(ctx context.Context, in PluginInstance, policy api.BackendSyncPolicy, commit func() error) error {
	return publicError(e.plugs.StartExternalPlugin(ctx, inPluginInstance(in), policy, commit))
}

// StopExternalPlugin stops and unregisters a running external Go Action,
// Enricher, or external-channel backend without restarting the Engine.
// The caller's commit persists disabled state before the process is closed.
func (e *Engine) StopExternalPlugin(ctx context.Context, id api.PluginID, commit func() error) error {
	return publicError(e.plugs.StopExternalPlugin(ctx, id, commit))
}

// RestartPlugin starts a process plugin again after it gave up (state
// "unavailable") following repeated crashes. In-process plugins and plugins
// that are running are not restartable.
func (e *Engine) RestartPlugin(ctx context.Context, id api.PluginID) error {
	return publicError(e.plugs.RestartPlugin(ctx, id))
}

func inPluginInstance(v PluginInstance) plugins.InstanceSpec {
	return plugins.InstanceSpec{
		ID:                 v.ID,
		Plugin:             v.Plugin,
		Process:            (*plugins.ProcessSpec)(v.Process),
		Config:             v.Config,
		Disabled:           v.Disabled,
		ImageFilesAsImages: v.ImageFilesAsImages,
		Events:             v.Events,
		Builtin:            v.Builtin,
		OnError:            v.OnError,
	}
}

func outActionResult(v submission.ActionResult) ActionResult {
	return ActionResult{SubmissionResult: outSubmissionResult(v.SubmissionResult), Effect: v.Effect}
}
