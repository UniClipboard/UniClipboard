package settings

import (
	"context"

	"github.com/uniclipboard/unic/internal/diagnostics"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/internal/preferences"
)

// Edit binds only the fields the user approved. The implementation owns the
// saved document and applies the edit to the latest accepted revision.
type Edit interface {
	At(revision string) Edit
	ForPlugins(reviewed Plugins) Edit
}

// Editor creates intents without starting work. Only Prepare can reserve a write.
type Editor interface {
	PluginEditor
	PreferencesEditor
	HistorySort(sort string) Edit
	SyncEnabled(on bool) Edit
	TagColor(id, color string) Edit
	TagSidebar(id string, visible bool) Edit
}

// PreferencesEditor creates the intents available on the Settings page.
// The opening keeps write admission and the other editors.
type PreferencesEditor interface {
	Appearance(mode, icon string, system bool) Edit
	Language(language string) Edit
	DeviceName(name string) Edit
	UpdateChannel(channel string) Edit
	Mode(mode string) Edit
	LaunchAtLogin(on bool) Edit
	StartInBackground(on bool) Edit
	DownloadProxy(value string) Edit
	PanelCopyOnly(enabled bool) Edit
	PanelDoubleClick(action string) Edit
	PanelPosition(position string) Edit
	PanelFlipAbove(flip bool) Edit
	PanelActivation(shortcut, doubleTap, cache string) Edit
	PanelActions(stack preferences.DesktopStack, cue preferences.DesktopCue, open preferences.DesktopQuickOpen) Edit
	CopyFeedback(options preferences.CopyFeedback) Edit
	Drop(options preferences.DesktopDrop) Edit
	Notifications(options preferences.DesktopNotifications) Edit
	ExternalAPI(options preferences.ExternalAPI) Edit
	Diagnostics(audit bool, logging diagnostics.Logging, telemetry diagnostics.Telemetry) Edit
	Storage(history preferences.History, budget preferences.Size) Edit
	Inbox(directory string) Edit
	SyncPreferences(options Sync) Edit
	TransportPolicy(policy preferences.TransportPolicy) Edit
	CrossNetworkFileLimit(size preferences.Size) Edit
	Relay(options Relay) Edit
	RelayKey(key string) Edit
	PanelLayouts(id string, layouts map[string]preferences.PanelLayout) Edit
	Shortcuts(bindings map[string][]string) Edit
}

// PluginEditor builds edits for the installed and built-in plugin views.
type PluginEditor interface {
	Preview(enabled bool, options builtinpreview.Settings) Edit
	PluginEnabled(id string, enabled bool) Edit
	PluginErrorPolicy(id, policy string) Edit
	PluginSyncText(id string, on bool) Edit
	PluginSyncImages(id string, on bool) Edit
	PluginSyncFiles(id string, on bool) Edit
	PluginThreshold(id, draft string) (Edit, bool)
	Security(enabled bool, onError string, options builtinsecurity.Settings) Edit
	ClassificationRules(rules []builtinclassify.Rule) Edit
	ClassificationTag(tag string, enabled, defaultEnabled bool) Edit
	PluginMirror(url string) Edit
	GlobalPluginErrorPolicy(policy string) Edit
	MovePlugin(stage []string, id string, delta int) Edit
	CreateInstance(implementation, id string) Edit
	HasPluginThreshold(id string) bool
}

type Write struct {
	Save   func(context.Context) func() error
	Cancel func()
}

type Session interface {
	Editor
	View() *Snapshot
	StackDisplayMode() string
	ToggleStackMode()
	TakeStackEdit() (Edit, bool)
	Prepare(Edit) (Write, error)
	Backup() Backup
}
