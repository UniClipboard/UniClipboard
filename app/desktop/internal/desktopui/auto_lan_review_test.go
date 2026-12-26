package desktopui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestAutomaticLANReviewFromHistory(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Status.Pending = data.Status.Pending[:1]
	p := &data.Status.Pending[0]
	p.Trusted = true
	p.LANRequestID = "automatic-review"
	p.LANRequestAutomatic = true
	p.LANRequestRestore = true
	p.LANRequestExpiresMS = time.Now().Add(2 * time.Minute).UnixMilli()
	p.Paths[0].InstanceID = engineapi.LANInstance
	peer := &data.Status.Peers[0]
	peer.Bindings = append(peer.Bindings[:1:1], p.Paths[0])
	p.Paths = peer.Bindings
	screen := openFixtureDesktop(t, "history", data)
	tt := ui.NewTesterWith(screen.View, 1100, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()
	if !tt.HasText(p.Name+" 请求新增同步路径") || !tt.HasText("前往核对") {
		t.Fatal("missing guidance for a trusted device")
	}
	if err := tt.Click("前往核对"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("恢复局域网直连") || !tt.HasText("允许局域网直连") || !tt.HasText("拒绝") {
		t.Fatal("guidance did not lead to a LAN-only approval")
	}
	if tt.HasText("前往核对") {
		t.Fatal("guidance remained over device details")
	}
}

func TestRestoreLANAction(t *testing.T) {
	source := deviceBinding{instanceID: string(engineapi.BackendTailcat), state: "authorized", syncEnabled: true}
	v := device{revision: 7, bindings: []deviceBinding{source}}
	a := v.lanRestoreAction()
	if a.LANAction != "" {
		t.Fatal("unexpected restore action")
	}
	v.bindings = append(v.bindings, deviceBinding{instanceID: engineapi.LANInstance, state: "authorized", syncEnabled: true})
	if v.lanRestoreAction().LANAction != "" {
		t.Fatal("already authorized")
	}
	v.lanRearmID = "old"
	a = v.lanRestoreAction()
	if a.LANAction != "rearm" || a.LANRequestID != "old" || !a.Valid() {
		t.Fatal("missing rearm action")
	}
	v.bindings[0].syncEnabled = false
	if v.lanRestoreAction().LANAction != "" {
		t.Fatal("paused source")
	}
}

func TestRestoreLANControls(t *testing.T) {
	for _, retained := range []bool{false, true} {
		data := fixtures.Desktop("light")
		data.Status.Pending = nil
		p := &data.Status.Peers[0]
		p.Bindings = []engineapi.DeviceBinding{{ID: "source", InstanceID: string(engineapi.BackendTailcat), State: engineapi.BindingAuthorized, SyncEnabled: true, Revision: 1}}
		label := "恢复局域网直连"
		if retained {
			p.LANRearmID = "rearm"
			p.Bindings = append(p.Bindings, engineapi.DeviceBinding{ID: "lan", InstanceID: engineapi.LANInstance, State: engineapi.BindingAuthorized, SyncEnabled: true, Revision: 2})
			label = "重新允许接收恢复请求"
		}
		screen := openFixtureDesktop(t, "devices", data)
		screen.d.deviceList.Value = p.ID
		screen.d.publishView()
		tt := ui.NewTesterWith(screen.View, 980, 680, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()
		tt.Frame()
		if tt.HasText(label) != retained {
			t.Fatalf("missing %s", label)
		}
	}
}
