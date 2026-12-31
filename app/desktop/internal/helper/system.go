package helper

import (
	"context"
	"fmt"
	"runtime"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/notifications"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
	"github.com/uniclipboard/unic/app/desktop/internal/trayicon"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

var checkDesktopUpdates func()

var showDesktop = func() {}
var openDesktopRoute = func(string) {}
var showQuickPanel = func() {}

type trayController struct {
	updateConfig      func(config.Config)
	updatePending     func(notifications.PendingSummary)
	updateUpdateCheck func(bool)
}

type trayHost interface {
	SetIcon(png []byte, template bool) error
	SetToolTip(tip string)
	SetMenu(m resident.Menu)
	PopUpMenu()
	OnClick(fn func()) func()
	OnRightClick(fn func()) func()
	Destroy()
}

type trayHooks struct {
	setSync            func(context.Context, bool) error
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
// menu; Linux StatusNotifierItem requires a persistent menu and routes activation to
// OnClick when supported by the desktop shell.
func trayMenuOnRightClick(goos string) bool {
	return goos == "darwin"
}

func (r *trayRuntime) setupTray(ctx context.Context, cfg config.Config) *trayController {
	return setupTrayWith(ctx, cfg, runtime.GOOS, func(opts resident.TrayOptions) (trayHost, error) {
		return resident.NewTray(opts)
	}, trayHooks{
		setSync:            r.setTraySync,
		onThemeUpdated:     resident.OnThemeUpdated,
		watchTheme:         trayicon.WatchTheme,
		onWillQuit:         resident.OnWillQuit,
		runOnMain:          resident.OnMain,
		preferredLanguages: resident.PreferredLanguages,
	})
}

func buildTooltip(lang string, p notifications.PendingSummary) string {
	if p.Count > 0 {
		return host.ProductName + " · " + fmt.Sprintf(i18n.Translate(lang, "待批准设备请求 (%d)"), p.Count)
	}
	return host.ProductName
}

func trayMenu(lang string, p notifications.PendingSummary, updateCheckAvailable bool, syncItem resident.Item) resident.Menu {
	tr := func(text string) string { return i18n.Translate(lang, text) }
	var items resident.Menu
	if p.Count > 0 {
		route := "devices"
		if p.FirstID != "" {
			route = "devices:" + p.FirstID
		}
		items = append(items,
			resident.Item{
				Label: fmt.Sprintf(tr("待批准设备请求 (%d)…"), p.Count),
				Click: func() { openDesktopRoute(route) },
			},
			resident.Item{},
		)
	}
	items = append(items,
		resident.Item{Label: tr("打开主窗口"), Click: func() { showDesktop() }},
		resident.Item{Label: tr("快捷面板"), Click: func() { showQuickPanel() }},
		syncItem,
		resident.Item{Label: tr("设置"), Click: func() { openDesktopRoute("settings:workspace") }},
	)
	if updateCheckAvailable && checkDesktopUpdates != nil {
		items = append(items, resident.Item{Label: tr("检查更新"), Click: func() { checkDesktopUpdates() }})
	}
	items = append(items, resident.Item{}, resident.Item{Label: tr("退出"), Click: resident.Quit})
	return items
}

func setupTrayWith(ctx context.Context, cfg config.Config, goos string, createTray func(resident.TrayOptions) (trayHost, error), hooks trayHooks) *trayController {
	resolveLang := func(configured string) string {
		var preferred []string
		if hooks.preferredLanguages != nil {
			preferred = hooks.preferredLanguages()
		}
		return i18n.ResolveLanguage(configured, preferred)
	}
	language := resolveLang(cfg.Desktop.Language)
	var pending notifications.PendingSummary
	updateCheckAvailable := false
	rightClickMenu := trayMenuOnRightClick(goos)

	noop := &trayController{
		updateConfig:      func(config.Config) {},
		updatePending:     func(notifications.PendingSummary) {},
		updateUpdateCheck: func(bool) {},
	}
	raw, template, err := trayicon.Render(cfg.Desktop.TrayIcon)
	if err != nil {
		host.LogFailure()
		return noop
	}
	trayCtx, cancel := context.WithCancel(ctx)
	toggle := traySync{enabled: cfg.Sync.Enabled}
	var tray trayHost
	var currentMenu resident.Menu
	refreshMenu := func() {
		currentMenu = trayMenu(language, pending, updateCheckAvailable, toggle.item(language))
		if tray != nil && !rightClickMenu {
			tray.SetMenu(currentMenu)
		}
	}
	toggle.change = func(enabled bool) {
		toggle.start(trayCtx, enabled, hooks, refreshMenu)
	}
	refreshMenu()
	opts := resident.TrayOptions{
		ID:             "unic-desktop",
		Icon:           raw,
		IconIsTemplate: template,
		ToolTip:        buildTooltip(language, pending),
	}
	if !rightClickMenu {
		opts.Menu = currentMenu
	}
	tray, err = createTray(opts)
	if err != nil {
		cancel()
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
	icon := trayicon.NewDisplayed(cfg.Desktop.TrayIcon, tray.SetIcon)
	refresh := func() {
		hooks.runOnMain(func() {
			if trayCtx.Err() == nil {
				if err := icon.Refresh(); err != nil {
					host.LogFailure()
				}
			}
		})
	}
	stopTheme := hooks.onThemeUpdated(refresh)
	hooks.watchTheme(trayCtx, refresh)
	hooks.onWillQuit(func() { cancel(); stopTheme(); tray.Destroy() })
	return &trayController{
		updateUpdateCheck: func(available bool) {
			if available == updateCheckAvailable {
				return
			}
			updateCheckAvailable = available
			refreshMenu()
		},
		updateConfig: func(current config.Config) {
			nextLanguage := resolveLang(current.Desktop.Language)
			languageChanged := nextLanguage != language
			if languageChanged {
				language = nextLanguage
				tray.SetToolTip(buildTooltip(language, pending))
			}
			if toggle.observe(current.Sync.Enabled) || languageChanged {
				refreshMenu()
			}
			if err := icon.SetStyle(current.Desktop.TrayIcon); err != nil {
				host.LogFailure()
			}
		},
		updatePending: func(current notifications.PendingSummary) {
			if current == pending {
				return
			}
			pending = current
			refreshMenu()
			tray.SetToolTip(buildTooltip(language, pending))
		},
	}
}
