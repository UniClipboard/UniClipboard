package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// UiRoot installs the single BoardUI scheme for all supported desktop hosts.
func (k Kit) UiRoot(body func()) ui.Element {
	return k.ScaledUiRoot(1, body)
}

// ScaledUiRoot lays out content in logical units before applying UI zoom.
func (k Kit) ScaledUiRoot(scale float32, body func()) ui.Element {
	c := ui.Current()
	k.Apply()
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Font(boardui.FontFamily), s.FontSize(k.baseFont()), s.TextColor(k.Color("text-primary")), s.Background(k.Color("background-full")))
	if scale != 1 {
		root.Style(
			s.Position(s.Absolute),
			s.Left(0), s.Top(0),
			s.Width(func() float32 { return c.Size().Get().Width / scale }),
			s.Height(func() float32 { return c.Size().Get().Height / scale }),
			s.Origin(0, 0), s.Scale(scale),
		)
	}
	return root.Children(body)
}
func (k Kit) baseFont() float32 { return boardui.Typography("body-regular").Size }

// workspaceCanvas returns the unified primary workspace background for the toolbar,
// list/grid browsing panes and detail pane. In light mode this is white; in dark mode
// it steps gently above the sidebar (#171717 -> ~#1D1D1D) while staying cleanly below
// elevated cards (#262626), avoiding an inverted dark-bright-black split.
func (k Kit) workspaceCanvas() s.Color {
	if k.Dark {
		return k.Color("background-secondary-default").MixOklab(k.Color("background-primary-default"), .38)
	}
	return k.Color("background-primary-default")
}

// WorkspaceSurface returns the unified primary workspace background for toolbars,
// list/grid browsing panes, detail panes and overview canvases.
func (k Kit) WorkspaceSurface() s.Color {
	return k.workspaceCanvas()
}

// PanelKind identifies a surface across the native host and the renderer.
type PanelKind uint8

const (
	ClipboardPanel PanelKind = iota
	ClipboardFlyout
	RadarPanel
)

// PanelColor is also the opaque fallback and the base for blended text.
func (k Kit) PanelColor(kind PanelKind) s.Color {
	bg := k.Color("background-primary-default")
	if kind == RadarPanel {
		return bg.MixOklab(k.Color("accent-500"), .025)
	}
	return bg
}

// PanelCornerRadius aligns the native glass and the clipped panel content.
const PanelCornerRadius = 12

// PanelMaterialActive tracks system material and accessibility changes.
func PanelMaterialActive(c *ui.Context) bool {
	if !c.Vibrancy().Get() && !c.NativeGlassSupported() {
		return false
	}
	prefs := c.Preferences()
	return !prefs.ReduceTransparency && !prefs.HighContrast
}

// PanelSurface tints the background without dimming foreground content.
func (k Kit) PanelSurface(kind PanelKind) ui.Element {
	c := ui.Current()
	material := c.Vibrancy()
	bg := k.PanelColor(kind)
	glass := bg
	tint := float32(.68)
	if !k.Dark && c.NativeGlassSupported() {
		// Regular glass already adjusts luminosity. A heavy fill hides its
		// backdrop on light desktops.
		tint = .28
	} else if kind == RadarPanel {
		tint = .52
	} else if k.Dark {
		tint = .8
	} else {
		glass = bg.Mix(k.Color("accent-500"), .05)
	}

	// The macOS preview animates inside an oversized transparent flyout.
	// Place glass behind the card so its tint and accessibility fallback
	// paint above the native view and its margins stay clear.
	if kind == ClipboardFlyout && c.NativeGlassSupported() {
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0),
			s.Width(s.Fill), s.Height(s.Fill), s.Radius(PanelCornerRadius)).
			PassThrough(true).AccessHidden(true).NativeGlass(ui.NativeGlassSpec{})
	}

	// Flyouts and the radar also need clear corners without a material.
	if kind != ClipboardPanel {
		c.Root().Style(s.Background(s.Transparent))
	} else {
		c.Root().Style(s.Dynamic(func() s.Attr {
			if material.Get() {
				return s.Background(s.Transparent)
			}
			return s.Attr{}
		}))
	}
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Dynamic(func() s.Attr {
		if PanelMaterialActive(c) {
			return s.Background(glass.Alpha(tint))
		}
		return s.Background(bg)
	}))
}

// CardSurface returns the elevated card surface (grid cards, preview frames, inset lists).
func (k Kit) CardSurface() s.Color {
	return k.Color("background-primary-default")
}

// SubtleCardSurface returns the fill for secondary metadata/link cards placed on the
// main detail canvas: quiet tinted gray in light mode, elevated card surface in dark mode.
func (k Kit) SubtleCardSurface() s.Color {
	if k.Dark {
		return k.Color("background-primary-default")
	}
	return k.Color("background-secondary-default")
}

// DrawerInnerSurface returns the recessed card fill for metadata/link cards placed
// inside the already-elevated D1-b floating drawer.
func (k Kit) DrawerInnerSurface() s.Color {
	if k.Dark {
		return k.workspaceCanvas()
	}
	return k.Color("background-secondary-default")
}

// Surface is an application region, not an additional official BoardUI component.
func (k Kit) Surface(region SurfaceRegion) ui.Element {
	bg := k.workspaceCanvas()
	if region == RegionSidebar {
		bg = k.Color("background-secondary-default")
	}
	return ui.Column().Style(s.MinWidth(0), s.MinHeight(0), s.Background(bg))
}
