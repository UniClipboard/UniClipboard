// Package desktopdemo launches isolated previews using shared production views.
package desktopdemo

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
)

type demoOptions struct {
	page, theme, quickState, seedPath string
	width, height                     int
	help                              bool
}

func parseDemoOptions(args []string) (demoOptions, error) {
	var opt demoOptions
	flags := flag.NewFlagSet("unic-desktop-demo", flag.ContinueOnError)
	flags.StringVar(&opt.page, "page", "history", "history, devices, audit, plugins, settings, quick-panel, cue, receive-cue, stack, stack-cursor, transfer-failure")
	flags.StringVar(&opt.theme, "theme", "system", "system, light, dark")
	flags.StringVar(&opt.quickState, "quick-state", "history", "history, disconnected, empty")
	flags.StringVar(&opt.seedPath, "seed", "", "optional path to a JSON seed document")
	flags.IntVar(&opt.width, "width", 1100, "window width in logical pixels")
	flags.IntVar(&opt.height, "height", 720, "window height in logical pixels")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			opt.help = true
			return opt, nil
		}
		return opt, err
	}
	if flags.NArg() != 0 {
		return opt, fmt.Errorf("unexpected demo argument: %s", flags.Arg(0))
	}
	if !slices.Contains([]string{"history", "devices", "audit", "plugins", "settings", "quick-panel", "cue", "receive-cue", "stack", "stack-cursor", "transfer-failure"}, opt.page) {
		return opt, fmt.Errorf("unknown demo page: %s", opt.page)
	}
	if !slices.Contains([]string{"system", "light", "dark"}, opt.theme) {
		return opt, fmt.Errorf("unknown demo theme: %s", opt.theme)
	}
	if !slices.Contains([]string{"history", "disconnected", "empty"}, opt.quickState) {
		return opt, fmt.Errorf("unknown quick panel state: %s", opt.quickState)
	}
	if opt.width < 600 || opt.height < 480 {
		return opt, fmt.Errorf("window size %dx%d must be at least 600x480", opt.width, opt.height)
	}
	return opt, nil
}

// Run parses all preview options before starting mygo. It never opens a service.
func Run(args []string) error {
	opt, err := parseDemoOptions(args)
	if err != nil || opt.help {
		return err
	}
	if opt.theme == "light" || opt.theme == "dark" {
		mygo.Theme.SetSource(mygo.ThemeSource(opt.theme))
	}
	switch opt.page {
	case "cue", "receive-cue", "stack", "stack-cursor":
		return runOverlayPreview(opt.page)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	demo, err := newDemoHost(ctx, opt)
	if err != nil {
		return err
	}
	if opt.page == "quick-panel" {
		panel := demo.panel(nil)
		defer panel.Close()
		mygo.App.SetName("unic Quick Panel Demo")
		panel.SetVisibilityCallback(func(visible bool) {
			if !visible {
				mygo.App.Quit()
			}
		})
		mygo.App.WhenReady(func() { panel.Open(quickpanel.Target{}, "", false) })
		mygo.App.OnWindowAllClosed(func() {})
		return mygo.App.Run()
	}
	screen := demo.desktop(opt.page)
	defer screen.Close()
	var win *mygo.Window
	panel := demo.panel(func(action string) {
		screen.OpenFromPanel(action)
		win.Show()
		win.Focus()
		win.Invalidate()
	})
	defer panel.Close()
	mygo.App.SetName("unic UI Demo")
	mygo.App.WhenReady(func() { win = openDemoWindow(screen, panel, opt) })
	return mygo.App.Run()
}

func openDemoWindow(screen *desktopui.Desktop, panel *desktopui.ProcessPanel, opt demoOptions) *mygo.Window {
	opts := mygo.WindowOptions{Title: "unic · " + i18n.Translate("zh-CN", "界面演示"), Width: opt.width, Height: opt.height, UseContentSize: true, MinWidth: 600, MinHeight: 480, Content: ui.View(screen.View)}
	var win *mygo.Window
	if runtime.GOOS == "linux" {
		actions := windowchrome.Actions{
			Window:   func() *mygo.Window { return win },
			Minimize: func() { win.Minimize() },
			ToggleMaximize: func() {
				if win.IsMaximized() {
					win.Unmaximize()
				} else {
					win.Maximize()
				}
				win.Invalidate()
			},
			IsMaximized: func() bool { return win != nil && win.IsMaximized() },
			Close:       func() { win.Close() },
		}
		caps := windowchrome.DetectCurrentSessionCaps(false)
		var leading, trailing func()
		if len(caps.StartButtons) > 0 {
			sb := slices.Clone(caps.StartButtons)
			leading = func() {
				windowchrome.ControlsForSide(windowchrome.ControlsLeading, actions, "zh-CN", sb)
			}
		}
		if len(caps.EndButtons) > 0 {
			eb := slices.Clone(caps.EndButtons)
			trailing = func() {
				windowchrome.ControlsForSide(windowchrome.ControlsTrailing, actions, "zh-CN", eb)
			}
		}
		screen.SetWindowToolbar(false, trailing)
		screen.SetWindowChrome(leading, windowchrome.SideControlsWidth(caps.StartButtons), windowchrome.SideControlsWidth(caps.EndButtons), func(root ui.Element, scale float32, dark bool) {
			windowchrome.DecorateWindowRoot(win, false, root, scale, dark)
		})
	}
	systemFrame := runtime.GOOS != "darwin" && runtime.GOOS != "linux"
	win = windowchrome.NewWindow(opts, systemFrame)
	var lastCornerRadius float32
	screen.SetWindowCornerRadius(func() float32 {
		if win != nil {
			if live := float32(win.CornerRadius()); live > 0 {
				lastCornerRadius = live
				return live
			}
		}
		if lastCornerRadius > 0 {
			return lastCornerRadius
		}
		return windowchrome.WindowCornerRadius(win, systemFrame)
	})
	screen.SetQuickPanelOpener(func(string) {
		panel.Open(quickpanel.Target{}, "", false)
	})
	return win
}
