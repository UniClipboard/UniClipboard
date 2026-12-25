package helper

import (
	"context"
	"fmt"
	"runtime"

	"github.com/egoist/mygo"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/trayicon"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

var checkDesktopUpdates func()

var showDesktop = func() {}
var openDesktopRoute = func(string) {}
var showQuickPanel = func() {}

type trayController struct {
	updateConfig      func(config.Desktop)
	updatePending     func(notifications.PendingSummary)
	updateUpdateCheck func(bool)
}

type trayHost interface {
	SetIcon(png []byte, template bool) error
	SetToolTip(tip string)
	SetMenu(m *mygo.Menu)
	PopUpMenu()
	OnClick(fn func()) func()
	OnRightClick(fn func()) func()
	Destroy()
}

type trayHooks struct {
	onThemeUpdated     func(func()) func()
	watchTheme         func(context.Context, func())
	onWillQuit         func(func())
	runOnMain          func(func())
	preferredLanguages func() []string
}

// trayMenuOnRightClick reports whether the platform requires keeping Tray.Menu
// unset so primary clicks reach OnClick, popping up the menu only on secondary
// click. On macOS, NSStatusItem swallows clicks whenever a menu is attached.
// Windows always routes left clicks to OnClick and right clicks to the attached
// menu; Linux AppIndicator requires a persistent menu and routes activation to
// OnClick via SetActivatable.
func trayMenuOnRightClick(goos string) bool {
	return goos == "darwin"
}

func setupTray(ctx context.Context, cfg config.Desktop) *trayController {
	return setupTrayWith(ctx, cfg, runtime.GOOS, func(opts mygo.TrayOptions) (trayHost, error) {
		return mygo.NewTray(opts)
	}, trayHooks{
		onThemeUpdated:     mygo.Theme.OnUpdated,
		watchTheme:         trayicon.WatchTheme,
		onWillQuit:         func(fn func()) { mygo.App.OnWillQuit(func(*mygo.QuitEvent) { fn() }) },
		runOnMain:          mygo.RunOnMain,
		preferredLanguages: mygo.App.PreferredLanguages,
	})
}

func setupTrayWith(ctx context.Context, cfg config.Desktop, goos string, createTray func(mygo.TrayOptions) (trayHost, error), hooks trayHooks) *trayController {
	resolveLang := func(configured string) string {
		var preferred []string
		if hooks.preferredLanguages != nil {
			preferred = hooks.preferredLanguages()
		}
		return i18n.ResolveLanguage(configured, preferred)
	}
	language := resolveLang(cfg.Language)
	var pending notifications.PendingSummary
	updateCheckAvailable := false
	rightClickMenu := trayMenuOnRightClick(goos)

	buildTooltip := func(lang string, p notifications.PendingSummary) string {
		if p.Count > 0 {
			return host.ProductName + " · " + fmt.Sprintf(i18n.Translate(lang, "待批准设备请求 (%d)"), p.Count)
		}
		return host.ProductName
	}
	menu := func(lang string, p notifications.PendingSummary) *mygo.Menu {
		tr := func(text string) string { return i18n.Translate(lang, text) }
		var items []*mygo.MenuItem
		if p.Count > 0 {
			route := "devices"
			if p.FirstID != "" {
				route = "devices:" + p.FirstID
			}
			items = append(items,
				&mygo.MenuItem{
					Label: fmt.Sprintf(tr("待批准设备请求 (%d)…"), p.Count),
					Click: func(*mygo.MenuItem, *mygo.Window) { openDesktopRoute(route) },
				},
				mygo.Separator(),
			)
		}
		items = append(items,
			&mygo.MenuItem{Label: tr("打开主窗口"), Click: func(*mygo.MenuItem, *mygo.Window) { showDesktop() }},
			&mygo.MenuItem{Label: tr("快捷面板"), Click: func(*mygo.MenuItem, *mygo.Window) { showQuickPanel() }},
			&mygo.MenuItem{Label: tr("设置"), Click: func(*mygo.MenuItem, *mygo.Window) { openDesktopRoute("settings:workspace") }},
		)
		if updateCheckAvailable && checkDesktopUpdates != nil {
			items = append(items, &mygo.MenuItem{Label: tr("检查更新"), Click: func(*mygo.MenuItem, *mygo.Window) { checkDesktopUpdates() }})
		}
		items = append(items, mygo.Separator(), &mygo.MenuItem{Label: tr("退出"), Role: mygo.RoleQuit})
		return mygo.NewMenu(items)
	}

	noop := &trayController{
		updateConfig:      func(config.Desktop) {},
		updatePending:     func(notifications.PendingSummary) {},
		updateUpdateCheck: func(bool) {},
	}
	raw, template, err := trayicon.Render(cfg.TrayIcon)
	if err != nil {
		host.LogFailure()
		return noop
	}
	currentMenu := menu(language, pending)
	opts := mygo.TrayOptions{
		ID:             "unic-desktop",
		Icon:           raw,
		IconIsTemplate: template,
		ToolTip:        buildTooltip(language, pending),
	}
	if !rightClickMenu {
		opts.Menu = currentMenu
	}
	tray, err := createTray(opts)
	if err != nil {
		// Some desktop sessions do not provide a tray host.
		host.LogFailure()
		return noop
	}
	tray.OnClick(func() { showDesktop() })
	if rightClickMenu {
		tray.OnRightClick(func() {
			tray.SetMenu(currentMenu)
			defer tray.SetMenu(nil)
			tray.PopUpMenu()
		})
	}
	icon := trayicon.NewDisplayed(cfg.TrayIcon, tray.SetIcon)
	themeCtx, cancelTheme := context.WithCancel(ctx)
	refresh := func() {
		hooks.runOnMain(func() {
			if themeCtx.Err() == nil {
				if err := icon.Refresh(); err != nil {
					host.LogFailure()
				}
			}
		})
	}
	stopTheme := hooks.onThemeUpdated(refresh)
	hooks.watchTheme(themeCtx, refresh)
	hooks.onWillQuit(func() { cancelTheme(); stopTheme(); tray.Destroy() })
	return &trayController{
		updateUpdateCheck: func(available bool) {
			if available == updateCheckAvailable {
				return
			}
			updateCheckAvailable = available
			currentMenu = menu(language, pending)
			if !rightClickMenu {
				tray.SetMenu(currentMenu)
			}
		},
		updateConfig: func(current config.Desktop) {
			nextLanguage := resolveLang(current.Language)
			if nextLanguage != language {
				language = nextLanguage
				currentMenu = menu(language, pending)
				if !rightClickMenu {
					tray.SetMenu(currentMenu)
				}
				tray.SetToolTip(buildTooltip(language, pending))
			}
			if err := icon.SetStyle(current.TrayIcon); err != nil {
				host.LogFailure()
			}
		},
		updatePending: func(current notifications.PendingSummary) {
			if current == pending {
				return
			}
			pending = current
			currentMenu = menu(language, pending)
			if !rightClickMenu {
				tray.SetMenu(currentMenu)
			}
			tray.SetToolTip(buildTooltip(language, pending))
		},
	}
}
