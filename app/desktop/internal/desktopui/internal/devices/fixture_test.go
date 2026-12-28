package devices

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/devices"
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

// Mount Devices on a real application session. These tests can hold a write
// in flight and inspect its result before a background refresh. Full window
// routes and the shared mutation queue are exercised in the parent package.
type deviceSurface struct {
	*Page
	app                  *window.Desktop
	dark, busy, showBusy bool
	invitationErr        error
	language             string
	width                int
	writes               int
}

func newDeviceSurface(t *testing.T, theme string, client *api.Client) *deviceSurface {
	t.Helper()
	data := fixtures.Desktop(theme)
	if client != nil {
		// Invitation tests supply a focused transport without a status route.
		return mountDeviceSurface(t, data, client)
	}
	return deviceSurfaceWithData(t, data, nil)
}

func deviceSurfaceWithData(t *testing.T, data fixtures.Data, client *api.Client) *deviceSurface {
	t.Helper()
	if client == nil {
		client = api.NewClientWithHandler(demoapi.New(data, ""))
	}
	// The demo service owns its seed. Read a fresh snapshot like the window
	// does so optimistic edits and PATCH requests never share binding slices.
	status, err := client.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data.Status = status
	v := mountDeviceSurface(t, data, client)
	candidates, err := devices.ReadCandidates(t.Context(), client)
	if err != nil {
		t.Fatal(err)
	}
	v.Candidates(candidates)
	return v
}

func mountDeviceSurface(t *testing.T, data fixtures.Data, client *api.Client) *deviceSurface {
	t.Helper()
	app := window.NewDesktop(t.Context(), client)
	t.Cleanup(app.Close)
	v := &deviceSurface{app: app, dark: data.Config.Desktop.ColorMode == "dark", language: data.Config.Desktop.Language}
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
			if id == engineapi.LANInstance {
				return v.tr("局域网直连")
			}
			return id
		},
		Sync:   func() *form.Sync { return &cfg.Config.Sync },
		Loaded: func() bool { return true }, Active: func() bool { return true },
		Busy: func() bool { return v.busy }, ShowBusy: func() bool { return v.showBusy },
		Publish: v.publish, Wake: func() { v.UpdateInvitation() },
		StartNearby: func() {}, CollapseSidebar: func() {},
		PluginImage:    func(string) ui.ImageSource { return nil },
		PluginName:     func(id string) (string, bool) { return "Demo Channel Bridge", id == "wx.bridge" },
		AppearancePath: func() string { return "" }, Confirming: func() bool { return false },
		ResetKeys: func() {}, ShowSuccess: func(string, string) {},
		ShowError: func(msg string) { t.Errorf("unexpected device error: %s", msg) },
		Enqueue:   func(job func(context.Context) func()) bool { return app.Enqueue(job, 5*time.Second) },
		Write:     v.write,
		Invite: func(w devmodel.Write, notice string, _ func(error)) bool {
			if !v.write(w, notice, func(err error) { v.invitationErr = err }) {
				t.Fatal("invitation was not admitted")
			}
			return true
		},
	})
	v.Observe("")
	go app.Work()
	return v
}

func (v *deviceSurface) write(w devmodel.Write, _ string, update func(error)) bool {
	run := v.actions.Begin(w)
	if run == nil {
		return false
	}
	if v.busy {
		w.Cancel()
		return false
	}
	v.writes++
	v.busy = true
	return v.app.Enqueue(func(ctx context.Context) func() {
		finish := run(ctx)
		return func() {
			err := finish()
			if update != nil {
				update(err)
			}
			v.busy = false
			v.publish()
		}
	}, 5*time.Second)
}

func (v *deviceSurface) publish() {
	v.Publish()
	v.PublishSheet()
}

func (v *deviceSurface) view() {
	k := desktopkit.For(v.dark)
	k.ScaledUiRoot(1, func() {
		compact := v.width > 0 && v.width < desktopkit.SidebarOverlayWidth
		hidden := func() bool { return compact }
		ws := v.Workspace(k, frame.Layout{Scale: 1, Compact: compact, UltraNarrow: v.width > 0 && v.width < desktopkit.UltraNarrowWidth, SidebarHidden: hidden})
		ws.Props.SidebarHidden, ws.Props.SidebarOverlay = hidden, compact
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
		if !v.busy && (ready == nil || ready()) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("device view failed to settle")
}
