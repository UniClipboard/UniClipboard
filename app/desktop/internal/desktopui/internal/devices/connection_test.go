package devices

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestSharedDeviceStatus(t *testing.T) {
	data, err := os.ReadFile("../../../../../ios/Tests/device-status.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Want              string
		Disabled, LanOnly bool
		Paths             []struct {
			State, Connection   string
			Enabled, Lan, Relay bool
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("status fixtures: %v", err)
	}
	labels := map[string]string{"online": "在线", "connecting": "重连中", "offline": "离线", "unknown": "状态未知", "noPath": "无路径", "paused": "已暂停"}
	for index, sample := range cases {
		config := form.Sync{Enabled: !sample.Disabled}
		config.LanDirect.Enabled = true
		config.TransportPolicy.Enabled = sample.LanOnly
		config.TransportPolicy.LanDirect = sample.LanOnly
		page := &Page{host: Host{Translate: func(text string) string { return text }, Loaded: func() bool { return true }, Sync: func() *form.Sync { return &config }}}
		peer := device{id: "remote"}
		for _, path := range sample.Paths {
			instance := string(engineapi.BackendTailcat)
			if path.Lan {
				instance = engineapi.LANInstance
			}
			peer.bindings = append(peer.bindings, deviceBinding{instanceID: instance, state: path.State, syncEnabled: path.Enabled, connection: path.Connection, relayRouteReady: path.Relay})
		}
		for range 2 {
			label, _, online := page.deviceAggregateStatus(peer)
			if labels[sample.Want] == "" || !strings.HasPrefix(label, labels[sample.Want]) || online != (sample.Want == "online") {
				t.Errorf("case %d: got %q online=%t, want %s", index, label, online, sample.Want)
			}
			slices.Reverse(peer.bindings)
		}
	}
}

func BenchmarkDeviceConnection(b *testing.B) {
	page := &Page{host: Host{Translate: func(text string) string { return text }}}
	paths := []deviceBinding{{syncEnabled: true, connection: "disconnected"}, {syncEnabled: true, connection: "connecting"}}
	for b.Loop() {
		page.bindingStatus(paths)
	}
}
