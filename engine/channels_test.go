package engine

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

func channelNode(t *testing.T, b *storeBackend) node {
	b.chans = true
	if b.kind == "" {
		b.kind = plugin.TransportObjectStore
	}
	n := pluginBackendNode(t, b)
	start(t, n)
	return n
}

func addCh(t *testing.T, n node, id string) api.Channel {
	c, err := n.e.AddChannel(bg, api.AddChannelRequest{BackendID: api.PluginID(id), RemoteContext: []byte("group-secret-" + id), ReportedName: "WeType"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestChannelLifecycleAndMixedList(t *testing.T) {
	n := channelNode(t, &storeBackend{id: "test.wx"})
	c := addCh(t, n, "test.wx")
	if !c.Enabled || !c.AutoApply || c.TargetKind != api.TargetGroup || c.RemoteRevocation {
		t.Fatalf("defaults: %+v", c)
	}
	if again := addCh(t, n, "test.wx"); again.ID != c.ID {
		t.Fatal("same remote context must return the same channel")
	}
	if _, err := n.e.AddChannel(bg, api.AddChannelRequest{BackendID: "nope", RemoteContext: []byte("x"), ReportedName: "n"}); !errors.Is(err, &Error{Code: api.CodeNotFound}) && err == nil {
		t.Fatal("unknown backend must fail")
	}
	r, err := n.e.RenameChannel(bg, api.RenameChannelRequest{ID: c.ID, ExpectedRevision: c.Revision, Name: "Phone group"})
	if err != nil || r.DisplayName() != "Phone group" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := n.e.RenameChannel(bg, api.RenameChannelRequest{ID: c.ID, ExpectedRevision: c.Revision, Name: "stale"}); err == nil {
		t.Fatal("stale revision must conflict")
	}
	ps, err := n.e.ListPeers(bg)
	if err != nil {
		t.Fatal(err)
	}
	var chans int
	for _, p := range ps {
		if p.Kind == api.PeerChannel && p.Channel != nil && p.Device == nil {
			chans++
		}
	}
	if chans != 1 {
		t.Fatalf("peers = %+v", ps)
	}
}

func TestChannelGatesSending(t *testing.T) {
	b := &storeBackend{id: "test.wx"}
	n := channelNode(t, b)
	send := func(id string) SubmissionResult {
		h := importText(t, n.e, id)
		r, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: api.RequestID(id), LeaseID: h.LeaseID})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := send("none"); r.SyncDisposition == api.SyncQueued {
		t.Fatalf("no channel: nothing to send: %+v", r)
	}
	c := addCh(t, n, "test.wx")
	r := send("one")
	if r.SyncDisposition != api.SyncQueued {
		t.Fatalf("%+v", r)
	}
	if op, _ := n.e.GetOperation(bg, r.OperationID); len(op.Targets) != 1 || op.Targets[0].TargetKind != api.TargetGroup || op.Targets[0].TargetID != c.ID {
		t.Fatalf("one group target expected: %+v", op.Targets)
	}
	d, err := n.e.SetChannelEnabled(bg, api.SetChannelEnabledRequest{ID: c.ID, ExpectedRevision: c.Revision, Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	if r := send("off"); r.SyncDisposition == api.SyncQueued {
		t.Fatalf("disabled channel must not be offered: %+v", r)
	}
	b.mu.Lock()
	h := b.host
	b.mu.Unlock()
	if err := h.Register([]string{d.ID}); err == nil {
		t.Fatal("registering a disabled channel must fail")
	}
}

func TestChannelRemoveLocalOnly(t *testing.T) {
	b := &storeBackend{id: "test.wx"}
	n := channelNode(t, b)
	c := addCh(t, n, "test.wx")
	if err := n.e.RemoveChannel(bg, api.RemoveChannelRequest{ID: c.ID, ExpectedRevision: c.Revision}); err != nil {
		t.Fatal(err)
	}
	if len(b.left) != 0 {
		t.Fatal("no remote leave without remote_revocation")
	}
	if _, err := n.e.GetChannel(bg, c.ID); err == nil {
		t.Fatal("channel must be gone")
	}
}

func TestChannelRemoveWithRemoteRevocation(t *testing.T) {
	b := &storeBackend{id: "test.wx", revoke: true, leave: errors.New("net down")}
	n := channelNode(t, b)
	c := addCh(t, n, "test.wx")
	if !c.RemoteRevocation {
		t.Fatal("flag must surface")
	}
	err := n.e.RemoveChannel(bg, api.RemoveChannelRequest{ID: c.ID, ExpectedRevision: c.Revision})
	if err == nil {
		t.Fatal("leave failure must fail removal")
	}
	kept, gerr := n.e.GetChannel(bg, c.ID)
	if gerr != nil || kept.Enabled || kept.LastError != "remove_failed" {
		t.Fatalf("record must be kept, disabled, marked: %+v %v", kept, gerr)
	}
	b.mu.Lock()
	b.leave = nil
	b.mu.Unlock()
	if err := n.e.RemoveChannel(bg, api.RemoveChannelRequest{ID: kept.ID, ExpectedRevision: kept.Revision}); err != nil {
		t.Fatal(err)
	}
	if len(b.left) != 1 {
		t.Fatalf("left = %v", b.left)
	}
	if _, err := n.e.GetChannel(bg, c.ID); err == nil {
		t.Fatal("channel must be gone after a successful leave")
	}
}

func TestChannelSpecRules(t *testing.T) {
	cases := map[string]*storeBackend{
		"revoke without channels": {id: "test.a", kind: plugin.TransportObjectStore, revoke: true},
	}
	for name, b := range cases {
		if _, err := New(bg, Options{DataDir: t.TempDir(), Plugins: []api.PluginInstance{{Plugin: b}}}); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestChannelReceive(t *testing.T) {
	b := &storeBackend{id: "test.wx"}
	n := channelNode(t, b)
	c := addCh(t, n, "test.wx")
	msg := plugin.Received{Transfer: "t1", View: "v1", Parts: []plugin.ReceivedPart{{MIME: MimeText, Data: []byte("from phone")}}}
	if err := b.rcv.Receive(bg, c.ID, msg); err != nil {
		t.Fatal(err)
	}
	rs := received(n.e)
	if len(rs) != 1 || rs[0].ChannelID != c.ID || rs[0].PeerID != "" || !rs[0].AutoApply {
		t.Fatalf("received = %+v", rs)
	}
	page, err := n.e.ListHistory(bg, api.ListHistoryRequest{Filter: api.HistoryFilter{OriginKinds: []api.HistoryOriginKind{api.OriginKindExternal}}})
	if err != nil || len(page.Items) != 1 || page.Items[0].Origin.PluginID != "test.wx" || page.Items[0].Origin.DeviceID != "" {
		t.Fatalf("history = %+v %v", page, err)
	}
	if err := b.rcv.Receive(bg, c.ID, msg); err == nil {
		t.Fatal("the same transfer must be dropped")
	}
	c2, _ := n.e.SetChannelAutoApply(bg, api.SetChannelAutoApplyRequest{ID: c.ID, ExpectedRevision: c.Revision, AutoApply: false})
	msg.Transfer, msg.View = "t2", "v2"
	if err := b.rcv.Receive(bg, c.ID, msg); err != nil {
		t.Fatal(err)
	}
	if rs = received(n.e); len(rs) != 2 || rs[len(rs)-1].AutoApply && rs[0].AutoApply {
		t.Fatalf("auto-apply off must show on the new entry: %+v", rs)
	}
	d, _ := n.e.SetChannelEnabled(bg, api.SetChannelEnabledRequest{ID: c.ID, ExpectedRevision: c2.Revision, Enabled: false})
	msg.Transfer, msg.View = "t3", "v3"
	if err := b.rcv.Receive(bg, c.ID, msg); err == nil {
		t.Fatalf("a disabled channel delivers nothing (%+v)", d)
	}
	if err := b.rcv.Receive(bg, "unknown", msg); err == nil {
		t.Fatal("unknown channel")
	}
}

type pairingProvider struct {
	*storeBackend
	calls   atomic.Int32
	entered chan context.Context
	release chan struct{}
}

func (p *pairingProvider) PairChannel(ctx context.Context, _ string) ([]byte, string, error) {
	p.calls.Add(1)
	if p.entered != nil {
		p.entered <- ctx
		<-p.release // Simulate a provider returning success even after cancellation.
	}
	return []byte("test-group"), "Fixture", nil
}

func TestPairChannelLifetimeE2E(t *testing.T) {
	for _, mode := range []string{"created", "suspended", "active", "disabled", "missing", "resume", "stop", "replacement", "caller"} {
		t.Run(mode, func(t *testing.T) {
			p := &pairingProvider{storeBackend: &storeBackend{id: "test.pair", kind: plugin.TransportObjectStore, chans: true}}
			opts := Options{DataDir: t.TempDir(), Settings: DefaultSettings()}
			opts.Settings.Sync.Enabled = false
			if mode != "missing" {
				opts.Plugins = []api.PluginInstance{{Plugin: p, Disabled: mode == "disabled"}}
			}
			e, err := New(bg, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = e.Close(bg) }()
			ctx, cancel := context.WithTimeout(bg, 8*time.Second)
			defer cancel()
			if mode != "created" {
				if err = e.Start(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "suspended" {
				if err = e.SetRuntimeState(ctx, api.RuntimeSuspended); err != nil {
					t.Fatal(err)
				}
			}
			pair := func() error { _, err := e.PairChannel(ctx, api.PairChannelRequest{BackendID: "test.pair"}); return err }
			var want api.Code
			var calls int32
			var registered int
			switch mode {
			case "created":
				want = api.CodeInvalidState
			case "suspended":
				want = api.CodeSuspended
			case "missing", "disabled":
				want = api.CodeNotFound
			case "active":
				calls, registered = 1, 1
			default:
				calls = 1
				p.entered, p.release = make(chan context.Context, 1), make(chan struct{})
				defer func() {
					select {
					case <-p.release:
					default:
						close(p.release)
					}
				}()
				done := make(chan error, 1)
				go func() { done <- pair() }()
				var provider context.Context
				select {
				case provider = <-p.entered:
				case <-ctx.Done():
					t.Fatal("provider not called")
				}
				want = api.CodeCancelled
				switch mode {
				case "resume":
					if err = e.SetRuntimeState(ctx, api.RuntimeSuspended); err != nil {
						t.Fatal(err)
					}
					if err = e.SetRuntimeState(ctx, api.RuntimeActive); err != nil {
						t.Fatal(err)
					}
				case "stop":
					short, stop := context.WithTimeout(ctx, 150*time.Millisecond)
					defer stop()
					if err = e.Stop(short); code(err) != api.CodeTimeout {
						t.Fatalf("stop did not drain provider: %v", err)
					}
				case "replacement":
					e.deliv.ChannelBackend("test.pair").SetPreparing(true)
					want = api.CodeUnavailable
				case "caller":
					cancel()
				}
				if mode != "replacement" {
					select {
					case <-provider.Done():
					case <-time.After(2 * time.Second):
						t.Fatal("provider still running")
					}
				}
				close(p.release)
				select {
				case err = <-done:
				case <-time.After(3 * time.Second):
					t.Fatal("pair did not finish")
				}
				if mode == "stop" {
					if stopErr := e.Stop(ctx); stopErr != nil {
						t.Fatal(stopErr)
					}
				}
			}
			if p.entered == nil {
				err = pair()
			}
			if code(err) != want || (want == "" && err != nil) || p.calls.Load() != calls {
				t.Fatalf("pair: %v, calls: %d", err, p.calls.Load())
			}
			chans, err := e.ListChannels(bg)
			if err != nil || len(chans) != registered {
				t.Fatalf("registered: %d, err: %v", len(chans), err)
			}
			writeReceiveE2EReceipt(t, "pair-channel-"+mode+".json", map[string]any{"calls": calls, "registered": registered, "code": want})
		})
	}
}
