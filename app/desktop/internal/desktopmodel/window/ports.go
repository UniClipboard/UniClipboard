// Package window connects one surface to its own application sessions.
// The quick panel receives only browser and queue operations.
package window

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/commands"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/storage"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/update"
	"github.com/uniclipboard/unic/internal/localdata"
)

type Browser struct {
	Context  context.Context
	Events   Events
	History  history.Session
	Details  history.Previews
	Delivery delivery.Session
	Devices  devices.Session
	Settings settings.Session
	Reason   func(error) string
}

type Panel struct {
	Browser
	Queue panel.Queue
}

// Workspace contains features that live only in the main window.
type Workspace struct {
	AppearancePath     func() string
	Cloud              cloud.Session
	Announcements      about.Announcements
	Sponsors           about.Sponsors
	Updates            update.Workspace
	Market             marketplace.Session
	Plugins            plugins.Session
	Storage            storage.Session
	CLI                commands.Session
	External           settings.ExternalSession
	Diagnostics        settings.DiagnosticSession
	ShortcutPermission settings.ShortcutPermission
	Notifications      notifications.PermissionSession
	OpenAudit          func(func(desktopmodel.AuditPage)) audit.Session
}

type Desktop struct {
	Browser
	Workspace
}

// Observer publishes on the serial owner. Wake may run on a worker and
// must schedule, rather than perform, owner work.
type Observer struct {
	Wake func()
	// Recover retires workspace visits. A panel has no workspace.
	Recover      func()
	AuditChanged func(bool)
	Update       func(Metadata)
	AddingPath   func() bool
}

// Metadata accompanies the already applied config and peer projections.
// Full service status, private config and plugin credentials stay in the app.
type Metadata struct {
	StatusUnavailable bool
	Fields            refresh.Set
	Actions           []localdata.Action
	Backends          []localdata.SyncBackendInfo
	Tags              []string
	Joined            string
	PreviousLanguage  string
	Candidates        []desktopmodel.DeviceCandidate
}

type Events interface {
	Start(Observer)
	Close()
	Enqueue(func(context.Context) func(), time.Duration) bool
	Post(func())
	TryPost(func())
	Changed(refresh.Set)
	Drain()
	Refresh()
	Request(refresh.Set)
	Invalidate(refresh.Set)
	Deadline() time.Time
}
