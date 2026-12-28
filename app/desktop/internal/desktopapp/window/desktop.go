package window

import (
	"context"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/commands"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/storage"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/update"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	auditmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/audit"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Desktop also owns workspace visits. A panel does not allocate these features.
type Desktop struct {
	*Session
	Cloud         cloud.Session
	Announcements about.Announcements
	Sponsors      about.Sponsors
	Updates       update.Workspace
	Market        marketplace.Session
	Plugins       plugins.Session
}

func NewDesktop(parent context.Context, client *api.Client) *Desktop {
	s := newSession(parent, client, false)
	d := &Desktop{Session: s, Announcements: about.NewAnnouncements(), Market: marketplace.New(s.ctx, client, s.Post, s.Settings)}
	s.market = &d.Market
	return d
}

func (d *Desktop) Bind() port.Desktop {
	d.Cloud.Current = d.Settings.Current
	d.Plugins.Client, d.Plugins.Devices = d.Client, &d.Devices
	features := port.Workspace{
		AppearancePath: func() string {
			if path := d.Settings.Current().Path; filepath.IsAbs(path) {
				return filepath.Join(filepath.Dir(path), "desktop-device-appearance.json")
			}
			return ""
		},
		Cloud: d.Cloud.Bind(), Announcements: &d.Announcements, Sponsors: d.Sponsors.Bind(), Updates: d.Updates.Bind(),
		Market: d.Market.Bind(), Plugins: d.Plugins.Bind(),
		Storage:            (&storage.Session{Client: d.Client, Preferences: d.Settings}).Bind(),
		CLI:                (&commands.Session{}).Bind(),
		External:           (&settings.ExternalSession{Client: d.Client}).Bind(),
		Diagnostics:        (&settings.DiagnosticSession{Client: d.Client}).Bind(),
		ShortcutPermission: settings.NewShortcutPermission(d.ctx, d.Post),
		Notifications:      (&notifications.PermissionSession{}).Bind(),
		OpenAudit: func(publish func(desktopmodel.AuditPage)) auditmodel.Session {
			return audit.New(d.ctx, d.Client, func(job func(context.Context) func()) bool { return d.Enqueue(job, 15*time.Second) }, d.Post, publish)
		},
	}
	return port.Desktop{Browser: d.browser(), Workspace: features}
}
