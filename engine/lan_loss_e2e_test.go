package engine

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
)

// Either engine can dial. Hold the dialer's writes during the healthy
// control so a loopback pong cannot beat LAN by scheduler luck.
type gatedPeerNet struct {
	*deviceInfoTestTransport
	hold    *atomic.Bool
	release <-chan struct{}
}

func (n gatedPeerNet) Dial(ctx context.Context, addr string) (net.Conn, error) {
	c, err := n.deviceInfoTestTransport.Dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	return gatedPeerConn{c, n}, nil
}

type gatedPeerConn struct {
	net.Conn
	gate gatedPeerNet
}

func (c gatedPeerConn) Write(p []byte) (int, error) {
	if c.gate.hold.Load() {
		<-c.gate.release
	}
	return c.Conn.Write(p)
}

// Simulate a silent path loss without sending a TCP close to the sender.
type silentLANConn struct {
	net.Conn
	silent *atomic.Bool
}

func (c silentLANConn) Write(p []byte) (int, error) {
	if c.silent.Load() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

// lossLab uses the same approved LAN socket, authenticated peer sessions
// and HTTP relay for the healthy control and the single targeted send.
type lossLab struct {
	hold     atomic.Bool
	resume   func()
	networks [2]*deviceInfoTestTransport
	creates  atomic.Int32
	first    chan time.Time
}

func (l *lossLab) start(t *testing.T, withRelay bool) (a, b node) {
	t.Helper()
	release := make(chan struct{})
	l.resume = sync.OnceFunc(func() { l.hold.Store(false); close(release) })
	t.Cleanup(l.resume)
	var url string
	if withRelay {
		l.first = make(chan time.Time, 1)
		relay := relayserver.New(relayserver.Config{MaxTransferBytes: 10 << 20})
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers") && l.creates.Add(1) == 1 {
				l.first <- time.Now()
			}
			relay.ServeHTTP(w, r)
		}))
		t.Cleanup(func() { relay.Close(); ts.Close() })
		url = ts.URL
	}
	for i, target := range []*node{&a, &b} {
		l.networks[i] = newDeviceInfoTestTransport(t)
		*target = newContentNode(t, func(o *Options) {
			if withRelay {
				o.Settings = DefaultSettings()
				o.Settings.Sync.Relay = api.RelaySyncSettings{Enabled: true, URL: url, MaxBytes: 10 << 20}
			}
			tr := gatedPeerNet{l.networks[i], &l.hold, release}
			o.Plugins = []api.PluginInstance{{Builtin: true, Plugin: tailcat.NewOn(tr)}}
		})
		start(t, *target)
	}
	return
}

func (l *lossLab) exercise(ctx context.Context, t *testing.T, a, b node, mode string, silent *atomic.Bool) {
	t.Helper()
	peer := selfID(b.e)
	lanUp := func() bool { return a.e.deliv.Nearby.Connected(string(peer)) }
	eventually(t, "LAN primary", lanUp)
	if l.first != nil {
		eventually(t, "authenticated Relay route", func() bool {
			ds, err := a.e.ListDevices(ctx)
			if err != nil || len(ds) != 1 {
				return false
			}
			for _, binding := range ds[0].Bindings {
				if binding.RelayRouteReady {
					return true
				}
			}
			return false
		})
	}
	l.hold.Store(true)
	healthy := sendText(t, a, b, "healthy LAN")
	if len(healthy.Targets) != 1 || healthy.Targets[0].TransportRoute != api.RouteLANDirect || healthy.Outcome != api.OutcomeSuccess || l.creates.Load() != 0 {
		t.Fatal("healthy LAN did not deliver exclusively")
	}
	waitReceived(t, b.e, 1)
	if mode != "relay-stalled" {
		l.resume()
	}
	switch mode {
	case "relay-offline":
		for _, tr := range l.networks {
			tr.SetBlocked(true)
		}
		eventually(t, "P2P unavailable on both peers", func() bool { return !linked(a, b) && !linked(b, a) })
	case "relay-only":
		updateSettings(t, a.e, func(s *Settings) { s.Sync.TransportPolicy = api.TransportPolicy{Enabled: true, Cloud: true} })
	default:
		if !connected(a, b) {
			t.Fatal("missing live P2P session before loss")
		}
	}
	if mode != "relay-only" && !lanUp() {
		t.Fatal("LAN already disconnected before silent loss")
	}
	silent.Store(true)
	const body = "first send after loss"
	h := importText(t, a.e, body)
	defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
	if mode == "relay-stalled" {
		// Keep P2P live but slower than the entire LAN budget. A late
		// response must not cause a second delivery after Relay takes over.
		resume := time.AfterFunc(800*time.Millisecond, l.resume)
		defer resume.Stop()
	}
	begin := time.Now()
	r, err := a.e.CommitContent(ctx, api.CommitRequest{RequestID: "silent-send", LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{peer}})
	requireDisposition(t, r, err, api.SyncQueued)
	evidence := map[string]any{"first_route": api.RouteLANDirect}
	defer func() {
		evidence["creates"] = l.creates.Load()
		evidence["received"] = len(received(b.e))
		evidence["passed"] = !t.Failed()
		writeReceiveE2EReceipt(t, "lan-"+mode+".json", evidence)
	}()
	op := waitSend(t, a.e, r.OperationID)
	elapsed := time.Since(begin)
	l.resume()
	var first time.Duration
	select {
	case at := <-l.first:
		first = at.Sub(begin)
	default:
	}
	if op.HistoryID != r.HistoryID || len(op.Targets) != 1 || op.Targets[0].TargetID != string(peer) {
		t.Fatal("fallback changed the target or history")
	}
	dst := op.Targets[0]
	evidence["next_route"], evidence["receipt"], evidence["state"] = dst.TransportRoute, dst.ReceiptStage, dst.State
	evidence["elapsed_ms"], evidence["first_upload_ms"] = elapsed.Milliseconds(), first.Milliseconds()
	t.Logf("route=%s receipt=%s first_upload=%s elapsed=%s", dst.TransportRoute, dst.ReceiptStage, first, elapsed)
	wantRoute, wantReceipt, wantCreates := api.RouteRelay, api.ReceiptStageRelayStored, int32(1)
	if mode == "silent" || mode == "relay-direct" {
		wantRoute, wantReceipt, wantCreates = api.RouteP2P, api.ReceiptStageRemoteReceived, 0
	}
	if dst.TransportRoute != wantRoute || dst.State != api.TargetSent || dst.ReceiptStage != wantReceipt {
		t.Errorf("expected %s with %s, got %s with %s", wantRoute, wantReceipt, dst.TransportRoute, dst.ReceiptStage)
	}
	rows := waitReceived(t, b.e, 2)
	found := 0
	for _, row := range rows {
		if row.PeerID != selfID(a.e) || row.HistoryID == "" {
			t.Fatal("unexpected receiver origin or missing history")
		}
		ret, err := b.e.RetainHistoryContent(ctx, row.HistoryID)
		if err != nil || len(ret.Content.Parts) != 1 {
			t.Fatal("missing received text")
		}
		t.Cleanup(func() { _ = b.e.ReleaseContent(bg, ret.LeaseID) })
		reader, err := b.e.ReadContent(ctx, ret.LeaseID, ret.Content.Parts[0].ID)
		if err != nil {
			t.Fatal("open received text")
		}
		data, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatal("read received text")
		}
		if string(data) == body {
			found++
		}
	}
	if found != 1 {
		t.Fatal("expected exactly one matching received body")
	}
	// Let a late P2P reply and the LAN deadline pass before counting effects.
	if l.first != nil {
		time.Sleep(600 * time.Millisecond)
	}
	if len(received(b.e)) != 2 {
		t.Fatal("unexpected extra delivery")
	}
	if got := l.creates.Load(); got != wantCreates {
		t.Errorf("expected %d Relay creates, got %d", wantCreates, got)
	}
	if wantRoute == api.RouteRelay {
		if first >= 350*time.Millisecond {
			t.Fatal("ready Relay exceeded the direct preference and local setup budget")
		}
	} else if elapsed >= 500*time.Millisecond {
		t.Fatal("ready loopback peer waited for the LAN timeout")
	}
}
