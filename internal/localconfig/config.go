// Package config loads unic's TOML configuration file and keeps it current:
// the file is watched and every valid save takes effect at once. See
// docs/decisions/proposed/0002-config-file.md.
package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/downloadproxy"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/internal/tcnet/derpurl"
)

// Size is a byte count written as an integer or as a string like "512MB".
type Size int64

func (s *Size) UnmarshalTOML(v any) error {
	switch v := v.(type) {
	case int64:
		*s = Size(v)
		return nil
	case string:
		n, err := ParseSize(v)
		*s = Size(n)
		return err
	}
	return errors.New(`must be a number of bytes or a string like "512MB"`)
}

// ParseSize parses "123", "64KB", "512MB", "2GiB" (units are powers of 1024).
func ParseSize(str string) (int64, error) {
	t := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(str), " ", ""))
	mult := int64(1)
	for _, u := range []struct {
		suf string
		m   int64
	}{{"KIB", 1 << 10}, {"MIB", 1 << 20}, {"GIB", 1 << 30}, {"KB", 1 << 10}, {"MB", 1 << 20}, {"GB", 1 << 30}, {"B", 1}} {
		if strings.HasSuffix(t, u.suf) {
			mult, t = u.m, strings.TrimSuffix(t, u.suf)
			break
		}
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil || n < 0 || n > (1<<62)/mult {
		return 0, fmt.Errorf("invalid size %q", str)
	}
	return n * mult, nil
}

// Config is the effective configuration.
type Config struct {
	Audit struct {
		Enabled bool `toml:"enabled" json:"enabled"`
	} `toml:"audit" json:"audit"`
	Desktop       Desktop                 `toml:"desktop" json:"desktop"`
	Logging       observability.Logging   `toml:"logging" json:"logging"`
	Telemetry     observability.Telemetry `toml:"telemetry" json:"telemetry"`
	DeviceName    string                  `toml:"device_name" json:"device_name"`
	RendezvousURL string                  `toml:"rendezvous_url" json:"rendezvous_url"`
	Sync          Sync                    `toml:"sync" json:"sync"`
	Plugins       Plugins                 `toml:"plugins" json:"plugins"`
	History       History                 `toml:"history" json:"history"`
	Storage       Storage                 `toml:"storage" json:"storage"`
	ExternalAPI   ExternalAPI             `toml:"external_api" json:"external_api"`
}

// ExternalAPI configures the optional HTTP clipboard listener.
// Listening and ListenError are runtime-only status fields populated by the
// service on ConfigState and never written to config.toml.
type ExternalAPI struct {
	Enabled     bool   `toml:"enabled" json:"enabled"`
	Listen      string `toml:"listen" json:"listen"`
	AllowRead   bool   `toml:"allow_read" json:"allow_read"`
	AllowWrite  bool   `toml:"allow_write" json:"allow_write"`
	Listening   bool   `toml:"-" json:"listening,omitempty"`
	ListenError string `toml:"-" json:"listen_error,omitempty"`
}

func (a ExternalAPI) validate() error {
	host, port, err := net.SplitHostPort(a.Listen)
	if err != nil || a.Listen != net.JoinHostPort(host, port) || (host != "127.0.0.1" && host != "::1" && host != "localhost" && host != "0.0.0.0") {
		return errors.New("external_api.listen: use 127.0.0.1, localhost, [::1], or 0.0.0.0 with a port")
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 || strconv.FormatUint(number, 10) != port {
		return errors.New("external_api.listen: use a decimal port from 1 to 65535")
	}
	return nil
}

// Desktop configures the graphical launcher and profile download preferences.
type Desktop struct {
	DownloadProxy string `toml:"download_proxy" json:"download_proxy"`
	ColorMode     string `toml:"color_mode" json:"color_mode"`
	TrayIcon      string `toml:"tray_icon" json:"tray_icon"`
	UpdateChannel string `toml:"update_channel" json:"update_channel"`
	// TagColors maps SHA-256 tag identifiers to local presentation colors. It stores no tag names.
	TagColors map[string]string `toml:"tag_colors,omitempty" json:"tag_colors,omitempty"`
	// TagSidebar uses the same hashed identifiers as TagColors.
	TagSidebar            map[string]bool      `toml:"tag_sidebar,omitempty" json:"tag_sidebar,omitempty"`
	Language              string               `toml:"language" json:"language"`
	Shortcuts             map[string][]string  `toml:"shortcuts,omitempty" json:"shortcuts,omitempty"`
	QuickPanelDoubleTap   string               `toml:"quick_panel_double_tap,omitempty" json:"quick_panel_double_tap,omitempty"`
	QuickPanelDoubleClick string               `toml:"quick_panel_double_click,omitempty" json:"quick_panel_double_click,omitempty"`
	QuickPanelShortcut    string               `toml:"quick_panel_shortcut" json:"quick_panel_shortcut"`
	QuickPanelCache       string               `toml:"quick_panel_cache,omitempty" json:"quick_panel_cache,omitempty"`
	QuickPanelPosition    string               `toml:"quick_panel_position,omitempty" json:"quick_panel_position,omitempty"`
	QuickPanelFlipAbove   *bool                `toml:"quick_panel_flip_above,omitempty" json:"quick_panel_flip_above,omitempty"`
	HistorySort           string               `toml:"history_sort,omitempty" json:"history_sort,omitempty"`
	Mode                  string               `toml:"mode" json:"mode"`
	LaunchAtLogin         bool                 `toml:"launch_at_login" json:"launch_at_login"`
	StartInBackground     bool                 `toml:"start_in_background" json:"start_in_background"`
	SystemWindowFrame     bool                 `toml:"system_window_frame" json:"system_window_frame"`
	Notifications         DesktopNotifications `toml:"notifications" json:"notifications"`
	Cue                   DesktopCue           `toml:"cue" json:"cue"`
	Stack                 DesktopStack         `toml:"stack" json:"stack"`
	QuickOpen             DesktopQuickOpen     `toml:"quick_open" json:"quick_open"`
	// QuickPanelSwappedCtrlSuperLabels reflects a Linux keyboard remap in hints only.
	QuickPanelSwappedCtrlSuperLabels bool `toml:"quick_panel_swapped_ctrl_super_labels,omitempty" json:"quick_panel_swapped_ctrl_super_labels,omitempty"`
}

const (
	// HistorySortRecentUse orders history by last local apply time (falling back to creation time).
	HistorySortRecentUse = "recent_use"
	// HistorySortCreatedAt orders history by creation time descending.
	HistorySortCreatedAt = "created_at"
	// QuickPanelCacheLow retires the hidden Quick Panel after its idle timeout.
	QuickPanelCacheLow = "low"
	// QuickPanelCacheHot keeps the Quick Panel process resident while releasing hidden view resources.
	QuickPanelCacheHot = "hot"

	QuickPanelDoubleClickCopy        = "copy"
	QuickPanelDoubleClickPaste       = "paste"
	QuickPanelDoubleClickPasteReopen = "paste_reopen"
)

// HistorySortOrDefault returns the configured desktop history sort mode,
// defaulting to HistorySortRecentUse ("recent_use") when unset.
func (d Desktop) HistorySortOrDefault() string {
	if d.HistorySort == "" {
		return HistorySortRecentUse
	}
	return d.HistorySort
}

// QuickPanelShortcutForPlatform resolves the stored preset for the current OS.
// A profile copied from Windows retains its Win+V preset in storage.
func (d Desktop) QuickPanelShortcutForPlatform() string {
	if d.QuickPanelShortcut == "Win+V" && runtime.GOOS != "windows" {
		return defaultQuickPanelShortcut()
	}
	return d.QuickPanelShortcut
}

func defaultQuickPanelShortcut() string {
	if runtime.GOOS == "darwin" {
		return "Cmd+Ctrl+V"
	}
	return "Ctrl+Alt+V"
}

// QuickPanelDoubleClickOrDefault keeps unconfigured profiles on copy-only behavior.
func (d Desktop) QuickPanelDoubleClickOrDefault() string {
	if d.QuickPanelDoubleClick == "" {
		return QuickPanelDoubleClickCopy
	}
	return d.QuickPanelDoubleClick
}

// QuickPanelPositionOrDefault returns the configured Quick Panel placement mode,
// defaulting to "center" when unset.
func (d Desktop) QuickPanelPositionOrDefault() string {
	if d.QuickPanelPosition == "" {
		return "center"
	}
	return d.QuickPanelPosition
}

// QuickPanelFlipAboveOrDefault reports whether the Quick Panel reverses its
// vertical layout (bottom-up) when cursor/caret placement opens it above the anchor.
// Defaults to true when unset.
func (d Desktop) QuickPanelFlipAboveOrDefault() bool {
	return d.QuickPanelFlipAbove == nil || *d.QuickPanelFlipAbove
}

// QuickPanelCacheOrDefault returns the hidden Quick Panel process policy,
// defaulting to low occupancy.
func (d Desktop) QuickPanelCacheOrDefault() string {
	if d.QuickPanelCache == "" {
		return QuickPanelCacheLow
	}
	return d.QuickPanelCache
}

// DesktopNotifications configures desktop system and in-app notifications.
// Omitted booleans default to true (enabled).
type DesktopNotifications struct {
	Enabled       *bool `toml:"enabled,omitempty" json:"enabled,omitempty"`
	DevicePairing *bool `toml:"device_pairing,omitempty" json:"device_pairing,omitempty"`
}

// EnabledOrDefault reports whether desktop notifications are globally enabled.
func (n DesktopNotifications) EnabledOrDefault() bool {
	return n.Enabled == nil || *n.Enabled
}

// DevicePairingEnabled reports whether pairing/approval notifications are enabled.
func (n DesktopNotifications) DevicePairingEnabled() bool {
	return n.EnabledOrDefault() && (n.DevicePairing == nil || *n.DevicePairing)
}

const (
	// DefaultCueDurationMS is the default display TTL for the Action Cue pill.
	DefaultCueDurationMS = 5000
	// MinCueDurationMS is the minimum allowed Action Cue TTL in milliseconds.
	MinCueDurationMS = 2000
	// MaxCueDurationMS is the maximum allowed Action Cue TTL in milliseconds.
	MaxCueDurationMS = 15000
	// DefaultCueShortcut is the default ephemeral Cue trigger shortcut.
	DefaultCueShortcut = "Space"
)

// DesktopCue configures the ephemeral Action Cue floating pill.
// Enabled defaults to true; DurationMS defaults to 5000 (2000..15000);
// Shortcut defaults to "Space" ("" disables keyboard triggering);
// AllowLocalCopy defaults to false to prevent local-copy Cue spam.
type DesktopCue struct {
	Enabled        *bool  `toml:"enabled,omitempty" json:"enabled,omitempty"`
	DurationMS     int    `toml:"duration_ms" json:"duration_ms"`
	Shortcut       string `toml:"shortcut" json:"shortcut"`
	AllowLocalCopy *bool  `toml:"allow_local_copy,omitempty" json:"allow_local_copy,omitempty"`
}

// EnabledOrDefault reports whether Action Cue is enabled.
func (c DesktopCue) EnabledOrDefault() bool {
	return c.Enabled == nil || *c.Enabled
}

// AllowLocalCopyOrDefault reports whether plugins may trigger Cue on local_system copies.
func (c DesktopCue) AllowLocalCopyOrDefault() bool {
	return c.AllowLocalCopy != nil && *c.AllowLocalCopy
}

const (
	// StackDisplayCursor follows the mouse pointer with click-through stacked cards.
	StackDisplayCursor = "cursor"
	// StackDisplayCue pins a bottom-center Cue capsule for keyboard-only workflows.
	StackDisplayCue = "cue"
)

// DesktopStack configures the Floating Stack collection and sequential paste overlay.
// DisplayMode defaults to "cursor"; InterceptPaste defaults to true on macOS/Windows.
type DesktopStack struct {
	DisplayMode    string `toml:"display_mode,omitempty" json:"display_mode,omitempty"`
	InterceptPaste *bool  `toml:"intercept_paste,omitempty" json:"intercept_paste,omitempty"`
}

// DisplayModeOrDefault returns the configured Floating Stack display mode,
// defaulting to StackDisplayCursor ("cursor") when unset.
func (s DesktopStack) DisplayModeOrDefault() string {
	if s.DisplayMode == "" {
		return StackDisplayCursor
	}
	return s.DisplayMode
}

// InterceptPasteOrDefault reports whether Floating Stack should temporarily
// intercept Cmd+V / Ctrl+V while queued items are present.
func (s DesktopStack) InterceptPasteOrDefault() bool {
	return s.InterceptPaste == nil || *s.InterceptPaste
}

// DesktopQuickOpen configures host-owned Quick Open actions surfaced in Cue
// (remote_device by default) and History menus.
// URL, Reveal, and File default to true; App, RevealPath, and Email default to false.
type DesktopQuickOpen struct {
	URL        *bool `toml:"url,omitempty" json:"url,omitempty"`
	Reveal     *bool `toml:"reveal,omitempty" json:"reveal,omitempty"`
	File       *bool `toml:"file,omitempty" json:"file,omitempty"`
	App        *bool `toml:"app,omitempty" json:"app,omitempty"`
	RevealPath *bool `toml:"reveal_path,omitempty" json:"reveal_path,omitempty"`
	Email      *bool `toml:"email,omitempty" json:"email,omitempty"`
}

func (q DesktopQuickOpen) URLOrDefault() bool        { return q.URL == nil || *q.URL }
func (q DesktopQuickOpen) RevealOrDefault() bool     { return q.Reveal == nil || *q.Reveal }
func (q DesktopQuickOpen) FileOrDefault() bool       { return q.File == nil || *q.File }
func (q DesktopQuickOpen) AppOrDefault() bool        { return q.App != nil && *q.App }
func (q DesktopQuickOpen) RevealPathOrDefault() bool { return q.RevealPath != nil && *q.RevealPath }
func (q DesktopQuickOpen) EmailOrDefault() bool      { return q.Email != nil && *q.Email }

// DurationOrDefault returns DurationMS if within bounds, otherwise DefaultCueDurationMS.
func (c DesktopCue) DurationOrDefault() int {
	if c.DurationMS < MinCueDurationMS || c.DurationMS > MaxCueDurationMS {
		return DefaultCueDurationMS
	}
	return c.DurationMS
}

func validCueShortcut(shortcut string) bool {
	if shortcut == "" {
		return true
	}
	if len(shortcut) > 64 {
		return false
	}
	parts := strings.Split(shortcut, "+")
	if len(parts) == 0 || len(parts) > 5 {
		return false
	}
	seenMod := make(map[string]bool, len(parts)-1)
	for i := 0; i < len(parts)-1; i++ {
		tok := strings.ToLower(parts[i])
		if tok == "" || parts[i] != strings.TrimSpace(parts[i]) {
			return false
		}
		var canonical string
		switch tok {
		case "ctrl", "control":
			canonical = "ctrl"
		case "alt", "option":
			canonical = "alt"
		case "shift":
			canonical = "shift"
		case "cmd", "meta", "super", "win", "cmdorctrl", "mod":
			canonical = "meta"
		default:
			return false
		}
		if seenMod[canonical] {
			return false
		}
		seenMod[canonical] = true
	}
	key := parts[len(parts)-1]
	if key == "" || key != strings.TrimSpace(key) {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7e {
			return false
		}
	}
	lowerKey := strings.ToLower(key)
	if len(lowerKey) == 1 {
		b := lowerKey[0]
		if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
			return true
		}
		switch b {
		case '-', '=', ',', '.', '/', ';', '\'', '[', ']', '\\', '`':
			return true
		}
		return false
	}
	return slices.Contains(desktopkeys.NamedKeys, lowerKey)
}

// History configures live cleanup.
type History struct {
	AutoCleanup   bool     `toml:"auto_cleanup" json:"auto_cleanup"`
	RetentionDays int      `toml:"retention_days" json:"retention_days"`
	MaxItems      int      `toml:"max_items" json:"max_items"`
	ExcludedTags  []string `toml:"excluded_tags" json:"excluded_tags"`
}

// Storage sets the application storage budget and user-managed receive directory.
type Storage struct {
	MaxBytes Size   `toml:"max_bytes" json:"max_bytes"`
	Inbox    string `toml:"inbox" json:"inbox"`
}

type DirectorySync struct {
	Automatic bool `toml:"automatic" json:"automatic"`
}

type LanDirect struct {
	Enabled bool `toml:"enabled" json:"enabled"`
}

// TransportPolicy restricts outbound data-plane transport routes when Enabled is true.
// P2P, Cloud, and LanDirect may be combined freely; at least one must be true when Enabled is true.
type TransportPolicy struct {
	Enabled   bool `toml:"enabled" json:"enabled"`
	P2P       bool `toml:"p2p" json:"p2p"`
	Cloud     bool `toml:"cloud" json:"cloud"`
	LanDirect bool `toml:"lan_direct" json:"lan_direct"`
}

// RelaySync configures the optional zero-knowledge E2EE HTTP relay fallback
// (separate from Tailcat P2P DERP relays). AccessKey is secret and omitted
// from JSON API responses; AccessKeySet (persisted TOML key) and
// EnvAccessKeySet (service-process UNIC_RELAY_ACCESS_KEY) and OfficialMode
// (service-resolved relay mode) are non-secret output-only indicators.
type RelaySync struct {
	Enabled         bool   `toml:"enabled" json:"enabled"`
	URL             string `toml:"url" json:"url,omitempty"`
	AccessKey       string `toml:"access_key,omitempty" json:"-"`
	AccessKeySet    bool   `toml:"-" json:"access_key_set,omitempty"`
	EnvAccessKeySet bool   `toml:"-" json:"env_access_key_set,omitempty"`
	OfficialMode    *bool  `toml:"-" json:"official_mode,omitempty"`
	MaxBytes        Size   `toml:"max_bytes" json:"max_bytes,omitempty"`
}

type Sync struct {
	Directories              DirectorySync   `toml:"directories" json:"directories"`
	Relay                    RelaySync       `toml:"relay" json:"relay"`
	LanDirect                LanDirect       `toml:"lan_direct" json:"lan_direct"`
	TransportPolicy          TransportPolicy `toml:"transport_policy" json:"transport_policy"`
	CrossNetworkFileMaxBytes Size            `toml:"cross_network_file_max_bytes" json:"cross_network_file_max_bytes"`
	Automatic                bool            `toml:"automatic" json:"automatic"`
	OnRestore                bool            `toml:"on_restore" json:"on_restore"`
	Files                    bool            `toml:"files" json:"files"`
	Enabled                  bool            `toml:"enabled" json:"enabled"`
	// Introductions: devices tell each other which others they vouch for; the
	// result is only a list of candidates (see docs/architecture/identity-and-trust.md).
	Introductions bool `toml:"introductions" json:"introductions"`
	// DERPMapURL optionally overrides the Tailcat DERP map URL (https:// or
	// loopback/private http://). Changes require a service restart.
	DERPMapURL string `toml:"derp_map_url,omitempty" json:"derp_map_url,omitempty"`
}

// OfficialPluginMirrorURL is the default plugin download source.
const OfficialPluginMirrorURL = "https://plugins.uniclipboard.app"

// Plugins holds per-plugin-instance settings for the plugins this build
// ships: builtin.tailcat sync policy and built-in processor switches.
type Plugins struct {
	Instances map[string]Instance `toml:"instances" json:"instances,omitempty"`
	// Lua lists the installed Lua plugins to run, in processing order. Each
	// is a directory under $UNIC_HOME/plugins/lua/ with a spec.toml.
	// Changing the script text takes effect at once; changing this list
	// waits for a restart.
	Lua   []string `toml:"lua" json:"lua,omitempty"`
	Order []string `toml:"order" json:"order,omitempty"`
	// OnError is what a failed processor means for syncing, for every plugin
	// that does not set its own: "continue" (default) or "block_sync".
	OnError string `toml:"on_error" json:"on_error,omitempty"`
	// MirrorURL is the HTTPS base URL for the plugin marketplace and GitHub
	// plugin downloads. An empty value selects direct GitHub access.
	// Changes apply immediately without restarting the service.
	MirrorURL string `toml:"mirror_url" json:"mirror_url,omitempty"`
}

type Instance struct {
	Implementation string      `toml:"implementation" json:"implementation,omitempty"`
	Enabled        *bool       `toml:"enabled" json:"enabled,omitempty"` // omitted: on
	Sync           BackendSync `toml:"sync" json:"sync"`
	// OnError overrides [plugins] on_error for this plugin.
	OnError string `toml:"on_error" json:"on_error,omitempty"`
	// Config is the plugin's own settings (Lua plugins). They live here, not
	// in the plugin directory, so installing or upgrading a plugin never
	// replaces what the user chose.
	Config map[string]any `toml:"config" json:"config,omitempty"`
	// These settings belong to the built-in content classifier.
	Rules               []builtinclassify.Rule `toml:"rules,omitempty" json:"rules,omitempty"`
	DisabledDefaultTags []string               `toml:"disabled_default_tags,omitempty" json:"disabled_default_tags,omitempty"`
	EnabledOptionalTags []string               `toml:"enabled_optional_tags,omitempty" json:"enabled_optional_tags,omitempty"`
	// Preview belongs to the built-in Smart Preview enricher ("builtin.preview").
	Preview *builtinpreview.Settings `toml:"preview,omitempty" json:"preview,omitempty"`
	// Security belongs to the built-in Sensitive Content Guard processor ("builtin.security").
	Security *builtinsecurity.Settings `toml:"security,omitempty" json:"security,omitempty"`
	// CueAllowLocalCopy optionally overrides desktop.cue.allow_local_copy for this plugin.
	CueAllowLocalCopy *bool `toml:"cue_allow_local_copy,omitempty" json:"cue_allow_local_copy,omitempty"`
}

// CueLocalCopyAllowed reports whether pluginID is permitted to trigger Cue on local_system copies.
func (c Config) CueLocalCopyAllowed(pluginID string) bool {
	if in, ok := c.Plugins.Instances[pluginID]; ok && in.CueAllowLocalCopy != nil {
		return *in.CueAllowLocalCopy
	}
	return c.Desktop.Cue.AllowLocalCopyOrDefault()
}

// PluginImplementation resolves a local instance to its installed program.
func (c Config) PluginImplementation(id string) string {
	if impl := c.Plugins.Instances[id].Implementation; impl != "" {
		return impl
	}
	return id
}

var instanceID = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9_-]*)+$`)

// ProcessorSettings is what the host passes a processor plugin: the effective
// on_error policy and its own config.
func (c Config) ProcessorSettings(id string) (onError string, cfg map[string]any) {
	in := c.Plugins.Instances[id]
	switch {
	case in.OnError != "":
		onError = in.OnError
	case c.Plugins.OnError != "":
		onError = c.Plugins.OnError
	default:
		onError = "continue"
	}
	return onError, in.Config
}

// A disabled external instance can retain its host settings across restarts.
func dormantExternalPlugin(id string, in Instance) bool {
	return !strings.HasPrefix(id, "builtin.") && strings.Contains(id, ".") &&
		in.Enabled != nil && !*in.Enabled
}

// ExternalPlugins returns configured external IDs. The order key can also
// include built-ins to position them explicitly.
func (c Config) ExternalPlugins() []string {
	out := slices.DeleteFunc(slices.Clone(c.Plugins.Lua), func(id string) bool { return !c.PluginEnabled(id) })
	for _, id := range c.Plugins.Order {
		if !strings.HasPrefix(id, "builtin.") && c.PluginEnabled(id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// processorSettingsKey is everything of ProcessorSettings that the engine
// fixes at startup, for the plugins that run.
func (c Config) processorSettingsKey() map[string]Instance {
	out := map[string]Instance{}
	ids := append([]string{builtinsecurity.ID, builtinclassify.ID, builtinpreview.ID}, c.ExternalPlugins()...)
	for _, id := range ids {
		oe, cfg := c.ProcessorSettings(id)
		in := c.Plugins.Instances[id]
		if len(in.Rules) == 0 {
			in.Rules = nil
		}
		var preview *builtinpreview.Settings
		if id == builtinpreview.ID {
			oe = ""
			var s builtinpreview.Settings
			if in.Preview != nil {
				s = *in.Preview
			}
			norm := s.Normalized()
			preview = &norm
		}
		var sec *builtinsecurity.Settings
		if id == builtinsecurity.ID {
			var s builtinsecurity.Settings
			if in.Security != nil {
				s = *in.Security
			}
			norm := s.Normalized()
			sec = &norm
		}
		out[id] = Instance{
			Implementation:      in.Implementation,
			OnError:             oe,
			Config:              cfg,
			Rules:               in.Rules,
			DisabledDefaultTags: slices.Sorted(slices.Values(in.DisabledDefaultTags)),
			EnabledOptionalTags: slices.Sorted(slices.Values(in.EnabledOptionalTags)),
			Preview:             preview,
			Security:            sec,
		}
	}
	return out
}

// PluginEnabled reports whether a shipped plugin is switched on.
func (c Config) PluginEnabled(id string) bool {
	in, ok := c.Plugins.Instances[id]
	return !ok || in.Enabled == nil || *in.Enabled
}

// BackendSync is one backend's standard sync policy. Omitted booleans mean
// true; AutoFileMaxBytes 0 means no extra threshold for automatic sends.
type BackendSync struct {
	Text             *bool `toml:"text" json:"text,omitempty"`
	Images           *bool `toml:"images" json:"images,omitempty"`
	Files            *bool `toml:"files" json:"files,omitempty"`
	AutoFileMaxBytes Size  `toml:"auto_file_max_bytes,omitzero" json:"auto_file_max_bytes,omitempty"`
}

func (b BackendSync) policy() engineapi.BackendSyncPolicy {
	on := func(p *bool) bool { return p == nil || *p }
	return engineapi.BackendSyncPolicy{Text: on(b.Text), Images: on(b.Images), Files: on(b.Files), AutoFileMaxBytes: int64(b.AutoFileMaxBytes)}
}

// DefaultTrayIcon is the tray style used when no preference is saved.
const DefaultTrayIcon = "cat"

// ValidTrayIcons lists every supported desktop.tray_icon value in display order.
var ValidTrayIcons = []string{
	"cat",
	"amber-tabby",
	"tuxedo-one-bit",
	"pastel-calico",
	"voxel-siamese",
	"mint-lcd",
	"violet-arcade",
	"moon-dither",
	"tin-robot",
	"golden-shaded",
	"glyph",
}

// IsValidTrayIcon reports whether style is a supported desktop.tray_icon value.
func IsValidTrayIcon(style string) bool {
	return slices.Contains(ValidTrayIcons, style)
}

// Default returns the configuration used for keys the file leaves out.
func Default() Config {
	defaults := engine.DefaultSettings()
	cleanup := defaults.History
	return Config{
		Desktop: Desktop{
			ColorMode:          "system",
			TrayIcon:           DefaultTrayIcon,
			UpdateChannel:      "stable",
			DownloadProxy:      downloadproxy.Automatic,
			Language:           "",
			Mode:               "normal",
			QuickPanelShortcut: defaultQuickPanelShortcut(),
			QuickPanelCache:    QuickPanelCacheLow,
			Cue: DesktopCue{
				DurationMS: DefaultCueDurationMS,
				Shortcut:   DefaultCueShortcut,
			},
		},
		Logging: observability.Default().Logging, Telemetry: observability.Default().Telemetry,
		Sync: Sync{
			Enabled: true, Automatic: true, Files: true, Introductions: true,
			CrossNetworkFileMaxBytes: Size(defaults.Sync.CrossNetworkFileMaxBytes),
			LanDirect:                LanDirect{Enabled: defaults.Sync.LanDirect.Enabled},
			TransportPolicy: TransportPolicy{
				Enabled:   defaults.Sync.TransportPolicy.Enabled,
				P2P:       defaults.Sync.TransportPolicy.P2P,
				Cloud:     defaults.Sync.TransportPolicy.Cloud,
				LanDirect: defaults.Sync.TransportPolicy.LanDirect,
			},
		},
		History: History{
			AutoCleanup: cleanup.AutoCleanup, RetentionDays: cleanup.RetentionDays, MaxItems: cleanup.MaxItems,
			ExcludedTags: cleanup.ExcludedTags,
		},
		Storage: Storage{MaxBytes: Size(defaults.Storage.MaxBytes)},
		Plugins: Plugins{MirrorURL: OfficialPluginMirrorURL},
		ExternalAPI: ExternalAPI{
			Listen: "127.0.0.1:17420", AllowRead: true, AllowWrite: true,
		},
	}
}

// Parse decodes and validates a config file's content. Missing keys keep
// their defaults; unknown keys are an error.
func Parse(data []byte) (Config, error) {
	c, _, err := parseWithMeta(data)
	return c, err
}

const retiredTextPlugin = "builtin.text"

type parseMetadata struct {
	hasRelayKey         bool
	deprecationWarnings []string
}

func parseWithMeta(data []byte) (Config, parseMetadata, error) {
	raw := configDocument{Config: Default()}
	raw.History.History = raw.Config.History
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return Config{}, parseMetadata{}, err
	}
	if un := md.Undecoded(); len(un) > 0 {
		keys := make([]string, len(un))
		for i, k := range un {
			keys[i] = k.String()
		}
		return Config{}, parseMetadata{}, fmt.Errorf("unknown key(s): %s", strings.Join(keys, ", "))
	}
	c, warnings, err := raw.normalize(md)
	if err != nil {
		return Config{}, parseMetadata{}, err
	}
	if err := c.Validate(); err != nil {
		return c, parseMetadata{}, err
	}
	// Discard valid settings for the retired plugin when reading older profiles.
	delete(c.Plugins.Instances, retiredTextPlugin)
	c.Plugins.Order = slices.DeleteFunc(c.Plugins.Order, func(id string) bool { return id == retiredTextPlugin })
	return c, parseMetadata{hasRelayKey: md.IsDefined("sync", "relay", "access_key"), deprecationWarnings: warnings}, nil
}

// Settings is the configuration as engine settings.
func (c Config) Settings() engine.Settings {
	defaults := engine.DefaultSettings()
	return engine.Settings{
		DeviceName: c.DeviceName, RendezvousURL: c.RendezvousURL,
		History: engineapi.HistoryCleanupSettings{AutoCleanup: c.History.AutoCleanup, RetentionDays: c.History.RetentionDays, MaxItems: c.History.MaxItems, ExcludedTags: append([]string{}, c.History.ExcludedTags...)},
		Storage: engineapi.StorageSettings{MaxBytes: int64(c.Storage.MaxBytes)},
		Limits:  defaults.Limits,
		Sync: engineapi.SyncSettings{
			Directories:              engineapi.DirectorySyncSettings{Automatic: c.Sync.Directories.Automatic},
			CrossNetworkFileMaxBytes: int64(c.Sync.CrossNetworkFileMaxBytes),
			LanDirect:                engineapi.LanDirectSettings{Enabled: c.Sync.LanDirect.Enabled},
			TransportPolicy: engineapi.TransportPolicy{
				Enabled:   c.Sync.TransportPolicy.Enabled,
				P2P:       c.Sync.TransportPolicy.P2P,
				Cloud:     c.Sync.TransportPolicy.Cloud,
				LanDirect: c.Sync.TransportPolicy.LanDirect,
			},
			Relay: engineapi.RelaySyncSettings{
				Enabled:   c.Sync.Relay.Enabled,
				URL:       c.Sync.Relay.URL,
				AccessKey: c.Sync.Relay.AccessKey,
				MaxBytes:  int64(c.Sync.Relay.MaxBytes),
			},
			Enabled:       c.Sync.Enabled,
			Automatic:     c.Sync.Automatic,
			OnRestore:     c.Sync.OnRestore,
			Files:         c.Sync.Files,
			Introductions: c.Sync.Introductions,
		},
		BackendPolicies: c.backendPolicies(),
	}
}

// BackendPolicy returns the configured standard policy for one runtime instance.
func (c Config) BackendPolicy(id string) engineapi.BackendSyncPolicy {
	return c.Plugins.Instances[id].Sync.policy()
}

// backendPolicies supplies explicit policies; Engine validates backend membership.
func (c Config) backendPolicies() map[engineapi.PluginID]engineapi.BackendSyncPolicy {
	out := map[engineapi.PluginID]engineapi.BackendSyncPolicy{}
	if c.PluginEnabled(string(engineapi.BackendTailcat)) {
		out[engineapi.BackendTailcat] = c.Plugins.Instances[string(engineapi.BackendTailcat)].Sync.policy()
	}
	for _, id := range c.ExternalPlugins() {
		if in := c.Plugins.Instances[id]; c.PluginEnabled(id) && in.Sync != (BackendSync{}) {
			out[engineapi.PluginID(id)] = in.Sync.policy()
		}
	}
	return out
}

// Validate checks values; the engine's rules apply to everything the engine
// uses, so the file and the SDK cannot disagree. Messages never include the
// offending values of fields that could carry secrets.
func (c Config) Validate() error {
	if err := c.ExternalAPI.validate(); err != nil {
		return err
	}
	switch c.Desktop.ColorMode {
	case "system", "light", "dark":
	default:
		return errors.New("desktop.color_mode: must be system, light or dark")
	}
	switch c.Desktop.Language {
	case "", "zh-CN", "en", "ja", "pt-BR", "ru", "de":
	default:
		return errors.New("desktop.language: unsupported language")
	}
	if len(c.Desktop.TagColors) > 4096 {
		return errors.New("desktop.tag_colors: at most 4096 overrides")
	}
	for id, color := range c.Desktop.TagColors {
		key, err := hex.DecodeString(id)
		if err != nil || len(key) != 32 {
			return errors.New("desktop.tag_colors: invalid tag identifier")
		}
		switch color {
		case "orange", "blue", "green", "purple", "gray":
		default:
			if len(color) != 7 || color[0] != '#' {
				return errors.New("desktop.tag_colors: invalid color")
			}
			if _, err := hex.DecodeString(color[1:]); err != nil {
				return errors.New("desktop.tag_colors: invalid color")
			}
		}
	}
	if len(c.Desktop.TagSidebar) > 4096 {
		return errors.New("desktop.tag_sidebar: at most 4096 overrides")
	}
	for id := range c.Desktop.TagSidebar {
		if key, err := hex.DecodeString(id); err != nil || len(key) != 32 {
			return errors.New("desktop.tag_sidebar: invalid tag identifier")
		}
	}
	switch c.Desktop.QuickPanelDoubleTap {
	case "", "alt", "control", "meta":
	default:
		return errors.New("desktop.quick_panel_double_tap: unsupported modifier")
	}
	switch c.Desktop.QuickPanelDoubleClickOrDefault() {
	case QuickPanelDoubleClickCopy, QuickPanelDoubleClickPaste, QuickPanelDoubleClickPasteReopen:
	default:
		return errors.New(`desktop.quick_panel_double_click: must be "copy", "paste" or "paste_reopen"`)
	}
	if err := desktopkeys.Validate(desktopkeys.ResolvePanelDefaults(c.Desktop.Shortcuts), c.Desktop.QuickPanelShortcutForPlatform()); err != nil {
		return fmt.Errorf("desktop.shortcuts: %w", err)
	}
	switch c.Desktop.QuickPanelShortcut {
	case "", "Ctrl+`", "CmdOrCtrl+Shift+Space", "Ctrl+Alt+V", "Cmd+Ctrl+V", "Win+V":
	default:
		return errors.New("desktop.quick_panel_shortcut: unsupported shortcut")
	}
	switch c.Desktop.QuickPanelCache {
	case "", QuickPanelCacheLow, QuickPanelCacheHot:
	default:
		return errors.New(`desktop.quick_panel_cache: must be "low" or "hot"`)
	}
	switch c.Desktop.QuickPanelPosition {
	case "", "center", "cursor", "caret":
	default:
		return errors.New(`desktop.quick_panel_position: must be "center", "cursor" or "caret"`)
	}
	switch c.Desktop.HistorySort {
	case "", HistorySortRecentUse, HistorySortCreatedAt:
	default:
		return errors.New(`desktop.history_sort: must be "recent_use" or "created_at"`)
	}
	switch c.Desktop.Stack.DisplayMode {
	case "", StackDisplayCursor, StackDisplayCue:
	default:
		return errors.New(`desktop.stack.display_mode: must be "cursor" or "cue"`)
	}
	if !IsValidTrayIcon(c.Desktop.TrayIcon) {
		return fmt.Errorf("desktop.tray_icon: unsupported style %q", c.Desktop.TrayIcon)
	}
	if downloadproxy.Validate(c.Desktop.DownloadProxy) != nil {
		return errors.New("desktop.download_proxy: expected auto or an HTTP or SOCKS5 endpoint with a port and no credentials")
	}
	if c.Desktop.UpdateChannel != "stable" && c.Desktop.UpdateChannel != "alpha" {
		return errors.New(`desktop.update_channel: must be "stable" or "alpha"`)
	}
	if c.Desktop.Mode != "normal" && c.Desktop.Mode != "lightweight" {
		return errors.New(`desktop.mode: must be "normal" or "lightweight"`)
	}
	if c.Desktop.Cue.DurationMS < MinCueDurationMS || c.Desktop.Cue.DurationMS > MaxCueDurationMS {
		return fmt.Errorf("desktop.cue.duration_ms: must be between %d and %d", MinCueDurationMS, MaxCueDurationMS)
	}
	if !validCueShortcut(c.Desktop.Cue.Shortcut) {
		return errors.New("desktop.cue.shortcut: invalid shortcut")
	}
	if err := c.Observability().Validate(); err != nil {
		return err
	}
	if c.Storage.Inbox != "" && !filepath.IsAbs(c.Storage.Inbox) {
		return errors.New("storage.inbox: must be an absolute path")
	}
	if !validOnError(c.Plugins.OnError) {
		return errors.New(`plugins.on_error: must be "continue" or "block_sync"`)
	}
	if !validPluginMirrorURL(c.Plugins.MirrorURL) {
		return errors.New("plugins.mirror_url: must be an https URL without credentials, query or fragment")
	}
	if _, err := derpurl.ValidateDERPMapURL(c.Sync.DERPMapURL); err != nil {
		return fmt.Errorf("sync.derp_map_url: %w", err)
	}
	lua := map[string]bool{}
	for _, id := range c.ExternalPlugins() {
		lua[id] = true
	}
	for id, in := range c.Plugins.Instances {
		if in.Implementation != "" && (len(id) > 128 || !instanceID.MatchString(id) || len(in.Implementation) > 128 || !instanceID.MatchString(in.Implementation) || strings.HasPrefix(id, "builtin.") || strings.HasPrefix(in.Implementation, "builtin.") || slices.Contains(c.Plugins.Lua, id)) {
			return errors.New("invalid external backend instance identity")
		}
		if slices.Contains(c.Plugins.Lua, id) && (in.Enabled != nil || in.Sync != (BackendSync{})) {
			return fmt.Errorf("plugins.instances.%q: Lua list membership controls enablement; Lua plugins have no sync policy", id)
		}
		if !validOnError(in.OnError) {
			return fmt.Errorf(`plugins.instances.%q.on_error: must be "continue" or "block_sync"`, id)
		}
		if len(in.Rules) != 0 || len(in.DisabledDefaultTags) != 0 || len(in.EnabledOptionalTags) != 0 {
			if id != builtinclassify.ID {
				return fmt.Errorf("plugins.instances.%q: this plugin takes no classification rules", id)
			}
			if err := builtinclassify.Validate(in.Rules, in.DisabledDefaultTags, in.EnabledOptionalTags...); err != nil {
				return fmt.Errorf("plugins.instances.%q: %w", id, err)
			}
		}
		if in.Preview != nil {
			if id != builtinpreview.ID {
				return fmt.Errorf("plugins.instances.%q: this plugin takes no preview settings", id)
			}
			if err := in.Preview.Validate(); err != nil {
				return fmt.Errorf("plugins.instances.%q: %w", id, err)
			}
		}
		if in.Security != nil {
			if id != builtinsecurity.ID {
				return fmt.Errorf("plugins.instances.%q: this plugin takes no security settings", id)
			}
			if err := in.Security.Validate(); err != nil {
				return fmt.Errorf("plugins.instances.%q: %w", id, err)
			}
		}
		if in.Config != nil && !lua[id] && !dormantExternalPlugin(id, in) {
			return fmt.Errorf("plugins.instances.%q: this plugin takes no config", id)
		}
		switch {
		case lua[id]:
			if in.Sync != (BackendSync{}) && in.OnError != "" {
				return fmt.Errorf("plugins.instances.%q: a sync backend is not a processor", id)
			}
			continue
		}
		switch id {
		case string(engineapi.BackendTailcat):
			if in.OnError != "" {
				return fmt.Errorf("plugins.instances.%q: a sync backend is not a processor", id)
			}
		case retiredTextPlugin, builtinclassify.ID, builtinsecurity.ID:
			if in.Sync != (BackendSync{}) {
				return fmt.Errorf("plugins.instances.%q: this plugin has no sync settings", id)
			}
		case builtinpreview.ID, builtinexport.ID:
			if in.Sync != (BackendSync{}) {
				return fmt.Errorf("plugins.instances.%q: this plugin has no sync settings", id)
			}
			if in.OnError != "" {
				return fmt.Errorf("plugins.instances.%q: this plugin is not a processor", id)
			}
		default:
			if !dormantExternalPlugin(id, in) {
				return fmt.Errorf("plugins.instances: %q is not an enabled plugin", id)
			}
		}
	}
	for _, list := range [][]string{c.Plugins.Lua, c.Plugins.Order} {
		seen := map[string]bool{}
		for _, id := range list {
			if id == "" || len(id) > 128 || seen[id] {
				return errors.New("plugin list: ids must be non-empty and unique")
			}
			seen[id] = true
		}
	}

	h := c.History
	switch {
	case h.MaxItems < 0 || h.MaxItems > 1_000_000:
		return errors.New("history.max_items: must be between 0 and 1000000")
	case h.RetentionDays < 0 || h.RetentionDays > 36500:
		return errors.New("history.retention_days: must be between 0 and 36500")
	}
	return c.Settings().Validate()
}

// Template is written when no config file exists. Everything is commented
// out, so the file starts as a no-op that documents the options.
const Template = `# unic configuration. Saving this file applies it at once.
# A file with an error is ignored (the previous settings stay) until fixed;
# run ` + "`unic config`" + ` to see the current settings and any error.

# Desktop launcher settings. Mode and background visibility apply on next launch.
# Login registration is applied by a running normal desktop session.
# [desktop]
# download_proxy = "auto"  # Marketplace and Desktop updates only. Use http://host:port or socks5://host:port.
# update_channel = "stable"  # "stable" or "alpha"; applies on the next update check
# language = ""  # "zh-CN", "en", "ja", "pt-BR", "ru", "de", or "" for OS language; applies immediately
# mode = "normal"  # "normal" or "lightweight"
# launch_at_login = false
# start_in_background = false
# system_window_frame = false  # native title bar on all platforms; close and reopen GUI to apply
# tray_icon = "` + DefaultTrayIcon + `"  # "cat", "amber-tabby", "tuxedo-one-bit", "pastel-calico", "voxel-siamese", "mint-lcd", "violet-arcade", "moon-dither", "tin-robot", "golden-shaded", or "glyph"; applies immediately
# quick_panel_shortcut = "Ctrl+Alt+V"
# Windows also offers "Win+V" for the Quick Panel.
# macOS default: "Cmd+Ctrl+V"
# quick_panel_double_tap = ""  # off, alt, control, or meta
# quick_panel_double_click = "copy"  # "copy", "paste", or "paste_reopen"
# quick_panel_cache = "low"  # "low" exits hidden Quick Panel after idle; "hot" keeps only its process resident
# quick_panel_position = "center"  # "center", "cursor", or "caret" (macOS and Windows)
# quick_panel_flip_above = true    # flip panel layout bottom-up when placed above cursor/caret
# [desktop.shortcuts]
# "clipboard.search" = ["mod+f"]  # [] disables the binding
# "global.toggleQuickPanel" = ["hold:alt:2s"]  # hold Alt for two seconds, replacing the preset
# [desktop.notifications]
# enabled = true         # master switch for desktop system notifications
# device_pairing = true  # notify when a device requests to join or add a sync path
# [desktop.cue]
# enabled = true         # show ephemeral Action Cue pill for matching clipboard items
# duration_ms = 5000     # 2000..15000 ms display duration
# shortcut = "Space"     # ephemeral shortcut while Cue is visible; "" disables keyboard trigger

# Local audit and performance sampling. Changes take effect immediately.
# [audit]
# enabled = false

# Logging and PostHog/OTLP upload. All four remote signals default on.
# Traces use a fixed 1% root sample when enabled.
# Set telemetry.enabled = false to stop all uploads. Signal switches also hot reload.
# [logging]
# level = "info"
# [telemetry]
# enabled = true
# endpoint = "https://collector.example.com"  # changing endpoint needs restart
# [telemetry.logs]
# enabled = true
# level = "warn"
# [telemetry.metrics]
# enabled = true
# [telemetry.analytics]
# enabled = true
# [telemetry.traces]
# enabled = true

# Name shown to your other devices. Default: this computer's host name.
# Takes effect on the next connection to each device.
# device_name = "my-laptop"

# Pairing code service. Default: $UNIC_RENDEZVOUS_URL, else the built-in one.
# rendezvous_url = "https://rendezvous.example.com"

# Opt in to the loopback HTTP API for local clipboard integrations.
# [external_api]
# enabled = false
# listen = "127.0.0.1:17420"
# allow_read = true
# allow_write = true

[history]
# Automatic cleanup applies without restart and removes the oldest entries first.
# auto_cleanup = true
# retention_days = 180  # 0: no age limit
# max_items = 0         # 0: no count limit
# excluded_tags = ["favorite"]  # any exact matching tag prevents automatic deletion

[storage]
# Application-managed storage limit (1 to 8 GiB, default 4 GiB).
# max_bytes = "4GiB"
# Absolute path for user-managed files. Empty uses the system Downloads
# directory. These files are outside max_bytes and automatic cleanup.
# Changing inbox needs a restart of unicd.
# inbox = ""

[sync]
# automatic = true    # new clipboard copies; local history remains enabled
# on_restore = false  # send only after successful history restore
# files = true        # global file send/receive permission
# enabled = false pauses sync both ways; devices stay connected.
# enabled = true
# Cross-network file bytes per transfer (default and hard limit: 100 MiB).
# Use 0 to disable cross-network file transfers.
# cross_network_file_max_bytes = "100MiB"

# [sync.lan_direct]
# enabled = true

# Developer outbound transport policy override (combinable, at least one when enabled).
# [sync.transport_policy]
# enabled = false
# p2p = true
# cloud = true
# lan_direct = true

# [sync.directories]
# automatic = false  # copy records references; explicit send prepares the tree

# Optional zero-knowledge E2EE temporary HTTP relay for offline peer fallback
# (separate from Tailcat P2P DERP relays). Sign in to Unic Cloud via
# "unic cloud login" (or Desktop/Mobile settings) to enable it automatically.
# [sync.relay]
# enabled = false
# url = "https://relay.uniclipboard.app"  # or $UNIC_RELAY_URL / self-hosted HTTPS URL
# access_key = ""                         # Manual Cloud API key (uc_ak_...) or self-host X-Unic-Relay-Key ($UNIC_RELAY_ACCESS_KEY)
# max_bytes = "25MiB"                     # per-transfer relay cap (default 25 MiB, max 100 MiB)

# What the built-in device-to-device sync (builtin.tailcat) sends and accepts.
# Applies to transfers that start after the change. Uncomment the header too.
# [plugins.instances."builtin.tailcat".sync]
# text = true     # text, HTML and other non-image formats
# images = true
# files = true

# builtin.security ("Sensitive Content Guard") runs in the Guard stage before
# standard processors and sync backends, detecting private keys, API tokens,
# password managers, and sensitive files locally. Needs a restart.
# [plugins.instances."builtin.security"]
# enabled = true
# [plugins.instances."builtin.security".security]
# mode = "block"              # "block", "block_sync", or "expire"
# expire_seconds = 300        # 10..86400 (used in "expire" mode)
# tag = "sensitive"           # tag applied in "block_sync" / "expire" mode
# intercept_received = true   # also inspect items received from remote peers
# notify = true               # show category-only notification on interception

# builtin.classify adds stable builtin:text/image/files/folder/link tags to new content.
# Link text also receives builtin:text. It never changes content.
# [plugins.instances."builtin.classify"]
# enabled = true
# The five default full-text rules and the email address rule can be disabled by tag ID.
# disabled_default_tags = ["builtin:email"]
# Opt-in JSON, CSV/TSV, IPv6, and date rules default to off.
# enabled_optional_tags = ["builtin:json", "builtin:table_text", "builtin:ipv6", "builtin:date"]
#
# Each matching rule adds a tag to new text after a service restart.
# [[plugins.instances."builtin.classify".rules]]
# pattern = '\bUNI-[0-9]+\b'
# tag = "Issue"

# builtin.preview ("Smart Preview") asynchronously enriches committed history
# items with structured preview annotations and derived search text (starting
# with web link previews). External enricher plugins use the same capability
# contract and can override or extend previews via plugins.order. Needs a restart.
# [plugins.instances."builtin.preview"]
# enabled = true
# [plugins.instances."builtin.preview".preview]
# link_preview = true      # fetch title/summary for standalone HTTP(S) URLs
# fetch_favicon = true     # fetch and cache site icon
# fetch_thumbnail = true   # fetch and cache og:image / twitter:image cover
# video_preview = true     # parse lightweight container metadata for video files
# request_timeout_sec = 8  # 2..15 seconds per page fetch
# excluded_domains = []    # e.g. ["intranet.example", "corp.local"]

# GitHub plugins use order = ["owner.plugin"]. Changes require a restart.
# Lua plugins you installed under $UNIC_HOME/plugins/lua/<name>/ (a spec.toml
# and its script), run in this order. Saving a script applies it at once;
# changing this list needs a restart of unicd.
# [plugins]
# Plugin downloads default to the official mirror and fall back to GitHub.
# mirror_url = ""  # uncomment to use GitHub directly
# lua = ["example.lua-urltag"]
#
# What happens to a copy when a plugin fails (error, timeout, crash):
#   "continue"   (default) the failed plugin's tags and settings for this copy
#                are dropped and the copy is synced as usual. A plugin that is
#                meant to keep secrets off other devices then lets them through
#                whenever it fails.
#   "block_sync" the copy stays on this device. No later plugin can lift that.
# Set it for every plugin, or for one plugin, which wins. Needs a restart.
# on_error = "continue"
# [plugins.instances."example.lua-urltag"]
# on_error = "block_sync"
# The plugin's own settings are kept here, not in its directory, so installing
# or upgrading the plugin never replaces them. Needs a restart.
# [plugins.instances."example.lua-urltag".config]
# tag = "link"
`

func validOnError(v string) bool { return v == "" || v == "continue" || v == "block_sync" }

func validPluginMirrorURL(raw string) bool {
	if raw == "" {
		return true
	}
	if len(raw) > 256 || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, " \t\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	isLoopback := u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"
	return u.Scheme == "https" || (u.Scheme == "http" && isLoopback)
}

// WriteTemplate creates path with the template unless it already exists.
func WriteTemplate(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		return err
	}
	_, err = f.WriteString(Template)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (c Config) Observability() observability.Config {
	return observability.Config{Logging: c.Logging, Telemetry: c.Telemetry}
}

// AddBackendInstance adds an explicit enabled runtime instance without copying credentials.
func (c Config) AddBackendInstance(implementation, id string) (Config, error) {
	if len(id) > 128 || !instanceID.MatchString(id) || strings.HasPrefix(id, "builtin.") || len(implementation) > 128 || !instanceID.MatchString(implementation) || strings.HasPrefix(implementation, "builtin.") || id == implementation {
		return c, errors.New("invalid backend instance identity")
	}
	if _, ok := c.Plugins.Instances[id]; ok || slices.Contains(c.ExternalPlugins(), id) {
		return c, errors.New("backend instance ID already exists")
	}
	instances := make(map[string]Instance, len(c.Plugins.Instances)+1)
	for key, value := range c.Plugins.Instances {
		instances[key] = value
	}
	off := false
	instances[id] = Instance{Implementation: implementation, Enabled: &off}
	c.Plugins.Instances = instances
	c.Plugins.Order = append(slices.Clone(c.Plugins.Order), id)
	return c, c.Validate()
}
