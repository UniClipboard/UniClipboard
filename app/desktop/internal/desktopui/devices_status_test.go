package desktopui

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestDeviceMapReconnectShortcut(t *testing.T) {
	checkReconnect(t, true)
}

func TestDeviceReconnectImmediate(t *testing.T) {
	checkReconnect(t, false)
}

func checkReconnect(t *testing.T, card bool) {
	t.Helper()
	data := fixtures.Desktop("light")
	server := demoapi.New(data, "")
	target := data.Status.Peers[0]
	var calls atomic.Int32
	write, status := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/peers/"+target.ID+"/reconnect":
			calls.Add(1)
			select {
			case <-r.Context().Done():
				return
			case <-write:
			}
			updated := target
			updated.Revision++
			updated.Connected = false
			_ = json.NewEncoder(w).Encode(updated)
			return
		case r.URL.Path == "/v1/status" && calls.Load() != 0:
			select {
			case <-r.Context().Done():
				return
			case <-status:
			}
		}
		server.ServeHTTP(w, r)
	})
	desktop := fixtureDesktop(t.Context(), api.NewClientWithHandler(handler))
	defer desktop.Close()
	defer close(status)
	defer func() {
		select {
		case <-write:
		default:
			close(write)
		}
	}()
	d := desktop.d
	tt := mapTestView(t, d, 760, 600)
	proof.WaitView(t, tt, func() bool { return d.live.Browse.Loaded && !d.live.Browse.Loading })
	label := "重连"
	if card {
		label += " · " + target.Name
		mapTestShot(t, tt, "reconnect")
		if _, ok := tt.AccessByRole(ui.RoleButton, "重连 · MacBook Pro"); ok {
			t.Fatal("local device exposes reconnect")
		}
		hoverMapNode(t, tt, d, target.Name)
	} else {
		d.peers.Select(target.ID)
		tt.Frame()
	}
	before, ok := d.live.Devices.Peer(target.ID)
	if !ok || !before.Connected {
		t.Fatal("missing connected peer")
	}
	refresh, ok := tt.AccessByRole(ui.RoleButton, "刷新状态")
	if !ok {
		t.Fatal("missing refresh control")
	}
	baseline := designspec.CloneRGBA(tt.Image())
	action, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatal("missing reconnect control")
	}
	checkFrame := func() {
		t.Helper()
		tt.Frame()
		button, found := tt.AccessByRole(ui.RoleButton, label)
		if !found || button.Disabled || button.Bounds != action.Bounds {
			t.Fatal("reconnect control moved or flashed disabled")
		}
		other, found := tt.AccessByRole(ui.RoleButton, "刷新状态")
		if !found || other.Disabled || other.Bounds != refresh.Bounds || !regionPixelsEqual(baseline, tt.Image(), refresh.Bounds) {
			t.Fatal("unrelated refresh control changed")
		}
	}
	for range 2 {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		// Pin the fast window even on a slow race-instrumented renderer.
		d.live.BusySince = time.Now().Add(5 * time.Second)
		checkFrame()
		if !d.live.Busy {
			t.Fatal("reconnect not in flight")
		}
	}
	close(write)
	for deadline := time.Now().Add(4 * time.Second); d.live.Busy && time.Now().Before(deadline); {
		checkFrame()
		time.Sleep(time.Millisecond)
	}
	after, ok := d.live.Devices.Peer(target.ID)
	if !ok || d.live.Busy || calls.Load() != 1 || after.Revision != before.Revision+1 || after.Connected {
		t.Fatal("expected one reconnect and immediate publication before status refresh")
	}
	if card && tt.HasText("核对指纹") {
		t.Fatal("reconnect opened device settings")
	}
}

// The Tailcat detail may retain the retired plugin limit, show the wrong cap,
// or send the user to a settings page without the current control.
func TestTrustedDeviceShowsConnectionAndCrossNetworkLimit(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	d.peers.Select("linux")
	tt := ui.NewTester(func() { d.view() }, 1120, 760)
	tt.Frame()
	if !tt.HasText("中继 · 42 ms · 检测于 刚刚") {
		t.Fatalf("trusted hero is missing the connection path, latency or check time: %v", tt.Texts())
	}
	if err := tt.Click("展开或收起同步策略 跨网络同步"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("跨网文件同步上限 · 100 MiB") {
		t.Fatal("expanded Tailcat path did not show the cross-network file limit")
	}
	if err := tt.Click("前往同步"); err != nil {
		t.Fatal(err)
	}
	if d.page != "settings" || d.settings.Section() != "sync" {
		t.Fatalf("file limit settings opened %s / %s", d.page, d.settings.Section())
	}
}
