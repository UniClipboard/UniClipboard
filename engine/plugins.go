package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/engine/internal/usecase"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/plugin"
)

// ActionInfo describes one action a plugin offers.
type ActionInfo struct {
	Key         string                `json:"key"` // plugin ID + "/" + action ID
	PluginID    PluginID              `json:"plugin_id"`
	ID          string                `json:"id"`
	Title       string                `json:"title"`
	Icon        string                `json:"icon,omitempty"`
	Accepts     []string              `json:"accepts"` // text, image, files
	Effect      string                `json:"effect,omitempty"`
	Placements  []string              `json:"placements"`   // history.item_menu, history.toolbar, quick_panel, cue
	PostActions []string              `json:"post_actions"` // copy, notify, present, select, none
	Cue         *plugin.ActionCueSpec `json:"cue,omitempty"`
}

// ActionExportFile describes a validated host-owned file export intent for one
// source history part (effect="export_file").
type ActionExportFile struct {
	HistoryID     HistoryID `json:"history_id"`
	PartIndex     int       `json:"part_index"`
	SuggestedName string    `json:"suggested_name"`
	MIME          string    `json:"mime"`
}

// ActionEffect carries a bounded non-history result returned by RunAction
// ("open_url", "notify", or "export_file"). It is returned only in the
// synchronous response to the triggering caller and never written to events,
// logs, or telemetry.
type ActionEffect struct {
	Kind   string            `json:"kind"`             // open_url | notify | export_file
	URL    string            `json:"url,omitempty"`    // validated http(s) or mailto URL (effect="open_url")
	Notice string            `json:"notice,omitempty"` // validated single-line status notice (effect="notify")
	Export *ActionExportFile `json:"export,omitempty"` // validated source-part export intent (effect="export_file")
}

// CueAction is one content-free matched plugin Cue action metadata entry.
type CueAction struct {
	Key      string   `json:"key"`
	PluginID PluginID `json:"plugin_id"`
	Title    string   `json:"title"`
	Icon     string   `json:"icon,omitempty"`
	Priority int      `json:"priority,omitempty"`
}

// CueMatch is emitted when a persisted history commit completes. It never
// carries clipboard text, URLs, notices, or file paths.
type CueMatch struct {
	HistoryID  HistoryID   `json:"history_id"`
	OriginKind string      `json:"origin_kind"`
	ItemType   string      `json:"item_type"`
	Tags       []string    `json:"tags,omitempty"`
	Actions    []CueAction `json:"actions,omitempty"`
}

// CueMatchInput describes a persisted item for zero-wake in-memory Cue matching.
type CueMatchInput struct {
	OriginKind string
	ItemType   string
	Tags       []string
	Text       string
	SizeBytes  int64
	Formats    []string
}

// RunActionRequest names an action and the history item to run it on. The
// RequestID is idempotent like CommitContent's: a retry never runs it twice.
type RunActionRequest struct {
	CancelOnContext bool // opt in to cancel admitted work when the caller context ends
	RequestID       RequestID
	Key             string
	HistoryID       HistoryID
}

// ActionResult is the commit of the new item (for commit_text) or the validated
// host intent (for open_url, where HistoryID is empty).
type ActionResult struct {
	SubmissionResult
	Effect *ActionEffect `json:"effect,omitempty"`
}

// LuaPluginSpec declares one Lua plugin. The host supplies the source; the
// engine never reads files. The script's returned table must repeat ID,
// Version, APIVersion and Capabilities exactly. Lua cannot be a sync backend.
type LuaPluginSpec struct {
	ID             string
	Version        string
	APIVersion     int
	Capabilities   []string
	ProcessorStage string
	Source         string
	Config         plugin.Config
	Disabled       bool
	Events         []string
	OnError        string // "continue" (default) or "block_sync"
}

// PluginInstance is one plugin in the processing order of Options.Plugins.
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
	Options pluginproc.Options
}

// MatchCueActions evaluates enabled Cue actions purely in memory against a
// persisted item without waking any plugin. Results are sorted by Priority
// desc, plugin order asc, Key asc.
func (e *Engine) MatchCueActions(in CueMatchInput) []CueAction {
	return convertList(e.sub.MatchCueActions(submission.CueMatchInput(in)), outCueAction)
}

// ListActions returns the actions that are available, sorted by key.
func (e *Engine) ListActions(ctx context.Context) ([]ActionInfo, error) {
	result, err := e.sub.ListActions(ctx)
	return convertList(result, outActionInfo), publicError(err)
}

// RunAction runs one action on a stored content item and commits the result as a
// new item (origin "action"). Nothing is written to the system clipboard, the
// source is unchanged and a failed run leaves nothing behind. The captured
// processors still annotate the new item.
func (e *Engine) RunAction(ctx context.Context, req RunActionRequest) (ActionResult, error) {
	result, err := e.sub.RunAction(ctx, inRunActionRequest(req))
	return outActionResult(result), publicError(err)
}

// PreparePlainTextHistory commits a plain-text result for the host's plain paste
// command. The host checks for a stored text/plain representation before calling.
func (e *Engine) PreparePlainTextHistory(ctx context.Context, request RequestID, source HistoryID) (HistoryID, error) {
	result, err := e.sub.PreparePlainTextHistory(ctx, ids.Request(request), ids.History(source))
	return HistoryID(result), publicError(err)
}

// ResolveHistoryOpenPath returns the existing absolute local file or directory
// path backing a stored history item for host-owned Quick Open.
func (e *Engine) ResolveHistoryOpenPath(ctx context.Context, id HistoryID) (string, error) {
	result, err := e.sub.ResolveHistoryOpenPath(ctx, ids.History(id))
	return result, publicError(err)
}

// ReloadLuaPlugin rebuilds a Lua plugin from source (empty: its original
// source) and swaps it in at a callback boundary. If the new script fails to
// load, init or start, the old one keeps running. A plugin that failed a
// callback is unavailable until this succeeds.
func (e *Engine) ReloadLuaPlugin(ctx context.Context, id PluginID, source string) error {
	return publicError(e.instance().ReloadLuaPlugin(ctx, ids.Plugin(id), source))
}

// ConfigureLuaPlugin starts a replacement with cfg before committing the host
// settings. A failed commit discards the replacement.
func (e *Engine) ConfigureLuaPlugin(ctx context.Context, id PluginID, cfg plugin.Config, commit func() error) error {
	return publicError(e.instance().ConfigureLuaPlugin(ctx, ids.Plugin(id), cfg, commit))
}

// ReplaceExternalPlugins updates active instances of one implementation as a
// group. Both versions must support live start and have the same capability
// class. The previous executables are restarted if preparation or commit fails.
// The caller's installation transaction owns rollback of its persisted pin.
func (e *Engine) ReplaceExternalPlugins(ctx context.Context, instances []PluginInstance, commit func() error) (failure error) {
	return publicError(e.instance().ReplaceExternalPlugins(ctx, convertList(instances, inPluginInstance), commit))
}

// SupportsLivePluginStart reports whether an external process can be added
// without rebuilding the Engine's processing chain or peer session registry.
func SupportsLivePluginStart(spec plugin.Spec) bool {
	return plugins.SupportsLiveStart(spec)
}

// StartExternalPlugin adds an inactive external Go Action or external-channel
// backend. The host persists enablement through commit before publication.
func (e *Engine) StartExternalPlugin(ctx context.Context, in PluginInstance, policy BackendSyncPolicy, commit func() error) error {
	return publicError(e.instance().StartExternalPlugin(ctx, inPluginInstance(in), usecase.BackendSyncPolicy(policy), commit))
}

// StopExternalPlugin stops and unregisters a running external Go Action,
// Enricher, or external-channel backend without restarting the Engine.
// The caller's commit persists disabled state before the process is closed.
func (e *Engine) StopExternalPlugin(ctx context.Context, id PluginID, commit func() error) error {
	return publicError(e.instance().StopExternalPlugin(ctx, ids.Plugin(id), commit))
}

// RestartPlugin starts a process plugin again after it gave up (state
// "unavailable") following repeated crashes. In-process plugins and plugins
// that are running are not restartable.
func (e *Engine) RestartPlugin(ctx context.Context, id PluginID) error {
	return publicError(e.instance().RestartPlugin(ctx, ids.Plugin(id)))
}

func inPluginInstance(v PluginInstance) usecase.PluginInstance {
	return usecase.PluginInstance{
		ID:                 ids.Plugin(v.ID),
		Plugin:             v.Plugin,
		Process:            (*usecase.PluginProcess)(v.Process),
		Config:             v.Config,
		Disabled:           v.Disabled,
		ImageFilesAsImages: v.ImageFilesAsImages,
		Events:             v.Events,
		Builtin:            v.Builtin,
		OnError:            v.OnError,
	}
}

func inRunActionRequest(v RunActionRequest) submission.RunActionRequest {
	return submission.RunActionRequest{CancelOnContext: v.CancelOnContext, RequestID: ids.Request(v.RequestID), Key: v.Key, HistoryID: ids.History(v.HistoryID)}
}

func outActionEffect(v operations.ActionEffect) ActionEffect {
	return ActionEffect{Kind: v.Kind, URL: v.URL, Notice: v.Notice, Export: convertPtr(v.Export, outActionExportFile)}
}

func outActionExportFile(v operations.ActionExportFile) ActionExportFile {
	return ActionExportFile{HistoryID: HistoryID(v.HistoryID), PartIndex: v.PartIndex, SuggestedName: v.SuggestedName, MIME: v.MIME}
}

func outActionInfo(v submission.ActionInfo) ActionInfo {
	return ActionInfo{
		Key:         v.Key,
		PluginID:    PluginID(v.PluginID),
		ID:          v.ID,
		Title:       v.Title,
		Icon:        v.Icon,
		Accepts:     v.Accepts,
		Effect:      v.Effect,
		Placements:  v.Placements,
		PostActions: v.PostActions,
		Cue:         v.Cue,
	}
}

func outActionResult(v submission.ActionResult) ActionResult {
	return ActionResult{SubmissionResult: outSubmissionResult(v.SubmissionResult), Effect: convertPtr(v.Effect, outActionEffect)}
}

func outCueAction(v submission.CueAction) CueAction {
	return CueAction{
		Key:      v.Key,
		PluginID: PluginID(v.PluginID),
		Title:    v.Title,
		Icon:     v.Icon,
		Priority: v.Priority,
	}
}

func outCueMatch(v submission.CueMatch) CueMatch {
	return CueMatch{
		HistoryID:  HistoryID(v.HistoryID),
		OriginKind: v.OriginKind,
		ItemType:   v.ItemType,
		Tags:       v.Tags,
		Actions:    convertList(v.Actions, outCueAction),
	}
}
