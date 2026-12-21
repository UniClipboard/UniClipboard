package engine_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type changingRelayPath struct {
	*toggleTransport
	direct atomic.Bool
	reads  atomic.Int32
}

func (p *changingRelayPath) SendPathEvidence(net.Conn, bool) string {
	direct := p.direct.Load()
	p.reads.Add(1)
	if direct {
		return rpc.LinkPathDirect
	}
	return rpc.LinkPathDERP
}

type pendingRelayAuth struct {
	started  func()
	release  chan struct{}
	scenario string
	prepare  atomic.Bool
	ready    atomic.Bool
	denied   atomic.Bool
	rotated  atomic.Bool
}

func (a *pendingRelayAuth) AccessKey(string) (string, bool) {
	if a.rotated.Load() {
		return "rotated", true
	}
	if a.denied.Load() {
		a.started()
		return "", false
	}
	return "", true
}

func (*pendingRelayAuth) RelayDirectory(context.Context, bool) (string, []string, bool) {
	return relayclient.DefaultURL, []string{relayclient.DefaultURL}, true
}

func (a *pendingRelayAuth) EnsureRelayOrigin(context.Context, string) bool {
	a.ready.Store(true)
	if a.prepare.Swap(false) {
		a.started()
		if a.scenario == "unavailable" {
			return false
		}
		<-a.release
	}
	return true
}

func (*pendingRelayAuth) EnsureDrainingRelayOrigin(context.Context, string) {}

func (a *pendingRelayAuth) OnUnauthorized(ctx context.Context, _, _ string) bool {
	// A locked host may still expose the previous key after the 401.
	a.denied.Store(a.scenario != "locked")
	a.started()
	if a.scenario == "locked" || a.scenario == "rotated" {
		// A host waiting for its profile lock cannot observe cancellation yet.
		<-a.release
		a.rotated.Store(true)
		return true
	}
	select {
	case <-ctx.Done():
	case <-a.release:
	}
	return false
}

func TestReconnectDuringRelayAuthE2E(t *testing.T) {
	for _, scenario := range []string{
		"prepare", "late_direct", "promoted", "unavailable", "refresh", "compatibility", "locked", "denied", "forbidden",
		"accepted", "rotated", "ambiguous", "cloud_only", "cancel", "offline",
	} {
		t.Run(scenario, func(t *testing.T) { reconnectDuringRelayAuth(t, scenario) })
	}
}

func (a *pendingRelayAuth) localRelay(t *testing.T) (*http.Client, *relayserver.Server, *atomic.Int32) {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	relay := relayserver.New(relayserver.Config{
		Origin: relayclient.DefaultURL, MaxTransferBytes: 10 << 20, StorageBaseURL: "https://" + server.Listener.Addr().String(),
	})
	t.Cleanup(relay.Close)
	var creates atomic.Int32
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/transfers") || strings.HasSuffix(r.URL.Path, "/reserved-transfers")) {
			creates.Add(1)
			switch a.scenario {
			case "forbidden", "accepted", "ambiguous":
				// Hold the HTTP response itself across reconnect. The sender
				// cannot infer a rejection from a lost or incomplete reply.
				a.started()
				<-a.release
				switch a.scenario {
				case "accepted":
					relay.ServeHTTP(w, r)
				case "ambiguous":
					w.WriteHeader(http.StatusCreated)
				default:
					w.WriteHeader(http.StatusForbidden)
				}
			default:
				if a.rotated.Load() {
					relay.ServeHTTP(w, r)
				} else {
					w.WriteHeader(http.StatusUnauthorized)
				}
			}
			return
		}
		relay.ServeHTTP(w, r)
	})
	server.StartTLS()
	t.Cleanup(server.Close)
	// Keep every request, including official directory routing, inside the lab.
	node := &fleetFixtureNode{origin: relayclient.DefaultURL, server: server}
	client := &http.Client{Transport: fleetFixtureTransport{nodes: map[string]*fleetFixtureNode{node.origin: node}}}
	return client, relay, &creates
}

func reconnectDuringRelayAuth(t *testing.T, scenario string) {
	ctx := t.Context()
	started := make(chan struct{})
	auth := &pendingRelayAuth{
		scenario: scenario,
		started:  sync.OnceFunc(func() { close(started) }),
		release:  make(chan struct{}),
	}
	release := sync.OnceFunc(func() { close(auth.release) })
	defer release()
	client, relay, creates := auth.localRelay(t)
	evidence := map[string]any{"scenario": scenario}
	t.Cleanup(func() {
		evidence["passed"] = !t.Failed()
		evidence["creates"] = creates.Load()
		evidence["active_transfers"] = relay.ActiveTransferCount()
		data, err := json.MarshalIndent(evidence, "", "  ")
		if err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "reconnect-auth.json"), data, 0o600); err != nil {
			t.Error(err)
		}
	})
	var path *changingRelayPath
	open := func(name string, network *toggleTransport, opts engine.Options) *engine.Engine {
		engine.ConfigureRelayForTest(&opts, func(cfg *relayclient.Config) {
			cfg.HTTPClient, cfg.SSEClient, cfg.StorageClient = client, client, client
			cfg.AllowLoopbackStorage = true
		})
		plugin := tailcat.NewOn(network)
		if scenario == "promoted" && opts.RelayAuth != nil {
			path = &changingRelayPath{toggleTransport: network}
			plugin = tailcat.NewOn(path)
		}
		if scenario == "compatibility" {
			plugin = tailcat.NewOn(&logoutReproTransport{network})
		}
		return startRelayTestEngineWithPlugin(t, name, "", true, 10<<20, plugin, opts)
	}
	phoneNet, peerNet := newToggleTransport(), newToggleTransport()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	openPhone := func() *engine.Engine {
		return open("Phone", phoneNet, engine.Options{DataDir: dir, RelayAuth: auth,
			LocalDeviceInfo: api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSiOS}})
	}
	phone := openPhone()
	peer := open("Receiver", peerNet, engine.Options{})
	phoneID, peerID := pairAndConnect(t, phone, peer)
	waitUntil(t, 5*time.Second, "saved Relay route", func() bool {
		ds, err := phone.ListDevices(ctx)
		return err == nil && len(ds) == 1 && len(ds[0].Bindings) == 1 && ds[0].Bindings[0].RelayRouteReady
	})
	if err := phone.Close(ctx); err != nil {
		t.Fatal(err)
	}
	waitCatchupPeer(t, peer, phoneID, false)
	// Hold the first handshake across capture. Opening the app on the same
	// network need not produce a network-change notification.
	resume := make(chan struct{})
	allowDial := sync.OnceFunc(func() { close(resume) })
	defer allowDial()
	phoneNet = newToggleTransport()
	phoneNet.SetWriteHook(func(int) { <-resume })
	auth.ready.Store(false)
	phone = openPhone()
	waitCatchupPeer(t, phone, peerID, false)
	waitUntil(t, 5*time.Second, "initial Relay discovery", auth.ready.Load)
	if scenario == "cloud_only" {
		if err := updateRelayEngineSettings(t, phone, func(s *engine.Settings) {
			s.Sync.TransportPolicy = api.TransportPolicy{Enabled: true, Cloud: true}
		}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := phone.ObserveClipboard(ctx, api.Observation{Epoch: "reopen", Sequence: 1, Mode: api.ObserveBaseline}); err != nil {
		t.Fatal(err)
	}
	const body = "automatic text after opening the app"
	h, err := phone.ImportContent(ctx, api.ContentInput{ObservationKey: "fresh-copy", Representations: []api.RepresentationInput{
		{MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	auth.denied.Store(scenario == "denied" || scenario == "offline")
	auth.prepare.Store(scenario == "prepare" || scenario == "late_direct" || scenario == "promoted" || scenario == "unavailable")
	sendCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	begin := time.Now()
	capture, err := phone.ObserveClipboard(sendCtx, api.Observation{
		Epoch: "reopen", Sequence: 2, Mode: api.ObserveChange, LeaseID: h.LeaseID, CopyID: "fresh-copy", CancelOnContext: scenario == "cancel",
	})
	if releaseErr := phone.ReleaseContent(ctx, h.LeaseID); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	if err != nil || capture.HistoryID == "" || capture.OperationID == "" {
		t.Fatalf("first automatic copy did not persist and queue: %v", err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("Relay did not reach the expected step")
	}
	if scenario == "late_direct" {
		// Keep credential work pending beyond the extra reconnect wait budget.
		time.Sleep(5250 * time.Millisecond)
	}
	held := time.Since(begin)
	var expired atomic.Bool
	budget := time.Second
	if scenario == "offline" {
		budget = 6 * time.Second
	}
	timer := time.AfterFunc(budget, func() { expired.Store(true); release() })
	defer timer.Stop()
	switch scenario {
	case "cancel":
		cancel()
	case "rotated":
		release()
	case "offline":
		// Leave the handshake blocked until the bounded wait ends.
	default:
		allowDial()
		waitCatchupPeer(t, phone, peerID, true)
	}
	if path != nil {
		waitUntil(t, time.Second, "non-direct routing evidence", func() bool { return path.reads.Load() > 0 })
		op, err := phone.GetOperation(ctx, capture.OperationID)
		if err != nil || op.Done() || creates.Load() != 0 {
			t.Fatal("premature route change")
		}
		evidence["reads_before_direct"] = path.reads.Load()
		// Only the passive classification changes. No new connection is published.
		path.direct.Store(true)
	}
	resumed := time.Now()
	if scenario == "forbidden" || scenario == "accepted" || scenario == "ambiguous" {
		// A connected peer can still be about to request catch-up. Hold the
		// HTTP reply until that separate send has overlapped the original.
		waitUntil(t, budget, "overlapping catch-up", func() bool {
			ops, err := phone.ListOperations(ctx)
			if err != nil {
				return false
			}
			for _, other := range ops {
				if other.ID != capture.OperationID && other.HistoryID == capture.HistoryID &&
					len(other.Targets) == 1 && other.Targets[0].State == api.TargetSuperseded {
					return true
				}
			}
			return false
		})
		evidence["catchup_superseded"] = true
	}
	switch scenario {
	case "forbidden", "accepted", "ambiguous", "cloud_only":
		op, err := phone.GetOperation(ctx, capture.OperationID)
		if err != nil || op.Done() {
			t.Fatal("operation ended before the Relay outcome was known")
		}
		release()
	}
	var op engine.Operation
	waitUntil(t, budget+time.Second, "original send result", func() bool {
		op, err = phone.GetOperation(ctx, capture.OperationID)
		return err == nil && op.Done() && len(op.Targets) == 1
	})
	end := time.Now()
	timer.Stop()
	if path != nil {
		evidence["reads_at_result"] = path.reads.Load()
	}
	dst := op.Targets[0]
	if scenario == "refresh" && dst.ReceiptStage == api.ReceiptStageRemoteReceived {
		closeCtx, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		if err := phone.Close(closeCtx); err != nil {
			t.Fatalf("close after receipt: %v", err)
		}
		evidence["closed_after_receipt"] = true
	}
	release()
	t.Logf("held=%s resumed=%s result_after_unblock=%s state=%s route=%s receipt=%s expired=%t",
		held, resumed.Sub(begin), end.Sub(begin)-held, dst.State, dst.TransportRoute, dst.ReceiptStage, expired.Load())
	evidence["held_ms"], evidence["resume_ms"] = held.Milliseconds(), resumed.Sub(begin).Milliseconds()
	evidence["result_ms"], evidence["after_unblock_ms"] = end.Sub(begin).Milliseconds(), (end.Sub(begin) - held).Milliseconds()
	evidence["state"], evidence["route"], evidence["receipt"], evidence["expired"] = dst.State, dst.TransportRoute, dst.ReceiptStage, expired.Load()
	if dst.Error != nil {
		evidence["error_code"] = dst.Error.Code
	}
	if scenario == "cancel" && (dst.Error == nil || dst.Error.Code != api.CodeCancelled) {
		t.Error("cancelled send lost its cancellation result")
	}
	if op.HistoryID != capture.HistoryID || dst.TargetID != peerID || expired.Load() || end.Sub(begin)-held >= budget {
		t.Error("original automatic operation did not finish in time for the same history item and device")
	}
	wantState, wantRoute, wantReceipt := api.TargetSent, api.RouteP2P, api.ReceiptStageRemoteReceived
	wantCount, wantCreates := 1, int32(1)
	switch scenario {
	case "prepare", "late_direct", "promoted", "unavailable", "denied":
		wantCreates = 0
	case "accepted", "rotated":
		wantRoute, wantReceipt = api.RouteRelay, api.ReceiptStageRelayStored
		if scenario == "rotated" {
			wantCreates = 2
		}
	case "offline":
		wantState, wantRoute, wantReceipt, wantCount, wantCreates = api.TargetFailed, api.RouteRelay, "", 0, 0
	case "forbidden", "ambiguous", "cloud_only", "cancel":
		wantState, wantRoute, wantReceipt, wantCount = api.TargetFailed, api.RouteRelay, "", 0
	}
	if dst.State != wantState || dst.TransportRoute != wantRoute || dst.ReceiptStage != wantReceipt {
		t.Error("unexpected result on the original send")
	} else if wantCount == 1 {
		waitForHistoryText(t, peer, phoneID, body, 1)
	}
	time.Sleep(600 * time.Millisecond)
	page, err := peer.ListHistory(ctx, api.ListHistoryRequest{Limit: 5})
	evidence["receiver_count"] = len(page.Items)
	if err != nil || len(page.Items) != wantCount || creates.Load() != wantCreates || relay.ActiveTransferCount() != 0 {
		t.Errorf("delivery count mismatch: history=%d creates=%d pending=%d", len(page.Items), creates.Load(), relay.ActiveTransferCount())
	}
}
