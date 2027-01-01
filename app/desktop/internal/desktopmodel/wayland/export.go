// Package wayland describes the shortcut export shown on the settings page.
package wayland

import "github.com/uniclipboard/unic/internal/preferences"

// Compositor identifies a target Wayland compositor configuration format.
type Compositor string

const (
	CompositorNiri     Compositor = "niri"
	CompositorHyprland Compositor = "hyprland"
	CompositorSway     Compositor = "sway"
	CompositorGeneric  Compositor = "generic"
)

// RenderResult holds the generated compositor snippet, include directive, and metadata.
type RenderResult struct {
	Compositor         Compositor
	TargetConfigHint   string
	ManagedPath        string
	IncludeLine        string
	Content            string
	BindingCount       int
	SkippedTwoStep     int
	SkippedUnsupported int
}

func SupportsInclude(c Compositor) bool {
	return c == CompositorNiri || c == CompositorHyprland || c == CompositorSway
}

// Export contains only the agreed snippet and whether its managed file
// was published. No desktop environment or file operation is needed to draw.
type Export struct {
	RenderResult
	StackShortcuts bool
	Failed         bool
	Synced         bool
}

type Sync func(preferences.Desktop, Compositor) Export
