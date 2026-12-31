package settings

import (
	"maps"
	"slices"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/preferences"
)

// Edit applies only the named preferences to the latest saved document.
// At binds a form with multiple fields to the revision the user reviewed.
type edit struct {
	apply    func(*config.Config)
	matches  func(*Session) bool
	relayKey *string
	instance *api.PluginInstanceCreate
}

func (e edit) At(revision string) model.Edit {
	e.matches = func(s *Session) bool { return s.saved.Revision == revision }
	return e
}

func ColorMode(mode string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.ColorMode = mode }}
}

func (Editor) Appearance(mode, icon string, system bool) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.Desktop.ColorMode, c.Desktop.TrayIcon, c.Desktop.SystemWindowFrame = mode, icon, system
	}}
}

func (Editor) Language(language string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.Language = language }}
}

func (Editor) DeviceName(name string) model.Edit {
	return edit{apply: func(c *config.Config) { c.DeviceName = name }}
}

func (Editor) UpdateChannel(channel string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.UpdateChannel = channel }}
}

func (Editor) Mode(mode string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.Mode = mode }}
}

func (Editor) LaunchAtLogin(on bool) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.LaunchAtLogin = on }}
}

func (Editor) StartInBackground(on bool) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.StartInBackground = on }}
}

func (Editor) HistorySort(sort string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.HistorySort = sort }}
}

func (s *Session) StackDisplayMode() string {
	if s.stackMode != "" {
		return s.stackMode
	}
	return s.Current().Config.Desktop.Stack.DisplayModeOrDefault()
}

// The panel allows repeated toggles while a save is pending. Keep only the
// latest intent, without modifying the document being encoded by the worker.
func (s *Session) ToggleStackMode() {
	if s.StackDisplayMode() == config.StackDisplayCue {
		s.stackMode = config.StackDisplayCursor
	} else {
		s.stackMode = config.StackDisplayCue
	}
}

// TakeStackEdit runs after the click and after a successful acknowledgement.
func (s *Session) TakeStackEdit() (model.Edit, bool) {
	if s.pending != nil || s.stackMode == "" {
		return nil, false
	}
	mode := s.stackMode
	s.stackMode = ""
	if mode == s.saved.Config.Desktop.Stack.DisplayModeOrDefault() {
		return nil, false
	}
	return edit{apply: func(c *config.Config) { c.Desktop.Stack.DisplayMode = mode }}, true
}

func (Editor) DownloadProxy(value string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.DownloadProxy = value }}
}

func (Editor) PanelCopyOnly(enabled bool) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.QuickPanelCopyOnly = enabled }}
}

func (Editor) PanelDoubleClick(action string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.QuickPanelDoubleClick = action }}
}

func (Editor) PanelPosition(position string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.QuickPanelPosition = position }}
}

func (Editor) PanelFlipAbove(flip bool) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.QuickPanelFlipAbove = &flip }}
}

func (Editor) PanelActivation(shortcut, doubleTap, cache string) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.Desktop.QuickPanelShortcut = shortcut
		c.Desktop.QuickPanelDoubleTap = doubleTap
		c.Desktop.QuickPanelCache = cache
	}}
}

func (Editor) PanelActions(stack config.DesktopStack, cue config.DesktopCue, open config.DesktopQuickOpen) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.Desktop.Stack, c.Desktop.Cue, c.Desktop.QuickOpen = stack, cue, open
	}}
}

func (Editor) Drop(options preferences.DesktopDrop) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.Drop = options }}
}

func (Editor) CopyFeedback(options preferences.CopyFeedback) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.CopyFeedback = options }}
}

func (Editor) Notifications(options config.DesktopNotifications) model.Edit {
	return edit{apply: func(c *config.Config) { c.Desktop.Notifications = options }}
}

func (Editor) ExternalAPI(options preferences.ExternalAPI) model.Edit {
	return edit{apply: func(c *config.Config) { c.ExternalAPI = config.ExternalAPI(options) }}
}

func (Editor) Diagnostics(audit bool, logging observability.Logging, telemetry observability.Telemetry) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.Audit.Enabled, c.Logging, c.Telemetry = audit, logging, telemetry
	}}
}

func (Editor) Storage(history config.History, budget config.Size) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.History, c.Storage.MaxBytes = history, budget
		c.History.ExcludedTags = slices.Clone(history.ExcludedTags)
	}}
}

func (Editor) Inbox(directory string) model.Edit {
	return edit{apply: func(c *config.Config) { c.Storage.Inbox = directory }}
}

func (Editor) SyncEnabled(on bool) model.Edit {
	return edit{apply: func(c *config.Config) { c.Sync.Enabled = on }}
}

func (Editor) SyncPreferences(options model.Sync) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.Sync.Enabled, c.Sync.Automatic, c.Sync.OnRestore = options.Enabled, options.Automatic, options.OnRestore
		c.Sync.LanDirect, c.Sync.Files, c.Sync.Directories = options.LanDirect, options.Files, options.Directories
	}}
}

func (Editor) TransportPolicy(policy config.TransportPolicy) model.Edit {
	return edit{apply: func(c *config.Config) { c.Sync.TransportPolicy = policy }}
}

func (Editor) CrossNetworkFileLimit(size config.Size) model.Edit {
	return edit{apply: func(c *config.Config) { c.Sync.CrossNetworkFileMaxBytes = size }}
}

func (Editor) Relay(options model.Relay) model.Edit {
	return edit{apply: func(c *config.Config) {
		if c.Sync.Relay.URL != options.URL {
			c.Sync.Relay.AccessKeySet = false
		}
		c.Sync.Relay.URL, c.Sync.Relay.Enabled, c.Sync.Relay.MaxBytes = options.URL, options.Enabled, options.MaxBytes
	}}
}

// RelayKey distinguishes an explicit clear from an ordinary preference edit.
func (Editor) RelayKey(key string) model.Edit { return edit{relayKey: &key} }

func (Editor) Shortcuts(bindings map[string][]string) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.Desktop.Shortcuts = maps.Clone(bindings)
		for id, keys := range bindings {
			c.Desktop.Shortcuts[id] = slices.Clone(keys)
		}
	}}
}

func (Editor) TagColor(id, color string) model.Edit {
	return edit{apply: func(c *config.Config) {
		colors := make(map[string]string, len(c.Desktop.TagColors)+1)
		maps.Copy(colors, c.Desktop.TagColors)
		colors[model.TagKey(id)] = color
		c.Desktop.TagColors = colors
	}}
}

func (Editor) TagSidebar(id string, visible bool) model.Edit {
	return edit{apply: func(c *config.Config) {
		prefs := make(map[string]bool, len(c.Desktop.TagSidebar)+1)
		maps.Copy(prefs, c.Desktop.TagSidebar)
		prefs[model.TagKey(id)] = visible
		c.Desktop.TagSidebar = prefs
	}}
}

func (Editor) PanelLayouts(id string, layouts map[string]preferences.PanelLayout) model.Edit {
	return edit{apply: func(c *config.Config) {
		c.Desktop.QuickPanelLayout = id
		c.Desktop.QuickPanelLayouts = maps.Clone(layouts)
		for name, l := range layouts {
			l.Modes = maps.Clone(l.Modes)
			for mode, bindings := range l.Modes {
				cloned := maps.Clone(bindings)
				for action, keys := range bindings {
					cloned[action] = slices.Clone(keys)
				}
				l.Modes[mode] = cloned
			}
			c.Desktop.QuickPanelLayouts[name] = l
		}
	}}
}
