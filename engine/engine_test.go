package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/rendezvous"
	"github.com/uniclipboard/unic/internal/rendezvous/rvtest"
)

// fakeNet is a loopback network. Its address stays the same across listens.
type fakeNet struct {
	mu         sync.Mutex
	addr       string
	ln         net.Listener
	startErr   error
	startBlock chan struct{} // if set, Start waits for it
	closeBlock chan struct{} // if set, Close waits for it
	started    int
	closed     int
}

func newFakeNet(t *testing.T) *fakeNet {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeNet{ln: ln, addr: ln.Addr().String()}
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.ln != nil {
			_ = f.ln.Close()
		}
	})
	return f
}

func (f *fakeNet) Listen(context.Context) (net.Listener, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ln != nil {
		ln := f.ln
		f.ln = nil
		return ln, nil
	}
	return net.Listen("tcp", f.addr)
}

func (f *fakeNet) Dial(ctx context.Context, a string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", a)
}

func (f *fakeNet) Addr() string { return f.addr }

func (f *fakeNet) Binding(addr string) ([]byte, error) { return []byte("fake\x00" + addr), nil }

func (f *fakeNet) Start() error {
	f.mu.Lock()
	f.started++
	b, err := f.startBlock, f.startErr
	f.mu.Unlock()
	if b != nil {
		<-b
	}
	return err
}

func (f *fakeNet) Close() error {
	f.mu.Lock()
	b := f.closeBlock
	f.mu.Unlock()
	if b != nil {
		<-b
	}
	f.mu.Lock()
	f.closed++
	f.mu.Unlock()
	return nil
}

type node struct {
	e   *Engine
	net *fakeNet
	dir string
}

func newOpts(t *testing.T, dir string) (Options, *fakeNet) {
	f := newFakeNet(t)
	return Options{DataDir: dir, Plugins: []api.PluginInstance{{Plugin: tailcat.NewOn(f), Builtin: true}}}, f
}

func newNode(t *testing.T, rv *rvtest.Server) node {
	t.Helper()
	dir := t.TempDir()
	opts, f := newOpts(t, dir)
	if rv != nil {
		opts.rendezvous = &rendezvous.Client{URL: rv.URL, HTTP: rv.Client()}
	}
	e, err := New(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	return node{e, f, dir}
}

func start(t *testing.T, n node) {
	t.Helper()
	if err := n.e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func code(err error) api.Code {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Code
	}
	return ""
}

func state(t *testing.T, e *Engine) State {
	t.Helper()
	s, err := e.GetState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var bg = context.Background()

// ---- lifecycle ----

func TestLifecycle(t *testing.T) {
	n := newNode(t, nil)
	if s := state(t, n.e); s.Lifecycle != api.LifecycleCreated || s.Self.ID == "" {
		t.Fatalf("state = %+v", s)
	}
	start(t, n)
	if got := code(n.e.Start(bg)); got != api.CodeInvalidState {
		t.Fatalf("second Start: %q", got)
	}
	if s := state(t, n.e); s.Lifecycle != api.LifecycleRunning {
		t.Fatalf("lifecycle = %s", s.Lifecycle)
	}
	for i := 0; i < 2; i++ {
		if err := n.e.Stop(bg); err != nil {
			t.Fatal(err)
		}
	}
	if s := state(t, n.e); s.Lifecycle != api.LifecycleStopped {
		t.Fatalf("lifecycle = %s", s.Lifecycle)
	}
	// Stop only suspends the listener; the tunnel goes down with the plugin.
	if n.net.closed != 0 {
		t.Fatalf("transport closed %d times by Stop", n.net.closed)
	}
	if got := code(n.e.Start(bg)); got != api.CodeInvalidState {
		t.Fatalf("Start after Stop: %q", got)
	}
	if _, err := n.e.ListDevices(bg); err != nil {
		t.Fatalf("queries work after Stop: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := n.e.Close(bg); err != nil {
			t.Fatal(err)
		}
	}
	if n.net.closed != 1 {
		t.Fatalf("transport closed %d times by Close", n.net.closed)
	}
	if got := code(func() error { _, err := n.e.GetState(bg); return err }()); got != api.CodeClosed {
		t.Fatalf("after Close: %q", got)
	}
	if err := n.e.Stop(bg); err != nil {
		t.Fatalf("Stop after Close: %v", err)
	}
}

func TestStoppedEngineRejectsSettingsAndCapabilitiesMutation(t *testing.T) {
	n := newNode(t, nil)

	// Created allows configuration and host capability mutations.
	s := state(t, n.e).Settings
	s.Value.DeviceName = "before-start"
	s, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value})
	if err != nil {
		t.Fatalf("UpdateSettings in created: %v", err)
	}
	if err := n.e.UpdateHostCapabilities(bg, api.HostCapabilities{ReadFormats: []string{MimeText}}); err != nil {
		t.Fatalf("UpdateHostCapabilities in created: %v", err)
	}

	// Running allows both as well.
	start(t, n)
	s.Value.DeviceName = "while-running"
	s, err = n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value})
	if err != nil {
		t.Fatalf("UpdateSettings in running: %v", err)
	}

	if err := n.e.Stop(bg); err != nil {
		t.Fatal(err)
	}
	revBefore := state(t, n.e).Settings.Revision

	// Stopped must reject settings and capability mutations without advancing revision.
	s.Value.DeviceName = "after-stop"
	if _, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value}); code(err) != api.CodeInvalidState {
		t.Fatalf("UpdateSettings after Stop = %v, want invalid_state", err)
	}
	if after := state(t, n.e).Settings; after.Revision != revBefore || after.Value.DeviceName != "while-running" {
		t.Fatalf("settings mutated after Stop: got rev=%d name=%q, want rev=%d name=%q", after.Revision, after.Value.DeviceName, revBefore, "while-running")
	}
	if err := n.e.UpdateHostCapabilities(bg, api.HostCapabilities{ReadFormats: []string{MimePNG}}); code(err) != api.CodeInvalidState {
		t.Fatalf("UpdateHostCapabilities after Stop = %v, want invalid_state", err)
	}
}

func TestDataDirIsExclusiveAndFreedByClose(t *testing.T) {
	n := newNode(t, nil)
	opts, _ := newOpts(t, n.dir)
	if _, err := New(bg, opts); code(err) != api.CodeInUse {
		t.Fatalf("second instance on one directory: %v", err)
	}
	if err := n.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	e2, err := New(bg, opts)
	if err != nil {
		t.Fatalf("after Close the directory is free: %v", err)
	}
	_ = e2.Close(bg)
}

func TestIdentityPersistsAndInstanceChanges(t *testing.T) {
	n := newNode(t, nil)
	s1 := state(t, n.e)
	_ = n.e.Close(bg)
	opts, _ := newOpts(t, n.dir)
	e2, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e2.Close(bg) }()
	s2 := state(t, e2)
	if s1.Self != s2.Self {
		t.Fatalf("identity changed: %+v -> %+v", s1.Self, s2.Self)
	}
	if s1.InstanceID == s2.InstanceID {
		t.Fatal("instance id must change with every New")
	}
}

// A network that cannot come up does not fail Start: the backend retries and
// the engine keeps running; nothing of the transport's error text escapes.
func TestStartSurvivesTransportFailure(t *testing.T) {
	n := newNode(t, nil)
	n.net.startErr = errors.New("dial 10.0.0.1: secret-address-text")
	if err := n.e.Start(bg); err != nil {
		t.Fatalf("Start = %v", err)
	}
	if s := state(t, n.e); s.Lifecycle != api.LifecycleRunning {
		t.Fatalf("lifecycle = %s", s.Lifecycle)
	}
	if err := n.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	if n.net.closed != 1 {
		t.Fatal("the transport was not released")
	}
}

func TestNilAndCancelledContext(t *testing.T) {
	n := newNode(t, nil)
	var nilCtx context.Context
	if _, err := n.e.GetState(nilCtx); code(err) != api.CodeInvalidArgument {
		t.Fatalf("nil ctx: %v", err)
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := n.e.GetState(ctx); !errors.Is(err, context.Canceled) || code(err) != api.CodeCancelled {
		t.Fatalf("cancelled ctx: %v", err)
	}
}

// ---- settings and capabilities ----

func TestSettingsCompareAndSwap(t *testing.T) {
	n := newNode(t, nil)
	s0 := state(t, n.e).Settings
	v := s0.Value
	v.DeviceName = "  Desk  "
	got, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s0.Revision, Value: v})
	if err != nil || got.Revision != s0.Revision+1 || got.Value.DeviceName != "Desk" {
		t.Fatalf("update = %+v, %v", got, err)
	}
	if state(t, n.e).Self.Name != "Desk" {
		t.Fatal("name not in effect")
	}
	// Based on a stale revision.
	if _, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s0.Revision, Value: v}); code(err) != api.CodeConflict {
		t.Fatalf("stale update: %v", err)
	}
	// One bad field keeps the whole previous value.
	bad := got.Value
	bad.DeviceName = "Other"
	bad.Limits.MaxFileBytes = -1
	if _, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: got.Revision, Value: bad}); code(err) != api.CodeInvalidArgument {
		t.Fatalf("invalid update: %v", err)
	}
	if cur := state(t, n.e).Settings; !reflect.DeepEqual(cur, got) {
		t.Fatalf("a rejected update changed the settings: %+v", cur)
	}
	// Same value: no new revision.
	same, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: got.Revision, Value: got.Value})
	if err != nil || same.Revision != got.Revision {
		t.Fatalf("no-op update = %+v, %v", same, err)
	}
}

func TestNewRejectsBadOptions(t *testing.T) {
	d := t.TempDir()
	bad := DefaultSettings()
	bad.Limits.MaxTotalBytes = 1 << 40
	for name, o := range map[string]Options{
		"no dir":        {},
		"bad settings":  {DataDir: d, Settings: bad},
		"small storage": {DataDir: d, Resources: api.ResourcePolicy{MaxStoredBytes: 1 << 20}},
		"negative":      {DataDir: d, Resources: api.ResourcePolicy{EventBuffer: -1}},
		"bad mime":      {DataDir: d, HostCapabilities: api.HostCapabilities{ReadFormats: []string{"nonsense"}}},
	} {
		if _, err := New(bg, o); code(err) != api.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A failed New must not leave the directory locked.
	opts, _ := newOpts(t, d)
	e, err := New(bg, opts)
	if err != nil {
		t.Fatalf("directory still locked after failed New: %v", err)
	}
	_ = e.Close(bg)
}

func TestCapabilities(t *testing.T) {
	n := newNode(t, nil)
	c, _ := n.e.GetCapabilities(bg)
	if len(c.Effective.ReadFormats) != 0 || c.Host.Observe != api.AbilityUnsupported {
		t.Fatalf("by default nothing is on: %+v", c)
	}
	if err := n.e.UpdateHostCapabilities(bg, api.HostCapabilities{
		ReadFormats: []string{"Text/Plain", "image/png", "application/x-private"}, WriteFormats: []string{MimeText},
		ReadFiles: true, Observe: api.AbilityAvailable, Apply: api.AbilityPermissionRequired,
	}); err != nil {
		t.Fatal(err)
	}
	c, _ = n.e.GetCapabilities(bg)
	// Not started yet: the host could observe, but the engine will not.
	if c.Effective.Observe != api.AbilityUnavailable || len(c.Effective.ReadFormats) != 0 || !slices.Contains(c.Restrictions, "not_running") {
		t.Fatalf("not running: %+v", c)
	}
	start(t, n)
	c, _ = n.e.GetCapabilities(bg)
	if got := strings.Join(c.Effective.ReadFormats, ","); got != "image/png,text/plain" {
		t.Fatalf("effective read formats = %s", got)
	}
	if c.Effective.Observe != api.AbilityAvailable || c.Effective.Apply != api.AbilityPermissionRequired || len(c.Restrictions) != 0 {
		t.Fatalf("running: %+v", c)
	}
	// Turning images off removes the format, not the others.
	s := state(t, n.e).Settings
	policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Images = false })(&s.Value)
	_, _ = n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value})
	c, _ = n.e.GetCapabilities(bg)
	if got := strings.Join(c.Effective.ReadFormats, ","); got != "text/plain" || !slices.Contains(c.Restrictions, "images_disabled") {
		t.Fatalf("images off: %+v", c)
	}
	// Pausing sync keeps the connections but disables everything.
	s = state(t, n.e).Settings
	s.Value.Sync.Enabled = false
	_, _ = n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value})
	c, _ = n.e.GetCapabilities(bg)
	if len(c.Effective.ReadFormats) != 0 || !slices.Contains(c.Restrictions, "sync_disabled") {
		t.Fatalf("sync off: %+v", c)
	}
}

func TestSnapshotsAreIndependent(t *testing.T) {
	n := newNode(t, nil)
	_ = n.e.UpdateHostCapabilities(bg, api.HostCapabilities{ReadFormats: []string{MimeText}})
	s := state(t, n.e)
	s.Capabilities.Host.ReadFormats[0] = "x/y"
	s.Capabilities.CoreFormats[0] = "x/y"
	s.Devices = append(s.Devices, api.Device{})
	if c, _ := n.e.GetCapabilities(bg); c.Host.ReadFormats[0] != MimeText || c.CoreFormats[0] != MimeText {
		t.Fatal("a caller changed engine state through a returned DTO")
	}
}

func TestSubscribeSnapshotMatchesGetStateJSON(t *testing.T) {
	n := newNode(t, nil)
	check := func(label string) {
		t.Helper()
		gotState, err := n.e.GetState(bg)
		if err != nil {
			t.Fatal(err)
		}
		sub, err := n.e.SubscribeEvents(bg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sub.Close() }()

		gotJSON, err := json.Marshal(gotState)
		if err != nil {
			t.Fatal(err)
		}
		snapJSON, err := json.Marshal(sub.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotJSON, snapJSON) {
			t.Fatalf("%s: JSON mismatch between GetState and SubscribeEvents.Snapshot:\nGetState: %s\nSnapshot: %s", label, gotJSON, snapJSON)
		}
	}
	check("created")
	start(t, n)
	check("running")
}

// ---- pairing ----

// pairTwo makes b pair with a by ticket, then both users approve, as two
// people comparing screens would.
func pairTwo(t *testing.T, a, b node) {
	t.Helper()
	tk, err := a.e.ExportPairingTicket(bg)
	if err != nil {
		t.Fatal(err)
	}
	op, err := b.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "r1", Ticket: tk.Ticket})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, b.e, op, api.PhaseSucceeded)
	approve(t, a, b)
	approve(t, b, a)
	eventually(t, "connected", func() bool { return connected(a, b) })
}

// listedDevice is y's entry in x's device list.
func listedDevice(x, y node) (api.Device, bool) {
	ds, _ := x.e.ListDevices(bg)
	for _, d := range ds {
		if d.ID == string(selfID(y.e)) && len(d.Bindings) > 0 {
			return d, true
		}
	}
	return api.Device{}, false
}

// approve is x's user trusting y after comparing fingerprints and allowing
// the path.
func approve(t *testing.T, x, y node) api.Device {
	t.Helper()
	var d api.Device
	eventually(t, "device listed", func() bool {
		var ok bool
		d, ok = listedDevice(x, y)
		return ok
	})
	d, err := x.e.TrustDevice(bg, api.TrustDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: d.Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.e.AuthorizeBinding(bg, api.BindingRequest{ID: d.Bindings[0].ID, ExpectedRevision: d.Bindings[0].Revision}); err != nil {
		t.Fatal(err)
	}
	return d
}

func waitOp(t *testing.T, e *Engine, id api.OperationID, phase api.Phase) Operation {
	t.Helper()
	var o Operation
	eventually(t, "operation "+string(phase), func() bool {
		var err error
		if o, err = e.GetOperation(bg, id); err != nil {
			t.Fatal(err)
		}
		return o.Done()
	})
	if o.Phase != phase {
		t.Fatalf("operation = %+v, want %s", o, phase)
	}
	return o
}

func linked(x, y node) bool { return x.e.deliv.PeerConnected("", string(selfID(y.e))) }

func connected(a, b node) bool { return linked(a, b) && linked(b, a) }

func selfID(e *Engine) api.DeviceID {
	s, _ := e.GetState(bg)
	return s.Self.ID
}

func TestPairByTicketNeedsApprovalOnBothSides(t *testing.T) {
	a, b := newNode(t, nil), newNode(t, nil)
	start(t, a)
	start(t, b)
	tk, _ := a.e.ExportPairingTicket(bg)
	op, err := b.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "r1", Ticket: tk.Ticket})
	if err != nil {
		t.Fatal(err)
	}
	res := waitOp(t, b.e, op, api.PhaseSucceeded)
	if !res.Pairing.AwaitingLocalApproval || !res.Pairing.AwaitingRemoteApproval || string(res.Pairing.PeerID) != string(selfID(a.e)) {
		t.Fatalf("result = %+v", res.Pairing)
	}
	if js, _ := json.Marshal(res); strings.Contains(string(js), tk.Ticket) {
		t.Fatal("the ticket leaked into the operation")
	}
	// Both sides list the other as pending, with the same fingerprint.
	var da, db api.Device
	eventually(t, "a lists b", func() bool { var ok bool; da, ok = listedDevice(a, b); return ok })
	db, _ = listedDevice(b, a)
	if da.Trust != api.DeviceTrustPending || da.Bindings[0].State != api.BindingPending || !da.Bindings[0].Ticket {
		t.Fatalf("a's view of b = %+v", da)
	}
	if da.Fingerprint == "" || da.Fingerprint != db.Fingerprint {
		t.Fatalf("fingerprints differ: %q vs %q", da.Fingerprint, db.Fingerprint)
	}
	time.Sleep(200 * time.Millisecond)
	if linked(a, b) || linked(b, a) {
		t.Fatal("an unapproved device was connected")
	}
	// A wrong fingerprint, a stale revision or an unknown device changes nothing.
	if _, err := a.e.TrustDevice(bg, api.TrustDeviceRequest{ID: da.ID, ExpectedRevision: da.Revision, ExpectedFingerprint: "0000 0000 0000 0000"}); code(err) != api.CodeIdentityMismatch {
		t.Fatalf("wrong fingerprint: %v", err)
	}
	if _, err := a.e.TrustDevice(bg, api.TrustDeviceRequest{ID: da.ID, ExpectedRevision: da.Revision + 1, ExpectedFingerprint: da.Fingerprint}); code(err) != api.CodeConflict {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err := a.e.TrustDevice(bg, api.TrustDeviceRequest{ID: "nobody", ExpectedRevision: 1, ExpectedFingerprint: da.Fingerprint}); code(err) != api.CodeNotFound {
		t.Fatalf("unknown device: %v", err)
	}
	if d, _ := a.e.GetDevice(bg, da.ID); d.Trust != api.DeviceTrustPending {
		t.Fatal("a failed approval created trust")
	}
	// One side approving is not enough.
	approve(t, a, b)
	time.Sleep(200 * time.Millisecond)
	if linked(a, b) {
		t.Fatal("connected before b approved a")
	}
	approve(t, b, a)
	eventually(t, "connected", func() bool { return connected(a, b) })

	// Unpair drops both connections and revokes every authorization. A fresh
	// handshake may list the device again, but only as pending.
	d, _ := a.e.GetDevice(bg, da.ID)
	if err := a.e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}); err != nil {
		t.Fatal(err)
	}
	assertUnpaired := func() {
		t.Helper()
		ds, err := a.e.ListDevices(bg)
		if err != nil {
			t.Fatal(err)
		}
		for _, got := range ds {
			if got.ID != d.ID || got.Trust != api.DeviceTrustPending || got.Revision <= d.Revision {
				t.Fatalf("device retained authorization after unpair: %+v", got)
			}
			for _, binding := range got.Bindings {
				if binding.State != api.BindingPending {
					t.Fatalf("binding retained authorization after unpair: %+v", binding)
				}
			}
		}
	}
	assertUnpaired()
	// Force a fresh handshake to cover the same pending return that can race
	// the revocation barrier during a background reconnect.
	eventually(t, "b sees a leave", func() bool { return !linked(b, a) && !linked(a, b) })
	rejoinTicket, err := b.e.ExportPairingTicket(bg)
	if err != nil {
		t.Fatal(err)
	}
	rejoin, err := a.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "after-unpair", Ticket: rejoinTicket.Ticket})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, a.e, rejoin, api.PhaseSucceeded)
	if _, ok := listedDevice(a, b); !ok {
		t.Fatal("fresh handshake did not register a pending binding")
	}
	assertUnpaired()
	if linked(a, b) || linked(b, a) {
		t.Fatal("fresh handshake restored a connection without approval")
	}
}

func TestTicketIsUsedUpByTheFirstDevice(t *testing.T) {
	a, b, c := newNode(t, nil), newNode(t, nil), newNode(t, nil)
	start(t, a)
	start(t, b)
	start(t, c)
	tk, _ := a.e.ExportPairingTicket(bg)
	op, _ := b.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "r1", Ticket: tk.Ticket})
	waitOp(t, b.e, op, api.PhaseSucceeded)
	op2, _ := c.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "r1", Ticket: tk.Ticket})
	// A spent ticket is refused outright, not downgraded to a plain request.
	waitOp(t, c.e, op2, api.PhaseFailed)
	if _, ok := listedDevice(a, c); ok {
		t.Fatal("a second device got in on a spent ticket")
	}
	if d, _ := listedDevice(a, b); !d.Bindings[0].Ticket {
		t.Fatal("the first device did not pass on the ticket")
	}
}

func TestForeignTransportTicketHasNoBackend(t *testing.T) {
	n := newNode(t, nil)
	start(t, n)
	tk := rendezvous.Ticket{Transport: rendezvous.TransportObjectStore, Backend: "test.backend", Device: make([]byte, 32), Access: []byte("x"), Token: rendezvous.NewToken()}
	op, err := n.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "x", Ticket: tk.Text()})
	if err != nil {
		t.Fatal(err)
	}
	if o := waitOp(t, n.e, op, api.PhaseFailed); o.Error.Code != api.CodeUnsupported {
		t.Fatalf("error = %+v", o.Error)
	}
}

func TestPairByCode(t *testing.T) {
	rv := rvtest.New()
	t.Cleanup(rv.Close)
	a, b := newNode(t, rv), newNode(t, rv)
	start(t, a)
	start(t, b)

	c, err := a.e.CreatePairingCode(bg)
	if err != nil {
		t.Fatal(err)
	}
	// State shows that a code exists, never the code.
	st := state(t, a.e)
	if !st.PairingCode.Active {
		t.Fatal("code not active in state")
	}
	if js, _ := json.Marshal(st); strings.Contains(string(js), strings.ReplaceAll(c.Code, "-", "")) || strings.Contains(string(js), c.Code) {
		t.Fatal("the pairing code leaked into State")
	}
	if got, ok, _ := a.e.GetPairingCode(bg); !ok || got.Code != c.Code {
		t.Fatalf("GetPairingCode = %+v %v", got, ok)
	}

	op, err := b.e.JoinByCode(bg, api.JoinRequest{RequestID: "j1", Code: strings.Replace(c.Code, "-", " ", 1)})
	if err != nil {
		t.Fatal(err)
	}
	// The same RequestID returns the same operation, a different request conflicts.
	if again, err := b.e.JoinByCode(bg, api.JoinRequest{RequestID: "j1", Code: c.Code}); err != nil || again != op {
		t.Fatalf("repeat = %v, %v", again, err)
	}
	if _, err := b.e.JoinByCode(bg, api.JoinRequest{RequestID: "j1", Code: "111111"}); code(err) != api.CodeConflict {
		t.Fatalf("reused RequestID: %v", err)
	}
	res := waitOp(t, b.e, op, api.PhaseSucceeded)
	if !res.Pairing.AwaitingRemoteApproval || !res.Pairing.AwaitingLocalApproval {
		t.Fatalf("a code must not grant trust: %+v", res.Pairing)
	}
	eventually(t, "request through the code", func() bool { _, ok := listedDevice(a, b); return ok })
	if d, _ := listedDevice(a, b); !d.Bindings[0].Ticket || d.Trust != api.DeviceTrustPending {
		t.Fatalf("a code must mark the request and trust nothing: %+v", d)
	}
	if state(t, a.e).PairingCode.Active {
		t.Fatal("the code survived its use")
	}
	if _, ok, _ := a.e.GetPairingCode(bg); ok {
		t.Fatal("GetPairingCode returns a used code")
	}
	eventually(t, "code consumed on the server", func() bool { return rv.WasConsumed(c.Code) })

	// Failures are classified without text from below.
	if _, err := b.e.JoinByCode(bg, api.JoinRequest{RequestID: "j2", Code: "12"}); code(err) != api.CodeIncomplete {
		t.Fatalf("short code: %v", err)
	}
	op2, _ := b.e.JoinByCode(bg, api.JoinRequest{RequestID: "j3", Code: c.Code})
	if o := waitOp(t, b.e, op2, api.PhaseFailed); o.Error.Code != api.CodeExpired {
		t.Fatalf("spent code: %+v", o.Error)
	}
	// Cancelling a code invalidates it here at once.
	if _, err := a.e.CreatePairingCode(bg); err != nil {
		t.Fatal(err)
	}
	if err := a.e.CancelPairingCode(bg); err != nil {
		t.Fatal(err)
	}
	if state(t, a.e).PairingCode.Active {
		t.Fatal("code active after cancel")
	}
}

func TestPairingCodeExpiryIsAnnounced(t *testing.T) {
	rv := rvtest.New()
	rv.TTL = 6 * time.Second
	t.Cleanup(rv.Close)
	a := newNode(t, rv)
	start(t, a)
	sub, err := a.e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	if _, err := a.e.CreatePairingCode(bg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(bg, 10*time.Second)
	defer cancel()
	var sawCreate, sawExpire bool
	for !sawExpire {
		ev, err := sub.Next(ctx)
		if err != nil {
			t.Fatalf("Next: %v (create %v)", err, sawCreate)
		}
		if ev.Kind != api.EventPairingCode {
			continue
		}
		if state(t, a.e).PairingCode.Active {
			sawCreate = true
		} else if sawCreate {
			sawExpire = true
		}
	}
}

func TestNetworkWorkNeedsRunningAndActive(t *testing.T) {
	n := newNode(t, nil)
	if _, err := n.e.CreatePairingCode(bg); code(err) != api.CodeInvalidState {
		t.Fatalf("before Start: %v", err)
	}
	if _, err := n.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "x", Ticket: testTicketText()}); code(err) != api.CodeInvalidState {
		t.Fatalf("before Start: %v", err)
	}
	start(t, n)
	if err := n.e.SetRuntimeState(bg, api.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.CreatePairingCode(bg); code(err) != api.CodeSuspended {
		t.Fatalf("suspended: %v", err)
	}
	if _, err := n.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "x", Ticket: testTicketText()}); code(err) != api.CodeSuspended {
		t.Fatalf("suspended: %v", err)
	}
	if err := n.e.NotifyNetworkChanged(bg); code(err) != api.CodeSuspended {
		t.Fatalf("suspended: %v", err)
	}
	if err := n.e.SetRuntimeState(bg, "sleeping"); code(err) != api.CodeInvalidArgument {
		t.Fatalf("bad state: %v", err)
	}
	if err := n.e.SetRuntimeState(bg, api.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	if err := n.e.NotifyNetworkChanged(bg); err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.JoinByTicket(bg, api.JoinTicketRequest{Ticket: testTicketText()}); code(err) != api.CodeInvalidArgument {
		t.Fatalf("missing RequestID: %v", err)
	}
	if _, err := n.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "z", Ticket: "has space"}); code(err) != api.CodeInvalidArgument {
		t.Fatalf("bad ticket: %v", err)
	}
	// Our own ticket is refused, with a classified error.
	own, _ := n.e.ExportPairingTicket(bg)
	op, err := n.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "own", Ticket: own.Ticket})
	if err != nil {
		t.Fatal(err)
	}
	if o := waitOp(t, n.e, op, api.PhaseFailed); o.Error.Code != api.CodeInvalidArgument {
		t.Fatalf("own address: %+v", o.Error)
	}
}

func TestSuspendDropsConnectionsAndResumeReconnects(t *testing.T) {
	a, b := newNode(t, nil), newNode(t, nil)
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)

	if err := a.e.SetRuntimeState(bg, api.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	eventually(t, "b sees a go", func() bool {
		return !linked(b, a)
	})
	if linked(a, b) {
		t.Fatal("a still linked while suspended")
	}
	if err := a.e.SetRuntimeState(bg, api.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	eventually(t, "reconnected", func() bool { return connected(a, b) })
}

func TestTrustSurvivesRestart(t *testing.T) {
	a, b := newNode(t, nil), newNode(t, nil)
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)
	if err := a.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	opts, _ := newOpts(t, a.dir)
	opts.Plugins = []api.PluginInstance{{Plugin: tailcat.NewOn(a.net), Builtin: true}} // same address as before
	a2, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a2.Close(bg) }()
	if err := a2.Start(bg); err != nil {
		t.Fatal(err)
	}
	a2n := node{a2, a.net, a.dir}
	eventually(t, "reconnected after restart", func() bool { return connected(a2n, b) })
}

// ---- events ----

func TestSubscriptionContinuesFromSnapshot(t *testing.T) {
	n := newNode(t, nil)
	sub, err := n.e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	snap := sub.Snapshot()
	if snap.Revision != state(t, n.e).Revision {
		t.Fatal("snapshot is not the current state")
	}
	start(t, n)
	ctx, cancel := context.WithTimeout(bg, 5*time.Second)
	defer cancel()
	last := snap.Revision
	for i := 0; i < 2; i++ { // starting, running
		ev, err := sub.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ev.Revision != last+1 || ev.InstanceID != snap.InstanceID || ev.Kind != api.EventLifecycle {
			t.Fatalf("event %+v after revision %d", ev, last)
		}
		last = ev.Revision
	}
	if got := state(t, n.e).Revision; got != last {
		t.Fatalf("revision %d, events reached %d", got, last)
	}
	// The snapshot is a copy.
	s1 := sub.Snapshot()
	s1.Devices = append(s1.Devices, api.Device{})
	if len(sub.Snapshot().Devices) != 0 {
		t.Fatal("Snapshot shares memory")
	}
}

func TestSlowSubscriberMustResync(t *testing.T) {
	n := newNode(t, nil)
	_ = n.e.Close(bg)
	opts, _ := newOpts(t, n.dir)
	opts.Resources.EventBuffer = 2
	e, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	sub, _ := e.SubscribeEvents(bg)
	defer func() { _ = sub.Close() }()
	// The consumer does nothing while several changes happen: the core must
	// neither block nor queue without bound.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 10; i++ {
			_ = e.UpdateHostCapabilities(bg, api.HostCapabilities{ReadFiles: i%2 == 0})
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a slow subscriber blocked the engine")
	}
	_, err = sub.Next(bg)
	if code(err) != api.CodeResyncRequired {
		t.Fatalf("Next = %v, want resync_required", err)
	}
	if _, err = sub.Next(bg); err != io.EOF {
		t.Fatalf("after resync the subscription is over: %v", err)
	}
	// A fresh subscription starts from the current state.
	sub2, err := e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub2.Close() }()
	if sub2.Snapshot().Revision != state(t, e).Revision {
		t.Fatal("new snapshot is stale")
	}
}

func TestSubscriptionCloseAndLimits(t *testing.T) {
	n := newNode(t, nil)
	sub, _ := n.e.SubscribeEvents(bg)

	res := make(chan error, 2)
	go func() { _, err := sub.Next(bg); res <- err }()
	time.Sleep(50 * time.Millisecond)
	if _, err := sub.Next(bg); code(err) != api.CodeInUse {
		t.Fatalf("concurrent Next: %v", err)
	}
	_ = sub.Close()
	_ = sub.Close() // idempotent
	select {
	case err := <-res:
		if err != io.EOF {
			t.Fatalf("Next after Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not wake Next")
	}

	var subs []*Subscription
	for i := 0; i < 16; i++ {
		s, err := n.e.SubscribeEvents(bg)
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, s)
	}
	if _, err := n.e.SubscribeEvents(bg); code(err) != api.CodeResourceExhausted {
		t.Fatalf("17th subscription: %v", err)
	}
	_ = subs[0].Close()
	if s, err := n.e.SubscribeEvents(bg); err != nil {
		t.Fatalf("slot not freed: %v", err)
	} else {
		subs = append(subs, s)
	}

	// Closing the engine ends every subscription.
	wait := make(chan error, 1)
	go func() { // events of the shutdown itself may arrive first
		for {
			if _, err := subs[1].Next(bg); err != nil {
				wait <- err
				return
			}
		}
	}()
	time.Sleep(20 * time.Millisecond)
	if err := n.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-wait:
		if err != io.EOF {
			t.Fatalf("Next after engine Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("engine Close did not end the subscription")
	}
}

func TestEventsAndStateCarryNoSecrets(t *testing.T) {
	rv := rvtest.New()
	t.Cleanup(rv.Close)
	a, b := newNode(t, rv), newNode(t, rv)
	start(t, a)
	start(t, b)
	sub, _ := a.e.SubscribeEvents(bg)
	defer func() { _ = sub.Close() }()
	tk, _ := a.e.ExportPairingTicket(bg)
	op, _ := b.e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "r", Ticket: tk.Ticket})
	waitOp(t, b.e, op, api.PhaseSucceeded)
	c, _ := a.e.CreatePairingCode(bg) // a new code replaces the spent ticket
	eventually(t, "request", func() bool { _, ok := listedDevice(a, b); return ok })

	ctx, cancel := context.WithTimeout(bg, 200*time.Millisecond)
	defer cancel()
	for {
		ev, err := sub.Next(ctx)
		if err != nil {
			break
		}
		js, _ := json.Marshal(ev)
		if strings.Contains(string(js), tk.Ticket) || strings.Contains(string(js), c.Code) {
			t.Fatalf("event leaks a secret: %s", js)
		}
	}
	for _, e := range []*Engine{a.e, b.e} {
		js, _ := json.Marshal(state(t, e))
		if strings.Contains(string(js), tk.Ticket) || strings.Contains(string(js), c.Code) {
			t.Fatalf("state leaks a secret: %s", js)
		}
	}
}

// policy edits one backend's sync policy in a Settings value.
func policy(id api.PluginID, f func(*api.BackendSyncPolicy)) func(*Settings) {
	return func(s *Settings) {
		p := s.BackendPolicies[id]
		f(&p)
		s.BackendPolicies[id] = p
	}
}

func testTicketText() string {
	return rendezvous.Ticket{Transport: rendezvous.TransportPeerSessions, Backend: "test.backend", Device: bytes.Repeat([]byte{7}, 32),
		Access: []byte("127.0.0.1:1"), Token: rendezvous.NewToken()}.Text()
}
