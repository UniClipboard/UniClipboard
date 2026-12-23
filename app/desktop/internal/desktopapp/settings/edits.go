package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"

	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

// Edit applies only the named preferences to the latest saved document.
// At binds a form with multiple fields to the revision the user reviewed.
type Edit struct {
	apply    func(*config.Config)
	matches  func(*config.State) bool
	relayKey *string
	instance *api.PluginInstanceCreate
}

func (e Edit) At(revision string) Edit {
	e.matches = func(saved *config.State) bool { return saved.Revision == revision }
	return e
}

func ColorMode(mode string) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.ColorMode = mode }}
}

func Appearance(mode, icon string, system bool) Edit {
	return Edit{apply: func(c *config.Config) {
		c.Desktop.ColorMode, c.Desktop.TrayIcon, c.Desktop.SystemWindowFrame = mode, icon, system
	}}
}

func Language(language string) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.Language = language }}
}

func DeviceName(name string) Edit {
	return Edit{apply: func(c *config.Config) { c.DeviceName = name }}
}

func UpdateChannel(channel string) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.UpdateChannel = channel }}
}

func Mode(mode string) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.Mode = mode }}
}

func LaunchAtLogin(on bool) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.LaunchAtLogin = on }}
}

func StartInBackground(on bool) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.StartInBackground = on }}
}

func HistorySort(sort string) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.HistorySort = sort }}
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
func (s *Session) TakeStackEdit() (Edit, bool) {
	if s.pending != nil || s.stackMode == "" {
		return Edit{}, false
	}
	mode := s.stackMode
	s.stackMode = ""
	if mode == s.saved.Config.Desktop.Stack.DisplayModeOrDefault() {
		return Edit{}, false
	}
	return Edit{apply: func(c *config.Config) { c.Desktop.Stack.DisplayMode = mode }}, true
}

func PanelPosition(position string) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.QuickPanelPosition = position }}
}

func PanelFlipAbove(flip bool) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.QuickPanelFlipAbove = &flip }}
}

func PanelActivation(shortcut, doubleTap, cache string) Edit {
	return Edit{apply: func(c *config.Config) {
		c.Desktop.QuickPanelShortcut = shortcut
		c.Desktop.QuickPanelDoubleTap = doubleTap
		c.Desktop.QuickPanelCache = cache
	}}
}

func PanelActions(stack config.DesktopStack, cue config.DesktopCue, open config.DesktopQuickOpen) Edit {
	return Edit{apply: func(c *config.Config) {
		c.Desktop.Stack, c.Desktop.Cue, c.Desktop.QuickOpen = stack, cue, open
	}}
}

func Notifications(options config.DesktopNotifications) Edit {
	return Edit{apply: func(c *config.Config) { c.Desktop.Notifications = options }}
}

func ExternalAPI(options config.ExternalAPI) Edit {
	return Edit{apply: func(c *config.Config) { c.ExternalAPI = options }}
}

func Diagnostics(audit bool, logging observability.Logging, telemetry observability.Telemetry) Edit {
	return Edit{apply: func(c *config.Config) {
		c.Audit.Enabled, c.Logging, c.Telemetry = audit, logging, telemetry
	}}
}

func Storage(history config.History, budget config.Size) Edit {
	return Edit{apply: func(c *config.Config) {
		c.History, c.Storage.MaxBytes = history, budget
		c.History.ExcludedTags = slices.Clone(history.ExcludedTags)
	}}
}

func Inbox(directory string) Edit {
	return Edit{apply: func(c *config.Config) { c.Storage.Inbox = directory }}
}

func SyncEnabled(on bool) Edit {
	return Edit{apply: func(c *config.Config) { c.Sync.Enabled = on }}
}

func SyncPreferences(options config.Sync) Edit {
	return Edit{apply: func(c *config.Config) {
		c.Sync.Enabled, c.Sync.Automatic, c.Sync.OnRestore = options.Enabled, options.Automatic, options.OnRestore
		c.Sync.LanDirect, c.Sync.Files, c.Sync.Directories = options.LanDirect, options.Files, options.Directories
	}}
}

func TransportPolicy(policy config.TransportPolicy) Edit {
	return Edit{apply: func(c *config.Config) { c.Sync.TransportPolicy = policy }}
}

func CrossNetworkFileLimit(size config.Size) Edit {
	return Edit{apply: func(c *config.Config) { c.Sync.CrossNetworkFileMaxBytes = size }}
}

func Relay(options config.RelaySync) Edit {
	return Edit{apply: func(c *config.Config) {
		if c.Sync.Relay.URL != options.URL {
			c.Sync.Relay.AccessKeySet = false
		}
		c.Sync.Relay.URL, c.Sync.Relay.Enabled, c.Sync.Relay.MaxBytes = options.URL, options.Enabled, options.MaxBytes
	}}
}

// RelayKey distinguishes an explicit clear from an ordinary preference edit.
func RelayKey(key string) Edit { return Edit{relayKey: &key} }

func Shortcuts(bindings map[string][]string) Edit {
	return Edit{apply: func(c *config.Config) {
		c.Desktop.Shortcuts = maps.Clone(bindings)
		for id, keys := range bindings {
			c.Desktop.Shortcuts[id] = slices.Clone(keys)
		}
	}}
}

// WithShortcut preserves the distinction between defaults (nil) and a
// disabled action (a non-nil empty list) when checking a proposed binding.
func WithShortcut(desktop config.Desktop, id string, keys []string) (map[string][]string, error) {
	next := make(map[string][]string, len(desktop.Shortcuts)+1)
	maps.Copy(next, desktop.Shortcuts)
	if keys == nil {
		delete(next, id)
	} else {
		next[id] = keys
	}
	if err := desktopkeys.Validate(next, desktop.QuickPanelShortcutForPlatform()); err != nil {
		return nil, err
	}
	return next, nil
}

// TagKey keeps user tag names out of the presentation preferences.
func TagKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func TagColor(id, color string) Edit {
	return Edit{apply: func(c *config.Config) {
		colors := make(map[string]string, len(c.Desktop.TagColors)+1)
		maps.Copy(colors, c.Desktop.TagColors)
		colors[TagKey(id)] = color
		c.Desktop.TagColors = colors
	}}
}

func TagSidebar(id string, visible bool) Edit {
	return Edit{apply: func(c *config.Config) {
		prefs := make(map[string]bool, len(c.Desktop.TagSidebar)+1)
		maps.Copy(prefs, c.Desktop.TagSidebar)
		prefs[TagKey(id)] = visible
		c.Desktop.TagSidebar = prefs
	}}
}
