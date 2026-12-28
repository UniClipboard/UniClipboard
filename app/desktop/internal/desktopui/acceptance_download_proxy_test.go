package desktopui

import (
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Guard against a missing default, accepting embedded credentials, lost edits,
// unrelated setting changes, layout movement and failure to clear the endpoint.
func scenarioDownloadProxy(t *testing.T) {
	ctx, client, _, wait := settingsService(t)
	initial, err := client.Config(ctx)
	if err != nil || initial.Config.Desktop.DownloadProxy != "auto" {
		t.Fatal("missing automatic download route")
	}
	const endpoint = "socks5://127.0.0.1:1080"
	for _, step := range []struct{ name, previous, raw, want string }{
		{"manual", "", endpoint, endpoint}, {"automatic", endpoint, "", "auto"},
	} {
		screen := fixtureDesktop(ctx, client)
		d := screen.d
		d.openSettingsSection("general")
		view := ui.NewTesterWith(func() { d.view() }, 1100, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		field := func() ui.AccessInfo {
			node, ok := view.AccessByRole(ui.RoleTextField, "下载代理")
			if !ok || node.Offscreen || node.Bounds.W <= 0 {
				t.Fatal("download proxy field is unavailable")
			}
			return node
		}
		wait("general settings", func() bool { view.Frame(); return d.live.Browse.Loaded && !d.live.Browse.Loading })
		view.Frame()
		before := field()
		if before.Value != step.previous {
			t.Fatal("unexpected saved value")
		}
		edit := func(v string) {
			b := field().Bounds
			view.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			view.Key(ui.Cmd, ui.KeyA)
			if v == "" {
				view.Key(0, ui.KeyBackspace)
			} else {
				view.Type(v)
			}
			view.Frame()
			if err := view.Click("保存"); err != nil {
				t.Fatal(err)
			}
			view.Frame()
		}
		if step.raw != "" {
			edit("http://user@example.invalid:8080")
			if d.live.Busy || fixtureSession(d.live).Settings.Current().Revision != initial.Revision || field().Bounds != before.Bounds {
				t.Fatal("invalid endpoint changed settings or geometry")
			}
		}
		edit(step.raw)
		wait("proxy saved", func() bool {
			view.Frame()
			return !d.live.Busy && fixtureSession(d.live).Settings.Current().Config.Desktop.DownloadProxy == step.want
		})
		view.Advance(250 * time.Millisecond)
		view.Frame()
		cur, err := client.Config(ctx)
		if err != nil || cur.Config.Desktop.DownloadProxy != step.want || !reflect.DeepEqual(cur.Config.Sync, initial.Config.Sync) || cur.Config.Plugins.MirrorURL != initial.Config.Plugins.MirrorURL || field().Bounds != before.Bounds {
			t.Fatal("save affected other settings or field position")
		}
		t.Run(step.name, func(t *testing.T) { e2eproof.Capture(t, view) })
		screen.Close()
	}
}
