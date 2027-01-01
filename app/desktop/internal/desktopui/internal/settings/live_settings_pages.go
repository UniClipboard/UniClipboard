package settings

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

// Bind page lifetimes once at the window root. Rebuilding a settings row or
// changing the theme must not renew a subscription or repeat a host action.
func (d *Page) BindVisits(visible func() bool) {
	c := ui.Current()
	revision := d.revision.Signal()
	type binding struct {
		page       string
		generation uint64
	}
	ui.Watch(func() binding {
		if !visible() {
			return binding{}
		}
		revision.Get()
		if !d.host.Loaded() {
			return binding{}
		}
		page := d.nav.Value
		return binding{page, d.settingsBinding}
	}, func(active, _ binding) {
		switch active.page {
		case "general":
			d.refreshCLIInstall(c.Now(), false)
			ui.OnCleanup(d.sessions.CLI.Hide)
		case "storage":
			if !d.sessions.Storage.Requested {
				d.RefreshStorageUsage()
			}
			ui.OnCleanup(d.sessions.Storage.Leave)
		case "external-api":
			d.watchExternalAPI()
		case "shortcuts":
			d.UpdateWaylandExport()
		case "quickPanel":
			d.Advance()
			d.host.ScheduleWake()
		case "notifications":
			d.sessions.Notifications.Show(d.host.Context, d.host.Post, c.Now(), c.After, func() {
				d.host.Toasts.Warning(d.tr("通知权限状态读取失败，请重试。"), desktopkit.ToastOptions{ID: "notif-perm"})
			})
			ui.OnCleanup(d.sessions.Notifications.Hide)
		case "diagnostics":
			d.checkDiagnostics()
			d.host.ScheduleWake()
			ui.OnCleanup(d.sessions.Diagnostics.Hide)
			ui.OnCleanup(d.reports.Hide)
		}
	})
}

// Rebinding the host invalidates outstanding work even when the route did
// not change. Keep other pages independent of the replaced action.
func (d *Page) Rebind(page string) {
	if d.host.Mounted() && d.nav.Value == page {
		d.settingsBinding++
		d.host.Publish()
	}
}

func (d *Page) Recover() {
	d.sessions.Diagnostics.Recover()
	d.hideExternalAPI()
	d.sessions.Storage.Recover()
	if d.host.Active() && (d.nav.Value == "external-api" || d.nav.Value == "storage") {
		d.settingsBinding++
	}
}

func (d *Page) checkDiagnostics() {
	if d.sessions.Diagnostics.Due(time.Now()) {
		d.RefreshDiagnosticsAt(time.Time{})
	}
}

func (d *Page) watchExternalAPI() {
	s := &d.sessions.External
	revision := d.revision.Signal()
	ui.Watch(func() bool {
		revision.Get()
		return d.sessions.Policy.View().Config.ExternalAPI.Enabled
	}, func(enabled, _ bool) {
		if !enabled {
			return
		}
		s.Show(d.host.Context, d.host.Enqueue)
		ui.OnCleanup(d.hideExternalAPI)
		ui.Watch(func() bool {
			revision.Get()
			host, _ := form.SplitExternalListen(d.sessions.Policy.View().Config.ExternalAPI.Listen)
			return host == "0.0.0.0"
		}, func(lan, _ bool) {
			if lan {
				s.ResolveLAN(d.host.Native.LookupLAN, d.host.Post)
			}
		})
	})
}

// Advance is called only for a visible, loaded workspace. A row redraw
// cannot poll permissions or start a new diagnostics request.
func (d *Page) Advance() {
	switch d.nav.Value {
	case "quickPanel":
		s := d.sessions.Permission
		if !s.Loading && (!s.Loaded || !s.NextRead.IsZero() && !time.Now().Before(s.NextRead)) {
			d.RefreshPermission()
		}
	case "diagnostics":
		d.checkDiagnostics()
	}
}

func (d *Page) Deadline() time.Time {
	switch d.nav.Value {
	case "diagnostics":
		return d.sessions.Diagnostics.Deadline(time.Now())
	case "quickPanel":
		if !d.sessions.Permission.Loading {
			return d.sessions.Permission.NextRead
		}
	}
	return time.Time{}
}

func (d *Page) Close() {
	d.reports.Hide()
	d.hideExternalAPI()
	d.sessions.Notifications.Hide()
}
