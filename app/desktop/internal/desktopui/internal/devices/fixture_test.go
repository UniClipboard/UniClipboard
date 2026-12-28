package devices

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// These existing raster and invitation checks mount only Devices. A real
// application session owns request generations and runs the invitation jobs.
// The parent package exercises full window routes, writes and cancellation.
type deviceSurface struct {
	*Page
	app                  *window.Desktop
	dark, busy, showBusy bool
	invitationErr        error
	language             string
}

func newDeviceSurface(t *testing.T, theme string, client *api.Client) *deviceSurface {
	data := fixtures.Desktop(theme)
	if client == nil {
		client = api.NewClientWithHandler(demoapi.New(data, ""))
	}
	app := window.NewDesktop(t.Context(), client)
	t.Cleanup(app.Close)
	v := &deviceSurface{app: app, dark: theme == "dark", language: "zh-CN"}
	cfg := settings.New(config.State{Config: data.Config}).View()
	session := app.Devices.Bind(client)
	app.Devices.Accept(data.Status, false)
	session.Pairing.UpdateChannels(cfg, data.Backends, nil)
	v.Page = New(&session, Host{
		Translate: func(s string) string { return i18n.Translate(v.language, s) },
		Language:  func() string { return v.language },
		ChannelName: func(id string) string {
			if id == string(engineapi.BackendTailcat) {
				return v.tr("跨网络同步")
			}
			return id
		},
		Sync:   func() *form.Sync { return &cfg.Config.Sync },
		Loaded: func() bool { return true }, Active: func() bool { return true },
		Busy: func() bool { return v.busy }, ShowBusy: func() bool { return v.showBusy },
		Publish: v.publish, Wake: func() { v.UpdateInvitation() },
		StartNearby: func() {}, CollapseSidebar: func() {},
		PluginImage: func(string) ui.ImageSource { return nil },
		Enqueue:     func(job func(context.Context) func()) bool { return app.Enqueue(job, 5*time.Second) },
		Invite: func(w devmodel.Write, _ string, _ func(error)) bool {
			run := session.Begin(w)
			if run == nil || v.busy {
				t.Fatal("invitation was not admitted")
			}
			v.busy = true
			return app.Enqueue(func(ctx context.Context) func() {
				finish := run(ctx)
				return func() {
					v.busy = false
					v.invitationErr = finish()
					v.publish()
				}
			}, 5*time.Second)
		},
	})
	v.Observe("")
	go app.Work()
	return v
}

func (v *deviceSurface) publish() {
	v.Publish()
	v.PublishSheet()
}

func (v *deviceSurface) view() {
	k := desktopkit.For(v.dark)
	k.ScaledUiRoot(1, func() {
		ws := v.Workspace(k, frame.Layout{Scale: 1, SidebarHidden: func() bool { return false }})
		k.SplitView(ws.Props, ws.Body).Key("workspace-shell")
		if ws.Overlay != nil {
			ws.Overlay()
		}
		v.Sheet(k)
	})
}

func (v *deviceSurface) settle(t *testing.T, tt *ui.Tester, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		select {
		case apply := <-v.app.Results:
			apply()
		default:
		}
		tt.Frame()
		if !v.busy && ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("device view failed to settle")
}
