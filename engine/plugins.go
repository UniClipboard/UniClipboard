package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/plugin"
)

// ActionResult is the commit of the new item (for commit_text) or the validated
// host intent (for open_url, notify or export_file, where HistoryID is empty).
type ActionResult struct {
	SubmissionResult
	Effect *api.ActionEffect `json:"effect,omitempty"`
}

// MatchCueActions evaluates enabled Cue actions purely in memory against a
// persisted item without waking any plugin. Results are sorted by Priority
// desc, plugin order asc, Key asc.
func (e *Engine) MatchCueActions(in api.CueMatchInput) []api.CueAction {
	return e.plugs.MatchCueActions(in)
}

// ListActions returns the actions that are available, sorted by key.
func (e *Engine) ListActions(ctx context.Context) ([]api.ActionInfo, error) {
	result, err := e.sub.ListActions(ctx)
	return result, publicError(err)
}

// RunAction runs one action on a stored content item. A commit_text result is
// committed as a new item (origin "action") and annotated by captured processors.
// open_url, notify and export_file return validated host intents without a new
// history item. Nothing is written to the system clipboard, the source is
// unchanged and a failed run creates no history item.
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
func (e *Engine) ReplaceExternalPlugins(ctx context.Context, instances []api.PluginInstance, commit func() error) (failure error) {
	return publicError(e.plugs.ReplaceExternalPlugins(ctx, instances, commit))
}

// SupportsLivePluginStart reports whether an external process can be added
// without rebuilding the Engine's processing chain or peer session registry.
func SupportsLivePluginStart(spec plugin.Spec) bool {
	return plugins.SupportsLiveStart(spec)
}

// StartExternalPlugin adds an inactive external Go Action or external-channel
// backend. The host persists enablement through commit before publication.
func (e *Engine) StartExternalPlugin(ctx context.Context, in api.PluginInstance, policy api.BackendSyncPolicy, commit func() error) error {
	return publicError(e.plugs.StartExternalPlugin(ctx, in, policy, commit))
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

func outActionResult(v submission.ActionResult) ActionResult {
	return ActionResult{SubmissionResult: outSubmissionResult(v.SubmissionResult), Effect: v.Effect}
}
