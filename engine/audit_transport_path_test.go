package engine

import (
	"context"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/receive"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type stubTransportPathPeer struct {
	plugin.PeerBackend
	snaps map[string]rpc.PeerLinkStatus
}

func (s *stubTransportPathPeer) LinkSnapshots() map[string]rpc.PeerLinkStatus { return s.snaps }
func (s *stubTransportPathPeer) ProbePeers(context.Context, []string) ([]rpc.PeerLinkStatus, error) {
	return nil, nil
}

func TestAuditTransportPathRecording(t *testing.T) {
	obs, err := observability.Open(observability.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("observability.Open: %v", err)
	}
	defer func() { _ = obs.Close() }()
	rec := obs.Recorder()

	insp := &stubTransportPathPeer{
		snaps: map[string]rpc.PeerLinkStatus{
			"peer-direct": {PeerID: "peer-direct", State: rpc.LinkStateConnected, Path: rpc.LinkPathDirect},
			"peer-derp":   {PeerID: "peer-derp", State: rpc.LinkStateConnected, Path: rpc.LinkPathDERP},
			"peer-pr":     {PeerID: "peer-pr", State: rpc.LinkStateConnected, Path: rpc.LinkPathPeerRelay},
			"peer-unk":    {PeerID: "peer-unk", State: rpc.LinkStateConnected, Path: rpc.LinkPathUnknown},
		},
	}
	deliv := delivery.NewService(delivery.ServiceConfig{
		Runtime: lifecycle.New[lifecycle.Lifecycle, lifecycle.RuntimeState](),
		Obs:     obs,
	})
	deliv.AddPeerProc(delivery.NewPeerBackendForTest(nil, "builtin.tailcat", insp))
	deliv.AddPeerProc(delivery.NewPeerBackendForTest(nil, "ext.noinspect", nil))
	e := &Engine{
		obs:   obs,
		deliv: deliv,
	}
	auditPath := func(k delivery.Target, route, cached string) string {
		if route != string(delivery.RouteP2P) || k.Kind != delivery.TargetDevice {
			return ""
		}
		if cached != "" {
			return cached
		}
		return e.deliv.PeerTransportPath(k.Backend, k.ID)
	}
	recordRoute := func(traceID, attemptID string, k delivery.Target, route delivery.TransportRoute) string {
		return e.obs.RecordTargetRoute(traceID, attemptID, observability.AuditTarget(k.Backend, k.Kind, k.ID, k.ProviderOwnedID), route, func(r string) string {
			return auditPath(k, r, "")
		})
	}
	recordFinal := func(traceID, attemptID string, opID ids.Operation, k delivery.Target, t delivery.TargetStatus, cached string) {
		e.obs.RecordTargetFinal(traceID, attemptID, opID, observability.AuditTarget(k.Backend, k.Kind, k.ID, k.ProviderOwnedID), t, func(r string) string {
			return auditPath(k, r, cached)
		})
	}

	tests := []struct {
		name      string
		backendID ids.Plugin
		peerID    string
		route     delivery.TransportRoute
		want      string
	}{
		{name: "direct", backendID: "builtin.tailcat", peerID: "peer-direct", route: delivery.RouteP2P, want: "direct"},
		{name: "derp", backendID: "builtin.tailcat", peerID: "peer-derp", route: delivery.RouteP2P, want: "derp"},
		{name: "peer_relay", backendID: "builtin.tailcat", peerID: "peer-pr", route: delivery.RouteHybrid, want: "peer_relay"},
		{name: "unknown", backendID: "builtin.tailcat", peerID: "peer-unk", route: delivery.RouteP2P, want: "unknown"},
		{name: "cloud_relay_omitted", backendID: "builtin.tailcat", peerID: "peer-derp", route: delivery.RouteRelay, want: ""},
		{name: "non_inspectable_plugin_omitted", backendID: "ext.noinspect", peerID: "peer-direct", route: delivery.RouteP2P, want: ""},
	}

	gen := rec.Generation()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tid := audit.NewID("trc_")
			ref := rec.TraceRef(gen, tid)
			attID := audit.NewID("att_")
			now := time.Now().UnixMilli()
			rec.UpsertTrace(audit.TraceSummary{
				Generation: gen,
				TraceID:    tid,
				Kind:       audit.KindCopy,
				Origin:     "explicit",
				CreatedMs:  now,
				UpdatedMs:  now,
			})
			k := delivery.Target{Backend: tc.backendID, Kind: delivery.TargetDevice, ID: tc.peerID}
			cached := recordRoute(ref, attID, k, tc.route)
			recordFinal(ref, attID, "op-1", k, delivery.TargetStatus{
				BackendID:      tc.backendID,
				TargetKind:     delivery.TargetDevice,
				TargetID:       tc.peerID,
				PeerID:         ids.Device(tc.peerID),
				State:          operations.TargetSent,
				ReceiptStage:   operations.ReceiptStageRemoteReceived,
				TransportRoute: tc.route,
			}, cached)
			if err := rec.Flush(context.Background()); err != nil {
				t.Fatalf("Flush: %v", err)
			}
			det, ok, err := rec.GetTrace(context.Background(), tid)
			if err != nil || !ok {
				t.Fatalf("GetTrace = (%v, %v), want ok", ok, err)
			}
			var gotRoute, gotFinal string
			for _, st := range det.Steps {
				if st.Meta == nil {
					continue
				}
				switch st.Type {
				case audit.StepSyncTargetRoute:
					gotRoute = st.Meta.TransportPath
				case audit.StepSyncTargetResult:
					gotFinal = st.Meta.TransportPath
				}
			}
			if gotRoute != tc.want {
				t.Fatalf("sync.target_route transport_path = %q, want %q", gotRoute, tc.want)
			}
			if gotFinal != tc.want {
				t.Fatalf("sync.target_result transport_path = %q, want %q", gotFinal, tc.want)
			}
		})
	}

	t.Run("final_falls_back_to_cached_when_session_drops", func(t *testing.T) {
		tid := audit.NewID("trc_")
		ref := rec.TraceRef(gen, tid)
		attID := audit.NewID("att_")
		now := time.Now().UnixMilli()
		rec.UpsertTrace(audit.TraceSummary{
			Generation: gen, TraceID: tid, Kind: audit.KindCopy, Origin: "explicit", CreatedMs: now, UpdatedMs: now,
		})
		k := delivery.Target{Backend: "builtin.tailcat", Kind: delivery.TargetDevice, ID: "peer-derp"}
		cached := recordRoute(ref, attID, k, delivery.RouteP2P)
		if cached != "derp" {
			t.Fatalf("cached = %q, want derp", cached)
		}
		// Simulate session disconnecting before final result is recorded.
		delete(insp.snaps, "peer-derp")
		recordFinal(ref, attID, "op-2", k, delivery.TargetStatus{
			BackendID:      "builtin.tailcat",
			TargetKind:     delivery.TargetDevice,
			TargetID:       "peer-derp",
			PeerID:         "peer-derp",
			State:          operations.TargetFailed,
			TransportRoute: operations.RouteP2P,
		}, cached)
		if err := rec.Flush(context.Background()); err != nil {
			t.Fatalf("Flush: %v", err)
		}
		det, ok, err := rec.GetTrace(context.Background(), tid)
		if err != nil || !ok {
			t.Fatalf("GetTrace = (%v, %v), want ok", ok, err)
		}
		for _, st := range det.Steps {
			if st.Type == audit.StepSyncTargetResult {
				if st.Meta == nil || st.Meta.TransportPath != "derp" {
					t.Fatalf("expected fallback transport_path=derp, got %+v", st.Meta)
				}
				return
			}
		}
		t.Fatal("missing sync.target_result step")
	})

	t.Run("relay_path_evidence_keeps_known_p2p_path_only", func(t *testing.T) {
		var p2pEv, relayEv receive.RelayPathEvidence
		p2pEv.RecordTransportPath("unknown")
		p2pEv.RecordTransportPath("derp")
		p2pEv.RecordTransportPath("unknown")
		p2pEv.Record(1024, 5*time.Millisecond)
		relayEv.Record(512, 3*time.Millisecond)

		p2pOut := p2pEv.AuditPath()
		if p2pOut == nil || p2pOut.TransportPath != "derp" {
			t.Fatalf("p2p auditPath = %+v, want transport_path=derp", p2pOut)
		}
		relayOut := relayEv.AuditPath()
		if relayOut == nil || relayOut.TransportPath != "" {
			t.Fatalf("relay auditPath = %+v, want empty transport_path", relayOut)
		}
	})
}
