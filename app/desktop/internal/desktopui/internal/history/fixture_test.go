package history

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// The page borrows the same per-opening application ports as the real
// window. Private checks do not start the metadata observer or mount peers.
type historySurface struct {
	*Page
	live    *opening.Binding
	app     *win.Desktop
	actions []api.Action
	dark    bool
}

func historyFixture(t *testing.T, client *api.Client) *historySurface {
	t.Helper()
	app := win.NewDesktop(t.Context(), client)
	t.Cleanup(app.Close)
	live := opening.New(app.Bind().Browser)
	live.Browse.Layout, live.Browse.Language = "list", "zh-CN"
	d := &historySurface{live: live, app: app}
	d.Page = New(live.Browse, Host{
		Writer: live, Directory: live.Devices, Policy: live.Settings, Delivery: live.Delivery,
		Now: live.Owner.Now, Post: live.Owner.Post, Publish: d.publish,
		Message: func(s string) { live.Message = s }, Notice: func(s string) { live.Notice = s },
		PrepareRestore:  func(id string) func(context.Context) error { return live.Browse.History.PrepareRestore(id, nil, nil) },
		Actions:         func() []api.Action { return d.actions },
		Blocked:         func() bool { return false },
		BuiltinName:     func(string) string { return "" },
		SyncName:        func(string) string { return "" },
		SyncImage:       func(string) ui.ImageSource { return nil },
		ChannelName:     func(id string) string { return id },
		CollapseSidebar: func() {},
	})
	return d
}

func (d *historySurface) publish() {
	d.Publish()
	d.PublishDialogs()
}

func (d *historySurface) view() {
	k := desktopkit.For(d.dark)
	k.ScaledUiRoot(1, func() {
		ws := d.Workspace(k, frame.Layout{Scale: 1, SidebarHidden: func() bool { return false }})
		k.SplitView(ws.Props, ws.Body).Key("workspace-shell")
		if ws.Overlay != nil {
			ws.Overlay()
		}
		d.Dialogs(k)
	})
}
