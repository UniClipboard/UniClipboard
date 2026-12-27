//go:build unic_e2e

package engine_test

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/relayserver"
)

// UNIC_LAN_E2E=1 go test -tags unic_e2e -count=1 -json ./engine -run TestTransportPolicyLAN
func TestTransportPolicyLANEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("set UNIC_LAN_E2E=1 on a host with a private LAN interface")
	}
	ctx := context.Background()
	srv, proxy := newInlineE2EProxy(relayserver.Config{MaxTransferBytes: 10 << 20})
	ts := httptest.NewServer(proxy)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)
	trA, trB := newToggleTransport(), newToggleTransport()
	a := startRelayTestEngine(t, "Sender", ts.URL, true, 10<<20, trA)
	b := startRelayTestEngine(t, "Receiver", ts.URL, true, 10<<20, trB)
	for _, e := range []*engine.Engine{a, b} {
		if err := updateRelayEngineSettings(t, e, func(s *engine.Settings) { s.Sync.LanDirect.Enabled = true }); err != nil {
			t.Fatal(err)
		}
	}
	aID, bID := pairAndConnect(t, a, b)
	pairPolicyLAN(t, a, b, aID, bID)
	creates := func() int32 { return proxy.inlineCreateReqs.Load() + proxy.jsonCreateReqs.Load() }
	const (
		lan   = api.RouteLANDirect
		p2p   = api.RouteP2P
		cloud = api.RouteRelay
	)
	received, lanReceived := 0, 0
	// Run sequentially. Every later history count also checks that a failed
	// send did not arrive late through a disallowed route.
	cases := []struct {
		name                      string
		policy                    api.TransportPolicy
		ready, brokenLAN, offline api.TransportRoute
	}{
		{"p2p", api.TransportPolicy{P2P: true}, p2p, p2p, ""},
		{"cloud", api.TransportPolicy{Cloud: true}, cloud, cloud, cloud},
		{"lan", api.TransportPolicy{LanDirect: true}, lan, "", ""},
		{"p2p_cloud", api.TransportPolicy{P2P: true, Cloud: true}, p2p, p2p, cloud},
		{"p2p_lan", api.TransportPolicy{P2P: true, LanDirect: true}, lan, p2p, ""},
		{"cloud_lan", api.TransportPolicy{Cloud: true, LanDirect: true}, lan, cloud, cloud},
		{"all", api.TransportPolicy{P2P: true, Cloud: true, LanDirect: true}, lan, p2p, cloud},
	}
	for _, phase := range []string{"ready", "broken_lan", "only_relay_available"} {
		switch phase {
		case "broken_lan":
			if err := updateRelayEngineSettings(t, b, func(s *engine.Settings) { s.Sync.LanDirect.Enabled = false }); err != nil {
				t.Fatal(err)
			}
		case "only_relay_available":
			trA.SetBlocked(true)
			trB.SetBlocked(true)
		}
		offline := phase == "only_relay_available"
		for _, tc := range cases {
			want := tc.ready
			if offline {
				want = tc.offline
			} else if phase == "broken_lan" {
				want = tc.brokenLAN
			}
			if !t.Run(phase+"/"+tc.name, func(t *testing.T) {
				if err := updateRelayEngineSettings(t, a, func(s *engine.Settings) {
					s.Sync.TransportPolicy = tc.policy
					s.Sync.TransportPolicy.Enabled = true
				}); err != nil {
					t.Fatal(err)
				}
				waitPolicyBindings(t, a, phase == "ready", !offline)
				if want == lan && tc.policy.P2P {
					defer holdPeerReplies(trB)()
				}
				before := creates()
				id := "tp-" + phase + "-" + tc.name
				res, op := commitTextAndWait(t, a, id, id, api.DeviceID(bID))
				if offline && !tc.policy.LanDirect && !tc.policy.Cloud {
					if res.SyncDisposition != api.SyncNoTargets {
						t.Fatalf("expected no targets, got %s", res.SyncDisposition)
					}
					t.Logf("disposition=%s", res.SyncDisposition)
				} else {
					checkPolicyDelivery(t, res, op, want)
					if want == "" {
						checkUnreachableAudit(t, a, res)
					}
				}
				if want != "" {
					received++
					waitForHistoryText(t, b, aID, id, received)
					if want == lan {
						lanReceived++
						waitPolicyLANReceives(t, b, lanReceived)
					}
				} else {
					page, err := b.ListHistory(ctx, api.ListHistoryRequest{Limit: 20})
					if err != nil || len(page.Items) != received {
						t.Fatalf("unexpected history after rejection: count=%d err=%v", len(page.Items), err)
					}
				}
				delta := creates() - before
				if (want == cloud && delta == 0) || (want != cloud && delta != 0) {
					t.Fatalf("expected route=%s relay creates=%d", want, delta)
				}
				t.Logf("relay_creates=%d verified_history=%d", delta, received)
			}) {
				return
			}
		}
	}
}

func waitPolicyBindings(t *testing.T, a *engine.Engine, lan, peer bool) {
	t.Helper()
	waitUntil(t, 5*time.Second, "expected LAN and P2P state with available Relay", func() bool {
		ds, err := a.ListDevices(t.Context())
		if err != nil || len(ds) != 1 || len(ds[0].Bindings) != 2 {
			return false
		}
		var ordinary, local bool
		for _, link := range ds[0].Bindings {
			if link.InstanceID == api.LANInstance {
				local = link.Connection == api.Connected
			} else {
				ordinary = (link.Connection == api.Connected) == peer && link.RelayRouteReady
			}
		}
		return ordinary && local == lan
	})
}

// A connected LAN socket and a fresh P2P pong compete at dispatch. Hold
// the receiver's peer writes so the LAN-ready cases control which replies first.
func holdPeerReplies(tr *toggleTransport) func() {
	release := make(chan struct{})
	tr.SetWriteHook(func(int) { <-release })
	return func() {
		tr.SetWriteHook(nil)
		close(release)
	}
}

func checkPolicyDelivery(t *testing.T, res engine.SubmissionResult, op engine.Operation, want api.TransportRoute) {
	t.Helper()
	if res.SyncDisposition != api.SyncQueued || len(op.Targets) != 1 {
		t.Fatalf("disposition=%s targets=%d", res.SyncDisposition, len(op.Targets))
	}
	target := op.Targets[0]
	if want == "" {
		if target.State != api.TargetFailed || target.Error == nil || target.Error.Code != api.CodeLANUnreachable {
			t.Fatalf("expected lan_unreachable, got state=%s route=%s", target.State, target.TransportRoute)
		}
		t.Logf("state=%s code=%s", target.State, target.Error.Code)
		return
	}
	if target.State != api.TargetSent || target.TransportRoute != want {
		t.Fatalf("want %s, got state=%s route=%s", want, target.State, target.TransportRoute)
	}
	if want != api.RouteRelay && target.ReceiptStage != api.ReceiptStageRemoteReceived {
		t.Fatalf("missing remote receipt: %s", target.ReceiptStage)
	}
	t.Logf("state=%s route=%s receipt=%s", target.State, target.TransportRoute, target.ReceiptStage)
}

func waitPolicyLANReceives(t *testing.T, receiver *engine.Engine, want int) {
	t.Helper()
	waitUntil(t, 5*time.Second, "committed LAN receive", func() bool {
		ops, err := receiver.ListOperations(context.Background())
		n := 0
		for _, o := range ops {
			if r := o.Receive; r != nil && r.State == api.ReceiveCommitted && r.TransportRoute == api.RouteLANDirect {
				n++
			}
		}
		return err == nil && n == want
	})
}

func checkUnreachableAudit(t *testing.T, sender *engine.Engine, res engine.SubmissionResult) {
	t.Helper()
	ctx := t.Context()
	if err := sender.FlushAudit(ctx); err != nil {
		t.Fatal(err)
	}
	page, err := sender.ListAuditTraces(ctx, api.AuditListQuery{HistoryID: string(res.HistoryID)})
	if err != nil || len(page.Traces) != 1 {
		t.Fatalf("sender traces=%d err=%v", len(page.Traces), err)
	}
	trace, found, err := sender.GetAuditTrace(ctx, page.Traces[0].TraceID)
	if err != nil || !found || len(trace.Attempts) != 1 || len(trace.Attempts[0].Targets) != 1 {
		t.Fatalf("expected one audited target: found=%t err=%v", found, err)
	}
	target := trace.Attempts[0].Targets[0]
	if target.Status != "failed" || target.ReasonCode != string(api.CodeLANUnreachable) ||
		target.P2POutcome != "" || target.RelayOutcome != "" || target.ReceiptStage != "" {
		t.Fatalf("unexpected LAN failure: status=%s reason=%s p2p=%s relay=%s receipt=%s",
			target.Status, target.ReasonCode, target.P2POutcome, target.RelayOutcome, target.ReceiptStage)
	}
}

// Pair the same two identities a second time under separate LAN grants.
func pairPolicyLAN(t *testing.T, a, b *engine.Engine, aid, bid string) {
	t.Helper()
	request := func(e *engine.Engine, action, window, handle string) api.NearbyState {
		s, err := e.Nearby(t.Context(), api.NearbyRequest{Action: action, Window: window, Handle: handle})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	left, right := request(a, "open", "", "").Window, request(b, "open", "", "").Window
	defer request(a, "close", left, "")
	defer request(b, "close", right, "")
	waitUntil(t, 10*time.Second, "nearby discovery", func() bool {
		label := request(b, "status", right, "").Label
		if label == "" {
			return false
		}
		for _, peer := range request(a, "status", left, "").Peers {
			if peer.Label == label {
				request(a, "select", left, peer.Handle)
				return true
			}
		}
		return false
	})
	waitUntil(t, 5*time.Second, "mutual identity review", func() bool {
		x, y := request(a, "status", left, ""), request(b, "status", right, "")
		return x.Status == "review" && y.Status == "review" && x.PeerID == bid && y.PeerID == aid
	})
	approveDiscovery(t, a, bid)
	approveDiscovery(t, b, aid)
	waitUntil(t, 5*time.Second, "approved LAN", func() bool {
		return request(a, "status", left, "").Status == "connected" && request(b, "status", right, "").Status == "connected"
	})
}
