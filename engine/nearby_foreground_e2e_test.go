package engine_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

// Both profiles suspend. Bring the receiver back only after the sender has
// observed a fresh copy. The registered LAN listener and sessions must be new.
func TestNearbyForegroundEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Skip("requires two isolated local profiles")
	}
	for _, mode := range []string{"return", "no-primary", "expired", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			m := &nearbyMultiRun{t: t, ctx: ctx}
			t.Cleanup(m.save)
			m.foregroundCopy(mode)
		})
	}
}

func (m *nearbyMultiRun) foregroundCopy(mode string) {
	ctx := m.ctx
	src, dst := m.start("source"), m.start("receiver")
	m.pair(src, dst)
	image, err := os.ReadFile("testdata/original-image-v2/source.png")
	m.check("image fixture", err)
	if mode == "no-primary" {
		m.check("receiver suspend", dst.SetRuntimeState(ctx, api.RuntimeSuspended))
		m.wait("already offline", func() bool { return m.binding(src, dst) == api.Disconnected })
	}
	m.check("source suspend", src.SetRuntimeState(ctx, api.RuntimeSuspended))
	if mode != "no-primary" {
		m.wait("source offline", func() bool { return m.binding(dst, src) == api.Disconnected })
		m.check("receiver suspend", dst.SetRuntimeState(ctx, api.RuntimeSuspended))
	}
	start := time.Now()
	m.check("source resume", src.SetRuntimeState(ctx, api.RuntimeActive))
	if mode == "expired" {
		// Neither a later copy nor a redundant activation starts a fresh budget.
		time.Sleep(850 * time.Millisecond)
		m.check("still active", src.SetRuntimeState(ctx, api.RuntimeActive))
	}
	const epoch = "fresh-foreground"
	_, err = src.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Mode: api.ObserveBaseline, Sequence: 1})
	m.check("resume baseline", err)
	h, err := src.ImportContent(ctx, api.ContentInput{Representations: []api.RepresentationInput{{MIME: "image/png", Size: int64(len(image)), Reader: bytes.NewReader(image)}}})
	m.check("import image", err)
	defer func() { m.check("release image", src.ReleaseContent(ctx, h.LeaseID)) }()
	// Use a separate host thread. ObserveClipboard may block until admission.
	type result struct {
		copy api.ObservationResult
		err  error
	}
	done := make(chan result, 1)
	go func() {
		r, err := src.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: 2, Mode: api.ObserveChange, LeaseID: h.LeaseID, CopyID: "new-generation"})
		done <- result{r, err}
	}()
	time.Sleep(300 * time.Millisecond)
	if mode == "return" {
		m.check("receiver returns", dst.SetRuntimeState(ctx, api.RuntimeActive))
	}
	if mode == "revoked" {
		m.unpair(src, dst)
	}
	var copyResult api.ObservationResult
	select {
	case got := <-done:
		m.check("automatic observation", got.err)
		copyResult = got.copy
	case <-time.After(3 * time.Second):
		m.t.Fatal("unbounded foreground wait")
	}
	if copyResult.HistoryID == "" {
		m.t.Fatalf("missing local history disposition=%s", copyResult.Disposition)
	}
	if copyResult.OperationID != "" {
		m.wait("operation completion", func() bool {
			op, err := src.GetOperation(ctx, copyResult.OperationID)
			m.check("operation", err)
			return op.Done()
		})
	}
	elapsed := time.Since(start)
	m.record("case=%s disposition=%s settled_ms=%d", mode, copyResult.Disposition, elapsed.Milliseconds())
	if (copyResult.Disposition == api.DispSubmitted) != (mode == "return") {
		m.t.Error("unexpected delivery disposition")
	}
	if mode == "expired" && (elapsed < 1400*time.Millisecond || elapsed > 2100*time.Millisecond) {
		m.t.Error("expected one bounded recovery window")
	}
	if (mode == "revoked" || mode == "no-primary") && elapsed > 1200*time.Millisecond {
		m.t.Error("unnecessary wait")
	}
	if mode != "return" {
		m.check("late receiver", dst.SetRuntimeState(ctx, api.RuntimeActive))
	}
	if mode == "revoked" {
		m.pair(src, dst)
	}
	m.wait("fresh session", func() bool { return m.binding(src, dst) == api.Connected && m.binding(dst, src) == api.Connected })
	time.Sleep(time.Second)
	m.verifyForeground(src, dst, image, mode == "return")
}

func (m *nearbyMultiRun) verifyForeground(src, dst *nearbyMultiPeer, image []byte, deliver bool) {
	sent, err := src.ListHistory(m.ctx, api.ListHistoryRequest{})
	m.check("local history", err)
	if len(sent.Items) != 1 || sent.Items[0].Kind != api.HistoryImage {
		m.t.Fatal("expected one local image")
	}
	targets := sent.Items[0].SyncTargets
	history, err := dst.ListHistory(m.ctx, api.ListHistoryRequest{})
	m.check("received history", err)
	rows, err := dst.ListReceived(m.ctx)
	m.check("receipts", err)
	m.record("targets=%d receiver_history=%d receipts=%d starts=%d", len(targets), len(history.Items), len(rows), src.starts.Load())
	if !deliver {
		if len(targets)+len(history.Items)+len(rows) != 0 || src.starts.Load() != 0 {
			m.t.Fatal("late or unauthorized delivery")
		}
		return
	}
	if len(targets) != 1 || targets[0].TargetID != string(dst.id) || targets[0].TransportRoute != api.RouteLANDirect || targets[0].ReceiptStage != api.ReceiptStageRemoteReceived || targets[0].State != api.TargetSent || src.starts.Load() != 1 {
		m.t.Fatal("expected one authenticated LAN delivery")
	}
	if len(history.Items) != 1 || len(rows) != 1 || rows[0].PeerID != src.id || rows[0].HistoryID != history.Items[0].ID || len(rows[0].Content.Parts) != 1 {
		m.t.Fatal("expected one matching receive commit")
	}
	lease, err := dst.RetainContent(m.ctx, rows[0].Content.ID)
	m.check("retain image", err)
	defer func() { m.check("release receipt", dst.ReleaseContent(m.ctx, lease.LeaseID)) }()
	r, err := dst.ReadContent(m.ctx, lease.LeaseID, rows[0].Content.Parts[0].ID)
	m.check("read image", err)
	data, err := io.ReadAll(io.LimitReader(r, int64(len(image)+1)))
	m.check("close image", r.Close())
	m.check("read bytes", err)
	if !bytes.Equal(data, image) {
		m.t.Fatal("received image changed")
	}
}

// Recreate the sender with the previous identity but no live sessions. A real
// recopy of identical bytes must survive late authentication exactly once.
func TestNearbyColdClipboardEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Skip("requires two isolated local profiles")
	}
	for _, mode := range []string{"late", "initially-suspended", "other-host", "expired", "revoked", "second"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			m := &nearbyMultiRun{t: t, ctx: ctx}
			t.Cleanup(m.save)
			m.coldCopy(mode)
		})
	}
}

func (m *nearbyMultiRun) coldCopy(mode string) {
	ctx, dir := m.ctx, m.t.TempDir()
	src, dst := m.startIn("sender", dir), m.start("receiver")
	m.pair(src, dst)
	recopy := func(epoch string, seq uint64) api.Observation {
		body := []byte("same synthetic text")
		if seq == 3 {
			// A change in the same epoch needs a different clipboard value.
			body = []byte("second synthetic change")
		}
		h, err := src.ImportContent(ctx, api.ContentInput{Representations: []api.RepresentationInput{{
			MIME: engine.MimeText, Size: int64(len(body)), Reader: bytes.NewReader(body),
		}}})
		m.check("stage new copy", err)
		return api.Observation{Epoch: epoch, Sequence: seq, Mode: api.ObserveChange, LeaseID: h.LeaseID}
	}
	settle := func(o api.Observation, res api.ObservationResult, err error) {
		m.check("observe copy", err)
		m.check("release copy", src.ReleaseContent(ctx, o.LeaseID))
		if res.HistoryID == "" {
			m.t.Fatal("missing local copy")
		}
		if res.OperationID != "" {
			m.wait("send finished", func() bool {
				op, err := src.GetOperation(ctx, res.OperationID)
				m.check("send result", err)
				return op.Done()
			})
		}
	}
	send := func(o api.Observation) {
		res, err := src.ObserveClipboard(ctx, o)
		settle(o, res, err)
	}
	send(recopy("sender", 2))
	m.check("close sender", src.Close(ctx))
	src.Engine = nil
	m.wait("sender disconnected", func() bool { return m.binding(dst, src) == api.Disconnected })
	m.check("hold receiver offline", dst.SetRuntimeState(ctx, api.RuntimeSuspended))
	opts := nearbyProfile(dir)
	if mode != "other-host" {
		opts.LocalDeviceInfo = api.DeviceInfo{OS: api.DeviceOSAndroid, Kind: api.DeviceKindPhone}
	}
	e, err := engine.New(ctx, opts)
	m.check("reopen previous profile", err)
	src.Engine = e
	if mode == "initially-suspended" {
		m.check("start offline", src.SetRuntimeState(ctx, api.RuntimeSuspended))
	}
	start := time.Now()
	m.check("start sender", src.Start(ctx))
	state, err := src.GetState(ctx)
	m.check("read identity", err)
	if state.Self.ID != src.id {
		m.t.Fatal("changed identity")
	}
	_, err = src.ObserveClipboard(ctx, api.Observation{Epoch: "cold", Sequence: 1, Mode: api.ObserveBaseline})
	m.check("restart baseline", err)
	if mode == "initially-suspended" {
		time.Sleep(200 * time.Millisecond)
		m.check("activate sender", src.SetRuntimeState(ctx, api.RuntimeActive))
	}
	connected := func() bool { return m.binding(src, dst) == api.Connected && m.binding(dst, src) == api.Connected }
	local, remote := 2, 1
	if mode == "second" {
		m.check("early receiver", dst.SetRuntimeState(ctx, api.RuntimeActive))
		m.wait("first authentication", connected)
		send(recopy("cold", 2))
		m.check("receiver leaves", dst.SetRuntimeState(ctx, api.RuntimeSuspended))
		m.wait("receiver disconnected", func() bool { return m.binding(src, dst) == api.Disconnected })
		local, remote = 3, 2
	}
	if mode == "expired" {
		time.Sleep(1650 * time.Millisecond)
	}
	o := recopy("cold", uint64(local))
	before := time.Now()
	done := make(chan struct{})
	var res api.ObservationResult
	var obsErr error
	go func() {
		defer close(done)
		res, obsErr = src.ObserveClipboard(ctx, o)
	}()
	time.Sleep(800 * time.Millisecond)
	if mode == "second" {
		// Prove the second change settled before the original deadline,
		// independently of how long rediscovery takes after activation.
		select {
		case <-done:
			if time.Since(start) >= 1500*time.Millisecond {
				m.t.Error("second copy missed the observation window")
			}
		default:
			m.t.Error("second copy waited for discovery")
		}
	}
	if mode == "revoked" {
		m.unpair(src, dst)
	}
	m.check("receiver returns", dst.SetRuntimeState(ctx, api.RuntimeActive))
	if mode == "revoked" {
		m.pair(src, dst)
	}
	m.wait("authentication after restart", connected)
	m.record("mode=%s startup_ms=%d connected_after_copy_ms=%d", mode, before.Sub(start).Milliseconds(), time.Since(before).Milliseconds())
	select {
	case <-done:
		settle(o, res, obsErr)
	case <-time.After(3 * time.Second):
		m.t.Fatal("copy did not settle")
	}
	if mode == "late" || mode == "initially-suspended" {
		remote = 2
	}
	time.Sleep(2 * time.Second)
	sh, err := src.ListHistory(ctx, api.ListHistoryRequest{})
	m.check("sender history", err)
	rh, err := dst.ListHistory(ctx, api.ListHistoryRequest{})
	m.check("receiver history", err)
	rows, err := dst.ListReceived(ctx)
	m.check("receiver commits", err)
	sent := 0
	for _, r := range sh.Items {
		for _, target := range r.SyncTargets {
			if target.TargetID != string(dst.id) || target.TransportRoute != api.RouteLANDirect || target.ReceiptStage != api.ReceiptStageRemoteReceived || target.State != api.TargetSent {
				m.t.Fatal("unexpected target")
			}
			sent++
		}
	}
	m.record("local=%d targets=%d remote=%d receipts=%d", len(sh.Items), sent, len(rh.Items), len(rows))
	if len(sh.Items) != local || sent != remote || len(rh.Items) != remote || len(rows) != remote {
		m.t.Fatal("unexpected cold copy counts")
	}
}
