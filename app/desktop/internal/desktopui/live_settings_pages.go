package desktopui

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

// Bind page lifetimes once at the window root. Rebuilding a settings row or
// changing the theme must not renew a subscription or repeat a host action.
func (d *viewState) bindSettingsPages() {
	c, l := ui.Current(), d.live
	revision, workspace := d.updates.settings.signal(), d.workspaceLayout
	type binding struct {
		page       string
		generation uint64
	}
	ui.Watch(func() binding {
		if workspace.Get().page != "settings" {
			return binding{}
		}
		revision.Get()
		if !l.loaded {
			return binding{}
		}
		page := d.settings.Value
		if page == "" || page == "plugins" {
			page = "general"
		}
		return binding{page, d.settingsBinding}
	}, func(active, _ binding) {
		switch active.page {
		case "general":
			d.refreshCLIInstall(c.Now(), false)
			ui.OnCleanup(d.cli.Hide)
		case "storage":
			if !d.storage.Requested {
				d.refreshStorageUsage()
			}
			ui.OnCleanup(d.storage.Leave)
		case "external-api":
			d.watchExternalAPI()
		case "shortcuts":
			d.updateWaylandExport()
		case "notifications":
			d.notifications.Show(l.Context, l.Events.Post, c.Now(), c.After, func() {
				d.toastWarning(d.tr("通知权限状态读取失败，请重试。"), desktopkit.ToastOptions{ID: "notif-perm"})
			})
			ui.OnCleanup(d.notifications.Hide)
		case "diagnostics":
			d.checkDiagnostics()
			l.scheduleWake(&d.historyView)
			ui.OnCleanup(d.diagnostics.Hide)
		}
	})
}

// Rebinding the host invalidates outstanding work even when the route did
// not change. Keep other pages independent of the replaced action.
func (d *viewState) rebindSettingsPage(page string) {
	if d.workspaceLayout != nil && d.page == "settings" && d.settings.Value == page {
		d.settingsBinding++
		d.publishView()
	}
}

func (d *viewState) recoverSettingsPage() {
	d.diagnostics.Recover()
	d.extAPI.hide()
	d.storage.Recover()
	if d.page == "settings" && (d.settings.Value == "external-api" || d.settings.Value == "storage") {
		d.settingsBinding++
	}
}

func (d *viewState) checkDiagnostics() {
	if d.diagnostics.Due(time.Now()) {
		d.refreshDiagnosticsAt(time.Time{})
	}
}

func (d *viewState) watchExternalAPI() {
	l, s := d.live, &d.extAPI
	revision := d.updates.settings.signal()
	ui.Watch(func() bool {
		revision.Get()
		return l.Settings.View().Config.ExternalAPI.Enabled
	}, func(enabled, _ bool) {
		if !enabled {
			return
		}
		s.Show(l.Context, l.enqueue)
		ui.OnCleanup(s.hide)
		ui.Watch(func() bool {
			revision.Get()
			host, _ := form.SplitExternalListen(l.Settings.View().Config.ExternalAPI.Listen)
			return host == "0.0.0.0"
		}, func(lan, _ bool) {
			if lan {
				s.ResolveLAN(s.lookupLAN, l.Events.Post)
			}
		})
	})
}
