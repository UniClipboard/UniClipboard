package delivery

import (
	"context"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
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

func newPeerBackendForTest(s *Service, id api.PluginID, pb plugin.PeerBackend) *PeerBackend {
	b := &PeerBackend{s: s, id: id, pb: pb}
	if s != nil {
		b.Authority = s.authority(id)
		b.scheduler = NewScheduler[relaySharedBatch](s.rt.AdmitWorkers, &s.rt.Workers)
	}
	return b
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
	rt := lifecycle.New[lifecycle.Lifecycle, lifecycle.RuntimeState]()
	rt.BeginStart(t.Context())
	rt.FinishStart(true)
	ev := &events.Stream[events.Kind, events.ObjectRef]{}
	ev.Configure(8, 32)
	ops := &operations.RequestIndex{
		Instance: "test-inst", MaxResults: 32, ResultTTL: time.Minute,
		MaxOperations: 32, OperationTTL: time.Minute,
	}
	pol := &policy.Store{Settings: policy.Settings{Sync: policy.SyncSettings{Enabled: true}}}
	cs := content.NewStore("test-inst", t.TempDir(), nil, nil, 0, 0)
	deliv := NewService(ServiceConfig{
		Runtime: rt,
		Events:  ev,
		Ops:     ops,
		Policy:  pol,
		Content: cs,
		Obs:     obs,
	})
	deliv.AddPeerProc(newPeerBackendForTest(nil, "builtin.tailcat", insp))
	deliv.AddPeerProc(newPeerBackendForTest(nil, "ext.noinspect", nil))

	newDispatch := func(t *testing.T, reqID ids.Request, ref, attID string, k Target) *Dispatch {
		t.Helper()
		obj := &content.Object{}
		cs.Hold(obj)
		rt.Lock()
		op, ferr := deliv.ReserveSendLocked(reqID, false)
		if ferr != nil {
			rt.Unlock()
			t.Fatalf("ReserveSendLocked: %v", ferr)
		}
		op.Send.Content = obj
		op.Send.TraceID = ref
		op.Send.AttemptID = attID
		op.Send.Register(k)
		op.Send.Seal()
		rt.Unlock()
		return NewDispatch(deliv, DispatchRequest{RequestID: reqID}, obj, ref, attID, op)
	}

	tests := []struct {
		name      string
		backendID api.PluginID
		peerID    string
		route     TransportRoute
		want      string
	}{
		{name: "direct", backendID: "builtin.tailcat", peerID: "peer-direct", route: RouteP2P, want: "direct"},
		{name: "derp", backendID: "builtin.tailcat", peerID: "peer-derp", route: RouteP2P, want: "derp"},
		{name: "peer_relay", backendID: "builtin.tailcat", peerID: "peer-pr", route: RouteHybrid, want: "peer_relay"},
		{name: "unknown", backendID: "builtin.tailcat", peerID: "peer-unk", route: RouteP2P, want: "unknown"},
		{name: "cloud_relay_omitted", backendID: "builtin.tailcat", peerID: "peer-derp", route: RouteRelay, want: ""},
		{name: "non_inspectable_plugin_omitted", backendID: "ext.noinspect", peerID: "peer-direct", route: RouteP2P, want: ""},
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
			k := Target{Backend: tc.backendID, Kind: api.TargetDevice, ID: tc.peerID}
			d := newDispatch(t, ids.Request("req-"+tc.name), ref, attID, k)
			d.Report(k, Update{Route: tc.route})
			d.Report(k, Update{State: operations.TargetSent, Receipt: operations.ReceiptStageRemoteReceived})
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
		k := Target{Backend: "builtin.tailcat", Kind: api.TargetDevice, ID: "peer-derp"}
		d := newDispatch(t, "req-session-drop", ref, attID, k)
		d.Report(k, Update{Route: RouteP2P})
		// Simulate session disconnecting before final result is recorded.
		delete(insp.snaps, "peer-derp")
		d.Report(k, Update{State: operations.TargetFailed})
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
}
