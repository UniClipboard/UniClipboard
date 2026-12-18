package engine_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

// Run on an isolated multicast link. Each run pairs six fresh local Engines.
//
//	UNIC_LAN_E2E=1 UNIC_NEARBY_MULTI_E2E=1 go test -count=1 -timeout=6m -artifacts -v ./engine -run '^TestNearbyMultiEndToEnd$'
func TestNearbyMultiEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_MULTI_E2E") != "1" {
		t.Skip("requires UNIC_LAN_E2E=1 and UNIC_NEARBY_MULTI_E2E=1")
	}
	if os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Skip("the six-Engine fixture runs in one process")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	m := &nearbyMultiRun{t: t, ctx: ctx}
	t.Cleanup(m.save)
	m.record("engines=6 setup_and_run_timeout_s=240 step_timeout_s=20 duplicate_window_ms=1000")
	hub := m.start("hub")
	a, b, c, d, e := m.start("a"), m.start("b"), m.start("c"), m.start("d"), m.start("e")
	for _, peer := range []*nearbyMultiPeer{a, b, c, d, e} {
		m.pair(hub, peer)
	}

	// Four pulls must reach the body barrier on distinct receivers before
	// either overflow probe. A registered target alone cannot prove admission.
	batch := hub.source(t, "batch", true)
	forward := m.send(hub, "forward", batch.input(), "", a, b, c, d)
	m.held(forward, batch)
	discard := m.receiving(d, hub)
	m.record("forward_accepted=4 blocked_reads=%d", batch.active.Load())

	out := hub.source(t, "outbound", false)
	full := m.send(hub, "out-full", out.input(), "", e)
	m.finish(full, e, api.CodeResourceExhausted)
	out.check(t, 0, 0)
	reverse := d.source(t, "reverse", true)
	back := m.send(d, "reverse", reverse.input(), "", hub)
	m.held(back, reverse)
	in := b.source(t, "inbound", false)
	busy := m.send(b, "in-full", in.input(), "", hub)
	m.finish(busy, hub, api.CodeResourceExhausted)
	in.check(t, 0, 0)
	m.held(forward, batch)
	m.held(back, reverse)
	m.record("outbound_busy=1 inbound_busy=1 rejected_reads=0 concurrent_reverse=1")

	// One text recipient will finish the file and the other will discard it.
	// Both use simulated host callbacks without accessing the system clipboard.
	m.text(hub, a, d)
	m.held(forward, batch)
	m.held(back, reverse)
	m.record("text_received_and_applied=2 shared_sequence=true token_echoes_blocked=2 stalled_pulls=5")

	m.check("discard one receive", d.DiscardReceive(ctx, discard))
	m.wait("one stopped pull", func() bool {
		op := m.operation(forward)
		for _, dst := range op.Targets {
			if dst.PeerID == d.id && dst.State == api.TargetFailed {
				if dst.Error == nil || dst.Error.Code != api.CodeCancelled || dst.ReceiptStage != "" {
					t.Fatal("discard did not report cancellation without a receipt")
				}
				return batch.active.Load() == 3
			}
		}
		return false
	})
	stopped, err := d.GetOperation(ctx, discard)
	m.check("discarded receive", err)
	if stopped.Receive == nil || stopped.Receive.State != api.ReceiveDiscarded || !stopped.Done() {
		t.Fatal("cancelled receive was not discarded")
	}
	// Reuse each freed slot from the original history record while the other
	// three pulls are still paused. A fresh submission would mask lost state.
	m.finish(m.send(hub, "out-retry", api.ContentInput{}, full.history, e), nil, "")
	m.held(back, reverse)
	reverse.release()
	m.finish(back, nil, "")
	m.finish(m.send(b, "in-retry", api.ContentInput{}, busy.history, hub), nil, "")
	if batch.active.Load() != 3 {
		t.Fatal("unrelated pulls did not survive cancellation and slot reuse")
	}
	m.record("discarded=1 surviving_pulls=3 outgoing_slot_reused=1 incoming_slot_reused=1")
	batch.release()
	m.finish(forward, d, api.CodeCancelled)
	batch.check(t, 4, 3)
	reverse.check(t, 1, 1)
	in.check(t, 1, 1)
	out.check(t, 1, 1)

	// Keep the grant. A history send must expose both the offline failure
	// and the online receipt without redelivering to the previous recipient.
	state, err := e.GetState(ctx)
	m.check("receiver settings", err)
	settings := state.Settings.Value
	settings.Sync.LanDirect.Enabled = false
	_, err = e.UpdateSettings(ctx, engine.UpdateSettingsRequest{ExpectedRevision: state.Settings.Revision, Value: settings})
	m.check("take one LAN endpoint offline", err)
	m.wait("retained offline grant", func() bool { return m.binding(hub, e) == api.Disconnected })
	m.finish(m.send(hub, "mixed", api.ContentInput{}, full.history, b, e), e, api.CodeLANUnreachable)
	out.check(t, 2, 2)
	m.record("history_targets=2 online_received=1 offline_unreachable=1")

	until := time.Now().Add(time.Second)
	for {
		m.verify(hub, nearbyMultiCounts{sends: 5, starts: 10, history: 5}, reverse, in)
		m.verify(a, nearbyMultiCounts{history: 2, texts: 1}, batch)
		m.verify(b, nearbyMultiCounts{sends: 2, starts: 2, history: 3}, batch, out)
		m.verify(c, nearbyMultiCounts{history: 1}, batch)
		m.verify(d, nearbyMultiCounts{sends: 1, starts: 1, history: 2, texts: 1, discarded: 1})
		m.verify(e, nearbyMultiCounts{history: 1}, out)
		if !time.Now().Before(until) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("interrupted duplicate observation")
		case <-time.After(100 * time.Millisecond):
		}
	}
	m.record("queue_starts=13 file_commits=7 ordinary_receipts=2 duplicate_commits=0")
}

type nearbyMultiRun struct {
	t   *testing.T
	ctx context.Context
	log strings.Builder
}

func (m *nearbyMultiRun) record(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	m.t.Log(line)
	fmt.Fprintln(&m.log, line)
}

func (m *nearbyMultiRun) save() {
	if dir := m.t.ArtifactDir(); dir != "" {
		fmt.Fprintf(&m.log, "failed=%t\n", m.t.Failed())
		if os.WriteFile(filepath.Join(dir, "multi.log"), []byte(m.log.String()), 0o600) != nil {
			m.t.Error("write multi-peer evidence")
		}
	}
}

func (m *nearbyMultiRun) check(stage string, err error) {
	m.t.Helper()
	if err == nil {
		return
	}
	if sdk, ok := errors.AsType[*engine.Error](err); ok {
		m.t.Fatalf("%s code=%s", stage, sdk.Code)
	}
	m.t.Fatalf("%s failed (%T)", stage, err)
}

func (m *nearbyMultiRun) wait(stage string, done func() bool) {
	m.t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for !done() {
		select {
		case <-m.ctx.Done():
			m.t.Fatalf("run interrupted during %s", stage)
		case <-deadline.C:
			m.t.Fatalf("timeout waiting for %s", stage)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

type nearbyMultiPeer struct {
	*engine.Engine
	id              api.DeviceID
	role, inbox     string
	starts, adopted atomic.Int32
	sources         sync.Map
}

func (m *nearbyMultiRun) start(role string) *nearbyMultiPeer {
	p := &nearbyMultiPeer{role: role}
	opts := engine.Options{DataDir: m.t.TempDir(), HostCapabilities: api.HostCapabilities{
		ReadFormats: []string{engine.MimeText}, WriteFormats: []string{engine.MimeText},
		ReadFiles: true, WriteFiles: true, Observe: api.AbilityAvailable, Apply: api.AbilityAvailable,
	}}
	p.inbox = configureNearbyInbox(m.t, &opts)
	resolve, destination := opts.ResolveFileRef, opts.LANDirectDestination
	opts.ResolveFileRef = func(ref string) api.FileSource {
		if src, ok := p.sources.Load(ref); ok {
			return src.(*nearbyMultiSource)
		}
		return resolve(ref)
	}
	opts.LANDirectDestination = func() (api.LANDirectDestination, error) {
		dest, err := destination()
		adopt := dest.Adopt
		dest.Adopt = func(path string, tree bool) (api.PersistentFileSource, error) {
			p.adopted.Add(1)
			return adopt(path, tree)
		}
		return dest, err
	}
	opts.Diagnostics = func(_ context.Context, d api.DiagnosticRecord) {
		if d.Stage == "send_queue" && d.Result == "started" {
			p.starts.Add(1)
		}
	}
	e, err := engine.New(m.ctx, opts)
	m.check("create isolated engine", err)
	p.Engine = e
	m.t.Cleanup(func() {
		if e.Close(context.Background()) != nil {
			m.t.Errorf("close engine %s", role)
		}
	})
	m.check("start isolated engine", e.Start(m.ctx))
	backends, err := e.ListSyncBackends(m.ctx)
	m.check("list plugins", err)
	state, err := e.GetState(m.ctx)
	m.check("initial state", err)
	p.id = state.Self.ID
	if p.id == "" || len(backends) != 0 || len(state.Devices) != 0 || len(state.Operations) != 0 {
		m.t.Fatal("expected a fresh identity without plugins or devices")
	}
	_, err = e.ObserveClipboard(m.ctx, api.Observation{Mode: api.ObserveBaseline, Epoch: role, Sequence: 1})
	m.check("empty host baseline", err)
	return p
}

// The two-endpoint driver owns the lifetime of both Engines. Here only the
// discovery windows rotate. Earlier approved sessions must remain usable.
func (m *nearbyMultiRun) pair(left, right *nearbyMultiPeer) {
	ends := [2]*nearbyMultiPeer{left, right}
	var windows [2]string
	call := func(i int, action, handle string) api.NearbyState {
		state, err := ends[i].Nearby(m.ctx, api.NearbyRequest{Window: windows[i], Action: action, Handle: handle})
		m.check("pair "+right.role+" "+action, err)
		switch state.Status {
		case "denied", "duplicate", "failed", "expired":
			m.t.Fatalf("pair %s status=%s", right.role, state.Status)
		}
		return state
	}
	for i := range ends {
		windows[i] = call(i, "open", "").Window
	}
	var handle string
	m.wait("discover "+right.role, func() bool {
		a, b := call(0, "status", ""), call(1, "status", "")
		if a.Label == "" || b.Label == "" {
			return false
		}
		if a.Label == b.Label {
			m.t.Fatal("ambiguous pairing labels")
		}
		for _, candidate := range a.Peers {
			if candidate.Label == b.Label {
				if handle != "" {
					m.t.Fatal("ambiguous discovery result")
				}
				handle = candidate.Handle
			}
		}
		return handle != ""
	})
	call(0, "select", handle)
	var pending [2]api.Device
	for i, p := range ends {
		id := string(ends[1-i].id)
		m.wait("bilateral review "+right.role, func() bool {
			state := call(i, "status", "")
			if state.Status == "connected" {
				m.t.Fatal("connection before mutual approval")
			}
			if state.Status != "review" {
				return false
			}
			if state.PeerID != id {
				m.t.Fatal("unexpected identity in review")
			}
			list, err := p.ListDevices(m.ctx)
			m.check("pending devices", err)
			for _, dev := range list {
				if dev.ID == id && dev.LANRequestID != "" {
					if dev.Trust != api.DeviceTrustPending || dev.Fingerprint == "" || len(dev.Bindings) != 1 || dev.Bindings[0].InstanceID != api.LANInstance {
						m.t.Fatal("expected one pending independent grant")
					}
					pending[i] = dev
					return true
				}
			}
			return false
		})
	}
	if pending[0].Fingerprint != pending[1].Fingerprint {
		m.t.Fatal("pairing fingerprint mismatch")
	}
	for i, dev := range pending {
		b := dev.Bindings[0]
		m.check("approve LAN peer", ends[i].DecideLAN(m.ctx, api.LANDecision{
			RequestID: dev.LANRequestID, Action: "allow",
			Approval: api.ApproveDeviceRequest{
				ID: dev.ID, ExpectedRevision: dev.Revision, ExpectedFingerprint: dev.Fingerprint,
				Bindings: []api.BindingRequest{{ID: b.ID, ExpectedRevision: b.Revision}},
			},
		}))
	}
	m.wait("pair "+right.role, func() bool {
		return call(0, "status", "").Status == "connected" && call(1, "status", "").Status == "connected"
	})
	for i := range ends {
		call(i, "close", "")
	}
	m.wait("approved primary "+right.role, func() bool {
		return m.binding(left, right) == api.Connected && m.binding(right, left) == api.Connected
	})
	m.record("peer=%s approvals=2 plugins=0 windows_closed=true", right.role)
}

func (m *nearbyMultiRun) binding(from, to *nearbyMultiPeer) api.Connection {
	dev, err := from.GetDevice(m.ctx, string(to.id))
	m.check("read independent binding", err)
	if dev.Trust != api.DeviceTrustTrusted || len(dev.Bindings) != 1 {
		m.t.Fatal("missing trusted LAN peer")
	}
	b := dev.Bindings[0]
	if b.InstanceID != api.LANInstance || b.State != api.BindingAuthorized || !b.SyncEnabled {
		m.t.Fatal("LAN grant changed")
	}
	return b.Connection
}

// Use one small batch request per recipient, above the fixture's 64-byte
// limit. Pause the first real read, never an Open used for metadata checks.
type nearbyMultiSource struct {
	name          string
	data          []byte
	ready         chan struct{}
	release       func()
	active, pulls atomic.Int32
	read          atomic.Int64
}

func (p *nearbyMultiPeer) source(t *testing.T, name string, pause bool) *nearbyMultiSource {
	s := &nearbyMultiSource{name: name, data: nearbyPayload(name, 128<<10), ready: make(chan struct{})}
	s.release = sync.OnceFunc(func() { close(s.ready) })
	t.Cleanup(s.release)
	if !pause {
		s.release()
	}
	p.sources.Store(s.PersistentRef(), s)
	return s
}

func (s *nearbyMultiSource) input() api.ContentInput {
	return api.ContentInput{Files: []api.FileInput{{Name: s.name, Size: int64(len(s.data)), Source: s}}}
}

func (s *nearbyMultiSource) PersistentRef() string { return "multi-" + s.name }

func (s *nearbyMultiSource) Open(ctx context.Context) (io.ReadCloser, api.FileMeta, error) {
	size := int64(len(s.data))
	reader := nearbyMultiReader{ctx, s}
	return nearbyMultiHandle{io.NewSectionReader(reader, 0, size)}, api.FileMeta{Size: size, Version: "1"}, nil
}

type nearbyMultiHandle struct{ *io.SectionReader }

func (nearbyMultiHandle) Close() error { return nil }

type nearbyMultiReader struct {
	ctx context.Context
	src *nearbyMultiSource
}

func (r nearbyMultiReader) ReadAt(buf []byte, offset int64) (int, error) {
	s := r.src
	if offset == 0 {
		s.pulls.Add(1)
		s.active.Add(1)
		defer s.active.Add(-1)
		select {
		case <-s.ready:
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		}
	}
	n, err := bytes.NewReader(s.data).ReadAt(buf, offset)
	s.read.Add(int64(n))
	return n, err
}

func (s *nearbyMultiSource) check(t *testing.T, pulls int32, delivered int64) {
	t.Helper()
	if s.active.Load() != 0 || s.pulls.Load() != pulls || s.read.Load() != delivered*int64(len(s.data)) {
		t.Fatalf("source=%s active=%d pulls=%d bytes=%d", s.name, s.active.Load(), s.pulls.Load(), s.read.Load())
	}
}

type nearbyMultiSend struct {
	name    string
	from    *nearbyMultiPeer
	to      []*nearbyMultiPeer
	op      api.OperationID
	history api.HistoryID
}

func (m *nearbyMultiRun) send(from *nearbyMultiPeer, name string, input api.ContentInput, history api.HistoryID, to ...*nearbyMultiPeer) nearbyMultiSend {
	ids := make([]api.DeviceID, len(to))
	for i, dst := range to {
		ids[i] = dst.id
	}
	var lease api.LeaseID
	if history == "" {
		h, err := from.ImportContent(m.ctx, input)
		m.check("import "+name, err)
		lease = h.LeaseID
		defer func() { m.check("release "+name, from.ReleaseContent(m.ctx, lease)) }()
	}
	submit := func() engine.SubmissionResult {
		var r engine.SubmissionResult
		var err error
		if history != "" {
			r, err = from.SendHistory(m.ctx, api.SendHistoryRequest{RequestID: api.RequestID(name), HistoryID: history, DeviceIDs: ids})
		} else {
			r, err = from.CommitContent(m.ctx, api.CommitRequest{RequestID: api.RequestID(name), LeaseID: lease, DeviceIDs: ids})
		}
		m.check("submit "+name, err)
		if r.Phase != api.SubmissionCommitted || r.SyncDisposition != api.SyncQueued || r.OperationID == "" || r.HistoryID == "" || history != "" && r.HistoryID != history {
			m.t.Fatalf("submission=%s phase=%s sync=%s", name, r.Phase, r.SyncDisposition)
		}
		return r
	}
	first, replay := submit(), submit()
	if first.HistoryID != replay.HistoryID || first.OperationID != replay.OperationID {
		m.t.Fatalf("duplicate submission changed %s", name)
	}
	return nearbyMultiSend{name, from, to, first.OperationID, first.HistoryID}
}

func (m *nearbyMultiRun) operation(s nearbyMultiSend) engine.Operation {
	op, err := s.from.GetOperation(m.ctx, s.op)
	m.check("operation "+s.name, err)
	if op.Kind != api.OperationSend || op.HistoryID != s.history || len(op.Targets) != len(s.to) {
		m.t.Fatalf("send=%s targets=%d want=%d", s.name, len(op.Targets), len(s.to))
	}
	selected := make(map[api.DeviceID]bool, len(s.to))
	for _, peer := range s.to {
		selected[peer.id] = true
	}
	for _, dst := range op.Targets {
		if dst.BackendID != api.LANInstance || dst.TargetKind != api.TargetDevice || dst.TargetID != string(dst.PeerID) || !selected[dst.PeerID] {
			m.t.Fatalf("duplicate or unselected target for %s", s.name)
		}
		delete(selected, dst.PeerID)
	}
	return op
}

func (m *nearbyMultiRun) receiving(p, from *nearbyMultiPeer) api.OperationID {
	state, err := p.GetState(m.ctx)
	m.check("receive state", err)
	var id api.OperationID
	for _, op := range state.Operations {
		if op.Kind != api.OperationReceive || op.Done() {
			continue
		}
		r := op.Receive
		if id != "" || r == nil || r.State != api.ReceiveReceiving || r.FileCount != 1 || r.PeerID != from.id ||
			r.BackendID != api.LANInstance || r.TransportRoute != api.RouteLANDirect || r.Progress.BytesReceived != 0 {
			m.t.Fatalf("peer=%s unexpected active receive", p.role)
		}
		id = op.ID
	}
	if id == "" {
		m.t.Fatalf("peer=%s no admitted receive", p.role)
	}
	return id
}

func (m *nearbyMultiRun) held(s nearbyMultiSend, src *nearbyMultiSource) {
	want := int32(len(s.to))
	m.wait(s.name+" admitted pulls", func() bool {
		op := m.operation(s)
		if op.Done() || src.pulls.Load() > want || src.read.Load() != 0 {
			m.t.Fatalf("send=%s outcome=%s pulls=%d bytes=%d", s.name, op.Outcome, src.pulls.Load(), src.read.Load())
		}
		for _, dst := range op.Targets {
			if dst.Error != nil {
				m.t.Fatalf("send=%s code=%s before barrier", s.name, dst.Error.Code)
			}
			if dst.State != api.TargetSending || dst.TransportRoute != api.RouteLANDirect || dst.ReceiptStage != "" {
				return false
			}
		}
		return src.active.Load() == want
	})
	for _, peer := range s.to {
		m.receiving(peer, s.from)
	}
}

// Every request has at most one deliberately failing peer. Check each
// terminal target as well as the asynchronously persisted history summary.
func (m *nearbyMultiRun) finish(s nearbyMultiSend, failed *nearbyMultiPeer, code api.Code) {
	want := api.OutcomeSuccess
	if failed != nil {
		want = api.OutcomePartial
		if len(s.to) == 1 {
			want = api.OutcomeFailed
		}
	}
	m.wait(s.name+" receipt and history", func() bool {
		op := m.operation(s)
		if !op.Done() {
			return false
		}
		item, err := s.from.GetItem(m.ctx, s.history)
		m.check("read history "+s.name, err)
		if len(item.SyncTargets) != len(s.to) {
			return false
		}
		for _, dst := range op.Targets {
			var got api.Code
			if dst.Error != nil {
				got = dst.Error.Code
			}
			if dst.TransportRoute != api.RouteLANDirect {
				m.t.Fatalf("send=%s unexpected route=%s", s.name, dst.TransportRoute)
			}
			if failed != nil && dst.PeerID == failed.id {
				if dst.State != api.TargetFailed || got != code || dst.ReceiptStage != "" {
					m.t.Fatalf("send=%s expected=%s state=%s code=%s receipt=%s", s.name, code, dst.State, got, dst.ReceiptStage)
				}
			} else if dst.State != api.TargetSent || dst.ReceiptStage != api.ReceiptStageRemoteReceived || dst.Error != nil {
				m.t.Fatalf("send=%s missing receipt state=%s code=%s", s.name, dst.State, got)
			}
			matched := false
			for _, saved := range item.SyncTargets {
				if saved.TargetID == dst.TargetID && saved.TargetKind == dst.TargetKind && saved.BackendID == dst.BackendID &&
					saved.TransportRoute == dst.TransportRoute && saved.State == dst.State && saved.ErrorCode == got && saved.ReceiptStage == dst.ReceiptStage {
					matched = true
				}
			}
			if !matched {
				return false
			}
		}
		if op.Outcome != want {
			m.t.Fatalf("send=%s outcome=%s want=%s", s.name, op.Outcome, want)
		}
		return true
	})
	m.record("send=%s targets=%d outcome=%s failure_code=%s", s.name, len(s.to), want, code)
}

func (m *nearbyMultiRun) text(from, first, second *nearbyMultiPeer) {
	const body = "short parallel control"
	input := api.ContentInput{Representations: []api.RepresentationInput{{
		MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body),
	}}}
	started := time.Now()
	m.finish(m.send(from, "text", input, "", first, second), nil, "")
	m.record("text_targets=2 receipt_and_history_us=%d poll_ms=25", time.Since(started).Microseconds())
	seq := m.applyText(from, first, body)
	if m.applyText(from, second, body) != seq {
		m.t.Fatal("one text submission used different send sequences")
	}
}

func (m *nearbyMultiRun) applyText(from, to *nearbyMultiPeer, body string) uint64 {
	rows, err := to.ListReceived(m.ctx)
	m.check("ordinary receipts", err)
	if len(rows) != 1 || rows[0].PeerID != from.id || rows[0].SendSeq == 0 || rows[0].SendIntent != "explicit" ||
		len(rows[0].Content.Parts) != 1 || rows[0].Content.Parts[0].MIME != engine.MimeText {
		m.t.Fatal("expected one sequenced text receipt")
	}
	ticket, err := to.BeginApply(m.ctx, api.ApplyRequest{
		ReceiptID: rows[0].ReceiptID, ExpectedEpoch: to.role, ExpectedSequence: 1, Automatic: true,
	})
	m.check("begin simulated apply", err)
	defer func() { m.check("release text", to.ReleaseContent(m.ctx, ticket.LeaseID)) }()
	r, err := to.ReadContent(m.ctx, ticket.LeaseID, rows[0].Content.Parts[0].ID)
	m.check("open synthetic text", err)
	data, err := io.ReadAll(io.LimitReader(r, int64(len(body)+1)))
	m.check("close synthetic text", r.Close())
	m.check("read synthetic text", err)
	if string(data) != body {
		m.t.Fatal("short text mismatch")
	}
	echo, err := to.ObserveClipboard(m.ctx, api.Observation{
		Mode: api.ObserveChange, Epoch: to.role, Sequence: 2, LeaseID: ticket.LeaseID, AppliedToken: ticket.Token,
	})
	m.check("simulate host read-back", err)
	if echo.Disposition != api.DispEcho || echo.HistoryID != "" || echo.OperationID != "" {
		m.t.Fatal("the simulated host write echoed")
	}
	m.check("complete simulated apply", to.ReportApplyResult(m.ctx, api.ApplyResult{
		Token: ticket.Token, Outcome: api.ApplyOutcomeApplied, BaselineLeaseID: ticket.LeaseID, Epoch: to.role, Sequence: 3,
	}))
	return rows[0].SendSeq
}

type nearbyMultiCounts struct {
	sends, starts, history, texts, discarded int
}

func (m *nearbyMultiRun) verify(p *nearbyMultiPeer, want nearbyMultiCounts, files ...*nearbyMultiSource) {
	m.t.Helper()
	state, err := p.GetState(m.ctx)
	m.check("final state "+p.role, err)
	page, err := p.ListHistory(m.ctx, api.ListHistoryRequest{Limit: 20})
	m.check("final history "+p.role, err)
	entries, err := os.ReadDir(p.inbox)
	m.check("final inbox "+p.role, err)
	var stages int
	for _, entry := range entries {
		if nearbyOwnedStage(p.inbox, entry) {
			stages++
		}
	}
	var operations, committed, dropped int
	for _, op := range state.Operations {
		if !op.Done() {
			m.t.Fatalf("peer=%s unfinished operation", p.role)
		}
		switch op.Kind {
		case api.OperationSend:
			operations++
		case api.OperationReceive:
			r := op.Receive
			if r == nil || r.TransportRoute != api.RouteLANDirect || r.BackendID != api.LANInstance {
				m.t.Fatalf("peer=%s unexpected receive route", p.role)
			}
			switch r.State {
			case api.ReceiveCommitted:
				committed++
			case api.ReceiveDiscarded:
				dropped++
			default:
				m.t.Fatalf("peer=%s unexpected receive state=%s", p.role, r.State)
			}
		}
	}
	got := nearbyMultiCounts{sends: operations, starts: int(p.starts.Load()), history: len(page.Items), texts: len(state.Received), discarded: dropped}
	if got != want || committed != len(files)+want.texts || page.NextCursor != "" || len(entries)-stages != len(files) || stages != want.discarded ||
		int(p.adopted.Load()) != len(files) || state.ActiveApply != nil {
		m.t.Fatalf("peer=%s counts=%+v want=%+v committed=%d roots=%d staged=%d adopted=%d", p.role, got, want, committed, len(entries)-stages, stages, p.adopted.Load())
	}
	if want.texts == 1 && state.Received[0].ApplyState != api.ApplyApplied {
		m.t.Fatal("a later file displaced the text apply result")
	}
	for _, file := range files {
		got, err := os.ReadFile(filepath.Join(p.inbox, file.name))
		if err != nil || !bytes.Equal(got, file.data) {
			m.t.Fatalf("peer=%s missing or incorrect published file", p.role)
		}
	}
}
