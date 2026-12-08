// Package windowchrome owns window decoration, Linux session capabilities, and caption actions.
package windowchrome

import (
	"math"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

// DisplayServer identifies the host windowing backend.
type DisplayServer string

const (
	DisplayUnknown DisplayServer = "unknown"
	DisplayX11     DisplayServer = "x11"
	DisplayWayland DisplayServer = "wayland"
	DisplayWindows DisplayServer = "windows"
	DisplayDarwin  DisplayServer = "darwin"
)

// DecorationMode describes how the window border and caption controls are provided.
type DecorationMode string

const (
	DecorationSystemNative  DecorationMode = "system-native"
	DecorationUnicCSD       DecorationMode = "unic-csd"
	DecorationCompositorSSD DecorationMode = "compositor-ssd"
	DecorationTilingMinimal DecorationMode = "tiling-minimal"
	DecorationMacTraffic    DecorationMode = "macos-traffic-lights"
	DecorationWindowsCustom DecorationMode = "windows-custom"
)

// EdgeFlags identifies which edges of a window are tiled/snapped against a screen or workarea edge.
type EdgeFlags struct {
	Top, Right, Bottom, Left bool
}

// All returns true when all four edges are anchored.
func (e EdgeFlags) All() bool {
	return e.Top && e.Right && e.Bottom && e.Left
}

// Any returns true when any edge is tiled.
func (e EdgeFlags) Any() bool {
	return e.Top || e.Right || e.Bottom || e.Left
}

// SessionCaps describes the resolved caption, corner, drag, and resize capabilities
// for the current desktop session.
type SessionCaps struct {
	Platform               string
	Display                DisplayServer
	SystemFrame            bool
	Decoration             DecorationMode
	StartButtons           []string
	EndButtons             []string
	CornerRadius           float32
	WindowBorder           bool
	SupportsTransparent    bool
	SupportsRoundedSurface bool
	SupportsTiledEdges     bool
	CompositorPrefersSSD   bool
}

const defaultCornerRadius = 12

// FilterCaptionButtons retains supported caption action identifiers in order.
func FilterCaptionButtons(buttons []string) []string {
	var out []string
	for _, raw := range buttons {
		switch b := strings.TrimSpace(strings.ToLower(raw)); b {
		case "minimize", "maximize", "close":
			if !slices.Contains(out, b) {
				out = append(out, b)
			}
		}
	}
	return out
}

// DetectDisplay inspects the live GTK/GDK backend first when available, then falls back
// to environment metadata cleanly so conflicting session variables never override the actual display.
func DetectDisplay(platform string) DisplayServer {
	switch platform {
	case "windows":
		return DisplayWindows
	case "darwin":
		return DisplayDarwin
	case "linux":
		if d := detectLinuxDisplayRuntime(); d != DisplayUnknown {
			return d
		}
		return detectLinuxDisplayFromEnv(os.Getenv)
	default:
		return DisplayUnknown
	}
}

func detectLinuxDisplayFromEnv(getenv func(string) string) DisplayServer {
	if backend := strings.TrimSpace(getenv("GDK_BACKEND")); backend != "" {
		for part := range strings.SplitSeq(backend, ",") {
			switch strings.ToLower(strings.TrimSpace(part)) {
			case "wayland":
				if getenv("WAYLAND_DISPLAY") != "" {
					return DisplayWayland
				}
			case "x11":
				if getenv("DISPLAY") != "" {
					return DisplayX11
				}
			}
		}
	}
	if getenv("WAYLAND_DISPLAY") != "" {
		return DisplayWayland
	}
	if getenv("DISPLAY") != "" {
		return DisplayX11
	}
	if strings.EqualFold(getenv("XDG_SESSION_TYPE"), "wayland") {
		return DisplayWayland
	}
	if strings.EqualFold(getenv("XDG_SESSION_TYPE"), "x11") {
		return DisplayX11
	}
	return DisplayUnknown
}

// ResolveSessionCaps computes deterministic host capabilities from platform, frame preference, and button layout.
func ResolveSessionCaps(platform string, display DisplayServer, systemFrame bool, buttons mygo.WindowButtons) SessionCaps {
	return ResolveSessionCapsWithProbe(platform, display, systemFrame, buttons, false, true, true)
}

// ResolveSessionCapsWithProbe computes host capabilities using explicit Linux compositor,
// X11 compositing, and XShape capability probes so empty button layouts alone never imply SSD.
func ResolveSessionCapsWithProbe(platform string, display DisplayServer, systemFrame bool, buttons mygo.WindowButtons, compositorPrefersSSD, x11Composited, xShapeSupported bool) SessionCaps {
	caps := SessionCaps{
		Platform:    platform,
		Display:     display,
		SystemFrame: systemFrame,
	}
	switch platform {
	case "darwin":
		if systemFrame {
			caps.Decoration = DecorationSystemNative
		} else {
			caps.Decoration = DecorationMacTraffic
		}
		return caps
	case "windows":
		if systemFrame {
			caps.Decoration = DecorationSystemNative
			return caps
		}
		caps.Decoration = DecorationWindowsCustom
		caps.EndButtons = []string{"minimize", "maximize", "close"}
		return caps
	case "linux":
		if systemFrame {
			caps.Decoration = DecorationSystemNative
			return caps
		}
		caps.StartButtons = FilterCaptionButtons(buttons.Start)
		caps.EndButtons = FilterCaptionButtons(buttons.End)
		caps.CompositorPrefersSSD = display == DisplayWayland && compositorPrefersSSD
		caps.SupportsTiledEdges = true
		switch {
		case len(caps.StartButtons) == 0 && len(caps.EndButtons) == 0 && caps.CompositorPrefersSSD:
			caps.Decoration = DecorationCompositorSSD
			caps.SupportsTransparent = true
		case len(caps.StartButtons) == 0 && len(caps.EndButtons) == 0:
			caps.Decoration = DecorationTilingMinimal
			caps.SupportsTransparent = display == DisplayWayland || (display == DisplayX11 && x11Composited)
			caps.SupportsRoundedSurface = display == DisplayWayland || (display == DisplayX11 && (x11Composited || xShapeSupported))
		default:
			caps.Decoration = DecorationUnicCSD
			caps.SupportsTransparent = display == DisplayWayland || (display == DisplayX11 && x11Composited)
			caps.SupportsRoundedSurface = display == DisplayWayland || (display == DisplayX11 && (x11Composited || xShapeSupported))
		}
		if caps.SupportsRoundedSurface {
			caps.CornerRadius = defaultCornerRadius
		}
		if display == DisplayX11 {
			caps.WindowBorder = true
		}
		return caps
	default:
		return caps
	}
}

// DetectCurrentSessionCaps reads mygo's live Theme.WindowButtons and resolves Linux/desktop capabilities.
func DetectCurrentSessionCaps(systemFrame bool) SessionCaps {
	var buttons mygo.WindowButtons
	if runtime.GOOS == "linux" && !systemFrame {
		buttons = mygo.Theme.WindowButtons()
	}
	return ResolveSessionCapsWithProbe(
		runtime.GOOS,
		DetectDisplay(runtime.GOOS),
		systemFrame,
		buttons,
		LinuxCompositorPrefersSSD(),
		LinuxX11Composited(),
		LinuxXShapeSupported(),
	)
}

// ResolveWorkspaceCornerRadius resolves the inner workspace corner radius (in DIPs)
// aligned with the host platform's native window corner radius.
func ResolveWorkspaceCornerRadius(platform string, liveRadius float32, caps SessionCaps) float32 {
	if liveRadius > 0 {
		return liveRadius
	}
	if platform == "linux" && caps.CornerRadius > 0 {
		return caps.CornerRadius
	}
	return desktopkit.DefaultWorkspaceCornerRadius(platform)
}

// WindowCornerRadius returns the window corner radius (in DIPs) for aligning
// nested workspace chrome with the OS window corners on macOS, Windows, and Linux.
func WindowCornerRadius(win *mygo.Window, systemFrame bool) float32 {
	var live float32
	if win != nil {
		if r := win.CornerRadius(); r > 0 && !math.IsNaN(r) && !math.IsInf(r, 0) {
			live = float32(r)
		}
	}
	var caps SessionCaps
	if runtime.GOOS == "linux" && !systemFrame {
		caps = linuxWindowSurfaceCaps(false)
	}
	return ResolveWorkspaceCornerRadius(runtime.GOOS, live, caps)
}

func applyFloatingLinuxCaps(caps SessionCaps, floating bool) SessionCaps {
	if !floating {
		return caps
	}
	// Frameless floating panels and xdg_popup flyouts have no compositor border
	// (and Wayland compositors may disable or skip drop shadows, especially on
	// popups), so always draw a subtle hairline border for contrast.
	caps.WindowBorder = true
	if caps.Decoration == DecorationCompositorSSD {
		// A frameless toplevel or parented popup has no compositor frame.
		caps.SupportsRoundedSurface = true
		caps.CornerRadius = defaultCornerRadius
	}
	return caps
}

func linuxWindowSurfaceCaps(floating bool) SessionCaps {
	return applyFloatingLinuxCaps(DetectCurrentSessionCaps(false), floating)
}

// DecorateWindowRoot applies resolved Linux rounded corners, CSS classes, XShape fallback,
// and root clipping while verifying the window's actual visual depth so an opaque X11
// fallback never clears transparent corners into black pixels.
func DecorateWindowRoot(win *mygo.Window, systemFrame bool, c *ui.Context, root ui.Element, scale float32, dark bool) {
	if runtime.GOOS != "linux" || systemFrame || win == nil {
		return
	}
	decorateLinuxWindowRoot(win, c, root, scale, dark, false)
}

// DecorateFloatingRoot applies one frame policy to application-owned panels and flyouts.
func DecorateFloatingRoot(win *mygo.Window, c *ui.Context, root ui.Element, border ui.Color, dark, flyout bool) {
	if runtime.GOOS == "linux" && win != nil {
		if flyout {
			// Keep the inset used by the flyout's content measurement.
			root.Border(1, ui.Color{})
		}
		decorateLinuxWindowRoot(win, c, root, 1, dark, true)
		return
	}
	if flyout {
		// Applying the view theme fills the synthetic canvas. A transparent
		// flyout needs that canvas to stay clear outside its rounded content.
		c.Root().Background(ui.Color{})
	}
	root.Radius(defaultCornerRadius).Border(1, border).Clip()
}

func decorateLinuxWindowRoot(win *mygo.Window, c *ui.Context, root ui.Element, scale float32, dark, floating bool) {
	caps := linuxWindowSurfaceCaps(floating)
	transparent := caps.SupportsTransparent
	if caps.Display == DisplayX11 && transparent && !LinuxWindowHasRGBA(win) {
		transparent = false
		caps.SupportsRoundedSurface = LinuxXShapeSupported()
	}
	useBoxClip := transparent && !LinuxWindowUsesGL(win)
	var radii [4]float32
	var tiled bool
	if caps.SupportsRoundedSurface {
		maxed, fs, edges := LinuxWindowEdges(win)
		radii = ResolveCornerRadii(maxed, fs, edges, caps.CornerRadius)
		tiled = edges.Any()
	}
	SyncLinuxWindowRadii(win, false, radii, tiled)
	boxClipActive := SyncLinuxWindowBoxClip(win, useBoxClip, radii)
	SyncLinuxWindowShape(win, false, radii)
	applyRootFrame(c, root, scale, radii, caps.WindowBorder, transparent, dark, boxClipActive)
}

func clampCornerRadii(radii [4]float32, w, h float64) [4]float64 {
	if w <= 0 || h <= 0 || math.IsNaN(w) || math.IsNaN(h) {
		return [4]float64{}
	}
	maxR := math.Min(w/2, h/2)
	if maxR <= 0 {
		return [4]float64{}
	}
	var out [4]float64
	for i, raw := range radii {
		v := float64(raw)
		if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		if v > maxR {
			v = maxR
		}
		out[i] = v
	}
	return out
}

// SideControlsWidth estimates the horizontal DIP clearance needed for custom caption buttons.
func SideControlsWidth(buttons []string) float32 {
	n := len(FilterCaptionButtons(buttons))
	if n == 0 {
		return 0
	}
	return float32(n*42 + max(0, n-1)*2 + 12)
}

// ResolveCornerRadii resolves [TL, TR, BR, BL] corner radii, straightening every corner whose adjacent
// edge is maximized, fullscreen, or tiled against a screen edge.
func ResolveCornerRadii(maximized, fullScreen bool, tiled EdgeFlags, baseRadius float32) [4]float32 {
	if baseRadius <= 0 || maximized || fullScreen || tiled.All() {
		return [4]float32{}
	}
	tl, tr, br, bl := baseRadius, baseRadius, baseRadius, baseRadius
	if tiled.Top || tiled.Left {
		tl = 0
	}
	if tiled.Top || tiled.Right {
		tr = 0
	}
	if tiled.Bottom || tiled.Right {
		br = 0
	}
	if tiled.Bottom || tiled.Left {
		bl = 0
	}
	return [4]float32{tl, tr, br, bl}
}

// ApplyRootFrame clips the window root element to radii and optionally draws a subtle hairline perimeter
// without altering Flexbox layout bounds.
func ApplyRootFrame(c *ui.Context, root ui.Element, scale float32, radii [4]float32, drawBorder, transparent, dark bool) {
	applyRootFrame(c, root, scale, radii, drawBorder, transparent, dark, false)
}

func applyRootFrame(c *ui.Context, root ui.Element, scale float32, radii [4]float32, drawBorder, transparent, dark, boxClip bool) {
	if c != nil && transparent && !boxClip {
		// Clear mygo's synthetic root canvas fill so transparent rounded corners do not reveal
		// an opaque rectangle behind the clipped UI root.
		c.Root().Background(ui.Color{})
	}
	if scale <= 0 {
		scale = 1
	}
	if radii != ([4]float32{}) && !boxClip {
		root.Radius(radii[0]/scale, radii[1]/scale, radii[2]/scale, radii[3]/scale).Clip()
	} else {
		root.Clip()
	}
	if !drawBorder {
		return
	}
	borderCol := ui.RGBA(0, 0, 0, .14)
	if dark {
		borderCol = ui.RGBA(255, 255, 255, .14)
	}
	w := 1 / scale
	root.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
		if rc.W <= 2*w || rc.H <= 2*w {
			return
		}
		if radii[0] > 0 && radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
			r := radii[0] / scale
			pt.Stroke(rc, borderCol, r, w)
			return
		}
		if radii == ([4]float32{}) {
			pt.Stroke(rc, borderCol, 0, w)
			return
		}
		// Partial tiling: draw subtle 1px border only along edges that are not tiled flush to screen.
		if radii[0] > 0 || radii[1] > 0 {
			pt.Line(rc.X, rc.Y+w*0.5, rc.X+rc.W, rc.Y+w*0.5, w, borderCol)
		}
		if radii[1] > 0 || radii[2] > 0 {
			pt.Line(rc.X+rc.W-w*0.5, rc.Y, rc.X+rc.W-w*0.5, rc.Y+rc.H, w, borderCol)
		}
		if radii[2] > 0 || radii[3] > 0 {
			pt.Line(rc.X, rc.Y+rc.H-w*0.5, rc.X+rc.W, rc.Y+rc.H-w*0.5, w, borderCol)
		}
		if radii[3] > 0 || radii[0] > 0 {
			pt.Line(rc.X+w*0.5, rc.Y, rc.X+w*0.5, rc.Y+rc.H, w, borderCol)
		}
	})
}

// ExtensionChecklist documents the integration points required when adding support for a new Linux DE/compositor.
func ExtensionChecklist() []string {
	return []string{
		"1. Display server and decoration capability detection in windowchrome.ResolveSessionCaps",
		"2. gtk-decoration-layout / Theme.WindowButtons start & end button mapping and dynamic updates",
		"3. Maximized, fullscreen, and GDK_WINDOW_STATE_*_TILED corner straightening in ResolveCornerRadii",
	}
}

// ControlsSide identifies which side of a toolbar or caption band hosts a button group.
type ControlsSide string

const (
	ControlsLeading  ControlsSide = "leading"
	ControlsTrailing ControlsSide = "trailing"
)

// ControlsForSide renders host caption controls from a filtered button list under a side-specific key.
func ControlsForSide(c *ui.Context, side ControlsSide, actions Actions, language string, buttons []string) {
	filtered := FilterCaptionButtons(buttons)
	if len(filtered) == 0 {
		return
	}
	k := desktopkit.For(c.Theme().Dark)
	tr := func(s string) string { return i18n.Translate(language, s) }
	groupKey := "window-controls-trailing"
	if side == ControlsLeading {
		groupKey = "window-controls-leading"
	}
	ui.Row(c.Key(groupKey)).Gap(2).Shrink(0).AlignItems(ui.Center).Children(func() {
		button := func(id, label string, icon desktopkit.IconName, action func()) ui.Element {
			name := tr(label)
			b := ui.ButtonBase(c.Key(id)).Size(42, 32).Shrink(0).Radius(5).
				AlignItems(ui.Center).Justify(ui.Center).Label(name).Tooltip(name).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(0)
			ink := k.Color("foreground-icon-secondary")
			pressed := b.Pressed() || (b.Focused() && c.KeyDown(ui.KeySpace))
			if pressed || b.Hovered() {
				ink = k.Color("foreground-icon-primary")
				fill := ink.Alpha(.08)
				if pressed {
					fill = ink.Alpha(.14)
				}
				if id == "close" {
					ink = k.Color("text-on-danger")
					fill = k.Color("gradient-button-danger-default-to")
					if pressed {
						fill = k.Color("gradient-button-danger-active-to")
					}
				}
				b.Background(fill)
			}
			b.Children(func() {
				k.Icon(c.Key("glyph"), icon, 14).TextColor(ink)
			})
			if b.Clicked() && action != nil {
				action()
			}
			return b
		}
		for _, kind := range filtered {
			switch kind {
			case "minimize":
				button("minimize", "最小化", desktopkit.IconRemove, actions.Minimize)
			case "maximize":
				label, icon := "最大化", desktopkit.IconMaximize
				if actions.IsMaximized != nil && actions.IsMaximized() {
					label, icon = "还原", desktopkit.IconCopy
				}
				button("maximize", label, icon, actions.ToggleMaximize).MaximizeButton()
			case "close":
				button("close", "关闭", desktopkit.IconDismiss, actions.Close)
			}
		}
	})
}
