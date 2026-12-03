package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/trayconfig"
	"github.com/uniclipboard/unic/app/desktop/internal/trayicon"
)

var trayName = "UniClipboard"
var trayID = "unic-desktop"

func runNativeTray(r *trayRuntime) error {
	started := time.Now()
	mygo.App.SetName(trayName)
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { r.cancel() })

	open := func() {
		go r.runAsync(func(ctx context.Context) error { return r.openGUI(ctx, "") })
	}
	if runtime.GOOS == "darwin" {
		mygo.App.OnActivate(func(bool) {
			if r.launcher && !r.launcherHandled.Load() && time.Since(started) < 45*time.Second {
				return
			}
			open()
		})
	}
	mygo.App.WhenReady(func() {
		tray, trayErr := createTray(r, open)
		if trayErr != nil {
			// System tray is an optional sub-capability (e.g. trayless Linux Wayland compositors).
			fmt.Fprintf(os.Stderr, "unic-helper: system tray unavailable, continuing without tray icon: %v\n", trayErr)
		} else if tray != nil {
			mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })
		}
		r.entered()
		go func() { <-r.ctx.Done(); mygo.App.Quit() }()
	})
	return mygo.App.Run()
}

func createTray(r *trayRuntime, open func()) (*mygo.Tray, error) {
	menuFor := func(cfg trayconfig.Desktop) *mygo.Menu {
		language := i18n.ResolveLanguage(cfg.Language, mygo.App.PreferredLanguages())
		openLabel, quitLabel := i18n.TrayLabels(language)
		return mygo.NewMenu([]*mygo.MenuItem{
			{Label: openLabel, Click: func(*mygo.MenuItem, *mygo.Window) { open() }},
			{Label: quitLabel, Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() { r.requestQuit(); r.cancel() }()
			}},
		})
	}
	cfg := r.settings.Current().Desktop
	if cfg.ColorMode != "system" {
		mygo.Theme.SetSource(mygo.ThemeSource(cfg.ColorMode))
	}
	menu := menuFor(cfg)
	rightClickMenu := runtime.GOOS == "darwin"
	var tray *mygo.Tray
	icon := trayicon.New(func(raw []byte, template bool) error {
		if tray != nil {
			return tray.SetIcon(raw, template)
		}
		opts := mygo.TrayOptions{ID: trayID, Icon: raw, IconIsTemplate: template, ToolTip: trayName}
		if !rightClickMenu {
			opts.Menu = menu
		}
		var err error
		tray, err = mygo.NewTray(opts)
		return err
	})
	if err := icon.SetStyle(cfg.TrayIcon); err != nil {
		return nil, err
	}
	tray.OnClick(open)
	if rightClickMenu {
		tray.OnRightClick(func() {
			tray.SetMenu(menu)
			defer tray.SetMenu(nil)
			tray.PopUpMenu()
		})
	}
	refresh := func() {
		mygo.RunOnMain(func() {
			if r.ctx.Err() == nil {
				_ = icon.Refresh()
			}
		})
	}
	if runtime.GOOS == "linux" {
		stopTheme := mygo.Theme.OnUpdated(refresh)
		mygo.App.OnWillQuit(func(*mygo.QuitEvent) { stopTheme() })
		trayicon.WatchTheme(r.ctx, refresh)
	}

	go func() {
		_ = r.settings.Watch(r.ctx, func(current trayconfig.Config) {
			mygo.RunOnMain(func() {
				if r.ctx.Err() != nil {
					return
				}
				next := current.Desktop
				if next.Language != cfg.Language {
					menu = menuFor(next)
					if !rightClickMenu {
						tray.SetMenu(menu)
					}
				}
				if next.ColorMode != cfg.ColorMode {
					mygo.Theme.SetSource(mygo.ThemeSource(next.ColorMode))
				}
				_ = icon.SetStyle(next.TrayIcon)
				cfg = next
			})
		})
	}()
	return tray, nil
}
