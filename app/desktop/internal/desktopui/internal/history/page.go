// Package history renders the main history workspace and its dialogs.
package history

import (
	"context"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	"github.com/uniclipboard/unic/internal/localdata"
)

// Directory describes send targets. Pairing and administration stay in Devices.
type Directory interface {
	Peers() []desktopmodel.Peer
	Channels() []desktopmodel.ExternalChannel
	Peer(string) (desktopmodel.Peer, bool)
}

// Policy exposes tag edits without admitting or persisting a settings write.
type Policy interface {
	TagColor(string, string) form.Edit
	TagSidebar(string, bool) form.Edit
}

// Writer borrows the opening's sole admission guard and queue. Only the
// current browser's commands can modify its selected records.
type Writer interface {
	ShowBusy() bool
	StartBusy(string)
	StopBusy()
	Enqueue(func(context.Context) func()) bool
	EnqueueWithin(func(context.Context) func(), time.Duration) bool
	MutateOnSuccess(refresh.Set, func(context.Context) error, string, func())
	ToggleFavorites([]string)
	SubmitDeletion(func(context.Context) error, func())
	ErrorMessage(error) string
}

type Host struct {
	Clear                                     func(inventoryFailed func(), done func(deleted, total int, failed bool)) bool
	Writer                                    Writer
	Directory                                 Directory
	Policy                                    Policy
	Delivery                                  delivery.Session
	Post, Publish, CollapseSidebar            func()
	Now                                       func() time.Time
	Blocked                                   func() bool
	OpenDevices, ManageDevices, OpenMigration func()
	Confirm                                   func(desktopkit.AlertDialogProps)
	Edit                                      func(form.Edit, func())
	Message, Notice                           func(string)
	PrepareRestore                            func(string) func(context.Context) error
	Actions                                   func() []localdata.Action
	ChannelName, SyncName, BuiltinName        func(string) string
	SyncImage                                 func(string) ui.ImageSource
}

type Page struct {
	browser                                                   *browse.View
	host                                                      Host
	revision, dialogs                                         frame.Revision
	compact                                                   bool
	list                                                      desktopkit.ListState
	quickLook                                                 bool
	tagEditor                                                 tagEditorState
	tagManager                                                tagManagerState
	actionResult                                              actionResultState
	saveExportFile                                            func(title, defaultName, mime string) (string, error)
	openFile                                                  func(target, value string) error
	drawerSwitchDir                                           int
	narrowSearchOpen, wasNarrow                               bool
	FileImageCopy                                             bool
	dockCopiedImage                                           bool
	dockPickerOpen                                            bool
	lastSendTarget, dockCopiedID                              string
	dockCopiedUntil                                           time.Time
	gridSize                                                  float64
	detailOpen, inspector, tagsOpen, filterOpen, sortMenuOpen bool
}

func New(browser *browse.View, host Host) *Page {
	d := &Page{browser: browser, host: host, gridSize: .4, FileImageCopy: runtime.GOOS == "windows"}
	d.bindList()
	return d
}

func (d *Page) tr(text string) string { return d.browser.Tr(text) }

func (d *Page) Publish()        { d.revision.Publish() }
func (d *Page) PublishDialogs() { d.dialogs.Publish() }

func (d *Page) Dialogs(k desktopkit.Kit) {
	d.tagSheet(k)
	d.actionResultDialog(k)
}

func (d *Page) DismissDialogs() {
	d.quickLook = false
	d.tagsOpen = false
	d.tagEditor = tagEditorState{}
	d.actionResult = actionResultState{}
}

// Inspect follows a trace to the original record and opens the grid inspector.
func (d *Page) Inspect(id string) {
	d.Select(id)
	d.inspector = true
}

func (d *Page) OpenDetails() {
	d.detailOpen, d.inspector = true, true
}

func (d *Page) CloseDetails() {
	d.inspector, d.detailOpen = false, false
}

const toastIDActionRun = "action-run"

var secondary = desktopkit.TextProps{Tone: desktopkit.ToneSecondary}
