// Package settings renders preferences and About for one Desktop opening.
package settings

import (
	"context"
	"iter"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/reports"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/commands"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/notifications"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/storage"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/update"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/reportui"
)

// Policy creates edits against the borrowed settings projection. It has
// no method for preparing or committing a write.
type Policy interface {
	form.PreferencesEditor
	View() *form.Snapshot
	Backup() form.Backup
}

// Native holds the optional host actions installed after window creation.
type Native struct {
	Reports                              *reports.Client
	PreviewCopy                          func(context.Context, desktopmodel.FeedbackSample) error
	CaretPosition                        bool
	LoginStatus                          func() (bool, string)
	RetryLogin, OpenMigration, OpenPanel func()
	OpenDrop                             func()
	Conflicts                            func() []desktopmodel.ShortcutConflict
	RetryShortcuts                       func()
	LookupLAN                            func() string
	ExportBackup                         func(context.Context, []byte) (string, error)
	ReadBackup                           func(context.Context) ([]byte, error)
}

// Host connects one Settings page to the owner thread and its shared writer.
type Host struct {
	Native                                  *Native
	Context                                 context.Context
	Post                                    func(func())
	Enqueue                                 func(func(context.Context) func()) bool
	EnqueueWithin                           storage.Queue
	Active, Mounted, Loaded, Busy, ShowBusy func() bool
	ScheduleWake, Publish, CollapseSidebar  func()
	ReadDialogs                             func() uint64
	Edit                                    func(form.Edit, func())
	Confirm                                 func(desktopkit.AlertDialogProps)
	DismissConfirmation                     func()
	ClearHistory                            func(func())
	ErrorMessage, Reason                    func(error) string
	ReportConflict                          func(string)
	Peers                                   func() []desktopmodel.Peer
	Tags                                    func() iter.Seq2[string, desktopkit.TagColor]
	TagLabel, Translate                     func(string) string
	Language, UpdateChannel                 func() string
	Version                                 func() (string, string)
	Toasts                                  *desktopkit.ToastStore
	OpenExternal                            func(string) error
	Copy                                    func(string) bool
	CopyPreview                             func(string, string)
	FramePending                            func(bool) bool
	CanStop, Stopping, ClipboardUnavailable func() bool
	Stop                                    func()
}

// Sessions borrows only the application features shown on this page.
type Sessions struct {
	Policy        Policy
	Cloud         *cloud.Session
	Sponsors      *about.Sponsors
	Updates       *update.Workspace
	CLI           commands.Session
	Storage       storage.Session
	Permission    form.ShortcutPermission
	Notifications notifications.PermissionSession
	Diagnostics   form.DiagnosticSession
	External      form.ExternalSession
}

type Page struct {
	reports  reportui.Panel
	host     Host
	sessions Sessions

	revision                 frame.Revision
	nav                      desktopkit.NavState
	settingsBinding          uint64
	deviceName, observedName string
	wayland                  waylandShortcutUIState
	shortcutEditor           shortcutEditor
	layoutMode               string
	cliFallbackCopied        bool
	about                    aboutState
	backup                   backupSettingsState
	relay                    relaySettingsState
	extAPI                   externalAPISettingsState
	stackPreview             *stackModePreviewPair
	feedbackKind             string
}

func New(s Sessions, host Host) *Page {
	return &Page{host: host, sessions: s, nav: desktopkit.NavState{Value: "general"}}
}

func (d *Page) tr(text string) string       { return d.host.Translate(text) }
func (d *Page) Publish()                    { d.revision.Publish() }
func (d *Page) editSettings(edit form.Edit) { d.host.Edit(edit, nil) }

func (d *Page) ObserveName(name string) {
	if d.deviceName == "" || d.deviceName == d.observedName {
		d.deviceName = name
	}
	d.observedName = name
}

func (d *Page) Dialogs(k desktopkit.Kit) {
	d.waylandShortcutSheet(k)
	d.backupImportDialog(k)
	d.reports.Mount(k, d.tr, d.host.Copy)
}

func (d *Page) ConfigureCLI(read, install, remove commands.Action) {
	d.sessions.CLI.Configure(read, install, remove)
	d.cliFallbackCopied = false
	d.Rebind("general")
}

var (
	secondary = desktopkit.TextProps{Tone: desktopkit.ToneSecondary}
	footnote  = desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}
)
