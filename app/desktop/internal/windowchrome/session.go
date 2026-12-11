// Package windowchrome owns window decoration, Linux session capabilities, and caption actions.
package windowchrome

import (
	"math"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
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
func DecorateWindowRoot(win *mygo.Window, systemFrame bool, root ui.Element, scale float32, dark bool) {
	if runtime.GOOS != "linux" || systemFrame || win == nil {
		return
	}
	decorateLinuxWindowRoot(win, root, scale, dark, false)
}

// DecorateFloatingRoot applies one frame policy to application-owned panels and flyouts.
func DecorateFloatingRoot(win *mygo.Window, root ui.Element, border style.Color, dark, flyout bool) {
	c := ui.Current()
	if runtime.GOOS == "linux" && win != nil {
		if flyout {
			// Keep the inset used by the flyout's content measurement.
			root.Style(style.BorderWidth(1), style.BorderColor(style.Transparent))
		}
		decorateLinuxWindowRoot(win, root, 1, dark, true)
		return
	}
	if flyout {
		// Applying the view theme fills the synthetic canvas. A transparent
		// flyout needs that canvas to stay clear outside its rounded content.
		c.Root().Style(style.Background(style.Transparent))
	}
	root.Style(style.Radius(defaultCornerRadius), style.BorderWidth(1), style.BorderColor(border), style.Overflow(style.Clip))
}

func decorateLinuxWindowRoot(win *mygo.Window, root ui.Element, scale float32, dark, floating bool) {
	c := ui.Current()
	frame := ui.NewSignal(syncLinuxRootFrame(win, scale, dark, floating))
	refresh := func() {
		frame.Set(syncLinuxRootFrame(win, scale, c.Theme().Dark, floating))
	}
	ui.OnCleanup(win.OnShow(refresh))
	ui.OnCleanup(win.OnResize(refresh))
	ui.OnCleanup(win.OnMove(refresh))
	ui.OnCleanup(win.OnMaximize(refresh))
	ui.OnCleanup(win.OnUnmaximize(refresh))
	ui.OnCleanup(win.OnEnterFullScreen(refresh))
	ui.OnCleanup(win.OnLeaveFullScreen(refresh))
	ui.Watch(func() bool { return c.Theme().Dark }, func(_, _ bool) { refresh() })

	c.Root().Style(style.Dynamic(func() style.Attr {
		f := frame.Get()
		if f.transparent && !f.boxClip {
			return style.Background(style.Transparent)
		}
		return style.Attr{}
	}))
	root.Style(style.Dynamic(func() style.Attr {
		f := frame.Get()
		if f.boxClip {
			return style.Of(style.Overflow(style.Clip), style.Radius(0))
		}
		return style.Of(style.Overflow(style.Clip), frameRadius(f.radii, f.scale))
	}))
	root.DrawOver(func(p *ui.Painter, r ui.Rect) { frame.Peek().paintBorder(p, r) })
	ui.Watch(frame.Get, func(_, _ rootFrame) { root.Repaint() })
}

func syncLinuxRootFrame(win *mygo.Window, scale float32, dark, floating bool) rootFrame {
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
	return rootFrame{
		scale:       validFrameScale(scale),
		radii:       radii,
		drawBorder:  caps.WindowBorder,
		transparent: transparent,
		dark:        dark,
		boxClip:     boxClipActive,
	}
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
func ApplyRootFrame(root ui.Element, scale float32, radii [4]float32, drawBorder, transparent, dark bool) {
	applyRootFrame(root, scale, radii, drawBorder, transparent, dark, false)
}

type rootFrame struct {
	scale                                  float32
	radii                                  [4]float32
	drawBorder, transparent, dark, boxClip bool
}

func validFrameScale(scale float32) float32 {
	if scale <= 0 {
		return 1
	}
	return scale
}

func frameRadius(radii [4]float32, scale float32) style.Attr {
	return style.Radius(radii[0]/scale, radii[1]/scale, radii[2]/scale, radii[3]/scale)
}

func applyRootFrame(root ui.Element, scale float32, radii [4]float32, drawBorder, transparent, dark, boxClip bool) {
	c := ui.Current()
	if c != nil && transparent && !boxClip {
		// Clear mygo's synthetic root canvas fill so transparent rounded corners do not reveal
		// an opaque rectangle behind the clipped UI root.
		c.Root().Style(style.Background(style.Transparent))
	}
	scale = validFrameScale(scale)
	root.Style(style.Overflow(style.Clip))
	if radii != ([4]float32{}) && !boxClip {
		root.Style(frameRadius(radii, scale))
	}
	if !drawBorder {
		return
	}
	frame := rootFrame{scale: scale, radii: radii, drawBorder: drawBorder, dark: dark}
	root.DrawOver(frame.paintBorder)
}

func (f rootFrame) paintBorder(pt *ui.Painter, rc ui.Rect) {
	w := 1 / f.scale
	if !f.drawBorder || rc.W <= 2*w || rc.H <= 2*w {
		return
	}
	borderCol := style.RGBA(0, 0, 0, .14)
	if f.dark {
		borderCol = style.RGBA(255, 255, 255, .14)
	}
	radii := f.radii
	if radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
		pt.Border(rc, borderCol, w, radii[0]/f.scale)
		return
	}
	// Partial tiling: draw a one-pixel border along the free edges.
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
func ControlsForSide(side ControlsSide, actions Actions, language string, buttons []string) {
	filtered := FilterCaptionButtons(buttons)
	if len(filtered) == 0 {
		return
	}
	tr := func(s string) string { return i18n.Translate(language, s) }
	groupKey := "window-controls-trailing"
	if side == ControlsLeading {
		groupKey = "window-controls-leading"
	}
	ui.Row().Key(groupKey).Style(style.Gap(2), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		k := desktopkit.For(false)
		glyph := func(icon desktopkit.IconName) func() {
			return func() { k.Icon(icon, 14).Key("glyph") }
		}
		for _, kind := range filtered {
			switch kind {
			case "minimize":
				name := tr("最小化")
				captionButton("minimize", func() string { return name }, actions.Minimize).
					Children(glyph(desktopkit.IconRemove))
			case "maximize":
				maximized, refresh := watchMaximized(actions)
				name := func() string {
					if maximized.Get() {
						return tr("还原")
					}
					return tr("最大化")
				}
				toggle := func() {
					if actions.ToggleMaximize != nil {
						actions.ToggleMaximize()
						refresh()
					}
				}
				captionButton("maximize", name, toggle).MaximizeButton().Children(func() {
					ui.Show(maximized, glyph(desktopkit.IconCopy), glyph(desktopkit.IconMaximize))
				})
			case "close":
				name := tr("关闭")
				captionButton("close", func() string { return name }, actions.Close).
					Children(glyph(desktopkit.IconDismiss))
			}
		}
	})
}

func captionColor(token string) style.Color {
	return style.LightDark(desktopkit.For(false).Color(token), desktopkit.For(true).Color(token))
}

func captionButton(id string, name func() string, action func()) ui.Element {
	ink := captionColor("foreground-icon-primary")
	hover, pressed := captionInkAlpha(.08), captionInkAlpha(.14)
	if id == "close" {
		ink = captionColor("text-on-danger")
		hover = captionColor("gradient-button-danger-default-to")
		pressed = captionColor("gradient-button-danger-active-to")
	}
	button := ui.ButtonBase().Key(id).Style(
		style.Width(42), style.Height(32), style.NoShrink(true), style.Radius(5),
		style.Align(style.Center), style.Justify(style.Center),
		style.TextColor(captionColor("foreground-icon-secondary")),
		style.Hover(style.Background(hover), style.TextColor(ink)),
		style.Pressed(style.Background(pressed), style.TextColor(ink)),
	).Label(name).Tooltip(name).FocusRingColor(captionColor("border-focus-ring")).FocusRingOffset(0)
	if action != nil {
		button.OnClick(action)
	}
	return button
}

func captionInkAlpha(alpha float32) style.Color {
	const token = "foreground-icon-primary"
	return style.LightDark(desktopkit.For(false).Color(token).Alpha(alpha), desktopkit.For(true).Color(token).Alpha(alpha))
}

func watchMaximized(actions Actions) (*ui.Signal[bool], func()) {
	var win *mygo.Window
	if actions.Window != nil {
		win = actions.Window()
	}
	isMaximized := actions.IsMaximized
	if isMaximized == nil && win != nil {
		isMaximized = win.IsMaximized
	}
	if isMaximized == nil {
		return ui.NewSignal(false), func() {}
	}
	state := ui.NewSignal(ui.Untrack(isMaximized))
	refresh := func() { state.Set(isMaximized()) }
	if win != nil {
		ui.OnCleanup(win.OnMaximize(refresh))
		ui.OnCleanup(win.OnUnmaximize(refresh))
	}
	return state, refresh
}
