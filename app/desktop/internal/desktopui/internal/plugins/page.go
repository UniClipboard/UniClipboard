// Package plugins presents installed plugins, the marketplace, and their editors.
package plugins

import (
	"cmp"
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	"github.com/uniclipboard/unic/internal/localdata"
)

// Policy allows plugin edits. Only the opening can prepare and persist them.
type Policy interface {
	form.PluginEditor
	View() *form.Snapshot
}

// Host links this page to the window's existing observer and write queue.
type Host struct {
	Context             context.Context
	Post                func(func())
	Request, Invalidate func(refresh.Set)
	ScheduleWake        func()
	Backends            func() []localdata.SyncBackendInfo
	Channel             func(string) *desktopmodel.SyncChannel
	Channels            func() []desktopmodel.ExternalChannel
	Busy, ShowBusy      func() bool
	Submit              func(func(context.Context) func(), time.Duration) bool
	SaveSettings        func(form.Edit, refresh.Set, string, func())
	SettingsChanged     func()
	ErrorMessage        func(error) string

	Publish, Back, CollapseSidebar func()
	OpenPlugin                     func(string)
	Translate, TagLabel            func(string) string
	Language                       func() string
	Scale                          func() float32
	Toasts                         *desktopkit.ToastStore
}

type Page struct {
	host      Host
	instances *plugins.Session
	market    *marketplace.Session
	policy    Policy

	visible  bool
	revision frame.Revision
	nav      desktopkit.NavState
	state    workspace
	images   map[string]ui.ImageSource
}

func New(instances *plugins.Session, market *marketplace.Session, policy Policy, host Host) *Page {
	return &Page{instances: instances, market: market, policy: policy, host: host,
		nav: desktopkit.NavState{Value: "marketplace"}}
}

func (d *Page) tr(text string) string { return d.host.Translate(text) }
func (d *Page) Publish()              { d.revision.Publish() }

// Open starts a new selection even if the shell is already on Plugins.
func (d *Page) Open(instanceID string) {
	if old := d.state.management; old != nil {
		d.instances.Cancel()
		old.clear()
	}
	d.state = workspace{}
	d.selectView(instanceID, "")
}

// A mounted sidebar retains its own selection signal. Apply every selection
// to that signal, including navigation from a completed install or another page.
func (d *Page) selectView(id, section string) {
	p := &d.state
	p.id, p.view = id, section
	p.form = nil
	p.channelPair = weTypePairing{}
	p.detailTechOpen, p.createInstanceOpen, p.marketDetailOpen = false, false, false
	p.instanceName = ""
	d.nav.SetValue(cmp.Or(id, section, "marketplace"))
	d.host.Toasts.Dismiss(toastIDPluginUnsaved)
}

// Sync applies navigation and service changes once on the serial owner.
func (d *Page) Sync(visible bool, service string) {
	d.visible = visible
	if d.market.Visit(visible, d.state.showingMarketplace(), d.showCatalogue) {
		d.host.ScheduleWake()
	}
	d.syncPluginDetail(service)
}

func (d *Page) RestartPending() bool {
	p := &d.state
	external, ok := d.market.Find(p.id)
	return ok && (external.Restart || p.form != nil && p.form.RestartRequired())
}

func (d *Page) SyncToasts() {
	d.syncPluginInstallToasts()
	d.syncPluginUnsavedToast()
}

func (d *Page) editSettings(edit form.Edit) { d.editSettingsThen(edit, nil) }
func (d *Page) editSettingsThen(edit form.Edit, after func()) {
	d.host.SaveSettings(edit, refresh.Config, "设置已保存", after)
}

// BuiltinName returns the source label. Callers translate for their own view.
func BuiltinName(id string) string {
	entry, _ := builtinPluginByID(id)
	return entry.name
}

const (
	toastIDPluginFeedback      = "plugin-feedback"
	toastIDPluginUnsaved       = "plugin-unsaved"
	toastIDPluginInstallPrefix = "plugin-install:"
	toastIDWeTypePair          = "wetype-pair"
)

var (
	secondary = desktopkit.TextProps{Tone: desktopkit.ToneSecondary}
	footnote  = desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}
)
