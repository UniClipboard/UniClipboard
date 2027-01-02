// Package windowchrome owns native window decoration and caption actions.
package windowchrome

import (
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/display"
)

// NewMainWindow applies the taskbar identity before the first show, with either frame policy.
func NewMainWindow(opts mygo.WindowOptions, systemFrame bool) *mygo.Window {
	win := NewWindow(opts, systemFrame)
	switch runtime.GOOS {
	case "windows":
		_ = win.SetIcon(appicons.WindowsPNG)
	case "linux":
		configureLinuxMainWindow(win)
	}
	return win
}

// NewWindow applies the desktop frame policy before the window is mapped.
func NewWindow(opts mygo.WindowOptions, systemFrame bool) *mygo.Window {
	create := func() *mygo.Window {
		Configure(&opts, runtime.GOOS, systemFrame)
		return mygo.NewWindow(opts)
	}
	if systemFrame {
		return create()
	}
	return withLinuxChrome(false, create)
}

// NewFramelessWindow creates a window whose content owns its frame.
func NewFramelessWindow(opts mygo.WindowOptions) *mygo.Window {
	opts.Frameless = true
	win := withLinuxChrome(true, func() *mygo.Window {
		if runtime.GOOS == "linux" {
			Configure(&opts, runtime.GOOS, false)
		}
		return mygo.NewWindow(opts)
	})
	configureWindowsFramelessWindow(win, opts)
	return win
}

// panelMaterial is shared by both native constructors. Flyouts need their
// own constructor to preserve parent ownership and anchor placement.
func panelMaterial(platform string, kind desktopkit.PanelKind, glassAvailable bool) (mygo.Vibrancy, int) {
	material := desktopkit.WindowVibrancy(platform, glassAvailable)
	if material == mygo.VibrancyAcrylic {
		return material, desktopkit.AcrylicPanelRadius
	}
	// The satellite animates inside a larger transparent window. Its glass
	// belongs to the card, never to the native flyout.
	if kind == desktopkit.ClipboardFlyout {
		return mygo.VibrancyNone, defaultCornerRadius
	}
	if platform != "darwin" {
		return mygo.VibrancyNone, 0
	}
	radius := 0
	if kind == desktopkit.RadarPanel {
		radius = desktopkit.GlassRadarRadius
	} else if material == mygo.VibrancyGlass {
		radius = defaultCornerRadius
	}
	return material, radius
}

// NewPanelWindow applies the panel policy only to Quick Panel and Drop.
// Transparent overlays such as Cue use NewFramelessWindow directly.
func NewPanelWindow(opts mygo.WindowOptions, kind desktopkit.PanelKind) *mygo.Window {
	opts.Panel = runtime.GOOS == "darwin" || runtime.GOOS == "linux"
	opts.Vibrancy, opts.CornerRadius = panelMaterial(runtime.GOOS, kind, hasLiquidGlass())
	win := NewFramelessWindow(opts)
	if kind == desktopkit.RadarPanel && opts.Vibrancy == mygo.VibrancyGlass {
		enableDropGlassInteraction(win)
	}
	bindPanelMaterial(win, opts.Vibrancy, !opts.DisableFocus)
	return win
}

// NewPanelFlyout keeps the macOS host transparent around its card.
func NewPanelFlyout(opts mygo.FlyoutOptions) *mygo.Window {
	opts.Vibrancy, opts.CornerRadius = panelMaterial(runtime.GOOS, desktopkit.ClipboardFlyout, hasLiquidGlass())
	win := withLinuxChrome(true, func() *mygo.Window { return mygo.NewFlyout(opts) })
	bindPanelMaterial(win, opts.Vibrancy, opts.Focusable)
	return win
}

func withLinuxChrome(floating bool, create func() *mygo.Window) *mygo.Window {
	if runtime.GOOS != "linux" {
		return create()
	}
	var win *mygo.Window
	mygo.RunOnMain(func() {
		var off func()
		off = mygo.App.OnWindowCreated(func(created *mygo.Window) {
			off()
			configureLinuxWindow(created, floating)
		})
		defer off()
		win = create()
	})
	if win == nil {
		// mygo drops the callback after shutdown. Match the constructor's
		// behavior by returning the destroyed window handle it provides then.
		return create()
	}
	return win
}

// Configure preserves native resize edges while selecting the title-bar policy.
func Configure(opts *mygo.WindowOptions, platform string, system bool) {
	opts.TitleBarStyle = mygo.TitleBarHidden
	opts.HideWindowButtons = (platform == "windows" || platform == "linux") && !system
	if system {
		opts.TitleBarStyle = mygo.TitleBarDefault
	} else if platform == "darwin" {
		opts.TrafficLightPosition = &mygo.Point{X: 14, Y: 14}
	} else if platform == "linux" && display.Detect(platform) == display.X11 && LinuxX11Composited() {
		// On composited X11 with GTK CSD (enabled in configureLinuxWindow), an ARGB
		// transparent surface lets GTK draw rounded corners and drop shadows cleanly
		// over the compositor/wallpaper. Non-composited X11 keeps an opaque visual
		// and relies on XShape or straight corners.
		opts.Transparent = true
	}
}

// Actions use the window's existing close handler and OS maximize state.
type Actions struct {
	Minimize, ToggleMaximize, Close func()
	IsMaximized                     func() bool
	Window                          func() *mygo.Window
}

// NativeView keeps the macOS traffic-light drag area over a full-bleed fallback.
func NativeView(body func()) {
	c := ui.Current()
	k := desktopkit.For(ui.Untrack(c.Theme).Dark)
	bar := c.TitleBar()
	k.UiRoot(func() {
		body()
		ui.Row().Key("native-caption").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
			s.Height(func() float32 { return max(bar.Get().Height, 32) }),
		).DragWindow()
	})
}

// Controls supplies the trailing slot of an existing application toolbar.
func Controls(actions Actions, language string) {
	ControlsForSide(ControlsTrailing, actions, language, []string{"minimize", "maximize", "close"})
}

// View overlays caption actions on a full-bleed fallback without a toolbar.
func View(actions Actions, language string, body func()) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)
	h := desktopkit.DefaultShellChrome().TitleBarHeight
	k.UiRoot(func() {
		body()
		ui.Row().Key("caption").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(h), s.Align(s.Center), s.Justify(s.End)).DragWindow().Children(func() {
			Controls(actions, language)
		})
	})
}

// ViewWithLayout overlays Linux caption actions on a full-bleed fallback.
func ViewWithLayout(actions Actions, language string, startButtons, endButtons []string, decorateRoot func(ui.Element), body func()) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)
	h := desktopkit.DefaultShellChrome().TitleBarHeight
	root := k.UiRoot(func() {
		body()
		ui.Row().Key("caption").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(h), s.Padding(0, 12, 0, 16), s.Gap(8), s.Align(s.Center)).DragWindow().Children(func() {
			if len(FilterCaptionButtons(startButtons)) > 0 {
				ControlsForSide(ControlsLeading, actions, language, startButtons)
			}
			ui.Spacer()
			if len(FilterCaptionButtons(endButtons)) > 0 {
				ControlsForSide(ControlsTrailing, actions, language, endButtons)
			}
		})
	})
	if decorateRoot != nil {
		decorateRoot(root)
	}
}
