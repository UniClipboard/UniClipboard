package engine_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/relayserver"
)

func updateRelayEngineSettings(t *testing.T, e *engine.Engine, mutate func(*engine.Settings)) error {
	t.Helper()
	ctx := context.Background()
	st, err := e.GetState(ctx)
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	next := st.Settings.Value
	mutate(&next)
	_, err = e.UpdateSettings(ctx, engine.UpdateSettingsRequest{
		ExpectedRevision: st.Settings.Revision,
		Value:            next,
	})
	return err
}

func commitTextAndWait(t *testing.T, e *engine.Engine, reqID, text string, devices ...engineapi.DeviceID) (engine.SubmissionResult, engine.Operation) {
	t.Helper()
	ctx := context.Background()
	lease, err := e.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{
			MIME:   engine.MimeText,
			Size:   int64(len(text)),
			Reader: bytes.NewReader([]byte(text)),
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent(%s): %v", reqID, err)
	}
	defer func() { _ = e.ReleaseContent(ctx, lease.LeaseID) }()

	res, err := e.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: engineapi.RequestID(reqID),
		LeaseID:   lease.LeaseID,
		DeviceIDs: devices,
	})
	if err != nil {
		t.Fatalf("CommitContent(%s): %v", reqID, err)
	}
	if res.SyncDisposition != engineapi.SyncQueued || res.OperationID == "" {
		return res, engine.Operation{}
	}
	var op engine.Operation
	waitUntil(t, 8*time.Second, "operation "+reqID+" done", func() bool {
		cur, gerr := e.GetOperation(ctx, res.OperationID)
		if gerr != nil || !cur.Done() {
			return false
		}
		op = cur
		return true
	})
	return res, op
}

func waitHistoryText(t *testing.T, e *engine.Engine, want string) {
	t.Helper()
	ctx := context.Background()
	waitUntil(t, 8*time.Second, "receive text "+want, func() bool {
		page, err := e.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 20})
		if err != nil {
			return false
		}
		for _, it := range page.Items {
			if it.Kind != engineapi.HistoryText {
				continue
			}
			ret, rerr := e.RetainHistoryContent(ctx, it.ID)
			if rerr != nil || len(ret.Content.Parts) == 0 {
				continue
			}
			rc, oerr := e.ReadContent(ctx, ret.LeaseID, ret.Content.Parts[0].ID)
			if oerr != nil {
				_ = e.ReleaseContent(ctx, ret.LeaseID)
				continue
			}
			body, _ := io.ReadAll(rc)
			_ = rc.Close()
			_ = e.ReleaseContent(ctx, ret.LeaseID)
			if string(body) == want {
				return true
			}
		}
		return false
	})
}

func TestTransportPolicyValidation(t *testing.T) {
	tr := newToggleTransport()
	e := startRelayTestEngine(t, "PolicyNode", "", false, 0, tr)

	err := updateRelayEngineSettings(t, e, func(s *engine.Settings) {
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true}
	})
	var engErr *engine.Error
	if !errors.As(err, &engErr) || engErr.Code != engineapi.CodeInvalidArgument {
		t.Fatalf("expected invalid_argument when all transports disabled, got %v", err)
	}

	combos := []engineapi.TransportPolicy{
		{Enabled: true, P2P: true},
		{Enabled: true, Cloud: true},
		{Enabled: true, LanDirect: true},
		{Enabled: true, P2P: true, Cloud: true},
		{Enabled: true, P2P: true, LanDirect: true},
		{Enabled: true, Cloud: true, LanDirect: true},
		{Enabled: true, P2P: true, Cloud: true, LanDirect: true},
		{Enabled: false, P2P: false, Cloud: false, LanDirect: false},
	}
	for _, combo := range combos {
		if err := updateRelayEngineSettings(t, e, func(s *engine.Settings) {
			s.Sync.TransportPolicy = combo
		}); err != nil {
			t.Fatalf("expected %+v to be accepted, got %v", combo, err)
		}
	}
}

func TestTransportPolicyOutboundRoutingMatrix(t *testing.T) {
	ctx := context.Background()
	srv := relayserver.New(relayserver.Config{MaxTransferBytes: 10 << 20})
	ts := httptest.NewServer(srv)
	defer func() {
		srv.Close()
		ts.Close()
	}()

	trA, trB := newToggleTransport(), newToggleTransport()
	a := startRelayTestEngine(t, "Phone", ts.URL, true, 10<<20, trA)
	b := startRelayTestEngine(t, "Mac", ts.URL, true, 10<<20, trB)
	_, bID := pairAndConnect(t, a, b)

	waitUntil(t, 5*time.Second, "relay route ready on Phone", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].RelayRouteReady {
				return true
			}
		}
		return false
	})

	// 1. Cloud only while P2P is online: must force Relay without falling back to P2P.
	if err := updateRelayEngineSettings(t, a, func(s *engine.Settings) {
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true, Cloud: true}
	}); err != nil {
		t.Fatal(err)
	}
	res, op := commitTextAndWait(t, a, "tp-cloud-only-online", "via-cloud-only", engineapi.DeviceID(bID))
	if res.SyncDisposition != engineapi.SyncQueued || len(op.Targets) != 1 ||
		op.Targets[0].State != engineapi.TargetSent || op.Targets[0].TransportRoute != engineapi.RouteRelay {
		t.Fatalf("cloud-only expected RouteRelay sent, got res=%+v op=%+v", res, op)
	}
	waitHistoryText(t, b, "via-cloud-only")

	// 2. Cloud only when Relay is disabled: must fail with unavailable and never fall back to P2P.
	if err := updateRelayEngineSettings(t, a, func(s *engine.Settings) {
		s.Sync.Relay.Enabled = false
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true, Cloud: true}
	}); err != nil {
		t.Fatal(err)
	}
	_, op = commitTextAndWait(t, a, "tp-cloud-disabled", "cloud-must-fail", engineapi.DeviceID(bID))
	if len(op.Targets) != 1 || op.Targets[0].State != engineapi.TargetFailed ||
		op.Targets[0].Error == nil || op.Targets[0].Error.Code != engineapi.CodeUnavailable {
		t.Fatalf("cloud-only with relay disabled expected unavailable failure, got %+v", op)
	}

	// Re-enable Relay for remaining checks.
	if err := updateRelayEngineSettings(t, a, func(s *engine.Settings) {
		s.Sync.Relay.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "relay route ready after re-enable", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].RelayRouteReady {
				return true
			}
		}
		return false
	})

	// 3. LAN Direct only when no LAN route exists: must fail without falling back to P2P or Relay.
	if err := updateRelayEngineSettings(t, a, func(s *engine.Settings) {
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true, LanDirect: true}
	}); err != nil {
		t.Fatal(err)
	}
	_, op = commitTextAndWait(t, a, "tp-lan-only", "lan-must-fail", engineapi.DeviceID(bID))
	if len(op.Targets) != 1 || op.Targets[0].State != engineapi.TargetFailed ||
		op.Targets[0].Error == nil || op.Targets[0].Error.Code != engineapi.CodeLANUnreachable {
		t.Fatalf("lan-only without LAN route expected lan_unreachable failure, got %+v", op)
	}

	// 4. P2P only while online: must use RouteP2P.
	if err := updateRelayEngineSettings(t, a, func(s *engine.Settings) {
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true, P2P: true}
	}); err != nil {
		t.Fatal(err)
	}
	_, op = commitTextAndWait(t, a, "tp-p2p-only-online", "via-p2p-only", engineapi.DeviceID(bID))
	if len(op.Targets) != 1 || op.Targets[0].State != engineapi.TargetSent || op.Targets[0].TransportRoute != engineapi.RouteP2P {
		t.Fatalf("p2p-only online expected RouteP2P sent, got %+v", op)
	}
	waitHistoryText(t, b, "via-p2p-only")

	// 5. P2P only while offline: must NOT fall back to offline Relay.
	trA.SetBlocked(true)
	trB.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p disconnected", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].Connection != engineapi.Connected {
				return true
			}
		}
		return false
	})
	res, _ = commitTextAndWait(t, a, "tp-p2p-only-offline", "p2p-offline-no-relay", engineapi.DeviceID(bID))
	if res.SyncDisposition == engineapi.SyncQueued {
		t.Fatalf("p2p-only offline must not queue relay send, got %+v", res)
	}

	// 6. Combined Cloud + LAN Direct while P2P offline: must succeed via Cloud Relay.
	if err := updateRelayEngineSettings(t, a, func(s *engine.Settings) {
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true, Cloud: true, LanDirect: true}
	}); err != nil {
		t.Fatal(err)
	}
	res, op = commitTextAndWait(t, a, "tp-cloud-lan-offline", "via-cloud-lan", engineapi.DeviceID(bID))
	if res.SyncDisposition != engineapi.SyncQueued || len(op.Targets) != 1 ||
		op.Targets[0].State != engineapi.TargetSent || op.Targets[0].TransportRoute != engineapi.RouteRelay {
		t.Fatalf("cloud+lan offline expected RouteRelay sent, got res=%+v op=%+v", res, op)
	}
	waitHistoryText(t, b, "via-cloud-lan")

	// 7. Outbound-only constraint: receiver set to Cloud-only still accepts inbound P2P from sender.
	trA.SetBlocked(false)
	trB.SetBlocked(false)
	waitUntil(t, 8*time.Second, "p2p reconnected", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].Connection == engineapi.Connected {
				return true
			}
		}
		return false
	})
	if err := updateRelayEngineSettings(t, b, func(s *engine.Settings) {
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true, Cloud: true}
	}); err != nil {
		t.Fatal(err)
	}
	if err := updateRelayEngineSettings(t, a, func(s *engine.Settings) {
		s.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: false, P2P: true, Cloud: true, LanDirect: true}
	}); err != nil {
		t.Fatal(err)
	}
	_, op = commitTextAndWait(t, a, "tp-outbound-only", "inbound-p2p-still-works", engineapi.DeviceID(bID))
	if len(op.Targets) != 1 || op.Targets[0].State != engineapi.TargetSent || op.Targets[0].TransportRoute != engineapi.RouteP2P {
		t.Fatalf("expected sender P2P delivery to receiver with Cloud-only outbound policy, got %+v", op)
	}
	waitHistoryText(t, b, "inbound-p2p-still-works")
}
