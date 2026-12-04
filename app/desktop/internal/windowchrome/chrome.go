// Package windowchrome owns native window decoration and caption actions.
package windowchrome

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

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

// NewFlyout keeps the native parent, placement and focus behavior.
func NewFlyout(opts mygo.FlyoutOptions) *mygo.Window {
	opts.CornerRadius = defaultCornerRadius
	return withLinuxChrome(true, func() *mygo.Window { return mygo.NewFlyout(opts) })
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
		opts.TrafficLightPosition = &mygo.Point{X: 14, Y: 18}
	} else if platform == "linux" && DetectDisplay(platform) == DisplayX11 && LinuxX11Composited() {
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
}

// NativeView reserves host caption controls when the native title bar is hidden.
func NativeView(c *ui.Context, body func()) {
	k := desktopkit.For(c.Theme().Dark)
	bar := c.TitleBar()
	height, left, right, alignment := max(bar.Height, 38), bar.Left, bar.Right, ui.Start
	if runtime.GOOS == "darwin" {
		// The application paints this bar; macOS paints its real traffic lights.
		height = max(bar.Height, 32)
		left = max(bar.Left, bar.Right) + 12
		right, alignment = left, ui.Center
	}
	k.UiRoot(c, func() {
		ui.Column(c).Fill().Gap(0).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c.Key("native-caption")).Height(height).Padding(0, right, 0, left).AlignItems(ui.Center).Justify(alignment).DragWindow().Children(func() {
				k.Text(c, "Unic", desktopkit.TextProps{})
			})
			ui.Column(c.Key("window-body")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(body)
		})
	})
}

// Controls supplies the trailing slot of an existing application toolbar.
func Controls(c *ui.Context, actions Actions, language string) {
	ControlsForSide(c, ControlsTrailing, actions, language, []string{"minimize", "maximize", "close"})
}

// View supplies a minimal fallback only for pages without an application toolbar.
func View(c *ui.Context, actions Actions, language string, body func()) {
	k := desktopkit.For(c.Theme().Dark)
	k.UiRoot(c, func() {
		ui.Column(c).Fill().Gap(0).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c.Key("caption")).Height(48).Shrink(0).AlignItems(ui.Center).DragWindow().Children(func() {
				ui.Spacer(c)
				Controls(c, actions, language)
			})
			ui.Column(c.Key("window-body")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(body)
		})
	})
}

// ViewWithLayout renders a minimal padded fallback band on Linux respecting start/end caption buttons and frame clipping.
func ViewWithLayout(c *ui.Context, actions Actions, language string, startButtons, endButtons []string, decorateRoot func(*ui.Context, ui.Element), body func()) {
	k := desktopkit.For(c.Theme().Dark)
	root := k.UiRoot(c, func() {
		ui.Column(c).Fill().Gap(0).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c.Key("caption")).Height(48).Padding(0, 12, 0, 16).Gap(8).Shrink(0).AlignItems(ui.Center).DragWindow().Children(func() {
				if len(FilterCaptionButtons(startButtons)) > 0 {
					ControlsForSide(c, ControlsLeading, actions, language, startButtons)
				}
				k.Text(c, "Unic", desktopkit.TextProps{Role: desktopkit.RoleHeadline, Emphasized: true})
				ui.Spacer(c)
				if len(FilterCaptionButtons(endButtons)) > 0 {
					ControlsForSide(c, ControlsTrailing, actions, language, endButtons)
				}
			})
			ui.Column(c.Key("window-body")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(body)
		})
	})
	if decorateRoot != nil {
		decorateRoot(c, root)
	}
}
