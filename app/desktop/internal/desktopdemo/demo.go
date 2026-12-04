// Package desktopdemo launches isolated previews using shared production views.
package desktopdemo

import (
	"errors"
	"flag"
	"fmt"
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
)

// Run parses all preview options before starting mygo. It never opens a service.
func Run(args []string) error {
	flags := flag.NewFlagSet("unic-desktop-demo", flag.ContinueOnError)
	page := flags.String("page", "history", "history, devices, settings, quick-panel")
	theme := flags.String("theme", "system", "system, light, dark")
	quickState := flags.String("quick-state", "history", "history, disconnected, empty")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected demo argument: %s", flags.Arg(0))
	}
	if !slices.Contains([]string{"history", "devices", "settings", "quick-panel"}, *page) {
		return fmt.Errorf("unknown demo page: %s", *page)
	}
	if !slices.Contains([]string{"system", "light", "dark"}, *theme) {
		return fmt.Errorf("unknown demo theme: %s", *theme)
	}
	if !slices.Contains([]string{"history", "disconnected", "empty"}, *quickState) {
		return fmt.Errorf("unknown quick panel state: %s", *quickState)
	}
	if *page == "quick-panel" {
		quick := desktopui.NewQuickPreview(fixtures.Quick(*theme, *quickState))
		mygo.App.SetName("unic Quick Panel Demo")
		mygo.App.WhenReady(func() { quick.Open(mygo.App.Quit) })
		mygo.App.OnWindowAllClosed(func() {})
		return mygo.App.Run()
	}
	screen := desktopui.NewPreview(fixtures.Desktop(*page, *theme))
	mygo.App.SetName("unic UI Demo")
	mygo.App.WhenReady(func() {
		opts := mygo.WindowOptions{Title: "unic · " + i18n.Translate("zh-CN", "界面演示"), Width: 1100, Height: 720, UseContentSize: true, MinWidth: 600, MinHeight: 480, Content: ui.View(screen.View)}
		var win *mygo.Window
		if runtime.GOOS == "linux" {
			actions := windowchrome.Actions{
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
			var leading, trailing func(*ui.Context)
			if len(caps.StartButtons) > 0 {
				sb := slices.Clone(caps.StartButtons)
				leading = func(c *ui.Context) {
					windowchrome.ControlsForSide(c, windowchrome.ControlsLeading, actions, "zh-CN", sb)
				}
			}
			if len(caps.EndButtons) > 0 {
				eb := slices.Clone(caps.EndButtons)
				trailing = func(c *ui.Context) {
					windowchrome.ControlsForSide(c, windowchrome.ControlsTrailing, actions, "zh-CN", eb)
				}
			}
			screen.SetWindowToolbar(false, trailing)
			screen.SetWindowChrome(leading, windowchrome.SideControlsWidth(caps.StartButtons), windowchrome.SideControlsWidth(caps.EndButtons), func(c *ui.Context, root ui.Element, scale float32, dark bool) {
				windowchrome.DecorateWindowRoot(win, false, c, root, scale, dark)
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
		var quick *desktopui.QuickPreview
		screen.SetQuickPanelOpener(func(theme string) {
			if quick == nil {
				quick = desktopui.NewQuickPreview(fixtures.Quick(theme, "history"))
				quick.Open(func() { quick = nil })
			} else {
				quick.Show()
			}
		})
	})
	return mygo.App.Run()
}
