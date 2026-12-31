// Package preferences defines editable Desktop values and their display
// defaults. It does not read files or load a service configuration.
package preferences

import (
	"runtime"
	"slices"
)

// CopyFeedback controls local confirmations independently of system alerts.
type CopyFeedback struct {
	Enabled  bool   `toml:"enabled" json:"enabled"`
	Position string `toml:"position" json:"position"`
	Duration int    `toml:"duration_seconds" json:"duration_seconds"`
	Text     bool   `toml:"text" json:"text"`
	Images   bool   `toml:"images" json:"images"`
	Files    bool   `toml:"files" json:"files"`
	Preview  bool   `toml:"preview" json:"preview"`
}

func (c CopyFeedback) Seconds() int {
	if c.Duration != 0 {
		return c.Duration
	}
	if c.Position == "left" || c.Position == "right" {
		return 4
	}
	return 2
}

func (c CopyFeedback) Allows(kind string) bool {
	return c.Enabled && (kind == "image" && c.Images || kind == "text" && c.Text || kind == "files" && c.Files)
}

// PanelLayout stores only explicit overrides of a built-in layout.
type PanelLayout struct {
	Name    string                         `toml:"name,omitempty" json:"name,omitempty"`
	Extends string                         `toml:"extends,omitempty" json:"extends,omitempty"`
	Modes   map[string]map[string][]string `toml:"modes,omitempty" json:"modes,omitempty"`
}

// Desktop configures the graphical launcher and profile download preferences.
type Desktop struct {
	QuickPanelLayout  string                 `toml:"quick_panel_layout,omitempty" json:"quick_panel_layout,omitempty"`
	QuickPanelLayouts map[string]PanelLayout `toml:"quick_panel_layouts,omitempty" json:"quick_panel_layouts,omitempty"`
	DownloadProxy     string                 `toml:"download_proxy" json:"download_proxy"`
	ColorMode         string                 `toml:"color_mode" json:"color_mode"`
	TrayIcon          string                 `toml:"tray_icon" json:"tray_icon"`
	UpdateChannel     string                 `toml:"update_channel" json:"update_channel"`
	// TagColors maps SHA-256 tag identifiers to local presentation colors. It stores no tag names.
	TagColors map[string]string `toml:"tag_colors,omitempty" json:"tag_colors,omitempty"`
	// TagSidebar uses the same hashed identifiers as TagColors.
	TagSidebar            map[string]bool      `toml:"tag_sidebar,omitempty" json:"tag_sidebar,omitempty"`
	Language              string               `toml:"language" json:"language"`
	Shortcuts             map[string][]string  `toml:"shortcuts,omitempty" json:"shortcuts,omitempty"`
	QuickPanelDoubleTap   string               `toml:"quick_panel_double_tap,omitempty" json:"quick_panel_double_tap,omitempty"`
	QuickPanelCopyOnly    bool                 `toml:"quick_panel_copy_only,omitempty" json:"quick_panel_copy_only,omitempty"`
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
	CopyFeedback          CopyFeedback         `toml:"copy_feedback" json:"copy_feedback"`
	Drop                  DesktopDrop          `toml:"drop" json:"drop"`
	Notifications         DesktopNotifications `toml:"notifications" json:"notifications"`
	Cue                   DesktopCue           `toml:"cue" json:"cue"`
	Stack                 DesktopStack         `toml:"stack" json:"stack"`
	QuickOpen             DesktopQuickOpen     `toml:"quick_open" json:"quick_open"`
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
		return DefaultQuickPanelShortcut()
	}
	return d.QuickPanelShortcut
}

func DefaultQuickPanelShortcut() string {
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
