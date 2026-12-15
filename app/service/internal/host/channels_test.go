package host

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/luascripts"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

// chanBackend is a minimal external-channel backend that only receives.
type chanBackend struct{ rcv plugin.Receiver }

func (c *chanBackend) Spec() plugin.Spec {
	return plugin.Spec{ID: "test.wx", Version: "1", APIVersion: 1, Capabilities: []string{plugin.CapSyncBackend},
		TransportKind: plugin.TransportObjectStore, ExternalChannels: true}
}
func (c *chanBackend) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (c *chanBackend) Start(context.Context) error                            { return nil }
func (c *chanBackend) Close(context.Context) error                            { return nil }
func (c *chanBackend) SetReceiver(r plugin.Receiver)                          { c.rcv = r }
func (c *chanBackend) Submit(context.Context, plugin.SyncView, plugin.SyncHost) (bool, error) {
	return false, nil
}

func TestExternalChannelInPeerListAndAutoApply(t *testing.T) {
	cb := &chanBackend{}
	h := newHostWith(t, false, []engine.PluginInstance{{Plugin: cb}})
	waitForClipboardBaseline(t, h)
	ch, err := h.n.e.AddChannel(bg, engineapi.AddChannelRequest{BackendID: "test.wx", RemoteContext: []byte("grp"), ReportedName: "WeType"})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := h.n.Status(bg)
	var found bool
	for _, p := range st.Peers {
		if p.ID == ch.ID {
			found = p.Kind == "external" && p.Enabled && p.AutoApply && !p.RemoteRevocation && p.Name == "WeType" && p.Revision != 0
		}
	}
	if !found {
		t.Fatalf("peers = %+v", st.Peers)
	}
	events, stop := h.n.Subscribe()
	defer stop()

	if err := cb.rcv.Receive(bg, ch.ID, plugin.Received{Transfer: "1", View: "a", Parts: []plugin.ReceivedPart{{MIME: "text/plain", Data: []byte("hi")}}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "auto applied", func() bool { return got(h) == "hi" })

	// Automatic writing off: the item arrives, the clipboard stays.
	p, err := h.n.UpdateChannel(bg, ch.ID, apiUpdate(st, ch.ID, false))
	if err != nil || p.AutoApply {
		t.Fatalf("%+v %v", p, err)
	}
	if err := cb.rcv.Receive(bg, ch.ID, plugin.Received{Transfer: "2", View: "b", Parts: []plugin.ReceivedPart{{MIME: "text/plain", Data: []byte("quiet")}}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "listed", func() bool { r, _ := h.n.e.ListReceived(bg); return len(r) >= 1 })
	if got(h) != "hi" {
		t.Fatalf("clipboard = %q", got(h))
	}
	// pumpEvents forwards channel changes independently of receipt storage.
	eventually(t, "channel event", func() bool {
		select {
		case ev := <-events:
			return ev.Kind == "channel" && ev.Info == ch.ID
		default:
			return false
		}
	})

	if err := h.n.RemoveChannel(bg, ch.ID, p.Revision); err != nil {
		t.Fatal(err)
	}
	st, _ = h.n.Status(bg)
	for _, p := range st.Peers {
		if p.ID == ch.ID {
			t.Fatal("removed channel still listed")
		}
	}
}

func apiUpdate(st api.Status, id string, auto bool) api.ChannelUpdate {
	for _, p := range st.Peers {
		if p.ID == id {
			return api.ChannelUpdate{Revision: p.Revision, AutoApply: &auto}
		}
	}
	panic("no such peer")
}

// Restart the service over the same database, not just the fixture plugin.
func TestDefaultChannelRespectsUserChoiceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	closed := make(map[*Node]bool)
	boot := func() *Node {
		t.Helper()
		cfg, err := config.Open(filepath.Join(dir, "config.toml"), t.Logf)
		if err != nil {
			t.Fatal(err)
		}
		n, err := openDesktop(bg, desktopOptions{
			Dir: dir, Settings: cfg, Board: &fakeBoard{}, Poll: 10 * time.Millisecond,
			Logf: t.Logf, Transport: newLoopback(t),
			Plugins: []engine.PluginInstance{{Plugin: &chanBackend{}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if !closed[n] {
				_ = n.Close(bg)
			}
		})
		n.runningPlugins = map[string]luascripts.Script{"test.wx": {Manifest: luascripts.Manifest{
			DefaultChannel: "default", ExternalChannels: true,
		}}}
		if err := n.Start(bg); err != nil {
			t.Fatal(err)
		}
		return n
	}
	closeNode := func(n *Node) {
		t.Helper()
		if err := n.Close(bg); err != nil {
			t.Fatal(err)
		}
		closed[n] = true
	}
	list := func(n *Node) []api.PeerStatus {
		t.Helper()
		st, err := n.Status(bg)
		if err != nil {
			t.Fatal(err)
		}
		var channels []api.PeerStatus
		for _, peer := range st.Peers {
			if peer.Kind == "external" {
				channels = append(channels, peer)
			}
		}
		return channels
	}

	n := boot()
	channels := list(n)
	if len(channels) != 1 || !channels[0].Enabled || !channels[0].AutoApply {
		t.Fatalf("first start should create one usable default; got %+v", channels)
	}
	initial := channels[0]
	off := false
	if _, err := n.UpdateChannel(bg, initial.ID, api.ChannelUpdate{
		Revision: initial.Revision, Enabled: &off, AutoApply: &off,
	}); err != nil {
		t.Fatal(err)
	}
	closeNode(n)

	n = boot()
	channels = list(n)
	if len(channels) != 1 || channels[0].ID != initial.ID || channels[0].Enabled || channels[0].AutoApply {
		t.Fatalf("restart changed a disabled channel; got %+v", channels)
	}
	if err := n.RemoveChannel(bg, initial.ID, channels[0].Revision); err != nil {
		t.Fatal(err)
	}
	closeNode(n)

	n = boot()
	if channels = list(n); len(channels) != 0 {
		t.Fatalf("restart recreated a removed channel; got %+v", channels)
	}
	n.ensureDefaultChannel(bg, "test.wx", n.runningPlugins["test.wx"])
	if channels = list(n); len(channels) != 0 {
		t.Fatalf("live activation recreated a removed channel; got %+v", channels)
	}
	added, err := n.AddChannel(bg, api.ChannelAdd{BackendID: "test.wx", Name: "default"})
	if err != nil || added.ID == initial.ID || !added.Enabled || !added.AutoApply {
		t.Fatalf("explicit re-add should restore sync with a new channel ID; got %+v, %v", added, err)
	}
	closeNode(n)

	n = boot()
	channels = list(n)
	if len(channels) != 1 || channels[0].ID != added.ID || !channels[0].Enabled || !channels[0].AutoApply {
		t.Fatalf("restart changed explicitly re-added channel; got %+v", channels)
	}
}
